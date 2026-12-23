# Package: `internal/handlers/yearreview`

## Role
Serves "Your year" over HTTP: one person's year with their personalities, for the page at `/year/{year}`.

## Responsibilities
- `GET /user/year/{year}?tz=` answers `models.YearInReview` for the signed-in account.
  A bad `tz` is a 400, a year to come or a past year without messages a 404, and a year that takes longer than 15 seconds to add up a 503.

## Dependencies
- **Inbound:** `internal/server` mounts it on the authenticated router.
- **Outbound:** `internal/datastore` (`GetYearInReview`, through an interface), `internal/handlers/handlerutils`, `internal/middleware`.

## Non-obvious decisions
- Thin: what counts, the timezone and the sandbox rule live in `internal/datastore/year_review.go`.
- The answer is not cached here, and `Cache-Control: no-store` keeps it out of the browser's cache, so a deleted thread is gone from the page at once.

## Testing
- `handler_test.go`: the answer and its headers, each error's status code, and the time limit.
