package provider

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"
)

// DefaultLocalBaseURL is Ollama's OpenAI-compatible endpoint — the reference
// local server this adapter targets, though any OpenAI-compatible Chat
// Completions server works via LOCAL_LLM_BASE_URL.
const DefaultLocalBaseURL = "http://localhost:11434/v1"

// LocalProvider talks to a local OpenAI-compatible Chat Completions server
// (LLM_BACKEND=local). Only reachable under an explicitly-set local/test ENV
// (Config.IsExplicitLocalEnv) — never wired in a production build.
type LocalProvider struct {
	client *openai.Client
	tel    *telemetry.Telemetry
}

// LocalAdapter implements AgentAdapter for a local OpenAI-compatible Chat
// Completions server. Non-streaming, same as the Mistral/DeepSeek/Qwen/Xiaomi
// paths it mirrors — the final assistant text is returned via GenerateResponse.
type LocalAdapter struct {
	provider         *LocalProvider
	params           openai.ChatCompletionNewParams
	tools            scopedToolList[openai.ChatCompletionToolUnionParam]
	textDeltaHandler func(delta string)
}

// NewLocalProvider constructs a client for a local OpenAI-compatible server.
// The API key is a placeholder — local servers such as Ollama and LM Studio
// ignore it, but the SDK requires a non-empty value.
func NewLocalProvider(baseURL string, tel *telemetry.Telemetry, httpClient *http.Client) *LocalProvider {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = DefaultLocalBaseURL
	}
	opts := []option.RequestOption{
		option.WithAPIKey("local"),
		option.WithBaseURL(baseURL),
		option.WithMaxRetries(2),
		option.WithMiddleware(StopFutileRetries),
	}
	if httpClient != nil {
		opts = append(opts, option.WithHTTPClient(httpClient))
	}
	client := openai.NewClient(opts...)
	return &LocalProvider{client: &client, tel: tel}
}

func (p *LocalProvider) Call(ctx context.Context, params openai.ChatCompletionNewParams) (*openai.ChatCompletion, error) {
	return chatCompletionsNew(ctx, p.tel, telemetry.DependencyLocalLLM, p.client, params)
}

func NewLocalAdapter(provider *LocalProvider, params openai.ChatCompletionNewParams, functionTools []openai.ChatCompletionToolUnionParam, disabledTools map[string]bool) *LocalAdapter {
	tools := chatCompletionScopedTools(&params, functionTools, disabledTools)
	return &LocalAdapter{provider: provider, params: params, tools: tools}
}

func (a *LocalAdapter) Call(ctx context.Context) (*GenerateResponse, []ToolUse, error) {
	resp, err := a.provider.Call(ctx, a.params)
	if err != nil {
		return nil, nil, WrapSafetyViolationError(models.SafetyViolationProviderLocal, fmt.Errorf("local model API call failed: %w", err))
	}
	if len(resp.Choices) == 0 {
		return nil, nil, fmt.Errorf("local model API returned no choices")
	}
	toolUses := extractChatCompletionToolUses(resp)
	if len(toolUses) == 0 {
		return a.toGenerateResponse(resp), nil, nil
	}
	a.params.Messages = append(a.params.Messages, chatCompletionAssistantReplay(resp.Choices[0].Message, ""))
	return nil, toolUses, nil
}

// AppendToolResults leaves out images the tools produced: a local turn is always text-only.
func (a *LocalAdapter) AppendToolResults(results []ToolResult) {
	for _, r := range results {
		a.params.Messages = append(a.params.Messages, openai.ToolMessage(toolResultOutput(r), r.ID))
	}
}

func (a *LocalAdapter) ForceFinalResponse(ctx context.Context) (*GenerateResponse, error) {
	a.params.Tools = nil
	a.params.Messages = append(a.params.Messages, openai.UserMessage("Please provide your best final response based on the information gathered so far without additional tool calls."))
	resp, err := a.provider.Call(ctx, a.params)
	if err != nil {
		return nil, WrapSafetyViolationError(models.SafetyViolationProviderLocal, fmt.Errorf("local model final-response call failed: %w", err))
	}
	if len(resp.Choices) == 0 {
		return nil, fmt.Errorf("local model API returned no choices")
	}
	return a.toGenerateResponse(resp), nil
}

func (a *LocalAdapter) WebSearchCompletedCount() int { return 0 }

// SetTextDeltaHandler stores the handler; the local model path is non-streaming for now.
func (a *LocalAdapter) SetTextDeltaHandler(handler func(delta string)) {
	a.textDeltaHandler = handler
}

func (a *LocalAdapter) toGenerateResponse(resp *openai.ChatCompletion) *GenerateResponse {
	inputTokens, outputTokens := chatCompletionTokenUsage(resp)
	return &GenerateResponse{
		ID:           resp.ID,
		Text:         ExtractChatCompletionText(resp),
		InputTokens:  inputTokens,
		OutputTokens: outputTokens,
		StopReason:   chatCompletionFinishReason(resp),
		CreatedAt:    resp.Created,
	}
}

// ScopeTools implements ToolScoper.
// AddChatCompletionTools implements ChatCompletionToolAdder.
func (a *LocalAdapter) AddChatCompletionTools(tools []openai.ChatCompletionToolUnionParam) bool {
	a.tools.add(tools)
	return true
}

func (a *LocalAdapter) ScopeTools(hidden func(name string) bool) {
	a.params.Tools = a.tools.scope(hidden)
}
