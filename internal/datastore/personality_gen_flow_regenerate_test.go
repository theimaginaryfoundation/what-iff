package datastore

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/personalitygenflow"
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

// Two accepts at once each made a personality. The flow keeps the first one's.
func TestAcceptFlow_OnlyOnce(t *testing.T) {
	ds := newGeneratedSchemaDatastore(t)
	ctx := context.Background()
	userID := createJobTestUser(t, ds)
	flow, err := ds.GetOrCreateActiveFlow(ctx, userID)
	require.NoError(t, err)
	first, err := ds.CreatePersonality(ctx, userID, models.Personality{Name: "Bo", SystemPrompt: "hi"})
	require.NoError(t, err)
	second, err := ds.CreatePersonality(ctx, userID, models.Personality{Name: "Bo", SystemPrompt: "hi"})
	require.NoError(t, err)

	_, err = ds.AcceptFlow(ctx, userID, flow.ID, first.ID)
	require.NoError(t, err)
	_, err = ds.AcceptFlow(ctx, userID, flow.ID, second.ID)
	require.ErrorIs(t, err, ErrFlowAlreadyAccepted)
	accepted, err := ds.GetFlow(ctx, userID, flow.ID)
	require.NoError(t, err)
	require.Equal(t, first.ID, *accepted.PersonalityID)
}

// The draft is accepted between SetFlowGenerated's look at it and its update.
func TestSetFlowGenerated_AcceptedMeanwhile(t *testing.T) {
	ds := newGeneratedSchemaDatastore(t)
	ctx := context.Background()
	userID := createJobTestUser(t, ds)
	flow, err := ds.GetOrCreateActiveFlow(ctx, userID)
	require.NoError(t, err)
	accepted := false
	ds.dbClient.PersonalityGenFlow.Use(func(next ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
			if !accepted {
				accepted = true
				client := m.(*ent.PersonalityGenFlowMutation).Client()
				if err := client.PersonalityGenFlow.UpdateOneID(flow.ID).SetStatus(personalitygenflow.StatusAccepted).Exec(ctx); err != nil {
					return nil, err
				}
			}
			return next.Mutate(ctx, m)
		})
	})
	_, err = ds.SetFlowGenerated(ctx, userID, flow.ID, "late", "", nil)
	require.True(t, accepted)
	require.ErrorIs(t, err, ErrFlowNotFound)
}
