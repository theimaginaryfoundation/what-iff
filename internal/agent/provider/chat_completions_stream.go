package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/openai/openai-go/v3"
	"github.com/theimaginaryfoundation/what-iff/internal/openaierr"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"
	"github.com/tidwall/gjson"
)

// streamChatCompletion drives a streaming Chat Completions request, forwarding
// text deltas to onTextDelta as they arrive and accumulating the full response
// (content, tool calls, usage) so callers can treat the result exactly like a
// non-streaming ChatCompletion. Shared by all OpenAI-compatible providers
// (Gemini, Mistral, DeepSeek, Qwen, Xiaomi, Meta, Moonshot).
//
// It returns the accumulated completion or an error.
//
// No mid-stream retry guard is needed here, unlike the Claude and OpenAI
// Responses paths — those wrap their calls in application-level retry loops and
// carry a "delta already emitted" flag so a retry cannot re-send text the user
// has already seen. This path has no such loop. Its only retries come from
// openai-go's WithMaxRetries, and those are decided from the response status
// line and headers before any SSE body is read (shouldRetry inspects request
// replayability, a nil response, x-should-retry, and the status code — never
// the body), after which the loop exits and hands the raw response to the
// stream decoder. ssestream has no reconnect or resume logic of its own. So
// once a chunk has been delivered, nothing can re-issue the request.
//
// Pinned by TestStreamChatCompletion_DoesNotRetryAfterDeltasDelivered, which
// aborts a stream after real content and asserts the server saw exactly one
// request, with a sibling test proving the counter can observe a retry when the
// failure precedes the body. Verified against openai-go v3.29.0; an SDK bump
// that changed this would fail those tests rather than pass quietly.
func streamChatCompletion(
	ctx context.Context,
	client *openai.Client,
	params openai.ChatCompletionNewParams,
	onTextDelta func(delta string),
) (*openai.ChatCompletion, error) {
	return streamChatCompletionCapturing(ctx, client, params, chatCompletionStreamHooks{onTextDelta: onTextDelta})
}

// chatCompletionStreamHooks are the optional per-chunk callbacks for
// streamChatCompletionCapturing; nil hooks are skipped.
type chatCompletionStreamHooks struct {
	// onTextDelta receives incremental assistant content.
	onTextDelta func(delta string)
	// onToolCallDelta receives the raw JSON of each streamed tool-call delta (and its index).
	onToolCallDelta func(index int64, raw string)
	// onReasoningDelta receives incremental reasoning_content — the non-standard field
	// DeepSeek-style reasoning models (Xiaomi MiMo) stream their reasoning in.
	onReasoningDelta func(delta string)
	// parseContent, when set, reads a delta's content itself from the raw delta JSON, returning
	// its reply text and reasoning. For providers whose content is not always a string (Mistral
	// sends typed chunks while reasoning), which the SDK would decode as raw JSON text. The final
	// message's content is then rebuilt from the parsed text.
	parseContent func(rawDelta string) (text, reasoning string)
	// call, when set, is told about the first streamed output for time to first token.
	call *genAICall
}

