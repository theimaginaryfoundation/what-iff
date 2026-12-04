# ADR 0x057: Chat-first onboarding with a starter personality

- **Status:** Proposed
- **Date:** 2026-12-04
- **Deciders:** What Iff maintainers

## Context

A new account used to start on a setup screen.
`personalitySetupGuard` sent an account with no personality to the create-your-first-personality wizard, and only after finishing it did the person reach a chat.
That puts a form between someone and the thing they came for, and it asks them to design a companion before they know what the app can do.

The agent can now create and edit personalities itself (`create_personality` / `update_personality`, behind the approval gate).
So the setup conversation can happen in a chat, with a personality that is already there.

We want new people in a conversation on their first screen, with a few low-effort ways to start, and a companion of their own to come out of that conversation only if they want one.

## Decision

### 1. A starter personality, installed once, for new accounts only

Each new account gets one starter personality, made its default personality.
The built-in starter is **Eddy**, a river-otter companion for everyday life: warm, honest about what it does and doesn't know, light on lectures, and careful with memory.
Its name, accent and prompt live in one file, `internal/onboarding/starter_personality.go`.

Installing is done by `internal/onboarding`'s `Provisioner`, which runs from a new post-commit hook (`datastore.OnUserProvisioned`):

- **New accounts only.** The hook runs where an account is created, so existing accounts are never backfilled.
- **Once per account.** A conditional update on `user_preferences.starter_provisioned_at` claims onboarding before anything is installed. A retried hook or two racing requests claim nothing, and deleting the starter never brings it back.
- **Recorded.** The installed personality is stored as `user_preferences.starter_personality_id` (read-only in the API) and the outcome goes to the audit log under category `onboarding`.
- **Never fatal.** The hook is best-effort, unlike the in-transaction `userCreatedTxHook`: an error or panic is logged and signup carries on. It survives the client hanging up (`context.WithoutCancel`) and is bounded by a 15s timeout, so the first request after signup already sees the starter.

### 2. Where the starter comes from is a seam

`onboarding.SetSource(Source)` lets a build supply its own starter, for example a published personality listing an operator picks.
The provisioner gives the source two thirds of the timeout.
If the source is not configured, fails, panics or installs nothing, the built-in starter is installed instead, so a new account always ends up with one.

`STARTER_PERSONALITY` controls whether any of this runs:

| Value | Behaviour |
|---|---|
| unset | Install only when the build links a source. The open-source build links none, so nothing changes. |
| `builtin` | Always install; the built-in starter when no source is linked. |
| `off` | Never install. |

### 3. The app opens the first thread, not the server

On bare `/chat` with nothing to return to, an account that has a `starter_personality_id` and no threads gets a "Welcome" thread with the starter, and the app opens it (`IntroChatService`).
The server never creates a chat during signup, so a thread never exists before the account has a model it can use (relevant where people bring their own keys).
A short `localStorage` lease stops a second tab or a reload from creating a second Welcome thread.

### 4. Breadcrumbs instead of a greeting

An empty thread whose personality is the account's starter shows a static welcome line and starter chips: **Show me around**, **Make me a personality**, **Help me with a project**, **Surprise me**.
Each chip sends one ordinary message.
The welcome line is static text, not a generated greeting, so opening the thread costs nothing.
While the account still needs a provider key or a default model, the chips are disabled with a hint.

`IntroStartersComponent` takes its starters as data, so a personality could carry its own list later.

### 5. The wizard stays, off the first-run path

The personality wizard and `personalitySetupGuard` are unchanged.
An account with no personality at all still goes to the wizard, which is still the path whenever no starter was installed, and the wizard stays reachable from the Personalities page.
A person who wants their own companion can ask the starter (the **Make me a personality** chip), which uses `create_personality` through the approval gate.

## Consequences

- New people reach a conversation on their first screen; the setup decision becomes optional and conversational.
- Every new account carries one more personality. People who don't want it delete it, and it stays deleted.
- Signup can take up to 15s longer on the request that creates the account, in the worst case where the source is slow.
- Other requests in flight at the moment an account is created can see the account before its starter exists. The first-run steps that come before `/chat` normally cover this; if not, the person sees the old flow.
- The open-source build is unchanged by default; deployments opt in with `STARTER_PERSONALITY=builtin` or by linking a source.
- Two nullable columns on `user_preferences`; ent auto-migrate adds them.

## Alternatives considered

- **Backfill existing accounts.** Rejected: existing accounts already have personalities and habits, and a new default appearing would be a surprise.
- **Create the Welcome thread server-side at signup.** Rejected: it can exist before the account has a usable model, and it would need its own once-only bookkeeping.
- **A generated first greeting** (`?welcome=true`). Rejected for the intro: it costs a model call on every new account before the person has said anything; the static line and chips do the same job.
- **Replace the wizard.** Rejected for now: it is still the path when no starter is installed, and some people prefer a form.
- **A per-personality tool allowlist for the starter.** Not needed: `create_personality` is already offered by default (loadable, approval-gated).

## Open questions

- Should the open-source default flip to `builtin` now that Eddy's prompt is real? Doing so changes the first-run e2e journeys and visual baselines.
- Per-personality starter chips: add a field to personalities, or keep the intro list only?
- Wording pass on the chips, the welcome line and the "Welcome" thread name.
