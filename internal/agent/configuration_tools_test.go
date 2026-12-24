package agent

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	agenttools "github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// memConfigurationStore is an in-memory configurationToolStore. Store methods lock
// mutable state. Tests inspect recorded slices only after the call finishes (or while
// it is blocked on an approval card) and set fault injection fields before starting a call.
// A harness is not shared between parallel test cases.
type memConfigurationStore struct {
	mu               sync.Mutex
	moods            map[uuid.UUID]*models.Mood
	byPersonality    map[uuid.UUID][]uuid.UUID
	skills           map[uuid.UUID]*models.Ritual
	moodWrites       []models.AgentModePatch
	connectorAllowed []bool
	createdMoods     []models.CreateMoodRequest
	createdModels    []string
	skillWrites      []models.AgentSkillPatch
	audits           []configurationAudit
	unusableModels   map[uuid.UUID]bool
	// listSkillsErr, when set, fails ListRitualsInChatScope (a storage failure).
	listSkillsErr error
}

type configurationAudit struct {
	tool     string
	id       uuid.UUID
	promptID uuid.UUID
	fields   []string
}

func newMemConfigurationStore() *memConfigurationStore {
	return &memConfigurationStore{
		moods:          map[uuid.UUID]*models.Mood{},
		byPersonality:  map[uuid.UUID][]uuid.UUID{},
		skills:         map[uuid.UUID]*models.Ritual{},
		unusableModels: map[uuid.UUID]bool{},
	}
}

func cloneMood(m *models.Mood) *models.Mood {
	c := *m
	c.RitualIDs = slices.Clone(m.RitualIDs)
	return &c
}

func (s *memConfigurationStore) addMood(personalityID uuid.UUID, m models.Mood) *models.Mood {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.addMoodLocked(personalityID, m)
}

// addMoodLocked requires s.mu to be held.
func (s *memConfigurationStore) addMoodLocked(personalityID uuid.UUID, m models.Mood) *models.Mood {
	m.ID = uuid.New()
	s.moods[m.ID] = &m
	s.byPersonality[personalityID] = append(s.byPersonality[personalityID], m.ID)
	return cloneMood(&m)
}

func (s *memConfigurationStore) addSkill(r models.Ritual) *models.Ritual {
	s.mu.Lock()
	defer s.mu.Unlock()
	r.ID = uuid.New()
	s.skills[r.ID] = &r
	c := r
	return &c
}

func (s *memConfigurationStore) mood(id uuid.UUID) *models.Mood {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneMood(s.moods[id])
}

func (s *memConfigurationStore) GetMood(_ context.Context, _, id uuid.UUID) (*models.Mood, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.moods[id]
	if !ok {
		return nil, datastore.ErrMoodNotFound
	}
	return cloneMood(m), nil
}

func (s *memConfigurationStore) GetMoodsForPersonality(_ context.Context, _, personalityID uuid.UUID) ([]*models.Mood, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []*models.Mood
	for _, id := range s.byPersonality[personalityID] {
		out = append(out, cloneMood(s.moods[id]))
	}
	return out, nil
}

func (s *memConfigurationStore) CreateAgentMood(_ context.Context, _, personalityID uuid.UUID, model string, req models.CreateMoodRequest) (*models.Mood, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.createdMoods = append(s.createdMoods, req)
	s.createdModels = append(s.createdModels, model)
	return s.addMoodLocked(personalityID, models.Mood{Name: req.Name, Description: req.Description, PromptSnippet: req.PromptSnippet, RecommendedModel: model, RitualIDs: req.RitualIDs, TurnSettingValues: req.TurnSettingValues}), nil
}

