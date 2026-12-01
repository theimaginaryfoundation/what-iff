# Package: `internal/handlers/user`

## Role

HTTP API for **users** — profile, preferences, registration/login-adjacent flows, and invite handling per `user.go` and related files.

## Responsibilities

- **`Handler`:** `/api/...` user routes (exact paths in `user.go`); uses `internal/auth` and datastore.
- Registration validates signup policy before user creation: production rejects `+` email aliases, and a configured email allowlist (`ALLOWED_EMAILS`) applies in every environment — empty allowlist permits all emails.

## Dependencies

- **Inbound:** `internal/server`.
- **Outbound:** `internal/datastore`, `internal/auth`, `internal/models`, `mux`, `zap`.

## Non-obvious decisions

- Cognito vs legacy JWT flows — follow comments in middleware and this handler when changing auth.
- Production's plus-alias restriction is driven by `server.Config.Environment` (`ENV`, then `ENVIRONMENT`); the email allowlist is configured via `ALLOWED_EMAILS`.
  Both checks run before datastore/Stripe side effects.
- **Preferences report the deployment's image vendors.**
  `WithImageGenerationProviders` (set by `internal/server` from the key resolver, asked per request) is echoed as the read-only `image_generation_providers` on GET/PUT `/user/preferences`, so the settings UI offers only vendors the caller has a key for.
- **Account deletion purges stored files.**
  With a store from `WithFileStore`, `DeleteUser` removes everything under `users/{id}/` and the account's `exports/{id}/` bundles after the row delete (`storage.PurgeUserObjects`), best effort.
  With `WithAccountPurger` (the server always sets it), `DeleteUser` instead runs the full account purge of `internal/accountdeletion`, which also covers tables no cascade reaches.
  It is the immediate deletion, kept for test clean-up and API clients; the app's own flow is the scheduled one under `/api/account/deletion`.

## Testing

- `user_test.go` — selected HTTP behaviors.
- `preferences_test.go` — image vendor list on preference responses; an unknown `image_generation_provider` is a 400.

## Related documentation

- [Architecture summary](../../../docs/ARCHITECTURE_SUMMARY.md) — **HTTP Layer** and auth.
