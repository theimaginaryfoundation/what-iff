# ADR 0x055: A content moderation seam in the turn loop

- **Status:** Accepted
- **Date:** 2026-12-03
- **Deciders:** What Iff maintainers

## Context

What Iff has relied on the model vendors' own safety systems.
A vendor that refuses a request returns an error the agent records as a safety violation event (`safety_violation.go`), and the user sees a fixed reply.
That only works when every model sits behind such a vendor.
Once accounts can reach any OpenAI-compatible endpoint through their own provider connections (ADR 0x027), some turns reach a model that filters nothing.

A deployment may therefore need a check of its own, run by What Iff, on every turn, whatever model answers.
What it checks for, which classifier it uses, and what happens to a repeat offender are policy, and policy differs between deployments.
The open-source build should not ship one.

## Decision

### 1. One seam, off by default

`agent.moderateTurnText` (in `internal/agent/moderation_seam.go`) is a function variable a build sets in `init()`, like the other agent seams.
Nil in this repository, so nothing is checked and no behaviour changes.

It receives a `ModerationCheck`: the stage (`input` or `output`), the turn path, the user, chat, user message and run, and the text.
It answers a `ModerationVerdict`: whether to block, the categories, and, for a build that counts them, the sender's strikes, the limit and whether the account is held back.
Only `Blocked` changes what the turn does; the rest is passed to the caller.

### 2. Where it runs

Input is checked as early as each path allows, so a blocked message costs nothing else:

| Path | When | Effect of a block |
|---|---|---|
| New send (`HandleUserMessage`) | before the message is stored | nothing stored, no run |
| Retry (`RetryUserChatMessage`) | before the run is created | no run |
| Regenerate (`RegenerateTurn`) | before any reply is taken back | the turn stays as it was |
| A run nothing checked first (`HandleUserMessageSync`, any later path) | as the run starts | the run fails |
| A run whose prompt is not stored as a message (`handleEphemeralPrompt`: a scheduled run, Run now, a webhook's `background` message, the welcome message) | when its turn in the thread comes, before the memory recall and the credit check | the run fails |

The paths that check before starting mark the message (`ChatMessage.ModerationChecked`, in memory only), so the run does not check it twice.
Only a person's text is checked.
The welcome message's prompt is written by the app, so its check carries an empty text: nothing in it can count against the person, and a build may still refuse an account it holds back.

The reply is checked, when the build wants it, with its final text before it is saved, on every model path (`finishGeneration`, the local-model path).
A blocked reply fails the run, and no partial reply is kept, nor the working notes and tool calls an Advanced run saved on its job (ADR 0x026).
Replies stream to the job's draft as they are generated, so a client following the draft may already have read part of it.
The output check keeps a reply out of the chat and its history, not off the wire.

### 3. What callers see

A block is a `*models.ContentBlockedError`, matched by `errors.Is(err, models.ErrContentBlocked)`.
A check that could not run, when the build refuses turns it cannot check, is `models.ErrModerationUnavailable`.
Whether to fail open or closed is the build's choice: to fail open, the seam returns an empty verdict instead of an error.

Two new error codes, both specific, so clients may branch on them:

- `content_blocked`: HTTP 451 on the routes that start a turn.
  `details` is `ContentBlockedDetails` `{stage, categories, strikes, strike_limit, suspended}`.
- `moderation_unavailable`: HTTP 503.

A run that fails either way records the code on its job (`error_code`).
The app's send and retry routes and the webhook user mode map both through `handlerutils.RespondIfModerationRefused`.
A webhook's `background` message is accepted first, so its refusal is on the job.

Agent jobs, in the scheduler (`internal/agentjobs/scheduler/moderation.go`):

- **Blocked:** the run failed.
  `last_error` and the message in the thread say so in plain words.
  A repeating job stays on, and its thread is told once rather than on every run.
  Runs its plan skips in between (ADR 0x062) leave the reason as it is.
- **The prompt could not be checked** (`agent.ErrPromptNotChecked`): the run did nothing, so it does not count.
  A repeating job skips the run and keeps its schedule.
  A one-off job is tried again after 5 and 10 minutes, and fails if the check is still unavailable.
  If it is moved to a later time meanwhile, it runs at that time instead.
  A run made by hand is skipped, and the job is left as it was, its next run included.
  So a one-off job that comes up while another run of it is still going is tried again 5 minutes later; by then that run has usually finished the job, and nothing happens.
- **The reply could not be checked:** the run failed, because the model and its tools already ran.

### 4. Not covered

- Images and other attachments are not passed to the check, only text.
- The web app has no dedicated handling for these codes, because nothing in this repository blocks.
- Agent-job prompts are checked when they run (as a run nothing checked first), not when they are saved.

## Consequences

- Moderation can be added to a deployment without touching the turn loop again.
- One check per turn is added to the latency of each path that sets the seam, and two when the reply is checked too.
- The vendor-refusal path (`handleSafetyViolation`) is unchanged and independent.
