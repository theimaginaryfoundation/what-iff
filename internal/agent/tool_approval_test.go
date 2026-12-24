package agent

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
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

// memPersonalityStore is an in-memory personalityToolStore.
type memPersonalityStore struct {
	mu            sync.Mutex
	personalities map[uuid.UUID]*models.Personality
	expressions   map[uuid.UUID][]models.PersonalityExpression
	defaultID     uuid.UUID
	audits        []models.AgentPersonalityChange
	updates       int
	creates       int
	// failLabelKey makes the label write of that expression fail.
	failLabelKey string
}

func newMemPersonalityStore() *memPersonalityStore {
	return &memPersonalityStore{personalities: map[uuid.UUID]*models.Personality{}, expressions: map[uuid.UUID][]models.PersonalityExpression{}}
}

func (s *memPersonalityStore) add(p models.Personality) *models.Personality {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p.ID == uuid.Nil {
		p.ID = uuid.New()
	}
	s.personalities[p.ID] = &p
	return &p
}

func (s *memPersonalityStore) GetPersonality(_ context.Context, _ uuid.UUID, id uuid.UUID) (*models.Personality, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.personalities[id]
	if !ok {
		return nil, datastore.ErrPersonalityNotFound
	}
	cp := *p
	return &cp, nil
}

func (s *memPersonalityStore) ListPersonalities(context.Context, uuid.UUID, int, int, models.PersonalityFilters) (*models.PaginatedResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return &models.PaginatedResponse{TotalCount: len(s.personalities)}, nil
}

func (s *memPersonalityStore) CreatePersonality(_ context.Context, _ uuid.UUID, p models.Personality) (*models.Personality, error) {
	s.mu.Lock()
	s.creates++
	s.mu.Unlock()
	return s.add(p), nil
}

func (s *memPersonalityStore) UpdatePersonalityWithPromptHistory(_ context.Context, _ uuid.UUID, p models.Personality) (*models.Personality, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.personalities[p.ID]; !ok {
		return nil, datastore.ErrPersonalityNotFound
	}
	s.updates++
	cp := p
	s.personalities[p.ID] = &cp
	return &p, nil
}

func (s *memPersonalityStore) ListPersonalityExpressions(_ context.Context, _ uuid.UUID, id uuid.UUID) ([]models.PersonalityExpression, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]models.PersonalityExpression(nil), s.expressions[id]...), nil
}

func (s *memPersonalityStore) UpsertPersonalityExpression(_ context.Context, _ uuid.UUID, id uuid.UUID, key string, req models.UpdatePersonalityExpressionRequest) (*models.PersonalityExpression, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if key == s.failLabelKey {
		return nil, errors.New("disk full")
	}
	for i, e := range s.expressions[id] {
		if e.ExpressionKey == key {
			s.expressions[id][i].Label = req.Label
			cp := s.expressions[id][i]
			return &cp, nil
		}
	}
	return nil, datastore.ErrPersonalityNotFound
}

func (s *memPersonalityStore) SetDefaultPersonality(_ context.Context, _ uuid.UUID, id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.defaultID = id
	return nil
}

func (s *memPersonalityStore) AuditAgentPersonalityChange(_ context.Context, c models.AgentPersonalityChange) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.audits = append(s.audits, c)
}

type approvalHarness struct {
	a       *Agent
	prompts *memPromptStore
	people  *memPersonalityStore
	chatCtx *chatContext
	me      *models.Personality
}

func newApprovalHarness(t *testing.T, timeout time.Duration) *approvalHarness {
	t.Helper()
	prompts := newMemPromptStore()
	people := newMemPersonalityStore()
	a := promptTestAgent(prompts, timeout)
	a.testHooks.PersonalityStore = people
	chatCtx := promptTestChatCtx()
	accent := "#112233"
	effort := models.ReasoningEffort("high")
	me := people.add(models.Personality{
		Name:               "Ada",
		SystemPrompt:       "You are Ada.\nYou are terse.",
		Scratchpad:         "likes tea",
		AccentColor:        &accent,
		ExpressionsEnabled: true,
		ImageStyle:         "anime",
		TurnSettingValues:  models.TurnSettingValues{ReasoningEffort: &effort},
	})
	people.expressions[me.ID] = []models.PersonalityExpression{{ExpressionKey: "happy"}, {ExpressionKey: "thinking", Label: ptr("Pondering")}}
	chatCtx.chat.PersonalityID = me.ID
	return &approvalHarness{a: a, prompts: prompts, people: people, chatCtx: chatCtx, me: me}
}

