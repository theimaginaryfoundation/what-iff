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
- **Metrics** (`metrics.go`): every firing counts once on `whatiff.scheduler.runs` by outcome (`ran`, `failed`, `stopped`, `skipped_overlap`, `skipped_inactive`, `load_failed`, `chat_resolve_failed`, `skipped_congestion`, `skipped_plan`, `skipped_moderation`, `skipped_needs_values`, `deferred`, `misfire`).
  Runs that reach the agent also record `whatiff.scheduler.run.duration` (outcome `ran`, `failed` or `stopped`).
  `whatiff.scheduler.lateness` is start time minus the job's stored `next_run_at`, for regular firings only (manual runs and deferred retries have no planned time).
  The manager isn't handed a `*telemetry.Metrics`, so it records through `telemetry.Global()`.
  Scheduled runs create no `jobs` row, so they don't appear in the job-lifecycle metrics.
- **Schedule failure on a recurring job:** if the next run can't be computed, the job is paused and `last_error` is prefixed with `ScheduleErrorMarker` (`job.go`).
  A user pause clears `last_error`, so paused + marker is how the web app (`scheduleFailureReason` in `job-status.helpers.ts`) shows "Paused: schedule error" with the reason instead of a plain pause.
- **Runs the plan or credits refuse (`plan.go`, [ADR 0x062](../../../docs/adr/0x062-plan-limits.md)):** a recurring job that is out of credits, uses a model the plan lacks, or comes round sooner than the plan allows is skipped, not failed: it stays active, the run is not counted, and the next run is stored as usual.
  Only a job whose own schedule is more frequent than the plan allows is slowed, so a run made by hand (which also moves `last_run_at`) never costs a daily job its next run.
  `last_error` keeps the reason, starting with `SkippedRunMarker` or `SlowedRunMarker`, which the web app matches (`job-status.helpers.ts`) to show "On hold" or "Slowed".
  The owner is told once, when the stored reason changes; the out-of-credits reason names the reset date, so next month's pause is told again.
  One-off jobs have no later run, so they fail.
- **Accounts that may not run (`job.go`, `account_access.go`):** a run is skipped, with no run recorded and no message, when its account is scheduled for deletion, refused by the build, or could not be checked (`Datastore.CheckAccountAccess`).
  The job stays active and its later runs ask again.
  A one-off job that could not be checked gets a new trigger from reconcile once the skipped run's claim has lapsed (5 minutes); a refused one waits for the scheduler's next start.
- **Runs content moderation refuses (`moderation.go`, [ADR 0x055](../../../docs/adr/0x055-content-moderation-seam.md)):** a blocked run fails, worded by `runFailureText`; a repeating job stays active and its thread is told once (`blockedAgain`), or each time for a run made by hand.
  A run whose prompt could not be checked (`agent.ErrPromptNotChecked`) did nothing, so `putOffUnchecked` keeps the job as it is: a repeating job or a run made by hand is skipped without being counted, and a one-off job gets the two deferred retries and then fails.
  A one-off job moved to a later time while a retry waits is left for its new time (`oneOffEarlySlack`).
  A one-off job's scheduled run that overlaps another run of the job is tried again too (`retryOverlappedOneOff`), because a hand-made run that could not be checked leaves the job without a trigger.
  Runs the plan's interval skips keep a blocked job's reason (`carriesBlock`), or the next blocked run would be told again.
  A reply that could not be checked is an ordinary failure, since the model and its tools already ran.
- **Run failure text:** `last_error` and the assistant message posted on a failed run use `providerkeys.FailureText`, so a missing provider key reads "No OpenAI API key is set." rather than the transport error.
  There is no separate status value or column; keep the marker and the helper in sync.
