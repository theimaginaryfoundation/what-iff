package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"go.uber.org/zap"
	"slices"
	"strings"

	anthropic "github.com/anthropics/anthropic-sdk-go"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

var claudeUnsupportedSchemaKeys = map[string]struct{}{
	"minimum":  {},
	"maximum":  {},
	"maxItems": {},
	"default":  {},
}

// schemaNameMapKeys are the schema keywords whose value maps names to schemas. The keys under
// them are parameter or definition names, never keywords, so a parameter called "default" stays.
var schemaNameMapKeys = map[string]struct{}{
	"properties":        {},
	"patternProperties": {},
	"$defs":             {},
	"definitions":       {},
}

// claudeToolName extracts the name from a Claude ToolUnionParam (function tools only).
func claudeToolName(t anthropic.ToolUnionParam) string {
	if t.OfTool != nil {
		return t.OfTool.Name
	}
	return ""
}

// ClaudeFunctionTool builds an Anthropic function tool param from a provider-neutral
// function spec. Tool selection stays in the agent layer; this only handles SDK shape.
func ClaudeFunctionTool(name, description string, properties map[string]interface{}, required []string, strict bool) anthropic.ToolUnionParam {
	// Sanitizing drops schema keywords Anthropic doesn't support. Strict tools then get
	// additionalProperties: false on every nested object schema, which Anthropic requires
	// for them. Non-strict tools keep their nested schemas as declared: an MCP server's
	// free-form map ({"type": "object"} or a schema-valued additionalProperties) must
	// stay open, or the model is told the parameter takes no keys.
	sanitizedProperties := sanitizeClaudeSchemaProperties(properties)
	if strict {
		sanitizedProperties = closeObjectSchemaProperties(sanitizedProperties)
	}
	if required == nil {
		required = []string{}
	}

	return anthropic.ToolUnionParam{
		OfTool: &anthropic.ToolParam{
			Name:        name,
			Description: anthropic.String(description),
			Strict:      anthropic.Bool(strict),
			InputSchema: anthropic.ToolInputSchemaParam{
				Properties: sanitizedProperties,
				Required:   required,
				ExtraFields: map[string]any{
					"additionalProperties": false,
				},
			},
		},
	}
}

// sanitizeClaudeSchemaProperties returns a copy of a map of names to schemas with the
// unsupported keywords removed from each schema. It is never nil: input_schema always encodes
// "properties": {}, not null.
func sanitizeClaudeSchemaProperties(properties map[string]interface{}) map[string]interface{} {
	out := make(map[string]interface{}, len(properties))
	for name, schema := range properties {
		out[name] = sanitizeClaudeSchemaValue(schema)
	}
	return out
}

func sanitizeClaudeSchemaValue(v interface{}) interface{} {
	switch val := v.(type) {
	case map[string]interface{}:
		out := make(map[string]interface{}, len(val))
		for k, inner := range val {
			if _, unsupported := claudeUnsupportedSchemaKeys[k]; unsupported {
				continue
			}
			if names, ok := inner.(map[string]interface{}); ok {
				if _, isNameMap := schemaNameMapKeys[k]; isNameMap {
					out[k] = sanitizeClaudeSchemaProperties(names)
					continue
				}
			}
			out[k] = sanitizeClaudeSchemaValue(inner)
		}
		return out
	case map[string]string:
		out := make(map[string]interface{}, len(val))
		for k, inner := range val {
			out[k] = inner
		}
		return out
	case []interface{}:
		out := make([]interface{}, 0, len(val))
		for _, inner := range val {
			out = append(out, sanitizeClaudeSchemaValue(inner))
		}
		return out
	case []string:
		out := make([]interface{}, 0, len(val))
		for _, inner := range val {
			out = append(out, inner)
		}
		return out
	default:
		return val
	}
}

// ClaudeAdapter implements AgentAdapter for the Anthropic Messages API.
// It is stateful: the params.Messages slice grows as tool-result turns are
// appended between rounds, mirroring the full conversation for each API call.
type ClaudeAdapter struct {
	provider   *ClaudeProvider
	params     anthropic.MessageNewParams
	tools      scopedToolList[anthropic.ToolUnionParam]
	useBetaMCP bool
	betaParams anthropic.BetaMessageNewParams
	initErr    error

	// webSearchCompleted counts assistant-side web_search_tool_result blocks seen this turn.
	webSearchCompleted int
	rawMessages        []*anthropic.Message
	rawBetaMessages    []*anthropic.BetaMessage
	textDeltaHandler   func(delta string)

	// reasoning collects thinking blocks from every non-beta call this turn.
	reasoning reasoningLog
	// liveReasoning streams thinking deltas as they arrive (see SetReasoningStream).
	liveReasoning reasoningRelay
	// truncationFallback, when set, is applied once to params and the call re-issued
	// if a response is cut off at max_tokens before any reply text (see
	// SetTruncationFallback). Cleared after use so a turn retries at most once.
	truncationFallback func(params *anthropic.MessageNewParams)
	// replayThinking keeps thinking blocks in the assistant turns replayed across tool rounds
	// (SetReplayThinking).
	replayThinking bool
	// lastFinal / lastFinalBeta are the most recent final replies, which ContinueWith records.
	lastFinal     *anthropic.Message
	lastFinalBeta *anthropic.BetaMessage
	usageLog
}

