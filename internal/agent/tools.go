package agent

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"github.com/openai/openai-go/v3/responses"
	agenttools "github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/websearch"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

const ImageGenerationToolName = "image_generation"

// ToolConfig holds the parameters needed to configure chat tools
type ToolConfig struct {
	// DisabledTools is the effective set of tool names to exclude. nil/empty = use all defaults.
	DisabledTools map[string]bool
	// NativeWebSearch adds the provider's built-in web search tool (off when first-party web
	// search is configured, ADR 0x021).
	NativeWebSearch bool
}

// sandboxedChatDisabledTools are the function tools a sandboxed chat is never offered, whatever
// the user's disabled_tools say: the catalog entries whose SandboxPolicy is SandboxNever
// (create_agent_job and update_agent_job manage jobs that run in chats that are not sandboxed; move_files sorts
// the owner's account-wide gallery). The handlers refuse as well (defence in depth), and dispatch
// enforces the offered set. Tools with SandboxDefaultOff are not here: they start in a new
// sandbox's disabled_tools instead (models.SandboxDefaultDisabledTools), where the owner can turn
// them back on. The sandboxed tool-surface test checks every catalog tool declares a policy.
func sandboxedChatDisabledTools() []string {
	return agenttools.SandboxNeverTools()
}

// offeredToolNames is the set of function-tool names the model is actually given: the specs minus
// the ones the turn policy disables (the same filter the provider adapters apply). Vendor-native
// tools such as built-in web search are not function tools and never reach dispatch.
func offeredToolNames(specs []agenttools.FunctionToolSpec, disabled map[string]bool) map[string]struct{} {
	out := make(map[string]struct{}, len(specs))
	for _, spec := range specs {
		if disabled[spec.Name] {
			continue
		}
		out[spec.Name] = struct{}{}
	}
	return out
}

// offeredAgentToolNames is the set of built-in agent function tools the policy offers: the
// catalog's agent defaults (mood tools only when shown) minus the disabled ones. MCP tools, which
// are discovered per turn, are added by the caller.
func (p turnToolPolicy) offeredAgentToolNames() map[string]struct{} {
	return offeredToolNames(agenttools.AgentFunctionToolSpecs(p.showMoodTools), p.disabledTools)
}

// setOfferedTools records the tool names offered to the model for this turn or loop. Dispatch
// refuses any other name (see toolOffered), because a model can emit a tool it was never given.
// Recording an empty set means "no tools were offered", which refuses every call.
func (c *chatContext) setOfferedTools(names map[string]struct{}) {
	if names == nil {
		names = map[string]struct{}{}
	}
	c.offeredTools = names
}

// withheldMCPTool returns the refusal for an MCP tool this turn was not offered because of its
// connector's unattended_writes setting.
func (c *chatContext) withheldMCPTool(name string) (string, bool) {
	if c == nil {
		return "", false
	}
	reason, ok := c.withheldMCPTools[name]
	return reason, ok
}

// toolOffered reports whether the model was offered the named tool. It fails closed: a context
// that never recorded an offered set offers nothing.
func (c *chatContext) toolOffered(name string) bool {
	if c == nil || c.offeredTools == nil {
		return false
	}
	_, ok := c.offeredTools[name]
	return ok
}

// toolRitualMood is the mood whose rituals' MCP servers join the turn's tools. A sandboxed chat
// gets none: its mood rituals (skill text and linked MCP servers from the owner's account) are not
// loaded (see handleUserMessage), so their servers are not discovered or offered either.
func toolRitualMood(chatCtx *chatContext) *models.Mood {
	if chatCtx == nil || chatCtx.chat.IsSandboxed() {
		return nil
	}
	return chatCtx.activeMood
}

type turnToolPolicy struct {
	toolsEnabled bool
	// disabledTools filters the function tools offered to the model. It is not consulted for
	// vendor-native web search; use nativeWebSearch for that.
	disabledTools map[string]bool
	showMoodTools bool
	ritualIDs     []uuid.UUID
	// Exactly one of these is true when the user wants web search this turn: first-party
	// web_search/fetch_page when a backend is configured (ADR 0x021), otherwise the vendor's
	// native tool where the provider has one.
	firstPartyWebSearch bool
	nativeWebSearch     bool
	// allowedTools, when non-nil, is the only set of function tools the turn may offer (see
	// toolAllowlistForChat). A catalog tool it leaves out is also in disabledTools; a turn-only or
	// MCP tool joins disabledTools when restrictToAllowlist filters its spec.
	allowedTools map[string]bool
}

