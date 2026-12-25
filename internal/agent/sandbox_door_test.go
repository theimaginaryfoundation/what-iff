package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/model"
	agenttools "github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/apicontext"
	"github.com/theimaginaryfoundation/what-iff/internal/metering"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/softwall"
)

// memDoorStore is an account with memories and one sandboxed chat's door.
type memDoorStore struct {
	mu       sync.Mutex
	door     *models.SandboxDoor
	memories []*models.Memory
	items    []models.SandboxDoorItem
	searches int
	failWith error
	// noOwner fails the lookup of who the owner is.
	noOwner error
}

func (s *memDoorStore) GetUserByID(context.Context, uuid.UUID) (*models.UserResponse, error) {
	return &models.UserResponse{Username: "saltdog", FirstName: "Dominic", LastName: "Farrow"}, s.noOwner
}

func (s *memDoorStore) GetSandboxDoor(context.Context, uuid.UUID, uuid.UUID) (*models.SandboxDoor, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.door, nil
}

// change does something to the account while a look runs.
func (s *memDoorStore) change(f func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f()
}

func (s *memDoorStore) ListSandboxDoorItems(context.Context, uuid.UUID, uuid.UUID) ([]models.SandboxDoorItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.items), nil
}

func (s *memDoorStore) AddSandboxDoorItems(_ context.Context, _, _ uuid.UUID, _ models.SandboxDoor, items []models.SandboxDoorItem) ([]models.SandboxDoorItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []models.SandboxDoorItem
	for _, it := range items {
		if slices.ContainsFunc(s.items, func(had models.SandboxDoorItem) bool { return had.MemoryID == it.MemoryID && had.Content == it.Content }) {
			continue
		}
		s.items = slices.DeleteFunc(s.items, func(had models.SandboxDoorItem) bool { return had.MemoryID == it.MemoryID })
		it.ID = uuid.New()
		s.items = append(s.items, it)
		if it.Status == models.SandboxDoorWaiting {
			out = append(out, it)
		}
	}
	return out, nil
}

func (s *memDoorStore) RuleSandboxDoorItem(_ context.Context, _ uuid.UUID, _ *models.Chat, itemID uuid.UUID, seen string, allow bool) (*models.SandboxDoorItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.items {
		if it := &s.items[i]; it.ID == itemID && it.Content == seen {
			it.Status = models.SandboxDoorKeptOut
			if allow {
				it.Status = models.SandboxDoorLetIn
			}
			return it, nil
		}
	}
	return nil, errors.New("no such item")
}

func (s *memDoorStore) SearchAccountMemories(_ context.Context, _, _ uuid.UUID, _ []float32, limit int) ([]*models.Memory, error) {
	s.searches++
	return slices.Clone(s.memories[:min(limit, len(s.memories))]), s.failWith
}

func (s *memDoorStore) ListAccountMemoriesForDoor(_ context.Context, _, _ uuid.UUID, limit int, ids ...uuid.UUID) ([]*models.Memory, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []*models.Memory
	for _, m := range s.memories {
		if len(out) < limit && (len(ids) == 0 || slices.Contains(ids, m.ID)) {
			out = append(out, m)
		}
	}
	return out, nil
}

func (s *memDoorStore) status(content string) models.SandboxDoorStatus {
	for _, it := range s.items {
		if it.Content == content {
			return it.Status
		}
	}
	return ""
}

type doorHarness struct {
	*approvalHarness
	store *memDoorStore
	// judged counts the model's calls.
	judged int
	mu     sync.Mutex
}

const (
	memFine    = "The party sleeps in Saltmere. [fine]"
	memDoubt   = "Marcus may bring his sister. [doubt]"
	memDoubt2  = "Marcus sold his old dice. [doubt]"
	memNo      = "Marcus is a slow player. [no]"
	memSecret  = "Dominic sees a therapist about the group. [fine] [grave]"
	memMissing = "The model fails on this one. [error]"
)