func (s *memConfigurationStore) UpdateAgentMood(_ context.Context, _, id uuid.UUID, patch models.AgentModePatch, allowConnectorSkills bool) (*models.Mood, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.moods[id]
	if !ok {
		return nil, datastore.ErrMoodNotFound
	}
	if patch.ExpectedPromptSnippet != nil && m.PromptSnippet != *patch.ExpectedPromptSnippet {
		return nil, datastore.ErrAgentConfigurationConflict
	}
	s.moodWrites = append(s.moodWrites, patch)
	s.connectorAllowed = append(s.connectorAllowed, allowConnectorSkills)
	if patch.Name != nil {
		m.Name = *patch.Name
	}
	if patch.Description != nil {
		m.Description = *patch.Description
	}
	if patch.PromptSnippet != nil {
		m.PromptSnippet = *patch.PromptSnippet
	}
	if patch.RecommendedModel != nil {
		m.RecommendedModel = *patch.RecommendedModel
	}
	if patch.RitualIDs != nil {
		m.RitualIDs = slices.Clone(*patch.RitualIDs)
	}
	return cloneMood(m), nil
}

func (s *memConfigurationStore) GetRitual(_ context.Context, _, id uuid.UUID) (*models.Ritual, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.skills[id]
	if !ok {
		return nil, datastore.ErrRitualNotFound
	}
	c := *r
	return &c, nil
}

func (s *memConfigurationStore) GetRitualBySlug(_ context.Context, _ uuid.UUID, slug string) (*models.Ritual, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.skills {
		if r.Slug == slug {
			c := *r
			return &c, nil
		}
	}
	return nil, datastore.ErrRitualNotFound
}

func (s *memConfigurationStore) ListRitualsInChatScope(_ context.Context, _, personalityID uuid.UUID) ([]*models.Ritual, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listSkillsErr != nil {
		return nil, s.listSkillsErr
	}
	var out []*models.Ritual
	for _, r := range s.skills {
		if r.PersonalityID == uuid.Nil || r.PersonalityID == personalityID {
			c := *r
			out = append(out, &c)
		}
	}
	return out, nil
}

func (s *memConfigurationStore) RitualSlugTaken(_ context.Context, _ uuid.UUID, slug string, _ uuid.UUID) (bool, error) {
	_, err := s.GetRitualBySlug(context.Background(), uuid.Nil, slug)
	return err == nil, nil
}

func (s *memConfigurationStore) CreateRitual(_ context.Context, _ uuid.UUID, r models.Ritual) (*models.Ritual, error) {
	return s.addSkill(r), nil
}

func (s *memConfigurationStore) UpdateAgentSkill(_ context.Context, _, id uuid.UUID, patch models.AgentSkillPatch) (*models.Ritual, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.skills[id]
	if !ok {
		return nil, datastore.ErrRitualNotFound
	}
	if patch.ExpectedContent != nil && r.Content != *patch.ExpectedContent {
		return nil, datastore.ErrAgentConfigurationConflict
	}
	s.skillWrites = append(s.skillWrites, patch)
	if patch.Name != nil {
		r.Name = *patch.Name
	}
	if patch.Description != nil {
		r.Description = *patch.Description
	}
	if patch.Content != nil {
		r.Content = *patch.Content
	}
	c := *r
	return &c, nil
}

func (s *memConfigurationStore) CheckUserCanUseModel(_ context.Context, _, modelID uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.unusableModels[modelID] {
		return datastore.ErrExperimentalModelNotAllowed
	}
	return nil
}

func (s *memConfigurationStore) AuditAgentConfiguration(_ context.Context, _, _, id, promptID uuid.UUID, _, tool string, _ models.AgentConfigurationKind, fields []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.audits = append(s.audits, configurationAudit{tool: tool, id: id, promptID: promptID, fields: fields})
}

type configurationHarness struct {
	*approvalHarness
	store   *memConfigurationStore
	cooking *models.Mood
	lists   *models.Ritual
	slack   *models.Ritual
}

