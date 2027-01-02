package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	agenttools "github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/metering"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/planlimits"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"
	"go.uber.org/zap"
)

type runSubagentToolArgs struct {
	Message       string   `json:"message"`
	PersonalityID string   `json:"personality_id,omitempty"`
	Model         string   `json:"model,omitempty"`
	SkillIDs      []string `json:"skill_ids,omitempty"`
	// RitualIDsAlias is not advertised in the tool spec. It is decoded only so a sandboxed chat
	// can refuse a model that passes skills under the internal name ("ritual_ids"); a
	// chat that is not sandboxed ignores it, as before.
	RitualIDsAlias []string `json:"ritual_ids,omitempty"`
}

// sandboxedSubagentRefusal returns the refusal for a run_subagent call a sandboxed chat may not
// make, or "". A sub-agent started from a sandboxed chat runs as that chat's own persona and with
// no skills: another personality's system prompt, or a skill's text and the MCP servers linked to
// it, are the owner's account data, and the result returns into a conversation a stranger reads.
// A personality_id equal to the chat's own persona is a no-op and allowed.
func sandboxedSubagentRefusal(chat *models.Chat, args runSubagentToolArgs) string {
	const note = "personality_id and skill_ids are not available in this sandboxed conversation: the sub-agent runs as this conversation's own personality with no skills"
	if p := strings.TrimSpace(args.PersonalityID); p != "" {
		id, err := uuid.Parse(p)
		if err != nil || id != chat.PersonalityID {
			return note
		}
	}
	for _, ids := range [][]string{args.SkillIDs, args.RitualIDsAlias} {
		for _, id := range ids {
			if strings.TrimSpace(id) != "" {
				return note
			}
		}
	}
	return ""
}

type runSubagentToolResult struct {
	Success       bool   `json:"success"`
	Model         string `json:"model,omitempty"`
	ModelID       string `json:"model_id,omitempty"`
	PersonalityID string `json:"personality_id,omitempty"`
	Output        string `json:"output,omitempty"`
	Error         string `json:"error,omitempty"`
}

type subagentCallResult struct {
	Output      string
	InputTokens int64
	// ReasoningEffort is the effort the sub-agent's model ran at, inherited from the turn, when it
	// is above the model's native level (models.ReasoningEffortAboveNative); "" when the turn
	// selected none, the model has no effort control, or it reasons that much unasked.
	ReasoningEffort models.ReasoningEffort
	// Calls is the usage of each model call the sub-agent made, for metering.
	Calls []provider.CallUsage
}

// errSubagentNoAnswer is a sub-agent whose model finished without writing any text.
var errSubagentNoAnswer = errors.New("the sub-agent's model returned no answer")

// subagentCalls is a sub-agent's per-call usage: the adapter's when it reports it, else the
// final response's tokens as one call.
func subagentCalls(adapter provider.AgentAdapter, final *provider.GenerateResponse) []provider.CallUsage {
	if rep, ok := adapter.(provider.UsageReporter); ok {
		if calls := rep.CallUsage(); len(calls) > 0 {
			return calls
		}
	}
	if final == nil {
		return nil
	}
	return []provider.CallUsage{{InputTokens: final.InputTokens, OutputTokens: final.OutputTokens}}
}

// finishedSubagent is the result of a sub-agent whose loop ended with final. A final reply with no
// text is errSubagentNoAnswer: passed on as a success it would read as an answer that says nothing.
// The result comes with that error too, because the calls were made and are metered.
func finishedSubagent(adapter provider.AgentAdapter, final *provider.GenerateResponse) (*subagentCallResult, error) {
	result := &subagentCallResult{Calls: subagentCalls(adapter, final)}
	if final != nil {
		result.Output = strings.TrimSpace(final.Text)
		result.InputTokens = final.InputTokens
	}
	if result.Output == "" {
		return result, errSubagentNoAnswer
	}
	return result, nil
}

