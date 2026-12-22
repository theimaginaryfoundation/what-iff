# Package: `internal/signup`

## Role

Decides who may create an account on a deployment.

## Responsibilities

- **`Policy`:** the email domains that may sign up (`SIGNUP_ALLOWED_DOMAINS`, comma-separated).
  The zero value accepts every address.
- **`ParseDomains`, `Allows`, `Check`:** read the setting, and test an address against it.
  Matching is exact and case-insensitive on the part after the last `@`; subdomains are not included.
  A domain must contain a dot, so single-label names (`localhost`, `corp`) are rejected.

## Dependencies

- **Inbound:** `internal/server` (config), `internal/handlers/user` (local registration), `internal/datastore` (accounts created for an external identity).
- **Outbound:** none.

## Non-obvious decisions

- Accounts for an external identity are created by code a build links in, so the datastore checks the policy as the user is saved (`internal/datastore/signup_policy.go`).
  A linked implementation gets the check without calling anything.
- The policy applies to new accounts only.
  Signing in to an existing account, or linking an existing local account to an external identity, is not a sign-up.
- An unreadable `SIGNUP_ALLOWED_DOMAINS` stops the server from starting rather than opening sign-ups.
- A refused sign-up answers 403 with the specific error code `signup_restricted` on both paths (local registration and external-identity provisioning).
  Clients branch on the code, not the message.
  A deployment that closes sign-up by other means can send the same code, so one client check covers both.
- It replaces `ALLOWED_EMAILS`, which matched exact addresses and was checked only on local registration.
  A deployment that still sets `ALLOWED_EMAILS` gets a warning at startup, and the variable has no effect.

## Testing

- `policy_test.go`: parsing, exact-domain matching, and the zero policy.
- `internal/server/config_test.go`, `internal/handlers/user/user_test.go`, `internal/datastore/signup_policy_test.go`.
