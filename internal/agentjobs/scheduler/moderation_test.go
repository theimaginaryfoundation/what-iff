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

func (f *runLimitFixture) oneOffJob(t *testing.T, runAt time.Time) *models.AgentJob {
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

			once := f.oneOffJob(t, time.Now().Add(-time.Second))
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
	job := f.oneOffJob(t, time.Now().Add(-time.Second))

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
	other := f.oneOffJob(t, time.Now().Add(-time.Second))
	m.executeAgentJob(context.Background(), f.userID, other.ID)
	require.Equal(t, models.AgentJobStatusActive, f.stored(t, other).Status)
}

// Run now on a one-off job that could not be checked leaves the job for its own time.
func TestModeration_UncheckedRunNowLeavesTheJob(t *testing.T) {
	f := newRunLimitFixture(t)
	m, sched := f.manager(zap.NewNop())
	f.agent.run = func(int) error { return errUnchecked }
	tomorrow := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Second)
	job := f.oneOffJob(t, tomorrow)

	require.NoError(t, m.RunAgentJobNow(context.Background(), f.userID, job.ID))
	require.Eventually(t, func() bool { return f.stored(t, job).LastError != "" }, 10*time.Second, 20*time.Millisecond)

	got := f.stored(t, job)
	require.Equal(t, models.AgentJobStatusActive, got.Status)
	require.WithinDuration(t, tomorrow, *got.NextRunAt, time.Second)
	require.Zero(t, sched.scheduleCalls)
	require.Eventually(t, func() bool { return len(f.thread(t, job)) == 1 }, 10*time.Second, 20*time.Millisecond)
}

// Run now on a repeating job whose own run is due but has not happened yet (the scheduler was down)
// leaves that run to be made up.
func TestModeration_UncheckedRunNowKeepsADueRun(t *testing.T) {
	f := newRunLimitFixture(t)
	m, _ := f.manager(zap.NewNop())
	f.agent.run = func(int) error { return errUnchecked }
	due := time.Now().UTC().Add(-time.Minute).Truncate(time.Second)

	for _, job := range []*models.AgentJob{f.job(t, hourly), f.lastOfSeries(t)} {
		f.client.AgentJob.UpdateOneID(job.ID).SetNextRunAt(due).ExecX(context.Background())
		m.executeAgentJobWithOptions(context.Background(), f.userID, job.ID, executionOptions{manual: true, allowPaused: true})

		got := f.stored(t, job)
		require.Equal(t, models.AgentJobStatusActive, got.Status, job.ScheduleType)
		require.Equal(t, uncheckedReason, got.LastError)
		require.WithinDuration(t, due, *got.NextRunAt, 0, job.ScheduleType)
		require.Len(t, f.thread(t, job), 1)
	}
}

// A one-off job moved to a later time while its retry waits runs at the new time, not when the retry
// comes up.
func TestModeration_RetryLeavesAMovedOneOffAlone(t *testing.T) {
	f := newRunLimitFixture(t)
	m, sched := f.manager(zap.NewNop())
	f.agent.run = func(n int) error { return map[int]error{1: errUnchecked}[n] }
	job := f.oneOffJob(t, time.Now().Add(-time.Second))
	m.executeAgentJob(context.Background(), f.userID, job.ID)
	require.Equal(t, 1, sched.scheduleCalls)

	tomorrow := time.Now().UTC().Add(24 * time.Hour)
	f.client.AgentJob.UpdateOneID(job.ID).SetRunAt(tomorrow).SetNextRunAt(tomorrow).ExecX(context.Background())
	m.executeAgentJobWithOptions(context.Background(), f.userID, job.ID, executionOptions{deferredRetryCount: 1})
	require.Equal(t, 1, f.agent.count())
	require.Equal(t, models.AgentJobStatusActive, f.stored(t, job).Status)

	// Run now does not wait for it.
	m.executeAgentJobWithOptions(context.Background(), f.userID, job.ID, executionOptions{manual: true})
	require.Equal(t, 2, f.agent.count())
}

