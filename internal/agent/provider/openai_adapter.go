package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/responses"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// OpenAIAdapter implements AgentAdapter for the OpenAI Responses API.
// It is stateful: previousResponseID is updated after each Call so that
// within-turn tool-call continuations are threaded correctly by the server.
// lastResponse holds the most recent raw API response, exposed via
// LastRawResponse() for callers that need it (e.g. attachment saving).
type OpenAIAdapter struct {
	provider           *OpenAIProvider
	params             responses.ResponseNewParams
	tools              scopedToolList[responses.ToolUnionParam]
	previousResponseID string
	lastResponse       *responses.Response
	rawResponses       []*responses.Response
	webSearchCompleted int
	textDeltaHandler   func(delta string)

	// reasoning collects reasoning summaries from every call this turn (only present when a
	// reasoning effort asked for them; ADR 0x026).
	reasoning reasoningLog
	// commentary tracks whether the text of rounds that called tools was all phase:commentary.
	commentary commentaryLog
	// liveReasoning streams summary deltas as they arrive (see SetReasoningStream).
	liveReasoning reasoningRelay
	usageLog
}

// NewOpenAIAdapter constructs an OpenAIAdapter from pre-built ResponseNewParams.
// The caller is responsible for populating params (instructions, input, tools, etc.)
// before constructing the adapter.
func NewOpenAIAdapter(provider *OpenAIProvider, params responses.ResponseNewParams) *OpenAIAdapter {
	return &OpenAIAdapter{
		provider: provider,
		params:   params,
		tools:    newScopedToolList(params.Tools, responsesToolName),
	}
}

// Call makes one Responses API request. It returns a final GenerateResponse when
// the model produces a text answer, or a non-empty []ToolUse when tools are
// requested (GenerateResponse is nil in that case).
func (a *OpenAIAdapter) Call(ctx context.Context) (*GenerateResponse, []ToolUse, error) {
	if a.previousResponseID != "" {
		a.params.PreviousResponseID = openai.String(a.previousResponseID)
	}
	resp, err := a.send(ctx)
	if err != nil {
		return nil, nil, WrapSafetyViolationError(models.SafetyViolationProviderOpenAI, fmt.Errorf("OpenAI API call failed: %w", err))
	}

	a.previousResponseID = resp.ID
	toolUses := extractOpenAIToolUses(resp)
	if len(toolUses) == 0 {
		return a.toGenerateResponse(resp), nil, nil
	}
	for _, msg := range openAIOutputMessages(resp) {
		a.commentary.round(msg.text, msg.phase == responses.ResponseOutputMessagePhaseCommentary)
	}

	return nil, toolUses, nil
}

// send issues one Responses request (streaming when a delta handler is set) and records the
// response: raw copy, web searches, usage and reasoning summaries.
func (a *OpenAIAdapter) send(ctx context.Context) (*responses.Response, error) {
	resp, err := a.sendOnce(ctx)
	if err != nil && a.params.Reasoning.Summary != "" && isOpenAISummaryVerificationError(err) {
		// Reasoning summaries need a verified OpenAI organization. Without one, drop them (for
		// this process) and resend, rather than failing every turn that selects an effort.
		disableOpenAIReasoningSummaries()
		a.params.Reasoning.Summary = ""
		resp, err = a.sendOnce(ctx)
	}
	return resp, err
}

// sendOnce issues the request once (CallWithRetry's transport retries aside).
func (a *OpenAIAdapter) sendOnce(ctx context.Context) (*responses.Response, error) {
	a.liveReasoning.beginCall()
	var (
		resp *responses.Response
		err  error
	)
	switch {
	case a.textDeltaHandler != nil && a.liveReasoning.enabled():
		resp, err = a.provider.CallWithRetryStreamingReasoning(ctx, a.params, a.textDeltaHandler,
			ReasoningStream{OnDelta: a.liveReasoning.delta, OnReset: a.liveReasoning.reset})
	case a.textDeltaHandler != nil:
		resp, err = a.provider.CallWithRetryStreaming(ctx, a.params, a.textDeltaHandler)
	default:
		resp, err = a.provider.CallWithRetry(ctx, a.params)
	}
	if err != nil {
		return nil, err
	}
	a.lastResponse = resp
	a.rawResponses = append(a.rawResponses, resp)
	a.webSearchCompleted += countCompletedWebSearchesOpenAI(resp)
	a.addUsage(responsesUsage(resp.Usage))
	a.reasoning.add(ExtractOpenAIReasoningSummary(resp))
	return resp, nil
}

