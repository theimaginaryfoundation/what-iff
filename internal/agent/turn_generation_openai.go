package agent

import (
	"context"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/models"

	"github.com/google/uuid"
	"github.com/openai/openai-go/v3/responses"
)

// openAIResponseParamsForChat assembles tools (when enabled) and delegates to ModelContext.BuildOpenAIResponseParams.
func (a *Agent) openAIResponseParamsForChat(ctx context.Context, chatCtx *chatContext, userID uuid.UUID, chatMessage *models.ChatMessage, modelCtx *provider.ModelContext) responses.ResponseNewParams {
	var toolParams []responses.ToolUnionParam
	parallel := false
	policy := a.buildTurnToolPolicy(ctx, chatCtx, userID, chatMessage)
	if policy.toolsEnabled {
		parallel = true
		chatTools := getChatTools(ToolConfig{
			DisabledTools:   policy.disabledTools,
			NativeWebSearch: policy.nativeWebSearch,
		})
		agentTools := getAgentToolsList(policy.disabledTools, policy.showMoodTools)
		turnSpecs := policy.restrictToAllowlist(turnOnlyToolSpecs(chatCtx))
		agentTools = append(agentTools, tools.OpenAIFunctionTools(turnSpecs)...)
		var mcpSpecs []tools.FunctionToolSpec
		if policy.offersMCP() {
			mcpSpecs = policy.restrictToAllowlist(a.prepareTurnMCPToolSpecs(ctx, chatCtx, userID, chatMessage.ChatID, policy.ritualIDs))
		}
		mcpTools := tools.OpenAIFunctionTools(mcpSpecs)
		toolParams = provider.BuildOpenAITools(chatCtx.model, chatTools, agentTools, mcpTools)
		offered := offeredToolNames(append(append(tools.AgentFunctionToolSpecs(policy.showMoodTools), turnSpecs...), mcpSpecs...), policy.disabledTools)
		chatCtx.setOfferedTools(offered)
		a.prepareTurnLoadableTools(ctx, chatCtx, offered)
	} else {
		chatCtx.setOfferedTools(nil) // no tools are offered, so none may run
	}
	a.recordToolDefinitionEstimate(modelCtx, visibleResponsesTools(toolParams, chatCtx.loadedToolFilter()))
	var include []responses.ResponseIncludable
	if policy.nativeWebSearch {
		include = []responses.ResponseIncludable{
			responses.ResponseIncludableWebSearchCallResults,
			responses.ResponseIncludableWebSearchCallActionSources,
		}
	}
	return visionRenderContext(chatCtx, modelCtx).BuildOpenAIResponseParams(provider.OpenAIResponseParamsOptions{
		Model:             chatCtx.model,
		SafetyUserID:      userID.String(),
		MaxOutputTokens:   provider.DefaultMaxContentLength,
		ParallelToolCalls: parallel,
		Tools:             toolParams,
		Instructions:      "",
		Include:           include,
	})
}

func (a *Agent) generateAssistantForMessageOpenAI(ctx context.Context, userID uuid.UUID, chatJob *models.Job, chatMessage *models.ChatMessage, chatCtx *chatContext, modelContext *provider.ModelContext) (*models.ChatMessage, *provider.GenerateResponse, error) {
	// adapter is the turn's current adapter: the Advanced loop may replace it (rebuild), and the
	// hooks below read whichever is current.
	// built keeps every adapter, so provider-native web searches made before a compaction are
	// still saved and counted.
	var adapter *provider.OpenAIAdapter
	var built []*provider.OpenAIAdapter
	build := func(mc *provider.ModelContext) (provider.AgentAdapter, error) {
		params := a.openAIResponseParamsForChat(ctx, chatCtx, userID, chatMessage, mc)
		// A selected reasoning effort (ADR 0x026); none leaves the request as it was.
		provider.ApplyOpenAIReasoning(&params, chatCtx.reasoningEffort)
		applyTurnOutputCapResponses(&params, chatCtx)
		adapter = provider.NewOpenAIAdapter(a.OpenAIProvider, params)
		built = append(built, adapter)
		return adapter, nil
	}
	first, _ := build(modelContext)

	opts := generationOptions{
		provider:     "OpenAI",
		rebuild:      build,
		modelContext: modelContext,
		// Persist any image/code-interpreter attachments (OpenAI-specific). The
		// unified loop returns a provider-agnostic GenerateResponse, so we
		// retrieve the raw response from the adapter to pass provider-specific
		// metadata to SaveMessageAttachments.
		afterSave: func(ctx context.Context, agentMessage *models.ChatMessage) {
			if rawResp := adapter.LastRawResponse(); rawResp != nil {
				unsaved := a.OpenAIProvider.SaveMessageAttachments(ctx, userID, agentMessage.ID, rawResp)
				a.noteUnsavedFiles(ctx, userID, agentMessage.ID, unsaved)
			}
		},
	}
	if !a.FirstPartyWebSearch() {
		opts.mergeToolCalls = func(toolCalls []*models.ToolCall) []*models.ToolCall {
			for _, ad := range built {
				toolCalls = mergeWebSearchToolCalls(toolCalls, webSearchToolCallsFromOpenAIResponses(ad.AllRawResponses()...))
			}
			return toolCalls
		}
		opts.vendorWebSearches = func() int { return sumWebSearches(built) }
	}
	return a.runGeneration(ctx, userID, chatJob, chatMessage, chatCtx, first, opts)
}
