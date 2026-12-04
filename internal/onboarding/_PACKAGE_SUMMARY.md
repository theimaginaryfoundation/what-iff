# Package: `internal/onboarding`

## Role
New-account onboarding: gives each brand-new account a starter ("guide") personality, made its default, so the app can open the first chat with it instead of a setup screen.

## Responsibilities
- Install one starter personality per new account, right after the account is committed, and make it the account's default personality.
- Prefer the build's linked `Source`; fall back to the built-in guide when the source is not configured, fails, panics or installs nothing.
- Record the outcome on the account's preferences (`starter_personality_id`) and in the audit log (category `onboarding`).

## Key types and entry points
- `NewProvisioner(store, logger, mode)` and `Provisioner.Provision(ctx, userID)`, registered in `internal/server` as a `datastore.UserProvisionedHook`.
- `Mode` / `ParseMode` (`STARTER_PERSONALITY`): `""` auto (only when a source is linked), `builtin`, `off`.
- `Source`, `SetSource`, `Installed`, `ErrSourceNotConfigured`: the seam a private build uses to install its own guide.
- `BuiltinStarter()` and the `BuiltinStarter*` constants in `starter_personality.go`: the built-in guide, whose prompt is a marked placeholder.

## Dependencies
- **Inbound:** `internal/server` (construction and hook registration); a build's plugin may call `SetSource`.
- **Outbound:** `internal/datastore` (`ClaimStarterProvisioning`, `CreatePersonality`, `SetDefaultPersonality`, `RecordStarterPersonality`), `internal/models`.

## Non-obvious decisions
- New accounts only: it runs from the post-commit provisioning hook, so existing accounts are never backfilled.
- One-time per account: `ClaimStarterProvisioning` sets `starter_provisioned_at` with a conditional update before anything is installed.
  A second run (a retried hook, two racing requests) claims nothing, and deleting the starter never brings it back.
- Best-effort and never fatal: it outlives a client that hangs up (`context.WithoutCancel`) but is bounded by `DefaultTimeout`, and the source gets two thirds of that so the fallback can still run.
- Off by default in a build without a source, so such deployments keep the create-your-first-personality flow until they opt in with `STARTER_PERSONALITY=builtin`.
- The app opens the intro thread itself (web `IntroChatService`): no chat is created server-side, so a thread never exists without a model the account can use.

## Testing
- `onboarding_test.go`: modes, the built-in install, once-per-account, source success, every fallback path, total failure, a failed claim and a cancelled request (fake store).
- `internal/datastore/user_provisioned_test.go`: hooks run after commit, in order, surviving a panic; the claim is one-time; the record and audit rows.
