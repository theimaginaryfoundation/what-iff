# Package: `internal/bearerchallenge`

## Role

Reads the Bearer challenge in a `WWW-Authenticate` header (RFC 6750, RFC 9110 §11.6.1).

## Responsibilities

- `Params(header)` finds the Bearer challenge among a header's challenges and returns its auth-params, keys lowercased; false when there is none.
  Values may be quoted (with backslash escapes) or bare, and reading stops at the next challenge's scheme.

## Dependencies

- **Inbound:** `internal/mcpoauth` (a 401's `resource_metadata` and `scope` during discovery) and `internal/agent/mcpclient` (a 403's `insufficient_scope` and `scope` for step-up authorization).
- **Outbound:** standard library only.

## Non-obvious decisions

- It is its own package because `mcpoauth` imports `mcpclient`, so the client can't use a parser that lives in `mcpoauth`.

## Testing

- `bearerchallenge_test.go` covers quoted and bare values, a Bearer challenge after another scheme, escapes, a bare `Bearer`, and headers with no Bearer challenge.