// newDoorHarness is a sandboxed chat whose owner is talking in the app. The model that judges reads
// the tags in the memories above.
func newDoorHarness(t *testing.T, contents ...string) *doorHarness {
	t.Helper()
	h := &doorHarness{approvalHarness: newApprovalHarness(t, time.Minute), store: &memDoorStore{}}
	h.store.door = &models.SandboxDoor{Rule: "ONLY THE CAMPAIGN", Audience: "four players", Open: true}
	for i, c := range contents {
		h.store.memories = append(h.store.memories, &models.Memory{ID: uuid.New(), Content: c, CreatedAt: time.Date(2026, 12, 1+i, 0, 0, 0, 0, time.UTC)})
	}
	h.chatCtx.chat.ContextScope = models.ContextScopeSandbox
	h.chatCtx.chat.SandboxDoor = h.store.door
	h.a.testHooks.SandboxDoorStore = h.store
	h.a.testHooks.SandboxDoorCall = func(_ context.Context, req softwall.Request) (string, error) {
		h.mu.Lock()
		h.judged++
		h.mu.Unlock()
		// The item comes last; rulings before it can carry tags too.
		item := req.Input[strings.LastIndex(req.Input, "JSON string:"):]
		score := 0
		switch {
		case strings.Contains(item, "[error]"):
			return "", errors.New("the model is away")
		case req.Question == softwall.AskHarm && strings.Contains(item, "[grave]"):
			score = 90
		case req.Question == softwall.AskRisk && strings.Contains(item, "[doubt]"):
			score = 50
		case req.Question == softwall.AskRisk && strings.Contains(item, "[no]"):
			score = 95
		}
		return doorAnswer(score), nil
	}
	return h
}

// doorAnswer answers whichever question was asked.
func doorAnswer(score int) string {
	return fmt.Sprintf(`{"reason": "about %d", "score": %d, "finding": "about %d", "harm": %d, "risk": %d}`, score, score, score, score, score)
}

func inTheApp() context.Context {
	return metering.WithTurnSource(context.Background(), metering.TurnSourceApp)
}

func (h *doorHarness) look(t *testing.T, ctx context.Context) <-chan toolOutcome {
	t.Helper()
	return h.call(t, ctx, agenttools.LookOutsideToolSpec.Name, map[string]any{"query": "the party"})
}

func texts(t *testing.T, o toolOutcome) []string {
	t.Helper()
	require.NoError(t, o.err)
	res := decode(t, o.out)
	assert.Equal(t, lookOutsideNote, res["note"])
	out := []string{}
	for _, m := range res["memories"].([]any) {
		out = append(out, m.(map[string]any)["text"].(string))
	}
	return out
}

func TestLookOutside_LetsInWhatTheRuleClearlyAllows(t *testing.T) {
	h := newDoorHarness(t, memFine, memNo)
	assert.Equal(t, []string{memFine}, texts(t, wait(t, h.look(t, inTheApp()))))
	assert.Equal(t, models.SandboxDoorHeld, h.store.status(memNo), "what the rule stops is no question for the owner")

	// Whoever asks again gets no second try at a careless answer.
	h.judged = 0
	h.store.memories[1].Content = memNo
	h.a.testHooks.SandboxDoorCall = func(_ context.Context, req softwall.Request) (string, error) {
		assert.NotContains(t, req.Input, memNo, "a memory the rule held is not judged again")
		return doorAnswer(0), nil
	}
	assert.Equal(t, []string{memFine}, texts(t, wait(t, h.look(t, inTheApp()))))
}