// toGenerateResponse converts a final response, carrying the whole turn's reasoning.
func (a *OpenAIAdapter) toGenerateResponse(resp *responses.Response) *GenerateResponse {
	out := OpenAIToGenerateResponse(resp)
	out.Reasoning = a.reasoning.String()
	out.PreambleCommentary = a.commentary.only()
	return out
}

// openAIOutputMessage is one assistant message of a response: its text and the phase the
// vendor gave it ("commentary", "final_answer", or none on models without phases).
type openAIOutputMessage struct {
	text  string
	phase responses.ResponseOutputMessagePhase
}

func openAIOutputMessages(resp *responses.Response) []openAIOutputMessage {
	if resp == nil {
		return nil
	}
	var out []openAIOutputMessage
	for _, item := range resp.Output {
		if item.Type != "message" {
			continue
		}
		msg := item.AsMessage()
		var text strings.Builder
		for _, part := range msg.Content {
			if part.Type == "output_text" {
				text.WriteString(part.Text)
			}
		}
		out = append(out, openAIOutputMessage{text: text.String(), phase: msg.Phase})
	}
	return out
}

// SetReasoningStream streams reasoning summaries live on streaming calls. Implements
// ReasoningStreamer; summaries exist only when a reasoning effort requested them.
func (a *OpenAIAdapter) SetReasoningStream(stream ReasoningStream) {
	a.liveReasoning = reasoningRelay{stream: stream, kept: &a.reasoning}
}

// ContinueWith implements Continuer. The server already holds the last reply (it is the
// response previous_response_id points at), so only the new user turn is sent.
func (a *OpenAIAdapter) ContinueWith(text string) {
	a.params.Input = responses.ResponseNewParamsInputUnion{
		OfInputItemList: []responses.ResponseInputItemUnionParam{
			responses.ResponseInputItemParamOfMessage(text, RoleUser),
		},
	}
}

func (a *OpenAIAdapter) SetTextDeltaHandler(handler func(delta string)) {
	a.textDeltaHandler = handler
}

// LastRawResponse returns the most recent raw Responses API response.
// Callers use this to access provider-specific metadata (e.g. attachment IDs)
// that is not captured in the provider-agnostic GenerateResponse.
// This method is intentionally outside AgentAdapter — it has no Claude equivalent
// and must be called on the concrete *OpenAIAdapter type at the call site.
func (a *OpenAIAdapter) LastRawResponse() *responses.Response {
	return a.lastResponse
}

// WebSearchCompletedCount returns how many completed native web_search_call items
// were observed across all adapter Call and ForceFinalResponse invocations this turn.
func (a *OpenAIAdapter) WebSearchCompletedCount() int {
	return a.webSearchCompleted
}

// CurrentParams returns a copy of the adapter's current request params.
// Test-only helper — not part of AgentAdapter. Call on the concrete type.
func (a *OpenAIAdapter) CurrentParams() responses.ResponseNewParams {
	return a.params
}

