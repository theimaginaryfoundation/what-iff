package agent

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	agenttools "github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// memConnectorStore is the user's connectors: attached are on in the thread, the rest are not.
type memConnectorStore struct {
	all       []*models.MCPServer
	attached  map[uuid.UUID]bool
	adds      []uuid.UUID
	audits    []models.AgentConnectorEnable
	pagesRead int
}

func (s *memConnectorStore) ListAvailableChatMCPServers(_ context.Context, _, _ uuid.UUID, pageNum, pageSize int, _ models.MCPServerFilters) (*models.PaginatedResponse, error) {
	var out []any
	for _, srv := range s.all {
		if !s.attached[srv.ID] {
			out = append(out, srv)
		}
	}
	total := len(out)
	start := min((pageNum-1)*pageSize, total)
	end := min(start+pageSize, total)
	s.pagesRead++
	return &models.PaginatedResponse{Results: out[start:end], TotalCount: total, Page: pageNum}, nil
}

func (s *memConnectorStore) AddMCPServerToChat(_ context.Context, _, _, id uuid.UUID) error {
	for _, srv := range s.all {
		if srv.ID == id {
			s.attached[id] = true
			s.adds = append(s.adds, id)
			return nil
		}
	}
	return datastore.ErrMCPServerNotFound
}

func (s *memConnectorStore) AuditAgentConnectorEnable(_ context.Context, c models.AgentConnectorEnable) {
	s.audits = append(s.audits, c)
}

type connectorHarness struct {
	*approvalHarness
	store              *memConnectorStore
	gmail, cal, linear *models.MCPServer
}

// newConnectorHarness: Gmail is on in the thread; Calendar (asks first) and Linear (set to turn
// on without asking) are installed but not on.
func newConnectorHarness(t *testing.T) *connectorHarness {
	t.Helper()
	h := newApprovalHarness(t, time.Minute)
	gmail := &models.MCPServer{ID: uuid.New(), Name: "Gmail", Description: "Read and send email.", Status: models.MCPServerStatusActive}
	cal := &models.MCPServer{ID: uuid.New(), Name: "Calendar", Description: "Your calendar. Events and invites.", Status: models.MCPServerStatusActive}
	linear := &models.MCPServer{ID: uuid.New(), Name: "Linear", Description: "Issues.", Status: models.MCPServerStatusActive, AgentCanEnable: true}
	store := &memConnectorStore{all: []*models.MCPServer{gmail, cal, linear}, attached: map[uuid.UUID]bool{gmail.ID: true}}
	h.a.testHooks.ConnectorStore = store
	// The turn's connector scope, as prepareTurnMCPToolSpecs caches it.
	h.chatCtx.setMCPServerCache([]*models.MCPServer{gmail}, nil)
	return &connectorHarness{approvalHarness: h, store: store, gmail: gmail, cal: cal, linear: linear}
}

func (h *connectorHarness) enable(t *testing.T, ids ...uuid.UUID) <-chan toolOutcome {
	t.Helper()
	raw := make([]string, 0, len(ids))
	for _, id := range ids {
		raw = append(raw, id.String())
	}
	return h.call(t, context.Background(), agenttools.EnableConnectorsToolSpec.Name, map[string]any{
		"mcp_server_ids": raw,
		"reason":         "To check your meetings tomorrow.",
	})
}

func TestEnableConnectors_AttachesOnlyOnceApproved(t *testing.T) {
	h := newConnectorHarness(t)
	ch := h.enable(t, h.cal.ID)
	p := nextPrompt(t, h.prompts)
	assert.Empty(t, h.store.adds, "nothing is attached before the answer")
	assert.Equal(t, models.AgentPromptSourceToolApproval, p.Source)
	assert.Equal(t, "Turn on “Calendar” in this thread", p.Payload.Title)
	assert.Equal(t, "To check your meetings tomorrow.\n\nAlready on in this thread: Gmail.", p.Payload.Message)
	require.Len(t, p.Payload.Changes, 1)
	assert.Nil(t, p.Payload.Changes[0].Before, "no before: striking out the connectors already on would read as removing them")
	assert.Equal(t, "Calendar", p.Payload.Changes[0].After)

	h.answer(t, p, models.AgentPromptResponse{Action: models.AgentPromptAccept, Note: "only tomorrow"})
	o := wait(t, ch)
	require.NoError(t, o.err)
	res := decode(t, o.out)
	assert.Equal(t, true, res["changed"])
	assert.Equal(t, true, res["approved"])
	assert.Contains(t, res["note"], "only tomorrow")
	assert.Equal(t, []uuid.UUID{h.cal.ID}, h.store.adds)
	require.Len(t, h.store.audits, 1)
	assert.Equal(t, p.ID, h.store.audits[0].PromptID)
	assert.False(t, h.store.audits[0].PreApproved)
	assert.Equal(t, []string{"Calendar"}, h.store.audits[0].Names)
}

