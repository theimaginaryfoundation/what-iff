# ADR 0x060: Repeat job schedules (N runs, a fixed interval apart)

- **Status:** Proposed
- **Date:** 2026-12-06
- **Deciders:** What Iff maintainers
- **PR:** [#603](https://github.com/theimaginaryfoundation/what-iff/pull/603)

## Context

Agent jobs had two schedule types: `at` (run once at a time) and `cron` (run on a calendar rule forever, until paused or deleted).
People also ask for something in between: "check the build every 30 minutes, 5 times", "remind me 3 times, 2 hours apart, starting now".
A cron rule cannot say "stop after N runs", and an interval that does not divide the hour or the day (every 45 minutes, every 36 hours) has no cron form at all.
Both had to be faked with a cron job and a manual delete, or with a chain of one-off jobs.

## Decision

Add a third schedule type, `repeat`: run the job `repeat_max_runs` times, `repeat_interval_minutes` apart, then mark it `complete`.

### 1. Data

`agent_jobs` gains three columns:

- `repeat_interval_minutes` (positive, set only for repeat jobs);
- `repeat_max_runs` (positive, set only for repeat jobs);
- `repeat_run_count` (default 0): the runs made in the current series.

The series counter is separate from `run_count`, which keeps counting every run the job has ever made, so a job switched from cron to repeat starts its series at zero.
The datastore adds one to `repeat_run_count` in the same transaction that records a run (`RecordAgentJobRun`), only for repeat jobs.
The stored `next_run_at` is the source of truth for when the next run comes.

### 2. One way in: the schedule interpreter

The repeat type is reached through the existing natural-language schedule interpreter (`schedule_input`), the single path for the UI, the API and the agent tools.
The interpreter's output schema gains `interval_minutes` and `max_runs`; the server validates the bounds and works out the first run, so the model never does the arithmetic.
No separate structured API was added; the preview carries the new fields so the UI can show the series.

### 3. Bounds

The interval is at least 5 minutes (the same floor as cron jobs) and at most 30 days.
The count is 1 to 1000; for more, a recurring schedule is the right tool, and the error says so.

### 4. When the first run comes

By default the first run is one interval after the schedule is saved: "every 30 minutes, 5 times" first runs in 30 minutes.
"Starting now" or a stated start time ("starting at 3pm") sets the first run.
A stated start up to 5 minutes in the past is read as now, so the time spent confirming does not fail the save; an older start is refused.

### 5. Timezone neutrality

Intervals are fixed durations in UTC, so daylight-saving changes and travel do not stretch or shrink them.
The job's timezone is used only to read a stated start time.
"Follow me when I travel" is hidden for repeat jobs and ignored by the scheduler; the reconcile fingerprint for a repeat job is its type, interval and stored next run, without the timezone.

### 6. Next run and the trigger

Runs sit on a grid anchored at the stored `next_run_at`, one interval apart.
When a run ends, the next run is the first grid slot strictly after the end time, so a run that overran a slot passes over it rather than running twice back to back.
The quartz trigger fires at the stored next run and then on the same grid, so a run that is skipped (see 7) cannot stall the series.
If the stored next run is already past when the job is (re)scheduled, after a leader handover or downtime, the trigger fires one second from now: the missed slot runs once, then the series continues on its rhythm, with no burst of catch-up runs.

### 7. What counts as a run

Every run that executes counts, whether it succeeds, fails or is stopped: the user asked for N attempts, not N successes, and a failing job should not run forever.
A failed last run still marks the job `complete`, with the error kept in `last_error`; this differs from one-off jobs, which end `failed`.
Skipped runs (per-user rate limit after its retries, overlap with a run still going, missing parameter values, a locked account) do not count.
A rate-limit skip moves the stored next run to the next grid slot, so the series is one interval longer.

### 8. Completion

The scheduler decides completion when it records a run: if this was the last run of the series, the job's status becomes `complete` and its next run is cleared.
A complete job is never scheduled again unless its schedule is edited (see 11).

### 9. Run now

Run now runs the job once, and that run counts as one of the N.
It leaves the next scheduled run where it was.
It works on a paused job too, as it does for other types; if that run is the last of the series, the job completes even though it was paused.

### 10. Pause and resume

Pausing keeps the series count.
Resuming continues on the original rhythm: the stored next run if it is still ahead, otherwise the next grid slot after now.
The status handler and the agent's `update_agent_job` tool store that next run on resume (`schedule.StoreNextRun`), which now covers repeat jobs as well as cron jobs.

### 11. Editing a series

Editing the schedule of a repeat job whose series is under way (not `complete` or `failed`) keeps the runs already made: they count towards the new total.
The new total must be more than the runs made, or the save is refused with a 400 that says how many have run.
The timing restarts from the edit: the first run of the new schedule comes one interval later, or at the stated start.
Editing a finished series starts a new one from zero.
Switching between repeat and another type resets or clears the repeat fields.

## Consequences

- One-off and cron jobs behave as before; the only shared code paths that changed treat "not `at`" where they used to treat "cron", and repeat is the new member of that set.
- The jobs list, job page and form show the series ("3 of 5 runs", "Every 30 minutes, 5 times") and number the preview's runs.
- The list filter gains "Repeats".
- `UpdateAgentJobSchedule` takes one `models.AgentJobScheduleUpdate` value instead of a growing list of arguments.