// SetReplayThinking makes the adapter pass thinking blocks back across tool rounds, as the
// API requires once a reasoning effort turns thinking on (ApplyClaudeReasoning).
func (a *ClaudeAdapter) SetReplayThinking(replay bool) {
	a.replayThinking = replay
}

// ContinueWith implements Continuer: it appends the last final reply and then text as a user
// turn, so the next Call continues from there.
func (a *ClaudeAdapter) ContinueWith(text string) {
	if a.useBetaMCP {
		if a.lastFinalBeta != nil {
			// Block by block, not lastFinalBeta.ToParam(): the whole-message form can mangle
			// web-search content on resubmit.
			appendClaudeBetaAssistantTurn(&a.betaParams, a.lastFinalBeta, nil)
			a.lastFinalBeta = nil
		}
		a.betaParams.Messages = append(a.betaParams.Messages, anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(text)))
		return
	}
	if a.lastFinal != nil {
		appendClaudeAssistantTurn(&a.params, a.lastFinal, nil, a.replayThinking)
		a.lastFinal = nil
	}
	a.params.Messages = append(a.params.Messages, anthropic.NewUserMessage(anthropic.NewTextBlock(text)))
}

// ClaudeMCPConfig contains Anthropic-beta MCP server definitions and corresponding toolsets.
type ClaudeMCPConfig struct {
	Servers  []anthropic.BetaRequestMCPServerURLDefinitionParam
	Toolsets []anthropic.BetaToolUnionParam
}

// NewClaudeAdapter constructs a ClaudeAdapter from pre-built MessageNewParams.
// It appends the standard agent tool list and, when toolsEnabled, the native
// web-search tool.
// disabledTools, if non-nil, removes tools whose names appear in the set.
// The caller is responsible for system, model, and message history in params.
func NewClaudeAdapter(provider *ClaudeProvider, params anthropic.MessageNewParams, functionTools []anthropic.ToolUnionParam, webSearchEnabled bool, mcpConfig *ClaudeMCPConfig, disabledTools map[string]bool) *ClaudeAdapter {
	for _, t := range functionTools {
		if disabledTools[claudeToolName(t)] {
			continue
		}
		params.Tools = append(params.Tools, t)
	}
	if webSearchEnabled {
		params.Tools = append(params.Tools, claudeWebSearchTool)
	}
	adapter := &ClaudeAdapter{
		provider: provider,
		params:   params,
		tools:    claudeScopedTools(params.Tools),
	}
	if mcpConfig == nil || len(mcpConfig.Servers) == 0 {
		return adapter
	}

	betaParams, err := buildClaudeBetaMCPParams(params, mcpConfig)
	if err != nil {
		adapter.initErr = fmt.Errorf("build claude beta MCP params: %w", err)
		return adapter
	}

	adapter.useBetaMCP = true
	adapter.betaParams = betaParams
	return adapter
}