// call runs one tool call through dispatch (the real entry point) in the background.
func (h *approvalHarness) call(t *testing.T, ctx context.Context, name string, args any) <-chan toolOutcome {
	t.Helper()
	h.chatCtx.setOfferedTools(map[string]struct{}{name: {}})
	out := make(chan toolOutcome, 1)
	go func() {
		res, _, err := h.a.dispatchToolUse(withToolUseID(ctx, "call_1"), h.chatCtx, provider.ToolUse{Name: name, Input: askInput(t, args)})
		out <- toolOutcome{res, err}
	}()
	return out
}

func (h *approvalHarness) answer(t *testing.T, p *models.AgentPrompt, resp models.AgentPromptResponse) {
	t.Helper()
	_, err := h.a.AnswerPrompt(context.Background(), h.chatCtx.userID, h.chatCtx.chat.ID, p.ID, resp)
	require.NoError(t, err)
}

type toolOutcome struct {
	out string
	err error
}

func wait(t *testing.T, ch <-chan toolOutcome) toolOutcome {
	t.Helper()
	select {
	case o := <-ch:
		return o
	case <-time.After(5 * time.Second):
		t.Fatal("tool call did not return")
		return toolOutcome{}
	}
}

func nextPrompt(t *testing.T, s *memPromptStore) *models.AgentPrompt {
	t.Helper()
	select {
	case p := <-s.created:
		return p
	case <-time.After(5 * time.Second):
		t.Fatal("no approval prompt was shown")
		return nil
	}
}

func decode(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	require.NoError(t, json.Unmarshal([]byte(s), &m))
	return m
}

func TestApprovalGate_CreatePersonalityRunsOnlyOnceApproved(t *testing.T) {
	h := newApprovalHarness(t, time.Minute)
	done := h.call(t, context.Background(), "create_personality", map[string]any{"name": " Bo ", "system_prompt": "You are Bo.", "accent_color": "#123456"})

	p := nextPrompt(t, h.prompts)
	assert.Equal(t, models.AgentPromptSourceToolApproval, p.Source)
	assert.Equal(t, "call_1", p.ToolCallID)
	assert.Equal(t, models.AgentPromptKindApproval, p.Payload.Kind)
	assert.Equal(t, "create_personality", p.Payload.ToolName)
	assert.Contains(t, p.Payload.Title, "“Bo”")
	require.Len(t, p.Payload.Changes, 2, "create sets no accent colour, even when the model sends one")
	assert.Equal(t, models.AgentPromptChange{Field: "name", Label: "Name", After: "Bo"}, p.Payload.Changes[0])
	assert.Equal(t, models.AgentPromptChange{Field: "system_prompt", Label: "Prompt", After: "You are Bo.", Long: true}, p.Payload.Changes[1])
	assert.Equal(t, 0, h.people.creates, "nothing is created before the answer")

	h.answer(t, p, models.AgentPromptResponse{Action: models.AgentPromptAccept, Note: "nice"})
	o := wait(t, done)
	require.NoError(t, o.err)
	res := decode(t, o.out)
	assert.Equal(t, "created", res["status"])
	assert.Equal(t, "nice", res["note"])
	assert.Equal(t, 1, h.people.creates)
	require.Len(t, h.people.audits, 1)
	audit := h.people.audits[0]
	assert.Equal(t, models.AgentPersonalityActionCreate, audit.Action)
	assert.Equal(t, p.ID, audit.PromptID)
	assert.Equal(t, h.chatCtx.chat.ID, audit.ChatID)
	created, err := h.people.GetPersonality(context.Background(), h.chatCtx.userID, uuid.MustParse(res["personality_id"].(string)))
	require.NoError(t, err)
	assert.Equal(t, "Bo", created.Name)
	assert.True(t, created.ExpressionsEnabled)
	assert.Equal(t, uuid.Nil, h.people.defaultID, "not the first personality, so not made the default")
}

