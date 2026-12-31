package agent

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/metering"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/planlimits"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

// messageContextBuilder returns a context builder wired to this agent's datastore,
// telemetry, and test-only history override (when set).
func (a *Agent) messageContextBuilder() (*messageContextBuilder, error) {
	return newMessageContextBuilder(a.ds, a.telemetry, a.fileStore, a.testHooks.LoadHistoryOverride, a.expressionPortraitThumbCache)
}

// buildModelContextForChatMessage runs prepareUserMessage (timestamp, rituals) then builds
// the ModelContext for this turn: history, memories, attachment labels, and the final user segment.
// Use this for normal chat and job/ritual paths that should match production user-message handling.
// imageBytes maps attachment ID → raw bytes for Claude vision; pass nil on the OpenAI path.
func (a *Agent) buildModelContextForChatMessage(ctx context.Context, userID uuid.UUID, chatMessage *models.ChatMessage, chatCtx *chatContext, imageBytes map[uuid.UUID][]byte) (*provider.ModelContext, error) {
	userPrompt, err := a.prepareUserMessage(ctx, userID, chatMessage)
	if err != nil {
		return nil, fmt.Errorf("prepare user message: %w", err)
	}
	b, err := a.messageContextBuilder()
	if err != nil {
		return nil, err
	}
	// Attachment labels are only injected when tools are enabled, matching the
	// previous behavior for OpenAI chat turns.
	policy := a.buildTurnToolPolicy(ctx, chatCtx, userID, chatMessage)
	additionalDevContext := ""
	// The lifecycle note and the loadable-tools note tell the model to load tools; a build's
	// allowlist without load_tools leaves nothing loadable.
	canLoad := policy.toolAllowed(tools.LoadToolsToolSpec.Name)
	if canLoad {
		additionalDevContext = mcpLifecycleDeveloperContext()
	}
	if policy.offersEnableConnectors() {
		note := enableConnectorsDeveloperNote(chatCtx.promptJob != nil)
		additionalDevContext = strings.TrimSpace(additionalDevContext + "\n\n" + note)
	}
	if note := configurationDeveloperNote(policy, chatCtx); note != "" {
		additionalDevContext = strings.TrimSpace(additionalDevContext + "\n\n" + note)
	}
	if policy.toolsEnabled {
		if loadable := loadableToolsDeveloperContext(policy.offeredAgentToolNames(), a.loadedBuiltinToolSet(ctx, userID, chatCtx), canLoad); loadable != "" {
			if additionalDevContext != "" {
				additionalDevContext += "\n\n"
			}
			additionalDevContext += loadable
		}
	}
	if additionalDeveloperContextForChat != nil {
		additionalDevContext = strings.TrimSpace(strings.Join([]string{
			additionalDevContext,
			additionalDeveloperContextForChat(a, chatCtx.chat),
		}, "\n\n"))
	}
	// The builder adds the setup note last, after everything a provider caches: it changes with the model.
	baseNormsOverride := a.chatPromptOverride(ctx, baseSystemPromptNormsForChat, chatCtx.chat)
	// The skills index tells the model to call load_skill, and the mode hint to call list_modes and
	// change_mode; neither is sent when a build's allowlist leaves those tools out.
	skillsIndex := ""
	if policy.toolAllowed(tools.LoadSkillToolSpec.Name) {
		skillsIndex = a.skillsIndexDeveloperContext(chatCtx)
	}
	moodToolsAvailable := policy.toolAllowed(tools.ListMoodsToolSpec.Name) && policy.toolAllowed(tools.ChangeMoodToolSpec.Name) &&
		a.shouldExposeMoodTools(ctx, userID, chatCtx.chat)
	turnBudget := resolveTurnContextBudget(chatCtx)
	modelCtx, built, err := b.buildTurn(ctx, messageContextBuildRequest{
		UserID:                     userID,
		Chat:                       chatCtx.chat,
		UserPrompt:                 userPrompt,
		CurrentMessage:             chatMessage,
		Memories:                   chatCtx.memories,
		UserNameLine:               chatCtx.userNameLine,
		LiveMemories:               chatCtx.liveMemories,
		ActiveMood:                 chatCtx.activeMood,
		ActiveMoodRituals:          chatCtx.activeMoodRituals,
		ActiveSkills:               chatCtx.activeSkills(),
		SkillsIndex:                skillsIndex,
		IsAutoMood:                 chatCtx.chat.IsAutoMood,
		MoodToolsAvailable:         moodToolsAvailable,
		ModeAuthoringAvailable:     policy.offersTool(tools.UpdateModeToolSpec.Name),
		Attachments:                chatMessage.Attachments,
		WithoutElapsedNotes:        !a.elapsedNotesFor(ctx, chatCtx.chat),
		ImageBytes:                 imageBytes,
		ExpressionsEnabled:         chatCtx.expressionsEnabled,
		IncludeAttachmentContext:   chatCtx.chat.ToolsEnabled,
		AdditionalDeveloperContext: additionalDevContext,
		LoadHistoryImageBytes:      chatCtx.modelVisionSupport,
		SetupNote:                  a.turnSetupNoteFor(ctx, chatCtx, baseNormsOverride),
		PreContext:                 chatCtx.turnOptions.TurnPreContext(),
		PostContext:                chatCtx.turnOptions.TurnPostContext(),
		BaseSystemPrompt:           composeBaseSystemPrompt(baseNormsOverride),
		WithoutMemoryRecall:        !chatCtx.turnOptions.RecallsMemory(),
		Budget:                     &turnBudget,
		Retrieved:                  chatCtx.retrievedItems,
	})
	if err != nil {
		return nil, err
	}
	chatCtx.historyExcludedFromMemory = built.replaysExcludedTurn
	chatCtx.historyUnread = built.historyUnread
	return modelCtx, nil
}

