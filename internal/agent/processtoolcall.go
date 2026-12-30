package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/openai/openai-go/v3/responses"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/mcpclient"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// getAgentToolsList returns the list of agent tools for the given context.
// disabledTools, if non-nil, removes tools whose names appear in the set.
func getAgentToolsList(disabledTools map[string]bool, includeMoodTools bool) []responses.ToolUnionParam {
	specs := tools.AgentFunctionToolSpecs(includeMoodTools)
	out := make([]tools.FunctionToolSpec, 0, len(specs))
	for _, spec := range specs {
		if disabledTools[spec.Name] {
			continue
		}
		out = append(out, spec)
	}
	return tools.OpenAIFunctionTools(out)
}

// dispatchToolUse routes a provider-agnostic ToolUse to the appropriate tool
// implementation. Both the OpenAI and Claude paths converge here since tool
// inputs are normalized to json.RawMessage before reaching this function.
//
// A call is refused unless the model was offered that tool for this turn (or sub-agent loop): the
// set is recorded when the tools are built (chatContext.setOfferedTools). A model can emit a tool
// name it was never given, such as one the chat policy hides, so being offered, not merely having
// a handler, is what authorises a call.
func (a *Agent) dispatchToolUse(ctx context.Context, chatCtx *chatContext, use provider.ToolUse) (string, []*models.FileAttachment, error) {
	if !chatCtx.toolOffered(use.Name) {
		if reason, ok := chatCtx.withheldMCPTool(use.Name); ok {
			return "", nil, errors.New(reason)
		}
		return "", nil, fmt.Errorf("tool %q is not available in this conversation", use.Name)
	}
	if chatCtx.builtinToolNeedsLoad(use.Name) {
		return "", nil, fmt.Errorf("tool %q is not loaded in this chat; call %q with tools [%q] first", use.Name, tools.LoadToolsToolSpec.Name, use.Name)
	}
	// An approval-required tool runs only through the approval gate (tool_approval.go), never a
	// plain handler of the same name, so nothing can register its way around the gate.
	if gated, ok := a.approvalGatedTools(chatCtx)[use.Name]; ok {
		out, err := a.runApprovalGated(withTurnChatContext(ctx, chatCtx), chatCtx, use.Name, gated, use.Input)
		return out, nil, err
	}
	if tools.ToolRequiresApproval(use.Name) {
		return "", nil, fmt.Errorf("tool %q needs the user's approval and can't run in this build", use.Name)
	}
	handler, ok := a.toolHandlers(chatCtx)[use.Name]
	if !ok {
		if strings.HasPrefix(use.Name, "mcp__") {
			return a.dispatchMCPToolUse(ctx, chatCtx, use)
		}
		return "", nil, fmt.Errorf("unknown tool: %s", use.Name)
	}
	// Tools a build contributes see the turn's chat context too (turnChatContextFrom).
	ctx = withTurnChatContext(ctx, chatCtx)
	if a.buildAsksFirst(ctx, chatCtx, use) {
		return a.runAskedFirst(ctx, chatCtx, use, fmt.Sprintf("Use “%s”", use.Name), handler)
	}
	return handler(ctx, use.Input)
}

type toolHandler func(context.Context, []byte) (string, []*models.FileAttachment, error)