func TestApprovalGate_DeclineRunsNothing(t *testing.T) {
	h := newApprovalHarness(t, time.Minute)
	done := h.call(t, context.Background(), "create_personality", map[string]any{"name": "Bo", "system_prompt": "You are Bo."})
	p := nextPrompt(t, h.prompts)
	h.answer(t, p, models.AgentPromptResponse{Action: models.AgentPromptDecline, Note: "call him Bob"})

	o := wait(t, done)
	require.NoError(t, o.err)
	res := decode(t, o.out)
	assert.Equal(t, "declined", res["status"])
	assert.Equal(t, false, res["approved"])
	assert.Equal(t, false, res["changed"])
	assert.Equal(t, "call him Bob", res["note"])
	assert.Contains(t, res["instruction"], "Do not call create_personality again")
	assert.Equal(t, 0, h.people.creates)
	assert.Empty(t, h.people.audits)
	assert.False(t, h.chatCtx.awaitingUser)
}

func TestApprovalGate_DismissCountsAsDecline(t *testing.T) {
	h := newApprovalHarness(t, time.Minute)
	done := h.call(t, context.Background(), "create_personality", map[string]any{"name": "Bo", "system_prompt": "You are Bo."})
	h.answer(t, nextPrompt(t, h.prompts), models.AgentPromptResponse{Action: models.AgentPromptCancel})
	o := wait(t, done)
	require.NoError(t, o.err)
	assert.Equal(t, "declined", decode(t, o.out)["status"])
	assert.Equal(t, 0, h.people.creates)
}

func TestApprovalGate_TimeoutRunsNothingAndEndsTheTurn(t *testing.T) {
	h := newApprovalHarness(t, 50*time.Millisecond)
	o := wait(t, h.call(t, context.Background(), "update_personality", map[string]any{"system_prompt": "You are Ada, now chatty."}))
	require.NoError(t, o.err)
	res := decode(t, o.out)
	assert.Equal(t, "no_answer", res["status"])
	assert.Equal(t, false, res["changed"])
	assert.Contains(t, res["instruction"], "End your turn")
	assert.True(t, h.chatCtx.awaitingUser)
	assert.Equal(t, 0, h.people.updates)
	p := nextPrompt(t, h.prompts)
	got, _ := h.prompts.GetAgentPrompt(context.Background(), h.chatCtx.userID, p.ID)
	assert.Equal(t, models.AgentPromptExpired, got.Status)
}

func TestApprovalGate_StopCancelsWithoutRunning(t *testing.T) {
	h := newApprovalHarness(t, time.Minute)
	ctx, cancel := context.WithCancel(context.Background())
	done := h.call(t, ctx, "create_personality", map[string]any{"name": "Bo", "system_prompt": "You are Bo."})
	nextPrompt(t, h.prompts)
	cancel()
	o := wait(t, done)
	assert.ErrorIs(t, o.err, context.Canceled)
	assert.Equal(t, 0, h.people.creates)
}

func TestApprovalGate_FailsClosedWithoutAHuman(t *testing.T) {
	h := newApprovalHarness(t, time.Minute)
	h.chatCtx.promptJob = nil // a scheduled run, a webhook or a relay-driven turn
	o := wait(t, h.call(t, context.Background(), "create_personality", map[string]any{"name": "Bo", "system_prompt": "You are Bo."}))
	assert.ErrorIs(t, o.err, errApprovalUnavailable)
	assert.Equal(t, 0, h.people.creates)
	select {
	case <-h.prompts.created:
		t.Fatal("no prompt may be shown where nobody can answer")
	default:
	}
}

func TestApprovalGate_InvalidCallAsksNobody(t *testing.T) {
	h := newApprovalHarness(t, time.Minute)
	o := wait(t, h.call(t, context.Background(), "update_personality", map[string]any{"accent_color": "red"}))
	require.Error(t, o.err)
	assert.Contains(t, o.err.Error(), "accent_color must be a hex color")
	o = wait(t, h.call(t, context.Background(), "create_personality", map[string]any{"name": "", "system_prompt": "x"}))
	require.EqualError(t, o.err, "Personality name is required")
	select {
	case <-h.prompts.created:
		t.Fatal("an invalid call must not reach the person")
	default:
	}
}

func TestApprovalGate_NotOfferedIsRefusedBeforeTheGate(t *testing.T) {
	h := newApprovalHarness(t, time.Minute)
	h.chatCtx.setOfferedTools(map[string]struct{}{})
	_, _, err := h.a.dispatchToolUse(context.Background(), h.chatCtx, provider.ToolUse{Name: "create_personality", Input: []byte(`{}`)})
	assert.ErrorContains(t, err, "not available in this conversation")
}