func (a *Agent) runSubagentTool(ctx context.Context, chatCtx *chatContext, args []byte) (string, error) {
	var toolArgs runSubagentToolArgs
	if err := json.Unmarshal(args, &toolArgs); err != nil {
		return marshalSubagentToolResult(runSubagentToolResult{
			Success: false,
			Error:   fmt.Sprintf("invalid arguments: %v", err),
		})
	}

	message := strings.TrimSpace(toolArgs.Message)
	if message == "" {
		return marshalSubagentToolResult(runSubagentToolResult{
			Success: false,
			Error:   "message is required",
		})
	}

	if chatCtx.chat.IsSandboxed() {
		if refusal := sandboxedSubagentRefusal(chatCtx.chat, toolArgs); refusal != "" {
			return marshalSubagentToolResult(runSubagentToolResult{Success: false, Error: refusal})
		}
		// Whatever a sandboxed chat passed, it gets no other persona and no skills.
		toolArgs.PersonalityID, toolArgs.SkillIDs, toolArgs.RitualIDsAlias = "", nil, nil
	}

	modelName := chatCtx.model
	modelID := chatCtx.chat.ModelID
	if strings.TrimSpace(toolArgs.Model) != "" {
		modelInput := strings.TrimSpace(toolArgs.Model)
		var overrideModel *models.Model
		// Try UUID first; fall back to case-insensitive name lookup.
		if overrideModelID, parseErr := uuid.Parse(modelInput); parseErr == nil {
			m, err := a.findModelByID(ctx, chatCtx.chat.UserID, overrideModelID)
			if err != nil {
				return marshalSubagentToolResult(runSubagentToolResult{
					Success: false,
					Error:   modelReferenceMessage(a.logger, err),
				})
			}
			overrideModel = m
		} else {
			m, err := a.findModelByName(ctx, chatCtx.chat.UserID, modelInput)
			if err != nil {
				return marshalSubagentToolResult(runSubagentToolResult{
					Success: false,
					Error:   modelReferenceMessage(a.logger, err),
				})
			}
			overrideModel = m
		}
		modelID = overrideModel.ID
		modelName = overrideModel.Name
	}
	caps, err := a.subagentCapabilitiesFor(ctx, chatCtx.chat.UserID, modelID, modelName)
	if err != nil {
		return marshalSubagentToolResult(runSubagentToolResult{
			Success: false,
			Model:   modelName,
			ModelID: optionalUUIDString(modelID),
			Error:   err.Error(),
		})
	}

	personalityID := chatCtx.chat.PersonalityID
	systemPrompt := chatCtx.chat.SystemPrompt
	scratchpad := chatCtx.chat.Scratchpad
	if strings.TrimSpace(toolArgs.PersonalityID) != "" {
		overridePersonalityID, err := uuid.Parse(strings.TrimSpace(toolArgs.PersonalityID))
		if err != nil {
			return marshalSubagentToolResult(runSubagentToolResult{
				Success: false,
				Error:   "personality_id must be a valid UUID",
			})
		}
		personality, err := a.ds.GetPersonality(ctx, chatCtx.chat.UserID, overridePersonalityID)
		if err != nil {
			return marshalSubagentToolResult(runSubagentToolResult{
				Success: false,
				Error:   fmt.Sprintf("failed to get personality: %v", err),
			})
		}
		personalityID = personality.ID
		systemPrompt = personality.SystemPrompt
		scratchpad = personality.Scratchpad
	}
	scratchpad = subagentScratchpad(chatCtx.chat, scratchpad)

	// The skills' text goes into the message; their ids say which MCP servers to load.
	skills, err := a.subagentSkills(ctx, chatCtx, toolArgs.SkillIDs)
	if err != nil {
		return marshalSubagentToolResult(runSubagentToolResult{
			Success: false,
			Error:   err.Error(),
		})
	}
	message += FormatSkills(skills)

	subModelTier := ""
	m, err := a.ds.GetModelByName(ctx, modelName)
	if err != nil {
		m = nil // no row; a plan with limits refuses it below
	}
	if m != nil {
		subModelTier = m.SubscriptionTier
	}
	if caps.connection == nil { // a model on the account's own connection runs on their key
		if err := planlimits.CheckModel(ctx, chatCtx.chat.UserID, m); err != nil {
			return marshalSubagentToolResult(runSubagentToolResult{
				Success: false,
				Model:   modelName,
				Error:   err.Error(),
			})
		}
	}
	qd := a.meter.Check(ctx, chatCtx.chat.UserID, subModelTier, models.ActionTypeJobRun)
	if !qd.Allowed {
		reason := "active subscription or quota required for subagent"
		if qd.Err != nil {
			// The meter could not decide, which says nothing about the account's plan.
			a.logger.Error("run_subagent: quota check failed", zap.String("user_id", chatCtx.chat.UserID.String()), zap.Error(qd.Err))
			reason = "the account's quota could not be checked; try again"
		}
		return marshalSubagentToolResult(runSubagentToolResult{
			Success: false,
			Error:   reason,
		})
	}

	modelContext := buildSubagentModelContext(a.baseSystemPromptForChat(ctx, chatCtx.chat), systemPrompt, scratchpad, message)
	subagentCtx := telemetry.WithCallPath(ctx, telemetry.CallPathSubagent)
	// The sub-agent inherits the turn's selected reasoning effort (ADR 0x026), only when the turn's
	// own model runs with one: a selection the parent model ignores does not start reasoning (and
	// its cost) in the sub-agent.
	if chatCtx.reasoningEffort != "" {
		subagentCtx = withSubagentReasoningEffort(subagentCtx, chatCtx.turnSettings.ReasoningEffort)
	}
	// A build's allowlist for the turn also bounds the sub-agent's MCP tools (toolAllowlistForChat).
	subagentCtx = withSubagentToolAllowlist(subagentCtx, chatCtx.toolAllowlist)
	callResult, err := a.callSubagentModelWithCaps(subagentCtx, chatCtx.chat.UserID, caps, modelName, modelContext, SkillIDs(skills), chatCtx.chat.IsSandboxed())
	if callResult != nil && (err == nil || len(callResult.Calls) > 0) {
		// The meter computes subagent LLM credits and records nothing when the charge rounds to
		// zero (subagent job runs are never free chat). A sub-agent that failed after making
		// calls is recorded too: the calls were made.
		a.meter.Record(context.WithoutCancel(ctx), qd, metering.Usage{
			UserID:          chatCtx.chat.UserID,
			ActionType:      models.ActionTypeJobRun,
			Model:           modelName,
			ChatID:          chatCtx.chat.ID.String(),
			Tokens:          callResult.InputTokens,
			SubagentRun:     true,
			ReasoningEffort: string(callResult.ReasoningEffort),
			Calls:           callResult.Calls,
			CallsReported:   len(callResult.Calls) > 0,
			TurnID:          chatCtx.turnID,
			Source:          metering.TurnSourceFromContext(ctx),
			OwnKey:          a.ownKey(caps.connection),
		})
	}
	if err != nil {
		return marshalSubagentToolResult(runSubagentToolResult{
			Success:       false,
			Model:         modelName,
			ModelID:       optionalUUIDString(modelID),
			PersonalityID: optionalUUIDString(personalityID),
			Error:         err.Error(),
		})
	}
	return marshalSubagentToolResult(runSubagentToolResult{
		Success:       true,
		Model:         modelName,
		ModelID:       optionalUUIDString(modelID),
		PersonalityID: optionalUUIDString(personalityID),
		Output:        callResult.Output,
	})
}

