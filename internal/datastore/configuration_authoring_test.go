package datastore

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

func TestAgentModePatchPreservesMeteredSettings(t *testing.T) {
	ds, cleanup := newMoodCatalogTestDatastore(t)
	defer cleanup()
	ctx := context.Background()
	owner := createMoodTestUser(t, ds)
	personality := createMoodTestPersonality(t, ds, owner)
	loop := models.AgentLoopStandard
	model := uuid.NewString()
	created, err := ds.CreateAgentMood(ctx, owner, personality, model, models.CreateMoodRequest{Name: "Planning", TurnSettingValues: models.TurnSettingValues{AgentLoop: &loop}})
	require.NoError(t, err)
	require.Equal(t, model, created.RecommendedModel)
	require.Equal(t, loop, *created.AgentLoop)
	require.Contains(t, created.PersonalityIDs, personality)

	// A person may change these settings manually. The agent patch must not overwrite them.
	newModel := uuid.NewString()
	newLoop := models.AgentLoopAdvanced
	_, err = ds.UpdateMood(ctx, owner, created.ID, models.UpdateMoodRequest{Name: "Planning", RecommendedModel: newModel, TurnSettingValues: models.TurnSettingValues{AgentLoop: &newLoop}})
	require.NoError(t, err)
	prompt := "Check assumptions before writing code."
	updated, err := ds.UpdateAgentMood(ctx, owner, created.ID, models.AgentModePatch{PromptSnippet: &prompt}, false)
	require.NoError(t, err)
	require.Equal(t, "Planning", updated.Name)
	require.Equal(t, prompt, updated.PromptSnippet)
	require.Equal(t, newModel, updated.RecommendedModel)
	require.Equal(t, newLoop, *updated.AgentLoop)
	require.Contains(t, updated.PersonalityIDs, personality)
	t.Run("rejects_other_user", func(t *testing.T) {
		other := createMoodTestUser(t, ds)
		_, err := ds.UpdateAgentMood(ctx, other, created.ID, models.AgentModePatch{PromptSnippet: &prompt}, false)
		require.ErrorIs(t, err, ErrMoodNotFound)
	})

	t.Run("manual_create_and_legacy_patch_preserve_auto", func(t *testing.T) {
		legacy, err := ds.CreateMood(ctx, owner, models.CreateMoodRequest{Name: "Legacy"})
		require.NoError(t, err)
		require.Empty(t, legacy.RecommendedModel)
		require.Nil(t, legacy.AgentLoop)
		require.Nil(t, legacy.ReasoningEffort)
		updated, err := ds.UpdateAgentMood(ctx, owner, legacy.ID, models.AgentModePatch{PromptSnippet: &prompt}, false)
		require.NoError(t, err)
		require.Empty(t, updated.RecommendedModel)
		require.Nil(t, updated.AgentLoop)
		require.Nil(t, updated.ReasoningEffort)
	})
}

func TestAgentModeSkillLimitBeforeStorage(t *testing.T) {
	// No datastore or transaction is initialized: validation must reject before
	// reaching either a query or a transaction start.
	ds := &Datastore{}
	ctx := context.Background()
	owner := uuid.New()
	ids := make([]uuid.UUID, models.MaxAgentModeSkillIDs+1)
	loop := models.AgentLoopStandard
	_, err := ds.CreateAgentMood(ctx, owner, uuid.Nil, uuid.NewString(), models.CreateMoodRequest{
		Name:              "Too many",
		RitualIDs:         ids,
		TurnSettingValues: models.TurnSettingValues{AgentLoop: &loop},
	})
	require.ErrorIs(t, err, ErrAgentModeSkillLimit)
	_, err = ds.UpdateAgentMood(ctx, owner, uuid.New(), models.AgentModePatch{RitualIDs: &ids}, false)
	require.ErrorIs(t, err, ErrAgentModeSkillLimit)
	require.ErrorIs(t, checkAgentModeSkills(ctx, nil, owner, ids, nil, false), ErrAgentModeSkillLimit)
	require.NoError(t, checkAgentModeSkillLimit(ids[:models.MaxAgentModeSkillIDs]))
}

func TestRollbackAgentConfigurationAcceptsNil(t *testing.T) {
	ds := &Datastore{}
	require.NotPanics(t, func() { ds.rollbackAgentConfiguration(nil) })
}

func TestAgentModePatchSetsAnApprovedModel(t *testing.T) {
	ds, cleanup := newMoodCatalogTestDatastore(t)
	defer cleanup()
	ctx := context.Background()
	owner := createMoodTestUser(t, ds)
	mood, err := ds.CreateMood(ctx, owner, models.CreateMoodRequest{Name: "Coding"})
	require.NoError(t, err)
	model := uuid.NewString()
	updated, err := ds.UpdateAgentMood(ctx, owner, mood.ID, models.AgentModePatch{RecommendedModel: &model}, true)
	require.NoError(t, err)
	require.Equal(t, model, updated.RecommendedModel)
	auto := ""
	updated, err = ds.UpdateAgentMood(ctx, owner, mood.ID, models.AgentModePatch{RecommendedModel: &auto}, true)
	require.NoError(t, err)
	require.Empty(t, updated.RecommendedModel)
}