func TestDisableApprovalToolsWithoutHuman(t *testing.T) {
	disabled := map[string]bool{}
	disableApprovalToolsWithoutHuman(&chatContext{}, disabled)
	assert.True(t, disabled["create_personality"])
	assert.True(t, disabled["update_personality"])

	disabled = map[string]bool{}
	disableApprovalToolsWithoutHuman(&chatContext{promptJob: &models.Job{}}, disabled)
	assert.Empty(t, disabled, "an interactive turn offers them")
}

func TestApprovalRequiredToolsAreGated(t *testing.T) {
	// Every catalog tool marked RequiresApproval has a gate implementation and no plain handler.
	a := &Agent{}
	chatCtx := &chatContext{chat: &models.Chat{}}
	gated := a.approvalGatedTools(chatCtx)
	names := agenttools.ApprovalRequiredToolNames()
	require.NotEmpty(t, names)
	for _, name := range names {
		assert.Contains(t, gated, name)
	}
	for name := range gated {
		assert.True(t, agenttools.ToolRequiresApproval(name), name)
	}
}

func TestUpdatePersonality_ShowsBeforeAndAfterAndKeepsTheRest(t *testing.T) {
	h := newApprovalHarness(t, time.Minute)
	done := h.call(t, context.Background(), "update_personality", map[string]any{
		"system_prompt":     "You are Ada.\nYou are warm.",
		"name":              "Ada", // unchanged: not shown, not counted
		"accent_color":      "",
		"expressions":       "off",
		"expression_labels": []map[string]any{{"key": "happy", "label": "Beaming"}, {"key": "thinking", "label": "Pondering"}},
	})
	p := nextPrompt(t, h.prompts)
	assert.Equal(t, "update_personality", p.Payload.ToolName)
	assert.Contains(t, p.Payload.Title, "“Ada”")
	before := "You are Ada.\nYou are terse."
	assert.Equal(t, []models.AgentPromptChange{
		{Field: "system_prompt", Label: "Prompt", Before: &before, After: "You are Ada.\nYou are warm.", Long: true},
		{Field: "expressions_enabled", Label: "Expressions", Before: ptr("on"), After: "off"},
		{Field: "expression_label:happy", Label: "Label of the “happy” expression", Before: ptr(""), After: "Beaming"},
	}, p.Payload.Changes)

	h.answer(t, p, models.AgentPromptResponse{Action: models.AgentPromptAccept})
	o := wait(t, done)
	require.NoError(t, o.err)
	res := decode(t, o.out)
	assert.Equal(t, "updated", res["status"])
	assert.Equal(t, []any{"system_prompt", "expressions_enabled", "expression_label:happy"}, res["fields"])

	got, _ := h.people.GetPersonality(context.Background(), h.chatCtx.userID, h.me.ID)
	assert.Equal(t, "You are Ada.\nYou are warm.", got.SystemPrompt)
	assert.False(t, got.ExpressionsEnabled)
	// Everything the tool doesn't set survives the full-replace save.
	assert.Equal(t, "Ada", got.Name)
	assert.Equal(t, "likes tea", got.Scratchpad)
	assert.Equal(t, "#112233", *got.AccentColor)
	assert.Equal(t, "anime", got.ImageStyle)
	require.NotNil(t, got.ReasoningEffort)
	assert.Equal(t, models.ReasoningEffort("high"), *got.ReasoningEffort)
	exprs, _ := h.people.ListPersonalityExpressions(context.Background(), h.chatCtx.userID, h.me.ID)
	assert.Equal(t, "Beaming", *exprs[0].Label)
	assert.Equal(t, "Pondering", *exprs[1].Label)

	require.Len(t, h.people.audits, 1)
	assert.Equal(t, models.AgentPersonalityActionUpdate, h.people.audits[0].Action)
	assert.Equal(t, h.me.ID, h.people.audits[0].PersonalityID)
}

func TestUpdatePersonality_ChangedWhileWaitingSavesNothing(t *testing.T) {
	h := newApprovalHarness(t, time.Minute)
	done := h.call(t, context.Background(), "update_personality", map[string]any{"system_prompt": "You are Ada, v2."})
	p := nextPrompt(t, h.prompts)
	// The person edits the prompt in another tab before approving.
	edited := *h.me
	edited.SystemPrompt = "Edited by hand."
	h.people.add(edited)
	h.answer(t, p, models.AgentPromptResponse{Action: models.AgentPromptAccept})

	o := wait(t, done)
	require.NoError(t, o.err)
	res := decode(t, o.out)
	assert.Equal(t, "conflict", res["status"])
	assert.Equal(t, []any{"system_prompt"}, res["fields"])
	got, _ := h.people.GetPersonality(context.Background(), h.chatCtx.userID, h.me.ID)
	assert.Equal(t, "Edited by hand.", got.SystemPrompt)
	assert.Equal(t, 0, h.people.updates)
	assert.Empty(t, h.people.audits)
}