// findModelByID looks up a model the account can use by ID.
func (a *Agent) findModelByID(ctx context.Context, userID, modelID uuid.UUID) (*models.Model, error) {
	return a.resolveModelByReference(ctx, modelID.String(), modelResolverOptions{
		AllowDisplayName: false,
		AllowPrefixMatch: false,
		UserID:           userID,
	})
}

// findModelByName looks up a model the account can use by case-insensitive name match.
func (a *Agent) findModelByName(ctx context.Context, userID uuid.UUID, name string) (*models.Model, error) {
	return a.resolveModelByReference(ctx, name, modelResolverOptions{
		AllowDisplayName: true,
		AllowPrefixMatch: true,
		UserID:           userID,
	})
}

// subagentScratchpad is the scratchpad a sub-agent started from chat receives. A sandboxed chat
// gives it the chat's own sandbox scratchpad whatever was passed (the sub-agent runs as the chat's
// personality there), never a personality's scratchpad, which is shared across its conversations.
func subagentScratchpad(chat *models.Chat, scratchpad string) string {
	if chat.IsSandboxed() {
		return chat.Scratchpad
	}
	return scratchpad
}

// buildSubagentModelContext is a sub-agent's context: the base prompt ("" is What Iff's own,
// baseSystemPrompt) merged with the personality prompt, the scratchpad, then the task.
func buildSubagentModelContext(basePrompt, systemPrompt, scratchpad, message string) *provider.ModelContext {
	if basePrompt == "" {
		basePrompt = baseSystemPrompt
	}
	modelContext := &provider.ModelContext{}
	modelContext.Append(provider.SegmentKindSystemPrompt, provider.RoleDeveloper, joinSystemPrompt(basePrompt, systemPrompt), true)
	if strings.TrimSpace(scratchpad) != "" {
		modelContext.Append(provider.SegmentKindScratchpad, provider.RoleDeveloper, scratchpad, true)
	}
	modelContext.AppendUserMessage(provider.RoleUser, message, nil, false)
	return modelContext
}