// A run made by hand that is still going when a one-off job comes up, and then turns out not to be
// checked, does not cost the job its own run: that is tried again.
func TestModeration_UncheckedRunNowOverTheScheduledTime(t *testing.T) {
	for name, sameInstance := range map[string]bool{"on this instance": true, "on another instance": false} {
		t.Run(name, func(t *testing.T) {
			f := newRunLimitFixture(t)
			m, sched := f.manager(zap.NewNop())
			byHand := m
			if !sameInstance {
				byHand, _ = f.manager(zap.NewNop())
			}
			job := f.oneOffJob(t, time.Now().Add(-time.Second))
			f.agent.run = func(n int) error {
				if n > 1 {
					return nil
				}
				// The job comes up while the first run waits for its check.
				m.executeAgentJob(context.Background(), f.userID, job.ID)
				return errUnchecked
			}

			byHand.executeAgentJobWithOptions(context.Background(), f.userID, job.ID, executionOptions{manual: true})
			require.Equal(t, 1, f.agent.count())
			require.Equal(t, 1, sched.scheduleCalls)
			require.Equal(t, models.AgentJobStatusActive, f.stored(t, job).Status)

			m.executeAgentJobWithOptions(context.Background(), f.userID, job.ID, executionOptions{recurrenceHint: recurrenceBucketLong})
			require.Equal(t, models.AgentJobStatusComplete, f.stored(t, job).Status)
		})
	}
}

// A repeating job has a later run anyway, so an overlap only skips.
func TestModeration_OverlappedRepeatingJobIsNotRetried(t *testing.T) {
	f := newRunLimitFixture(t)
	m, sched := f.manager(zap.NewNop())
	job := f.job(t, hourly)
	f.agent.run = func(int) error {
		m.executeAgentJob(context.Background(), f.userID, job.ID)
		return nil
	}
	m.executeAgentJob(context.Background(), f.userID, job.ID)
	require.Equal(t, 1, f.agent.count())
	require.Zero(t, sched.scheduleCalls)
}

// A blocked job that its plan also slows down keeps the reason it was blocked for, so its thread is
// still told once.
func TestModeration_BlockedJobSlowedByItsPlan(t *testing.T) {
	linkPlan(t, hourlyPlan{})
	f := newRunLimitFixture(t)
	m, _ := f.manager(zap.NewNop())
	f.agent.run = func(int) error { return errBlocked }
	job := f.job(t, everyMinute)

	for run := 1; run <= 2; run++ {
		m.executeAgentJob(context.Background(), f.userID, job.ID) // blocked
		require.Equal(t, run, f.agent.count())
		m.executeAgentJob(context.Background(), f.userID, job.ID) // too soon for the plan
		require.Equal(t, run, f.agent.count())
		require.Equal(t, blockedPromptReason, f.stored(t, job).LastError)
		require.Len(t, f.thread(t, job), 1)
		f.client.AgentJob.UpdateOneID(job.ID).SetLastRunAt(time.Now().Add(-2 * time.Hour)).ExecX(context.Background())
	}
}

// A reply that could not be checked is a failed run: the model and its tools already ran, so it is
// neither tried again nor skipped.
func TestModeration_UncheckedReplyFailsTheRun(t *testing.T) {
	f := newRunLimitFixture(t)
	m, sched := f.manager(zap.NewNop())
	f.agent.run = func(int) error { return agent.ErrModerationUnavailable }
	job := f.oneOffJob(t, time.Now().Add(-time.Second))

	m.executeAgentJob(context.Background(), f.userID, job.ID)

	require.Zero(t, sched.scheduleCalls)
	require.Equal(t, models.AgentJobStatusFailed, f.stored(t, job).Status)
	require.Equal(t, 1, f.window(t).Count())
}

func TestRunFailureText(t *testing.T) {
	require.Equal(t, "provider down", runFailureText(errors.New("provider down")))
	require.Contains(t, runFailureText(&models.ContentBlockedError{Stage: models.ModerationStageOutput}), "reply")
}
