# Package: `internal/handlers/starters`

## Role
Serves new-account onboarding (ADR 0x057) over HTTP: the account's state with the starter catalogue, choosing a starter, and skipping.

## Responsibilities
- `GET /onboarding` answers `onboarding.State`: the status, the public catalogue while pending, and the chosen starter's chips.
- `POST /onboarding/choose` (`{option_id}`) installs the starter and answers `onboarding.Choice`.
  An unknown option is a 400, an account not pending a 409, no onboarding on this deployment a 404, and a failed install a 502 (the account may choose again).
- `POST /onboarding/skip` answers 204, or 409 when the account is not pending.

## Dependencies
- **Inbound:** `internal/server` mounts it on the authenticated router.
- **Outbound:** `internal/onboarding` (through the `Service` interface), `internal/handlers/handlerutils`, `internal/middleware`.

## Non-obvious decisions
- Thin: every rule lives in `internal/onboarding`; the handler only maps its errors to status codes.
- Named `starters`, not `onboarding`: a private build overlays its own `internal/handlers/onboarding` (account profile and terms), and an overlay file at the same path would replace this one.

## Testing
- `handler_test.go`: state, each choose error's status code, option-id trimming, skip.