func mcpLifecycleDeveloperContext() string {
	return "Tool lifecycle: MCP tools and the loadable built-in tools are NOT auto-loaded, and their definitions are only sent once loaded. For MCP tools, first call list(kind=\"mcp_servers\") to inspect connectors and discoverable tool names, then call load_tools with mcp_server_id + tools to activate only the tools you need. Loaded tools remain active across future turns in this chat until you call unload_tools; when the conversation is checkpointed, tools it did not use since the last checkpoint are unloaded, so load them again if you need them. Use unload_tools with tools [\"all\"] or [\"*\"] (optionally with mcp_server_id) to clear loaded tools."
}

// loadImageBytesForVision downloads raw image bytes for each image attachment on the current
// user message so any vision-capable provider can receive them inline. Missing bytes are logged as
// warnings; an image that cannot be resolved is left out of the user turn rather than sent empty.
func (a *Agent) loadImageBytesForVision(ctx context.Context, userID uuid.UUID, chatMessage *models.ChatMessage) map[uuid.UUID][]byte {
	return loadImageBytesForAttachments(ctx, a.logger, a.fileStore, userID, chatMessage.ChatID, chatMessage.Attachments)
}

// chatContext holds the context needed for processing a chat message
type chatContext struct {
	userID       uuid.UUID
	chat         *models.Chat
	memories     []string
	liveMemories []*models.Memory
	// retrievedItems are this turn's retrieved items besides memories (ADR 0x056,
	// turn_retrieval.go): persisted on the user message and rendered with the memories.
	retrievedItems []models.AdditionalContextItem
	// extendedRecall is set when the turn's retrieval ran the extended plan (turnRecall.extended).
	// It only names the display row "Load Context" instead of "Load Memory".
	extendedRecall         bool
	prefetchedMemoryCount  int // leading liveMemories from enrichment; the rest came from tools
	memoryEnrichmentFailed bool
	// userNameLine is this turn's profile line naming the user (the first line of memories on a
	// chat's first message), recorded explicitly so it can be persisted as its own context item
	// type instead of being recognised by its text. Empty when the turn has no such line.
	userNameLine string
	// memoryProvenance is what memories written from this turn are stored with: external in a
	// relay thread (Discord, Buzz or Slack), user otherwise (memoryProvenanceForChat).
	memoryProvenance models.MemoryProvenance
	// relayPlatform names the service an external thread is relayed from ("Discord", "Buzz", "Slack"),
	// for the extraction note; "" elsewhere. memoryPlatform is the one its memories record: the
	// same, unless the thread is bound on several platforms, when it is "" (relayPlatformsForChat).
	relayPlatform  string
	memoryPlatform string
	// triggerMessageID is the user message this turn answers; for a scheduled job or webhook run it
	// is the id of a prompt that is never saved. create_memory attributes an external memory to its
	// relay author by default, and find_context's digest starts at the user's message before it.
	triggerMessageID uuid.UUID
	// triggerText is that message's text, and toolReads the latest tool results of the turn (kept
	// only for watchToolApproval and decideToolApproval).
	triggerText string
	toolReads   []toolRead
	// offeredTools is the set of function-tool names given to the model for this turn (or this
	// sub-agent loop); dispatchToolUse refuses any other. See setOfferedTools.
	offeredTools map[string]struct{}
	// withheldMCPTools maps the MCP tools a turn nobody watches was not offered, because their
	// connector's unattended_writes setting excludes them, to the refusal naming that setting
	// (ADR 0x061 §2). Dispatch and load_tools answer with it instead of a generic refusal.
	// Turn-scoped like offeredTools: a chatContext is built per turn, and prepareTurnMCPToolSpecs
	// replaces the map whenever it builds the turn's tools.
	withheldMCPTools map[string]string
	// resolvedModelID is a stored model row snapshot for authoring only. It may diverge
	// from model, the inference route name, if the thread selection changes mid-turn.
	resolvedModelID uuid.UUID
	model           string
	modelProvider   string
	// connection is the provider connection the model is reached through, for a
	// model from OpenRouter, a local server or a Custom server (ADR 0x027); nil
	// for a model on a built-in provider's own path.
	connection *ConnectionEndpoint
	// modelSubscriptionTier is the model's raw SubscriptionTier string
	// ("low"/"medium"/"high"/"ultra"), passed to the meter, which may use it to
	// decide access. Empty means unknown. NoopMeter ignores it.
	modelSubscriptionTier string
	// modelVisionSupport is the model's vision_support flag; when false, images are
	// stripped from the context before any provider sees it.
	modelVisionSupport bool
	activeMood         *models.Mood
	activeMoodRituals  []*models.Ritual
	// turnSettings are the turn's resolved reasoning effort and agent loop with their sources
	// (job → thread → mode; ADR 0x026). See resolveTurnSettings.
	turnSettings models.TurnSettings
	// reasoningEffort is what the provider request carries for this model: turnSettings'
	// effort mapped through the model's reasoning support. "" sends nothing (today's request).
	reasoningEffort models.ReasoningEffort
	// calls are the token usage of every model call the turn has made so far (metering.Usage.Calls);
	// recordedCalls is how many of them have already been metered (an Advanced run meters each
	// step as it ends, so the turn's final record covers only the rest).
	calls         []provider.CallUsage
	recordedCalls int
	// callsReported says calls is the complete per-call usage of the turn so far (the adapter
	// reports it); metering.Usage.CallsReported.
	callsReported bool
	// callInFlight is set while a model call is running or was cut short, so a Stop's usage record
	// estimates that one call and nothing when Stop lands between calls.
	callInFlight bool
	// compactedAt is how many calls an Advanced run had made when it last replaced its context with a
	// work log (0 when it has not); see minNextCallInput.
	compactedAt int
	// textBeforeCall is the text a stopped or failed Standard turn streamed in the calls that
	// finished: what is left of its partial reply is what the call cut short wrote.
	textBeforeCall string
	// modelReasoningSupport is the model row's reasoning support (models.Model.ReasoningSupport,
	// which honours an admin override); "" derives it from the provider and name.
	modelReasoningSupport models.ReasoningSupport
	// draftJob is the job an Advanced run keeps its draft on when the generation has no turn job
	// of its own (a scheduled agent-job run's queue ticket). Nil means the turn job.
	draftJob *models.Job
	// agentRun is an Advanced turn's structured record, saved on the reply (nil on Standard turns).
	agentRun *models.AgentRun
	// advancedContext is how an Advanced run bounded its own context, for the Context X-ray
	// (zero on Standard turns).
	advancedContext advancedContextUsage
	// meterDecision is the turn's Meter.Check result, passed back with every Record of the turn;
	// skipUsageRecording turns recording off (the welcome message); turnID is the turn's job, which
	// ties its step records and final record together.
	meterDecision      metering.Decision
	skipUsageRecording bool
	turnID             string
	// actionType is the turn's metered action (chat message or job run).
	actionType string
	// plan is an Advanced run's checklist (update_plan); planVersion counts its changes, so the
	// loop can tell whether a step made progress.
	plan        []models.PlanItem
	planVersion int
	// expressionsEnabled mirrors personality.ExpressionsEnabled; when false,
	// expression picking is skipped for this turn.
	expressionsEnabled bool
	// webSearchCount is the turn's billable web searches (see turnWebSearchCount).
	webSearchCount int
	// toolProgress records the live tool timeline into the chat job's Progress. Nil when the
	// turn has no job to report to; its methods are nil-safe.
	toolProgress *jobToolProgress
	// memoryProgress is the memory-load row already shown in that timeline; the tool recorder
	// starts from it so its snapshots keep the row. Nil when retrieval showed nothing.
	memoryProgress *memoryLoadProgress
	// mcpServers caches the connectors in scope for this turn (thread-attached plus the active
	// skills' connectors) for the list/load/unload tools and dynamic mcp__ tool dispatch.
	mcpServers []*models.MCPServer
	// connectorSetupScope freezes the permitted MCP IDs before a setup card is shown.
	// Non-nil (even empty) is the canonical frozen indicator used by
	// connectorsDeferredThisTurn; only nil means unfrozen on a fresh turn.
	connectorSetupScope map[uuid.UUID]struct{}
	// mcpRitualIDs are the skill/ritual IDs whose connectors are in scope this turn, so a late
	// resolve (cache miss) reaches the same connectors prepareTurnMCPToolSpecs registered.
	mcpRitualIDs []uuid.UUID
	// loadedMCPTools tracks the per-connector set of loaded MCP full tool names for this chat.
	loadedMCPTools map[uuid.UUID]map[string]struct{}
	// subagent marks a sub-agent's loop: it is sent every tool of its skills' connectors at once and
	// has no load_tools, so none of them counts as not loaded.
	subagent bool
	// otherConnectors are the user's connectors not in this turn's scope, read once per turn by
	// otherInstalledConnectors (otherConnectorsRead) for enable_connectors and its note.
	otherConnectors     []*models.MCPServer
	otherConnectorsRead bool
	// addLateTools adds function tools to the turn's running provider adapter, so a connector
	// enable_connectors attached mid-turn can be loaded and called in the same turn. The agent
	// loop sets it for its adapter (lateToolAdder); nil, or false from it, means the adapter
	// can't take new tools and they wait for the next turn.
	addLateTools func(specs []tools.FunctionToolSpec) bool
	// toolsLoadGated is set for a chat turn (not a sub-agent loop): the agent loop then sends the
	// model only loaded MCP tools and loaded loadable built-in tools each round (see
	// loadedToolFilter).
	toolsLoadGated bool
	// loadableTools are the built-in tools this turn offers only once loaded: the catalog's
	// Loadable tools that the turn's policy offers.
	loadableTools map[string]struct{}
	// loadedTools are the built-in tools loaded in this chat.
	loadedTools map[string]struct{}
	// skills are the turn's skills: scope, loaded set, active set (ADR 0x035; see prepareTurnSkills).
	skills *turnSkills
	// promptJob is the job a person can answer prompts on (ask_user, MCP elicitation; ADR 0x042):
	// set only on an interactive web turn, nil wherever nobody is there to answer (relays,
	// scheduled runs, webhooks, sub-agents).
	// It is the single source of truth for attendance (chatContext.attended, mcp_elicitation.go).
	promptJob *models.Job
	// promptWaited is the time the turn spent waiting on the person, which the Advanced run's
	// duration limit leaves out.
	promptWaited time.Duration
	// awaitingUser is set when a prompt went unanswered: the turn should end and ask in its reply.
	awaitingUser bool
	// toolAllowlist is the build's allowlist resolved for this turn (toolAllowlistForChat), nil for
	// none. buildTurnToolPolicy sets it; the connector scope, run_subagent and the developer
	// context read it, since they run without the turn's policy.
	toolAllowlist map[string]bool
	// mcpApps are the MCP Apps of this turn's MCP tool calls, by provider tool-call id (ADR 0x042),
	// until executeToolUses puts them on the saved calls.
	mcpApps map[string]*models.ToolCallApp
	// elicitations counts the MCP elicitation requests shown this turn (maxElicitationsPerTurn).
	elicitations int
	// toolFailures counts each tool's failed calls in a row and switches a tool off for the rest
	// of the turn once it keeps failing (tool_failure_guard.go, what-iff#763).
	toolFailures toolFailureGuard
	// steerNotes are the follow-ups the person sent while the turn ran and it took in (ADR 0x042),
	// kept for an Advanced run's compacted work log.
	steerNotes []string
	// mcpSessions stores MCP session ids for this single conversation turn.
	mcpSessions map[string]string
	// turnFiles are the files tools made earlier in this turn (generate_image, MCP tool output),
	// which are not saved until the reply is, so a later call can use them: generate_image's
	// images as reference images (ADR 0x047), and any of them through find_context's fetch mode
	// (what-iff#547). See rememberTurnFiles.
	turnFilesMu sync.Mutex
	turnFiles   []*models.FileAttachment
	// turnOptions are the caller's per-turn settings (pre/post context, output cap; see
	// models.TurnOptions and turn_options.go). Nil on every ordinary turn.
	turnOptions *models.TurnOptions
	// memorySaveOff: the turn is kept out of long-term memory (models.TurnOptions.MemorySave false,
	// or a retry of a message flagged ExcludeFromMemory). Its reply is flagged too, create_memory is
	// not offered, and a checkpoint at its end extracts no memories (turn_memory.go).
	memorySaveOff bool
	// historyExcludedFromMemory: the conversation the turn replayed includes a message flagged
	// ExcludeFromMemory, so a checkpoint at its end extracts no memories either.
	historyExcludedFromMemory bool
	// historyUnread: the turn answered without some of the conversation, because reading it failed.
	// No checkpoint runs at its end: the summary would leave those messages out and move the window
	// past them.
	historyUnread bool
}