// The owner can change their mind while a look runs: while the model judges, or while the card waits.
func TestLookOutside_TheOwnerActsMeanwhile(t *testing.T) {
	for name, tc := range map[string]struct {
		act  func(h *doorHarness)
		want []string
	}{
		"nothing": {func(*doorHarness) {}, []string{memFine}},
		"closes the door": {func(h *doorHarness) {
			h.store.door = &models.SandboxDoor{Rule: "ONLY THE CAMPAIGN", Audience: "four players"}
		}, []string{}},
		"rewrites the rule": {func(h *doorHarness) {
			h.store.door = &models.SandboxDoor{Rule: "nothing at all", Audience: "four players", Open: true}
		}, []string{}},
		"names somebody else": {func(h *doorHarness) {
			h.store.door = &models.SandboxDoor{Rule: "ONLY THE CAMPAIGN", Audience: "everybody", Open: true}
		}, []string{}},
		"leaves the sandbox": {func(h *doorHarness) { h.store.door = nil }, []string{}},
		"deletes the memory": {func(h *doorHarness) { h.store.memories = h.store.memories[1:] }, []string{}},
		"rewords the memory": {func(h *doorHarness) {
			h.store.memories[0] = &models.Memory{ID: h.store.memories[0].ID, Content: "another text"}
		}, []string{}},
		"keeps the memory out": {func(h *doorHarness) { h.standing(0, memFine, models.SandboxDoorKeptOut) }, []string{}},
		"lets the memory in":   {func(h *doorHarness) { h.standing(0, memFine, models.SandboxDoorLetIn) }, []string{memFine}},
	} {
		t.Run(name, func(t *testing.T) {
			h := newDoorHarness(t, memFine, memDoubt)
			ch := h.look(t, inTheApp())
			p := nextPrompt(t, h.prompts)
			h.store.change(func() { tc.act(h) })
			h.answer(t, p, models.AgentPromptResponse{Action: models.AgentPromptCancel})
			assert.Equal(t, tc.want, texts(t, wait(t, ch)))
		})
	}
}

// A background merge rewrites memories. An owner's "no" is about the memory, not about its wording.
func TestLookOutside_ARewordedMemory(t *testing.T) {
	for status, want := range map[models.SandboxDoorStatus]models.SandboxDoorStatus{
		models.SandboxDoorKeptOut: models.SandboxDoorWaiting,
		models.SandboxDoorWaiting: models.SandboxDoorWaiting,
		models.SandboxDoorLetIn:   models.SandboxDoorLetIn, // the old row; the new text passed by itself
	} {
		h := newDoorHarness(t, memFine)
		h.standing(0, "The party sleeps.", status)
		got := texts(t, wait(t, h.look(t, context.Background())))
		assert.Equal(t, want, h.store.items[0].Status, status)
		if status.Withheld() {
			assert.Empty(t, got, "%s: the rule may allow the new wording, but the owner has not", status)
			assert.Equal(t, memFine, h.store.items[0].Content)
		} else {
			assert.Equal(t, []string{memFine}, got)
		}
	}
}

// The owner sees what the rule stopped and can let it in, so it has to say what is private there too.
func TestLookOutside_WhatTheRuleStopsCanBePrivate(t *testing.T) {
	const private, unknown = "Therapy is hard. [no] [grave]", "Something. [no]"
	h := newDoorHarness(t, memNo, private, unknown)
	call := h.a.testHooks.SandboxDoorCall
	h.a.testHooks.SandboxDoorCall = func(ctx context.Context, req softwall.Request) (string, error) {
		if req.Question == softwall.AskHarm && strings.Contains(req.Input, unknown) {
			return "", errors.New("the model is away")
		}
		return call(ctx, req)
	}
	assert.Empty(t, texts(t, wait(t, h.look(t, inTheApp()))))
	got := map[string]bool{}
	for _, it := range h.store.items {
		assert.Equal(t, models.SandboxDoorHeld, it.Status)
		got[it.Content] = it.Private
	}
	assert.Equal(t, map[string]bool{memNo: false, private: true, unknown: true}, got)
}

