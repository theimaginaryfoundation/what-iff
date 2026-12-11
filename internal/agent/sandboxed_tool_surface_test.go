package agent

import (
	"context"
	"encoding/json"
	"sort"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	agenttools "github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// sandboxedToolSurface classifies EVERY function tool in the catalog for a sandboxed chat: true means it is offered there, false means it is not. The
// test below fails for any catalog tool missing from this table, so a new tool cannot ship without
// someone deciding whether a sandbox that strangers can talk in may use it, and why.
var sandboxedToolSurface = map[string]struct {
	offered bool
	why     string
}{
	agenttools.UpdateScratchpadToolSpec.Name:    {true, "appends to this chat's own sandbox scratchpad, never the personality-wide one"},
	agenttools.MoveFilesToolSpec.Name:           {false, "sorts the owner's account-wide gallery images into folders"},
	agenttools.CreateModeToolSpec.Name:          {false, "writes the owner's reusable account configuration"},
	agenttools.UpdateModeToolSpec.Name:          {false, "writes the owner's reusable account configuration"},
	agenttools.CreateSkillToolSpec.Name:         {false, "writes the owner's reusable account configuration"},
	agenttools.UpdateSkillToolSpec.Name:         {false, "writes the owner's reusable account configuration"},
	agenttools.CreateAgentJobToolSpec.Name:      {false, "schedules a job in a new ordinary chat and can attach the owner's skills and their MCP servers"},
	agenttools.UpdateAgentJobToolSpec.Name:      {false, "changes the owner's jobs, which run outside the sandbox and can attach skills and MCP servers"},
	agenttools.AgentFileReadToolSpec.Name:       {false, "reads the owner's account-wide files"},
	agenttools.FileCommentsToolSpec.Name:        {false, "reads and writes comments on the owner's files"},
	agenttools.AgentFileWriteToolSpec.Name:      {false, "writes files into the owner's account-wide file area"},
	agenttools.DiagramToolSpec.Name:             {false, "reads and writes diagrams in the owner's account-wide file area"},
	agenttools.EntityGetToolSpec.Name:           {false, "reads the owner's entity wiki, shared by their conversations"},
	agenttools.EntityWriteToolSpec.Name:         {false, "writes the owner's entity wiki, shared by their conversations"},
	agenttools.CreateMemoryToolSpec.Name:        {true, "always writes a Chat-scoped memory in a sandbox"},
	agenttools.ArchiveMemoryToolSpec.Name:       {false, "changes the owner's memory; a sandbox strangers talk in must not erase what the owner's agent knows"},
	agenttools.ListToolSpec.Name:                {true, "jobs, skills and personalities are refused; conversations is just this one; only this conversation's own files"},
	agenttools.ListMoodsToolSpec.Name:           {true, "this chat's own personality moods"},
	agenttools.ChangeMoodToolSpec.Name:          {true, "this chat's own mood"},
	agenttools.RunSubagentToolSpec.Name:         {true, "default off; when on, own persona and no skills, and the sub-agent keeps the parent's sandbox"},
	agenttools.GenerateImageToolSpec.Name:       {true, "default off; no account data read"},
	agenttools.GenerateExpressionsToolSpec.Name: {false, "changes the personality, which the owner's other chats share, and spends the owner's credits"},
	agenttools.LoadToolsToolSpec.Name:           {true, "only connectors attached to this chat, and built-in tools the sandbox offers"},
	agenttools.UnloadToolsToolSpec.Name:         {true, "only connectors attached to this chat"},
	agenttools.LoadSkillToolSpec.Name:           {false, "skills are the owner's account data (their text and linked connectors); a sandbox sees none"},
	agenttools.UnloadSkillToolSpec.Name:         {false, "nothing to unload where no skill can be loaded"},
	agenttools.WebSearchFunctionToolSpec.Name:   {true, "default off; no account data read (offered only when a backend is configured)"},
	agenttools.FetchPageToolSpec.Name:           {true, "default off; no account data read (offered only when a backend is configured)"},
	agenttools.RecallToolSpec.Name:              {true, "only this conversation's memories and summary"},
	discordPostToolName:                         {true, "a sandboxed chat may only post to its own bound channel (discordChannelsFor); other channels are refused"},
	buzzPostToolName:                            {true, "a sandboxed chat may only post to its own bound Buzz channel (buzzChannelsFor); other channels are refused"},
	slackPostToolName:                           {true, "a sandboxed chat may only post to its own bound Slack channel (slackChannelsFor); other channels are refused"},
	agenttools.CreatePersonalityToolSpec.Name:   {false, "creates a personality in the owner's account, outside the sandbox"},
	agenttools.UpdatePersonalityToolSpec.Name:   {false, "changes the owner's personality, which every other thread with it shares"},
	agenttools.EnableConnectorsToolSpec.Name:    {false, "attaches the owner's account connectors; a sandbox sees none"},
}

// conditionalSandboxedTools are classified tools that are only offered when some deployment
// condition holds (a configured service, an existing binding), so the exact-set test below does not
// expect them from a bare agent. Additional builds register their own conditional tools here.
var conditionalSandboxedTools = map[string]struct{}{
	agenttools.WebSearchFunctionToolSpec.Name: {},
	agenttools.FetchPageToolSpec.Name:         {},
	agenttools.LoadSkillToolSpec.Name:         {}, // only when the chat has skills in scope
	agenttools.UnloadSkillToolSpec.Name:       {},
	discordPostToolName:                       {}, // only where the persona's bot has a connected channel
	buzzPostToolName:                          {}, // only where the persona has a bound Buzz channel
	slackPostToolName:                         {}, // only where the persona's Slack app has a bound channel
	agenttools.EnableConnectorsToolSpec.Name:  {}, // only when the user has a connector that is not on in the thread
}

func sortedNames(set map[string]struct{}) []string {
	out := make([]string, 0, len(set))
	for n := range set {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

func TestSandboxedChatToolSurface_EveryCatalogToolIsClassified(t *testing.T) {
	allowBuzz(t, true) // post_to_buzz and post_to_slack are only in the catalog with their relay on
	allowSlack(t, true)
	catalog := map[string]struct{}{}
	for _, spec := range agenttools.ExecutableFunctionToolSpecs() {
		catalog[spec.Name] = struct{}{}
		_, ok := sandboxedToolSurface[spec.Name]
		require.True(t, ok, "tool %q is in the catalog but not classified in sandboxedToolSurface: decide whether a sandboxed chat may use it, add it there, and (if not) to sandboxedChatDisabledTools", spec.Name)
	}
	for name := range sandboxedToolSurface {
		_, ok := catalog[name]
		require.True(t, ok, "sandboxedToolSurface lists %q, which is no longer a catalog tool", name)
	}
	// And the disabled list is exactly the false rows: the catalog entries whose SandboxPolicy is
	// SandboxNever (the zero value, so a tool that declares nothing lands here and fails closed).
	disabled := map[string]struct{}{}
	for _, name := range sandboxedChatDisabledTools() {
		disabled[name] = struct{}{}
	}
	for name, row := range sandboxedToolSurface {
		_, isDisabled := disabled[name]
		require.Equal(t, !row.offered, isDisabled, "tool %q: sandboxedToolSurface and the catalog's SandboxPolicy disagree", name)
	}
	// The default-off tools (SandboxDefaultOff) are offered by policy but registered as what a
	// new sandbox starts with in its disabled_tools, so the owner can switch each one on.
	defaultOff := models.SandboxDefaultDisabledTools()
	for _, name := range agenttools.SandboxDefaultOffTools() {
		require.True(t, sandboxedToolSurface[name].offered, "a default-off tool %q must still be offered once the owner enables it", name)
		require.Contains(t, defaultOff, name, "tool %q is SandboxDefaultOff but not registered as a sandbox default (models.SandboxDefaultDisabledTools)", name)
	}
	for _, name := range []string{agenttools.RunSubagentToolSpec.Name, agenttools.GenerateImageToolSpec.Name, agenttools.ToolNameWebSearch, agenttools.ToolNameFetchPage} {
		require.Contains(t, defaultOff, name, "%q spends the owner's credits or acts beyond the conversation, so a new sandbox starts with it off", name)
	}
	// The never-offered tools start off as well, so the Tools tab shows them unticked rather than
	// as enabled toggles the policy silently ignores.
	for _, name := range sandboxedChatDisabledTools() {
		require.Contains(t, defaultOff, name, "%q is never offered in a sandbox, so a new sandbox lists it as off", name)
	}
}

// The exact set of tools offered in a sandboxed chat versus an ordinary one, computed through
// the same policy the generation paths use.
func TestSandboxedChatToolSurface_ExactOfferedSets(t *testing.T) {
	a := &Agent{logger: zap.NewNop()} // no web search backend: web_search and fetch_page are hidden for everyone

	offered := func(sandboxed bool, showMood bool, userDisabled ...string) []string {
		chat := &models.Chat{ID: uuid.New(), UserID: uuid.New(), ToolsEnabled: true, ContextScope: sandboxScope(sandboxed), DisabledTools: userDisabled}
		// An interactive web turn: someone can answer, so the approval-required and live-user-only
		// tools (generate_expressions) are offered.
		chatCtx := &chatContext{chat: chat, promptJob: &models.Job{ID: uuid.New(), UserID: chat.UserID, JobType: JobTypeChatMessage}}
		policy := a.buildTurnToolPolicy(context.Background(), chatCtx, chat.UserID, &models.ChatMessage{})
		policy.showMoodTools = showMood
		return sortedNames(policy.offeredAgentToolNames())
	}

	wantUnsandboxed := func(showMood bool) []string {
		set := map[string]struct{}{}
		for name := range sandboxedToolSurface {
			set[name] = struct{}{}
		}
		for name := range conditionalSandboxedTools {
			delete(set, name)
		}
		if !showMood {
			delete(set, agenttools.ListMoodsToolSpec.Name)
			delete(set, agenttools.ChangeMoodToolSpec.Name)
		}
		return sortedNames(set)
	}
	wantSandboxed := func(showMood bool) []string {
		set := map[string]struct{}{}
		for _, n := range wantUnsandboxed(showMood) {
			if sandboxedToolSurface[n].offered {
				set[n] = struct{}{}
			}
		}
		return sortedNames(set)
	}

	for _, showMood := range []bool{false, true} {
		require.Equal(t, wantUnsandboxed(showMood), offered(false, showMood), "ordinary chat, mood tools %v", showMood)
		require.Equal(t, wantSandboxed(showMood), offered(true, showMood), "sandboxed chat, mood tools %v", showMood)
	}

	// A turn nobody can answer (a job run, a webhook, a relay-driven turn) loses the tools that
	// need the person's approval, sandbox or not. update_mode / update_skill stay for their adds
	// (TestConfigurationTools_NobodyToAskOnlyAdds); enable_connectors follows its own policy.
	noHuman := &models.Chat{ID: uuid.New(), UserID: uuid.New(), ToolsEnabled: true}
	policy := a.buildTurnToolPolicy(context.Background(), &chatContext{chat: noHuman}, noHuman.UserID, &models.ChatMessage{})
	noHumanOffered := sortedNames(policy.offeredAgentToolNames())
	require.Contains(t, noHumanOffered, agenttools.UpdateModeToolSpec.Name)
	require.Contains(t, noHumanOffered, agenttools.UpdateSkillToolSpec.Name)
	for _, name := range agenttools.ApprovalRequiredToolNames() {
		if preApprovableWithoutHuman[name] {
			continue
		}
		require.NotContains(t, noHumanOffered, name)
		if _, conditional := conditionalSandboxedTools[name]; conditional {
			continue // not offered by a bare agent at all (enable_connectors: TestApplyEnableConnectorsPolicy)
		}
		require.Contains(t, offered(false, false), name)
	}

	// The concrete difference, spelled out: a sandboxed chat loses these, and keeps its own scratchpad.
	require.Contains(t, offered(false, false), agenttools.CreateAgentJobToolSpec.Name)
	require.NotContains(t, offered(true, false), agenttools.CreateAgentJobToolSpec.Name)
	require.Contains(t, offered(true, false), agenttools.UpdateScratchpadToolSpec.Name, "a sandbox keeps its own scratchpad")
	require.NotContains(t, offered(true, false), agenttools.MoveFilesToolSpec.Name)
	require.NotContains(t, offered(true, false), agenttools.ArchiveMemoryToolSpec.Name)
	require.NotContains(t, offered(true, false, "list"), "list", "the user's own disabled_tools still apply on top")
}

// The sandboxed set also holds when the user's tools are off (the early return in the policy) and
// is what dispatch enforces: a sandboxed chat's model that emits create_agent_job anyway is
// refused before the handler runs.
func TestSandboxedChat_DispatchRefusesCreateAgentJobAndTheHandlerDoesToo(t *testing.T) {
	a := &Agent{logger: zap.NewNop()}
	chat := &models.Chat{ID: uuid.New(), UserID: uuid.New(), ToolsEnabled: false, ContextScope: models.ContextScopeSandbox}
	chatCtx := &chatContext{chat: chat}
	policy := a.buildTurnToolPolicy(context.Background(), chatCtx, chat.UserID, &models.ChatMessage{})
	require.True(t, policy.disabledTools[agenttools.CreateAgentJobToolSpec.Name], "hidden even when tools are off")
	chatCtx.setOfferedTools(policy.offeredAgentToolNames())

	args := []byte(`{"schedule_input":"every day at 9","prompt":"do the thing","skill_ids":["` + uuid.NewString() + `"],"use_current_thread":false}`)
	_, _, err := a.dispatchToolUse(context.Background(), chatCtx, toolUse(agenttools.CreateAgentJobToolSpec.Name, args))
	require.ErrorContains(t, err, "not available in this conversation", "refused at dispatch, as it was never offered")

	// Even if it were dispatched (a future change to the offered set), the handler refuses on its
	// own and touches nothing: the Agent has no datastore, so reaching it would panic.
	out, err := a.createAgentJobTool(context.Background(), chat, args)
	require.NoError(t, err)
	var res createAgentJobToolResult
	require.NoError(t, json.Unmarshal([]byte(out), &res))
	require.False(t, res.Success)
	require.Contains(t, res.Error, "sandboxed conversation")
	require.Empty(t, res.AgentJobID)
}

// A sandboxed chat's active mood contributes no ritual ids to the turn's tools, so the MCP
// servers linked to the mood's skills are neither discovered nor offered there.
func TestSandboxedChat_MoodRitualMCPServersAreNotOffered(t *testing.T) {
	a := &Agent{logger: zap.NewNop()}
	moodRitual := uuid.New()
	mood := &models.Mood{ID: uuid.New(), RitualIDs: []uuid.UUID{moodRitual}}
	policyFor := func(sandboxed bool) turnToolPolicy {
		chat := &models.Chat{ID: uuid.New(), UserID: uuid.New(), ToolsEnabled: true, ContextScope: sandboxScope(sandboxed)}
		return a.buildTurnToolPolicy(context.Background(), &chatContext{chat: chat, activeMood: mood}, chat.UserID, &models.ChatMessage{})
	}
	require.Contains(t, policyFor(false).ritualIDs, moodRitual, "an ordinary chat loads its mood's skill servers")
	require.NotContains(t, policyFor(true).ritualIDs, moodRitual)
}
