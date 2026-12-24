package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	anthropic "github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"
	"github.com/tidwall/gjson"
	"go.uber.org/zap"
)

// ClaudeProvider wraps the Anthropic Messages API and exposes the same utility
// methods (CountTokens, SelectCarryOverTurns) used by the rest of the agent.
type ClaudeProvider struct {
	client       *anthropic.Client
	tokenCounter *TokenCounter
	tel          *telemetry.Telemetry
	// providerName is the gen_ai.provider.name on this provider's metrics: anthropic for
	// the real API, zai for a custom base URL (the only one in use is z.ai's).
	providerName string
}

// DefaultZAIBaseURL is z.ai's Anthropic-compatible Messages API base URL, used for
// GLM models. z.ai mirrors the Anthropic API shape so the Claude path is reused
// wholesale; only the base URL + key differ.
const DefaultZAIBaseURL = "https://api.z.ai/api/anthropic"

// NewClaudeProvider creates a ClaudeProvider backed by the given Anthropic API key.
// httpClient overrides the SDK's default HTTP client when non-nil; mock mode
// passes DenyNetworkHTTPClient() so no provider call can leave the process.
func NewClaudeProvider(apiKey string, tel *telemetry.Telemetry, httpClient *http.Client) *ClaudeProvider {
	return NewClaudeProviderWithBaseURL(apiKey, "", tel, httpClient)
}

// NewClaudeProviderWithBaseURL creates a ClaudeProvider that speaks the Anthropic
// Messages API but optionally points at a different base URL. This is how z.ai
// GLM models are served: z.ai exposes an Anthropic-compatible endpoint, so the
// entire Claude rendering/adapter path is reused with only the base URL + key
// swapped. Pass baseURL="" for the real Anthropic API.
func NewClaudeProviderWithBaseURL(apiKey, baseURL string, tel *telemetry.Telemetry, httpClient *http.Client) *ClaudeProvider {
	opts := []option.RequestOption{
		option.WithAPIKey(apiKey),
		// 2 retries = 3 total attempts with SDK-managed exponential back-off
		// for 429/500/529 responses. Streaming calls turn this off per request
		// and retry in retryLLMCall instead, so there is only one layer.
		option.WithMaxRetries(2),
		option.WithMiddleware(StopFutileRetries),
	}
	if strings.TrimSpace(baseURL) != "" {
		opts = append(opts, option.WithBaseURL(baseURL))
	}
	if httpClient != nil {
		opts = append(opts, option.WithHTTPClient(httpClient))
	}
	client := anthropic.NewClient(opts...)
	providerName := telemetry.DependencyAnthropic
	if strings.TrimSpace(baseURL) != "" {
		providerName = telemetry.DependencyZAI
	}
	return &ClaudeProvider{
		client:       &client,
		tokenCounter: NewTokenCounter(),
		tel:          tel,
		providerName: providerName,
	}
}

// claudeTotalInputTokens returns the full prompt-side token count for an Anthropic
// response. Anthropic reports Usage.InputTokens as the *uncached* portion only; the
// cached prefix (prompt caching) is split out into CacheReadInputTokens and
// CacheCreationInputTokens. Summing all three yields the true input size, matching
// what OpenAI already reports in a single field. Without this, chats that hit the
// cache (the common case, since we cache the system/checkpoint/scratchpad/history
// prefix) under-report input tokens by the entire cached prefix.
func claudeTotalInputTokens(u anthropic.Usage) int64 {
	return u.InputTokens + u.CacheReadInputTokens + u.CacheCreationInputTokens
}

// claudeBetaTotalInputTokens is the beta-Messages equivalent of claudeTotalInputTokens.
func claudeBetaTotalInputTokens(u anthropic.BetaUsage) int64 {
	return u.InputTokens + u.CacheReadInputTokens + u.CacheCreationInputTokens
}