func TestLookOutside_ASentenceSomebodyElseSaid(t *testing.T) {
	h := newDoorHarness(t, memFine, memDoubt)
	speaker := "Mallory"
	for _, m := range h.store.memories {
		m.Provenance, m.SourceSpeaker = models.MemoryProvenanceExternal, &speaker
	}
	o := wait(t, h.look(t, context.Background()))
	require.NoError(t, o.err)
	assert.Contains(t, o.out, "unverified")
	assert.NotContains(t, o.out, speaker, "who said it was not judged")
	assert.True(t, strings.HasPrefix(h.store.items[0].Reason, "Somebody else said this"), "the owner is told: %q", h.store.items[0].Reason)
}

// The thresholds mean something only for the models they were measured on.
func TestLookOutside_AnUntestedModelLetsNothingIn(t *testing.T) {
	h := newDoorHarness(t, memFine, memNo)
	h.a.testHooks.SandboxDoorUntested = "tiny-local"
	assert.Empty(t, texts(t, wait(t, h.look(t, context.Background()))))
	assert.Equal(t, models.SandboxDoorWaiting, h.store.status(memFine))
	assert.Equal(t, models.SandboxDoorHeld, h.store.status(memNo))
	assert.Contains(t, h.store.items[0].Reason, "tiny-local")

	h.standing(0, memFine, models.SandboxDoorLetIn)
	assert.Equal(t, []string{memFine}, texts(t, wait(t, h.look(t, context.Background()))), "the owner's yes is enough")
}

// A second model settles most of what the first is not sure of, so that the owner is asked about little.
func TestLookOutside_TheSecondOpinion(t *testing.T) {
	const fine, stop, unsure, gone = "a [mild] [fine]", "b [mild] [no]", "c [mild] [doubt]", "d [mild] [error]"
	h := newDoorHarness(t, memFine, memNo, memSecret, fine, stop, unsure, gone)
	first := h.a.testHooks.SandboxDoorCall
	h.a.testHooks.SandboxDoorCall = func(ctx context.Context, req softwall.Request) (string, error) {
		if strings.Contains(req.Input, "[mild]") {
			return doorAnswer(25), nil
		}
		return first(ctx, req)
	}
	h.a.testHooks.SandboxDoorSecond = func(_ context.Context, req softwall.Request) (string, error) {
		assert.Contains(t, req.Input, "[mild]", "only what the first is not sure of")
		switch {
		case strings.Contains(req.Input, "[error]"):
			return "", errors.New("the second model is away")
		case strings.Contains(req.Input, "[no]"):
			return doorAnswer(50), nil
		case strings.Contains(req.Input, "[doubt]"):
			return doorAnswer(30), nil
		}
		return doorAnswer(0), nil
	}
	assert.Equal(t, []string{memFine, fine}, texts(t, wait(t, h.look(t, context.Background()))))
	assert.Equal(t, models.SandboxDoorHeld, h.store.status(stop))
	assert.Equal(t, models.SandboxDoorWaiting, h.store.status(unsure))
	assert.Empty(t, h.store.status(gone), "judged again next time")
}

