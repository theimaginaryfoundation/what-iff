package schedule

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

func intPtr(v int) *int { return &v }

func repeatJob(intervalMinutes, maxRuns, done int, next *time.Time) models.AgentJob {
	return models.AgentJob{
		ScheduleType:          models.AgentJobScheduleTypeRepeat,
		Status:                models.AgentJobStatusActive,
		Timezone:              "UTC",
		RepeatIntervalMinutes: intPtr(intervalMinutes),
		RepeatMaxRuns:         intPtr(maxRuns),
		RepeatRunCount:        done,
		NextRunAt:             next,
	}
}

func TestValidateRepeat(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name            string
		interval, runs  int
		wantErrContains string
	}{
		{"five minutes is the minimum", 5, 3, ""},
		{"under five minutes is refused", 4, 3, "minimum interval"},
		{"thirty days is the maximum", models.MaxRepeatIntervalMinutes, 2, ""},
		{"over thirty days is refused", models.MaxRepeatIntervalMinutes + 1, 2, "maximum interval"},
		{"one run is allowed", 30, 1, ""},
		{"no runs is refused", 30, 0, "at least 1 run"},
		{"the most runs is allowed", 30, models.MaxRepeatRuns, ""},
		{"more runs is refused", 30, models.MaxRepeatRuns + 1, "at most 1000"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateRepeat(tc.interval, tc.runs)
			if tc.wantErrContains == "" {
				assert.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantErrContains)
		})
	}
}

func TestRepeatFirstRun(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	interval := 30 * time.Minute

	// No stated start: the first run is one interval away.
	first, err := RepeatFirstRun(interval, nil, now)
	require.NoError(t, err)
	assert.Equal(t, now.Add(interval), first)

	// A stated start is the first run.
	later := now.Add(3 * time.Hour)
	first, err = RepeatFirstRun(interval, &later, now)
	require.NoError(t, err)
	assert.Equal(t, later, first)

	// "starting now", read a moment ago, runs straight away.
	justNow := now.Add(-20 * time.Second)
	first, err = RepeatFirstRun(interval, &justNow, now)
	require.NoError(t, err)
	assert.Equal(t, now, first)

	// A start well in the past is refused.
	yesterday := now.Add(-24 * time.Hour)
	_, err = RepeatFirstRun(interval, &yesterday, now)
	require.Error(t, err)
}

func TestRepeatPreviewRunsListsTheFirstRunsOfTheSeries(t *testing.T) {
	t.Parallel()
	first := time.Date(2026, 3, 1, 10, 30, 0, 0, time.UTC)

	runs := RepeatPreviewRuns(first, time.Hour, 3)
	require.Len(t, runs, 3)
	assert.Equal(t, []time.Time{first, first.Add(time.Hour), first.Add(2 * time.Hour)}, runs)

	// A long series previews only its first few runs.
	assert.Len(t, RepeatPreviewRuns(first, time.Hour, 50), repeatPreviewRunCount)
}

func TestRepeatNextRunAt(t *testing.T) {
	t.Parallel()
	anchor := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	tests := []struct {
		name  string
		job   models.AgentJob
		after time.Time
		want  *time.Time
	}{
		{
			name:  "a stored next run still ahead is kept (Run now before it)",
			job:   repeatJob(30, 5, 1, &anchor),
			after: anchor.Add(-10 * time.Minute),
			want:  &anchor,
		},
		{
			name:  "after the run at the stored time comes one interval later",
			job:   repeatJob(30, 5, 1, &anchor),
			after: anchor.Add(2 * time.Minute),
			want:  timePtr(anchor.Add(30 * time.Minute)),
		},
		{
			name:  "a run that ran past later times keeps the rhythm",
			job:   repeatJob(30, 5, 1, &anchor),
			after: anchor.Add(75 * time.Minute),
			want:  timePtr(anchor.Add(90 * time.Minute)),
		},
		{
			name:  "with no stored next run it is one interval away",
			job:   repeatJob(30, 5, 0, nil),
			after: anchor,
			want:  timePtr(anchor.Add(30 * time.Minute)),
		},
		{
			name:  "a series with no runs left has no next run",
			job:   repeatJob(30, 5, 5, &anchor),
			after: anchor,
			want:  nil,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NextRunAt(tc.job, tc.after)
			require.NoError(t, err)
			if tc.want == nil {
				assert.Nil(t, got)
				return
			}
			require.NotNil(t, got)
			assert.Equal(t, *tc.want, *got)
		})
	}
}