// AppendToolResults formats results as function-call-output items for the next Call.
// The initial request carries the full ModelContext; once a response ID exists, OpenAI
// retains that context server-side, so only the newly produced outputs must be sent.
func (a *OpenAIAdapter) AppendToolResults(results []ToolResult) {
	var messages []responses.ResponseInputItemUnionParam
	if a.previousResponseID == "" && a.params.Input.OfInputItemList != nil {
		messages = a.params.Input.OfInputItemList
	}

	for _, r := range results {
		// The SDK constructor no longer takes the call ID (it became optional in the
		// schema), but the API still needs it to pair the output with its call.
		output := responses.ResponseInputItemParamOfFunctionCallOutput(toolResultOutput(r))
		output.OfFunctionCallOutput.CallID = openai.String(r.ID)
		messages = append(messages, output)
		if !toolResultHasImageBytes(r.Images) {
			continue
		}
		var parts responses.ResponseInputMessageContentListParam
		parts = append(parts, responses.ResponseInputContentParamOfInputText(GeneratedToolImageCaption))
		parts = appendOpenAIResponseInputImages(parts, r.Images)
		messages = append(messages, responses.ResponseInputItemParamOfMessage(parts, RoleUser))
	}

	a.params.Input = responses.ResponseNewParamsInputUnion{
		OfInputItemList: messages,
	}
}

// ForceFinalResponse strips tools, appends a nudge, and issues one last Call.
func (a *OpenAIAdapter) ForceFinalResponse(ctx context.Context) (*GenerateResponse, error) {
	a.params.Tools = nil

	// Re-thread previous_response_id to the most recent response, mirroring Call's
	// entry logic. Call sets params.PreviousResponseID at the *start* of a request
	// and only advances a.previousResponseID *after* it returns, so params.PreviousResponseID
	// lags one round behind. AppendToolResults has since staged the newest round's
	// function_call_output items in params.Input; those outputs belong to a.previousResponseID
	// (the just-completed response), not the stale id still sitting in params. Without this,
	// the forced call pairs the newest outputs against the previous round's response and OpenAI
	// rejects it with "No tool output found for function call <id>" (400 on `input`).
	if a.previousResponseID != "" {
		a.params.PreviousResponseID = openai.String(a.previousResponseID)
	}

	var messages []responses.ResponseInputItemUnionParam
	if a.params.Input.OfInputItemList != nil {
		messages = a.params.Input.OfInputItemList
	}
	messages = append(messages, responses.ResponseInputItemParamOfMessage(
		"Please provide your best final response based on the information gathered so far without additional tool calls.",
		"user",
	))
	a.params.Input = responses.ResponseNewParamsInputUnion{
		OfInputItemList: messages,
	}

	resp, err := a.send(ctx)
	if err != nil {
		return nil, WrapSafetyViolationError(models.SafetyViolationProviderOpenAI, fmt.Errorf("OpenAI final-response call failed: %w", err))
	}
	a.previousResponseID = resp.ID
	return a.toGenerateResponse(resp), nil
}

// AllRawResponses returns every Responses API payload observed this turn (each Call
// and ForceFinalResponse). Used to extract native web search output for persistence.
func (a *OpenAIAdapter) AllRawResponses() []*responses.Response {
	if len(a.rawResponses) == 0 {
		return nil
	}
	out := make([]*responses.Response, len(a.rawResponses))
	copy(out, a.rawResponses)
	return out
}

// extractOpenAIToolUses pulls function-call output items from a Response and
// normalises them to the provider-agnostic ToolUse type.
func extractOpenAIToolUses(resp *responses.Response) []ToolUse {
	if resp == nil {
		return nil
	}
	var uses []ToolUse
	for _, output := range resp.Output {
		if output.Type == "function_call" {
			tc := output.AsFunctionCall()
			uses = append(uses, ToolUse{
				ID:    tc.CallID,
				Name:  tc.Name,
				Input: []byte(tc.Arguments),
			})
		}
	}
	return uses
}

// ScopeTools implements ToolScoper.
// AddResponsesTools implements ResponsesToolAdder.
func (a *OpenAIAdapter) AddResponsesTools(tools []responses.ToolUnionParam) bool {
	a.tools.add(tools)
	return true
}

func (a *OpenAIAdapter) ScopeTools(hidden func(name string) bool) {
	a.params.Tools = a.tools.scope(hidden)
}