- **Manual runs (`run_now.go`, [ADR 0x053](../../../docs/adr/0x053-manual-job-runs-on-any-instance.md)):** `RunAgentJobNow` works on every instance while the manager is running (`running`, set by `Start` or for the whole of `Run`, leader or follower).
  It does not need the quartz scheduler, which only the leader has; the per-chat turn gate orders it against scheduled runs.
  `ErrSchedulerNotActive` means the manager is not running on this instance (not started, start failed, or stopped).
  The per-user window is read before the run is accepted, best effort (it reserves nothing, and a read error lets the run through): over it, a `*RunLimitError` (`errors.Is` `ErrRunLimitReached`) carries the limit, the window and `RetryAt`.
  A manual run that still meets the limit when it executes is skipped with a chat message, never deferred.
- **One run per job (`run_claim.go`, ADR 0x053):** every run claims its job in the datastore (`ClaimAgentJobRun`) before it loads it, so a job never runs on two instances at once; without the claim the run is skipped (`skipped_overlap`, or `load_failed` when the claim cannot be read).
  The claim is a 5-minute lease renewed every minute while the run executes and released when it ends; `inFlight` remains as the in-process first check.
  `RunAgentJobNow` takes the claim itself before accepting (`acquireAgentJobRunClaim`) and hands it to the run (`executionOptions.claimRelease`); a job already running returns `ErrJobAlreadyRunning`, which the handler answers with 409 `job_already_running`.
- **Run limit (`run_limit.go`, [ADR 0x064](../../../docs/adr/0x064-agent-job-run-limit.md)):** a user starts at most 10 runs in any rolling 30 minutes, counted from the run log (`agent_job_runs`), never from billing data.
  A run takes its slot in one step with the check (`ReserveAgentJobRun`, in `handleSchedulerCongestion`) and keeps it for the window, whether it works, fails, is stopped or dies.
  Only a run the plan or credits refused, or whose prompt could not be checked, gives it back (`agent.RefusedByPlan`, `agent.ErrPromptNotChecked`, `discardRun`).
  Deferred and skipped runs are never logged; webhook background runs are logged by the agent and count, but are never held back.
- **One-off jobs over the run limit:** they are deferred twice, like a job with a long interval, also when the limit cannot be read.
  If there is still no room after that, the job ends `failed` with the reason in `last_error` (`failSkippedOneOff`): left active, it would run at some later restart, long after its time.
  An instance that stops being the leader before it can defer the run leaves the job active, and the next leader runs it at once.
  A one-off job moved to a later time while a retry waits is left for its new time (`oneOffEarlySlack`).
- **Edits during a run:** a run works out its next run and status from the job as it started (`AgentJobRunRecord.Job`), and the datastore stores them only while the job still has that schedule.
  So a one-off job moved to tomorrow from inside its own run stays active, and `recordAgentJobRunAttempt` takes a job out of the scheduler only when the stored job is no longer active.
- **Recording a run:** a failed write is tried again for about 20 seconds (`runRecordRetryDelays`).
  If it still fails, the job keeps its old state, so a finished one-off job stays active and runs once more when the scheduler next starts.
- **Running at once is a separate limit:** one run per job (the run claim), and no limit on how many different jobs a user has running.
  Do not use one number for the other.
- **Diagnosing the run limit:** `logRunLimit` writes one `agent job run limit` line per decision (info when a run is deferred, skipped or refused; debug when allowed) with the limit, the runs in the window by source, the window's bounds, the user and, separately, `active_jobs`.
- **Jobs that follow the user (`internal/agentjobs/schedule/timezone.go`, [ADR 0x054](../../../docs/adr/0x054-jobs-follow-user-timezone.md)):** a cron job runs in `AgentJob.ScheduleTimezone()`.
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
- **Repeat jobs (`job.go`, [ADR 0x060](../../../docs/adr/0x060-repeat-job-schedules.md)):** `buildTrigger` uses `schedule.RepeatTrigger`, and the reconcile fingerprint is the type, interval and stored next run, without the timezone.
  The next run is worked out when a run ends (`recordedNextRun`): the first grid slot after the end, so Run now leaves the scheduled slot as it is and an overrun slot is passed over.
  Every run that executes counts towards the series, failed and stopped ones too (the datastore adds to `repeat_run_count` when it records the run); the last one sets the status to `complete` (`repeatSeriesEnds`) even when the job was paused or the run failed.
  Skipped runs do not count; a run skipped for the per-user limit moves the stored next run to the next slot (`passOverSkippedRepeatRun`).
  The schedule-error pause and its cleanup apply to every type but `at`, and the congestion bucket uses the interval.