// Call makes one Messages API request. It returns a final GenerateResponse when
// the model produces a text answer, or a non-empty []ToolUse when tools are
// requested (GenerateResponse is nil in that case).
func (a *ClaudeAdapter) Call(ctx context.Context) (*GenerateResponse, []ToolUse, error) {
	if a.initErr != nil {
		return nil, nil, a.initErr
	}
	if a.useBetaMCP {
		var (
			msg *anthropic.BetaMessage
			err error
		)
		if a.textDeltaHandler != nil {
			msg, err = a.provider.CallBetaWithRetryStreaming(ctx, a.betaParams, a.textDeltaHandler)
		} else {
			msg, err = a.provider.CallBeta(ctx, a.betaParams)
		}
		if err != nil {
			return nil, nil, WrapSafetyViolationError(models.SafetyViolationProviderAnthropic, fmt.Errorf("Anthropic Beta API call failed: %w", err))
		}
		a.webSearchCompleted += countWebSearchToolResultsInBetaMessage(msg)
		a.rawBetaMessages = append(a.rawBetaMessages, msg)
		a.addUsage(anthropicBetaUsage(msg.Usage))
		toolUses := extractClaudeBetaToolUses(msg)
		if len(toolUses) == 0 {
			a.lastFinalBeta = msg
			return a.provider.BetaToGenerateResponse(msg), nil, nil
		}
		appendClaudeBetaAssistantLoopTurn(&a.betaParams, msg, toolUses)
		return nil, toolUses, nil
	}

	msg, err := a.callMessages(ctx)
	if err != nil {
		return nil, nil, WrapSafetyViolationError(models.SafetyViolationProviderAnthropic, fmt.Errorf("Anthropic API call failed: %w", err))
	}

	cutTool := dropCutToolCall(msg)
	if cutTool != "" {
		a.provider.zapLog().Warn("the output limit cut off a tool call; it was not run",
			zap.String("model", string(msg.Model)), zap.String("tool", cutTool))
	}
	toolUses := extractClaudeToolUses(msg)
	if len(toolUses) == 0 && cutTool != "" {
		// Any text here only leads up to the call, so as a finished reply it would hide that the
		// work was not done.
		return nil, nil, fmt.Errorf("the reply was cut off at the length limit (%d output tokens) while calling the tool %s, "+
			"so the tool did not run; please try again, or ask for the work in smaller parts",
			anthropicUsageOutputTokens(msg.Usage), cutTool)
	}
	if len(toolUses) == 0 {
		if msg != nil && msg.StopReason == anthropic.StopReasonToolUse {
			// The model ended to call a tool but no tool_use block survived: the call is lost.
			// It is still returned as the final answer rather than failing the turn (the text is
			// the best reply there is); its StopReason stays "tool_use", which is the flag callers
			// and the agent loop's per-round log see.
			types := make([]string, 0, len(msg.Content))
			for _, block := range msg.Content {
				types = append(types, block.Type)
			}
			a.provider.zapLog().Warn("response stopped for tool use but carried no tool call",
				zap.String("model", string(msg.Model)), zap.Strings("block_types", types))
		}
		a.lastFinal = msg
		return a.toGenerateResponse(msg), nil, nil
	}

	// Persist assistant loop context for the next Call: replay native web search blocks
	// (with encrypted_content) via per-block ToParam(), not full msg.ToParam().
	appendClaudeAssistantTurn(&a.params, msg, toolUses, a.replayThinking)

	return nil, toolUses, nil
}

// AppendToolResults converts results to Anthropic tool-result content blocks and
// appends them as a single user turn so the next Call has full context. Tool-produced
// images are appended in a following user turn (Anthropic forbids image blocks on
// assistant turns — same split as HistoryAssistantImageCaption for history).
func (a *ClaudeAdapter) AppendToolResults(results []ToolResult) {
	if a.useBetaMCP {
		var blocks []anthropic.BetaContentBlockParamUnion
		for _, r := range results {
			blocks = append(blocks, anthropic.NewBetaToolResultBlock(r.ID, toolResultOutput(r), r.IsErr))
		}
		a.betaParams.Messages = append(a.betaParams.Messages, anthropic.NewBetaUserMessage(blocks...))
		appendClaudeBetaToolResultImages(&a.betaParams, results)
		return
	}

	var blocks []anthropic.ContentBlockParamUnion
	for _, r := range results {
		blocks = append(blocks, anthropic.NewToolResultBlock(r.ID, toolResultOutput(r), r.IsErr))
	}
	a.params.Messages = append(a.params.Messages, anthropic.NewUserMessage(blocks...))
	appendClaudeToolResultImages(&a.params, results)
}

func (a *ClaudeAdapter) SetTextDeltaHandler(handler func(delta string)) {
	a.textDeltaHandler = handler
}

// ForceFinalResponse strips tools, appends a nudge, and issues one last Call.
func (a *ClaudeAdapter) ForceFinalResponse(ctx context.Context) (*GenerateResponse, error) {
	if a.useBetaMCP {
		a.betaParams.Tools = nil
		a.betaParams.Messages = append(a.betaParams.Messages, anthropic.NewBetaUserMessage(
			anthropic.NewBetaTextBlock("Please provide your best final response based on the information gathered so far without additional tool calls."),
		))
		var (
			msg *anthropic.BetaMessage
			err error
		)
		if a.textDeltaHandler != nil {
			msg, err = a.provider.CallBetaWithRetryStreaming(ctx, a.betaParams, a.textDeltaHandler)
		} else {
			msg, err = a.provider.CallBeta(ctx, a.betaParams)
		}
		if err != nil {
			return nil, WrapSafetyViolationError(models.SafetyViolationProviderAnthropic, fmt.Errorf("Anthropic beta final-response call failed: %w", err))
		}
		a.webSearchCompleted += countWebSearchToolResultsInBetaMessage(msg)
		a.rawBetaMessages = append(a.rawBetaMessages, msg)
		a.addUsage(anthropicBetaUsage(msg.Usage))
		a.lastFinalBeta = msg
		return a.provider.BetaToGenerateResponse(msg), nil
	}

	a.params.Tools = nil
	a.params.Messages = append(a.params.Messages, anthropic.NewUserMessage(
		anthropic.NewTextBlock("Please provide your best final response based on the information gathered so far without additional tool calls."),
	))

	msg, err := a.callMessages(ctx)
	if err != nil {
		return nil, WrapSafetyViolationError(models.SafetyViolationProviderAnthropic, fmt.Errorf("Anthropic final-response call failed: %w", err))
	}
	a.lastFinal = msg
	return a.toGenerateResponse(msg), nil
}