func (a *Agent) toolHandlers(chatCtx *chatContext) map[string]toolHandler {
	handlers := map[string]toolHandler{
		tools.UpdateScratchpadToolSpec.Name: func(ctx context.Context, input []byte) (string, []*models.FileAttachment, error) {
			out, err := a.scratchpadTool.UpdateScratchpadTool(ctx, chatCtx.chat, input)
			return out, nil, err
		},
		tools.CreateMemoryToolSpec.Name: func(ctx context.Context, input []byte) (string, []*models.FileAttachment, error) {
			out, err := a.memoryTool.CreateMemoryToolAs(ctx, chatCtx.chat, a.createMemoryOrigin(ctx, chatCtx), a.createMemoryNames(ctx, chatCtx), input)
			return out, nil, err
		},
		tools.ArchiveMemoryToolSpec.Name: func(ctx context.Context, input []byte) (string, []*models.FileAttachment, error) {
			out, err := a.archiveMemoryTool.Archive(ctx, chatCtx.chat, chatCtx.externalMemoryChat(), input)
			return out, nil, err
		},
		tools.ListToolSpec.Name: func(ctx context.Context, input []byte) (string, []*models.FileAttachment, error) {
			out, err := a.listTool.ListWithScope(ctx, chatCtx.chat, input, tools.ListScope{
				MCPServers: func(ctx context.Context) ([]*models.MCPServer, error) {
					return a.mcpServersInScope(ctx, chatCtx)
				},
				LoadedSkillIDs:  chatCtx.loadedSkillIDs(),
				OtherConnectors: a.otherConnectorsForList(chatCtx),
			})
			return out, nil, err
		},
		tools.LoadSkillToolSpec.Name: func(ctx context.Context, input []byte) (string, []*models.FileAttachment, error) {
			out, err := a.loadSkillTool(ctx, chatCtx, input)
			return out, nil, err
		},
		tools.UnloadSkillToolSpec.Name: func(ctx context.Context, input []byte) (string, []*models.FileAttachment, error) {
			out, err := a.unloadSkillTool(ctx, chatCtx, input)
			return out, nil, err
		},
		tools.MoveFilesToolSpec.Name: func(ctx context.Context, input []byte) (string, []*models.FileAttachment, error) {
			// Files made earlier in the turn are not stored yet: move_files renames and files them by
			// name before the reply saves them (what-iff#547).
			ctx = tools.WithPendingTurnFileEditor(ctx, chatCtx.editPendingTurnFile)
			// Their names, for the error a name that matches none of them gets (what-iff#763).
			ctx = tools.WithPendingTurnFiles(ctx, chatCtx.pendingTurnFiles)
			out, err := a.moveFilesTool.Move(ctx, chatCtx.chat, input)
			return out, nil, err
		},
		tools.EntityWriteToolSpec.Name: func(ctx context.Context, input []byte) (string, []*models.FileAttachment, error) {
			out, err := a.entityTool.Write(ctx, chatCtx.chat, input)
			return out, nil, err
		},
		tools.EntityGetToolSpec.Name: func(ctx context.Context, input []byte) (string, []*models.FileAttachment, error) {
			out, err := a.entityTool.Get(ctx, chatCtx.chat, input)
			return out, nil, err
		},
		tools.AgentFileWriteToolSpec.Name: func(ctx context.Context, input []byte) (string, []*models.FileAttachment, error) {
			out, err := a.agentFileTool.Write(ctx, chatCtx.chat, input)
			return out, nil, err
		},
		tools.AgentFileReadToolSpec.Name: func(ctx context.Context, input []byte) (string, []*models.FileAttachment, error) {
			out, err := a.agentFileTool.Read(ctx, chatCtx.chat, input)
			return out, nil, err
		},
		tools.DiagramToolSpec.Name: func(ctx context.Context, input []byte) (string, []*models.FileAttachment, error) {
			out, err := a.diagramTool.Run(ctx, chatCtx.chat, input)
			return out, nil, err
		},
		tools.FileCommentsToolSpec.Name: func(ctx context.Context, input []byte) (string, []*models.FileAttachment, error) {
			out, err := a.fileCommentsTool.Run(ctx, chatCtx.chat, input)
			return out, nil, err
		},
		tools.UpdatePlanToolSpec.Name: func(_ context.Context, input []byte) (string, []*models.FileAttachment, error) {
			out, err := updatePlanTool(chatCtx, input)
			return out, nil, err
		},
		tools.SetupConnectorToolSpec.Name: func(ctx context.Context, input []byte) (string, []*models.FileAttachment, error) {
			out, err := a.setupConnectorTool(ctx, chatCtx, input)
			return out, nil, err
		},
		tools.AskUserToolSpec.Name: func(ctx context.Context, input []byte) (string, []*models.FileAttachment, error) {
			out, err := a.askUserTool(ctx, chatCtx, input)
			return out, nil, err
		},
		tools.ListMoodsToolSpec.Name: func(ctx context.Context, input []byte) (string, []*models.FileAttachment, error) {
			out, err := a.listMoodsTool(ctx, chatCtx, input)
			return out, nil, err
		},
		tools.ChangeMoodToolSpec.Name: func(ctx context.Context, input []byte) (string, []*models.FileAttachment, error) {
			out, err := a.changeMoodTool(ctx, chatCtx, input)
			return out, nil, err
		},
		tools.RunSubagentToolSpec.Name: func(ctx context.Context, input []byte) (string, []*models.FileAttachment, error) {
			out, err := a.runSubagentTool(ctx, chatCtx, input)
			return out, nil, err
		},
		tools.CreateAgentJobToolSpec.Name: func(ctx context.Context, input []byte) (string, []*models.FileAttachment, error) {
			out, err := a.createAgentJobTool(ctx, chatCtx.chat, input)
			return out, nil, err
		},
		tools.UpdateAgentJobToolSpec.Name: func(ctx context.Context, input []byte) (string, []*models.FileAttachment, error) {
			out, err := a.updateAgentJobTool(ctx, chatCtx.chat, input)
			return out, nil, err
		},
		tools.LoadToolsToolSpec.Name: func(ctx context.Context, input []byte) (string, []*models.FileAttachment, error) {
			out, err := a.loadMCPToolsTool(ctx, chatCtx, input)
			return out, nil, err
		},
		tools.UnloadToolsToolSpec.Name: func(ctx context.Context, input []byte) (string, []*models.FileAttachment, error) {
			out, err := a.unloadMCPToolsTool(ctx, chatCtx, input)
			return out, nil, err
		},
		tools.GenerateImageToolSpec.Name: func(ctx context.Context, input []byte) (string, []*models.FileAttachment, error) {
			return a.generateImageTool(ctx, chatCtx.chat, input)
		},
		tools.GenerateExpressionsToolSpec.Name: func(ctx context.Context, input []byte) (string, []*models.FileAttachment, error) {
			out, err := a.generateExpressionsTool(ctx, chatCtx, input)
			return out, nil, err
		},
		tools.WebSearchFunctionToolSpec.Name: func(ctx context.Context, input []byte) (string, []*models.FileAttachment, error) {
			out, err := a.webSearchTool(ctx, input)
			return out, nil, err
		},
		tools.FetchPageToolSpec.Name: func(ctx context.Context, input []byte) (string, []*models.FileAttachment, error) {
			out, err := a.fetchPageTool(ctx, input)
			return out, nil, err
		},
		tools.RecallToolSpec.Name: func(ctx context.Context, input []byte) (string, []*models.FileAttachment, error) {
			// Files made earlier in the turn are not stored yet; fetch finds them by name (what-iff#547).
			ctx = tools.WithPendingTurnFiles(ctx, chatCtx.pendingTurnFiles)
			ctx = tools.WithAnsweringMessage(ctx, chatCtx.triggerMessageID)
			out, memories, attachments, err := a.recallTool.Recall(ctx, chatCtx.chat, input)
			if err == nil && len(memories) > 0 {
				chatCtx.addLoadedMemories(memories)
			}
			return out, attachments, err
		},
	}
	if extraToolHandlersForChat != nil {
		for name, h := range extraToolHandlersForChat(a, chatCtx.chat) {
			if h == nil {
				continue
			}
			handlers[name] = toolHandler(h)
		}
	}
	return handlers
}

