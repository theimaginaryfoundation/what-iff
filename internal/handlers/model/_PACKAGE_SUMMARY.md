# Package: `internal/handlers/model`

## Role

HTTP API for **LLM model configuration** — which models users/chats can select, defaults, and provider metadata at `/api/model/...`.

## Responsibilities

- **`Handler`:** List/get/update model records per product rules (`handler.go`).

## Dependencies

- **Inbound:** `internal/server`.
- **Outbound:** `internal/datastore`, `internal/models`, `mux`.

## Non-obvious decisions

- Model defaults and allowed IDs interact with `internal/models/model_defaults.go` — update both when adding models.
- `ListModels` lists chat models only; `?kind=speech` or `?kind=transcription` lists the voice or dictation models the account can use instead (ADR 0x052), and nothing without an account.
- `ListModels` omits `subscription_tier` unless a meter is linked (`metering.Linked`): without one, tiers have no effect, and the app shows no Tier tab or badges.
- `ListModels` keeps a model the account's plan does not include and marks it `locked` (`internal/planlimits`, ADR 0x062); if the plan cannot be looked up, nothing is marked and sending still checks.

## Testing

- `handler_test.go` — the tier is omitted without a linked meter and sent with one (SQLite, models table only); models not on the plan are marked `locked`.

## Related documentation

- [Architecture summary](../../../docs/ARCHITECTURE_SUMMARY.md) — model entities.