func (c *chatContext) setMCPServerCache(servers []*models.MCPServer, loadedByServer map[uuid.UUID][]string) {
	c.mcpServers = servers
	c.loadedMCPTools = make(map[uuid.UUID]map[string]struct{}, len(loadedByServer))
	for serverID, names := range loadedByServer {
		if serverID == uuid.Nil || len(names) == 0 {
			continue
		}
		set := make(map[string]struct{}, len(names))
		for _, name := range names {
			n := strings.TrimSpace(name)
			if n == "" {
				continue
			}
			set[n] = struct{}{}
		}
		if len(set) > 0 {
			c.loadedMCPTools[serverID] = set
		}
	}
}

func mergedRitualIDsForTools(chatMessage *models.ChatMessage, activeMood *models.Mood) []uuid.UUID {
	if chatMessage == nil {
		return moodRitualIDs(activeMood)
	}
	ritualIDs := SkillIDs(dropRetiredRituals(chatMessage.Rituals))
	ritualIDs = append(ritualIDs, moodRitualIDs(activeMood)...)
	return ritualIDs
}

func (a *Agent) loadMoodRituals(ctx context.Context, userID uuid.UUID, activeMood *models.Mood) []*models.Ritual {
	if activeMood == nil || len(activeMood.RitualIDs) == 0 {
		return nil
	}
	rituals, err := a.ds.GetRitualsByIDs(ctx, userID, activeMood.RitualIDs)
	if err != nil {
		a.logger.Warn("failed to load mood rituals", zap.String("mood_id", activeMood.ID.String()), zap.Error(err))
		return nil
	}
	return rituals
}