func TestAgentModeConnectorSkillsNeedApproval(t *testing.T) {
	ds, cleanup := newTestDatastore(t, createMemoryImportTestSchema, createAccountBackupTestSchema, createFileAttachmentTestSchema, createMCPServerTestSchema)
	defer cleanup()
	ctx := context.Background()
	owner := createMoodTestUser(t, ds)
	server, err := ds.CreateMCPServer(ctx, owner, baseMCPServerModel())
	require.NoError(t, err)
	servers := []uuid.UUID{server.ID}
	skill, err := ds.CreateRitual(ctx, owner, models.Ritual{Slug: "slack-post", Name: "Slack post", Description: "Posting in Slack.", Content: "Be brief.", MCPServerIDs: &servers})
	require.NoError(t, err)
	mood, err := ds.CreateMood(ctx, owner, models.CreateMoodRequest{Name: "Work"})
	require.NoError(t, err)
	ids := []uuid.UUID{skill.ID}

	// Creation is already approval-gated and can attach the owned connector skill.
	personality := createMoodTestPersonality(t, ds, owner)
	created, err := ds.CreateAgentMood(ctx, owner, personality, "", models.CreateMoodRequest{Name: "Approved work", RitualIDs: ids, TurnSettingValues: standardLoopSettings()})
	require.NoError(t, err)
	require.Equal(t, ids, created.RitualIDs)

	_, err = ds.UpdateAgentMood(ctx, owner, mood.ID, models.AgentModePatch{RitualIDs: &ids}, false)
	require.ErrorIs(t, err, ErrAgentModeSkillNeedsManualAttachment)
	unchanged, err := ds.GetMood(ctx, owner, mood.ID)
	require.NoError(t, err)
	require.Empty(t, unchanged.RitualIDs)

	updated, err := ds.UpdateAgentMood(ctx, owner, mood.ID, models.AgentModePatch{RitualIDs: &ids}, true)
	require.NoError(t, err)
	require.Equal(t, ids, updated.RitualIDs)
	// Once attached, an unapproved write that keeps it is fine.
	_, err = ds.UpdateAgentMood(ctx, owner, mood.ID, models.AgentModePatch{RitualIDs: &ids}, false)
	require.NoError(t, err)
}

func TestAgentModeTextCompareAndSwap(t *testing.T) {
	ds, cleanup := newMoodCatalogTestDatastore(t)
	defer cleanup()
	ctx := context.Background()
	owner := createMoodTestUser(t, ds)
	created, err := ds.CreateMood(ctx, owner, models.CreateMoodRequest{Name: "Cooking", PromptSnippet: "Original"})
	require.NoError(t, err)
	old, first, second := "Original", "Original\nFirst", "Original\nSecond"
	_, err = ds.UpdateAgentMood(ctx, owner, created.ID, models.AgentModePatch{PromptSnippet: &first, ExpectedPromptSnippet: &old}, false)
	require.NoError(t, err)
	_, err = ds.UpdateAgentMood(ctx, owner, created.ID, models.AgentModePatch{PromptSnippet: &second, ExpectedPromptSnippet: &old}, false)
	require.ErrorIs(t, err, ErrAgentConfigurationConflict)
	got, err := ds.GetMood(ctx, owner, created.ID)
	require.NoError(t, err)
	require.Equal(t, first, got.PromptSnippet)
}

