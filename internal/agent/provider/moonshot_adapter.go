package provider

import (
	"net/http"
	"strings"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"
)

// DefaultMoonshotBaseURL is Moonshot's international OpenAI-compatible endpoint. Its keys and the
// mainland China platform's are not interchangeable (set MOONSHOT_BASE_URL for the latter).
const DefaultMoonshotBaseURL = "https://api.moonshot.ai/v1"

// moonshotMaxStopBytes is the longest stop sequence Moonshot takes. It takes five of them, more
// than a completion can set (models.MaxCompletionStops).
const moonshotMaxStopBytes = 32

type MoonshotProvider struct {
	client *openai.Client
	tel    *telemetry.Telemetry
}

// MoonshotAdapter implements AgentAdapter for Moonshot's OpenAI-compatible Chat Completions API
// (Kimi models). When a text-delta handler is set the turn streams token deltas; otherwise it falls
// back to a single non-streaming request. Kimi K3 always reasons: its reasoning_content is captured
// and echoed back on the assistant turns it belongs to (reasoningChatAdapter).
type MoonshotAdapter struct {
	reasoningChatAdapter
}

func NewMoonshotProvider(apiKey, baseURL string, tel *telemetry.Telemetry, httpClient *http.Client) *MoonshotProvider {
	opts := []option.RequestOption{option.WithAPIKey(apiKey), option.WithMaxRetries(2), option.WithMiddleware(StopFutileRetries)}
	if strings.TrimSpace(baseURL) == "" {
		baseURL = DefaultMoonshotBaseURL
	}
	opts = append(opts, option.WithBaseURL(baseURL))
	if httpClient != nil {
		opts = append(opts, option.WithHTTPClient(httpClient))
	}
	client := openai.NewClient(opts...)
	return &MoonshotProvider{client: &client, tel: tel}
}

func NewMoonshotAdapter(provider *MoonshotProvider, params openai.ChatCompletionNewParams, functionTools []openai.ChatCompletionToolUnionParam, disabledTools map[string]bool) *MoonshotAdapter {
	send := chatCompletionsWithReasoning(provider.tel, telemetry.DependencyMoonshot, provider.client)
	return &MoonshotAdapter{newReasoningChatAdapter("Moonshot", models.SafetyViolationProviderMoonshot, send, params, moonshotTools(functionTools), disabledTools)}
}

// AddChatCompletionTools implements ChatCompletionToolAdder.
func (a *MoonshotAdapter) AddChatCompletionTools(tools []openai.ChatCompletionToolUnionParam) bool {
	return a.reasoningChatAdapter.AddChatCompletionTools(moonshotTools(tools))
}

// moonshotTools marks function tools not strict. Moonshot, unlike OpenAI, is strict unless told
// otherwise, and strict wants a schema in its own subset of JSON Schema (a $ref only into the
// schema's own $defs, say), which a connector's tools can't be held to.
func moonshotTools(tools []openai.ChatCompletionToolUnionParam) []openai.ChatCompletionToolUnionParam {
	out := make([]openai.ChatCompletionToolUnionParam, len(tools))
	for i, t := range tools {
		if t.OfFunction != nil {
			fn := *t.OfFunction
			fn.Function.Strict = openai.Bool(false)
			t.OfFunction = &fn
		}
		out[i] = t
	}
	return out
}

// DropLongMoonshotStops removes the stop sequences longer than Moonshot takes, which it refuses,
// and reports whether it removed any; the caller then cuts the reply itself (CutAtStop).
func DropLongMoonshotStops(params *openai.ChatCompletionNewParams) bool {
	var kept []string
	for _, s := range params.Stop.OfStringArray {
		if len(s) <= moonshotMaxStopBytes {
			kept = append(kept, s)
		}
	}
	if len(kept) == len(params.Stop.OfStringArray) {
		return false
	}
	params.Stop = openai.ChatCompletionNewParamsStopUnion{OfStringArray: kept}
	return true
}