- **Stopped runs:** the thread's Stop cancels a scheduled run's turn (ADR 0x039).
  The run returns an error wrapping `agent.ErrTurnStopped`, which `runStopped` tells apart: `last_error` reads `StoppedRunText`, no failure message is posted to the thread, a one-off job ends `complete` rather than `failed`, and the run counts as `stopped`.
  A run cancelled for any other reason (a worker shutting down) carries plain `context.Canceled` and is recorded as a failure.
- **Job parameters (ADR 0x044):** the run sends the prompt rendered with the job's parameter values (`params.Render`), and the reply's `job_run` records that rendered prompt.
  A job whose values are missing is skipped with outcome `skipped_needs_values`; saves keep an active job's values complete, so this only guards races and hand-run paused jobs, which the API already refuses.
  `needs_values` jobs are never scheduled, like every non-active status.
- **Which job a reply came from:** the run's context carries the job's id, title and prompt (`models.WithJobRun`), which the agent records on the run's ticket and its reply as `job_run` (ADR 0x040).
- **MVP note:** `Config.EnableAgentJobsScheduler` gates whether the scheduler runs at all.

## Testing

- `run_claim_test.go` — the run claim: shared by two managers over one store, per job, a lapsed claim taken over, renewal during a long run, a run without the claim skipped before it loads the job, and Run now refused up front while the job is running.
- `run_limit_test.go` — whole runs over the real datastore with a scripted agent: every outcome counts once, deferred retries, duplicate dispatch, concurrent runs on two instances, crashed runs, plan refusals, running jobs kept apart from the rate, and the diagnostic log.
- `account_access_test.go` — a run whose account is refused or could not be checked leaves no trace, whether the scheduler or the agent finds out, and a one-off job that could not be checked runs later.
- `run_now_test.go` — manual runs: accepted on a follower, refused with `ErrSchedulerNotActive` only when not running, a rate-limited run is a `*RunLimitError` (never `ErrSchedulerNotActive`), reset-time arithmetic.
- `manager_test.go`, `job_test.go` — scheduling and execution behavior with fakes/mocks; `job_test.go` also covers the last error a stopped run records.
- `timezone_test.go` — following the user's timezone, the no-rerun guard (west, east, hourly), the eastbound catch-up (early and late sign-in, hourly), the fingerprint, and storing the next run on reconcile.
- `repeat_test.go` — repeat jobs: status after each run, the next run recorded, counting to completion through a real execute, Run now finishing a paused series, the fingerprint, the trigger, the congestion bucket and the skipped-run pass-over.
- `plan_test.go` — skipped runs: the reason stored, one notice per pause, the plan's interval, and one-off jobs failing.
- `moderation_test.go` — runs content moderation refuses, over the real datastore: blocked, held back and unchecked, on repeating, one-off and hand-run jobs.
- `metrics_test.go` — run outcomes (overlap, inactive, load failure, chat resolve failure, congestion skip and defer) and lateness rules, via `telemetrytest.UseGlobal` (not parallel).

## Related documentation

- [Architecture summary](../../../docs/ARCHITECTURE_SUMMARY.md); [ADR 0x054](../../../docs/adr/0x054-jobs-follow-user-timezone.md) (jobs that follow the user's timezone); [`internal/server`](../../server/_PACKAGE_SUMMARY.md) for scheduler-related config flags.