// anthropicUsageInputTokens returns the prompt-side token count from an Anthropic
// Usage block. z.ai's Anthropic-compatible GLM endpoint sometimes reports OpenAI-style
// field names (prompt_tokens) that the SDK does not map into InputTokens.
func anthropicUsageInputTokens(u anthropic.Usage) int64 {
	if total := claudeTotalInputTokens(u); total > 0 {
		return total
	}
	raw := u.RawJSON()
	if raw == "" {
		return 0
	}
	if v := gjson.Get(raw, "prompt_tokens").Int(); v > 0 {
		return v
	}
	return gjson.Get(raw, "input_tokens").Int() +
		gjson.Get(raw, "cache_read_input_tokens").Int() +
		gjson.Get(raw, "cache_creation_input_tokens").Int()
}

// anthropicUsageOutputTokens returns completion tokens, with a RawJSON fallback for
// OpenAI-style completion_tokens on compatible shims such as z.ai GLM.
func anthropicUsageOutputTokens(u anthropic.Usage) int64 {
	if u.OutputTokens > 0 {
		return u.OutputTokens
	}
	raw := u.RawJSON()
	if raw == "" {
		return 0
	}
	if v := gjson.Get(raw, "output_tokens").Int(); v > 0 {
		return v
	}
	return gjson.Get(raw, "completion_tokens").Int()
}

func anthropicBetaUsageInputTokens(u anthropic.BetaUsage) int64 {
	if total := claudeBetaTotalInputTokens(u); total > 0 {
		return total
	}
	raw := u.RawJSON()
	if raw == "" {
		return 0
	}
	if v := gjson.Get(raw, "prompt_tokens").Int(); v > 0 {
		return v
	}
	return gjson.Get(raw, "input_tokens").Int() +
		gjson.Get(raw, "cache_read_input_tokens").Int() +
		gjson.Get(raw, "cache_creation_input_tokens").Int()
}

func anthropicBetaUsageOutputTokens(u anthropic.BetaUsage) int64 {
	if u.OutputTokens > 0 {
		return u.OutputTokens
	}
	raw := u.RawJSON()
	if raw == "" {
		return 0
	}
	if v := gjson.Get(raw, "output_tokens").Int(); v > 0 {
		return v
	}
	return gjson.Get(raw, "completion_tokens").Int()
}

// anthropicStreamUsage preserves usage emitted on individual stream events.
// Anthropic's SDK accumulates only message_delta.output_tokens; compatible APIs
// such as z.ai can instead send prompt_tokens/completion_tokens in the event
// usage object, which would otherwise be lost before the final Message exists.
type anthropicStreamUsage struct {
	inputTokens  int64
	outputTokens int64
}

func (u *anthropicStreamUsage) observe(rawEvent string) {
	usage := gjson.Get(rawEvent, "usage")
	if !usage.Exists() {
		usage = gjson.Get(rawEvent, "message.usage")
	}
	if !usage.Exists() {
		return
	}

	if input := anthropicRawUsageInputTokens(usage); input > 0 {
		u.inputTokens = input
	}
	if output := anthropicRawUsageOutputTokens(usage); output > 0 {
		u.outputTokens = output
	}
}

func anthropicRawUsageInputTokens(usage gjson.Result) int64 {
	if prompt := usage.Get("prompt_tokens").Int(); prompt > 0 {
		return prompt
	}
	return usage.Get("input_tokens").Int() +
		usage.Get("cache_read_input_tokens").Int() +
		usage.Get("cache_creation_input_tokens").Int()
}

func anthropicRawUsageOutputTokens(usage gjson.Result) int64 {
	if output := usage.Get("output_tokens").Int(); output > 0 {
		return output
	}
	return usage.Get("completion_tokens").Int()
}

func (u anthropicStreamUsage) apply(usage *anthropic.Usage) {
	if usage == nil {
		return
	}
	if claudeTotalInputTokens(*usage) == 0 && u.inputTokens > 0 {
		usage.InputTokens = u.inputTokens
	}
	if usage.OutputTokens == 0 && u.outputTokens > 0 {
		usage.OutputTokens = u.outputTokens
	}
}