// subagentModelCapabilities is what the models table (falling back to the seed
// catalog) says the subagent's target model can do. It is the same ToolSupport /
// VisionSupport data a normal chat turn is gated on (chat.ToolsEnabled,
// chatContext.modelVisionSupport), so a subagent never asks a model for more than
// a chat with that model would.
type subagentModelCapabilities struct {
	Provider      string
	ToolSupport   bool
	VisionSupport bool
	// ReasoningSupport is the model row's (with any admin override); "" derives it.
	ReasoningSupport models.ReasoningSupport
	// connection is the provider connection that serves the model, when it needs
	// its own client (ADR 0x027); nil for the built-in providers' paths.
	connection *ConnectionEndpoint
}

// providerName names the model's provider in errors. A connection's model is named by its connection:
// the catalog does not know it.
func (c subagentModelCapabilities) providerName(modelName string) models.ModelProvider {
	if c.connection != nil {
		return models.ModelProvider(c.Provider)
	}
	return models.ProviderForModel(c.Provider, modelName)
}

// checkToolSupport refuses connector tools for a model that is not flagged tool-capable.
func (c subagentModelCapabilities) checkToolSupport(modelName string, specs []agenttools.FunctionToolSpec) error {
	if len(specs) == 0 || c.ToolSupport {
		return nil
	}
	return errSubagentToolsUnsupported(c.providerName(modelName), modelName, len(specs))
}

// reasoningSupport is the sub-agent model's reasoning support.
func (c subagentModelCapabilities) reasoningSupport(modelName string) models.ReasoningSupport {
	if c.ReasoningSupport.Valid() {
		return c.ReasoningSupport
	}
	return models.ReasoningSupportFor(c.Provider, modelName)
}

func (a *Agent) subagentModelCapabilities(ctx context.Context, modelName string) subagentModelCapabilities {
	if a.ds != nil {
		if m, err := a.ds.GetModelByName(ctx, modelName); err == nil && m != nil {
			return subagentModelCapabilities{Provider: m.Provider, ToolSupport: m.ToolSupport, VisionSupport: m.VisionSupport, ReasoningSupport: m.ReasoningSupport}
		}
	}
	// No row: use the seed catalog, and otherwise assume the pre-existing behaviour
	// (tools allowed) since we have no capability data that says otherwise.
	if cfg := models.CatalogModel(modelName); cfg != nil {
		return subagentModelCapabilities{Provider: string(cfg.Provider), ToolSupport: cfg.ToolSupport, VisionSupport: cfg.VisionSupport}
	}
	return subagentModelCapabilities{ToolSupport: true}
}

