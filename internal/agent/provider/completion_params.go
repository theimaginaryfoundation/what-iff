package provider

// Rendering a completion (models.CompletionRequest: one stateless call, messages in, text out)
// for each API a model can speak, and reading each API's reply back into a models.Completion.
// Like a utility call, a completion never sends tools or sampling settings (temperature, top_p):
// several of the models it reaches reject them, and the agent never sends them on any path.

import (
	"strings"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/google/uuid"
	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/responses"
	"github.com/openai/openai-go/v3/shared"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// CompletionJSONInstruction is added to the system instructions of a JSON-object completion on
// an API with no JSON mode (Anthropic's Messages API).
const CompletionJSONInstruction = "Respond with a single JSON object and nothing else: no prose and no code fences."

// completionSystem is the request's system messages, joined in order.
func completionSystem(req models.CompletionRequest) string {
	var parts []string
	for _, m := range req.Messages {
		if m.Role == models.CompletionRoleSystem && m.Text != "" {
			parts = append(parts, m.Text)
		}
	}
	return strings.Join(parts, "\n\n")
}

// CompletionChatParams renders a completion for an OpenAI-compatible Chat Completions API. The
// system messages form one leading system message, since some of those APIs accept one only
// first; the user and assistant messages follow in order.
func CompletionChatParams(model string, req models.CompletionRequest) openai.ChatCompletionNewParams {
	params := openai.ChatCompletionNewParams{Model: shared.ChatModel(model)}
	if system := completionSystem(req); system != "" {
		params.Messages = append(params.Messages, openai.SystemMessage(system))
	}
	for _, m := range req.Messages {
		switch m.Role {
		case models.CompletionRoleUser:
			params.Messages = append(params.Messages, openai.UserMessage(m.Text))
		case models.CompletionRoleAssistant:
			params.Messages = append(params.Messages, openai.AssistantMessage(m.Text))
		}
	}
	if req.MaxOutputTokens > 0 {
		params.MaxCompletionTokens = openai.Int(req.MaxOutputTokens)
	}
	if len(req.Stop) > 0 {
		params.Stop = openai.ChatCompletionNewParamsStopUnion{OfStringArray: append([]string(nil), req.Stop...)}
	}
	if req.JSONObject {
		params.ResponseFormat = openai.ChatCompletionNewParamsResponseFormatUnion{OfJSONObject: &shared.ResponseFormatJSONObjectParam{}}
	}
	return params
}

// CompletionClaudeParams renders a completion for the Anthropic Messages API, which requires a
// cap (DefaultMaxContentLength when the request sets none) and has no JSON mode: a JSON-object
// request adds CompletionJSONInstruction to the system instructions.
func CompletionClaudeParams(model string, req models.CompletionRequest) anthropic.MessageNewParams {
	maxTokens := req.MaxOutputTokens
	if maxTokens <= 0 {
		maxTokens = int64(DefaultMaxContentLength)
	}
	params := anthropic.MessageNewParams{Model: anthropic.Model(model), MaxTokens: maxTokens}
	if system := completionSystem(req); system != "" {
		params.System = append(params.System, anthropic.TextBlockParam{Text: system})
	}
	if req.JSONObject {
		params.System = append(params.System, anthropic.TextBlockParam{Text: CompletionJSONInstruction})
	}
	for _, m := range req.Messages {
		if m.Text == "" {
			// Anthropic rejects an empty text block.
			continue
		}
		switch m.Role {
		case models.CompletionRoleUser:
			params.Messages = append(params.Messages, anthropic.NewUserMessage(anthropic.NewTextBlock(m.Text)))
		case models.CompletionRoleAssistant:
			params.Messages = append(params.Messages, anthropic.NewAssistantMessage(anthropic.NewTextBlock(m.Text)))
		}
	}
	if len(req.Stop) > 0 {
		params.StopSequences = append([]string(nil), req.Stop...)
	}
	return params
}

// CompletionResponsesParams renders a completion for OpenAI's Responses API. The response is
// not stored. The API takes no stop sequences: the caller cuts the reply (CutAtStop).
func CompletionResponsesParams(model string, req models.CompletionRequest) responses.ResponseNewParams {
	params := responses.ResponseNewParams{Model: model, Store: openai.Bool(false)}
	if req.UserID != uuid.Nil {
		params.SafetyIdentifier = openai.String(req.UserID.String())
	}
	if system := completionSystem(req); system != "" {
		params.Instructions = openai.String(system)
	}
	items := make([]responses.ResponseInputItemUnionParam, 0, len(req.Messages))
	for _, m := range req.Messages {
		switch m.Role {
		case models.CompletionRoleUser:
			items = append(items, responses.ResponseInputItemParamOfMessage(m.Text, responses.EasyInputMessageRoleUser))
		case models.CompletionRoleAssistant:
			items = append(items, responses.ResponseInputItemParamOfMessage(m.Text, responses.EasyInputMessageRoleAssistant))
		}
	}
	params.Input = responses.ResponseNewParamsInputUnion{OfInputItemList: items}
	if req.MaxOutputTokens > 0 {
		params.MaxOutputTokens = openai.Int(req.MaxOutputTokens)
	}
	if req.JSONObject {
		params.Text = responses.ResponseTextConfigParam{
			Format: responses.ResponseFormatTextConfigUnionParam{OfJSONObject: &shared.ResponseFormatJSONObjectParam{}},
		}
	}
	return params
}

// CutAtStop cuts text at the first of the stop sequences it contains, reporting whether it did.
func CutAtStop(text string, stops []string) (string, bool) {
	cut := -1
	for _, s := range stops {
		if s == "" {
			continue
		}
		if i := strings.Index(text, s); i >= 0 && (cut < 0 || i < cut) {
			cut = i
		}
	}
	if cut < 0 {
		return text, false
	}
	return text[:cut], true
}

// CompletionFromClaude reads a Messages API reply. InputTokens counts cache reads and writes too,
// as metering.CallUsage does.
func CompletionFromClaude(msg *anthropic.Message) models.Completion {
	usage := anthropicUsage(msg.Usage)
	c := models.Completion{
		Text:              ExtractClaudeText(msg),
		InputTokens:       usage.Input,
		CachedInputTokens: usage.CachedInput,
		CacheWriteTokens:  usage.CacheWrite,
		OutputTokens:      usage.Output,
	}
	c.FinishReason = CompletionFinishReason(string(msg.StopReason))
	return c
}

// CompletionFromResponses reads a Responses API reply.
func CompletionFromResponses(resp *responses.Response) models.Completion {
	c := models.Completion{
		Text:              resp.OutputText(),
		InputTokens:       resp.Usage.InputTokens,
		CachedInputTokens: resp.Usage.InputTokensDetails.CachedTokens,
		OutputTokens:      resp.Usage.OutputTokens,
		ReasoningTokens:   resp.Usage.OutputTokensDetails.ReasoningTokens,
		FinishReason:      models.CompletionFinishStop,
	}
	if resp.Status == responses.ResponseStatusIncomplete {
		c.FinishReason = CompletionFinishReason(string(resp.IncompleteDetails.Reason))
	}
	return c
}

// CompletionFromGenerate reads the reply a Chat Completions adapter gave to a completion. Its
// usage is the sum of the calls the adapter reports (UsageReporter): they carry the cache and
// reasoning counts resp lacks, and a cut-off call the adapter made again was billed too. An
// adapter that reports none leaves only resp's own counts.
func CompletionFromGenerate(adapter AgentAdapter, resp *GenerateResponse) models.Completion {
	c := models.Completion{Text: resp.Text, FinishReason: CompletionFinishReason(resp.StopReason)}
	reporter, ok := adapter.(UsageReporter)
	if !ok {
		c.InputTokens, c.OutputTokens = resp.InputTokens, resp.OutputTokens
		return c
	}
	for _, call := range reporter.CallUsage() {
		c.InputTokens += call.InputTokens
		c.CachedInputTokens += call.CachedInputTokens
		c.CacheWriteTokens += call.CacheWriteTokens
		c.OutputTokens += call.OutputTokens
		c.ReasoningTokens += call.ReasoningTokens
	}
	return c
}

// CompletionFinishReason maps a provider's own stop reason onto the Chat Completions names: a
// length limit is "length", a refusal or filter is "content_filter", anything else (an ordinary
// end, a stop sequence, an unreported reason) is "stop".
func CompletionFinishReason(reason string) string {
	switch strings.ToLower(reason) {
	case "length", "max_tokens", "max_output_tokens", "model_context_window_exceeded":
		return models.CompletionFinishLength
	case "content_filter", "refusal", "safety":
		return models.CompletionFinishContentFilter
	default:
		return models.CompletionFinishStop
	}
}
