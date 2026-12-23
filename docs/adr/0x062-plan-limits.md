# ADR 0x062: What an account's plan allows

- **Status:** Proposed
- **Date:** 2026-12-16
- **Deciders:** What Iff maintainers
- **Builds on:** the error codes (`internal/models/error.go`), `internal/metering`
- **PR:** see the pull request that adds this file

## Context

A deployment that offers plans needs three answers the core cannot give today: which models a plan includes, the best image quality it renders, and how often its scheduled jobs may run.

`internal/metering` answers a different question: is there credit left for this turn.
A refusal there ends when credits return, so "wait" is good advice.
A plan limit does not end by waiting; the user needs another model or another plan.
`internal/featuregate` turns a whole feature on or off, which is too coarse for "models up to this tier".

Two more gaps sit next to it:

- A scheduled job whose account is out of credits failed on every run, each time with an error message in its thread.
  A job that runs hourly could do that for weeks.
- A build that limits accounts needs to know about the request that creates one, and to refuse it in words the person can act on.
  Accounts are created inside a datastore transaction, where there is no request and every error became a generic 500.

## Decision

### 1. A small contract: `internal/planlimits`

`Limits` has three fields, and the zero value allows everything:

| Field | Meaning |
|---|---|
| `MaxModelTier` | the highest model tier included |
| `MaxImageQuality` | the highest quality an image is rendered at |
| `MinJobInterval` | the shortest time between two scheduled runs of one job |

A linked build supplies a `Provider` through `planlimits.New`, as `metering.New` does.
With none linked, `planlimits.For` returns the zero `Limits`, so the open-source build has no limits and no new configuration.
The core knows nothing about plan names, prices or how to upgrade.

### 2. Where each limit applies

- **Models** are checked where a turn's model is resolved, so every way of starting a turn is covered: chat, retry, webhook, relay, scheduled job and one-off completion.
  A subagent whose model is not included answers its parent with the reason instead of running.
- **A model on the account's own provider connection is always allowed.**
  It runs on the owner's key.
- **Image quality is lowered, not refused.**
  The tool's result says so, so the model can tell the user instead of claiming the quality it asked for.
  Where accounts bring their own provider keys, the image is made on the owner's key and no limit applies.
- **Job frequency is checked when a schedule is saved**, and again when a run is due, for jobs saved on a plan that allowed more.
  Only a job whose own schedule is too frequent is slowed.
- **Run now is not limited by the interval, on purpose.**
  It is one run the user asked for; it still needs credits and still counts towards the limit on runs in a short window.

Refusals are `403 model_not_in_plan` and `403 job_interval_not_in_plan`.
They are not `429`, because a client that retries later gets the same answer.
When the plan cannot be looked up the answer is `503`, never "not on your plan".

### 3. Models stay in the list, marked `locked`

`GET /model` keeps a model the plan does not include and sets `locked: true`.
Hiding it would make a model vanish from a thread that uses it after a plan change, with no explanation.

The web app shows locked models with an info icon and does not select them.
What it says about getting one comes from `PlanUpsell` (`core/plan/plan-upsell.ts`), provided in `extensions/plan-upsell.providers.ts`, so a build can name its own plans.
The server enforces the limit whatever a client shows.

### 4. A run the plan or credits refuse is skipped, not failed

The job stays active, the run is not counted, and the next run is scheduled as usual.
`last_error` keeps the reason, starting with `Paused: ` or `Slowed: `, until a run works.
The owner gets one message in the job's thread when the reason is new.

The out-of-credits reason contains the date credits return (`metering.ResetReporter`, optional for a meter).
So the same pause is announced once, and running out again in a later month is announced again.

A one-off job has no later run, so it fails as before.

### 5. Sign-up checks

`internal/signuprequest` puts the creating request's addresses, device id and whether the email is confirmed on the context.
`userCreatedTxHook` can read them and return a `datastore.SignupRefusedError`, which rolls the account back and is answered with `403` and the error's own code and message.

The core records none of this and has no checks of its own.
The only change for a build without a hook is that CORS allows the `X-Device-Id` header.

## Consequences

- The open-source build behaves as before: it links no provider, no meter and no sign-up checks.
- A plan lookup happens on each turn and each due job.
  A provider should answer from the account row it already has.
- If the plan cannot be looked up, turns are refused with a retryable error, while a due job's interval check lets the run through.
- A new way to run a model must resolve it through the same code, or call `planlimits.CheckModel`.

## Alternatives considered

- **Extend `metering.Decision`.**
  It would tie a lasting limit to a check that runs only when credits are spent, and to one error code whose advice is "wait".
- **Answer `429 quota_exceeded` for everything.**
  Clients could not tell "wait" from "choose another model".
- **Hide models that are not included.**
  Rejected for the reason in section 3.
- **Pause the job (status `paused`) when credits run out.**
  It would look like a pause by the user, and something would have to resume it.