// subagentCapabilitiesFor is subagentModelCapabilities for the model the
// sub-agent was given by ID, read from its row, so a model from one of the
// account's provider connections keeps its connection. A model turned off, or
// whose connection is gone, fails here rather than at the provider.
func (a *Agent) subagentCapabilitiesFor(ctx context.Context, userID, modelID uuid.UUID, modelName string) (subagentModelCapabilities, error) {
	if a.ds == nil || modelID == uuid.Nil {
		return a.subagentModelCapabilities(ctx, modelName), nil
	}
	m, err := a.ds.GetModel(ctx, modelID)
	if errors.Is(err, datastore.ErrModelNotFound) {
		m, err = a.ds.GetDisabledConnectionModel(ctx, modelID)
		if errors.Is(err, datastore.ErrModelNotFound) {
			// No row by that ID: a catalog model by name, as before.
			return a.subagentModelCapabilities(ctx, modelName), nil
		}
	}
	if err != nil {
		// Anything else is the datastore failing, not a missing model: say so
		// rather than run the sub-agent on what a missing model would get.
		return subagentModelCapabilities{}, fmt.Errorf("read the sub-agent's model: %w", err)
	}
	if m.ConnectionID == nil {
		return a.subagentModelCapabilities(ctx, modelName), nil
	}
	conn, err := a.connectionFor(ctx, userID, m)
	if err != nil {
		return subagentModelCapabilities{}, err
	}
	return subagentModelCapabilities{Provider: m.Provider, ToolSupport: m.ToolSupport, VisionSupport: m.VisionSupport, ReasoningSupport: m.ReasoningSupport, connection: conn}, nil
}

// errSubagentToolsUnsupported reports that the selected skills would hand the
// subagent MCP tools but the target model is not flagged tool-capable. Failing
// loudly beats silently dropping the tools (the skill would run without the
// capability it exists for) or sending tools the model cannot call.
func errSubagentToolsUnsupported(provider models.ModelProvider, modelName string, toolCount int) error {
	return fmt.Errorf("%s model %q does not support tool calling, but the selected skills provide %d MCP tool(s); "+
		"choose a tool-capable model or run the subagent without skill_ids", provider, modelName, toolCount)
}

// subagentToolContext is the context a sub-agent's tool loop runs under. Its chat is a fresh
// conversation, but it carries the PARENT chat's sandbox, so every tool the sub-agent can
// invoke is gated exactly as it would be in the chat that started it.
//
// mcpServers are the skills' connectors. A sub-agent has no load_tools, so dispatch runs any of their
// tools it was offered (chatContext.subagent). It has no prompt job either, so it is unattended
// whatever turn started it (chatContext.attended), and a connector's unattended_writes setting limits
// it.
func subagentToolContext(userID uuid.UUID, modelName string, sandboxed bool, mcpServers []*models.MCPServer, offered map[string]struct{}) *chatContext {
	c := &chatContext{
		userID:     userID,
		chat:       &models.Chat{ID: uuid.New(), UserID: userID, ContextScope: sandboxScope(sandboxed)},
		mcpServers: mcpServers,
		model:      modelName,
		subagent:   true,
	}
	c.setOfferedTools(offered)
	return c
}

// sandboxed is the parent chat's sandbox: the sub-agent's tool loop inherits it.
func (a *Agent) callSubagentModel(ctx context.Context, userID uuid.UUID, modelName string, modelContext *provider.ModelContext, skillIDs []uuid.UUID, sandboxed bool) (*subagentCallResult, error) {
	return a.callSubagentModelWithCaps(ctx, userID, a.subagentModelCapabilities(ctx, modelName), modelName, modelContext, skillIDs, sandboxed)
}

