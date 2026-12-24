# Package: `internal/handlers/mcpserver`

## Role

HTTP API for the MCP connector catalog — list/register user-owned connectors used by the first-party in-process MCP runtime.

## Responsibilities

- **`Handler`:** Registers `/mcp-servers` and backward-compatible **`/mcp-server`** (same routes on both). Handlers delegate to the `Provider` (datastore).

## Dependencies

- **Inbound:** `internal/server` (mount path may vary — check `server.go`).
- **Outbound:** `internal/datastore`, `internal/models`, `mux`.

## Non-obvious decisions

- Chat-level MCP association is under **`handlers/chat`**; this package is the global MCP server resource API.
- **`PUT/PATCH /mcp-servers/{id}`** accepts optional **`ritual_ids`**: omitted leaves ritual↔MCP edges unchanged; a JSON array (including `[]`) replaces the full set.
  Invalid or foreign ritual IDs return **400**.
- **`server_url`, `oauth_auth_url` and `oauth_token_url` must be public https addresses** (`validateMCPURL`), checked on create, on update when they change, and (`server_url`) on test-connection.
  With `MCP_ALLOW_LOCALHOST_CONNECTIONS`, loopback is also allowed, over http too; private ranges stay refused.
  `localhost` and names ending in `.localhost` count as loopback without a DNS lookup (RFC 6761 reserves them), and `isLocalhostName` matches nothing else.
  Documentation ranges (192.0.2.0/24, 198.51.100.0/24, 203.0.113.0/24, 2001:db8::/32) are refused too: nothing real is served there.
  The IP rule is `netguard.IsPublicIP`, the same predicate the client enforces at connect time, so a URL that saves is one the client will dial.
  A hostname is refused if any address it resolves to is non-public, even when others are public: the name points into an internal network, and whether it worked would depend on which answer the dialer tried first.
  This is the early, friendly error; the enforcement is the connect-time guard, which also covers DNS rebinding and connectors saved before the check existed (discovery marks those `invalid`).
- JSON bodies are read through `handlerutils.JSONBody` and the list through `PageSizeParam`, so one request can neither fill the server's memory nor load every connector.
- Runtime health fields (`status`, `status_reason`, `last_checked_at`, `last_healthy_at`, `tool_count`) are read-only from this handler and updated by runtime discovery/execution paths in `internal/agent`.
- **Connector settings (ADR 0x061, `connector_settings.go`):** `unattended_writes`, `views_disabled` and `custom_headers` on create and update; responses carry `custom_header_names` only.
  On update a header sent without a value keeps its saved value (matched case-insensitively), one left out is removed, and `null` or `[]` removes them all; validation is `models.ResolveMCPCustomHeaders`.
  A passing connection test marks the connector healthy only when what it tested is what is saved (`sameConnection`), and never clears `needs_more_access`, which waits for a sign-in.
- **A saved secret is only sent to the address it was saved for (`saved_secrets.go`):** the header token and custom header values belong to `server_url` (compared canonically, path included), the OAuth client secret to `oauth_token_url`.
  A connection test of another address leaves them out and asks for the token; an update that moves the connector answers 400 unless it brings them again or removes them.
  An update that overlapped with a move answers 409 and saves nothing (`datastore.ErrMCPServerMoved`).
  A secret the connector's auth mode does not use is removed on a move, so switching the mode later can't send it either.
- **OAuth set up from the URL (issue #517, `oauth_discovery.go`):** `POST /mcp-servers/oauth/discover` previews what an MCP server says about signing in; create/update with **`oauth_auto: true`** discovers it again and gets a client (`mcpoauth.AutoConfigure`), ignoring the endpoint, scope and PKCE fields.
  A discovered connector whose URL changes is discovered again; one whose endpoints or client ID are edited by hand becomes manual (`clearDiscovered`).
  Failures answer **422** with `mcp_oauth_not_required`, `mcp_oauth_client_id_required` or `mcp_oauth_discovery_failed`.
- The public **callback** only redirects to the web app's sign-in page with the provider's answer; it exchanges and stores nothing.
- **`POST /mcp-servers/oauth/finish`** (`FinishMCPServerOAuth`) is what that page calls: 403 for an account that did not start the sign-in, 409 while an earlier request is still finishing it, 400 for one that is unknown, expired or didn't work out.
  Asked again after a sign-in that worked, it answers success.
  On success it lists the connector's tools (`listToolsAfterSignIn`), so its tool count and status are current without a manual test.
  It waits for the listing at most 3 seconds (`signInListingWait`); a slower one finishes in the background.
  It extends its response deadline (`finishSignInWait`) to outlast a slow provider.
  `test-connection` tests a signed-in OAuth connector with its token, but only against its saved server URL (compared canonically): the token's audience is that server, so an edited, unsaved URL is answered "Authenticate first".
  Only a test of the saved connection (`sameConnection`) may renew an access token that stopped working, and not for an invalid or disabled connector, which needs the person.
- **`GET /mcp-servers/oauth/client-metadata.json`** is public (beside the callback): the Client ID Metadata Document authorization servers fetch.

## Testing

- `handler_test.go` — connection testing, OAuth start, and URL validation on create and update (`TestSavingMCPServerValidatesURLs`: private, CGNAT, NAT64, resolved hostnames, loopback with and without the flag, OAuth endpoints, and renaming a legacy connector).
- `saved_secrets_test.go` — which updates may keep a saved token, header value or client secret; `limits_test.go` — body and page limits.
- `oauth_discovery_test.go` — discovery, auto setup, the tool listing after a sign-in and the metadata document.
- `oauth_finish_test.go` — what the callback passes on, and who can finish a sign-in.

## Related documentation

- [Architecture summary](../../../docs/ARCHITECTURE_SUMMARY.md); agent `mcp_tools.go` for tool assembly.