func TestEnableConnectors_PreApprovedConnectorAsksNobody(t *testing.T) {
	h := newConnectorHarness(t)
	o := wait(t, h.enable(t, h.linear.ID))
	require.NoError(t, o.err)
	select {
	case <-h.prompts.created:
		t.Fatal("a connector set to turn on without asking must not show a prompt")
	default:
	}
	res := decode(t, o.out)
	assert.Equal(t, true, res["pre_approved"])
	assert.Equal(t, []uuid.UUID{h.linear.ID}, h.store.adds)
	require.Len(t, h.store.audits, 1)
	assert.True(t, h.store.audits[0].PreApproved)
	assert.Equal(t, uuid.Nil, h.store.audits[0].PromptID)
}

func TestEnableConnectors_OneConnectorThatAsksMeansTheCallAsks(t *testing.T) {
	h := newConnectorHarness(t)
	ch := h.enable(t, h.linear.ID, h.cal.ID)
	p := nextPrompt(t, h.prompts)
	assert.Equal(t, "Turn on 2 connectors in this thread", p.Payload.Title)
	h.answer(t, p, models.AgentPromptResponse{Action: models.AgentPromptDecline})
	o := wait(t, ch)
	require.NoError(t, o.err)
	assert.Equal(t, "declined", decode(t, o.out)["status"])
	assert.Empty(t, h.store.adds, "a declined call attaches nothing, not even the pre-approved one")
	assert.Empty(t, h.store.audits)
}

// A connector past the first page of the user's list is still one the agent can turn on (it
// must not read as "unknown").
func TestEnableConnectors_FindsConnectorsPastTheFirstPage(t *testing.T) {
	h := newConnectorHarness(t)
	for i := 0; i < otherConnectorsPageSize+20; i++ {
		h.store.all = append(h.store.all, &models.MCPServer{ID: uuid.New(), Name: "Filler", Status: models.MCPServerStatusActive})
	}
	last := &models.MCPServer{ID: uuid.New(), Name: "Notion", Status: models.MCPServerStatusActive, AgentCanEnable: true}
	h.store.all = append(h.store.all, last)

	o := wait(t, h.enable(t, last.ID))
	require.NoError(t, o.err)
	assert.Equal(t, []uuid.UUID{last.ID}, h.store.adds)
	assert.Equal(t, 2, h.store.pagesRead, "two pages hold every connector; the read stops there")
}

func TestEnableConnectors_AlreadyOnChangesNothing(t *testing.T) {
	h := newConnectorHarness(t)
	o := wait(t, h.enable(t, h.gmail.ID))
	require.NoError(t, o.err)
	res := decode(t, o.out)
	assert.Equal(t, false, res["changed"])
	assert.Len(t, res["already_on"], 1)
	assert.Empty(t, h.store.adds)
}

func TestEnableConnectors_RefusalsAskNobody(t *testing.T) {
	cases := map[string]map[string]any{
		"unknown id":  {"mcp_server_ids": []string{uuid.NewString()}, "reason": "x"},
		"not an id":   {"mcp_server_ids": []string{"calendar"}, "reason": "x"},
		"no ids":      {"mcp_server_ids": []string{}, "reason": "x"},
		"too many":    {"mcp_server_ids": manyIDs(maxEnableConnectorsPerCall + 1), "reason": "x"},
		"bad payload": {"mcp_server_ids": "nope"},
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			h := newConnectorHarness(t)
			o := wait(t, h.call(t, context.Background(), agenttools.EnableConnectorsToolSpec.Name, args))
			require.Error(t, o.err)
			select {
			case <-h.prompts.created:
				t.Fatal("an invalid call must not show a prompt")
			default:
			}
			assert.Empty(t, h.store.adds)
		})
	}
}

