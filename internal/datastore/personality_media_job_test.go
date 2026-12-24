package datastore

import (
	"context"
	"errors"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/job"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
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

func TestCreatePersonalityMediaJob_OneAtATimePerUser(t *testing.T) {
	ds := newGeneratedSchemaDatastore(t)
	ctx := context.Background()
	userID, other := createJobTestUser(t, ds), createJobTestUser(t, ds)
	grid := models.Job{JobType: "expression_grid", Reference: uuid.NewString(), Status: models.JobStatusPending, Progress: `{"mode":"candidates"}`}

	first, active, err := ds.CreatePersonalityMediaJob(ctx, userID, grid)
	require.NoError(t, err)
	require.Nil(t, active)
	require.Equal(t, userID, first.UserID)
	require.Equal(t, grid.Progress, first.Progress)

	// Any type of personality job takes the same slot.
	portrait := models.Job{JobType: "personality_portrait", Reference: uuid.NewString(), Status: models.JobStatusPending}
	created, active, err := ds.CreatePersonalityMediaJob(ctx, userID, portrait)
	require.NoError(t, err)
	require.Nil(t, created)
	require.Equal(t, first.ID, active.ID)

	_, active, err = ds.CreatePersonalityMediaJob(ctx, other, portrait)
	require.NoError(t, err)
	require.Nil(t, active, "another user has their own slot")

	_, err = ds.UpdateJobStatus(ctx, userID, first.ID, models.JobStatusComplete, "")
	require.NoError(t, err)
	_, active, err = ds.CreatePersonalityMediaJob(ctx, userID, portrait)
	require.NoError(t, err)
	require.Nil(t, active, "a finished job frees the slot")
}

// SQLite, which the other tests run on, has no such lock.
func TestCreatePersonalityMediaJob_LocksTheUserBeforeTheCheckOnPostgres(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	client := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	t.Cleanup(func() { _ = client.Close() })
	ds, err := NewDatastore(client, db, zap.NewNop(), "12345678901234567890123456789012", nil)
	require.NoError(t, err)
	ds.dialectName.Store(dialect.Postgres)
	userID := uuid.New()

	mock.ExpectBegin()
	mock.ExpectExec(`SELECT pg_advisory_xact_lock\(hashtextextended\(\$1, 0\)\)`).
		WithArgs("personality_media_job:" + userID.String()).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(`SELECT .* FROM "jobs"`).WillReturnError(errors.New("db down"))
	mock.ExpectRollback()
	_, _, err = ds.CreatePersonalityMediaJob(context.Background(), userID, models.Job{JobType: "expression_grid"})
	require.ErrorContains(t, err, "db down")
	require.NoError(t, mock.ExpectationsWereMet())
}
