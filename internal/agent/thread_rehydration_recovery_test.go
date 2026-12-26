package agent

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/job"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// processingRehydration puts chatID mid-summary, with a job last written jobAge ago.
func processingRehydration(t *testing.T, a *Agent, client *ent.Client, userID, chatID uuid.UUID, jobAge time.Duration) *models.Job {
	t.Helper()
	ctx := context.Background()
	require.NoError(t, client.Chat.UpdateOneID(chatID).SetSource("openai").
		SetRehydrationState(models.RehydrationStateProcessing).Exec(ctx))
	j, err := a.ds.CreateJob(ctx, userID, models.Job{JobType: JobTypeThreadRehydration, Reference: chatID.String(), Status: models.JobStatusProcessing})
	require.NoError(t, err)
	require.NoError(t, client.Job.UpdateOneID(j.ID).SetUpdatedAt(time.Now().Add(-jobAge)).Exec(ctx))
	return j
}

// A turn into a thread whose summary run died with its process starts the summary again, instead of
// waiting for a run that will never end.
func TestWaitForThreadRehydration_TakesOverARunWhoseWorkerDied(t *testing.T) {
	a, ds, client, userID, chat := newSkillsAgentFixture(t)
	a.mockLLM = true
	dead := processingRehydration(t, a, client, userID, chat.ID, time.Hour)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	a.WaitForThreadRehydration(ctx, userID, chat.ID)

	state, err := ds.GetChatRehydrationState(context.Background(), userID, chat.ID)
	require.NoError(t, err)
	require.Equal(t, models.RehydrationStateReady, state)
	require.Equal(t, job.StatusFailed, client.Job.GetX(context.Background(), dead.ID).Status)
	require.Eventually(t, func() bool { return len(a.rehydrations.snapshot()) == 0 }, 5*time.Second, 10*time.Millisecond)
}

// A worker that died just before the turn is not known to be dead yet. The turn notices during its wait.
func TestWaitForThreadRehydration_TakesOverARunFoundDeadWhileWaiting(t *testing.T) {
	a, ds, client, userID, chat := newSkillsAgentFixture(t)
	a.mockLLM = true
	dead := processingRehydration(t, a, client, userID, chat.ID, rehydrationStaleAfter-1500*time.Millisecond)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	a.WaitForThreadRehydration(ctx, userID, chat.ID)

	state, err := ds.GetChatRehydrationState(context.Background(), userID, chat.ID)
	require.NoError(t, err)
	require.Equal(t, models.RehydrationStateReady, state)
	require.Equal(t, job.StatusFailed, client.Job.GetX(context.Background(), dead.ID).Status)
	require.Eventually(t, func() bool { return len(a.rehydrations.snapshot()) == 0 }, 5*time.Second, 10*time.Millisecond)
}

func TestInterruptInFlightRehydrations_ReleasesThisProcesssRuns(t *testing.T) {
	a, ds, client, userID, chat := newSkillsAgentFixture(t)
	ctx := context.Background()
	running := processingRehydration(t, a, client, userID, chat.ID, 0)
	stop := a.trackRehydration(ctx, running, chat.ID)
	defer stop()

	a.InterruptInFlightRehydrations(ctx)

	info, err := ds.GetChatRehydrationInfo(ctx, userID, chat.ID)
	require.NoError(t, err)
	require.True(t, info.NeedsRehydration(), "the thread's next use starts the summary again")
	require.Equal(t, job.StatusFailed, client.Job.GetX(ctx, running.ID).Status)
}
