package scheduler

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/agent"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// Runs content moderation refuses (ADR 0x055), over the real datastore with a scripted agent.

var (
	errBlocked   = &models.ContentBlockedError{Stage: models.ModerationStageInput, Categories: []string{"some/category"}}
	errHeldBack  = &models.ContentBlockedError{Stage: models.ModerationStageInput, Suspended: true}
	errUnchecked = fmt.Errorf("%w: %w: dial tcp", agent.ErrPromptNotChecked, agent.ErrModerationUnavailable)
)

func (f *runLimitFixture) add(t *testing.T, job models.AgentJob) *models.AgentJob {
	t.Helper()
	chat := f.client.Chat.Create().SetName("thread").SetOwnerID(f.userID).SaveX(context.Background())
	job.Prompt, job.Timezone, job.Status, job.ChatID = "do it", "UTC", models.AgentJobStatusActive, &chat.ID
	created, err := f.ds.CreateAgentJob(context.Background(), f.userID, job)
	require.NoError(t, err)
	return created
}

func (f *runLimitFixture) oneOff(t *testing.T, runAt time.Time) *models.AgentJob {
	return f.add(t, models.AgentJob{ScheduleInput: "once", ScheduleType: models.AgentJobScheduleTypeAt, RunAt: &runAt, NextRunAt: &runAt})
}

func (f *runLimitFixture) lastOfSeries(t *testing.T) *models.AgentJob {
	interval, runs, next := 60, 1, time.Now().UTC().Add(-time.Second)
	return f.add(t, models.AgentJob{ScheduleInput: "one more time", ScheduleType: models.AgentJobScheduleTypeRepeat, RepeatIntervalMinutes: &interval, RepeatMaxRuns: &runs, NextRunAt: &next})
}

func (f *runLimitFixture) stored(t *testing.T, job *models.AgentJob) *models.AgentJob {
	t.Helper()
	got, err := f.ds.GetAgentJob(context.Background(), f.userID, job.ID)
	require.NoError(t, err)
	return got
}

func (f *runLimitFixture) thread(t *testing.T, job *models.AgentJob) []string {
	t.Helper()
	page, err := f.ds.ListChatMessages(context.Background(), f.userID, *job.ChatID, 1, 20, models.ChatMessageFilters{})
	require.NoError(t, err)
	var out []string
	for _, msg := range page.Results {
		out = append(out, msg.(*models.ChatMessage).Message)
	}
	return out
}

// A blocked run fails and says why in words its owner can act on. A repeating job stays on, and its
// thread is told once, not on every run.
func TestModeration_BlockedRun(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		says string
	}{
		"blocked prompt":    {errBlocked, "Change the prompt"},
		"account held back": {fmt.Errorf("run: %w", errHeldBack), "holding this account back"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newRunLimitFixture(t)
			m, sched := f.manager(zap.NewNop())
			f.agent.run = func(int) error { return tc.err }
			job := f.job(t, hourly)

			m.executeAgentJob(context.Background(), f.userID, job.ID)
			m.executeAgentJob(context.Background(), f.userID, job.ID)

			got := f.stored(t, job)
			require.Equal(t, models.AgentJobStatusActive, got.Status)
			require.Contains(t, got.LastError, tc.says)
			require.NotNil(t, got.NextRunAt)
			require.Len(t, f.thread(t, job), 1)
			require.Contains(t, f.thread(t, job)[0], tc.says)
			require.NotContains(t, f.thread(t, job)[0], "some/category")
			require.Zero(t, sched.scheduleCalls, "a refusal is not tried again")
			require.Equal(t, 2, f.window(t).Count())

			// Someone who runs it by hand is told each time.
			m.executeAgentJobWithOptions(context.Background(), f.userID, job.ID, executionOptions{manual: true, allowPaused: true})
			require.Len(t, f.thread(t, job), 2)

			once := f.oneOff(t, time.Now().Add(-time.Second))
			m.executeAgentJob(context.Background(), f.userID, once.ID)
			require.Equal(t, models.AgentJobStatusFailed, f.stored(t, once).Status)
			require.Zero(t, sched.scheduleCalls)
		})
	}
}

