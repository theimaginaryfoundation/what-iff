# Package: `internal/agentjobs/schedule`

## Role

**Schedule parsing and normalization** for agent jobs: translate user-facing schedule strings into concrete run times and quartz/cron-like structures used by the scheduler.

## Responsibilities

- Parse schedule input, validate timezone and recurrence, compute `nextRunAt` (see `parse.go` and related).
- **How a recurring schedule reads in the timezone it runs in now (`timezone.go`, [ADR 0x054](../../../docs/adr/0x054-jobs-follow-user-timezone.md)):** `CronTrigger`, `NextRunAt`, `LostSlotOnMove` and `StoreNextRun`.
  They are pure and shared by the scheduler, the job handlers and the agent's job tools, so all of them compute the same next run.
  For a job that follows the user and has moved since it last ran, the trigger skips slots that already ran, but only before the job's next regular run in the zone it left (`nextRunInOldZone`), and fails instead of returning one if it cannot get past them.
  `StoreNextRun` leaves an unreadable schedule to the scheduler (which pauses the job and says why); only a failed write is an error.
  It stores the next run of cron and repeat jobs (on resume, and when the user's timezone changes for jobs that follow it).
- **A job that wasn't parsed here (`validate.go`):** `Validate` checks a stored schedule's timezone, shape and minimum interval, for jobs that arrive in an account import.
- **Repeat schedules (`repeat.go`, [ADR 0x060](../../../docs/adr/0x060-repeat-job-schedules.md)):** a job that runs `repeat_max_runs` times, `repeat_interval_minutes` apart, then completes.
  `ValidateRepeat` holds the bounds (5 minutes to 30 days; 1 to 1000 runs) and `RepeatFirstRun` the first run (one interval out by default, or a stated start, which may be up to 5 minutes past).
  Runs sit on a grid anchored at the stored `next_run_at`; `NextRunAt` returns the first slot after a given time, or nil once no runs are left.
  `RepeatTrigger` fires at the stored next run and then on the same grid, or one second from now when that run is already past, so a missed slot runs once without a burst.
  Repeat timing is plain UTC durations: the job's timezone only reads a stated start, and following the user does not apply.

## Dependencies

- **Inbound:** `internal/handlers/agentjob`, `internal/handlers/accountexport`, `internal/agent` (job tools), `internal/agentjobs/scheduler`.
- **Outbound:** `github.com/reugn/go-quartz` or related (see imports), `internal/models` schedule types.

## Non-obvious decisions

- **Schedule interpretation is a utility call:** `Parse` sends a `provider.UtilityRequest` on the simple role through a `provider.UtilityCaller` (the agent), which picks the model and its API.
- **The model reads, the server counts:** for a repeat schedule the interpreter returns only the interval, the count and an optional start; `Parse` validates them and works out the run times itself.
- **The plan's interval (ADR 0x062):** `Parse` also refuses a schedule that runs more often than `planlimits` allows, with a `planlimits.JobIntervalError`.
- **`AgentJobSchedulePreview.ScheduleUpdate`** turns a preview into the `models.AgentJobScheduleUpdate` that `UpdateAgentJobSchedule` saves, so the handler and the agent tool save the same fields.

## Testing

- `parse_test.go` — cron minimum-interval validation.
- `validate_test.go` — schedules an import accepts and refuses.
- `parse_plan_test.go` — the plan's interval for cron and repeat schedules.
- `parse_request_test.go` — `Parse` asks the simple role for the `AgentJobSchedule` structured output (recording `UtilityCaller`).
- `parse_repeat_test.go` — repeat schedules from the interpreter: the preview's runs, "starting now", bounds, a refusal passed on, and `ScheduleUpdate`.
- `repeat_test.go` — repeat bounds, first run, preview runs, next run on the grid (paused, missing fields, last run), timezone and DST neutrality, the trigger (grid, overdue, no anchor) and storing the next run on resume.

## Related documentation

- [Architecture summary](../../../docs/ARCHITECTURE_SUMMARY.md) — background jobs; [`internal/agentjobs/scheduler`](../scheduler/_PACKAGE_SUMMARY.md).
