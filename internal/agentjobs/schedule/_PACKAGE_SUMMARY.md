# Package: `internal/agentjobs/schedule`

## Role

**Schedule parsing and normalization** for agent jobs: translate user-facing schedule strings into concrete run times and quartz/cron-like structures used by the scheduler.

## Responsibilities

- Parse schedule input, validate timezone and recurrence, compute `nextRunAt` (see `parse.go` and related).
- **How a recurring schedule reads in the timezone it runs in now (`timezone.go`, [ADR 0x054](../../../docs/adr/0x054-jobs-follow-user-timezone.md)):** `CronTrigger`, `NextRunAt`, `LostSlotOnMove` and `StoreNextRun`.
  They are pure and shared by the scheduler, the job handlers and the agent's job tools, so all of them compute the same next run.
  For a job that follows the user and has moved since it last ran, the trigger skips slots that already ran, but only before the job's next regular run in the zone it left (`nextRunInOldZone`), and fails instead of returning one if it cannot get past them.
  `StoreNextRun` leaves an unreadable schedule to the scheduler (which pauses the job and says why); only a failed write is an error.

## Dependencies

- **Inbound:** `internal/handlers/agentjob`, `internal/agent` (job tools), `internal/agentjobs/scheduler`.
- **Outbound:** `github.com/reugn/go-quartz` or related (see imports), `internal/models` schedule types.

## Non-obvious decisions

- **Schedule interpretation is a utility call:** `Parse` sends a `provider.UtilityRequest` on the simple role through a `provider.UtilityCaller` (the agent), which picks the model and its API.

## Testing

- `parse_test.go` — cron minimum-interval validation.
- `parse_request_test.go` — `Parse` asks the simple role for the `AgentJobSchedule` structured output (recording `UtilityCaller`).

## Related documentation

- [Architecture summary](../../../docs/ARCHITECTURE_SUMMARY.md) — background jobs; [`internal/agentjobs/scheduler`](scheduler/_PACKAGE_SUMMARY.md).