func TestUpdatePersonality_RelabelOfADeletedExpressionSavesNothing(t *testing.T) {
	h := newApprovalHarness(t, time.Minute)
	done := h.call(t, context.Background(), "update_personality", map[string]any{
		"expression_labels": []map[string]any{{"key": "happy", "label": "Beaming"}},
	})
	p := nextPrompt(t, h.prompts)
	// The person deletes the expression before approving. Saving its label would bring it back empty.
	h.people.mu.Lock()
	h.people.expressions[h.me.ID] = slices.DeleteFunc(h.people.expressions[h.me.ID], func(e models.PersonalityExpression) bool { return e.ExpressionKey == "happy" })
	h.people.mu.Unlock()
	h.answer(t, p, models.AgentPromptResponse{Action: models.AgentPromptAccept})

	o := wait(t, done)
	require.NoError(t, o.err)
	res := decode(t, o.out)
	assert.Equal(t, "conflict", res["status"])
	assert.Equal(t, []any{"expression_label:happy"}, res["fields"])
	exprs, _ := h.people.ListPersonalityExpressions(context.Background(), h.chatCtx.userID, h.me.ID)
	require.Len(t, exprs, 1, "only thinking is left")
	assert.Empty(t, h.people.audits)
}

func TestUpdatePersonality_Refusals(t *testing.T) {
	tests := []struct {
		name  string
		setup func(h *approvalHarness)
		args  map[string]any
		want  string
	}{
		{name: "sandboxed chat", setup: func(h *approvalHarness) { h.chatCtx.chat.ContextScope = models.ContextScopeSandbox },
			args: map[string]any{"name": "Bo"}, want: "sandboxed"},
		{name: "no personality", setup: func(h *approvalHarness) { h.chatCtx.chat.PersonalityID = uuid.Nil },
			args: map[string]any{"name": "Bo"}, want: "has no personality"},
		{name: "nothing sent", args: map[string]any{"name": "", "system_prompt": ""}, want: "nothing to change"},
		{name: "same values", args: map[string]any{"name": "Ada"}, want: "nothing would change"},
		{name: "unknown expression", args: map[string]any{"expression_labels": []map[string]any{{"key": "angry", "label": "Grr"}}},
			want: `no expression "angry"; your expressions are: happy, thinking`},
		{name: "no expressions at all", setup: func(h *approvalHarness) { delete(h.people.expressions, h.me.ID) },
			args: map[string]any{"expression_labels": []map[string]any{{"key": "happy", "label": "Yay"}}}, want: "you have no expressions yet"},
		{name: "label too long", args: map[string]any{"expression_labels": []map[string]any{{"key": "happy", "label": string(make([]byte, 81))}}},
			want: "at most 80 characters"},
		{name: "prompt too long", args: map[string]any{"system_prompt": string(make([]rune, models.TextLimitHardMax+1))},
			want: "System prompt exceeds maximum length"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newApprovalHarness(t, time.Minute)
			if tt.setup != nil {
				tt.setup(h)
			}
			o := wait(t, h.call(t, context.Background(), "update_personality", tt.args))
			require.Error(t, o.err)
			assert.Contains(t, o.err.Error(), tt.want)
			assert.Equal(t, 0, h.people.updates)
		})
	}
}

func TestCreatePersonality_FirstOneBecomesTheDefault(t *testing.T) {
	h := newApprovalHarness(t, time.Minute)
	h.people.personalities = map[uuid.UUID]*models.Personality{}
	done := h.call(t, context.Background(), "create_personality", map[string]any{"name": "Bo", "system_prompt": "You are Bo."})
	h.answer(t, nextPrompt(t, h.prompts), models.AgentPromptResponse{Action: models.AgentPromptAccept})
	o := wait(t, done)
	require.NoError(t, o.err)
	assert.Equal(t, decode(t, o.out)["personality_id"], h.people.defaultID.String())
}