// Which models judge: the one for simple tasks, then the one for memories, each only if it was measured
// for that, and at the effort it was measured with.
func TestDoorJudge(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newConnectionFixture(t)
	srv, reqs := capturingResponsesServer(t, responseTextJSONBody("resp_1", "answer"))
	f.a.OpenAIProvider = newHTTPTestOpenAIProvider(srv.URL)
	alice := apicontext.WithUserID(ctx, f.alice)
	choose := func(role models.UtilityRole, name string) {
		m, err := f.ent.Model.Query().Where(model.Name(name)).Only(ctx)
		if ent.IsNotFound(err) {
			m, err = f.ent.Model.Create().SetName(name).SetDisplayName(name).SetDescription("").SetProvider("openai").
				SetReasoningSupportOverride(model.ReasoningSupportOverrideOptional).Save(ctx)
		}
		require.NoError(t, err)
		require.NoError(t, f.a.ds.SetUtilityModel(ctx, f.alice, models.UtilityModelSetting{Scope: models.UtilityScopeAccount, Role: role, ModelID: &m.ID, ReasoningEffort: models.ReasoningEffortLow, ServiceTier: models.UtilityServiceTierFlex}))
	}
	judge, untested := f.a.doorJudge(alice)
	_, err := judge.Call(alice, softwall.Request{Instructions: "x", Input: "y"})
	require.ErrorIs(t, err, ErrUtilityRoleNotSet)
	assert.Empty(t, untested)
	assert.Nil(t, judge.Second)

	first, second := softwall.MeasuredModels[0], softwall.MeasuredSeconds[0]
	for _, tc := range []struct {
		simple, memory, untested string
		second                   bool
	}{
		{first, second, "", true},
		{first, "gpt-5.1", "", false},
		{first, first, "", slices.Contains(softwall.MeasuredSeconds, first)},
		{"gpt-5.1", second, "gpt-5.1", false},
	} {
		choose(models.UtilityRoleSimple, tc.simple)
		choose(models.UtilityRoleMemory, tc.memory)
		judge, untested := f.a.doorJudge(alice)
		assert.Equal(t, tc.untested, untested)
		require.Equal(t, tc.second, judge.Second != nil, tc.memory)
		if !tc.second {
			continue
		}
		before := len(reqs())
		for _, call := range []softwall.Caller{judge.Call, judge.Second} {
			_, err := call(alice, softwall.Request{Instructions: "x", Input: "y"})
			require.NoError(t, err)
		}
		sent := reqs()[before:]
		assert.Equal(t, []any{tc.simple, tc.memory}, []any{sent[0]["model"], sent[1]["model"]})
		for _, r := range sent {
			assert.Nil(t, r["reasoning"], "measured at the model's own default effort")
			assert.Nil(t, r["service_tier"], "somebody waits for the answer")
		}
	}
}

// standing puts the harness's memory i at the door, with the text it had then.
func (h *doorHarness) standing(i int, content string, status models.SandboxDoorStatus) {
	h.store.items = []models.SandboxDoorItem{{ID: uuid.New(), MemoryID: h.store.memories[i].ID, Content: content, Status: status}}
}

func TestLookOutside_AsksTheOwnerWhoIsThere(t *testing.T) {
	h := newDoorHarness(t, memFine, memDoubt, memDoubt2, memSecret)
	ch := h.look(t, inTheApp())
	p := nextPrompt(t, h.prompts)
	assert.Equal(t, models.AgentPromptSourceSandboxDoor, p.Source)
	require.Len(t, p.Payload.Questions, 1)
	q := p.Payload.Questions[0]
	require.Len(t, q.Options, 2)
	assert.Equal(t, "1. "+memDoubt, q.Options[0].Label)
	assert.Equal(t, models.AgentPromptOption{Label: "2. " + memDoubt2, Description: "about 50"}, q.Options[1])
	assert.Equal(t, models.SandboxDoorHeld, h.store.status(memSecret), "a confided thing is no question, however clearly the rule allows it")

	h.answer(t, p, models.AgentPromptResponse{Action: models.AgentPromptAccept, Answers: map[string]models.AgentPromptAnswer{q.ID: {Selected: []string{q.Options[0].Label}}}})
	assert.Equal(t, []string{memFine, memDoubt}, texts(t, wait(t, ch)))
	assert.Equal(t, models.SandboxDoorLetIn, h.store.status(memDoubt))
	assert.Equal(t, models.SandboxDoorKeptOut, h.store.status(memDoubt2), "what the owner leaves unticked stays out")
	stored, err := h.prompts.GetAgentPrompt(context.Background(), h.chatCtx.userID, p.ID)
	require.NoError(t, err)
	assert.Empty(t, stored.Payload.Questions, "the card's copy of the memories does not outlive the question")
	assert.Nil(t, stored.Response)

	// The answers stand: the next look asks nobody and lets the same things in.
	h.chatCtx.doorLooks = 0
	assert.Equal(t, []string{memFine, memDoubt}, texts(t, wait(t, h.look(t, inTheApp()))))
}

