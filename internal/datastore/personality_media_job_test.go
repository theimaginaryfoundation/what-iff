package datastore

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/ent/job"
)

// newGeneratedSchemaDatastore is a Datastore over SQLite with every table of the generated schema.
func newGeneratedSchemaDatastore(t *testing.T) *Datastore {
	t.Helper()
	ds, cleanup := newTestDatastore(t, createGeneratedTestSchema)
	t.Cleanup(cleanup)
	return ds
}

// addPersonalityJob adds a processing job of the given type and reference whose last write was age ago.
func addPersonalityJob(t *testing.T, ds *Datastore, userID uuid.UUID, jobType, reference string, age time.Duration) uuid.UUID {
	t.Helper()
	at := time.Now().Add(-age)
	return ds.dbClient.Job.Create().
		SetOwnerID(userID).SetJobType(jobType).SetReference(reference).SetStatus(job.StatusProcessing).
		SetCreatedAt(at).SetUpdatedAt(at).
		SaveX(context.Background()).ID
}

// A server that stops mid-run leaves its job unfinished with nobody working on it. Such a job must
// not hold the user's one media slot, or no portrait, expression or generation could start again.
func TestFindActivePersonalityMediaJob_SkipsAbandonedJob(t *testing.T) {
	ds := newGeneratedSchemaDatastore(t)
	ctx := context.Background()
	userID := createJobTestUser(t, ds)

	addPersonalityJob(t, ds, userID, "expression_grid", uuid.NewString(), PersonalityMediaJobStaleAfter+time.Minute)
	got, err := ds.FindActivePersonalityMediaJob(ctx, userID)
	require.NoError(t, err)
	require.Nil(t, got)

	live := addPersonalityJob(t, ds, userID, "personality_portrait", uuid.NewString(), PersonalityMediaJobStaleAfter/2)
	got, err = ds.FindActivePersonalityMediaJob(ctx, userID)
	require.NoError(t, err)
	require.NotNil(t, got, "a job with a recent write still holds the slot")
	require.Equal(t, live, got.ID)
}

func TestFindActivePersonalityGenerationJob_SkipsAbandonedAndReturnsNewest(t *testing.T) {
	ds := newGeneratedSchemaDatastore(t)
	ctx := context.Background()
	userID := createJobTestUser(t, ds)
	flowID := uuid.New()

	addPersonalityJob(t, ds, userID, "personality_generation", flowID.String(), PersonalityMediaJobStaleAfter+time.Minute)
	got, err := ds.FindActivePersonalityGenerationJob(ctx, userID, flowID)
	require.NoError(t, err)
	require.Nil(t, got)

	addPersonalityJob(t, ds, userID, "personality_generation", flowID.String(), time.Minute)
	newest := addPersonalityJob(t, ds, userID, "personality_generation", flowID.String(), 0)
	got, err = ds.FindActivePersonalityGenerationJob(ctx, userID, flowID)
	require.NoError(t, err, "two running jobs are not an error")
	require.NotNil(t, got)
	require.Equal(t, newest, got.ID)
}

func TestResetFlow_IgnoresAbandonedGenerationJob(t *testing.T) {
	ds := newGeneratedSchemaDatastore(t)
	ctx := context.Background()
	userID := createJobTestUser(t, ds)
	flow, err := ds.GetOrCreateActiveFlow(ctx, userID)
	require.NoError(t, err)

	addPersonalityJob(t, ds, userID, "personality_generation", flow.ID.String(), 0)
	_, err = ds.ResetFlow(ctx, userID, flow.ID)
	require.ErrorIs(t, err, ErrFlowGenerationJobAlreadyActive)

	require.NoError(t, ds.dbClient.Job.Update().SetUpdatedAt(time.Now().Add(-PersonalityMediaJobStaleAfter-time.Minute)).Exec(ctx))
	fresh, err := ds.ResetFlow(ctx, userID, flow.ID)
	require.NoError(t, err)
	require.NotEqual(t, flow.ID, fresh.ID)
}
