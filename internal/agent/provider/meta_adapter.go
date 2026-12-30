package provider

import (
	"net/http"
	"strings"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"
)

// DefaultMetaBaseURL is Meta's OpenAI-compatible endpoint.
const DefaultMetaBaseURL = "https://api.meta.ai/v1"

type MetaProvider struct {
	client *openai.Client
	tel    *telemetry.Telemetry
}

// MetaAdapter implements AgentAdapter for Meta's OpenAI-compatible Chat Completions API (Muse
// models). When a text-delta handler is set the turn streams token deltas; otherwise it falls back
// to a single non-streaming request. Muse models always reason, but this API returns their
// reasoning_content empty, so a turn has no thinking to show.
type MetaAdapter struct {
	reasoningChatAdapter
}

func NewMetaProvider(apiKey, baseURL string, tel *telemetry.Telemetry, httpClient *http.Client) *MetaProvider {
	opts := []option.RequestOption{option.WithAPIKey(apiKey), option.WithMaxRetries(2), option.WithMiddleware(StopFutileRetries)}
	if strings.TrimSpace(baseURL) == "" {
		baseURL = DefaultMetaBaseURL
	}
	opts = append(opts, option.WithBaseURL(baseURL))
	if httpClient != nil {
		opts = append(opts, option.WithHTTPClient(httpClient))
	}
	client := openai.NewClient(opts...)
	return &MetaProvider{client: &client, tel: tel}
}

func NewMetaAdapter(provider *MetaProvider, params openai.ChatCompletionNewParams, functionTools []openai.ChatCompletionToolUnionParam, disabledTools map[string]bool) *MetaAdapter {
	send := chatCompletionsWithReasoning(provider.tel, telemetry.DependencyMeta, provider.client)
	return &MetaAdapter{newReasoningChatAdapter("Meta", models.SafetyViolationProviderMeta, send, params, functionTools, disabledTools)}
}