// newConfigurationHarness: the chat is in the "Cooking" mode, which has the shopping-list skill;
// a Slack skill (with a connector) is not attached.
func newConfigurationHarness(t *testing.T) *configurationHarness {
	t.Helper()
	h := newApprovalHarness(t, time.Minute)
	store := newMemConfigurationStore()
	h.a.testHooks.ConfigurationStore = store
	personality := h.chatCtx.chat.PersonalityID
	lists := store.addSkill(models.Ritual{Slug: "shopping-list", Name: "Shopping list", Description: "How we write shopping lists.", Content: "Group by aisle.", PersonalityID: personality})
	connectors := []uuid.UUID{uuid.New()}
	slack := store.addSkill(models.Ritual{Slug: "slack-post", Name: "Slack post", Description: "Posting in Slack.", Content: "Be brief.", MCPServerIDs: &connectors})
	cooking := store.addMood(personality, models.Mood{Name: "Cooking", Description: "Food and meal planning.", PromptSnippet: "Gluten-free household.", RitualIDs: []uuid.UUID{lists.ID}})
	h.chatCtx.activeMood = cooking
	return &configurationHarness{approvalHarness: h, store: store, cooking: cooking, lists: lists, slack: slack}
}

func noPrompt(t *testing.T, h *configurationHarness) {
	t.Helper()
	select {
	case <-h.prompts.created:
		t.Fatal("an add must not show an approval card")
	default:
	}
}

func TestConfigurationTools_AreLoadableApprovalTools(t *testing.T) {
	for _, spec := range []agenttools.FunctionToolSpec{agenttools.CreateModeToolSpec, agenttools.UpdateModeToolSpec, agenttools.CreateSkillToolSpec, agenttools.UpdateSkillToolSpec} {
		assert.True(t, agenttools.ToolRequiresApproval(spec.Name), spec.Name)
		assert.Contains(t, agenttools.LoadableFunctionToolNames(), spec.Name)
		assert.Contains(t, (&Agent{}).builtinApprovalGatedTools(nil), spec.Name, "runs through the gate")
		assert.False(t, preApprovableWithoutHuman[spec.Name], "attended turns only, adds included")
	}
}

func TestUpdateMode_AppendToActiveModeAsksNobody(t *testing.T) {
	h := newConfigurationHarness(t)
	o := wait(t, h.call(t, context.Background(), agenttools.UpdateModeToolSpec.Name, map[string]any{
		"context_append": "Partner is pregnant: no raw fish or unpasteurised cheese.",
	}))
	require.NoError(t, o.err)
	noPrompt(t, h)
	res := decode(t, o.out)
	assert.Equal(t, "updated", res["status"])
	assert.Equal(t, true, res["saved"])
	assert.Equal(t, false, res["approval_required"])
	assert.NotContains(t, res, "approved", "nobody was asked, and false would read as a refusal")
	assert.Equal(t, "Gluten-free household.\nPartner is pregnant: no raw fish or unpasteurised cheese.", h.store.mood(h.cooking.ID).PromptSnippet)
	require.Len(t, h.store.audits, 1)
	assert.Equal(t, uuid.Nil, h.store.audits[0].promptID)
	assert.Equal(t, []string{"context"}, h.store.audits[0].fields)
	assert.Equal(t, []bool{false}, h.store.connectorAllowed, "an unapproved write may not bring connectors in")
}

