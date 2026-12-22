package schedule

import (
	"fmt"
	"time"

	"github.com/reugn/go-quartz/quartz"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// This file holds the maths of a repeat schedule: run a job N times, a fixed interval apart, then
// complete it (ADR 0x060). Like timezone.go it is pure, so the scheduler, the job handlers and the
// agent's job tools all compute the same times.
//
// A repeat job's stored next_run_at is the source of truth for its next run. The runs after it sit
// on a grid of that time plus whole intervals, so a run that is skipped (the per-user run limit, an
// overlapping manual run) leaves the series on the same rhythm instead of stalling it. Intervals are
// fixed durations between UTC instants, so a repeat job never depends on a timezone: daylight saving
// does not stretch an interval, and the job's timezone only reads a stated start time.

// repeatOverdueDelay is how long after (re)scheduling a repeat job whose next run is already due
// runs it. A due run is made late rather than dropped.
const repeatOverdueDelay = time.Second

// repeatPreviewRunCount bounds how many runs of a series a preview lists.
const repeatPreviewRunCount = recurringPreviewRunCount

// ValidateRepeat checks a repeat schedule's interval and number of runs.
func ValidateRepeat(intervalMinutes, maxRuns int) error {
	if intervalMinutes < models.MinRepeatIntervalMinutes {
		return fmt.Errorf("minimum interval between repeated runs is %d minutes", models.MinRepeatIntervalMinutes)
	}
	if intervalMinutes > models.MaxRepeatIntervalMinutes {
		return fmt.Errorf("maximum interval between repeated runs is %d days", models.MaxRepeatIntervalMinutes/(24*60))
	}
	if maxRuns < 1 {
		return fmt.Errorf("a repeated job needs at least 1 run")
	}
	if maxRuns > models.MaxRepeatRuns {
		return fmt.Errorf("a repeated job can run at most %d times; use a recurring schedule instead", models.MaxRepeatRuns)
	}
	return nil
}

// RepeatFirstRun is when a new repeat series first runs: at start when one was stated (a start a
// little in the past, like "starting now" read a moment ago, runs straight away), else one interval
// from now.
func RepeatFirstRun(interval time.Duration, start *time.Time, now time.Time) (time.Time, error) {
	now = now.UTC()
	if start == nil {
		return now.Add(interval), nil
	}
	first := start.UTC()
	if first.Before(now) {
		if now.Sub(first) > repeatStartGrace {
			return time.Time{}, fmt.Errorf("the first run must not be in the past")
		}
		first = now
	}
	return first, nil
}

// repeatStartGrace is how far in the past a stated start may be and still mean "now".
const repeatStartGrace = 5 * time.Minute

// RepeatPreviewRuns lists the first runs of a new series (at most repeatPreviewRunCount).
func RepeatPreviewRuns(first time.Time, interval time.Duration, maxRuns int) []time.Time {
	n := min(maxRuns, repeatPreviewRunCount)
	runs := make([]time.Time, 0, n)
	for i := 0; i < n; i++ {
		runs = append(runs, first.Add(time.Duration(i)*interval).UTC())
	}
	return runs
}

// repeatGridNext is the first time on the grid anchor + k*interval (k >= 0) strictly after after.
func repeatGridNext(anchor time.Time, interval time.Duration, after time.Time) time.Time {
	if after.Before(anchor) {
		return anchor
	}
	k := after.Sub(anchor)/interval + 1
	return anchor.Add(k * interval)
}

// repeatNextRunAt is a repeat job's next run after the given time: the stored next run while it is
// still ahead, else the next time on its grid, or one interval from after when none is stored.
// nil once the series has no runs left.
func repeatNextRunAt(j models.AgentJob, after time.Time) (*time.Time, error) {
	interval := j.RepeatInterval()
	if interval <= 0 || j.RepeatMaxRuns == nil {
		return nil, fmt.Errorf("repeat_interval_minutes and repeat_max_runs are required for schedule_type=repeat")
	}
	if j.RepeatRunsLeft() == 0 {
		return nil, nil
	}
	after = after.UTC()
	next := after.Add(interval)
	if j.NextRunAt != nil {
		next = repeatGridNext(j.NextRunAt.UTC(), interval, after)
	}
	return &next, nil
}

// RepeatTrigger builds the quartz trigger for a repeat job. It fires at the job's stored next run
// and then every interval after it, so a run that does not record (skipped by the run limit) does
// not stop the series; a run that records moves the stored next run, and the scheduler reschedules
// from it. A next run that is already due (the scheduler was down, or the series starts "now") runs
// straight away. The series' end is not the trigger's business: the run that completes the job
// takes it off the schedule.
func RepeatTrigger(j models.AgentJob, now time.Time) (quartz.Trigger, error) {
	interval := j.RepeatInterval()
	if interval <= 0 {
		return nil, fmt.Errorf("repeat_interval_minutes is required for schedule_type=repeat")
	}
	now = now.UTC()
	anchor := now.Add(interval)
	if j.NextRunAt != nil {
		anchor = j.NextRunAt.UTC()
	}
	if !anchor.After(now) {
		anchor = now.Add(repeatOverdueDelay)
	}
	return &repeatTrigger{anchor: anchor, interval: interval}, nil
}

// repeatTrigger fires at anchor and every interval after it.
type repeatTrigger struct {
	anchor   time.Time
	interval time.Duration
}

// NextFireTime is the first grid time strictly after prev (Unix nanoseconds).
func (t *repeatTrigger) NextFireTime(prev int64) (int64, error) {
	return repeatGridNext(t.anchor, t.interval, time.Unix(0, prev)).UnixNano(), nil
}

func (t *repeatTrigger) Description() string {
	return fmt.Sprintf("RepeatTrigger%s%s%s%s", quartz.Sep, t.anchor.UTC().Format(time.RFC3339), quartz.Sep, t.interval)
}