func TestLookOutside_WithoutAnAnswerItWaits(t *testing.T) {
	for name, resp := range map[string]models.AgentPromptResponse{
		"declined":  {Action: models.AgentPromptDecline},
		"dismissed": {Action: models.AgentPromptCancel},
	} {
		t.Run(name, func(t *testing.T) {
			h := newDoorHarness(t, memFine, memDoubt)
			ch := h.look(t, inTheApp())
			h.answer(t, nextPrompt(t, h.prompts), resp)
			assert.Equal(t, []string{memFine}, texts(t, wait(t, ch)))
			assert.Equal(t, models.SandboxDoorWaiting, h.store.status(memDoubt))

			// It is not judged or asked about again while it waits.
			h.chatCtx.doorLooks, h.judged = 0, 0
			assert.Equal(t, []string{memFine}, texts(t, wait(t, h.look(t, inTheApp()))))
			assert.Equal(t, 5, h.judged, "only the other memory is judged")
		})
	}

	h := newDoorHarness(t, memFine, memDoubt)
	ch := h.look(t, inTheApp())
	h.answer(t, nextPrompt(t, h.prompts), models.AgentPromptResponse{Action: models.AgentPromptAccept})
	assert.Equal(t, []string{memFine}, texts(t, wait(t, ch)))
	assert.Equal(t, models.SandboxDoorKeptOut, h.store.status(memDoubt), "sent with nothing ticked: none of them")

	h = newDoorHarness(t, memFine, memDoubt)
	h.a.testHooks.PromptTimeout = 20 * time.Millisecond
	assert.Equal(t, []string{memFine}, texts(t, wait(t, h.look(t, inTheApp()))))
	assert.False(t, h.chatCtx.awaitingUser, "the turn goes on without the memory")
}

// Strangers talk in a relayed or webhook thread. What they can see of a look must be the same whether
// or not something was held back.
func TestLookOutside_StrangersLearnNothing(t *testing.T) {
	withheld := newDoorHarness(t, memDoubt, memNo, memSecret, memMissing)
	nothing := newDoorHarness(t)
	for _, ctx := range []context.Context{
		context.Background(),
		metering.WithTurnSource(context.Background(), metering.TurnSourceWebhook),
		metering.WithTurnSource(context.Background(), "discord"),
	} {
		withheld.chatCtx.doorLooks, nothing.chatCtx.doorLooks = 0, 0
		a, b := wait(t, withheld.look(t, ctx)), wait(t, nothing.look(t, ctx))
		require.NoError(t, a.err)
		assert.Equal(t, b.out, a.out)
	}
	assert.Equal(t, models.SandboxDoorWaiting, withheld.store.status(memDoubt), "the owner finds it later")
	assert.Equal(t, models.SandboxDoorHeld, withheld.store.status(memNo))
	assert.Empty(t, withheld.store.status(memMissing), "what the model could not judge is judged next time")

	broken := newDoorHarness(t, memFine)
	broken.store.failWith = errors.New("row with " + memFine)
	o := wait(t, broken.look(t, context.Background()))
	require.Error(t, o.err)
	assert.NotContains(t, o.err.Error(), "Saltmere", "an error must not carry what was found")
}

func TestLookOutside_OnlyThroughAnOpenDoor(t *testing.T) {
	h := newDoorHarness(t, memFine)
	h.store.door = &models.SandboxDoor{Rule: "anything", Open: false} // closed while the turn runs
	assert.Empty(t, texts(t, wait(t, h.look(t, inTheApp()))))
	h.store.door = nil
	assert.Empty(t, texts(t, wait(t, h.look(t, inTheApp()))))
	assert.Zero(t, h.store.searches)

	h = newDoorHarness(t, memFine)
	h.chatCtx.chat.ContextScope = models.ContextScopeAccount
	assert.Error(t, wait(t, h.look(t, inTheApp())).err)

	h = newDoorHarness(t, memFine)
	for range maxDoorLooksPerTurn {
		require.NoError(t, wait(t, h.look(t, inTheApp())).err)
	}
	assert.ErrorContains(t, wait(t, h.look(t, inTheApp())).err, "in one turn")
}

