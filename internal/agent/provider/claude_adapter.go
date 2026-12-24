package provider

import (
	"context"
	"fmt"
	"go.uber.org/zap"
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
	provider *ClaudeProvider
	params   anthropic.MessageNewParams
	tools    scopedToolList[anthropic.ToolUnionParam]

	// webSearchCompleted counts assistant-side web_search_tool_result blocks seen this turn.
	webSearchCompleted int
	rawMessages        []*anthropic.Message
	textDeltaHandler   func(delta string)

	// reasoning collects thinking blocks from every call this turn.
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
	// lastFinal is the most recent final reply, which ContinueWith records.
	lastFinal *anthropic.Message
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
	if a.lastFinal != nil {
		appendClaudeAssistantTurn(&a.params, a.lastFinal, nil, a.replayThinking)
		a.lastFinal = nil
	}
	a.params.Messages = append(a.params.Messages, anthropic.NewUserMessage(anthropic.NewTextBlock(text)))
}

// NewClaudeAdapter constructs a ClaudeAdapter from pre-built MessageNewParams.
// It appends the standard agent tool list and, when toolsEnabled, the native
// web-search tool.
// disabledTools, if non-nil, removes tools whose names appear in the set.
// The caller is responsible for system, model, and message history in params.
func NewClaudeAdapter(provider *ClaudeProvider, params anthropic.MessageNewParams, functionTools []anthropic.ToolUnionParam, webSearchEnabled bool, disabledTools map[string]bool) *ClaudeAdapter {
	for _, t := range functionTools {
		if disabledTools[claudeToolName(t)] {
			continue
		}
		params.Tools = append(params.Tools, t)
	}
	if webSearchEnabled {
		params.Tools = append(params.Tools, claudeWebSearchTool)
	}
	return &ClaudeAdapter{
		provider: provider,
		params:   params,
		tools:    claudeScopedTools(params.Tools),
	}
}

// Call makes one Messages API request. It returns a final GenerateResponse when
// the model produces a text answer, or a non-empty []ToolUse when tools are
// requested (GenerateResponse is nil in that case).
func (a *ClaudeAdapter) Call(ctx context.Context) (*GenerateResponse, []ToolUse, error) {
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

// callMessages issues one Messages call (streaming when a delta handler is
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

// SetReasoningStream streams thinking deltas live on streaming calls (z.ai GLM; native
// Anthropic never enables thinking). Implements ReasoningStreamer.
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
// properties/items/anyOf/oneOf, matching Anthropic's tool validation.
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

// AddClaudeTools implements ClaudeToolAdder.
func (a *ClaudeAdapter) AddClaudeTools(tools []anthropic.ToolUnionParam) bool {
	a.tools.add(tools)
	return true
}

// ScopeTools implements ToolScoper.
func (a *ClaudeAdapter) ScopeTools(hidden func(name string) bool) {
	a.params.Tools = a.tools.scope(hidden)
}