// callSubagentModelWithCaps is callSubagentModel with the model's capabilities already read.
func (a *Agent) callSubagentModelWithCaps(ctx context.Context, userID uuid.UUID, caps subagentModelCapabilities, modelName string, modelContext *provider.ModelContext, skillIDs []uuid.UUID, sandboxed bool) (*subagentCallResult, error) {
	// This wrapper exists to derive the effort once: the parent turn's selected effort (carried on
	// ctx by withSubagentReasoningEffort) mapped onto the sub-agent's own model. The call itself is
	// callSubagentModelWithEffort; the effort is also reported back for metering when it is above the
	// model's native level.
	effort := models.EffectiveReasoningEffort(caps.reasoningSupport(modelName), subagentReasoningEffort(ctx))
	result, err := a.callSubagentModelWithEffort(ctx, userID, caps, modelName, modelContext, skillIDs, sandboxed, effort)
	if result != nil {
		result.ReasoningEffort = models.ReasoningEffortAboveNative(caps.Provider, modelName, effort)
	}
	return result, err
}

func (a *Agent) callSubagentModelWithEffort(ctx context.Context, userID uuid.UUID, caps subagentModelCapabilities, modelName string, modelContext *provider.ModelContext, skillIDs []uuid.UUID, sandboxed bool, effort models.ReasoningEffort) (*subagentCallResult, error) {
	modelProvider := caps.Provider
	conn := caps.connection
	anthropicConnection := conn != nil && conn.Flavor == ConnectionFlavorAnthropic
	if (conn != nil && !anthropicConnection) || (conn == nil && models.UsesOpenAIChatCompletionsAPI(modelProvider, modelName)) {
		return a.callSubagentChatCompletions(ctx, userID, caps, modelName, modelContext, skillIDs, sandboxed)
	}

	if anthropicConnection || models.UsesAnthropicMessagesAPI(modelProvider, modelName) {
		// z.ai GLM shares the Messages API but uses a different client, as does a
		// provider connection.
		claudeProvider, _, err := a.claudeProviderForModel(&chatContext{model: modelName, modelProvider: modelProvider, connection: conn})
		if err != nil {
			return nil, err
		}
		sv := models.SafetyViolationProviderAnthropic
		if anthropicConnection {
			_, sv = connectionLabels(conn.Preset)
		}
		zai := models.IsZAIModel(modelProvider, modelName)
		claudeParams := modelContext.BuildClaudeParams(modelName)
		replayThinking := false
		if zai {
			// GLM reasons whether or not an effort was selected, so its reasoning is always bounded,
			// as on a chat turn (generateAssistantForMessageClaude).
			provider.ApplyZAIReasoningEffort(&claudeParams, provider.ZAIReasoningEffortFor(effort))
		} else {
			replayThinking = provider.ApplyClaudeReasoning(&claudeParams, effort)
		}
		mcpSpecs, mcpServers := a.getSubagentMCPFunctionToolSpecs(ctx, userID, skillIDs)
		if err := caps.checkToolSupport(modelName, mcpSpecs); err != nil {
			return nil, err
		}
		// With no tools the loop is one call; it still goes through the adapter, which retries a z.ai
		// reply cut off before any text and reports both calls.
		adapter := provider.NewClaudeAdapter(claudeProvider, claudeParams, claudeFunctionTools(mcpSpecs), false, nil)
		adapter.SetReplayThinking(replayThinking)
		toolCtx := subagentToolContext(userID, modelName, sandboxed, mcpServers, offeredToolNames(mcpSpecs, nil))
		toolCtx.modelVisionSupport = caps.VisionSupport
		if zai {
			adapter.SetTruncationFallback(a.zaiTruncationFallback(toolCtx, toolCtx.chat.ID))
		}
		resp, _, _, err := a.handleAgentLoop(ctx, toolCtx, adapter)
		if err != nil {
			return &subagentCallResult{Calls: subagentCalls(adapter, nil)}, provider.WrapSafetyViolationError(sv, fmt.Errorf("Claude subagent call failed: %w", err))
		}
		return finishedSubagent(adapter, resp)
	}

	mcpSpecs, mcpServers := a.getSubagentMCPFunctionToolSpecs(ctx, userID, skillIDs)
	if err := caps.checkToolSupport(modelName, mcpSpecs); err != nil {
		return nil, err
	}
	params := modelContext.BuildOpenAIResponseParams(provider.OpenAIResponseParamsOptions{
		Model:             modelName,
		SafetyUserID:      userID.String(),
		MaxOutputTokens:   provider.DefaultMaxContentLength,
		ParallelToolCalls: false,
		Tools:             agenttools.OpenAIFunctionTools(mcpSpecs),
		Instructions:      "",
	})
	provider.ApplyOpenAIReasoning(&params, effort)
	adapter := provider.NewOpenAIAdapter(a.OpenAIProvider, params)
	toolCtx := subagentToolContext(userID, modelName, sandboxed, mcpServers, offeredToolNames(mcpSpecs, nil))
	toolCtx.modelVisionSupport = caps.VisionSupport
	final, _, _, err := a.handleAgentLoop(ctx, toolCtx, adapter)
	if err != nil {
		return &subagentCallResult{Calls: subagentCalls(adapter, nil)}, provider.WrapSafetyViolationError(models.SafetyViolationProviderOpenAI, fmt.Errorf("OpenAI subagent call failed: %w", err))
	}
	return finishedSubagent(adapter, final)
}

