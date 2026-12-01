package datastore

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/ent/job"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

func createExpressionCandidateTestJob(t *testing.T, ds *Datastore, userID uuid.UUID, reference, progress string, status models.JobStatus, updatedAt time.Time) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	j, err := ds.CreateJob(ctx, userID, models.Job{JobType: expressionGridJobType, Reference: reference, Status: status, Progress: progress})
	require.NoError(t, err)
	_, err = ds.dbClient.Job.Update().Where(job.ID(j.ID)).SetUpdatedAt(updatedAt).Save(ctx)
	require.NoError(t, err)
	return j.ID
}

func TestFindExpressionCandidateJob(t *testing.T) {
	ds, cleanup := newJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()
	userID := createJobTestUser(t, ds)
	other := createJobTestUser(t, ds)
	pid, img := uuid.New(), uuid.New()
	progress := `{"mode":"candidates","expressions":["happy"],"candidates":[{"expression_key":"happy","image_id":"` + img.String() + `"}]}`

	want := createExpressionCandidateTestJob(t, ds, userID, pid.String(), progress, models.JobStatusComplete, time.Now())
	createExpressionCandidateTestJob(t, ds, other, pid.String(), progress, models.JobStatusComplete, time.Now())

	got, err := ds.FindExpressionCandidateJob(ctx, userID, pid, img)
	require.NoError(t, err)
	require.NotNil(t, got)
	require.Equal(t, want, got.ID)

	got, err = ds.FindExpressionCandidateJob(ctx, userID, uuid.New(), img)
	require.NoError(t, err)
	require.Nil(t, got, "another personality")

	got, err = ds.FindExpressionCandidateJob(ctx, userID, pid, uuid.New())
	require.NoError(t, err)
	require.Nil(t, got, "another image")
}

func TestListSweepableExpressionCandidateJobs(t *testing.T) {
	ds, cleanup := newJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()
	userID := createJobTestUser(t, ds)
	old := time.Now().Add(-10 * 24 * time.Hour)
	cutoff := time.Now().Add(-7 * 24 * time.Hour)
	agent := `{"mode":"candidates","expressions":["happy"],"origin":"agent"}`

	want := createExpressionCandidateTestJob(t, ds, userID, uuid.NewString(), agent, models.JobStatusComplete, old)
	// Not sweepable: recent, the modal's own run, already swept, failed.
	createExpressionCandidateTestJob(t, ds, userID, uuid.NewString(), agent, models.JobStatusComplete, time.Now())
	createExpressionCandidateTestJob(t, ds, userID, uuid.NewString(), `{"mode":"candidates","expressions":["happy"]}`, models.JobStatusComplete, old)
	createExpressionCandidateTestJob(t, ds, userID, uuid.NewString(), `{"mode":"candidates","origin":"agent","swept_at":"2026-01-01T00:00:00Z"}`, models.JobStatusComplete, old)
	createExpressionCandidateTestJob(t, ds, userID, uuid.NewString(), agent, models.JobStatusFailed, old)

	jobs, err := ds.ListSweepableExpressionCandidateJobs(ctx, cutoff, 10)
	require.NoError(t, err)
	require.Len(t, jobs, 1)
	require.Equal(t, want, jobs[0].ID)
	require.Equal(t, userID, jobs[0].UserID)
}
