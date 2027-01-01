package agent

import (
	"context"
	"fmt"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/models"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

// generateAssistantForMessageGemini drives a chat turn through Google's
// OpenAI-compatible Chat Completions API. It mirrors the Claude path but omits
// Anthropic-native features (web search, MCP).
func (a *Agent) generateAssistantForMessageGemini(ctx context.Context, userID uuid.UUID, chatJob *models.Job, chatMessage *models.ChatMessage, chatCtx *chatContext, modelContext *provider.ModelContext) (*models.ChatMessage, *provider.GenerateResponse, error) {
	if a.GeminiProvider == nil {
		return nil, nil, fmt.Errorf("Gemini model %q requested but GEMINI_API_KEY is not configured", chatCtx.model)
	}

	build := func(mc *provider.ModelContext) (provider.AgentAdapter, error) {
		geminiParams := visionRenderContext(chatCtx, mc).BuildGeminiParams(chatCtx.model)
		provider.ApplyGeminiReasoning(&geminiParams, chatCtx.reasoningEffort)
		applyTurnOutputCapChat(&geminiParams, chatCtx)

		policy := a.buildTurnToolPolicy(ctx, chatCtx, userID, chatMessage)
		specs := a.turnFunctionToolSpecs(ctx, chatCtx, userID, chatMessage.ChatID, policy)
		a.recordToolDefinitionEstimate(mc, geminiFunctionTools(chatCtx.visibleToolSpecs(specs)))
		geminiFunctionTools := geminiFunctionTools(specs)
		toolNames := make([]string, 0, len(geminiFunctionTools))
		for _, t := range geminiFunctionTools {
			if t.OfFunction != nil {
				toolNames = append(toolNames, t.OfFunction.Function.Name)
			}
		}
		a.logger.Info("gemini turn starting",
			zap.String("model", chatCtx.model),
			zap.String("chat_id", chatMessage.ChatID.String()),
			zap.Strings("tools", toolNames),
		)
		return provider.NewGeminiAdapter(a.GeminiProvider, geminiParams, geminiFunctionTools, policy.disabledTools, a.logger), nil
	}
	adapter, _ := build(modelContext)

	return a.runGeneration(ctx, userID, chatJob, chatMessage, chatCtx, adapter, generationOptions{provider: "Gemini", rebuild: build, modelContext: modelContext})
}
