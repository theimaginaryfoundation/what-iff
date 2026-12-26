package scheduler

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/reugn/go-quartz/quartz"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// accessStore is the real datastore with a build's answer about every account.
type accessStore struct {
	*datastore.Datastore
	err error
}

func (s *accessStore) CheckAccountAccess(context.Context, uuid.UUID) error { return s.err }

// A run whose account is refused, or could not be checked, does nothing: no run in the log, no
// message, the job as it was. That holds when the scheduler finds out and when the agent does.
func TestExecuteAgentJob_AccountAccess(t *testing.T) {
	ctx := context.Background()
	f := newRunLimitFixture(t)
	store := &accessStore{Datastore: f.ds}
	m, _ := f.manager(zap.NewNop())
	m.ds = store
	cron := f.job(t, hourly)
	runAt := time.Now().Add(-time.Second)
	once, err := f.ds.CreateAgentJob(ctx, f.userID, models.AgentJob{
		Prompt: "once", ScheduleInput: "now", ScheduleType: models.AgentJobScheduleTypeAt, RunAt: &runAt,
		Timezone: "UTC", Status: models.AgentJobStatusActive, ChatID: cron.ChatID,
	})
	require.NoError(t, err)

	refused := &datastore.AccountRefusedError{Code: "account_paused", Message: "This account is paused."}
	checkFailed := fmt.Errorf("%w: db down", datastore.ErrAccountCheckFailed)
	for _, c := range []struct {
		name         string
		store, agent error
		reachesAgent bool
	}{
		{name: "refused", store: refused},
		{name: "check failed", store: checkFailed},
		{name: "refused by the agent", agent: refused, reachesAgent: true},
		{name: "check failed in the agent", agent: checkFailed, reachesAgent: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			store.err = c.store
			f.agent.run = func(int) error { return c.agent }
			before := f.agent.count()
			for _, job := range []*models.AgentJob{cron, once} {
				m.executeAgentJob(ctx, f.userID, job.ID)

				got, err := f.ds.GetAgentJob(ctx, f.userID, job.ID)
				require.NoError(t, err)
				require.Equal(t, models.AgentJobStatusActive, got.Status)
				require.Nil(t, got.LastRunAt)
				require.Empty(t, got.LastError)
			}
			if c.reachesAgent {
				require.Equal(t, before+2, f.agent.count())
			} else {
				require.Equal(t, before, f.agent.count(), "the agent is not asked")
			}
			require.Zero(t, f.window(t).Count(), "no run is logged")
			page, err := f.ds.ListChatMessages(ctx, f.userID, *cron.ChatID, 1, 10, models.ChatMessageFilters{})
			require.NoError(t, err)
			require.Empty(t, page.Results, "nothing is posted in the thread")
		})
	}

	// Allowed again, both jobs run. Any other error still counts as a failed run.
	store.err, f.agent.run = nil, nil
	m.executeAgentJob(ctx, f.userID, cron.ID)
	f.agent.run = func(int) error { return errors.New("boom") }
	m.executeAgentJob(ctx, f.userID, once.ID)
	require.Equal(t, 2, f.window(t).Count())
	got, err := f.ds.GetAgentJob(ctx, f.userID, once.ID)
	require.NoError(t, err)
	require.Equal(t, models.AgentJobStatusFailed, got.Status)
}

// flakyStore fails a run's first account check, and the release of its claim with it.
type flakyStore struct {
	*datastore.Datastore
	checks, releases atomic.Int32
}

func (s *flakyStore) CheckAccountAccess(context.Context, uuid.UUID) error {
	if s.checks.Add(1) == 1 {
		return fmt.Errorf("%w: db down", datastore.ErrAccountCheckFailed)
	}
	return nil
}

func (s *flakyStore) ReleaseAgentJobRun(ctx context.Context, userID, id, claimID uuid.UUID) error {
	if s.releases.Add(1) == 1 {
		return errors.New("db down")
	}
	return s.Datastore.ReleaseAgentJobRun(ctx, userID, id, claimID)
}

// A one-off job whose account could not be checked still runs, on a later reconcile, even when the
// skipped run could not release its claim on the job.
func TestReconcile_RunsAOneOffJobAfterAFailedAccountCheck(t *testing.T) {
	ctx := context.Background()
	f := newRunLimitFixture(t)
	store := &flakyStore{Datastore: f.ds}
	m, _ := f.manager(zap.NewNop())
	m.ds, m.now, m.runClaimLease = store, time.Now, time.Second
	m.misfires = make(chan quartz.ScheduledJob, schedulerMisfireBufferSize)
	sched, err := m.newQuartzScheduler()
	require.NoError(t, err)
	m.sched = sched
	sched.Start(ctx)
	t.Cleanup(sched.Stop)
	chat := f.client.Chat.Create().SetName("thread").SetOwnerID(f.userID).SaveX(ctx)
	runAt := time.Now()
	once, err := f.ds.CreateAgentJob(ctx, f.userID, models.AgentJob{
		Prompt: "once", ScheduleInput: "now", ScheduleType: models.AgentJobScheduleTypeAt, RunAt: &runAt,
		Timezone: "UTC", Status: models.AgentJobStatusActive, ChatID: &chat.ID,
	})
	require.NoError(t, err)

	require.Eventually(t, func() bool {
		m.reconcileOnce(ctx)
		got, err := f.ds.GetAgentJob(ctx, f.userID, once.ID)
		return err == nil && got.Status == models.AgentJobStatusComplete
	}, 10*time.Second, 50*time.Millisecond)
	require.Equal(t, 1, f.agent.count())
	require.Equal(t, int32(2), store.checks.Load())
}