// The limits are this tool's own: a mode written on the Modes page may be over them, and a call is
// only answerable for the fields it changes.
func TestUpdateMode_ChecksOnlyTheFieldsItChanges(t *testing.T) {
	h := newConfigurationHarness(t)
	long := strings.Repeat("d", maxModeDescriptionRunes+1)
	_, err := h.store.UpdateAgentMood(context.Background(), uuid.Nil, h.cooking.ID, models.AgentModePatch{Description: &long}, false)
	require.NoError(t, err)

	o := wait(t, h.call(t, context.Background(), agenttools.UpdateModeToolSpec.Name, map[string]any{"context_append": "Likes spicy food."}))
	require.NoError(t, o.err)
	assert.Contains(t, h.store.mood(h.cooking.ID).PromptSnippet, "Likes spicy food.")

	o = wait(t, h.call(t, context.Background(), agenttools.UpdateModeToolSpec.Name, map[string]any{"description": long + "d"}))
	require.ErrorContains(t, o.err, "description is at most")
	full := strings.Repeat("c", maxModeContextBytes)
	_, err = h.store.UpdateAgentMood(context.Background(), uuid.Nil, h.cooking.ID, models.AgentModePatch{PromptSnippet: &full}, false)
	require.NoError(t, err)
	o = wait(t, h.call(t, context.Background(), agenttools.UpdateModeToolSpec.Name, map[string]any{"context_append": "One more line."}))
	require.ErrorContains(t, o.err, "context is at most")
}

func TestUpdateMode_AppendLandsOnTheContextAsItIsNow(t *testing.T) {
	h := newConfigurationHarness(t)
	// The person edits the mode after the turn started; the add goes on their version.
	_, err := h.store.UpdateAgentMood(context.Background(), uuid.Nil, h.cooking.ID, models.AgentModePatch{PromptSnippet: ptr("Gluten-free and dairy-free household.")}, false)
	require.NoError(t, err)
	o := wait(t, h.call(t, context.Background(), agenttools.UpdateModeToolSpec.Name, map[string]any{"context_append": "Likes spicy food."}))
	require.NoError(t, o.err)
	assert.Equal(t, "Gluten-free and dairy-free household.\nLikes spicy food.", h.store.mood(h.cooking.ID).PromptSnippet)
}

func TestUpdateMode_AppendOfWhatIsThereChangesNothing(t *testing.T) {
	h := newConfigurationHarness(t)
	o := wait(t, h.call(t, context.Background(), agenttools.UpdateModeToolSpec.Name, map[string]any{"context_append": "Gluten-free household."}))
	require.Error(t, o.err)
	assert.Contains(t, o.err.Error(), "nothing would change")
	assert.Empty(t, h.store.moodWrites)
}

func TestUpdateMode_AttachingASkillAsksNobodyUnlessItBringsConnectors(t *testing.T) {
	h := newConfigurationHarness(t)
	plain := h.store.addSkill(models.Ritual{Slug: "meal-plan", Name: "Meal plan", Description: "Weekly meal plans.", Content: "Seven dinners."})
	o := wait(t, h.call(t, context.Background(), agenttools.UpdateModeToolSpec.Name, map[string]any{"add_skills": []string{"meal-plan"}}))
	require.NoError(t, o.err)
	noPrompt(t, h)
	assert.Equal(t, []uuid.UUID{h.lists.ID, plain.ID}, h.store.mood(h.cooking.ID).RitualIDs)

	ch := h.call(t, context.Background(), agenttools.UpdateModeToolSpec.Name, map[string]any{"add_skills": []string{"slack-post"}})
	p := nextPrompt(t, h.prompts)
	assert.Equal(t, "Change the mode “Cooking”", p.Payload.Title)
	require.Len(t, p.Payload.Changes, 1)
	assert.Equal(t, "Slack post (slack-post)", p.Payload.Changes[0].After)
	h.answer(t, p, models.AgentPromptResponse{Action: models.AgentPromptAccept})
	require.NoError(t, wait(t, ch).err)
	assert.Contains(t, h.store.mood(h.cooking.ID).RitualIDs, h.slack.ID)
	assert.Equal(t, []bool{false, true}, h.store.connectorAllowed)
	assert.Equal(t, p.ID, h.store.audits[1].promptID)
}