func (u anthropicStreamUsage) applyBeta(usage *anthropic.BetaUsage) {
	if usage == nil {
		return
	}
	if claudeBetaTotalInputTokens(*usage) == 0 && u.inputTokens > 0 {
		usage.InputTokens = u.inputTokens
	}
	if usage.OutputTokens == 0 && u.outputTokens > 0 {
		usage.OutputTokens = u.outputTokens
	}
}

// startCall starts the metrics for one logical Messages API call.
func (c *ClaudeProvider) startCall(ctx context.Context, model string) *genAICall {
	name := telemetry.DependencyAnthropic
	var tel *telemetry.Telemetry
	if c != nil {
		tel = c.tel
		if c.providerName != "" {
			name = c.providerName
		}
	}
	return startGenAICall(ctx, tel, name, model, genAIOpChat)
}

// zapLog returns the configured logger, or a no-op logger when telemetry is nil (e.g. tests).
func (c *ClaudeProvider) zapLog() *zap.Logger {
	if c != nil && c.tel != nil && c.tel.Logger != nil {
		return c.tel.Logger
	}
	return zap.NewNop()
}

// recordRetry counts an adapter-level fallback (e.g. the truncation fallback) for model.
func (c *ClaudeProvider) recordRetry(ctx context.Context, model, reason string) {
	c.startCall(ctx, model).retry(reason)
}

// messagesNew is the single entry point for non-streaming Messages API HTTP calls; records
// the call's duration and token usage metrics.
func (c *ClaudeProvider) messagesNew(ctx context.Context, params anthropic.MessageNewParams) (msg *anthropic.Message, err error) {
	call := c.startCall(ctx, string(params.Model))
	defer func() { call.end(err) }()
	msg, err = c.client.Messages.New(ctx, params)
	if err != nil {
		return nil, err
	}
	recordClaudeOutcome(call, anthropicUsage(msg.Usage), string(msg.StopReason))
	return msg, nil
}

// betaMessagesNew is the single entry point for non-streaming Beta Messages API HTTP calls;
// records the call's duration and token usage metrics.
func (c *ClaudeProvider) betaMessagesNew(ctx context.Context, params anthropic.BetaMessageNewParams) (msg *anthropic.BetaMessage, err error) {
	call := c.startCall(ctx, string(params.Model))
	defer func() { call.end(err) }()
	msg, err = c.client.Beta.Messages.New(ctx, params)
	if err != nil {
		return nil, err
	}
	recordClaudeOutcome(call, anthropicBetaUsage(msg.Usage), string(msg.StopReason))
	return msg, nil
}

// recordClaudeOutcome records a successful response's token usage, and a safety block when
// the model stopped with a refusal.
func recordClaudeOutcome(call *genAICall, usage genAIUsage, stopReason string) {
	call.recordUsage(usage)
	if stopReason == string(anthropic.StopReasonRefusal) {
		call.blocked()
	}
}

