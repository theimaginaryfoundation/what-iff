# Package: `internal/planlimits`

## Role

The boundary between the core and **what an account's plan allows**: model tiers, image quality and how often scheduled jobs run ([ADR 0x062](../../docs/adr/0x062-plan-limits.md)).

## Responsibilities

- `Limits` holds the limits; the zero value allows everything.
- `Provider` answers an account's limits; a linked build sets `New` in its `init()`, and `internal/server` makes it `Active`.
- `For` looks limits up, and `CheckModel` refuses a model with `ErrModelNotInPlan`.

## Dependencies

- **Inbound:** `internal/agent` (turns, completions, subagents, images), `internal/agentjobs/schedule` and `scheduler`, `internal/handlers/model`, `internal/handlers/handlerutils` (`RespondIfPlanLimited`).
- **Outbound:** `internal/datastore` (factory signature) and `internal/models`.

## Non-obvious decisions

- No provider is linked in the open-source build, so it has no limits.
- It is not `metering` (a refusal there ends when credits return) and not `featuregate` (whole features on or off).
- `ErrUnavailable` means the plan could not be looked up; callers answer it as temporary, never as "not on your plan".
- A model on the account's own provider connection is always allowed.
- Image quality is not limited where accounts bring their own provider keys.
- A model with no row, or a tier nobody recognizes, is allowed only by a plan that includes every tier.
- A cap nobody recognizes is answered as `ErrUnavailable`, never as no limit.

## Testing

- `planlimits_test.go` — tiers, image quality, job intervals, own connections, and lookup failures.