func (a *Agent) dispatchMCPToolUse(ctx context.Context, chatCtx *chatContext, use provider.ToolUse) (string, []*models.FileAttachment, error) {
	servers, err := a.callableMCPServers(ctx, chatCtx, use.Name)
	if err != nil {
		return "", nil, err
	}
	if !a.buildAsksFirst(ctx, chatCtx, use) {
		return a.callMCPTool(ctx, chatCtx, servers, use)
	}
	return a.runAskedFirst(ctx, chatCtx, use, connectorToolTitle(servers, use.Name), func(ctx context.Context, _ []byte) (string, []*models.FileAttachment, error) {
		// The connector may have been taken off the thread while the card waited.
		servers, err := a.callableMCPServers(ctx, chatCtx, use.Name)
		if err != nil {
			return "", nil, err
		}
		return a.callMCPTool(ctx, chatCtx, servers, use)
	})
}

// callableMCPServers returns the turn's in-scope connectors, or why the tool can't be called now.
func (a *Agent) callableMCPServers(ctx context.Context, chatCtx *chatContext, toolName string) ([]*models.MCPServer, error) {
	if a.mcpClient == nil {
		return nil, fmt.Errorf("mcp client is not configured")
	}
	if chatCtx == nil || chatCtx.chat == nil {
		return nil, fmt.Errorf("mcp tool requires an active chat context")
	}
	// The in-scope connectors (thread-attached + active skills'), same set list/load see. A tool
	// whose connector fell out of scope (e.g. its Mode was switched away) is not callable even
	// if its loaded state persists.
	servers, err := a.mcpServersInScope(ctx, chatCtx)
	if err != nil {
		a.logger.Warn("failed to resolve in-scope MCP connectors for dispatch",
			zap.String("chat_id", chatCtx.chat.ID.String()),
			zap.String("user_id", chatCtx.userID.String()),
			zap.Error(err))
		return nil, fmt.Errorf("unable to resolve the connectors available in this chat; retry the call")
	}
	if len(chatCtx.mcpServers) == 0 {
		// Cache miss: remember the scope together with the chat's loaded-tool state.
		loadedByServer, err := a.ds.ListChatMCPLoadedTools(ctx, chatCtx.userID, chatCtx.chat.ID)
		if err != nil {
			a.logger.Warn("failed to load chat MCP loaded-tool state for dispatch",
				zap.String("chat_id", chatCtx.chat.ID.String()),
				zap.String("user_id", chatCtx.userID.String()),
				zap.Error(err))
			return nil, fmt.Errorf("unable to read loaded MCP tool state; retry after loading tools again")
		}
		chatCtx.setMCPServerCache(servers, loadedByServer)
	}
	if !chatCtx.subagent && !mcpToolIsLoaded(chatCtx, toolName) {
		if mcpToolLoadedOutOfScope(chatCtx, servers, toolName) {
			return nil, fmt.Errorf("mcp tool %q belongs to a connector that is not in scope right now (it comes from a skill that is not active); it can't be called until that skill is active again", toolName)
		}
		return nil, fmt.Errorf("mcp tool %q is not loaded for this chat; call %q first", toolName, tools.LoadToolsToolSpec.Name)
	}
	return servers, nil
}

