# Package: `internal/learning`

## Role
Learning center progress ([ADR 0x068](../../docs/adr/0x068-learning-center.md)): remembers which lessons an account finished and lets a build pay a reward for them.

## Responsibilities
- `Progress`: the account's finished lessons, oldest first, and the credits each lesson still pays it.
- `Complete`: checks the lesson id, records it once, and asks the linked rewarder to pay for it.

## Key types and entry points
- `NewService(store, logger)`; `Service.Progress`, `Service.Complete`.
- `Progress` and `Completion` are the API's JSON; `completed` and `rewards` are never null.
- `Store`: the two datastore methods the service needs.
- Seam: `SetRewarder(Rewarder)`, read on every call; nil unlinks it.
- Errors for callers: `ErrInvalidLessonID`, `ErrTooManyLessons`.

## Dependencies
- **Inbound:** `internal/server` (construction), `internal/handlers/learning` (HTTP); a build's plugin may link a rewarder.
- **Outbound:** none; `internal/datastore` satisfies `Store`.

## Non-obvious decisions
- The lesson catalogue lives in the web app and the server does not know it, so adding a lesson needs no server change.
  Any well-formed id is accepted; `MaxLessons` bounds what made-up ids can store.
  Calls at the same moment can end slightly over that cap.
- `Rewarder.Grant` runs on every completion call, not only the first, so a grant that failed is retried by repeating the call.
  The rewarder is therefore responsible for paying a lesson once.
- A rewarder that fails, panics or times out never fails the request: the completion is already saved, and the response says 0 credits or no rewards.
- `Grant` outlives a client that hangs up (`context.WithoutCancel`), within the same short timeout.
- `Offers` is read after `Grant`, so the response no longer offers what the call just paid.

## Testing
- `learning_test.go` (fake store): order, repeats, id validation, the cap, and a rewarder that pays, fails, panics or is absent.
- `internal/datastore/lesson_completions_test.go`: the insert that leaves an existing row alone.
- `internal/handlers/learning/handler_test.go`: routes, JSON and status codes.