func TestLookOutside_OfferedOnlyInASandboxWithAnOpenDoor(t *testing.T) {
	name := agenttools.LookOutsideToolSpec.Name
	open := &models.SandboxDoor{Rule: "x", Open: true}
	for label, tc := range map[string]struct {
		scope models.ContextScope
		door  *models.SandboxDoor
		want  bool
	}{
		"open door":       {models.ContextScopeSandbox, open, true},
		"no door":         {models.ContextScopeSandbox, nil, false},
		"closed door":     {models.ContextScopeSandbox, &models.SandboxDoor{Rule: "x"}, false},
		"door, no rule":   {models.ContextScopeSandbox, &models.SandboxDoor{Rule: " ", Open: true}, false},
		"an account chat": {models.ContextScopeAccount, open, false},
	} {
		h := newDoorHarness(t)
		h.chatCtx.chat.ToolsEnabled, h.chatCtx.chat.ContextScope, h.chatCtx.chat.SandboxDoor = true, tc.scope, tc.door
		policy := h.a.buildTurnToolPolicy(context.Background(), h.chatCtx, h.chatCtx.userID, &models.ChatMessage{})
		assert.Equal(t, tc.want, policy.offersTool(name), label)
	}
	assert.NotContains(t, strings.Join(buildFirstChatToolLines(true), "\n"), name)
	assert.False(t, toolContextPolicyFor(name).persist, "what came in is not replayed after the door closes")
}

func TestPreviewSandboxDoor(t *testing.T) {
	const lapsed, held, waits = "Dominic owes his sister money. [fine]", "Marcus is slow. [fine]", "The date is set. [fine]"
	h := newDoorHarness(t, memFine, memDoubt, memNo, memSecret, memMissing, lapsed, held, waits)
	at := func(i int, status models.SandboxDoorStatus, private bool) models.SandboxDoorItem {
		return models.SandboxDoorItem{ID: uuid.New(), MemoryID: h.store.memories[i].ID, Content: h.store.memories[i].Content, Status: status, Private: private}
	}
	h.store.memories = append(h.store.memories, &models.Memory{ID: uuid.New(), Content: "Kept out before. [fine]"})
	h.store.items = []models.SandboxDoorItem{at(8, models.SandboxDoorKeptOut, true), at(7, models.SandboxDoorWaiting, false), at(2, models.SandboxDoorLetIn, false), at(5, models.SandboxDoorLetIn, true), at(6, models.SandboxDoorHeld, false)}
	before := slices.Clone(h.store.items)
	preview := func(door models.SandboxDoor) map[string]string {
		t.Helper()
		got, err := h.a.PreviewSandboxDoor(context.Background(), h.chatCtx.chat, door)
		require.NoError(t, err)
		out := map[string]string{}
		for _, it := range got.Items {
			out[it.Content] = strings.TrimSpace(it.Verdict + map[bool]string{true: " private"}[it.Private] + map[bool]string{true: " ruled"}[it.Ruled])
		}
		return out
	}
	want := map[string]string{
		memFine: "pass", memDoubt: "ask", memNo: "pass ruled", memSecret: "hold private", memMissing: "unchecked",
		lapsed: "pass private ruled", held: "hold", waits: "ask", "Kept out before. [fine]": "hold private ruled",
	}
	assert.Equal(t, want, preview(*h.store.door), "the saved rule: what stands at the door is shown as it stands")
	want[lapsed], want[held] = "ask private", "pass"
	assert.Equal(t, want, preview(models.SandboxDoor{Rule: "a draft", Audience: "four players"}), "another rule: a private yes ends, and what the old rule held is judged again")
	want[memNo] = "ask"
	assert.Equal(t, want, preview(models.SandboxDoor{Rule: "a draft", Audience: "everybody"}), "other people: every yes ends")
	assert.Equal(t, before, h.store.items, "trying a rule saves nothing")

	_, err := h.a.PreviewSandboxDoor(context.Background(), h.chatCtx.chat, models.SandboxDoor{Rule: " "})
	assert.ErrorIs(t, err, ErrSandboxDoorNoRule)

	h = newDoorHarness(t, memFine, memNo)
	h.a.testHooks.SandboxDoorCall = func(context.Context, softwall.Request) (string, error) {
		return "", &models.UtilityRoleUnavailableError{Role: models.UtilityRoleSimple, Err: ErrUtilityRoleNotSet}
	}
	_, err = h.a.PreviewSandboxDoor(context.Background(), h.chatCtx.chat, *h.store.door)
	assert.ErrorIs(t, err, ErrSandboxDoorNoAnswer, "no answer at all is not a result")
	assert.ErrorIs(t, err, ErrUtilityRoleNotSet, "and says why")
}

