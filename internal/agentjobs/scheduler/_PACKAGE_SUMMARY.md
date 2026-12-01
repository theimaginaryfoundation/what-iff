# Package: `internal/agentjobs/scheduler`

## Role

**In-process scheduler** for agent jobs: loads due jobs, claims work with Postgres advisory locks (when distributed mode is on), executes agent runs, and updates job status.

## Responsibilities

- **`Manager`:** Lifecycle: start/stop, tick loop, leadership when `AgentJobsSchedulerDistributed` is enabled (`manager.go`).
- **`Job`:** Single job execution unit (`job.go`) — interacts with `internal/agent` and datastore.
- Coordination with **`internal/datastore/scheduler_lock.go`** for multi-instance safety.

## Dependencies

- **Inbound:** `internal/server` starts the manager when config enables it.
- **Outbound:** `internal/datastore`, `internal/agent`, `internal/models`, `internal/telemetry`, `zap`.

## Non-obvious decisions

- Only one instance should execute the scheduler loop in production clusters — server config documents lock key and retry tuning.
- **Metrics** (`metrics.go`): every firing counts once on `whatiff.scheduler.runs` by outcome (`ran`, `failed`, `stopped`, `skipped_overlap`, `skipped_inactive`, `load_failed`, `chat_resolve_failed`, `skipped_congestion`, `skipped_needs_values`, `deferred`, `misfire`).
  Runs that reach the agent also record `whatiff.scheduler.run.duration` (outcome `ran`, `failed` or `stopped`).
  `whatiff.scheduler.lateness` is start time minus the job's stored `next_run_at`, for regular firings only (manual runs and deferred retries have no planned time).
  The manager isn't handed a `*telemetry.Metrics`, so it records through `telemetry.Global()`.
  Scheduled runs create no `jobs` row, so they don't appear in the job-lifecycle metrics.
- **Schedule failure on a recurring job:** if the next run can't be computed, the job is paused and `last_error` is prefixed with `ScheduleErrorMarker` (`job.go`).
  A user pause clears `last_error`, so paused + marker is how the web app (`scheduleFailureReason` in `job-status.helpers.ts`) shows "Paused: schedule error" with the reason instead of a plain pause.
- **Run failure text:** `last_error` and the assistant message posted on a failed run use `providerkeys.FailureText`, so a missing provider key reads "No OpenAI API key is set." rather than the transport error.
  There is no separate status value or column; keep the marker and the helper in sync.
- **Jobs that follow the user (`internal/agentjobs/schedule/timezone.go`, [ADR 0x053](../../../docs/adr/0x053-jobs-follow-user-timezone.md)):** a cron job runs in `AgentJob.ScheduleTimezone()`.
  For a job with `follow_user_timezone`, that is the owner's browser-reported `current_timezone` (the datastore derives it as `EffectiveTimezone`); otherwise it is the job's own `timezone`.
  The reconcile fingerprint uses the effective timezone, so a change of the owner's timezone reschedules only the jobs that follow them.
  The manager then stores their new `next_run_at` when it changed, on the first schedule after startup or a leader handover too.
  Each run records the timezone it ran in (`last_run_timezone`).
  When a following job's timezone differs from the one it last ran in, the slot guard skips fire times at or before the last run's wall-clock time in the new zone that come before the job's next regular run in the old zone, so a slot that already ran is not run again and frequent jobs keep their cadence.
  For example, if 8am New York has run and the user moves to Los Angeles, 8am Los Angeles that same day is skipped.
  Moving east can lose a slot instead: it has passed in the new zone but had not come up in the old one (8am LA ran yesterday; signing in from New York at 9am, 8am New York has passed and 8am LA is still to come).
  Reconcile checks for this (`schedule.LostSlotOnMove`, with the manager's `now` clock) whenever it (re)schedules a following job, startup included, and runs the job once right away (`runCatchUp`, `executionOptions.catchUp`, no lateness metric).
  Several lost slots (an hourly job) still mean one run.
  Signing in late loses nothing, because the old schedule has already run the slot; the catch-up run records the new zone, so it does not repeat.
- **Stopped runs:** the thread's Stop cancels a scheduled run's turn (ADR 0x039).
  The run returns an error wrapping `agent.ErrTurnStopped`, which `runStopped` tells apart: `last_error` reads `StoppedRunText`, no failure message is posted to the thread, a one-off job ends `complete` rather than `failed`, and the run counts as `stopped`.
  A run cancelled for any other reason (a worker shutting down) carries plain `context.Canceled` and is recorded as a failure.
  A stopped one-off job still ends `failed`, and the run counts as `failed` in the metrics.
- **Job parameters (ADR 0x044):** the run sends the prompt rendered with the job's parameter values (`params.Render`), and the reply's `job_run` records that rendered prompt.
  A job whose values are missing is skipped with outcome `skipped_needs_values`; saves keep an active job's values complete, so this only guards races and hand-run paused jobs, which the API already refuses.
  `needs_values` jobs are never scheduled, like every non-active status.
- **Which job a reply came from:** the run's context carries the job's id, title and prompt (`models.WithJobRun`), which the agent records on the run's ticket and its reply as `job_run` (ADR 0x040).
- **MVP note:** `Config.EnableAgentJobsScheduler` gates whether the scheduler runs at all.

## Testing

- `manager_test.go`, `job_test.go` — scheduling and execution behavior with fakes/mocks; `job_test.go` also covers the last error a stopped run records.
- `timezone_test.go` — following the user's timezone, the no-rerun guard (west, east, hourly), the eastbound catch-up (early and late sign-in, hourly), the fingerprint, and storing the next run on reconcile.
- `metrics_test.go` — run outcomes (overlap, inactive, load failure, chat resolve failure, congestion skip and defer) and lateness rules, via `telemetrytest.UseGlobal` (not parallel).

## Related documentation

- [Architecture summary](../../../docs/ARCHITECTURE_SUMMARY.md); [ADR 0x053](../../../docs/adr/0x053-jobs-follow-user-timezone.md) (jobs that follow the user's timezone); [`internal/server`](../../server/_PACKAGE_SUMMARY.md) for scheduler-related config flags.
