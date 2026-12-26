# Package: `internal/middleware`

## Role

HTTP **middleware** for the API: authentication, role and webhook-scope checks, and request context (user id, role, timezone).

## Responsibilities

- **Auth (`auth.go`):** `AuthMiddleware` validates the bearer JWT, loads the user, and puts `UserIDKey`, `UserRoleKey` and `ClientTimezoneKey` on the request context.
  A build that links an `auth.ExternalAuthenticatorProvider` has that authenticator tried first; the JWT path is the fallback.
- **First sign-in from an external identity:** the user is provisioned through `Datastore.GetOrCreateExternalUser`; provisioning errors map to clear statuses (400 missing email or bad username, 409 email or username conflict).
  A new account outside the deployment's sign-up policy (`internal/signup`, `SIGNUP_ALLOWED_DOMAINS`) gets 403.
- **Account lock (`auth.go`):** an account scheduled for deletion (`users.deletion_scheduled_for`, `internal/accountdeletion`) gets `403 account_pending_deletion` on every authenticated route except `AccountLockExempt` ones: `/api/account/deletion/...`, `GET /api/user/profile`, `POST /api/user/refresh`, and the account export (`POST /api/account/export`, `GET /api/account/export/{id}`), so the owner can still take their data out.
  The check reads the user row the middleware already loads, so it costs no query; webhook-token auth refuses a locked account's tokens the same way.
- **Accounts a build refuses (`refuseAccount`):** `Datastore.CheckAccountAccess` is asked on every authenticated request and every webhook token, before the deletion lock.
  A refusal is 403 with the build's code and message; a check that failed is 503.
  No route is exempt, the account deletion and export routes included: the exemptions above belong to the deletion lock.
  A scheduled deletion still runs, and a build can schedule one for the account (`plugins.Deps.AccountDeletion`).
  Signing in and refreshing a token are public routes and still work, but the token opens nothing.
- **Webhook auth (`webhook_auth.go`):** `WebhookAuthMiddleware` authenticates static `wht_` bearer tokens and puts the owner, role, timezone, token id and the token's scopes (`WebhookScopesKey`) on the context.
  `RequireWebhookScope` then gates each webhook route on one scope and fails closed if no scopes are present.
- **Roles (`auth.go`):** `RequireRole` refuses a request whose user has none of the allowed roles.
- CORS, request metrics and tracing are not here: `internal/server` (`setupMiddleware`) owns them.

## Key types and entry points

| Symbol | Notes |
|--------|--------|
| Context keys | `UserIDKey`, `UserRoleKey`, `ClientTimezoneKey` — consumed by handlers and agent for ownership checks and timezone formatting; webhook requests add `WebhookTokenIDKey` and `WebhookScopesKey`. |
| `WebhookAuthMiddleware`, `RequireWebhookScope` | Authenticate a webhook token, then require a scope on a route. The 403 names the missing scope and is returned before any resource lookup. |
| `RequireRole` | Require one of the given roles on a route. |

## Dependencies

- **Inbound:** `internal/server` applies middleware to route trees.
- **Outbound:** `internal/auth`, `internal/datastore` (user/load where needed), `internal/handlers/handlerutils` (shared error envelope), `ent`, `zap`.

## Non-obvious decisions

- **Rejections use the shared error envelope, not `http.Error`.**
  Every middleware rejection goes through `handlerutils.RespondWithError`, so a client parsing the body does not have to special-case which layer refused it.
  This is why **`RequireRole` and `RequireWebhookScope` take a `*zap.Logger`**: the helper logs every error response, and a middleware rejection should be as visible as a handler one.
- **This package could not use `handlerutils` until the cycle was broken.**
  `handlerutils` imported `internal/agent` for one file-upload call (to OpenAI's Files API), and `agent` imports this package — so `middleware → handlerutils` closed a ring.
  That upload no longer exists, so `handlerutils` needs nothing from the agent layer and the shared helpers are reachable from here.

## Testing

- `auth_test.go` — `AuthMiddleware` and `OptionalAuthMiddleware` over an in-memory database: bad credentials, the context a signed-in user gets, the deletion lock, and an external provider (`auth.ExternalAuthenticatorProvider` is a package global, so these tests do not run in parallel); also `RequireRole` and which role counts when a user holds several.
- `auth_timezone_test.go` — timezone propagation behavior.
- `account_lock_test.go` — the pending-deletion lock and its exempt routes.
- `account_access_test.go` — a build's refusal and failed check for bearer, external, optional and webhook sign-in, on exempt routes too, over in-memory SQLite.
- `context_with_user_test.go` — building a user's context outside a request.
- `webhook_auth_test.go`, `webhook_scope_test.go` — webhook token authentication, scopes in the context, and scope enforcement including the fail-closed cases.

## Related documentation

- [Architecture summary](../../docs/ARCHITECTURE_SUMMARY.md) — **HTTP Layer** (middleware bullet).