// streamChatCompletionCapturing is streamChatCompletion with the full hook set.
// ChatCompletionAccumulator keeps only standard fields, so non-standard ones —
// Gemini's extra_content.google.thought_signature, which Google requires echoed
// back on the assistant tool-call turn, and MiMo's reasoning_content — are lost
// unless captured here from the raw delta.
func streamChatCompletionCapturing(
	ctx context.Context,
	client *openai.Client,
	params openai.ChatCompletionNewParams,
	hooks chatCompletionStreamHooks,
) (*openai.ChatCompletion, error) {
	// This helper always requests final usage because token accounting drives
	// usage metering and telemetry. OpenAI-compatible APIs send complete usage
	// only in the final empty chunk when explicitly requested. Providers that
	// omit it still produce a valid response with zero usage.
	params.StreamOptions.IncludeUsage = openai.Bool(true)
	stream := client.Chat.Completions.NewStreaming(ctx, params)
	defer stream.Close()

	acc := openai.ChatCompletionAccumulator{}
	// The accumulator SUMS chunk.Usage across every chunk (see
	// ChatCompletionAccumulator.accumulateDelta: `cc.Usage.X += chunk.Usage.X`).
	// That is correct for OpenAI, which reports usage only in the final chunk, but
	// wrong for providers whose OpenAI-compatible streaming repeats usage on every
	// chunk. Gemini emits a full, cumulative usage block on each SSE chunk, so the
	// summed total is inflated by roughly the chunk count (an 80k prompt reported as
	// 300k once the response is long enough). Capture the usage from the last chunk
	// that carries it and use that as the authoritative total instead of the sum.
	var finalUsage openai.CompletionUsage
	var sawUsage bool
	var parsedText strings.Builder
	toolCallSlots := map[int64]*toolCallSlotter{}
	for stream.Next() {
		chunk := stream.Current()
		for i := range chunk.Choices {
			slots := toolCallSlots[chunk.Choices[i].Index]
			if slots == nil {
				slots = newToolCallSlotter()
				toolCallSlots[chunk.Choices[i].Index] = slots
			}
			slots.assign(chunk.Choices[i].Delta.ToolCalls)
		}
		acc.AddChunk(chunk)
		if chunkCarriesUsage(chunk.Usage) {
			finalUsage = chunk.Usage
			sawUsage = true
		}
		if len(chunk.Choices) > 0 {
			delta := chunk.Choices[0].Delta
			if hooks.parseContent != nil {
				text, reasoning := hooks.parseContent(delta.RawJSON())
				parsedText.WriteString(text)
				if text != "" && hooks.onTextDelta != nil {
					hooks.onTextDelta(text)
				}
				if reasoning != "" && hooks.onReasoningDelta != nil {
					hooks.onReasoningDelta(reasoning)
				}
				if (text != "" || reasoning != "") && hooks.call != nil && !hooks.call.sawToken {
					hooks.call.firstToken()
				}
			} else if d := delta.Content; d != "" && hooks.onTextDelta != nil {
				hooks.onTextDelta(d)
			}
			if hooks.onToolCallDelta != nil {
				for _, tc := range delta.ToolCalls {
					if raw := tc.RawJSON(); raw != "" {
						hooks.onToolCallDelta(tc.Index, raw)
					}
				}
			}
			if hooks.onReasoningDelta != nil && hooks.parseContent == nil {
				if d := gjson.Get(delta.RawJSON(), "reasoning_content").String(); d != "" {
					hooks.onReasoningDelta(d)
				}
			}
			if hooks.call != nil && !hooks.call.sawToken &&
				(delta.Content != "" || gjson.Get(delta.RawJSON(), "reasoning_content").String() != "") {
				hooks.call.firstToken()
			}
		}
	}
	if err := stream.Err(); err != nil {
		return nil, err
	}
	if acc.ChatCompletion.ID == "" {
		return nil, fmt.Errorf("chat completion stream finished with no chunks")
	}
	if sawUsage {
		acc.ChatCompletion.Usage = finalUsage
	}
	if hooks.parseContent != nil && len(acc.ChatCompletion.Choices) > 0 {
		acc.ChatCompletion.Choices[0].Message.Content = parsedText.String()
	}
	return &acc.ChatCompletion, nil
}

// chatCompletionsNew is the single non-streaming Chat Completions call for every
// OpenAI-compatible provider (Gemini, DeepSeek, Mistral, Qwen, Xiaomi, Meta, Moonshot, local); it records the
// call's duration and token usage under providerName (a telemetry.Dependency* name).
func chatCompletionsNew(ctx context.Context, tel *telemetry.Telemetry, providerName string, client *openai.Client, params openai.ChatCompletionNewParams) (*openai.ChatCompletion, error) {
	call := startGenAICall(ctx, tel, providerName, string(params.Model), genAIOpChat)
	resp, err := client.Chat.Completions.New(ctx, params)
	call.endChatCompletion(resp, err)
	if err != nil {
		return nil, openaierr.WithDetail(err)
	}
	return resp, nil
}

// chatCompletionsStream is chatCompletionsNew for streaming calls: the duration covers the
// whole stream, and the time to first token is recorded too.
func chatCompletionsStream(ctx context.Context, tel *telemetry.Telemetry, providerName string, client *openai.Client, params openai.ChatCompletionNewParams, hooks chatCompletionStreamHooks) (*openai.ChatCompletion, error) {
	call := startGenAICall(ctx, tel, providerName, string(params.Model), genAIOpChat)
	hooks.call = call
	resp, err := streamChatCompletionCapturing(ctx, client, params, hooks)
	call.endChatCompletion(resp, err)
	return resp, openaierr.WithDetail(err)
}