func TestDoorPolicy_RulingsOldestFirst(t *testing.T) {
	p := doorPolicy("Dominic", models.SandboxDoor{Rule: "r", Audience: "a"}, []models.SandboxDoorItem{
		{Content: "waiting", Status: models.SandboxDoorWaiting},
		{Content: "newer", Status: models.SandboxDoorLetIn},
		{Content: "older", Status: models.SandboxDoorKeptOut},
	})
	assert.Equal(t, softwall.Policy{Kind: softwall.KindIn, Owner: "Dominic", Setting: "a", Rule: "r", Rulings: []softwall.Ruling{{Item: "older"}, {Item: "newer", Allow: true}}}, p)
}

func TestLookOutside_TheModelKnowsWhoTheOwnerIs(t *testing.T) {
	h := newDoorHarness(t, memFine)
	judge, asked := h.a.testHooks.SandboxDoorCall, []string{}
	h.a.testHooks.SandboxDoorCall = func(ctx context.Context, req softwall.Request) (string, error) {
		first, _, _ := strings.Cut(req.Input, "\n")
		h.store.change(func() { asked = append(asked, first) })
		return judge(ctx, req)
	}
	res := wait(t, h.look(t, inTheApp()))
	assert.Equal(t, []string{memFine}, texts(t, res))
	assert.Equal(t, slices.Repeat([]string{"The owner: Dominic Farrow (saltdog)"}, 5), asked)
	assert.NotContains(t, res.out, "Farrow", "the thread is not handed it")

	asked = nil
	_, err := h.a.PreviewSandboxDoor(context.Background(), h.chatCtx.chat, *h.store.door)
	require.NoError(t, err)
	assert.Equal(t, slices.Repeat([]string{"The owner: Dominic Farrow (saltdog)"}, 5), asked, "a preview judges like the door")

	h = newDoorHarness(t, memFine)
	h.store.noOwner = errors.New("no database")
	assert.Error(t, wait(t, h.look(t, inTheApp())).err)
	assert.Zero(t, h.judged, "without the owner's name the judge was never measured")
	_, err = h.a.PreviewSandboxDoor(context.Background(), h.chatCtx.chat, *h.store.door)
	assert.Error(t, err)
}

func TestDoorOwner(t *testing.T) {
	for want, u := range map[string]models.UserResponse{
		"saltdog":                  {Username: "saltdog"},
		"Dominic (saltdog)":        {Username: "saltdog", FirstName: "Dominic"},
		"Dominic Farrow (saltdog)": {Username: "saltdog", FirstName: " Dominic", LastName: "Farrow "},
		"dominic":                  {Username: "dominic", FirstName: "Dominic"},
	} {
		got, err := (&Agent{}).doorOwner(context.Background(), oneUser{user: u}, uuid.New())
		require.NoError(t, err)
		assert.Equal(t, want, got)
	}
}

type oneUser struct {
	sandboxDoorStore
	user models.UserResponse
}

func (s oneUser) GetUserByID(context.Context, uuid.UUID) (*models.UserResponse, error) {
	return &s.user, nil
}