// messagesNewStreaming streams one Messages API attempt. call (may be nil) gets the attempt's
// time to first token and, on success, its token usage; retryLLMCall ends it.
func (c *ClaudeProvider) messagesNewStreaming(
	ctx context.Context,
	params anthropic.MessageNewParams,
	onTextDelta func(delta string),
	onThinkingDelta func(delta string),
	call *genAICall,
) (*anthropic.Message, bool, error) {
	call.beginAttempt()
	stream := c.client.Messages.NewStreaming(ctx, params, option.WithMaxRetries(sdkNoRetries))
	defer stream.Close()

	var (
		finalMsg     anthropic.Message
		deltaEmitted bool
		streamUsage  anthropicStreamUsage
		cutInputErr  error
	)
	for stream.Next() {
		ev := stream.Current()
		streamUsage.observe(ev.RawJSON())
		if err := finalMsg.Accumulate(ev); err != nil {
			if !emptyCutToolInput(&finalMsg, ev) {
				return nil, deltaEmitted, err
			}
			// Whether this is a truncation is only known once message_delta brings the stop reason.
			cutInputErr = err
		}
		if handleClaudeTextDeltaEvent(ev, onTextDelta) {
			deltaEmitted = true
		}
		handleClaudeThinkingDeltaEvent(ev, onThinkingDelta)
		if claudeEventHasOutput(ev) {
			call.firstToken()
		}
	}

	if err := stream.Err(); err != nil {
		if errors.Is(err, context.Canceled) {
			streamUsage.apply(&finalMsg.Usage)
			return nil, deltaEmitted, WrapCanceledWithUsage(err, CancelUsage{
				InputTokens:  anthropicUsageInputTokens(finalMsg.Usage),
				OutputTokens: anthropicUsageOutputTokens(finalMsg.Usage),
				Available:    true,
				Source:       "claude_stream_usage",
			})
		}
		return nil, deltaEmitted, classifyAnthropicStreamError(err)
	}
	if finalMsg.ID == "" {
		return nil, deltaEmitted, fmt.Errorf("stream finished without message_start event")
	}
	if cutInputErr != nil && finalMsg.StopReason != anthropic.StopReasonMaxTokens {
		return nil, deltaEmitted, cutInputErr
	}
	streamUsage.apply(&finalMsg.Usage)
	recordClaudeOutcome(call, anthropicUsage(finalMsg.Usage), string(finalMsg.StopReason))
	return &finalMsg, deltaEmitted, nil
}

// emptyCutToolInput replaces the input of the block that ev closes with an empty object when that
// block is a tool call whose input is not complete JSON, and reports whether it did. A reply that
// reaches max_tokens inside a tool call ends that way, and the SDK cannot accumulate such a block.
// The rest of the message is still good: its text, its finished tool calls, and the usage and stop
// reason yet to come. ClaudeAdapter.Call then takes the call out (dropCutToolCall).
func emptyCutToolInput(msg *anthropic.Message, ev anthropic.MessageStreamEventUnion) bool {
	if ev.Type != "content_block_stop" || len(msg.Content) == 0 {
		return false
	}
	block := &msg.Content[len(msg.Content)-1]
	if !isClaudeToolCall(*block) || json.Valid(block.Input) {
		return false
	}
	block.Input = json.RawMessage(`{}`)
	return true
}

// dropCutToolCall removes a tool call the output limit cut off from the end of msg and returns its
// name, or "" when there is none. Such a call has an empty input: emptyCutToolInput left it so, or
// the limit came before any input. It must not run, as the model never finished asking for it.
func dropCutToolCall(msg *anthropic.Message) string {
	if msg == nil || msg.StopReason != anthropic.StopReasonMaxTokens || len(msg.Content) == 0 {
		return ""
	}
	last := len(msg.Content) - 1
	block := msg.Content[last]
	if !isClaudeToolCall(block) || strings.TrimSpace(string(block.Input)) != "{}" {
		return ""
	}
	msg.Content = msg.Content[:last]
	return block.Name
}

func isClaudeToolCall(block anthropic.ContentBlockUnion) bool {
	return block.Type == "tool_use" || block.Type == "server_tool_use"
}

