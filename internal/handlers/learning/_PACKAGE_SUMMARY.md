# Package: `internal/handlers/learning`

## Role
Serves learning center progress (ADR 0x068) over HTTP.

## Responsibilities
- `GET /learning` answers `learning.Progress`: the finished lessons and the credits each lesson still pays.
- `POST /learning/complete` (`{lesson_id}`) records a finished lesson and answers `learning.Completion`: the progress with `granted_credits`.
  A missing or malformed id is a 400, and so is one lesson more than an account can finish.

## Dependencies
- **Inbound:** `internal/server` mounts it on the authenticated router.
- **Outbound:** `internal/learning` (through the `Service` interface), `internal/handlers/handlerutils`, `internal/middleware`.

## Non-obvious decisions
- Thin: every rule lives in `internal/learning`; the handler only maps its errors to status codes.
- The lesson id travels in the body, not the path.

## Testing
- `handler_test.go`: both routes' JSON, each error's status code, and unauthenticated calls.