// callSubagentChatCompletions runs a subagent turn on an OpenAI-compatible Chat
// Completions provider (Gemini, Mistral, DeepSeek, Qwen, Xiaomi MiMo, Meta, Moonshot). It reuses the
// chat-turn building blocks (request rendering, function-tool conversion, adapter
// selection and the missing-API-key errors) so these providers behave the same here
// as in a normal turn. Like the other subagent paths it only exposes the MCP tools of
// the requested skills, never the chat's own tools, and it renders no images (the
// subagent message carries none; visionRenderContext still guards the request).
func (a *Agent) callSubagentChatCompletions(ctx context.Context, userID uuid.UUID, caps subagentModelCapabilities, modelName string, modelContext *provider.ModelContext, skillIDs []uuid.UUID, sandboxed bool) (*subagentCallResult, error) {
	mcpSpecs, mcpServers := a.getSubagentMCPFunctionToolSpecs(ctx, userID, skillIDs)
	return a.runSubagentChatCompletions(ctx, userID, caps, modelName, modelContext, mcpSpecs, mcpServers, sandboxed)
}

// runSubagentChatCompletions is callSubagentChatCompletions after the skills' MCP
// tools have been discovered; the split keeps the capability gate and provider
// routing testable without a live MCP server.
func (a *Agent) runSubagentChatCompletions(ctx context.Context, userID uuid.UUID, caps subagentModelCapabilities, modelName string, modelContext *provider.ModelContext, mcpSpecs []agenttools.FunctionToolSpec, mcpServers []*models.MCPServer, sandboxed bool) (*subagentCallResult, error) {
	providerName := caps.providerName(modelName)
	renderCtx := &chatContext{model: modelName, modelProvider: caps.Provider, modelVisionSupport: caps.VisionSupport,
		reasoningEffort: models.EffectiveReasoningEffort(caps.reasoningSupport(modelName), subagentReasoningEffort(ctx)),
		connection:      caps.connection}
	params := buildOpenAIChatCompletionsParams(renderCtx, modelContext)

	if err := caps.checkToolSupport(modelName, mcpSpecs); err != nil {
		return nil, err
	}
	functionTools := openAIChatCompletionFunctionTools(mcpSpecs)

	var (
		adapter provider.AgentAdapter
		err     error
		sv      models.SafetyViolationProvider
	)
	if caps.connection != nil {
		adapter, err = a.openAIChatCompletionsAdapter(renderCtx, params, functionTools, nil)
		if err != nil {
			return nil, err
		}
		_, sv = connectionLabels(caps.connection.Preset)
	} else if models.IsGeminiModel(caps.Provider, modelName) {
		if a.GeminiProvider == nil {
			return nil, fmt.Errorf("Gemini model %q requested but GEMINI_API_KEY is not configured", modelName)
		}
		provider.ApplyGeminiReasoning(&params, renderCtx.reasoningEffort)
		adapter = provider.NewGeminiAdapter(a.GeminiProvider, params, functionTools, nil, a.logger)
		sv = models.SafetyViolationProviderGoogle
	} else {
		adapter, err = a.openAIChatCompletionsAdapter(renderCtx, params, functionTools, nil)
		if err != nil {
			return nil, err
		}
		sv = models.SafetyViolationProvider(providerName)
	}

	if providerName == models.ModelProviderQwen && renderCtx.reasoningEffort != "" && renderCtx.reasoningEffort != models.ReasoningEffortOff {
		// DashScope accepts enable_thinking=true only on streamed calls; a sub-agent call is
		// otherwise non-streamed, so stream it (the deltas are not needed).
		adapter.SetTextDeltaHandler(func(string) {})
	}
	if caps.connection == nil && providerName == models.ModelProviderMeta {
		// Meta ends a non-streamed call that runs long with a 504 and exempts streamed ones.
		adapter.SetTextDeltaHandler(func(string) {})
	}
	if caps.connection == nil && providerName == models.ModelProviderMoonshot {
		// Moonshot ends (and still bills) a non-streamed call that runs long, and recommends
		// streaming, as Kimi always reasons first.
		adapter.SetTextDeltaHandler(func(string) {})
	}
	toolCtx := subagentToolContext(userID, modelName, sandboxed, mcpServers, offeredToolNames(mcpSpecs, nil))
	toolCtx.chat.ToolsEnabled = caps.ToolSupport
	toolCtx.modelProvider = caps.Provider
	toolCtx.modelVisionSupport = caps.VisionSupport
	final, _, _, err := a.handleAgentLoop(ctx, toolCtx, adapter)
	if err != nil {
		return &subagentCallResult{Calls: subagentCalls(adapter, nil)}, provider.WrapSafetyViolationError(sv, fmt.Errorf("%s subagent call failed: %w", providerName, err))
	}
	return finishedSubagent(adapter, final)
}