// betaMessagesNewStreaming is messagesNewStreaming for the Beta Messages API.
func (c *ClaudeProvider) betaMessagesNewStreaming(
	ctx context.Context,
	params anthropic.BetaMessageNewParams,
	onTextDelta func(delta string),
	call *genAICall,
) (*anthropic.BetaMessage, bool, error) {
	call.beginAttempt()
	stream := c.client.Beta.Messages.NewStreaming(ctx, params, option.WithMaxRetries(sdkNoRetries))
	defer stream.Close()

	var (
		finalMsg     anthropic.BetaMessage
		deltaEmitted bool
		streamUsage  anthropicStreamUsage
	)
	for stream.Next() {
		ev := stream.Current()
		streamUsage.observe(ev.RawJSON())
		if err := finalMsg.Accumulate(ev); err != nil {
			return nil, deltaEmitted, err
		}
		if handleClaudeBetaTextDeltaEvent(ev, onTextDelta) {
			deltaEmitted = true
		}
		if claudeBetaEventHasOutput(ev) {
			call.firstToken()
		}
	}

	if err := stream.Err(); err != nil {
		if errors.Is(err, context.Canceled) {
			streamUsage.applyBeta(&finalMsg.Usage)
			return nil, deltaEmitted, WrapCanceledWithUsage(err, CancelUsage{
				InputTokens:  anthropicBetaUsageInputTokens(finalMsg.Usage),
				OutputTokens: anthropicBetaUsageOutputTokens(finalMsg.Usage),
				Available:    true,
				Source:       "claude_beta_stream_usage",
			})
		}
		return nil, deltaEmitted, classifyAnthropicStreamError(err)
	}
	if finalMsg.ID == "" {
		return nil, deltaEmitted, fmt.Errorf("beta stream finished without message_start event")
	}
	streamUsage.applyBeta(&finalMsg.Usage)
	recordClaudeOutcome(call, anthropicBetaUsage(finalMsg.Usage), string(finalMsg.StopReason))
	return &finalMsg, deltaEmitted, nil
}

// Call sends a single Messages API request. Retry handling (429/500/529) is
// delegated to the Anthropic SDK via WithMaxRetries in NewClaudeProvider.
func (c *ClaudeProvider) Call(ctx context.Context, params anthropic.MessageNewParams) (*anthropic.Message, error) {
	return c.messagesNew(ctx, params)
}

// CallBeta sends a single Beta Messages API request.
func (c *ClaudeProvider) CallBeta(ctx context.Context, params anthropic.BetaMessageNewParams) (*anthropic.BetaMessage, error) {
	return c.betaMessagesNew(ctx, params)
}

// CallWithRetryStreaming calls the streaming Messages API and forwards text deltas to onTextDelta.
// If a retryable error occurs after at least one delta was emitted, it returns immediately to avoid
// duplicate persisted chunks.
func (c *ClaudeProvider) CallWithRetryStreaming(
	ctx context.Context,
	params anthropic.MessageNewParams,
	onTextDelta func(delta string),
) (*anthropic.Message, error) {
	return c.CallWithRetryStreamingReasoning(ctx, params, onTextDelta, ReasoningStream{})
}

// CallWithRetryStreamingReasoning is CallWithRetryStreaming that also forwards
// thinking deltas to reasoning.OnDelta. The retry loop only refuses to retry once
// *text* has streamed, so a transient failure mid-thinking is still retried; in that
// case reasoning.OnReset fires before the next attempt so the consumer drops the
// abandoned attempt's partial thinking instead of showing it twice.
func (c *ClaudeProvider) CallWithRetryStreamingReasoning(
	ctx context.Context,
	params anthropic.MessageNewParams,
	onTextDelta func(delta string),
	reasoning ReasoningStream,
) (*anthropic.Message, error) {
	onThinking, beforeAttempt := retryAwareThinking(reasoning)
	call := c.startCall(ctx, string(params.Model))
	return retryLLMCall(ctx, call, c.zapLog(), func(ctx context.Context) (*anthropic.Message, bool, error) {
		beforeAttempt()
		return c.messagesNewStreaming(ctx, params, onTextDelta, onThinking, call)
	})
}

// retryAwareThinking adapts reasoning for a retry loop: onThinking forwards deltas
// (nil when nobody listens), and beforeAttempt — called at the top of every attempt —
// fires OnReset if the previous attempt streamed any thinking.
func retryAwareThinking(reasoning ReasoningStream) (onThinking func(string), beforeAttempt func()) {
	streamed := false
	if reasoning.OnDelta != nil {
		onThinking = func(d string) {
			streamed = true
			reasoning.OnDelta(d)
		}
	}
	beforeAttempt = func() {
		if !streamed {
			return
		}
		streamed = false
		if reasoning.OnReset != nil {
			reasoning.OnReset()
		}
	}
	return onThinking, beforeAttempt
}