func TestUpdateMode_EditsNeedApprovalAndShowBeforeAndAfter(t *testing.T) {
	h := newConfigurationHarness(t)
	ch := h.call(t, context.Background(), agenttools.UpdateModeToolSpec.Name, map[string]any{
		"mode":          "cooking",
		"context_edits": []map[string]string{{"find": "Gluten-free household.", "replace": "Gluten-free household (coeliac: no cross-contamination)."}},
		"description":   "Food, recipes and meal planning.",
	})
	p := nextPrompt(t, h.prompts)
	assert.Empty(t, h.store.moodWrites, "nothing is written before the answer")
	require.Len(t, p.Payload.Changes, 2)
	assert.Equal(t, "description", p.Payload.Changes[0].Field)
	assert.Equal(t, "Food and meal planning.", *p.Payload.Changes[0].Before)
	assert.Equal(t, "context", p.Payload.Changes[1].Field)
	assert.Equal(t, "Gluten-free household.", *p.Payload.Changes[1].Before)
	assert.True(t, p.Payload.Changes[1].Long)

	h.answer(t, p, models.AgentPromptResponse{Action: models.AgentPromptDecline, Note: "keep it short"})
	res := decode(t, wait(t, ch).out)
	assert.Equal(t, "declined", res["status"])
	assert.Empty(t, h.store.moodWrites)
}

func TestUpdateMode_ApprovedEditIsRefusedWhenTheModeMovedOn(t *testing.T) {
	h := newConfigurationHarness(t)
	ch := h.call(t, context.Background(), agenttools.UpdateModeToolSpec.Name, map[string]any{
		"context_edits": []map[string]string{{"find": "Gluten-free", "replace": "Wheat-free"}},
	})
	p := nextPrompt(t, h.prompts)
	_, err := h.store.UpdateAgentMood(context.Background(), uuid.Nil, h.cooking.ID, models.AgentModePatch{PromptSnippet: ptr("Vegetarian household.")}, false)
	require.NoError(t, err)
	h.answer(t, p, models.AgentPromptResponse{Action: models.AgentPromptAccept})
	res := decode(t, wait(t, ch).out)
	assert.Equal(t, "conflict", res["status"])
	assert.Equal(t, "Vegetarian household.", h.store.mood(h.cooking.ID).PromptSnippet)
}

func TestUpdateMode_ModelChangeToAutoNeedsApproval(t *testing.T) {
	h := newConfigurationHarness(t)
	h.store.mu.Lock()
	h.store.moods[h.cooking.ID].RecommendedModel = uuid.NewString()
	h.store.mu.Unlock()
	ch := h.call(t, context.Background(), agenttools.UpdateModeToolSpec.Name, map[string]any{"model": "auto"})
	p := nextPrompt(t, h.prompts)
	require.Len(t, p.Payload.Changes, 1)
	assert.Equal(t, "Auto (the thread's model)", p.Payload.Changes[0].After)
	h.answer(t, p, models.AgentPromptResponse{Action: models.AgentPromptAccept})
	require.NoError(t, wait(t, ch).err)
	assert.Empty(t, h.store.mood(h.cooking.ID).RecommendedModel)
}

func TestUpdateMode_OutsideAModeNamesTheModes(t *testing.T) {
	h := newConfigurationHarness(t)
	h.chatCtx.activeMood = nil
	o := wait(t, h.call(t, context.Background(), agenttools.UpdateModeToolSpec.Name, map[string]any{"context_append": "x"}))
	require.Error(t, o.err)
	assert.Contains(t, o.err.Error(), `"Cooking"`)
}