// SetTruncationFallback installs a one-shot params adjustment for when a response is
// cut off at max_tokens before producing any reply text. The truncated response is
// discarded (no text deltas were streamed, so nothing reached the user), fn is applied
// to the adapter's params — and stays applied for the rest of the turn — and the call
// is re-issued once. Used on the z.ai path to drop GLM's reasoning effort, since its
// thinking cannot be turned off.
func (a *ClaudeAdapter) SetTruncationFallback(fn func(params *anthropic.MessageNewParams)) {
	a.truncationFallback = fn
}

// callMessages issues one non-beta Messages call (streaming when a delta handler is
// set), applying the truncation fallback at most once, and records the response's
// web-search results, raw message, and reasoning.
func (a *ClaudeAdapter) callMessages(ctx context.Context) (*anthropic.Message, error) {
	msg, err := a.callMessagesOnce(ctx)
	if err == nil && a.truncationFallback != nil && claudeTruncatedWithoutText(msg) {
		a.provider.recordRetry(ctx, string(a.params.Model), retryReasonTruncated)
		// The discarded call was still made and billed by the provider: meter it too.
		a.addUsage(anthropicUsage(msg.Usage))
		fallback := a.truncationFallback
		a.truncationFallback = nil
		fallback(&a.params)
		a.liveReasoning.reset()
		msg, err = a.callMessagesOnce(ctx)
	}
	if err != nil {
		return nil, err
	}
	a.webSearchCompleted += countWebSearchToolResultsInMessage(msg)
	a.rawMessages = append(a.rawMessages, msg)
	a.addUsage(anthropicUsage(msg.Usage))
	a.reasoning.add(ExtractClaudeThinking(msg))
	return msg, nil
}

func (a *ClaudeAdapter) callMessagesOnce(ctx context.Context) (*anthropic.Message, error) {
	a.liveReasoning.beginCall()
	if a.textDeltaHandler != nil {
		var live ReasoningStream
		if a.liveReasoning.enabled() {
			live = ReasoningStream{OnDelta: a.liveReasoning.delta, OnReset: a.liveReasoning.reset}
		}
		return a.provider.CallWithRetryStreamingReasoning(ctx, a.params, a.textDeltaHandler, live)
	}
	return a.provider.Call(ctx, a.params)
}

// SetReasoningStream streams thinking deltas live on streaming, non-beta calls (z.ai
// GLM; native Anthropic never enables thinking, and the beta MCP path is
// Anthropic-only). Implements ReasoningStreamer.
func (a *ClaudeAdapter) SetReasoningStream(stream ReasoningStream) {
	a.liveReasoning = reasoningRelay{stream: stream, kept: &a.reasoning}
}

func (a *ClaudeAdapter) toGenerateResponse(msg *anthropic.Message) *GenerateResponse {
	resp := a.provider.ToGenerateResponse(msg)
	resp.Reasoning = a.reasoning.String()
	return resp
}

// AllRawMessages returns Anthropic message payloads observed this turn.
func (a *ClaudeAdapter) AllRawMessages() []*anthropic.Message {
	if len(a.rawMessages) == 0 {
		return nil
	}
	out := make([]*anthropic.Message, len(a.rawMessages))
	copy(out, a.rawMessages)
	return out
}

// AllRawBetaMessages returns Anthropic beta message payloads observed this turn.
func (a *ClaudeAdapter) AllRawBetaMessages() []*anthropic.BetaMessage {
	if len(a.rawBetaMessages) == 0 {
		return nil
	}
	out := make([]*anthropic.BetaMessage, len(a.rawBetaMessages))
	copy(out, a.rawBetaMessages)
	return out
}

// WebSearchCompletedCount returns how many web search result blocks were observed
// across all adapter Call and ForceFinalResponse invocations this turn.
func (a *ClaudeAdapter) WebSearchCompletedCount() int {
	return a.webSearchCompleted
}

