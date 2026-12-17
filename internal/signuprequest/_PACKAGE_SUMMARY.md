# Package: `internal/signuprequest`

## Role

Carries facts about **the request that creates an account** to a build's sign-up checks ([ADR 0x062](../../docs/adr/0x062-plan-limits.md) §5).

## Responsibilities

- `With` puts an `Info` (remote address, `X-Forwarded-For` entries, `X-Device-Id`, whether the email is confirmed) on the context; `From` reads it.

## Dependencies

- **Inbound:** `internal/handlers/user` (registration) and `internal/middleware` (first external sign-in) set it; a `datastore` `userCreatedTxHook` may read it; `internal/server` allows the header in CORS.
- **Outbound:** standard library only.

## Non-obvious decisions

- The core records none of it and checks nothing.
- `X-Forwarded-For` entries are passed on as received, and a client can forge all but those its own proxy added; whoever reads them decides how many to trust.

## Testing

- `signuprequest_test.go` — header parsing and an absent request.