func TestCreateMode_SavedOnlyOnceApproved(t *testing.T) {
	h := newConfigurationHarness(t)
	h.chatCtx.resolvedModelID = uuid.New()
	h.chatCtx.turnSettings.AgentLoop = models.AgentLoopAdvanced
	h.chatCtx.turnSettings.ReasoningEffort = "high"
	ch := h.call(t, context.Background(), agenttools.CreateModeToolSpec.Name, map[string]any{
		"name":        "System design",
		"description": "Designing software systems and architecture.",
		"context":     "Prefers boring technology.",
		"skills":      []string{"shopping-list"},
	})
	p := nextPrompt(t, h.prompts)
	assert.Empty(t, h.store.createdMoods)
	assert.Equal(t, "Create the mode “System design”", p.Payload.Title)
	fields := map[string]string{}
	for _, c := range p.Payload.Changes {
		fields[c.Field] = c.After
	}
	assert.Equal(t, "Advanced", fields["agent_loop"])
	assert.Equal(t, "high", fields["reasoning_effort"])
	assert.Equal(t, "Shopping list (shopping-list)", fields["skills"])

	h.answer(t, p, models.AgentPromptResponse{Action: models.AgentPromptAccept})
	res := decode(t, wait(t, ch).out)
	assert.Equal(t, "created", res["status"])
	require.Len(t, h.store.createdMoods, 1)
	assert.Equal(t, h.chatCtx.resolvedModelID.String(), h.store.createdModels[0], "the turn's model by default")
	assert.Equal(t, models.AgentLoopAdvanced, *h.store.createdMoods[0].AgentLoop)
	assert.Equal(t, []uuid.UUID{h.lists.ID}, h.store.createdMoods[0].RitualIDs)
	moods, _ := h.store.GetMoodsForPersonality(context.Background(), uuid.Nil, h.chatCtx.chat.PersonalityID)
	assert.Len(t, moods, 2, "attached to this personality")
	assert.Equal(t, p.ID, h.store.audits[0].promptID)
}

func TestCreateMode_RefusesADuplicateName(t *testing.T) {
	h := newConfigurationHarness(t)
	o := wait(t, h.call(t, context.Background(), agenttools.CreateModeToolSpec.Name, map[string]any{"name": "cooking", "description": "Food."}))
	require.Error(t, o.err)
	assert.Contains(t, o.err.Error(), "update_mode")
}

func TestCreateSkill_AttachesToTheCurrentModeOnceApproved(t *testing.T) {
	h := newConfigurationHarness(t)
	ch := h.call(t, context.Background(), agenttools.CreateSkillToolSpec.Name, map[string]any{
		"name":           "Meal prep",
		"description":    "Planning a week of meal prep.",
		"content":        "1. Pick five dinners.\n2. Shop on Sunday.",
		"attach_to_mode": "current",
	})
	p := nextPrompt(t, h.prompts)
	assert.Equal(t, "Save the skill “Meal prep”", p.Payload.Title)
	h.answer(t, p, models.AgentPromptResponse{Action: models.AgentPromptAccept})
	res := decode(t, wait(t, ch).out)
	assert.Equal(t, "meal-prep", res["slug"])
	assert.Equal(t, "Cooking", res["mode"])
	created, err := h.store.GetRitualBySlug(context.Background(), uuid.Nil, "meal-prep")
	require.NoError(t, err)
	assert.Equal(t, h.chatCtx.chat.PersonalityID, created.PersonalityID, "this personality's unless global")
	assert.Contains(t, h.store.mood(h.cooking.ID).RitualIDs, created.ID)
}

func TestCreateSkill_RefusesATakenSlug(t *testing.T) {
	h := newConfigurationHarness(t)
	o := wait(t, h.call(t, context.Background(), agenttools.CreateSkillToolSpec.Name, map[string]any{"name": "Shopping list", "description": "x", "content": "y"}))
	require.Error(t, o.err)
	assert.Contains(t, o.err.Error(), "update_skill")
}

