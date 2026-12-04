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

func TestListSweepableExpressionCandidateJobs(t *testing.T) {
	ds, cleanup := newJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()
	userID := createJobTestUser(t, ds)
	old := time.Now().Add(-10 * 24 * time.Hour)
	cutoff := time.Now().Add(-7 * 24 * time.Hour)
	agent := `{"mode":"candidates","expressions":["happy"],"origin":"agent"}`

	want := createExpressionCandidateTestJob(t, ds, userID, uuid.NewString(), agent, models.JobStatusComplete, old)
	modal := createExpressionCandidateTestJob(t, ds, userID, uuid.NewString(), `{"mode":"candidates","expressions":["happy"],"origin":"modal"}`, models.JobStatusComplete, old.Add(time.Hour))
	// Not sweepable: recent, an untagged (pre-tagging) modal run, already swept, failed.
	createExpressionCandidateTestJob(t, ds, userID, uuid.NewString(), agent, models.JobStatusComplete, time.Now())
	createExpressionCandidateTestJob(t, ds, userID, uuid.NewString(), `{"mode":"candidates","expressions":["happy"]}`, models.JobStatusComplete, old)
	createExpressionCandidateTestJob(t, ds, userID, uuid.NewString(), `{"mode":"candidates","origin":"agent","swept_at":"2026-01-01T00:00:00Z"}`, models.JobStatusComplete, old)
	createExpressionCandidateTestJob(t, ds, userID, uuid.NewString(), agent, models.JobStatusFailed, old)

	jobs, err := ds.ListSweepableExpressionCandidateJobs(ctx, cutoff, 10)
	require.NoError(t, err)
	require.Len(t, jobs, 2)
	require.Equal(t, want, jobs[0].ID, "oldest first")
	require.Equal(t, modal, jobs[1].ID)
	require.Equal(t, userID, jobs[0].UserID)
}

func TestListChatExpressionCandidateJobs(t *testing.T) {
	ds, cleanup := newJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()
	userID := createJobTestUser(t, ds)
	other := createJobTestUser(t, ds)
	chatID := uuid.New()
	inChat := `{"mode":"candidates","origin":"agent","chat_id":"` + chatID.String() + `"}`

	older := createExpressionCandidateTestJob(t, ds, userID, uuid.NewString(), inChat, models.JobStatusComplete, time.Now())
	newer := createExpressionCandidateTestJob(t, ds, userID, uuid.NewString(), inChat, models.JobStatusProcessing, time.Now())
	// Not listed: another chat, the modal, another account.
	createExpressionCandidateTestJob(t, ds, userID, uuid.NewString(), `{"mode":"candidates","origin":"agent","chat_id":"`+uuid.NewString()+`"}`, models.JobStatusComplete, time.Now())
	createExpressionCandidateTestJob(t, ds, userID, uuid.NewString(), `{"mode":"candidates","origin":"modal","chat_id":"`+chatID.String()+`"}`, models.JobStatusComplete, time.Now())
	createExpressionCandidateTestJob(t, ds, other, uuid.NewString(), inChat, models.JobStatusComplete, time.Now())

	jobs, err := ds.ListChatExpressionCandidateJobs(ctx, userID, chatID, 10)
	require.NoError(t, err)
	got := []uuid.UUID{}
	for _, j := range jobs {
		got = append(got, j.ID)
	}
	require.ElementsMatch(t, []uuid.UUID{older, newer}, got)

	jobs, err = ds.ListChatExpressionCandidateJobs(ctx, userID, chatID, 1)
	require.NoError(t, err)
	require.Len(t, jobs, 1)
}
