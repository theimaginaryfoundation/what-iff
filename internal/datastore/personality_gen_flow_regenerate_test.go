package datastore

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

func TestSetFlowGenerated_ReplacesADraftButNotAnAcceptedOne(t *testing.T) {
	ds := newGeneratedSchemaDatastore(t)
	ctx := context.Background()
	userID := createJobTestUser(t, ds)
	flow, err := ds.GetOrCreateActiveFlow(ctx, userID)
	require.NoError(t, err)

	_, err = ds.SetFlowGenerated(ctx, userID, flow.ID, "first", "I am the first", []string{"Ada"})
	require.NoError(t, err)
	again, err := ds.SetFlowGenerated(ctx, userID, flow.ID, "second", "I am the second", []string{"Bo"})
	require.NoError(t, err, "a regenerate saves over the draft")
	require.Equal(t, "second", again.GeneratedPrompt)
	require.Equal(t, []string{"Bo"}, again.GeneratedNames)

	p, err := ds.CreatePersonality(ctx, userID, models.Personality{Name: "Bo", SystemPrompt: "second"})
	require.NoError(t, err)
	_, err = ds.AcceptFlow(ctx, userID, flow.ID, p.ID)
	require.NoError(t, err)
	_, err = ds.SetFlowGenerated(ctx, userID, flow.ID, "third", "", nil)
	require.ErrorIs(t, err, ErrFlowNotFound)
	accepted, err := ds.GetFlow(ctx, userID, flow.ID)
	require.NoError(t, err)
	require.Equal(t, "second", accepted.GeneratedPrompt)
	require.EqualValues(t, "accepted", accepted.Status)
}