func TestUpdateSkill_AppendAsksNobodyEditsAsk(t *testing.T) {
	h := newConfigurationHarness(t)
	o := wait(t, h.call(t, context.Background(), agenttools.UpdateSkillToolSpec.Name, map[string]any{"skill": "shopping-list", "content_append": "Put frozen food last."}))
	require.NoError(t, o.err)
	noPrompt(t, h)
	got, _ := h.store.GetRitual(context.Background(), uuid.Nil, h.lists.ID)
	assert.Equal(t, "Group by aisle.\n\nPut frozen food last.", got.Content)

	ch := h.call(t, context.Background(), agenttools.UpdateSkillToolSpec.Name, map[string]any{
		"skill":         "Shopping list",
		"content_edits": []map[string]string{{"find": "Group by aisle.", "replace": "Group by store section."}},
	})
	p := nextPrompt(t, h.prompts)
	require.Len(t, p.Payload.Changes, 1)
	assert.Equal(t, "Group by store section.\n\nPut frozen food last.", p.Payload.Changes[0].After)
	h.answer(t, p, models.AgentPromptResponse{Action: models.AgentPromptAccept})
	require.NoError(t, wait(t, ch).err)
	got, _ = h.store.GetRitual(context.Background(), uuid.Nil, h.lists.ID)
	assert.Equal(t, "Group by store section.\n\nPut frozen food last.", got.Content)
}

func TestUpdateSkill_FailedSkillListIsNotNoSuchSkill(t *testing.T) {
	h := newConfigurationHarness(t)
	h.store.listSkillsErr = errors.New("db hiccup")
	o := wait(t, h.call(t, context.Background(), agenttools.UpdateSkillToolSpec.Name, map[string]any{"skill": "Shopping list", "content_append": "x"}))
	require.Error(t, o.err)
	assert.Contains(t, o.err.Error(), "could not read")
	assert.NotContains(t, o.err.Error(), "no skill")
}

func TestUpdateSkill_MissedFindShowsTheInstructions(t *testing.T) {
	h := newConfigurationHarness(t)
	o := wait(t, h.call(t, context.Background(), agenttools.UpdateSkillToolSpec.Name, map[string]any{
		"skill": "shopping-list", "content_edits": []map[string]string{{"find": "Sort alphabetically", "replace": "x"}},
	}))
	require.Error(t, o.err)
	assert.True(t, errors.Is(o.err, agenttools.ErrPromptEditNoMatch))
	assert.Contains(t, o.err.Error(), "Group by aisle.")
}

func TestConfigurationTools_RefusedInASandbox(t *testing.T) {
	h := newConfigurationHarness(t)
	h.chatCtx.chat.ContextScope = models.ContextScopeSandbox
	o := wait(t, h.call(t, context.Background(), agenttools.UpdateModeToolSpec.Name, map[string]any{"context_append": "x"}))
	require.ErrorIs(t, o.err, errConfigurationSandboxed)
	assert.Empty(t, h.store.moodWrites)
}

func TestConfigurationTools_NobodyToAskMeansNoWrite(t *testing.T) {
	h := newConfigurationHarness(t)
	h.chatCtx.promptJob = nil
	o := wait(t, h.call(t, context.Background(), agenttools.UpdateModeToolSpec.Name, map[string]any{"context_append": "x"}))
	require.ErrorIs(t, o.err, errApprovalUnavailable)
	assert.Empty(t, h.store.moodWrites)
}

func TestModeBlock_AsksToKeepTheModeCurrent(t *testing.T) {
	empty := &models.Mood{Name: "Cooking"}
	assert.Empty(t, formatMoodContextBlock(empty, nil, moodContextOptions{}), "an empty mode adds nothing without the tools")
	block := formatMoodContextBlock(empty, nil, moodContextOptions{AuthoringAvailable: true})
	assert.Contains(t, block, "This mode has no context yet.")
	assert.Contains(t, block, modeUpkeepNote)
	full := formatMoodContextBlock(&models.Mood{Name: "Cooking", PromptSnippet: "Gluten-free."}, nil, moodContextOptions{AuthoringAvailable: true})
	assert.Less(t, strings.Index(full, "Gluten-free."), strings.Index(full, modeUpkeepNote), "the note follows the context")
	assert.NotContains(t, full, "no context yet")
}