// Every field an agent writes is guarded: a manual edit made after the change was planned is kept,
// and the agent's write is refused.
func TestAgentModeFieldsCompareAndSwap(t *testing.T) {
	ds, cleanup := newTestDatastore(t, createMemoryImportTestSchema, createAccountBackupTestSchema, createFileAttachmentTestSchema, createMCPServerTestSchema)
	defer cleanup()
	ctx := context.Background()
	owner := createMoodTestUser(t, ds)
	created, err := ds.CreateMood(ctx, owner, models.CreateMoodRequest{Name: "Cooking", Description: "Recipes"})
	require.NoError(t, err)
	server, err := ds.CreateMCPServer(ctx, owner, baseMCPServerModel())
	require.NoError(t, err)
	servers := []uuid.UUID{server.ID}
	// A connector-bearing skill: an agent write must never drop one the owner attached.
	skill, err := ds.CreateRitual(ctx, owner, models.Ritual{Slug: "grocery-order", Name: "Grocery order", Description: "Ordering groceries.", Content: "Use the shop.", MCPServerIDs: &servers})
	require.NoError(t, err)

	stale, renamed, planned := "Baking", "Kitchen", "Cooking"
	_, err = ds.UpdateAgentMood(ctx, owner, created.ID, models.AgentModePatch{Name: &renamed, ExpectedName: &stale}, false)
	require.ErrorIs(t, err, ErrAgentConfigurationConflict)
	_, err = ds.UpdateAgentMood(ctx, owner, created.ID, models.AgentModePatch{Name: &renamed, ExpectedName: &planned}, false)
	require.NoError(t, err)

	staleDescription, description := "Old", "Everything about cooking"
	_, err = ds.UpdateAgentMood(ctx, owner, created.ID, models.AgentModePatch{Description: &description, ExpectedDescription: &staleDescription}, false)
	require.ErrorIs(t, err, ErrAgentConfigurationConflict)

	// A mode made before recommended_model existed reads as Auto ("").
	auto, model := "", uuid.NewString()
	_, err = ds.UpdateAgentMood(ctx, owner, created.ID, models.AgentModePatch{RecommendedModel: &model, ExpectedRecommendedModel: &auto}, true)
	require.NoError(t, err)
	_, err = ds.UpdateAgentMood(ctx, owner, created.ID, models.AgentModePatch{RecommendedModel: &auto, ExpectedRecommendedModel: &auto}, true)
	require.ErrorIs(t, err, ErrAgentConfigurationConflict)

	// The skill list was planned while the mode had none; the owner attached the connector skill
	// since (an approved attach), and the stale plan would remove it.
	attached := []uuid.UUID{skill.ID}
	_, err = ds.UpdateAgentMood(ctx, owner, created.ID, models.AgentModePatch{RitualIDs: &attached}, true)
	require.NoError(t, err)
	none, plannedSkills := []uuid.UUID{}, []uuid.UUID{}
	_, err = ds.UpdateAgentMood(ctx, owner, created.ID, models.AgentModePatch{RitualIDs: &none, ExpectedRitualIDs: &plannedSkills}, false)
	require.ErrorIs(t, err, ErrAgentConfigurationConflict)

	got, err := ds.GetMood(ctx, owner, created.ID)
	require.NoError(t, err)
	require.Equal(t, renamed, got.Name)
	require.Equal(t, "Recipes", got.Description)
	require.Equal(t, model, got.RecommendedModel)
	require.Equal(t, attached, got.RitualIDs)
}

func TestAgentSkillFieldsCompareAndSwap(t *testing.T) {
	ds, cleanup := newTestDatastore(t, createMemoryImportTestSchema, createAccountBackupTestSchema, createFileAttachmentTestSchema, createMCPServerTestSchema)
	defer cleanup()
	ctx := context.Background()
	owner := createMoodTestUser(t, ds)
	skill, err := ds.CreateRitual(ctx, owner, models.Ritual{Slug: "meal-plan", Name: "Meal plan", Description: "Planning meals.", Content: "Plan a week."})
	require.NoError(t, err)
	stale, name, description := "Old name", "Weekly meals", "Planning a week of meals."
	_, err = ds.UpdateAgentSkill(ctx, owner, skill.ID, models.AgentSkillPatch{Name: &name, ExpectedName: &stale})
	require.ErrorIs(t, err, ErrAgentConfigurationConflict)
	_, err = ds.UpdateAgentSkill(ctx, owner, skill.ID, models.AgentSkillPatch{Description: &description, ExpectedDescription: &stale})
	require.ErrorIs(t, err, ErrAgentConfigurationConflict)
	got, err := ds.GetRitual(ctx, owner, skill.ID)
	require.NoError(t, err)
	require.Equal(t, "Meal plan", got.Name)
	require.Equal(t, "Planning meals.", got.Description)
}

func TestCreateAgentMoodAuthorizationErrors(t *testing.T) {
	ds, cleanup := newMoodCatalogTestDatastore(t)
	defer cleanup()
	ctx := context.Background()
	owner := createMoodTestUser(t, ds)
	other := createMoodTestUser(t, ds)
	personality := createMoodTestPersonality(t, ds, owner)
	foreign := createMoodTestPersonality(t, ds, other)
	_, err := ds.CreateAgentMood(ctx, owner, foreign, "", models.CreateMoodRequest{Name: "Foreign", TurnSettingValues: standardLoopSettings()})
	require.ErrorIs(t, err, ErrPersonalityNotFound)
	_, err = ds.CreateAgentMood(ctx, owner, personality, "", models.CreateMoodRequest{Name: "Missing skill", RitualIDs: []uuid.UUID{uuid.New()}, TurnSettingValues: standardLoopSettings()})
	require.ErrorIs(t, err, ErrRitualNotFound)
	moods, err := ds.GetMoodsForPersonality(ctx, owner, personality)
	require.NoError(t, err)
	require.Empty(t, moods)
}

// standardLoopSettings pins the Standard loop, which CreateAgentMood requires.
func standardLoopSettings() models.TurnSettingValues {
	loop := models.AgentLoopStandard
	return models.TurnSettingValues{AgentLoop: &loop}
}
