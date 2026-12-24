# Package: `internal/attemptlimit`

## Role

Limits how often something may be tried, such as a password.

## Responsibilities

- **`Limiter`:** `Take(key)` counts one attempt, or says how long to wait when the key has used up its window; `GiveBack(key)` undoes one that turns out not to count.
  A key's window starts with its first attempt.

## Dependencies

- **Inbound:** `internal/handlers/user` limits failed sign-ins and registrations, and `internal/reauth` refused confirmations by an account's owner.
- **Outbound:** none.

## Non-obvious decisions

- An attempt is counted as it starts and given back if it does not count, so that many at once cannot slip through before the first one fails.
- The counts are in memory: each server process counts on its own, and a restart forgets them.
- A limiter keeps at most 10,000 keys; when it is full it drops the windows that have ended, and any one if none has.

## Testing

- `attemptlimit_test.go` — windows per key, giving an attempt back, and the bound on memory.

## Related documentation

- [`internal/handlers/user`](../handlers/user/_PACKAGE_SUMMARY.md)
- [`internal/reauth`](../reauth/_PACKAGE_SUMMARY.md)