// CallBetaWithRetryStreaming calls the beta streaming Messages API and forwards text deltas to onTextDelta.
// If a retryable error occurs after at least one delta was emitted, it returns immediately to avoid
// duplicate persisted chunks.
func (c *ClaudeProvider) CallBetaWithRetryStreaming(
	ctx context.Context,
	params anthropic.BetaMessageNewParams,
	onTextDelta func(delta string),
) (*anthropic.BetaMessage, error) {
	call := c.startCall(ctx, string(params.Model))
	return retryLLMCall(ctx, call, c.zapLog(), func(ctx context.Context) (*anthropic.BetaMessage, bool, error) {
		return c.betaMessagesNewStreaming(ctx, params, onTextDelta, call)
	})
}

// claudeEventHasOutput reports whether a stream event carries model output (text or thinking),
// which marks the time to first token.
func claudeEventHasOutput(ev anthropic.MessageStreamEventUnion) bool {
	contentDelta, ok := ev.AsAny().(anthropic.ContentBlockDeltaEvent)
	if !ok {
		return false
	}
	switch d := contentDelta.Delta.AsAny().(type) {
	case anthropic.TextDelta:
		return d.Text != ""
	case anthropic.ThinkingDelta:
		return d.Thinking != ""
	}
	return false
}

// claudeBetaEventHasOutput is claudeEventHasOutput for Beta stream events.
func claudeBetaEventHasOutput(ev anthropic.BetaRawMessageStreamEventUnion) bool {
	contentDelta, ok := ev.AsAny().(anthropic.BetaRawContentBlockDeltaEvent)
	if !ok {
		return false
	}
	switch d := contentDelta.Delta.AsAny().(type) {
	case anthropic.BetaTextDelta:
		return d.Text != ""
	case anthropic.BetaThinkingDelta:
		return d.Thinking != ""
	}
	return false
}

func handleClaudeTextDeltaEvent(ev anthropic.MessageStreamEventUnion, onTextDelta func(delta string)) bool {
	if onTextDelta == nil {
		return false
	}
	contentDelta, ok := ev.AsAny().(anthropic.ContentBlockDeltaEvent)
	if !ok {
		return false
	}
	textDelta, ok := contentDelta.Delta.AsAny().(anthropic.TextDelta)
	if !ok || textDelta.Text == "" {
		return false
	}
	onTextDelta(textDelta.Text)
	return true
}

// handleClaudeThinkingDeltaEvent forwards a thinking_delta's text to onThinkingDelta.
func handleClaudeThinkingDeltaEvent(ev anthropic.MessageStreamEventUnion, onThinkingDelta func(delta string)) {
	if onThinkingDelta == nil {
		return
	}
	contentDelta, ok := ev.AsAny().(anthropic.ContentBlockDeltaEvent)
	if !ok {
		return
	}
	if thinking, ok := contentDelta.Delta.AsAny().(anthropic.ThinkingDelta); ok && thinking.Thinking != "" {
		onThinkingDelta(thinking.Thinking)
	}
}

func handleClaudeBetaTextDeltaEvent(ev anthropic.BetaRawMessageStreamEventUnion, onTextDelta func(delta string)) bool {
	if onTextDelta == nil {
		return false
	}
	contentDelta, ok := ev.AsAny().(anthropic.BetaRawContentBlockDeltaEvent)
	if !ok {
		return false
	}
	textDelta, ok := contentDelta.Delta.AsAny().(anthropic.BetaTextDelta)
	if !ok || textDelta.Text == "" {
		return false
	}
	onTextDelta(textDelta.Text)
	return true
}

// ToGenerateResponse converts an Anthropic Message to the provider-agnostic
// GenerateResponse, extracting text content and token counts.
func (c *ClaudeProvider) ToGenerateResponse(msg *anthropic.Message) *GenerateResponse {
	resp := ClaudeGenerateResponse(
		msg.ID,
		anthropicUsageInputTokens(msg.Usage),
		anthropicUsageOutputTokens(msg.Usage),
		ExtractClaudeText(msg),
	)
	resp.StopReason = string(msg.StopReason)
	return resp
}