// extractClaudeToolUses returns all tool-use blocks from a Message normalised
// to the provider-agnostic ToolUse type.
func extractClaudeToolUses(msg *anthropic.Message) []ToolUse {
	if msg == nil {
		return nil
	}
	var uses []ToolUse
	for _, block := range msg.Content {
		if tb, ok := block.AsAny().(anthropic.ToolUseBlock); ok {
			uses = append(uses, ToolUse{
				ID:    tb.ID,
				Name:  tb.Name,
				Input: tb.Input,
			})
		}
	}
	return uses
}

func extractClaudeBetaToolUses(msg *anthropic.BetaMessage) []ToolUse {
	if msg == nil {
		return nil
	}
	var uses []ToolUse
	for _, block := range msg.Content {
		if tb, ok := block.AsAny().(anthropic.BetaToolUseBlock); ok {
			rawInput, err := json.Marshal(tb.Input)
			if err != nil {
				rawInput = []byte("{}")
			}
			uses = append(uses, ToolUse{
				ID:    tb.ID,
				Name:  tb.Name,
				Input: rawInput,
			})
		}
	}
	return uses
}

func appendClaudeBetaAssistantLoopTurn(params *anthropic.BetaMessageNewParams, msg *anthropic.BetaMessage, uses []ToolUse) {
	if len(uses) == 0 {
		return
	}
	appendClaudeBetaAssistantTurn(params, msg, uses)
}

// appendClaudeBetaAssistantTurn appends msg as an assistant turn block by block, as
// appendClaudeAssistantTurn does on the non-beta path: native web-search blocks are replayed with
// per-block ToParam() (or as text when they cannot be), and only the tool_use blocks in uses are
// kept. ContinueWith passes no uses, for a final reply.
func appendClaudeBetaAssistantTurn(params *anthropic.BetaMessageNewParams, msg *anthropic.BetaMessage, uses []ToolUse) {
	if params == nil || msg == nil {
		return
	}
	useIDs := make(map[string]struct{}, len(uses))
	for _, u := range uses {
		useIDs[u.ID] = struct{}{}
	}

	var blocks []anthropic.BetaContentBlockParamUnion
	var webSearchTextFallback []string

	for _, block := range msg.Content {
		switch v := block.AsAny().(type) {
		case anthropic.BetaTextBlock:
			if strings.TrimSpace(v.Text) != "" {
				// See the non-beta path below: intermediate native web-search
				// citations may contain an empty URL and cannot be resubmitted.
				blocks = append(blocks, anthropic.NewBetaTextBlock(v.Text))
			}
		case anthropic.BetaServerToolUseBlock:
			blocks = append(blocks, block.ToParam())
		case anthropic.BetaWebSearchToolResultBlock:
			if claudeBetaWebSearchToolResultReplayable(v) {
				blocks = append(blocks, block.ToParam())
			} else if out := FormatClaudeBetaWebSearchResultBlock(v); out != "" {
				webSearchTextFallback = append(webSearchTextFallback, out)
			}
		case anthropic.BetaToolUseBlock:
			if _, ok := useIDs[v.ID]; ok {
				blocks = append(blocks, block.ToParam())
			}
		}
	}

	if len(blocks) == 0 {
		return
	}
	params.Messages = append(params.Messages, anthropic.BetaMessageParam{
		Role:    anthropic.BetaMessageParamRoleAssistant,
		Content: blocks,
	})
	if len(webSearchTextFallback) > 0 {
		appendClaudeBetaInLoopWebSearchContextText(params, ClaudeInLoopWebSearchContextHeader+strings.Join(webSearchTextFallback, "\n\n"))
	}
}

// appendClaudeAssistantLoopTurn appends the assistant turn for the in-turn agent loop.
// Client tool_use, server_tool_use, and web_search_tool_result blocks are replayed via
// per-block ToParam() (preserving encrypted_content for Anthropic server-side decryption).
// Full Message.ToParam() is avoided — it can mangle web search content on resubmit.
// Non-replayable web search payloads fall back to formatted user text.
func appendClaudeAssistantLoopTurn(params *anthropic.MessageNewParams, msg *anthropic.Message, uses []ToolUse) {
	appendClaudeAssistantTurn(params, msg, uses, false)
}

