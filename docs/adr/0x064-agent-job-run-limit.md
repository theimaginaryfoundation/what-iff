# ADR 0x064: The job run limit counts a run log, and is not the number of running jobs

- **Status:** Proposed
- **Date:** 2026-12-22
- **Deciders:** What Iff maintainers
- **Issue:** [what-iff#188](https://github.com/theimaginaryfoundation/what-iff/issues/188)
- **Changes:** [ADR 0x053](0x053-manual-job-runs-on-any-instance.md), section "Counting runs, not billing rows"
- **PR:** see the pull request that adds this file

## Context

A user may start 10 agent-job runs in any 30 minutes.
People reported meeting that limit with fewer than 10 jobs run.

The count came from billing usage events, through a hook only a build with metering links.
The open-source build linked nothing, so there the limit did nothing.
Counting billing rows also ties a scheduling rule to how a build records usage: a change to billing could change, or switch off, the limit.

### Why the limit could be met with fewer than 10 runs

- **Before [#427](https://github.com/theimaginaryfoundation/what-iff/issues/427):** every `job_run` billing row counted.
  An Advanced run writes one per step plus its final one, and `run_subagent` writes one from any turn, chat included.
  One Advanced run could use up the limit.
- **#427 fixed that** by grouping the rows by turn and leaving subagents out, but the symptom could still happen:
  - A run counted from its first billing row *inside* the window, not from its start.
    A long run that started before the window still took a slot, for as long as it went on.
  - A webhook's background message counted, as it should, but it is not on the jobs page and nothing said it counted.
    Three jobs and seven webhook messages meet the limit.
- **The opposite error existed too:** a run took no slot until its first model call was billed, so runs that started together could all pass the check, and a run that failed before that call never counted.

Deferred retries, skipped runs, duplicate dispatches and restarts did not use up the limit, before or after #427.

## Decision

### 1. One row per run that started

`agent_job_runs` has a row for each run: the user, the job (none for a webhook), what started it (`scheduled`, `manual` or `webhook`) and when.
It holds no content.

No existing table could hold this.
`agent_jobs` keeps only the last run.
`jobs` has an `agent_job_run` row for most runs, but as a queue ticket: the welcome message and synchronous user messages use the same type, and the row is written by the agent after the scheduler has decided, too late to reserve a slot.

### 2. What the limit is

| | |
|---|---|
| Unit | One run that started |
| Limit | 10 (`schedulerMaxExecutionsPerWindow`) |
| Window | Rolling 30 minutes (`schedulerExecutionWindow`), by the API server's clock in UTC; a run leaves it exactly 30 minutes after it started |
| Scope | The user: all of their jobs, threads and models together |

| Event | Counts? |
|---|---|
| Scheduled run, catch-up run after a timezone change, Run now | Yes, when the scheduler hands it to the agent |
| Webhook `background` message | Yes, when it is accepted; the limit never holds it back |
| Run that failed, was stopped or was cancelled, or whose process died | Yes: it started, and may have cost as much as one that worked |
| Run the plan or credits refused, or whose prompt content moderation could not check (ADR 0x055) | No: it did nothing, so its row is deleted |
| Deferred run | No; its retry counts once, if it runs |
| Skipped run: overlap, duplicate dispatch, inactive job, missing values, plan interval, over the limit | No |
| Run whose thread could not be created | No: it never reached the agent |
| Subagent call, Advanced step | No: part of a run |
| Webhook `user` message, Discord, Slack or Buzz message, welcome message | No: a chat turn |

### 3. The check and the row are one step

`Datastore.ReserveAgentJobRun` counts and inserts in one transaction, under a Postgres advisory lock for the user.
Runs that start at the same moment, on any instance, cannot share the last slot.
Run now also reads the window before it accepts a run, so most refusals are an immediate 429; the reservation has the last word.

A slot needs no release.
A run that dies keeps its row, which ages out like any other, so nothing can leak.

### 4. Old rows

A logged run deletes every user's rows older than a day, at most once every 10 minutes per instance.
The limit needs 30 minutes; the rest of the day is for looking into a run that was skipped.
Deleting a job keeps its rows, or deleting and recreating a job would reset the limit.
The account purge deletes them with the account.

### 5. Running at once is a different limit

- **Per job:** one run at a time, on all instances together, held by the run claim (ADR 0x053).
- **Per thread:** one turn at a time; a run waits its turn.
- **Per user:** none. A user may have any number of different jobs running at once.

A run that finishes in a second still counts for 30 minutes, and a run that takes an hour counts for only the first 30.
Neither number is used for the other.

### 6. What the logs show

Every decision writes one `agent job run limit` line: `decision` (`deferred`, `skipped`, `refused`, or `allowed` at debug level), `limit`, `runs_in_window` and its split into `runs_scheduled`, `runs_manual` and `runs_webhook`, `window_start`, `window_end`, `next_slot_at`, `scope`, `user_id`, `agent_job_id`, `source`, and `active_jobs`.
`active_jobs` is the user's jobs with a live run claim; when a run is being decided it includes that run's own job.
There are no prompts or titles in it.

The message a skipped scheduled run leaves in its thread now says that runs started by hand and webhook messages count too.

## Consequences

- The open-source build now enforces the limit.
  An install with a job every two minutes, say, will see runs skipped that used to run.
- The metering hooks `countRecentSuccessfulAgentJobExecutions` and `listRecentAgentJobExecutionTimes`, and the two `Datastore` methods over them, are gone.
  A build that assigns them must delete that file.
- The log starts empty, so the first 30 minutes after an upgrade count only runs made since.

## Alternatives considered

- **Keep the hooks and count usage events per person.** It would still count billing rows, and still do nothing in the open-source build.
- **Count the `agent_job_run` rows in `jobs`.** Needs a column to tell runs from other turns, and cannot reserve a slot.
- **Count a run when it finishes.** Runs that start together would all pass.
- **Leave webhook messages out.** They counted before, and each is a run the user's account pays for. Showing them in the log and the message explains the count without loosening the limit.