func optionalUUIDString(id uuid.UUID) string {
	if id == uuid.Nil {
		return ""
	}
	return id.String()
}

func validateNoArgs(args []byte) error {
	if len(strings.TrimSpace(string(args))) == 0 {
		return nil
	}
	var payload map[string]any
	if err := json.Unmarshal(args, &payload); err != nil {
		return err
	}
	if len(payload) > 0 {
		return fmt.Errorf("this tool does not accept arguments")
	}
	return nil
}

func marshalSubagentToolResult(result any) (string, error) {
	b, err := json.Marshal(result)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// subagentSkills are the skills a run_subagent call named (skillsByRef). One the model may not
// start fails the call, naming it.
func (a *Agent) subagentSkills(ctx context.Context, chatCtx *chatContext, refs []string) ([]*models.Ritual, error) {
	named, err := a.skillsByRef(ctx, chatCtx.chat.UserID, chatCtx.skills, refs)
	if err != nil {
		return nil, err
	}
	usable := subagentInvocableSkills(chatCtx, named)
	if len(usable) == len(named) {
		return usable, nil
	}
	var refused []string
	for _, r := range named {
		if !slices.Contains(usable, r) {
			refused = append(refused, strconv.Quote(skillSlug(r)))
		}
	}
	return nil, fmt.Errorf("only the user can start these skills: %s; ask them to, or leave the skills out", strings.Join(refused, ", "))
}

// subagentInvocableSkills keeps the skills the model may hand to a sub-agent: those it could load
// itself, plus any already active this turn (a /skill the user invoked or the mode's). A skill
// marked disable_model_invocation is the user's to start, so the model cannot start it by
// passing it to run_subagent either.
func subagentInvocableSkills(chatCtx *chatContext, skills []*models.Ritual) []*models.Ritual {
	var s *turnSkills
	if chatCtx != nil {
		s = chatCtx.skills
	}
	out := skills[:0:0]
	for _, r := range skills {
		if r != nil && (r.IsModelInvocable() || s.isActive(r.ID)) {
			out = append(out, r)
		}
	}
	return out
}