// A prompt that could not be checked skips a repeating job's run: it stays on, and not even the last
// run of a series is used up.
func TestModeration_UncheckedRunLeavesRepeatingJobsOn(t *testing.T) {
	f := newRunLimitFixture(t)
	m, sched := f.manager(zap.NewNop())
	f.agent.run = func(int) error { return errUnchecked }

	for _, job := range []*models.AgentJob{f.job(t, hourly), f.lastOfSeries(t)} {
		m.executeAgentJob(context.Background(), f.userID, job.ID)
		m.executeAgentJob(context.Background(), f.userID, job.ID)

		got := f.stored(t, job)
		require.Equal(t, models.AgentJobStatusActive, got.Status, job.ScheduleType)
		require.Equal(t, uncheckedReason, got.LastError)
		require.Nil(t, got.LastRunAt, "not counted as a run")
		require.True(t, got.NextRunAt.After(time.Now()))
		require.Len(t, f.thread(t, job), 1, "told once")
	}
	require.Zero(t, sched.scheduleCalls)
	require.Zero(t, f.window(t).Count(), "the runs gave their slots back")
}

// A one-off job is tried again twice, and fails only if moderation is still down by then.
func TestModeration_UncheckedOneOffIsTriedAgain(t *testing.T) {
	f := newRunLimitFixture(t)
	m, sched := f.manager(zap.NewNop())
	f.agent.run = func(int) error { return errUnchecked }
	job := f.oneOff(t, time.Now().Add(-time.Second))

	for try := range schedulerLongRecurrenceRetryLimit {
		m.executeAgentJobWithOptions(context.Background(), f.userID, job.ID, executionOptions{deferredRetryCount: try})
		require.Equal(t, try+1, sched.scheduleCalls)
		require.Equal(t, models.AgentJobStatusActive, f.stored(t, job).Status)
		require.Empty(t, f.thread(t, job))
	}
	m.executeAgentJobWithOptions(context.Background(), f.userID, job.ID, executionOptions{deferredRetryCount: schedulerLongRecurrenceRetryLimit})
	require.Equal(t, schedulerLongRecurrenceRetryLimit, sched.scheduleCalls)
	got := f.stored(t, job)
	require.Equal(t, models.AgentJobStatusFailed, got.Status)
	require.NotContains(t, got.LastError, "dial tcp")
	require.Len(t, f.thread(t, job), 1)
	require.Contains(t, f.thread(t, job)[0], "Content moderation was unavailable")

	// An instance that is no longer the leader can't retry; the job stays active for the next one.
	sched.scheduleErr = errors.New("stopped")
	other := f.oneOff(t, time.Now().Add(-time.Second))
	m.executeAgentJob(context.Background(), f.userID, other.ID)
	require.Equal(t, models.AgentJobStatusActive, f.stored(t, other).Status)
}

// Run now on a one-off job that could not be checked leaves the job for its own time.
func TestModeration_UncheckedRunNowLeavesTheJob(t *testing.T) {
	f := newRunLimitFixture(t)
	m, sched := f.manager(zap.NewNop())
	f.agent.run = func(int) error { return errUnchecked }
	tomorrow := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Second)
	job := f.oneOff(t, tomorrow)

	require.NoError(t, m.RunAgentJobNow(context.Background(), f.userID, job.ID))
	require.Eventually(t, func() bool { return f.stored(t, job).LastError != "" }, 10*time.Second, 20*time.Millisecond)

	got := f.stored(t, job)
	require.Equal(t, models.AgentJobStatusActive, got.Status)
	require.WithinDuration(t, tomorrow, *got.NextRunAt, time.Second)
	require.Zero(t, sched.scheduleCalls)
	require.Eventually(t, func() bool { return len(f.thread(t, job)) == 1 }, 10*time.Second, 20*time.Millisecond)
}

// A reply that could not be checked is a failed run: the model and its tools already ran, so it is
// neither tried again nor skipped.
func TestModeration_UncheckedReplyFailsTheRun(t *testing.T) {
	f := newRunLimitFixture(t)
	m, sched := f.manager(zap.NewNop())
	f.agent.run = func(int) error { return agent.ErrModerationUnavailable }
	job := f.oneOff(t, time.Now().Add(-time.Second))

	m.executeAgentJob(context.Background(), f.userID, job.ID)

	require.Zero(t, sched.scheduleCalls)
	require.Equal(t, models.AgentJobStatusFailed, f.stored(t, job).Status)
	require.Equal(t, 1, f.window(t).Count())
}

func TestRunFailureText(t *testing.T) {
	require.Equal(t, "provider down", runFailureText(errors.New("provider down")))
	require.Contains(t, runFailureText(&models.ContentBlockedError{Stage: models.ModerationStageOutput}), "reply")
}
