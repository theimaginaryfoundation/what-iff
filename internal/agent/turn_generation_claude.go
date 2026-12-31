package agent

import (
	"context"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/models"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

// claudeProviderForModel selects the Anthropic-Messages-API provider for the model
// and reports whether it is native Anthropic. z.ai GLM models share the wire format
// but use a different client (a.ZAIProvider) and do not support Anthropic-native tool
// features (web search).
func (a *Agent) claudeProviderForModel(chatCtx *chatContext) (prov *provider.ClaudeProvider, nativeAnthropic bool, err error) {
	if chatCtx.connection != nil {
		return a.connectionClaudeProvider(chatCtx.connection), false, nil
	}
	if models.IsZAIModel(chatCtx.modelProvider, chatCtx.model) {
		if a.ZAIProvider == nil {
			return nil, false, providerNotConfigured("z.ai model %q requested but ZAI_API_KEY is not configured", chatCtx.model)
		}
		return a.ZAIProvider, false, nil
	}
	if a.ClaudeProvider == nil {
		return nil, false, providerNotConfigured("Claude model %q requested but ANTHROPIC_API_KEY is not configured", chatCtx.model)
	}
	return a.ClaudeProvider, true, nil
}

func (a *Agent) generateAssistantForMessageClaude(ctx context.Context, userID uuid.UUID, chatJob *models.Job, chatMessage *models.ChatMessage, chatCtx *chatContext, modelContext *provider.ModelContext) (*models.ChatMessage, *provider.GenerateResponse, error) {

	claudeProvider, nativeAnthropic, err := a.claudeProviderForModel(chatCtx)
	if err != nil {
		return nil, nil, err
	}

	// adapter is the turn's current adapter: the Advanced loop may replace it (rebuild), and the
	// hooks below read whichever is current.
	zai := models.IsZAIModel(chatCtx.modelProvider, chatCtx.model)
	var adapter *provider.ClaudeAdapter
	var built []*provider.ClaudeAdapter // every adapter, as on the OpenAI path
	build := func(mc *provider.ModelContext) (provider.AgentAdapter, error) {
		// Build the full message list from DB history + context injections.
		// User images use base64 blocks when `UserMessageImage.RawBytes` is populated
		// (see `loadImageBytesForVision`); otherwise the user turn falls back to text-only.
		claudeParams := visionRenderContext(chatCtx, mc).BuildClaudeParams(chatCtx.model)

		// GLM/z.ai models always think and ignore a thinking budget; left alone, reasoning
		// can eat the whole output cap and the turn truncates before any answer. Bound it
		// with output_config.effort and a raised cap (see provider.ZAIReasoningEffort).
		// A selected reasoning effort maps onto it (ADR 0x026); with none, GLM keeps its fixed effort.
		replayThinking := false
		if zai {
			provider.ApplyZAIReasoningEffort(&claudeParams, provider.ZAIReasoningEffortFor(chatCtx.reasoningEffort))
		} else {
			replayThinking = provider.ApplyClaudeReasoning(&claudeParams, chatCtx.reasoningEffort)
			// The turn streams, so high effort can have the larger cap a non-streamed call cannot.
			provider.RaiseClaudeStreamingOutputCap(&claudeParams, chatCtx.reasoningEffort)
		}
		applyTurnOutputCapClaude(&claudeParams, chatCtx)

		policy := a.buildTurnToolPolicy(ctx, chatCtx, userID, chatMessage)
		specs := a.turnFunctionToolSpecs(ctx, chatCtx, userID, chatMessage.ChatID, policy)
		a.recordToolDefinitionEstimate(mc, claudeFunctionTools(chatCtx.visibleToolSpecs(specs)))
		webSearchEnabled := nativeAnthropic && policy.nativeWebSearch
		adapter = provider.NewClaudeAdapter(claudeProvider, claudeParams, claudeFunctionTools(specs), webSearchEnabled, policy.disabledTools)
		built = append(built, adapter)
		adapter.SetReplayThinking(replayThinking)
		if zai {
			adapter.SetTruncationFallback(a.zaiTruncationFallback(chatCtx, chatMessage.ChatID))
		}
		return adapter, nil
	}
	first, _ := build(modelContext)

	opts := generationOptions{provider: "Claude", rebuild: build, modelContext: modelContext}
	if !a.FirstPartyWebSearch() {
		opts.mergeToolCalls = func(toolCalls []*models.ToolCall) []*models.ToolCall {
			for _, ad := range built {
				toolCalls = mergeWebSearchToolCalls(toolCalls, webSearchToolCallsFromClaudeMessages(ad.AllRawMessages()...))
			}
			return toolCalls
		}
		opts.vendorWebSearches = func() int { return sumWebSearches(built) }
	}
	return a.runGeneration(ctx, userID, chatJob, chatMessage, chatCtx, first, opts)
}

// zaiTruncationFallback is the z.ai adapter's retry for a reply truncated before any text: lower
// reasoning effort, with the turn's own output cap kept (the effort resets the cap).
func (a *Agent) zaiTruncationFallback(chatCtx *chatContext, chatID uuid.UUID) func(params *anthropic.MessageNewParams) {
	return func(params *anthropic.MessageNewParams) {
		a.logger.Warn("z.ai response truncated before any reply text; retrying at lower reasoning effort",
			zap.String("model", chatCtx.model),
			zap.String("chat_id", chatID.String()),
			zap.String("effort", provider.ZAIFallbackReasoningEffort),
		)
		provider.ApplyZAIReasoningEffort(params, provider.ZAIFallbackReasoningEffort)
		applyTurnOutputCapClaude(params, chatCtx)
	}
}