func TestEnableConnectors_RefusedInASandbox(t *testing.T) {
	h := newConnectorHarness(t)
	h.chatCtx.chat.ContextScope = models.ContextScopeSandbox
	o := wait(t, h.enable(t, h.linear.ID))
	require.ErrorIs(t, o.err, errConnectorToolsSandboxed)
	assert.Empty(t, h.store.adds)
}

// Where nobody can approve (a job, a webhook or relay run), a connector the user lets agents turn
// on without asking still turns on; any other is refused, and nothing is asked or attached.
func TestEnableConnectors_WithoutAHumanOnlyPreApprovedConnectorsTurnOn(t *testing.T) {
	h := newConnectorHarness(t)
	h.chatCtx.promptJob = nil
	o := wait(t, h.enable(t, h.linear.ID))
	require.NoError(t, o.err)
	assert.Equal(t, true, decode(t, o.out)["pre_approved"])
	assert.Equal(t, []uuid.UUID{h.linear.ID}, h.store.adds)
	require.Len(t, h.store.audits, 1)
	assert.True(t, h.store.audits[0].PreApproved)

	h2 := newConnectorHarness(t)
	h2.chatCtx.promptJob = nil
	for _, ids := range [][]uuid.UUID{{h2.cal.ID}, {h2.linear.ID, h2.cal.ID}} {
		o = wait(t, h2.enable(t, ids...))
		require.ErrorIs(t, o.err, errApprovalUnavailable)
	}
	select {
	case <-h2.prompts.created:
		t.Fatal("nobody can answer a prompt here")
	default:
	}
	assert.Empty(t, h2.store.adds, "a call that needs approval turns nothing on, not even its pre-approved part")
}

// The other approval tools still fail closed without a human: only enable_connectors and the
// post_to_* tools run their prepare there.
func TestApprovalGate_OnlyPreApprovableToolsRunWithoutAHuman(t *testing.T) {
	h := newApprovalHarness(t, time.Minute)
	h.chatCtx.promptJob = nil
	o := wait(t, h.call(t, context.Background(), agenttools.UpdatePersonalityToolSpec.Name, map[string]any{"name": "New name"}))
	require.ErrorIs(t, o.err, errApprovalUnavailable)
	assert.Equal(t, map[string]bool{
		agenttools.EnableConnectorsToolSpec.Name: true,
		discordPostToolName:                      true,
		slackPostToolName:                        true,
		buzzPostToolName:                         true,
	}, preApprovableWithoutHuman)
}

func TestEnableConnectors_RegistersToolsOnTheRunningAdapterWhenItCan(t *testing.T) {
	h := newConnectorHarness(t)
	var added []agenttools.FunctionToolSpec
	h.chatCtx.addLateTools = func(specs []agenttools.FunctionToolSpec) bool {
		added = append(added, specs...)
		return true
	}
	o := wait(t, h.enable(t, h.linear.ID))
	require.NoError(t, o.err)
	// No MCP client in this harness, so there are no tools to add, but the model is told to load them now.
	assert.Contains(t, decode(t, o.out)["instruction"], agenttools.LoadToolsToolSpec.Name)
	assert.Empty(t, added)
}

func TestOtherInstalledConnectors_LeavesOutTheThreadsAndSandboxes(t *testing.T) {
	h := newConnectorHarness(t)
	others := h.a.otherInstalledConnectors(context.Background(), h.chatCtx)
	require.Len(t, others, 2)
	assert.ElementsMatch(t, []string{"Calendar", "Linear"}, connectorNames(others))

	h2 := newConnectorHarness(t)
	h2.chatCtx.chat.ContextScope = models.ContextScopeSandbox
	assert.Empty(t, h2.a.otherInstalledConnectors(context.Background(), h2.chatCtx))
}

func TestApplyEnableConnectorsPolicy(t *testing.T) {
	name := agenttools.EnableConnectorsToolSpec.Name
	h := newConnectorHarness(t)
	policy := turnToolPolicy{toolsEnabled: true, disabledTools: map[string]bool{}}
	h.a.applyEnableConnectorsPolicy(context.Background(), h.chatCtx, &policy)
	assert.True(t, policy.offersEnableConnectors(), "offered while a connector is off in the thread")

	h.store.attached[h.cal.ID] = true
	h.store.attached[h.linear.ID] = true
	h.chatCtx.otherConnectorsRead = false
	policy = turnToolPolicy{toolsEnabled: true, disabledTools: map[string]bool{}}
	h.a.applyEnableConnectorsPolicy(context.Background(), h.chatCtx, &policy)
	assert.True(t, policy.disabledTools[name], "not offered when every connector is already on")

	policy = turnToolPolicy{toolsEnabled: true, disabledTools: map[string]bool{}, allowedTools: map[string]bool{name: true}}
	h.chatCtx.otherConnectorsRead = false
	h.store.attached = map[uuid.UUID]bool{}
	h.a.applyEnableConnectorsPolicy(context.Background(), h.chatCtx, &policy)
	assert.True(t, policy.disabledTools[name], "not offered when the allowlist admits no MCP tool")
}

