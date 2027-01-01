package datastore

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// An id sent twice names one row, so it must not read as a row the user does not have.
func TestMood_RepeatedLinkIDsCountOnce(t *testing.T) {
	ds := newGeneratedSchemaDatastore(t)
	ctx := context.Background()
	userID := createJobTestUser(t, ds)
	skill, err := ds.CreateRitual(ctx, userID, models.Ritual{Name: "Plan", Description: "d", Content: "c"})
	require.NoError(t, err)
	p, err := ds.CreatePersonality(ctx, userID, models.Personality{Name: "Ada", SystemPrompt: "s"})
	require.NoError(t, err)

	twice := []uuid.UUID{skill.ID, skill.ID}
	mood, err := ds.CreateMood(ctx, userID, models.CreateMoodRequest{Name: "Focus", RitualIDs: twice})
	require.NoError(t, err)
	require.Equal(t, []uuid.UUID{skill.ID}, mood.RitualIDs)
	mood, err = ds.UpdateMood(ctx, userID, mood.ID, models.UpdateMoodRequest{Name: "Focus", RitualIDs: &twice})
	require.NoError(t, err)
	require.Equal(t, []uuid.UUID{skill.ID}, mood.RitualIDs)

	require.NoError(t, ds.SetMoodPersonalities(ctx, userID, mood.ID, []uuid.UUID{p.ID, p.ID}))
	mood, err = ds.GetMood(ctx, userID, mood.ID)
	require.NoError(t, err)
	require.Equal(t, []uuid.UUID{p.ID}, mood.PersonalityIDs)

	_, err = ds.CreateMood(ctx, userID, models.CreateMoodRequest{Name: "Other", RitualIDs: []uuid.UUID{skill.ID, uuid.New()}})
	require.ErrorIs(t, err, ErrRitualNotFound)
}