// ToolMeta describes an available agent tool for use in the tools API.
type ToolMeta struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	// Guide is a short overview of what the tool can do, for its tooltip. Empty for tools
	// without one (e.g. external tools).
	Guide string `json:"guide,omitempty"`
	// Group is the Tools tab section it is listed under (agenttools.ToolGroup); empty lists it
	// under "Other".
	Group string `json:"group,omitempty"`
}

// humanFacingToolDescription resolves the presentation copy for a tool.
// A non-empty HumanDescription wins after trimming whitespace. External/runtime tools may omit
// HumanDescription, in which case the existing agent description remains a backward-compatible
// fallback rather than rendering a blank entry in the UI.
func humanFacingToolDescription(def agenttools.FunctionToolDefinition) string {
	if description := strings.TrimSpace(def.HumanDescription); description != "" {
		return description
	}
	return def.Spec.Description
}

// GetAvailableTools returns human-facing metadata for tools the user can toggle via disabled_tools.
// firstPartyWebSearch selects the web_search copy (see Agent.FirstPartyWebSearch).
// Provider/agent prompt descriptions remain on FunctionToolSpec and are intentionally not modified.
func GetAvailableTools(ctx context.Context, firstPartyWebSearch bool) []ToolMeta {
	_ = ctx
	definitions := agenttools.FunctionToolCatalog()
	out := make([]ToolMeta, 0, len(definitions)+1)
	out = append(out, ToolMeta{
		Name:        agenttools.ToolNameWebSearch,
		Description: agenttools.WebSearchToggleDescription(firstPartyWebSearch),
		Guide:       agenttools.WebSearchToggleGuide(firstPartyWebSearch),
		Group:       string(agenttools.ToolGroupActivities),
	})
	for _, def := range definitions {
		if !def.UserToggleable {
			continue
		}
		out = append(out, toolMeta(def))
	}
	return out
}

func toolMeta(def agenttools.FunctionToolDefinition) ToolMeta {
	return ToolMeta{Name: def.Spec.Name, Description: humanFacingToolDescription(def), Guide: strings.TrimSpace(def.UserGuide), Group: string(def.Group)}
}

// disabledToolsSet converts a string slice of tool names into a fast-lookup map.
// Returns nil (not an empty map) when the slice is empty, so callers can use a nil check
// as "use all defaults".
func disabledToolsSet(names []string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}

func (a *Agent) buildTurnToolPolicy(ctx context.Context, chatCtx *chatContext, userID uuid.UUID, chatMessage *models.ChatMessage) turnToolPolicy {
	disabledTools := disabledToolsSet(chatCtx.chat.DisabledTools)
	// Mood tools are system-managed; never let user disabled_tools hide them.
	delete(disabledTools, agenttools.ListMoodsToolSpec.Name)
	delete(disabledTools, agenttools.ChangeMoodToolSpec.Name)

	// A sandboxed chat never gets tools that write beyond the conversation
	// (see sandboxedChatDisabledTools). This runs before the tools-enabled early return below so
	// no later path can offer them.
	if chatCtx.chat.IsSandboxed() {
		for _, name := range sandboxedChatDisabledTools() {
			disabledTools[name] = true
		}
		// Skills are the owner's account data (their text, and the MCP servers linked to them), so
		// a sandboxed turn loads none, whether the message named them or its mood did
		// (toolRitualMood already returns nothing for a sandboxed chat).
		chatMessage = nil
	}

	// Skills the agent loaded in the chat bring their connectors into scope too (ADR 0x035);
	// loadedSkillIDs is nil for a sandboxed chat. load_skill is offered only when the index lists
	// a skill, and unload_skill only when the agent has a skill loaded.
	ritualIDs := append(mergedRitualIDsForTools(chatMessage, toolRitualMood(chatCtx)), chatCtx.loadedSkillIDs()...)
	if !chatCtx.skillLoadOffered() {
		disabledTools[agenttools.LoadSkillToolSpec.Name] = true
	}
	if !chatCtx.skillUnloadOffered() {
		disabledTools[agenttools.UnloadSkillToolSpec.Name] = true
	}
	// A turn kept out of memory is not offered create_memory either (models.TurnOptions.MemorySave).
	disableMemoryWriteTools(chatCtx, disabledTools)
	// Tools whose result the person acts on in the chat only where the person is (generate_expressions).
	disableLiveUserOnlyToolsWithoutHuman(chatCtx, disabledTools)
	// look_outside only in a sandbox whose owner opened its door (ADR 0x067).
	disableLookOutsideWithoutDoor(chatCtx, disabledTools)
	// Approval-required tools only where someone can approve them (enforced approvals, ADR 0x042).
	disableApprovalToolsWithoutHuman(chatCtx, disabledTools)
	policy := turnToolPolicy{
		toolsEnabled:  chatCtx.chat.ToolsEnabled,
		disabledTools: disabledTools,
		showMoodTools: a.shouldExposeMoodTools(ctx, userID, chatCtx.chat),
		ritualIDs:     ritualIDs,
	}
	// A build's allowlist is applied before the tools-enabled early return and before the web
	// search decision, so neither path can offer a tool it leaves out.
	applyToolAllowlist(ctx, a, chatCtx, &policy)
	if !policy.toolsEnabled {
		return policy
	}
	if additionalDisabledToolsForChat != nil {
		for name, disabled := range additionalDisabledToolsForChat(a, chatCtx.chat) {
			if disabled {
				policy.disabledTools[name] = true
			}
		}
	}
	applyWebSearchPolicy(&policy, a.webSearch)
	a.applyEnableConnectorsPolicy(ctx, chatCtx, &policy)

	return policy
}

