# ADR 0x053: Manual job runs on any instance, one run per job at a time

- **Status:** Accepted
- **Date:** 2026-11-03 (updated 2026-12-01: numbered 0x053, since 0x042 went to agent interaction; per-job run claim added)
- **Deciders:** What Iff maintainers
- **Changed by:** [ADR 0x064](0x064-agent-job-run-limit.md): the limit counts a log of runs that started, in every build, not billing rows; the check when a run executes no longer has a gap
- **Issue:** [what-iff#427](https://github.com/theimaginaryfoundation/what-iff/issues/427)
- **PR:** [what-iff#437](https://github.com/theimaginaryfoundation/what-iff/pull/437)

## Context

"Run now" on a scheduled job sometimes failed with `AgentJob scheduler is not active` (503).
The report guessed the job run limiter was behind it.
It was not: the limiter ran only after the request had been answered 202, and a refused run showed up later as a chat message or a silent five-minute deferral.

The 503 came from `Manager.RunAgentJobNow`, which refused unless this process had a quartz scheduler (`m.sched != nil`).
In distributed mode (`AGENTJOBS_SCHEDULER_DISTRIBUTED=true`) only the instance holding the Postgres advisory lock has one.
The hosted deployment runs at least two API tasks behind a load balancer, so a manual run that landed on a follower failed, about half the time with two tasks.
The same happened on any instance for the few seconds after leadership was lost and before it was won again.

A manual run never needed quartz.
It runs on its own goroutine through the datastore and the agent, and the per-chat turn gate (issue #254) orders turns across instances through the database.
The only quartz use on that path was deferring a run that hit the limit.

## Decision

### 1. Manual runs work on any running instance

The manager has a `running` flag: set by a successful `Start`, or for the whole of `Run` (leader or follower), and cleared by `Stop`.
`RunAgentJobNow` requires only that flag.
`ErrSchedulerNotActive`, and its 503, now means the manager is genuinely not running on that instance: never started, its start failed, or it is shutting down.
A deployment with the scheduler disabled still answers 503 "AgentJob scheduler is not enabled".

### 2. A manual run already over the limit is refused up front (best effort)

`RunAgentJobNow` applies the same per-user window as scheduled runs (10 per 30 minutes) before it starts the run.
Over the limit it returns a `*RunLimitError`, which the handler answers with 429 `job_run_limit_reached`.
The check is best effort: it counts runs that have recorded usage, not runs accepted and still executing, so several clicks at 9 can all be accepted.
Scheduled runs have the same gap, and the in-run congestion check still has the last word.
If the count cannot be read, the run is accepted and that in-run check decides: this is congestion control, not billing.
`details` carries `limit`, `window_seconds` and, when known, `retry_at`; `Retry-After` is set with it.
The web app shows "Job run limit reached — try again at <local time>", and the server's message (UTC) when there is no reset time.
Both round the time shown up to the next minute, so a retry at that time is past the reset, and add the date when the reset falls on another day; `retry_at` itself is exact.

The reset time is when enough counted events have aged out of the window for the count to drop below the limit.
It needs the events' times, so the datastore gained an optional hook, `ListRecentAgentJobExecutionTimes`.
It is nil in the open-source build (where the limiter is inert anyway) until an implementation is linked.
The reset time comes from the length of that list, so an implementation must list exactly the runs the count counts (grouped the same way; see "Counting runs, not billing rows").

### 3. Manual runs are never deferred

A manual run that loses the last slot to another run between the check and its execution is skipped with a chat message.
It is not deferred: deferring needs quartz, which a follower lacks, and would replay a run the user asked for now minutes later as a scheduled run, which skips a paused job.

### 4. One run per job at a time, across instances

Before this change every run went through the leader, so its in-memory overlap guard (`inFlight`) covered them all.
Now a follower's manual run could overlap the leader's scheduled run of the same job, or two clicks could land on two instances.
The turn gate only orders the two turns, so the job would run, and be billed, twice; and a job with no thread yet would get two, one of them orphaned.

So each run first claims its job in the datastore (`ClaimAgentJobRun`): one conditional UPDATE of `agent_jobs.run_claim_id` / `run_claimed_until`, which succeeds only when the job is unclaimed, its claim has lapsed, or the claim is the caller's own.
A run that cannot claim its job is skipped (`skipped_overlap`); one that cannot read the claim is skipped rather than risk running twice (`load_failed`).
A one-off job's scheduled run that is skipped this way is tried again 5 minutes later, since it has no later run (ADR 0x055).
The claim is a 5-minute lease, renewed every minute while the run executes and dropped when it ends (`ReleaseAgentJobRun`, conditional on the claim id), so a run whose instance dies holds the job for at most 5 minutes.
The job is loaded after the claim, so a thread made by the previous run is always seen and no second one is created.
Run now takes the claim before it answers, and passes it to the run. When the job is already running, here or on another instance, it answers 409 `job_already_running` ("This job is already running. Try again when it finishes.") instead of accepting a run that would be skipped without a word.
`inFlight` stays as a cheap first check within one instance.

Webhook-started runs, which never went through the scheduler's overlap guard, are unchanged.

## Alternatives considered

- **Keep manual runs leader-only and change only the message.** The failure would then be accurate but still happen on about half of all clicks.
- **Hand manual runs to the leader through the database** (a "run requested" column the leader's reconcile picks up). It keeps all execution on one instance, but needs a migration and adds up to the reconcile interval (30 s) of latency, for no ordering guarantee the turn gate does not already give.
- **A per-job Postgres advisory lock instead of the claim columns.** A session lock would hold a pooled connection for the whole run, which can wait minutes behind a busy chat, and it has no equivalent in the sqlite test datastore.
- **503 for a rate-limited run with a better message.** 429 is what the repo uses for every other per-user limit (memory and account export, chat quota).

## Consequences

- Two runs of one job never execute at once, on any instance: the second is skipped, as an overlapping scheduled run always was.
  A manual run skipped this way was still answered 202; the job's own run is already under way.
- `agent_jobs` gains two nullable columns (`run_claim_id`, `run_claimed_until`), applied by the normal auto-migration.
- The limit is read twice for a manual run (once to accept, once when it executes); the second read only matters in the race above.
- `ErrorCode` gains the specific code `job_run_limit_reached`.

## Counting runs, not billing rows

The window used to count the user's `job_run` usage events, which are billing rows, not runs.
An Advanced-loop job run records one per step plus its final one, and `run_subagent` records one from any turn, ordinary chat included.
So the limit could trip with visibly fewer than 10 job runs, which is what users saw alongside the follower 503s.

`CountRecentSuccessfulAgentJobExecutions` now promises one per run, and the reset-time hook (`ListRecentAgentJobExecutionTimes`) one start time per run.
The private overlay implements both by grouping `job_run` events by `metadata.turn_id` (an event without one is its own run) and leaving out `metadata.job_type = 'subagent'`.
A webhook-started run and a failed run that made model calls still count: each is a run.
A dedicated run log would be exact; grouping billing rows is close enough and needs no migration.

## Not done yet

- The job detail page still replaces the job view with any Run now error (pre-existing); the jobs list now shows it above the cards.
