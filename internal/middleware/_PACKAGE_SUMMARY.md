# Package: `internal/middleware`

## Role

HTTP **middleware** for the API: authentication, optional subscription gates, CORS, logging, and request context (user id, role, timezone, billing plan/status for downstream quota/accounting).

## Responsibilities

- **Auth (`auth.go`):** JWT/Cognito claim extraction (including API Gateway v2 context), validation, population of `UserIDKey`, `UserRoleKey`, `ClientTimezoneKey`, `UserPlanIDKey` on the request context.
  Paths for invite/login flows as implemented.
- **First sign-in from an external identity:** the user is provisioned through `Datastore.GetOrCreateExternalUser`; provisioning errors map to clear statuses (400 missing email or bad username, 409 email or username conflict).
  A new account outside the deployment's sign-up policy (`internal/signup`, `SIGNUP_ALLOWED_DOMAINS`) gets 403.
- **Account lock (`auth.go`):** an account scheduled for deletion (`users.deletion_scheduled_for`, `internal/accountdeletion`) gets `403 account_pending_deletion` on every authenticated route except `AccountLockExempt` ones: `/api/account/deletion/...`, `GET /api/user/profile`, `POST /api/user/refresh`, and the account export (`POST /api/account/export`, `GET /api/account/export/{id}`), so the owner can still take their data out.
  The check reads the user row the middleware already loads, so it costs no query; webhook-token auth refuses a locked account's tokens the same way.
- **Webhook auth (`webhook_auth.go`):** `WebhookAuthMiddleware` authenticates static `wht_` bearer tokens and puts the owner, role, timezone, token id and the token's scopes (`WebhookScopesKey`) on the context.
  `RequireWebhookScope` then gates each webhook route on one scope and fails closed if no scopes are present.
- **Subscriber access (`premium.go` — legacy filename):** `RequireActiveSubscription` / `HasActiveSubscription` gate routes that need an active Stripe subscription (`active`, `trialing`, `past_due`).
  Webhook-token requests are treated as pre-authorized.
- **CORS / logging:** Used from `internal/server` router setup.

## Key types and entry points

| Symbol | Notes |
|--------|--------|
| Context keys | `UserIDKey`, `UserRoleKey`, `ClientTimezoneKey`, `UserPlanIDKey`, `UserSubscriptionStatusKey` — consumed by handlers and agent for timezone formatting, quota, and billing/accounting context; webhook requests add `WebhookTokenIDKey` and `WebhookScopesKey`. |
| `WebhookAuthMiddleware`, `RequireWebhookScope` | Authenticate a webhook token, then require a scope on a route. The 403 names the missing scope and is returned before any resource lookup. |
| `RequireActiveSubscription` | Middleware for any remaining subscription-gated endpoints. |

## Dependencies

- **Inbound:** `internal/server` applies middleware to route trees.
- **Outbound:** `internal/auth`, `internal/datastore` (user/load where needed), `internal/handlers/handlerutils` (shared error envelope), `ent`, AWS Lambda API Gateway proxy types for JWT context, `zap`.

## Non-obvious decisions

- **Rejections use the shared error envelope, not `http.Error`.**
  Every middleware rejection goes through `handlerutils.RespondWithError`, so a client parsing the body does not have to special-case which layer refused it (ADR 0x020).
  This is why **`RequireRole`, `RequireActiveSubscription`, and `RequirePremiumPlan` all take a `*zap.Logger` as their first parameter**: the helper logs every error response, and a middleware rejection should be as visible as a handler one.
  Omitting it is a compile error rather than a silent loss of logging, so a new call site cannot get this wrong — but the parameter is easy to be surprised by, which is why all three are named here rather than described in general terms.
- **This package could not use `handlerutils` until the cycle was broken.**
  `handlerutils` imported `internal/agent` for one file-upload call (to OpenAI's Files API), and `agent` imports this package — so `middleware → handlerutils` closed a ring.
  That upload no longer exists, so `handlerutils` needs nothing from the agent layer and the shared helpers are reachable from here.
- **Cognito / API Gateway:** `tryExtractCognitoClaims` documents prerequisites (HTTP API v2, JWT authorizer, `ProxyWithContext`).
- **Billing context:** `auth.go` carries plan/subscription fields into request and async contexts for quota and accounting; agent tool availability no longer gates on a specific product/price ID.

## Testing

- `auth_timezone_test.go` — timezone propagation behavior.
- `premium_test.go` — premium middleware behavior.
- `webhook_auth_test.go`, `webhook_scope_test.go` — webhook token authentication, scopes in the context, and scope enforcement including the fail-closed cases.

## Related documentation

- [Architecture summary](../../docs/ARCHITECTURE_SUMMARY.md) — **HTTP Layer** (middleware bullet).
