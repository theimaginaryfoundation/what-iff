# Package: `internal/handlers/user`

## Role

HTTP API for **users** — profile, preferences, registration/login-adjacent flows, and invite handling per `user.go` and related files.

## Responsibilities

- **`Handler`:** `/api/...` user routes (exact paths in `user.go`); uses `internal/auth` and datastore.
- Registration validates signup policy before user creation: production rejects `+` email aliases, and the deployment's sign-up policy (`internal/signup`, `SIGNUP_ALLOWED_DOMAINS`) applies in every environment.
  An empty policy permits all emails.
- Registration needs a valid email address, and a password being set (registration and `PUT /user/password`) needs 8 characters and at most the 72 bytes bcrypt takes (`validEmail`, `password_rules.go`).
- Register, login and refresh are open to anyone, so they read at most 16 KiB of body (`maxAccountBodyBytes`); so do the profile and password routes beside them.

## Dependencies

- **Inbound:** `internal/server`.
- **Outbound:** `internal/datastore`, `internal/auth`, `internal/reauth`, `internal/attemptlimit`, `internal/models`, `mux`, `zap`.

## Non-obvious decisions

- Cognito vs legacy JWT flows — follow comments in middleware and this handler when changing auth.
- Production's plus-alias restriction is driven by `server.Config.Environment` (`ENV`); the sign-up policy comes from `server.Config.SignupPolicy` (`WithSignupPolicy`).
  The same policy is enforced for accounts provisioned from an external identity, in the datastore (`signup_policy.go`).
  Both checks run before datastore/Stripe side effects.
- **Failed sign-ins and registrations are limited per visitor address** (`signin_limit.go`), in memory: 10 failed sign-ins to one account and 100 in total per 15 minutes, and 20 registrations per hour, then 429 with `Retry-After`.
  Nothing is counted per account alone, as anyone could then keep an account's owner out, and nothing is limited until the deployment says how visitors reach it (`CLIENT_IP_HEADER`, `sharelink.Config.SignInVisitor`), as everyone could share one address.
- **Wrong current passwords are limited per account** on a password change and an email change, through the `reauth.Limited` given to `WithReauth`: 10 per 15 minutes, shared with the provider key and connection routes, then 429 with `Retry-After`.
  A wrong one is 403 `reauthentication_required`, not 401, which clients answer by refreshing the session and sending the request again.
  The caller is signed in, so this needs no visitor address and cannot keep the owner from signing in.
- **Preferences report the deployment's image vendors.**
  `WithImageGenerationProviders` (set by `internal/server` from the key resolver, asked per request) is echoed as the read-only `image_generation_providers` on GET/PUT `/user/preferences`, so the settings UI offers only vendors the caller has a key for.
- **Changing the account's email takes more than a session** (`email_change.go`): account exports and deletion codes are sent to it, so `PUT /user/profile` asks for the current password through `internal/reauth` when the address differs, and answers 403 `reauthentication_required` without it.
  An account whose sign-in an identity provider manages has no password and cannot change its email here.
  A handler built without `WithReauth` refuses every change.
- **Account deletion purges stored files.**
  With a store from `WithFileStore`, `DeleteUser` removes everything under `users/{id}/` and the account's `exports/{id}/` bundles after the row delete (`storage.PurgeUserObjects`), best effort.
  With `WithImmediateDeletion` (the server always sets it), `DeleteUser` instead runs `accountdeletion.Service.DeleteNow`: the full purge, which also covers tables no cascade reaches, and a tombstone.
  It is served only where `ENV=test` or `REGRESSION_MODE` is set (e2e clean-up) and answers 403 elsewhere; the app's own flow is the verified one under `/api/account/deletion`.

- **Current timezone is separate from the profile timezone.**
  `PUT /user/current-timezone` (`current_timezone.go`) stores the zone the web app's browser reports (`users.current_timezone`), writing only on a change, and answers with the resulting `CurrentTimezoneReport`.
  An optional `reported_at` says when the browser made the report; the datastore ignores one older than the last report applied (`SetUserCurrentTimezoneAt`).
  When the user's devices keep disagreeing, the datastore pauses following instead; the answer then carries `timezone_following_paused_at` (and `paused_now` on the report that paused it).
  `POST /user/current-timezone/resume` ends the pause.
  Jobs with `follow_user_timezone` run in it; the profile `timezone` is unchanged.
  It is best effort: Discord and webhooks never report one.

## Testing

- `email_test.go` — what counts as an email address (`validEmail`).
- `session_test.go` — refresh, registration and password change.
- `user_test.go` — selected HTTP behaviors.
- `user_status_test.go` — the status and message each account route gives for each store error, that a route acts on the signed-in user and not on an id in the body, and the usage periods.
- `signin_limit_test.go` — the sign-in and registration limits, and what they leave alone.
- `current_timezone_test.go` — current timezone reporting: valid, unknown, empty, bad body, no user, and passing `reported_at` through.
- `preferences_test.go` — image vendor list on preference responses; an unknown `image_generation_provider` or a default personality the user does not own is a 400.
- `email_change_test.go` — which email changes are allowed.

## Related documentation

- [Architecture summary](../../../docs/ARCHITECTURE_SUMMARY.md) — **HTTP Layer** and auth.