func (a *Agent) shouldExposeMoodTools(ctx context.Context, userID uuid.UUID, chat *models.Chat) bool {
	if chat == nil || chat.PersonalityID == uuid.Nil {
		return false
	}
	if !chat.IsAutoMood {
		return false
	}
	moods, err := a.ds.GetMoodsForPersonality(ctx, userID, chat.PersonalityID)
	if err != nil {
		a.logger.Warn("failed to load moods for tool visibility",
			zap.String("chat_id", chat.ID.String()),
			zap.Error(err))
		return false
	}
	return len(moods) > 0
}

// prepareChatContext prepares the chat context including chat, memories, and model selection
// memoryProgress (nil-safe) shows memory retrieval in the chat job's live tool timeline; pass nil
// when the turn has no job to report to.
func (a *Agent) prepareChatContext(ctx context.Context, userID uuid.UUID, chatMessage *models.ChatMessage, memoryProgress *memoryLoadProgress) (*chatContext, error) {
	return a.prepareChatContextOn(ctx, userID, chatMessage, memoryProgress, nil, nil)
}

// prepareChatContextOn is prepareChatContext on model instead of the chat's own,
// when it is given: a job that names a model runs on it, so the thread's model,
// turned off or gone, is never checked for it. personality is the one the turn speaks as, when it is
// not the chat's: it is set on the turn's copy of the chat before recall, so its own memories are the
// ones recalled, and recall's background calls run on its model.
func (a *Agent) prepareChatContextOn(ctx context.Context, userID uuid.UUID, chatMessage *models.ChatMessage, memoryProgress *memoryLoadProgress, model *models.Model, personality *models.Personality) (*chatContext, error) {
	defer a.timeTurnStage(ctx, turnStagePrepareContext)()
	// Get parent chat
	parentChat, err := a.ds.GetChat(ctx, userID, chatMessage.ChatID)
	if err != nil {
		return nil, fmt.Errorf("failed to get chat: %w", err)
	}
	if personality != nil {
		parentChat.PersonalityID = personality.ID
		parentChat.PersonalityName = personality.Name
		parentChat.SystemPrompt = personality.SystemPrompt
		parentChat.PersonalityExpressionsEnabled = personality.ExpressionsEnabled
		parentChat.PersonalityBackgroundModelID = personality.BackgroundModelID
		parentChat.Scratchpad = personality.Scratchpad
		if parentChat.IsSandboxed() {
			// A sandboxed chat reads its own scratchpad for the personality, never the personality's.
			parentChat.Scratchpad, err = a.ds.GetSandboxScratchpad(ctx, userID, parentChat.ID, personality.ID)
			if err != nil {
				a.logger.Warn("failed to load sandbox scratchpad for the turn's personality", zap.Error(err))
				parentChat.Scratchpad = ""
			}
		}
	}
	ctx = withPersonalityModel(ctx, parentChat.PersonalityBackgroundModelID)

	// Get relevant memories (only the user-name line when the turn's options turn recall off).
	// Retrieved items besides memories follow the chat's context depth (ADR 0x056).
	recall := a.loadTurnRecall(ctx, memoryProgress, userID, chatMessage, parentChat)
	memories, liveMemories, userNameLine, memoryEnrichmentFailed := recall.memories, recall.liveMemories, recall.userNameLine, recall.failed
	// Resolve model from the chat's model_id (authoritative). Do not trust model_name
	// alone — it can be stale, and a missing edge used to fall through to defaultModel
	// (gpt-5.1) even when the user selected a different provider.
	var resolved resolvedChatModel
	if model != nil {
		resolved = resolvedFromRow(model)
	} else {
		resolved = a.resolveModelForChat(ctx, parentChat)
	}
	if resolved.name == "" {
		return nil, ErrNoModelSelected
	}
	if err := a.assertUserCanRunChatModel(ctx, userID, parentChat, resolved.provider); err != nil {
		return nil, err
	}
	// Every turn passes here: chat, scheduled jobs, webhooks and relays (ADR 0x062).
	if err := planlimits.CheckModel(ctx, userID, resolved.row); err != nil {
		return nil, err
	}
	connection, err := a.connectionFor(ctx, userID, resolved.row)
	if err != nil {
		return nil, err
	}
	// A connection model's provider is its connection's preset, as on the
	// sub-agent path, never one guessed from its name: a Custom model named
	// "claude-…" is not Anthropic's.
	if connection != nil {
		resolved.provider = connection.Preset
	}
	// A connection model's tool support is what its provider reported or the
	// account confirmed; offering tools to a model without it only fails the turn.
	if connection != nil && !resolved.row.ToolSupport {
		parentChat.ToolsEnabled = false
	}

	// ExpressionsEnabled comes from the personality edge already eager-loaded by GetChat.
	expressionsEnabled := parentChat.PersonalityExpressionsEnabled

	// Snapshot for configuration authoring only; inference still uses the resolved route.
	// A fallback name without a persisted row is valid for inference but not mode creation.
	var resolvedModelID uuid.UUID
	if resolved.row != nil {
		resolvedModelID = resolved.row.ID
	}
	relayPlatform, memoryPlatform := a.relayPlatformsForChat(ctx, userID, parentChat)
	return &chatContext{
		resolvedModelID:        resolvedModelID,
		userID:                 userID,
		chat:                   parentChat,
		memories:               memories,
		userNameLine:           userNameLine,
		liveMemories:           liveMemories,
		retrievedItems:         recall.retrieved,
		extendedRecall:         recall.extended,
		prefetchedMemoryCount:  len(liveMemories),
		memoryEnrichmentFailed: memoryEnrichmentFailed,
		model:                  resolved.name,
		modelProvider:          resolved.provider,
		connection:             connection,
		modelSubscriptionTier:  resolved.subscriptionTier,
		modelVisionSupport:     resolved.visionSupport,
		modelReasoningSupport:  resolved.reasoningSupport,
		expressionsEnabled:     expressionsEnabled,
		memoryProgress:         memoryProgress,
		mcpSessions:            make(map[string]string),
		memoryProvenance:       a.memoryProvenanceForChat(ctx, userID, parentChat),
		relayPlatform:          relayPlatform,
		memoryPlatform:         memoryPlatform,
		triggerMessageID:       chatMessage.ID,
		triggerText:            chatMessage.Message,
	}, nil
}

// prepareUserMessage prepares the user message. The message is prefixed with a [sys:…] timestamp
// derived from chatMessage.SentAt (see agentMessageTimestampLayout). Falls back to time.Now() only
// when SentAt is zero (e.g. ephemeral/job-constructed messages). The message's skills are not
// appended here: their instructions go into the skills segment (ADR 0x035, prepareTurnSkills).
func (a *Agent) prepareUserMessage(ctx context.Context, _ uuid.UUID, chatMessage *models.ChatMessage) (string, error) {
	tz, _ := middleware.GetClientTimezoneFromContext(ctx)
	normalizedTZ := normalizeTimezoneName(tz)

	sentAt := chatMessage.SentAt
	if sentAt.IsZero() {
		sentAt = time.Now()
	}
	return withFileCommentContext(formatUserMessageWithTime(sentAt, normalizedTZ, chatMessage.Message), chatMessage), nil
}
