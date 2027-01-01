package agent

import (
	"context"
	"fmt"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/models"

	"github.com/google/uuid"
	"github.com/openai/openai-go/v3"
)

// generateAssistantForMessageLocal drives a chat turn through a real local
// OpenAI-compatible Chat Completions server (LLM_BACKEND=local), following
// the same draft-buffer → handleAgentLoop → saveAgentResponse pipeline as
// every other provider path. Unlike vendor paths, it always targets
// a.localLLMModel rather than chatCtx.model — only one local model is
// configured, so there is no per-chat model routing to honor.
func (a *Agent) generateAssistantForMessageLocal(ctx context.Context, userID uuid.UUID, chatJob *models.Job, chatMessage *models.ChatMessage, chatCtx *chatContext, modelContext *provider.ModelContext) (*models.ChatMessage, *provider.GenerateResponse, error) {
	if a.LocalProvider == nil {
		return nil, nil, fmt.Errorf("LLM_BACKEND=local but no local model server is configured")
	}

	renderCtx := modelContext.Clone()
	renderCtx.PrepareForTextOnly()
	params := renderCtx.BuildOpenAIChatCompletionParams(a.localLLMModel)
	applyTurnOutputCapChat(&params, chatCtx)

	policy := a.buildTurnToolPolicy(ctx, chatCtx, userID, chatMessage)
	specs := a.turnFunctionToolSpecs(ctx, chatCtx, userID, chatMessage.ChatID, policy)
	functionTools := openAIChatCompletionFunctionTools(specs)
	a.recordToolDefinitionEstimate(modelContext, openAIChatCompletionFunctionTools(chatCtx.visibleToolSpecs(specs)))

	adapter := provider.NewLocalAdapter(a.LocalProvider, params, functionTools, policy.disabledTools)
	draftBuffer := newJobDraftDeltaBuffer(a.lifecycleCtx, a.ds, a.logger, chatJob, jobDraftDeltaFlushMinChars, jobDraftDeltaFlushMaxWait)
	liveSpeechFrom(ctx).attach(draftBuffer)
	adapter.SetTextDeltaHandler(draftBuffer.HandleDelta)
	defer draftBuffer.Flush()
	chatCtx.toolProgress = a.newChatToolProgress(chatJob, func() {
		draftBuffer.Flush()
		draftBuffer.MarkRoundBoundary()
	})
	chatCtx.toolProgress.Seed(chatCtx.memoryProgress.Entries())
	if progress := chatCtx.toolProgress; progress != nil {
		defer progress.Close()
	}

	result, toolCalls, generatedAttachments, err := a.handleAgentLoop(ctx, chatCtx, adapter)
	if err != nil {
		a.countTurnWebSearches(chatCtx, adapter, generationOptions{}, toolCalls)
		return nil, nil, fmt.Errorf("local model agent loop failed: %w", err)
	}
	if result == nil {
		return nil, nil, fmt.Errorf("local model agent loop returned nil response with no error")
	}
	if streamed, finalStart := draftBuffer.streamed(); streamed != "" {
		result.Text = streamed
		result.FinalRoundStart = finalStart
	}
	chatCtx.webSearchCount = a.turnWebSearchCount(adapter, toolCalls)

	toolCalls = append(memoryToolCallsForChatContext(chatCtx), toolCalls...)
	a.recordToolCalls(ctx, toolCalls)

	// See runGeneration: guard after metrics so a failed turn still counts its work.
	if err := a.assertTurnAnswered("local model", chatCtx, result, toolCalls, generatedAttachments); err != nil {
		return nil, nil, err
	}

	if err := a.moderateReply(ctx, userID, chatMessage, chatCtx, result.Text); err != nil {
		return nil, nil, err
	}

	personalityName := a.resolvePersonalityName(ctx, userID, chatCtx.chat.PersonalityID)
	moodID := activeMoodID(chatCtx.activeMood)
	agentMessage, err := a.saveAgentResponse(ctx, userID, chatMessage.ChatID, result, toolCalls, generatedAttachments, chatCtx.model, personalityName, moodID, nil, chatCtx.memorySaveOff)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to save local model agent response: %w", err)
	}
	a.settleTurnReply(ctx, userID, chatCtx, chatMessage, agentMessage.ID)

	return agentMessage, result, nil
}

// generateAssistantForMessageOpenAIChatCompletions drives a chat turn through an
// OpenAI-compatible Chat Completions API (Mistral, DeepSeek, Qwen, Xiaomi MiMo, Meta, Moonshot).
// Gemini uses a separate path for tool-call compatibility.
func (a *Agent) generateAssistantForMessageOpenAIChatCompletions(ctx context.Context, userID uuid.UUID, chatJob *models.Job, chatMessage *models.ChatMessage, chatCtx *chatContext, modelContext *provider.ModelContext) (*models.ChatMessage, *provider.GenerateResponse, error) {
	build := func(mc *provider.ModelContext) (provider.AgentAdapter, error) {
		params := buildOpenAIChatCompletionsParams(chatCtx, mc)

		policy := a.buildTurnToolPolicy(ctx, chatCtx, userID, chatMessage)
		specs := a.turnFunctionToolSpecs(ctx, chatCtx, userID, chatMessage.ChatID, policy)
		functionTools := openAIChatCompletionFunctionTools(specs)
		a.recordToolDefinitionEstimate(mc, openAIChatCompletionFunctionTools(chatCtx.visibleToolSpecs(specs)))

		return a.openAIChatCompletionsAdapter(chatCtx, params, functionTools, policy.disabledTools)
	}
	adapter, err := build(modelContext)
	if err != nil {
		return nil, nil, err
	}

	return a.runGeneration(ctx, userID, chatJob, chatMessage, chatCtx, adapter, generationOptions{provider: string(chatCtx.modelProvider), rebuild: build, modelContext: modelContext})
}