// appendClaudeAssistantTurn is appendClaudeAssistantLoopTurn that can also replay thinking
// blocks (required when thinking is on: ADR 0x026) and record a final reply with no tool use
// (ContinueWith).
func appendClaudeAssistantTurn(params *anthropic.MessageNewParams, msg *anthropic.Message, uses []ToolUse, replayThinking bool) {
	if params == nil || msg == nil {
		return
	}
	useIDs := make(map[string]struct{}, len(uses))
	for _, u := range uses {
		useIDs[u.ID] = struct{}{}
	}

	var blocks []anthropic.ContentBlockParamUnion
	var webSearchTextFallback []string

	for _, block := range msg.Content {
		switch v := block.AsAny().(type) {
		case anthropic.TextBlock:
			if strings.TrimSpace(v.Text) != "" {
				// Citations on intermediate native web-search text are owned by
				// Anthropic. Some responses contain an empty location URL, which
				// their API rejects when this turn is replayed. The text itself is
				// useful, while the encrypted web-search result below preserves
				// native search continuity, so deliberately omit citations here.
				blocks = append(blocks, anthropic.NewTextBlock(v.Text))
			}
		case anthropic.ServerToolUseBlock:
			blocks = append(blocks, block.ToParam())
		case anthropic.WebSearchToolResultBlock:
			if claudeWebSearchToolResultReplayable(v) {
				blocks = append(blocks, block.ToParam())
			} else if out := FormatClaudeWebSearchResultBlock(v); out != "" {
				webSearchTextFallback = append(webSearchTextFallback, out)
			}
		case anthropic.ToolUseBlock:
			if _, ok := useIDs[v.ID]; ok {
				blocks = append(blocks, block.ToParam())
			}
		case anthropic.ThinkingBlock, anthropic.RedactedThinkingBlock:
			// Passed back unchanged (signature included), in their original position.
			if replayThinking {
				blocks = append(blocks, block.ToParam())
			}
		}
	}

	if len(blocks) == 0 {
		return
	}
	params.Messages = append(params.Messages, anthropic.MessageParam{
		Role:    anthropic.MessageParamRoleAssistant,
		Content: blocks,
	})
	if len(webSearchTextFallback) > 0 {
		appendClaudeInLoopWebSearchContextText(params, ClaudeInLoopWebSearchContextHeader+strings.Join(webSearchTextFallback, "\n\n"))
	}
}

func appendClaudeToolResultImages(params *anthropic.MessageNewParams, results []ToolResult) {
	if params == nil {
		return
	}
	for _, r := range results {
		blocks := claudeImageBlocksFromUserImages(r.Images, GeneratedToolImageCaption)
		if len(blocks) == 0 {
			continue
		}
		params.Messages = append(params.Messages, anthropic.NewUserMessage(blocks...))
	}
}

func appendClaudeBetaToolResultImages(params *anthropic.BetaMessageNewParams, results []ToolResult) {
	if params == nil {
		return
	}
	for _, r := range results {
		blocks := claudeBetaImageBlocksFromUserImages(r.Images, GeneratedToolImageCaption)
		if len(blocks) == 0 {
			continue
		}
		params.Messages = append(params.Messages, anthropic.NewBetaUserMessage(blocks...))
	}
}

func claudeBetaImageBlocksFromUserImages(images []UserMessageImage, leadingText string) []anthropic.BetaContentBlockParamUnion {
	var imageBlocks []anthropic.BetaContentBlockParamUnion
	for _, im := range images {
		if len(im.RawBytes) == 0 {
			continue
		}
		mt := im.MediaType
		if strings.TrimSpace(mt) == "" {
			mt = "image/jpeg"
		}
		imageBlocks = append(imageBlocks, anthropic.NewBetaImageBlock(anthropic.BetaBase64ImageSourceParam{
			Data:      encodeImageBase64(im.RawBytes),
			MediaType: anthropic.BetaBase64ImageSourceMediaType(mt),
		}))
	}
	if len(imageBlocks) == 0 {
		return nil
	}
	blocks := make([]anthropic.BetaContentBlockParamUnion, 0, len(imageBlocks)+1)
	if t := strings.TrimSpace(leadingText); t != "" {
		blocks = append(blocks, anthropic.NewBetaTextBlock(t))
	}
	return append(blocks, imageBlocks...)
}

// BuildClaudeBetaMCPParams converts standard MessageNewParams + an MCP config into
// BetaMessageNewParams. Exported so subagent tooling can use it without going through the adapter.
func BuildClaudeBetaMCPParams(params anthropic.MessageNewParams, mcpConfig *ClaudeMCPConfig) (anthropic.BetaMessageNewParams, error) {
	return buildClaudeBetaMCPParams(params, mcpConfig)
}

