# Package: `internal/backgroundpolicy`

## Role

Decides which models accounts and personalities may choose for background work where the deployment supplies the provider keys, and so pays for it (ADR 0x027 section 6).

## Responsibilities

- `Allows` is a seam a build links from an `init`; nil, the default, means the deployment alone chooses.
- `AccountsChoose` reports whether an account may choose at all, and `Check` whether it may choose a given model (`ErrModelNotAllowed`).

## Dependencies

- **Inbound:** `internal/agent` (at every utility call) and `internal/handlers/utilitymodel` (when a choice is saved or listed).
- **Outbound:** `internal/models`.

## Non-obvious decisions

- Where accounts bring their own keys, every model is allowed and `Allows` is never asked.
- A provider connection's model is never allowed where the deployment pays, whatever `Allows` says.
- The agent asks again at every call, so a model that is repriced or retired after it was chosen falls back to the next choice.

## Testing

- `backgroundpolicy_test.go`: who may choose, and what, with and without a policy.