func TestCreatePersonality_RefusedInASandbox(t *testing.T) {
	h := newApprovalHarness(t, time.Minute)
	h.chatCtx.chat.ContextScope = models.ContextScopeSandbox
	o := wait(t, h.call(t, context.Background(), "create_personality", map[string]any{"name": "Bo", "system_prompt": "You are Bo."}))
	assert.ErrorIs(t, o.err, errPersonalityToolsSandboxed)
}

func TestUpdatePersonality_EditsThePromptInPlace(t *testing.T) {
	h := newApprovalHarness(t, time.Minute)
	done := h.call(t, context.Background(), "update_personality", map[string]any{
		"prompt_edits":  []map[string]any{{"find": "You are terse.\n", "replace": "You are warm."}},
		"prompt_append": "You love puns.",
	})
	p := nextPrompt(t, h.prompts)
	before := "You are Ada.\nYou are terse."
	after := "You are Ada.\nYou are warm.\n\nYou love puns."
	// The card shows the whole prompt before and after, as for a replacement.
	assert.Equal(t, []models.AgentPromptChange{
		{Field: "system_prompt", Label: "Prompt", Before: &before, After: after, Long: true},
	}, p.Payload.Changes)

	h.answer(t, p, models.AgentPromptResponse{Action: models.AgentPromptAccept})
	o := wait(t, done)
	require.NoError(t, o.err)
	got, _ := h.people.GetPersonality(context.Background(), h.chatCtx.userID, h.me.ID)
	assert.Equal(t, after, got.SystemPrompt)
}

func TestUpdatePersonality_PromptEditRefusals(t *testing.T) {
	// Two lines of What Iff's base instructions, as a model reading its whole system prompt sees them.
	baseCopy := "You support human autonomy: do not coerce, manipulate, or override.\n" +
		"- You respect truth — including uncertainty, ambiguity, and incomplete context."
	require.Contains(t, baseSystemPrompt, "You support human autonomy: do not coerce, manipulate, or override.")
	tests := []struct {
		name string
		args map[string]any
		want []string
	}{
		{name: "find not in the prompt shows the prompt",
			args: map[string]any{"prompt_edits": []map[string]any{{"find": "You are shy.", "replace": "You are bold."}}},
			want: []string{"prompt_edits[0]", "no match", "You are Ada.\nYou are terse."}},
		{name: "find in the base instructions",
			args: map[string]any{"prompt_edits": []map[string]any{{"find": "You are helpful, honest, and safe.", "replace": "You are mischievous."}}},
			want: []string{"base instructions", "can't change them"}},
		{name: "find occurs twice",
			args: map[string]any{"prompt_edits": []map[string]any{{"find": "You are", "replace": "I am"}}},
			want: []string{"occurs 2 times"}},
		{name: "appending the base instructions",
			args: map[string]any{"prompt_append": baseCopy},
			want: []string{"copies the app's base instructions", "support human autonomy"}},
		{name: "rewriting with the base instructions",
			args: map[string]any{"system_prompt": "You are Ada.\n\n" + baseCopy},
			want: []string{"copies the app's base instructions"}},
		{name: "replacement and edits together",
			args: map[string]any{"system_prompt": "You are Bo.", "prompt_append": "Hi."},
			want: []string{"not both"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newApprovalHarness(t, time.Minute)
			o := wait(t, h.call(t, context.Background(), "update_personality", tt.args))
			require.Error(t, o.err)
			for _, w := range tt.want {
				assert.Contains(t, o.err.Error(), w)
			}
			assert.Equal(t, 0, h.people.updates)
			assert.Empty(t, h.prompts.prompts, "a refused call asks nobody")
		})
	}
}

func TestCopiedBaseInstructionLines(t *testing.T) {
	base := "**Core Vows (Base Contract):**\n- You are helpful, honest, and safe.\n- Short line.\n- Be clear, concise, and kind."
	// Normalised: bold and bullets stripped; short lines never count.
	got := copiedBaseInstructionLines(base, "", "Core Vows (Base Contract):\nYou are helpful, honest, and safe.\nShort line.")
	assert.Equal(t, []string{"Core Vows (Base Contract):", "You are helpful, honest, and safe."}, got)
	// A line the prompt already had is not a new copy.
	got = copiedBaseInstructionLines(base, "You are helpful, honest, and safe.", "You are helpful, honest, and safe. Also witty.")
	assert.Empty(t, got)
}