func buildClaudeBetaMCPParams(params anthropic.MessageNewParams, mcpConfig *ClaudeMCPConfig) (anthropic.BetaMessageNewParams, error) {
	// Sampling knobs (temperature, top_k, top_p) are deliberately not carried over: requests
	// never set them (see docs/ARCHITECTURE_SUMMARY.md, "No sampling knobs").
	out := anthropic.BetaMessageNewParams{
		MaxTokens:     params.MaxTokens,
		Model:         params.Model,
		InferenceGeo:  params.InferenceGeo,
		StopSequences: append([]string(nil), params.StopSequences...),
	}

	if err := copyViaJSON("messages", params.Messages, &out.Messages); err != nil {
		return out, err
	}
	if err := copyViaJSON("system", params.System, &out.System); err != nil {
		return out, err
	}
	betaTools, err := convertClaudeToolUnionsToBeta(params.Tools)
	if err != nil {
		return out, err
	}
	out.Tools = betaTools
	if err := copyViaJSON("container", params.Container, &out.Container); err != nil {
		return out, err
	}
	if err := copyViaJSON("cache_control", params.CacheControl, &out.CacheControl); err != nil {
		return out, err
	}
	if err := copyViaJSON("metadata", params.Metadata, &out.Metadata); err != nil {
		return out, err
	}
	if err := copyViaJSON("output_config", params.OutputConfig, &out.OutputConfig); err != nil {
		return out, err
	}
	if err := copyViaJSON("service_tier", params.ServiceTier, &out.ServiceTier); err != nil {
		return out, err
	}
	if err := copyViaJSONIfPresent("thinking", params.Thinking, &out.Thinking); err != nil {
		return out, err
	}
	if err := copyViaJSONIfPresent("tool_choice", params.ToolChoice, &out.ToolChoice); err != nil {
		return out, err
	}

	out.Betas = append(out.Betas, anthropic.AnthropicBetaMCPClient2025_11_20)
	out.MCPServers = append(out.MCPServers, mcpConfig.Servers...)
	out.Tools = append(out.Tools, mcpConfig.Toolsets...)
	// ToolInputSchemaParam stores the top-level additionalProperties in ExtraFields
	// (json:"-"), which does not survive conversion into BetaToolInputSchemaParam, so it is
	// set again here. Nested object schemas are closed only for strict tools, matching
	// ClaudeFunctionTool: non-strict tools (MCP tools among them) keep free-form maps open.
	patchBetaToolsInputSchemaAdditionalProperties(out.Tools)
	return out, nil
}

// convertClaudeToolUnionsToBeta converts tools without json.Marshal/Unmarshal on the whole slice.
// A full JSON round-trip stashes unknown keys on SDK paramObj metadata and nested structs; the beta
// API then rejects payloads (e.g. input_schema on web_search, or extra fields under user_location).
func convertClaudeToolUnionsToBeta(in []anthropic.ToolUnionParam) ([]anthropic.BetaToolUnionParam, error) {
	out := make([]anthropic.BetaToolUnionParam, 0, len(in))
	for i := range in {
		b, err := convertOneToolUnionToBeta(in[i])
		if err != nil {
			return nil, fmt.Errorf("tools[%d]: %w", i, err)
		}
		out = append(out, b)
	}
	return out, nil
}

func convertOneToolUnionToBeta(u anthropic.ToolUnionParam) (anthropic.BetaToolUnionParam, error) {
	if u.OfTool != nil {
		bp, err := toolParamToBeta(u.OfTool)
		if err != nil {
			return anthropic.BetaToolUnionParam{}, err
		}
		return anthropic.BetaToolUnionParam{OfTool: &bp}, nil
	}
	if u.OfWebSearchTool20250305 != nil {
		return webSearchTool20250305ToBeta(u.OfWebSearchTool20250305), nil
	}
	return anthropic.BetaToolUnionParam{}, fmt.Errorf("unsupported ToolUnionParam variant for beta MCP (add explicit conversion)")
}

func toolParamToBeta(tp *anthropic.ToolParam) (anthropic.BetaToolParam, error) {
	var betaSchema anthropic.BetaToolInputSchemaParam
	if err := copyViaJSON("input_schema", tp.InputSchema, &betaSchema); err != nil {
		return anthropic.BetaToolParam{}, err
	}
	patchBetaToolInputSchema(&betaSchema, tp.Strict.Valid() && tp.Strict.Value)
	return anthropic.BetaToolParam{
		InputSchema:         betaSchema,
		Name:                tp.Name,
		EagerInputStreaming: tp.EagerInputStreaming,
		DeferLoading:        tp.DeferLoading,
		Description:         tp.Description,
		Strict:              tp.Strict,
		Type:                anthropic.BetaToolType(tp.Type),
		AllowedCallers:      append([]string(nil), tp.AllowedCallers...),
		CacheControl:        cacheControlEphemeralToBeta(tp.CacheControl),
		InputExamples:       slices.Clone(tp.InputExamples),
	}, nil
}