func buildOpenAIChatCompletionsParams(chatCtx *chatContext, modelContext *provider.ModelContext) openai.ChatCompletionNewParams {
	return visionRenderContext(chatCtx, modelContext).BuildOpenAIChatCompletionParams(chatCtx.model)
}

// visionRenderContext returns the context to render a provider request from: the
// context itself for vision models, or a text-only clone so a model without
// vision_support never receives image parts. The source is never mutated because
// post-turn phases and the context breakdown still read it.
func visionRenderContext(chatCtx *chatContext, modelContext *provider.ModelContext) *provider.ModelContext {
	if chatCtx.modelVisionSupport {
		return modelContext
	}
	renderCtx := modelContext.Clone()
	renderCtx.PrepareForTextOnly()
	return renderCtx
}

func (a *Agent) openAIChatCompletionsAdapter(chatCtx *chatContext, params openai.ChatCompletionNewParams, functionTools []openai.ChatCompletionToolUnionParam, disabledTools map[string]bool) (provider.AgentAdapter, error) {
	// The turn's output cap goes on last, after any reasoning effort raised the cap.
	if chatCtx.connection != nil {
		applyTurnOutputCapChat(&params, chatCtx)
		return provider.NewConnectionChatAdapter(a.connectionChatProvider(chatCtx.connection), params, functionTools, disabledTools), nil
	}
	switch models.ProviderForModel(chatCtx.modelProvider, chatCtx.model) {
	case models.ModelProviderMistral:
		if a.MistralProvider == nil {
			return nil, providerNotConfigured("Mistral model %q requested but MISTRAL_API_KEY is not configured", chatCtx.model)
		}
		provider.ApplyMistralReasoning(&params, chatCtx.reasoningEffort)
		applyTurnOutputCapChat(&params, chatCtx)
		return provider.NewMistralAdapter(a.MistralProvider, params, functionTools, disabledTools), nil
	case models.ModelProviderDeepSeek:
		if a.DeepSeekProvider == nil {
			return nil, providerNotConfigured("DeepSeek model %q requested but DEEPSEEK_API_KEY is not configured", chatCtx.model)
		}
		provider.ApplyDeepSeekReasoning(&params, chatCtx.reasoningEffort)
		applyTurnOutputCapChat(&params, chatCtx)
		return provider.NewDeepSeekAdapter(a.DeepSeekProvider, params, functionTools, disabledTools), nil
	case models.ModelProviderQwen:
		if a.QwenProvider == nil {
			return nil, providerNotConfigured("Qwen model %q requested but QWEN_API_KEY is not configured", chatCtx.model)
		}
		provider.ApplyQwenReasoning(&params, chatCtx.reasoningEffort)
		applyTurnOutputCapChat(&params, chatCtx)
		return provider.NewQwenAdapter(a.QwenProvider, params, functionTools, disabledTools), nil
	case models.ModelProviderXiaomi:
		if a.XiaomiProvider == nil {
			return nil, providerNotConfigured("Xiaomi model %q requested but XIAOMI_API_KEY is not configured", chatCtx.model)
		}
		// MiMo's adapter raises only the default cap (DefaultMaxContentLength) to its reasoning
		// cap; any other cap, a turn's included, is kept.
		applyTurnOutputCapChat(&params, chatCtx)
		adapter := provider.NewXiaomiAdapter(a.XiaomiProvider, params, functionTools, disabledTools)
		// MiMo's only reasoning control: an effort of off turns thinking off (ADR 0x026).
		if chatCtx.reasoningEffort == models.ReasoningEffortOff {
			adapter.DisableThinking()
		}
		return adapter, nil
	case models.ModelProviderMeta:
		if a.MetaProvider == nil {
			return nil, providerNotConfigured("Meta model %q requested but META_API_KEY is not configured", chatCtx.model)
		}
		provider.ApplyMetaReasoning(&params, chatCtx.reasoningEffort)
		applyTurnOutputCapChat(&params, chatCtx)
		return provider.NewMetaAdapter(a.MetaProvider, params, functionTools, disabledTools), nil
	case models.ModelProviderMoonshot:
		if a.MoonshotProvider == nil {
			return nil, providerNotConfigured("Moonshot model %q requested but MOONSHOT_API_KEY is not configured", chatCtx.model)
		}
		provider.ApplyMoonshotReasoning(&params, chatCtx.reasoningEffort)
		applyTurnOutputCapChat(&params, chatCtx)
		return provider.NewMoonshotAdapter(a.MoonshotProvider, params, functionTools, disabledTools), nil
	default:
		return nil, fmt.Errorf("unsupported OpenAI Chat Completions provider %q for model %q", chatCtx.modelProvider, chatCtx.model)
	}
}
