package agent

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// runPersonalityMediaJob's cheapest branch is the missing-user-in-context
// guard. It attempts to mark the job failed via the datastore before
// returning; no sqlmock expectations are configured, so that update also
// fails, exercising the "failed to mark failed" log path too. The function
// has no return value, so this test only asserts it does not panic and
// completes (i.e. both guard branches are reached without needing a real DB).
func TestRunPersonalityMediaJob_MissingUserInContextDoesNotPanic(t *testing.T) {
	t.Parallel()

	ds, _, cleanup := newTestDatastore(t)
	defer cleanup()

	a := newTestAgent(ds)
	job := &models.Job{ID: uuid.New(), UserID: uuid.New()}

	// context.Background() carries no user ID, so CopyUserToIDContext fails
	// immediately inside runPersonalityMediaJob, before work() is ever called.
	a.runPersonalityMediaJob(context.Background(), job, func(context.Context) (uuid.UUID, error) {
		t.Fatal("work must not run when the user is missing from context")
		return uuid.Nil, nil
	})
}

// The slot lookup takes a job without a recent write for abandoned, so a running one must keep
// writing, and must end some time so that a stuck provider call cannot hold the slot for good.
func TestRunPersonalityMediaJob_HeartbeatsAndIsBounded(t *testing.T) {
	every := personalityMediaJobHeartbeat
	personalityMediaJobHeartbeat = 5 * time.Millisecond
	t.Cleanup(func() { personalityMediaJobHeartbeat = every })

	ds, userID := newJobPhaseDatastore(t)
	ctx := context.WithValue(context.Background(), middleware.UserIDKey, userID)
	job, err := ds.CreateJob(ctx, userID, models.Job{JobType: JobTypeExpressionGrid, Reference: uuid.NewString(), Status: models.JobStatusPending})
	require.NoError(t, err)

	newTestAgent(ds).runPersonalityMediaJob(ctx, job, func(workCtx context.Context) (uuid.UUID, error) {
		_, bounded := workCtx.Deadline()
		require.True(t, bounded)
		started, err := ds.GetJob(ctx, userID, job.ID)
		require.NoError(t, err)
		require.Eventually(t, func() bool {
			now, err := ds.GetJob(ctx, userID, job.ID)
			return err == nil && now.UpdatedAt.After(started.UpdatedAt)
		}, 5*time.Second, 10*time.Millisecond, "the row is refreshed while the work runs")
		return uuid.New(), nil
	})

	done, err := ds.GetJob(ctx, userID, job.ID)
	require.NoError(t, err)
	require.Equal(t, models.JobStatusComplete, done.Status)
}