// applyEnableConnectorsPolicy offers enable_connectors only where there is a connector to turn on:
// the turn may use MCP tools and the user has a connector that is not on in the thread.
func (a *Agent) applyEnableConnectorsPolicy(ctx context.Context, chatCtx *chatContext, policy *turnToolPolicy) {
	name := agenttools.EnableConnectorsToolSpec.Name
	if policy.disabledTools[name] {
		return
	}
	// The connectors in scope include the turn's skills'; the first policy build of a turn runs
	// before prepareTurnMCPToolSpecs records them.
	if chatCtx.mcpRitualIDs == nil {
		chatCtx.mcpRitualIDs = policy.ritualIDs
	}
	if !policy.offersMCP() {
		policy.disabledTools[name] = true
		return
	}
	// Where nobody can approve (a job, a webhook or relay run), only a connector the user lets
	// agents turn on without asking can be turned on (preApprovableWithoutHuman).
	humanPresent := chatCtx.promptJob != nil
	for _, srv := range a.otherInstalledConnectors(ctx, chatCtx) {
		if humanPresent || srv.AgentCanEnable {
			return
		}
	}
	policy.disabledTools[name] = true
}

// offersEnableConnectors reports whether the turn offers enable_connectors.
func (p turnToolPolicy) offersEnableConnectors() bool {
	return p.offersTool(agenttools.EnableConnectorsToolSpec.Name)
}

// offersTool reports whether the turn offers the named catalog tool (loaded or loadable).
// It respects the turn's tool enablement, allowlist and individual disable flags.
func (p turnToolPolicy) offersTool(name string) bool {
	return p.toolsEnabled && p.toolAllowed(name) && !p.disabledTools[name]
}

// disableApprovalToolsWithoutHuman leaves out the tools that need the person's approval
// (tools.ApprovalRequiredToolNames) on a turn nobody can answer: scheduled and webhook runs,
// relay-driven turns. The gate refuses them there too; this keeps the model from being offered
// what it can't use. A tool in preApprovableWithoutHuman is left to its own policy
// (applyEnableConnectorsPolicy); the post_to_* tools stay offered wherever there is a channel, and
// the gate says which channel needs approval and how to allow it.
func disableApprovalToolsWithoutHuman(chatCtx *chatContext, disabledTools map[string]bool) {
	if chatCtx != nil && chatCtx.promptJob != nil {
		return
	}
	for _, name := range agenttools.ApprovalRequiredToolNames() {
		if !preApprovableWithoutHuman[name] {
			disabledTools[name] = true
		}
	}
}

// applyWebSearchPolicy decides between first-party and vendor-native web search for a turn.
// The user's web_search toggle governs both; fetch_page follows it and also needs a backend
// with an extract API.
func applyWebSearchPolicy(policy *turnToolPolicy, svc *websearch.Service) {
	wantSearch := policy.toolsEnabled && !policy.disabledTools[agenttools.ToolNameWebSearch]
	policy.firstPartyWebSearch = wantSearch && svc != nil
	policy.nativeWebSearch = wantSearch && svc == nil
	if !policy.firstPartyWebSearch {
		policy.disabledTools[agenttools.ToolNameWebSearch] = true
	}
	if !policy.firstPartyWebSearch || svc.Extractor == nil {
		policy.disabledTools[agenttools.ToolNameFetchPage] = true
	}
}

func getChatTools(config ToolConfig) []responses.ToolUnionParam {
	// Always include web search.
	//
	// NOTE: We intentionally do NOT include OpenAI native image_generation here. Many models that
	// otherwise support tool calling do not support image_generation as a native tool, and we
	// implement image generation via an explicit Images API call in a dedicated agent branch.
	tools := []responses.ToolUnionParam{}
	if config.NativeWebSearch {
		tools = append(tools, responses.ToolUnionParam{OfWebSearch: &responses.WebSearchToolParam{
			Type: responses.WebSearchToolTypeWebSearch,
		}})
	}

	return tools
}