func webSearchTool20250305ToBeta(ws *anthropic.WebSearchTool20250305Param) anthropic.BetaToolUnionParam {
	return anthropic.BetaToolUnionParam{
		OfWebSearchTool20250305: &anthropic.BetaWebSearchTool20250305Param{
			MaxUses:        ws.MaxUses,
			DeferLoading:   ws.DeferLoading,
			Strict:         ws.Strict,
			AllowedDomains: append([]string(nil), ws.AllowedDomains...),
			BlockedDomains: append([]string(nil), ws.BlockedDomains...),
			AllowedCallers: append([]string(nil), ws.AllowedCallers...),
			CacheControl:   cacheControlEphemeralToBeta(ws.CacheControl),
			UserLocation:   userLocationToBeta(ws.UserLocation),
			Name:           ws.Name,
			Type:           ws.Type,
		},
	}
}

func cacheControlEphemeralToBeta(c anthropic.CacheControlEphemeralParam) anthropic.BetaCacheControlEphemeralParam {
	return anthropic.BetaCacheControlEphemeralParam{
		TTL:  anthropic.BetaCacheControlEphemeralTTL(c.TTL),
		Type: c.Type,
	}
}

func userLocationToBeta(u anthropic.UserLocationParam) anthropic.BetaUserLocationParam {
	return anthropic.BetaUserLocationParam{
		City:     u.City,
		Country:  u.Country,
		Region:   u.Region,
		Timezone: u.Timezone,
		Type:     u.Type,
	}
}

func patchBetaToolsInputSchemaAdditionalProperties(tools []anthropic.BetaToolUnionParam) {
	for i := range tools {
		t := tools[i].OfTool
		if t == nil {
			continue
		}
		patchBetaToolInputSchema(&t.InputSchema, t.Strict.Valid() && t.Strict.Value)
	}
}

func patchBetaToolInputSchema(schema *anthropic.BetaToolInputSchemaParam, strict bool) {
	if schema == nil {
		return
	}
	if schema.ExtraFields == nil {
		schema.ExtraFields = make(map[string]any)
	}
	schema.ExtraFields["additionalProperties"] = false
	if strict && schema.Properties != nil {
		schema.Properties = ensureObjectSchemaAdditionalProperties(schema.Properties)
	}
}

// closeObjectSchemaProperties returns a copy of a properties map (name → schema) with
// ensureObjectSchemaAdditionalProperties applied to each schema. It copies rather than
// mutating because callers pass maps owned by shared package-level tool specs. A nil
// map comes back empty, not nil, so input_schema always encodes "properties": {}.
func closeObjectSchemaProperties(properties map[string]interface{}) map[string]interface{} {
	out := make(map[string]interface{}, len(properties))
	for name, schema := range properties {
		out[name] = ensureObjectSchemaAdditionalProperties(schema)
	}
	return out
}

// ensureObjectSchemaAdditionalProperties walks a JSON-schema-shaped value and sets
// additionalProperties: false on every object schema (type "object"), including nested
// properties/items/anyOf/oneOf, matching Anthropic beta tool validation.
func ensureObjectSchemaAdditionalProperties(v any) any {
	switch val := v.(type) {
	case map[string]interface{}:
		out := make(map[string]interface{}, len(val))
		for k, inner := range val {
			out[k] = ensureObjectSchemaAdditionalProperties(inner)
		}
		if typ, ok := out["type"].(string); ok && typ == "object" {
			out["additionalProperties"] = false
		}
		return out
	case []interface{}:
		out := make([]interface{}, len(val))
		for i, inner := range val {
			out[i] = ensureObjectSchemaAdditionalProperties(inner)
		}
		return out
	default:
		return v
	}
}

func copyViaJSON[S any, D any](field string, src S, dst *D) error {
	raw, err := json.Marshal(src)
	if err != nil {
		return fmt.Errorf("marshal %s: %w", field, err)
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("unmarshal %s: %w", field, err)
	}
	return nil
}

func copyViaJSONIfPresent[S any, D any](field string, src S, dst *D) error {
	raw, err := json.Marshal(src)
	if err != nil {
		return fmt.Errorf("marshal %s: %w", field, err)
	}
	// Anthropic union params marshal to {} when unset; skip in that case.
	if string(raw) == "{}" || string(raw) == "null" {
		return nil
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("unmarshal %s: %w", field, err)
	}
	return nil
}

// ScopeTools implements ToolScoper. The beta MCP path builds its tool list once from the scoped
// set at construction and is left as is.
// AddClaudeTools implements ClaudeToolAdder. The beta MCP connector mode sends no function tool
// list of its own to scope, so it takes none.
func (a *ClaudeAdapter) AddClaudeTools(tools []anthropic.ToolUnionParam) bool {
	if a.useBetaMCP {
		return false
	}
	a.tools.add(tools)
	return true
}

func (a *ClaudeAdapter) ScopeTools(hidden func(name string) bool) {
	if a.useBetaMCP {
		return
	}
	a.params.Tools = a.tools.scope(hidden)
}
