package agent

import (
	"context"
	"errors"
	"fmt"

	"github.com/openai/openai-go/v3/responses"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// utilityResponsesToolParams renders a utility call that can use tools for the Responses API.
func utilityResponsesToolParams(model string, req provider.UtilityRequest, specs []tools.FunctionToolSpec) responses.ResponseNewParams {
	params := provider.UtilityResponsesParams(model, req)
	params.Tools = make([]responses.ToolUnionParam, 0, len(specs))
	for _, spec := range specs {
		params.Tools = append(params.Tools, tools.OpenAIToolUnionParam(spec))
	}
	return params
}

// utilityToolAdapter is a utility call that can use tools: the same request callUtilityOn renders
// for the model's API, with specs as function tools, wrapped in the adapter a chat turn on that API
// uses, so a caller can drive tool rounds (the extraction loop, ADR 0x058). The role's reasoning
// effort and service tier apply as on a plain utility call. The request must not ask for
// structured output: a structured reply and tool calls don't mix.
func (a *Agent) utilityToolAdapter(ctx context.Context, t utilityTarget, req provider.UtilityRequest, specs []tools.FunctionToolSpec) (provider.AgentAdapter, error) {
	if req.Schema != nil {
		return nil, errors.New("a tool-using utility call cannot ask for structured output")
	}
	if err := req.Validate(); err != nil {
		return nil, err
	}
	if t.connection == nil && t.provider == "" {
		t.provider = string(models.ProviderForModel("", t.name))
	}
	if req.PreviousResponseID != "" && !t.usesResponsesAPI() {
		return nil, fmt.Errorf("model %q cannot continue a stored Responses conversation", t.name)
	}
	req.ServiceTier = t.serviceTier
	lite := t.chatContext()
	switch {
	case t.connection != nil && t.connection.Flavor == ConnectionFlavorAnthropic,
		t.connection == nil && models.UsesAnthropicMessagesAPI(t.provider, t.name):
		prov, _, err := a.claudeProviderForModel(lite)
		if err != nil {
			return nil, t.clientError(err)
		}
		params := provider.UtilityClaudeParams(t.name, req)
		replayThinking := false
		if t.connection == nil && models.IsZAIModel(t.provider, t.name) {
			provider.ApplyZAIReasoningEffort(&params, provider.ZAIReasoningEffortFor(lite.reasoningEffort))
		} else {
			replayThinking = provider.ApplyClaudeReasoning(&params, lite.reasoningEffort)
		}
		adapter := provider.NewClaudeAdapter(prov, params, claudeFunctionTools(specs), false, nil)
		adapter.SetReplayThinking(replayThinking)
		return adapter, nil
	case t.connection != nil, models.UsesOpenAIChatCompletionsAPI(t.provider, t.name):
		params := provider.UtilityChatCompletionParams(t.name, req)
		if t.connection == nil && models.IsGeminiModel(t.provider, t.name) {
			if a.GeminiProvider == nil {
				return nil, t.missingProvider(fmt.Errorf("Gemini model %q requested but GEMINI_API_KEY is not configured", t.name))
			}
			provider.ApplyGeminiReasoning(&params, lite.reasoningEffort)
			return provider.NewGeminiAdapter(a.GeminiProvider, params, geminiFunctionTools(specs), nil, a.logger), nil
		}
		adapter, err := a.openAIChatCompletionsAdapter(lite, params, openAIChatCompletionFunctionTools(specs), nil)
		if err != nil {
			return nil, t.clientError(err)
		}
		return adapter, nil
	case t.usesResponsesAPI():
		if a.OpenAIProvider == nil {
			return nil, t.missingProvider(fmt.Errorf("OpenAI model %q requested but no OpenAI provider is configured", t.name))
		}
		a.recordDroppedImages(ctx, t.name, req.Context)
		params := utilityResponsesToolParams(t.name, req, specs)
		provider.ApplyOpenAIReasoning(&params, lite.reasoningEffort)
		return provider.NewOpenAIAdapter(a.OpenAIProvider, params), nil
	default:
		return nil, fmt.Errorf("model %q has no API for utility calls", t.name)
	}
}
