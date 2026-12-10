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
	updated, err := ds.UpdateAgentMood(ctx, owner, created.ID, models.AgentModePatch{PromptSnippet: &prompt})
	require.NoError(t, err)
	require.Equal(t, "Planning", updated.Name)
	require.Equal(t, prompt, updated.PromptSnippet)
	require.Equal(t, newModel, updated.RecommendedModel)
	require.Equal(t, newLoop, *updated.AgentLoop)
	require.Contains(t, updated.PersonalityIDs, personality)
	t.Run("rejects_other_user", func(t *testing.T) {
		other := createMoodTestUser(t, ds)
		_, err := ds.UpdateAgentMood(ctx, other, created.ID, models.AgentModePatch{PromptSnippet: &prompt})
		require.ErrorIs(t, err, ErrMoodNotFound)
	})

	t.Run("manual_create_and_legacy_patch_preserve_auto", func(t *testing.T) {
		legacy, err := ds.CreateMood(ctx, owner, models.CreateMoodRequest{Name: "Legacy"})
		require.NoError(t, err)
		require.Empty(t, legacy.RecommendedModel)
		require.Nil(t, legacy.AgentLoop)
		require.Nil(t, legacy.ReasoningEffort)
		updated, err := ds.UpdateAgentMood(ctx, owner, legacy.ID, models.AgentModePatch{PromptSnippet: &prompt})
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
	_, err = ds.UpdateAgentMood(ctx, owner, uuid.New(), models.AgentModePatch{RitualIDs: &ids})
	require.ErrorIs(t, err, ErrAgentModeSkillLimit)
	require.ErrorIs(t, checkAgentModeSkills(ctx, nil, owner, ids, nil), ErrAgentModeSkillLimit)
	require.NoError(t, checkAgentModeSkillLimit(ids[:models.MaxAgentModeSkillIDs]))
}

func TestRollbackAgentConfigurationAcceptsNil(t *testing.T) {
	ds := &Datastore{}
	require.NotPanics(t, func() { ds.rollbackAgentConfiguration(nil) })
}