func TestEnableConnectors_OfferedWithoutAHumanOnlyForPreApprovedConnectors(t *testing.T) {
	// Through the whole turn policy: where nobody can approve, the tool is offered only while a
	// connector that turns on without asking is off in the thread.
	h := newConnectorHarness(t)
	h.chatCtx.chat.ToolsEnabled = true
	policy := h.a.buildTurnToolPolicy(context.Background(), h.chatCtx, h.chatCtx.userID, &models.ChatMessage{})
	assert.True(t, policy.offersEnableConnectors())

	h.chatCtx.promptJob = nil // a scheduled run, a webhook or a relay-driven turn
	h.chatCtx.otherConnectorsRead = false
	policy = h.a.buildTurnToolPolicy(context.Background(), h.chatCtx, h.chatCtx.userID, &models.ChatMessage{})
	assert.True(t, policy.offersEnableConnectors(), "Linear turns on without asking")
	assert.True(t, policy.disabledTools[agenttools.UpdatePersonalityToolSpec.Name], "the other approval tools stay off")

	h.store.attached[h.linear.ID] = true
	h.chatCtx.otherConnectorsRead = false
	policy = h.a.buildTurnToolPolicy(context.Background(), h.chatCtx, h.chatCtx.userID, &models.ChatMessage{})
	assert.False(t, policy.offersEnableConnectors(), "only Calendar is off, and it asks first")
}

func TestEnableConnectorsDeveloperNote(t *testing.T) {
	note := enableConnectorsDeveloperNote(true)
	assert.Contains(t, note, "don't see a relevant tool")
	assert.Contains(t, note, agenttools.EnableConnectorsToolSpec.Name)
	assert.Contains(t, note, "other_installed")
	assert.NotContains(t, note, "Nobody can approve")
	assert.Contains(t, enableConnectorsDeveloperNote(false), "only connectors marked turns_on_without_asking")
}

func TestLateToolAdder(t *testing.T) {
	assert.NotNil(t, lateToolAdder(&provider.MockAdapter{}))
	assert.NotNil(t, lateToolAdder(&provider.OpenAIAdapter{}))
	assert.NotNil(t, lateToolAdder(&provider.ClaudeAdapter{}))
	assert.NotNil(t, lateToolAdder(&provider.LocalAdapter{}))
	assert.NotNil(t, lateToolAdder(&provider.GeminiAdapter{}))
	assert.NotNil(t, lateToolAdder(&provider.XiaomiAdapter{}))
	assert.NotNil(t, lateToolAdder(&provider.MoonshotAdapter{}))
	assert.Nil(t, lateToolAdder(nil))
}

func manyIDs(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = uuid.NewString()
	}
	return out
}

func TestEnableConnectors_DeferredAfterSetupCard(t *testing.T) {
	h := newConnectorHarness(t)
	// The setup card freezes scope even if the person dismissed it. Neither
	// ordinary nor pre-approved enable calls may attach or register tools.
	h.chatCtx.connectorSetupScope = map[uuid.UUID]struct{}{h.gmail.ID: {}}
	for _, id := range []uuid.UUID{h.cal.ID, h.linear.ID} {
		o := wait(t, h.enable(t, id))
		require.ErrorIs(t, o.err, errConnectorEnableDeferred)
	}
	assert.Empty(t, h.store.adds)
	assert.Empty(t, h.store.audits)
	assert.Nil(t, h.a.otherConnectorsForList(h.chatCtx))
	select {
	case <-h.prompts.created:
		t.Fatal("a deferred enable must not prompt")
	default:
	}
	// A fresh turn has no frozen scope and preserves the pre-approved flow.
	h.chatCtx.connectorSetupScope = nil
	o := wait(t, h.enable(t, h.linear.ID))
	require.NoError(t, o.err)
	assert.Equal(t, []uuid.UUID{h.linear.ID}, h.store.adds)
}