// BetaToGenerateResponse converts an Anthropic BetaMessage to the provider-agnostic GenerateResponse.
func (c *ClaudeProvider) BetaToGenerateResponse(msg *anthropic.BetaMessage) *GenerateResponse {
	resp := ClaudeGenerateResponse(
		msg.ID,
		anthropicBetaUsageInputTokens(msg.Usage),
		anthropicBetaUsageOutputTokens(msg.Usage),
		ExtractClaudeBetaText(msg),
	)
	resp.StopReason = string(msg.StopReason)
	return resp
}

// ExtractClaudeText concatenates all text blocks in the response content.
// Currently only returns TextBocks (assistant response), we might want to return tool use or non-text blocks in the future.
func ExtractClaudeText(msg *anthropic.Message) string {
	var parts []string
	for _, block := range msg.Content {
		if tb, ok := block.AsAny().(anthropic.TextBlock); ok && tb.Text != "" {
			parts = append(parts, tb.Text)
		}
	}
	return strings.Join(parts, "\n\n")
}

// ExtractClaudeThinking concatenates the thinking blocks in the response content.
// Native Anthropic turns carry none (we never enable thinking there); z.ai GLM always
// thinks, so this is where its reasoning chain lives. Redacted thinking is skipped —
// it is encrypted and has nothing to show.
func ExtractClaudeThinking(msg *anthropic.Message) string {
	if msg == nil {
		return ""
	}
	var parts []string
	for _, block := range msg.Content {
		if tb, ok := block.AsAny().(anthropic.ThinkingBlock); ok && strings.TrimSpace(tb.Thinking) != "" {
			parts = append(parts, tb.Thinking)
		}
	}
	return strings.Join(parts, "\n\n")
}

// claudeTruncatedWithoutText reports whether msg was cut off at the output cap before
// producing any reply text — the whole budget went to thinking or a (likely partial)
// tool call. Such a response is unusable as-is.
func claudeTruncatedWithoutText(msg *anthropic.Message) bool {
	return msg != nil && msg.StopReason == anthropic.StopReasonMaxTokens && strings.TrimSpace(ExtractClaudeText(msg)) == ""
}

// ExtractClaudeBetaText concatenates all text blocks in a beta response.
func ExtractClaudeBetaText(msg *anthropic.BetaMessage) string {
	if msg == nil {
		return ""
	}
	var parts []string
	for _, block := range msg.Content {
		if tb, ok := block.AsAny().(anthropic.BetaTextBlock); ok && tb.Text != "" {
			parts = append(parts, tb.Text)
		}
	}
	return strings.Join(parts, "\n\n")
}

// UnmarshalClaudeTextJSON decodes JSON from the assistant text blocks of msg into dst.
//
// With OutputConfig JSON-schema responses, the API still returns structured JSON
// inside standard text content blocks; anthropic.Message does not unmarshal that
// payload into application types for you—only the outer API envelope.
func UnmarshalClaudeTextJSON(msg *anthropic.Message, dst any) error {
	return json.Unmarshal([]byte(ExtractClaudeText(msg)), dst)
}

// CountTokens returns an approximate token count for the given text using the
// shared cl100k_base tokenizer. This is a best-effort approximation for Claude
// (which uses its own tokenizer) but is accurate enough for checkpointing heuristics.
func (c *ClaudeProvider) CountTokens(text string) (int, error) {
	return c.tokenCounter.CountTokens(text)
}

// SelectCarryOverTurns delegates to the shared TokenCounter to select the most
// recent user/assistant turn pairs that fit within maxTokens.
func (c *ClaudeProvider) SelectCarryOverTurns(recent []*models.ChatMessage, maxTurns, maxTokens int) [][2]*models.ChatMessage {
	return c.tokenCounter.SelectCarryOverTurns(recent, maxTurns, maxTokens)
}