func TestConfigurationDeveloperNote(t *testing.T) {
	offered := turnToolPolicy{toolsEnabled: true, disabledTools: map[string]bool{}}
	chat := &chatContext{chat: &models.Chat{}}
	note := configurationDeveloperNote(offered, chat)
	assert.Contains(t, note, "create_skill")
	assert.NotContains(t, note, "create_mode", "modes only come up in auto mode or inside a mode")

	chat.chat.IsAutoMood = true
	assert.Contains(t, configurationDeveloperNote(offered, chat), "create_mode")

	off := turnToolPolicy{toolsEnabled: true, disabledTools: map[string]bool{
		agenttools.CreateSkillToolSpec.Name: true, agenttools.CreateModeToolSpec.Name: true,
	}}
	assert.Empty(t, configurationDeveloperNote(off, chat))
}

func TestUpdateMode_RefusesDuplicateRenameAndOtherPersonality(t *testing.T) {
	h := newConfigurationHarness(t)
	h.store.addMood(h.chatCtx.chat.PersonalityID, models.Mood{Name: "Baking"})
	other := h.store.addMood(uuid.New(), models.Mood{Name: "Private mode"})
	o := wait(t, h.call(t, context.Background(), agenttools.UpdateModeToolSpec.Name, map[string]any{"name": "baking"}))
	require.ErrorContains(t, o.err, "already has a mode")
	o = wait(t, h.call(t, context.Background(), agenttools.UpdateModeToolSpec.Name, map[string]any{"mode": other.ID.String(), "context_append": "Not allowed"}))
	require.ErrorContains(t, o.err, "in this personality")
	assert.Empty(t, h.store.moodWrites)
}

func TestUpdateMode_RefusesCrossPersonalitySkill(t *testing.T) {
	h := newConfigurationHarness(t)
	h.store.addSkill(models.Ritual{Slug: "private-skill", Name: "Private skill", PersonalityID: uuid.New()})
	o := wait(t, h.call(t, context.Background(), agenttools.UpdateModeToolSpec.Name, map[string]any{"add_skills": []string{"private-skill"}}))
	require.ErrorContains(t, o.err, "another personality")
	assert.Empty(t, h.store.moodWrites)
}

func TestMemConfigurationStoreConcurrentCreates(t *testing.T) {
	store := newMemConfigurationStore()
	personalityID := uuid.New()
	const count = 16
	var wg sync.WaitGroup
	for i := 0; i < count; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = store.CreateAgentMood(context.Background(), uuid.Nil, personalityID, "model", models.CreateMoodRequest{Name: "Test"})
		}()
	}
	wg.Wait()
	moods, err := store.GetMoodsForPersonality(context.Background(), uuid.Nil, personalityID)
	require.NoError(t, err)
	require.Len(t, moods, count)
	require.Len(t, store.createdMoods, count)
	require.Len(t, store.createdModels, count)
}

func TestCreateSkill_AttachmentFailureDoesNotExposeErrorOrRetryCreate(t *testing.T) {
	h := newConfigurationHarness(t)
	ch := h.call(t, context.Background(), agenttools.CreateSkillToolSpec.Name, map[string]any{
		"name":           "Meal prep",
		"description":    "Planning meals.",
		"content":        "Pick five dinners.",
		"attach_to_mode": "current",
	})
	p := nextPrompt(t, h.prompts)
	h.store.mu.Lock()
	delete(h.store.moods, h.cooking.ID)
	delete(h.store.byPersonality, h.chatCtx.chat.PersonalityID)
	h.store.mu.Unlock()
	h.answer(t, p, models.AgentPromptResponse{Action: models.AgentPromptAccept})
	o := wait(t, ch)
	require.NoError(t, o.err)
	res := decode(t, o.out)
	assert.Equal(t, "created", res["status"])
	assert.Equal(t, "unconfirmed", res["attachment_status"])
	assert.Contains(t, res["instruction"], "Do not create the skill again")
	assert.NotContains(t, res["instruction"], "mode not found")
	_, err := h.store.GetRitualBySlug(context.Background(), uuid.Nil, "meal-prep")
	require.NoError(t, err)
}