// callMCPTool runs a connector's tool that callableMCPServers let through.
func (a *Agent) callMCPTool(ctx context.Context, chatCtx *chatContext, servers []*models.MCPServer, use provider.ToolUse) (string, []*models.FileAttachment, error) {
	// A server may ask the person for input while its tool runs (elicitation, ADR 0x042).
	out, err := a.mcpClient.CallToolByFullNameWithSessionStateDetailed(a.elicitationContext(ctx, chatCtx), servers, use.Name, use.Input, sessionStateFromChatContext(chatCtx))
	if err != nil {
		var scopeErr *mcpclient.InsufficientScopeError
		if errors.As(err, &scopeErr) {
			if server := findMCPServerByID(servers, scopeErr.ServerID); server != nil {
				return "", nil, &stepUpError{message: a.stepUpMCPAccess(ctx, chatCtx.userID, server, scopeErr).message, cause: scopeErr}
			}
			a.logger.Warn("an MCP server asked for more access, but its connector is not in this turn's scope",
				zap.String("mcp_server_id", scopeErr.ServerID.String()))
		}
		return "", nil, err
	}
	if out.UIResourceURI != "" {
		// The tool has an MCP App (ADR 0x042): the saved call carries what the chat needs to show it.
		// Before the error check: a server may hand the work to a form and mark that result isError so
		// the model stops (GitHub's write tools do). The form is still the person's to submit.
		app := mcpAppForResult(out)
		app.Unattended = !chatCtx.attended()
		chatCtx.recordMCPApp(toolUseIDFrom(ctx), app)
	}
	if err := out.Err(); err != nil {
		// A tool-reported failure (isError) reaches the model as its error text and nothing else.
		// Media in an error result is not kept: no handler returns attachments alongside an error,
		// and keeping them would send them to the model, the sandbox turn files and the saved reply.
		return "", nil, err
	}
	return out.Output, out.GeneratedAttachments, nil
}

// mcpToolLoadedOutOfScope reports whether the tool is recorded as loaded for a connector that
// is not among inScopeServers, so dispatch can say why it is refused. The caller passes the
// resolved scope (from mcpServersInScope) rather than this reading chatCtx.mcpServers, which is
// empty until the turn's cache is filled and would make every loaded tool look out of scope.
func mcpToolLoadedOutOfScope(chatCtx *chatContext, inScopeServers []*models.MCPServer, fullToolName string) bool {
	if chatCtx == nil {
		return false
	}
	name := strings.TrimSpace(fullToolName)
	inScope := make(map[uuid.UUID]struct{}, len(inScopeServers))
	for _, server := range inScopeServers {
		if server != nil {
			inScope[server.ID] = struct{}{}
		}
	}
	for serverID, set := range chatCtx.loadedMCPTools {
		if _, ok := inScope[serverID]; ok {
			continue
		}
		if _, ok := set[name]; ok {
			return true
		}
	}
	return false
}

func mcpToolIsLoaded(chatCtx *chatContext, fullToolName string) bool {
	if chatCtx == nil {
		return false
	}
	name := strings.TrimSpace(fullToolName)
	if name == "" {
		return false
	}
	for _, server := range chatCtx.mcpServers {
		if server == nil || server.ID == uuid.Nil {
			continue
		}
		set := chatCtx.loadedMCPTools[server.ID]
		if len(set) == 0 {
			continue
		}
		if _, ok := set[name]; ok {
			return true
		}
	}
	return false
}
