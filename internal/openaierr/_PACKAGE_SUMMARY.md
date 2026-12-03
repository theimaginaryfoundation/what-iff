# Package: `internal/openaierr`

## Role

Puts the provider's own error fields back into the text of openai-go errors, whose `Error()` is a bare status summary from v3.51 on.

## Responsibilities

- **`Fields`:** the `type`, `code`, `param` and `message` of the `*openai.Error` in an error's chain, as `{"error":{...}}` JSON.
- **`Text`:** an error's text with those fields appended when it lacks them; what matchers on provider wording read.
- **`WithDetail`:** the same as an error that unwraps to the original, for returning from provider call boundaries.

## Dependencies

- **Inbound:** `internal/agent/provider` (retry loop, Chat Completions, images, safety/context-overflow/summary-verification matchers), `internal/providerconnections` (connection-test errors, redacted after).
- **Outbound:** `github.com/openai/openai-go/v3` only.

## Non-obvious decisions

- Only the four parsed fields are restored, never the request URL or the raw body.
  The SDK dropped both from `Error()` because they can carry secrets (keys in URLs, echoed credentials).
- The fields are rendered in the body's own `{"error":{...}}` shape, so `extractJSONField` in the provider package reads them as it read the old raw body.
- `Text` and `WithDetail` are idempotent: a second pass over an already detailed error adds nothing, so layers can apply them without coordinating.
- Its own leaf package because `internal/providerconnections` deliberately does not import `internal/agent/provider`.

## Testing

- `openaierr_test.go` builds its errors with the SDK from a real HTTP response, so a change in how the SDK formats or parses errors fails here.

## Related documentation

- [Provider package summary](../agent/provider/_PACKAGE_SUMMARY.md) — where the matchers and call boundaries use it.
