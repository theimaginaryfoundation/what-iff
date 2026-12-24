# Package: `internal/mcpoauth`

## Role

OAuth for remote MCP connectors: starting and finishing a sign-in, refreshing tokens (`Sweeper`), and, since issue #517, reading a server's sign-in settings from the server itself and getting a client for it.

## Responsibilities

- **`service.go`:** `StartAuth` builds the authorization URL (PKCE S256, `resource` for a discovered connector); `SignInPageURL` is where the callback sends the browser; `FinishSignIn` checks `iss` against a discovered connector's issuer (RFC 9207), exchanges the code and stores the tokens; `RefreshDueConnectors` refreshes tokens before they expire.
- **`discovery.go`:** `Discover` follows the MCP authorization spec: an unauthenticated `initialize` for the 401 `WWW-Authenticate` challenge (`resource_metadata`, `scope`, read with `internal/bearerchallenge`), Protected Resource Metadata (RFC 9728) from the challenge or the well-known addresses (path-inserted, then root), then the authorization server's metadata (RFC 8414, then OpenID Connect, in the spec's order).
  A server without Protected Resource Metadata is read as its own authorization server (the spec's first version).
- **`register.go`:** `Register` gets a client in the spec's order: a Client ID Metadata Document (this deployment's document URL as the client ID, served by the handler) where the server takes one, else Dynamic Client Registration (RFC 7591).
  `AutoConfigure` = discover + register (or the person's own client ID, or the dynamic client the connector already has at the same issuer, so saving again doesn't orphan it or sign the connector out); `AutoConfig.Apply` writes the settings onto a connector.
  Dynamic registration asks for the token endpoint authentication the server advertises (`none`, then `client_secret_post`, then `client_secret_basic`) and stores the one granted; the token request sends a `client_secret_basic` client's credentials with HTTP Basic.

## Dependencies

- **Inbound:** `internal/server` (wiring), `internal/handlers/mcpserver`.
- **Outbound:** `internal/datastore` (via `Store`), `internal/models`, `internal/netguard`, `internal/agent/mcpclient` (protocol version only).

## Non-obvious decisions

- **Only the person who started a sign-in can finish it.**
  The callback's request carries no account, and its `state` says who started the sign-in, not who approved it, so the callback stores nothing: it passes the provider's answer to the web app's `/connector-sign-in` page.
  The page calls `FinishSignIn` with a session, and another account is refused without using the sign-in up.
  The answer travels in the page's fragment, as one base64url value, always to that page whatever `redirect_after` says.
- Finishing a sign-in does not stop when the browser's connection drops, because the provider takes a code only once.
  Whoever started it can ask again and learns how it went: signed in, still being finished (`ErrSignInUnderWay`, for at most `FinishSignInLimit`), or not finished.
- A sign-in belongs to the connector as it was when it began: moving the connector to another server or client ends sign-ins under way, and tokens that arrive later are not saved (`MCPOAuthTokenSet.IssuedFor`).
- **Every discovery and registration request goes through `discoveryClient`**, never the credential transport: public addresses only (`netguard.Control`, checked at dial time so DNS rebinding can't reach internal hosts; loopback too with `MCP_ALLOW_LOCALHOST_CONNECTIONS`), https only (plain http only to loopback, and only with `MCP_ALLOW_LOCALHOST_CONNECTIONS`), short timeouts, 256 KB bodies, at most 3 redirects.
  The addresses come from what a person typed and what remote documents name.
- **Refused, per the spec:** authorization server metadata whose `issuer` isn't exactly the issuer asked for; a server whose metadata doesn't list `S256` in `code_challenge_methods_supported`; Protected Resource Metadata with no `resource`, or whose `resource` is another origin (or not a parent path of the server URL).
  A parent path is accepted on purpose and becomes the token's audience, within the same origin.
- **Scopes:** the challenge's `scope` wins over `scopes_supported`; `offline_access` is added only where the authorization server lists it (so refresh tokens can be issued).
- **`resource` (RFC 8707)** is sent on authorize, code exchange and refresh only for discovered connectors; connectors whose settings were typed in are unchanged (some non-MCP providers reject an unknown `resource`).
- **The metadata document needs a public https URL:** `Config.ClientMetadataURL`, else beside an https callback (`.../oauth/callback` → `.../oauth/client-metadata.json`).
  With an http (localhost) callback there is none and dynamic registration is used.
- Tokens belong to one client at one issuer: the datastore clears them when a connector's client ID, issuer or token URL changes.

- Every app instance runs a `Sweeper`, and an advisory lock (`RefreshLockKey`) lets one sweep at a time: a refresh token often works only once, and a strict provider ends the sign-in when it sees one twice.
  Where the database has no advisory locks (SQLite) the sweep runs without.
- A turn that finds the access token expired or refused marks a connector that has a refresh token `refresh_failed`, not `invalid` (`discoveryFailureStatus` in `internal/agent`): the sweep refreshes the first and leaves the second to the person.
  When the MCP server refuses the refreshed token as well, the connector becomes `invalid`: new tokens do not help, and only a new sign-in can.
- Only a refusal ends a sign-in: an OAuth error, or a 400 or 401, from the sign-in server, `MCP_OAUTH_MAX_FAILURES` times in a row (`isRefusal`).
  A connector without a valid token address counts as refused, since there is nobody to ask.
  Anything else (no connection, a timeout, 5xx, 429, a page that is not JSON) leaves the connector `refresh_failed` and is tried again after a pause that doubles up to half an hour (`refreshRetryDelay`), however long the outage lasts.
- A saved token that cannot be decrypted ends no sign-in either: the refresh is put off like in an outage, and a turn keeps the connector's status, so the connector recovers when the app has the right encryption secret again.
- A first sign-in whose code exchange fails leaves the connector `invalid`, since no sweep can finish it; a failed repeat sign-in changes nothing, as the earlier tokens may still work.
- A refresh that is under way when the app stops is finished, as its answer may hold the only working refresh token, and no other one is started; the server waits a few seconds for it.
- A refresh is saved, or recorded as failed, only while the connector still has the sign-in it was made for (its refresh token and the time of the sign-in), so a sign-in that happens meanwhile is kept.

## Testing

- `service_test.go` (start, what the callback passes on, who can finish); `refresh_test.go` (which failures end a sign-in, retries, sign-ins during a sweep); `discovery_test.go` (discovery order, issuer/PKCE/resource checks, legacy servers, internal-address refusal, challenge parsing, registration, `resource` and `iss` handling) against `httptest` servers on loopback.

## Related documentation

- MCP authorization spec (2026-07-28): authorization server discovery, client registration, security considerations. Issue #517.