func TestRepeatNextRunAtNeedsTheRepeatFields(t *testing.T) {
	t.Parallel()
	job := repeatJob(30, 5, 0, nil)
	job.RepeatIntervalMinutes = nil
	_, err := NextRunAt(job, time.Now())
	require.Error(t, err)
}

func TestRepeatNextRunAtPausedJobHasNone(t *testing.T) {
	t.Parallel()
	job := repeatJob(30, 5, 1, nil)
	job.Status = models.AgentJobStatusPaused
	got, err := NextRunAt(job, time.Now())
	require.NoError(t, err)
	assert.Nil(t, got)
}

// Intervals are fixed durations: the timezone a job is in (or follows) and daylight saving do
// not move a repeat job's runs.
func TestRepeatScheduleIgnoresTimezoneAndDaylightSaving(t *testing.T) {
	t.Parallel()
	// 2026-03-08 is the US spring-forward day: 01:30 EST + 1 hour is 03:30 EDT.
	anchor := time.Date(2026, 3, 8, 6, 30, 0, 0, time.UTC)
	for _, tz := range []string{"UTC", "America/New_York", "Asia/Kolkata"} {
		job := repeatJob(60, 5, 1, &anchor)
		job.Timezone = tz
		job.FollowUserTimezone = true
		job.EffectiveTimezone = "Pacific/Auckland"
		got, err := NextRunAt(job, anchor.Add(time.Minute))
		require.NoError(t, err)
		require.NotNil(t, got)
		assert.Equal(t, time.Hour, got.Sub(anchor), tz)
	}
}

func TestRepeatTriggerFiresAtTheStoredRunThenEveryInterval(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	next := now.Add(10 * time.Minute)
	trigger, err := RepeatTrigger(repeatJob(30, 5, 1, &next), now)
	require.NoError(t, err)

	first, err := trigger.NextFireTime(now.UnixNano())
	require.NoError(t, err)
	assert.Equal(t, next, time.Unix(0, first).UTC())

	// A run that does not record (skipped by the run limit) leaves the trigger on the rhythm.
	second, err := trigger.NextFireTime(first)
	require.NoError(t, err)
	assert.Equal(t, next.Add(30*time.Minute), time.Unix(0, second).UTC())
}

func TestRepeatTriggerRunsADueRunStraightAway(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	missed := now.Add(-2 * time.Hour)
	trigger, err := RepeatTrigger(repeatJob(30, 5, 1, &missed), now)
	require.NoError(t, err)

	first, err := trigger.NextFireTime(now.UnixNano())
	require.NoError(t, err)
	assert.Equal(t, now.Add(repeatOverdueDelay), time.Unix(0, first).UTC(), "a due run is made late, once, not dropped")

	second, err := trigger.NextFireTime(first)
	require.NoError(t, err)
	assert.Equal(t, now.Add(repeatOverdueDelay+30*time.Minute), time.Unix(0, second).UTC(), "no burst of missed runs")
}

func TestRepeatTriggerWithoutAStoredRunStartsOneIntervalOut(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	trigger, err := RepeatTrigger(repeatJob(45, 5, 0, nil), now)
	require.NoError(t, err)
	first, err := trigger.NextFireTime(now.UnixNano())
	require.NoError(t, err)
	assert.Equal(t, now.Add(45*time.Minute), time.Unix(0, first).UTC())
}

type nextRunStoreStub struct {
	writes []*time.Time
}

func (s *nextRunStoreStub) SetAgentJobNextRunAt(_ context.Context, _, _ uuid.UUID, next *time.Time) (*models.AgentJob, error) {
	s.writes = append(s.writes, next)
	return &models.AgentJob{NextRunAt: next}, nil
}

// Resuming a repeat job whose next run passed while it was paused picks up at the next time on its
// rhythm; one resumed before then keeps its next run.
func TestStoreNextRunOnResumeOfARepeatJob(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)

	passed := now.Add(-40 * time.Minute)
	job := repeatJob(30, 5, 2, &passed)
	store := &nextRunStoreStub{}
	got, err := StoreNextRun(context.Background(), store, &job, now)
	require.NoError(t, err)
	require.Len(t, store.writes, 1)
	assert.Equal(t, passed.Add(60*time.Minute), *got.NextRunAt)

	ahead := now.Add(10 * time.Minute)
	job = repeatJob(30, 5, 2, &ahead)
	store = &nextRunStoreStub{}
	_, err = StoreNextRun(context.Background(), store, &job, now)
	require.NoError(t, err)
	assert.Empty(t, store.writes)
}