// ChatCompletionReasoning returns the non-standard reasoning_content from the first
// choice of a non-streamed Chat Completions response ("" when absent). Streamed
// responses lose it in the accumulator; capture those via onReasoningDelta instead.
func ChatCompletionReasoning(resp *openai.ChatCompletion) string {
	if resp == nil || len(resp.Choices) == 0 {
		return ""
	}
	return gjson.Get(resp.Choices[0].Message.RawJSON(), "reasoning_content").String()
}

// chatCompletionFinishReason returns the first choice's finish_reason ("stop",
// "length", "tool_calls", …), or "" when there is none.
func chatCompletionFinishReason(resp *openai.ChatCompletion) string {
	if resp == nil || len(resp.Choices) == 0 {
		return ""
	}
	return resp.Choices[0].FinishReason
}

// chatCompletionTruncatedWithoutText reports whether resp was cut off at the length
// limit before producing any reply text — the whole output cap went to reasoning or a
// (necessarily partial) tool call. Such a response is unusable as-is.
func chatCompletionTruncatedWithoutText(resp *openai.ChatCompletion) bool {
	return chatCompletionFinishReason(resp) == "length" && ExtractChatCompletionText(resp) == ""
}

// chunkCarriesUsage reports whether a streamed chunk's usage block was populated
// (as opposed to the zero value the SDK leaves on chunks that omit usage).
func chunkCarriesUsage(u openai.CompletionUsage) bool {
	return u.PromptTokens != 0 || u.CompletionTokens != 0 || u.TotalTokens != 0
}

// chatCompletionTokenUsage safely extracts prompt/completion token counts from a
// Chat Completions response. A response with no usage has zero-valued token fields,
// and ChatCompletionAccumulator does not preserve JSON field-presence metadata, so
// this reads the fields directly rather than relying on Usage.Valid().
func chatCompletionTokenUsage(resp *openai.ChatCompletion) (promptTokens, completionTokens int64) {
	if resp == nil {
		return 0, 0
	}
	return resp.Usage.PromptTokens, resp.Usage.CompletionTokens
}

// toolCallSlotter gives each streamed tool call its own slot before the chunk
// reaches ChatCompletionAccumulator, which files tool-call deltas by their
// `index` and appends name and arguments within a slot.
//
// Google's OpenAI-compatible endpoint omits `index` altogether: it sends each
// parallel tool call complete, in its own chunk, with only an `id`. Decoded, a
// missing index is 0, so the accumulator appended every call after the first
// onto the first: names like "fetch_pageweb_search", arguments "{…}{…}", and a
// 400 on the next request when that turn was replayed. Verified against
// gemini-4-hydrogen and gemini-3.8-flash on 2026-12-02.
//
// The rules, in order, for each delta:
//   - a new `id` starts a new call (a repeated one goes back to its call);
//   - otherwise an `index` names its call, as OpenAI sends it on every delta;
//   - with neither, the delta continues the call before it.
//
// For a provider that sends contiguous 0-based indices this changes nothing:
// the slots it assigns are those same indices.
type toolCallSlotter struct {
	next    int64
	current int64
	byID    map[string]int64
	byIndex map[int64]int64
}

func newToolCallSlotter() *toolCallSlotter {
	return &toolCallSlotter{current: -1, byID: map[string]int64{}, byIndex: map[int64]int64{}}
}

// assign rewrites each delta's Index to its call's slot.
func (s *toolCallSlotter) assign(deltas []openai.ChatCompletionChunkChoiceDeltaToolCall) {
	for j := range deltas {
		tc := &deltas[j]
		hasIndex := gjson.Get(tc.RawJSON(), "index").Exists()
		tc.Index = s.slot(tc.ID, tc.Index, hasIndex)
	}
}

func (s *toolCallSlotter) slot(id string, index int64, hasIndex bool) int64 {
	switch {
	case id != "":
		slot, seen := s.byID[id]
		if !seen {
			slot = s.newSlot()
			s.byID[id] = slot
		}
		if hasIndex {
			s.byIndex[index] = slot
		}
		s.current = slot
	case hasIndex:
		slot, seen := s.byIndex[index]
		if !seen {
			slot = s.newSlot()
			s.byIndex[index] = slot
		}
		s.current = slot
	case s.current < 0:
		s.current = s.newSlot()
	}
	return s.current
}

func (s *toolCallSlotter) newSlot() int64 {
	slot := s.next
	s.next++
	return slot
}
