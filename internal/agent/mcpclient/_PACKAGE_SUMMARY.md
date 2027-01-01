# Package: `internal/agent/mcpclient`

## Role

In-process MCP runtime client for connector tool discovery and invocation.

## Responsibilities

- Discover tools from user-owned MCP connectors over JSON-RPC/HTTP.
- Build stable internal tool names (`mcp__<connector>__<tool>`).
- Cache per-connector discovery manifests with TTL.
- Execute MCP `tools/call` requests and normalize output for agent tool results.
- Preserve `isError` and `structuredContent` alongside text and generated attachments (the client keeps what the server sent).
- Keep connector-level failures isolated so one unhealthy connector does not break others.
- Answer the server's own requests on a streamed reply (ADR 0x042, `server_requests.go`): `elicitation/create` through the `ElicitationHandler` on the context (`WithElicitationHandler`), `ping`, and -32601 for anything else.
- Serve MCP Apps (ADR 0x042, `apps.go`): keep tools' `_meta.ui` view and visibility, read a view (`ReadAppResource`), run a view's tool calls (`CallAppTool`; `CallReadOnlyAppTool` for a view saved on an unattended turn), and build its Content-Security-Policy (`AppContentSecurityPolicy`, `WithCSPMeta`).

## Key types and entry points

- `Client`: runtime client with cache and HTTP transport.
- `DiscoverTools`: resolves tool manifests for eligible connectors.
- `CallToolByFullNameWithSessionStateDetailed`: resolves connector/tool target and performs MCP invocation; the other `CallToolByFullName…` forms are shorthands the tests use.
- `CallToolResult`: detailed result with tool status, structured data, model-visible output, attachments, and `Err()` for tool-level failures.
- `ElicitationHandler` / `WithElicitationHandler`: how a caller lets a server ask the person mid-call; without one, an elicitation is cancelled.
- `New(httpClient, logger)`: a nil client means public addresses only (`netguard.NewHTTPClient(netguard.PublicOnlyControl, …)`), so a caller that forgets to pass one fails closed.
  The server passes one that also allows loopback when `MCP_ALLOW_LOCALHOST_CONNECTIONS` is set; tests pass a loopback client for their httptest servers.
- `TokenRenewer` / `WithTokenRenewer` (`renewal.go`): where the client gets another access token for an OAuth connector; the server passes `mcpoauth.Service.RenewAccessToken`.
- `RPCError`: a JSON-RPC error answer, with its code (a `-32042` URLElicitationRequiredError makes `tools/call` ask and retry once).
- `ToolReportedError`: the typed error `Err()` returns for a failure the server reported (`isError`).
  Callers distinguish it with `errors.As` from transport and protocol errors (the agent logs it at Warn, without its text).

## Dependencies

- **Inbound:** `internal/agent` (`mcp_tools.go`, tool dispatch path).
- **Outbound:** standard `net/http`, `encoding/json`, `internal/models`, `internal/netguard`, `internal/utils` (short error texts).

## Non-obvious decisions

- Connector addresses are checked at connect time, not only when saved (the client dials through a `netguard` Control hook): a name that resolves or is rebound to an internal address is refused on every request.
  Redirects are followed only within the same origin, so a bearer token or request body is never replayed to another host or downgraded to http.
- Discovery and execution use JSON-RPC method calls (`initialize`, `tools/list`, `tools/call`) with best-effort `notifications/initialized`.
- `tools/list` follows `nextCursor` until there is none or it repeats, at most `maxToolListPages` pages and `maxListedTools` tools; hitting a cap is logged.
- References inside a tool's schema (`$ref` to `$defs`) are written out when tools are listed (`schemaForModel`), because the model is sent the properties without the definitions.
  A definition that contains itself is written out once, and the total is bounded.
  A list that does not say what it holds gets an empty `items`, which means the same and which some model APIs insist on.
- A tool's full name is at most 64 characters, the shortest limit among the model APIs (`toolFullNames`).
  A longer name, and every name that another tool's also turns into (`issue.get` and `issue_get`), ends in a hash of the tool's own name.
  A repeated name is offered once: the model APIs refuse a request with two tools of one name.
- Tool results keep every content block (`tool_result.go`, ADR 0x042 §4): `text` goes to the output; `image`, `audio` and `blob` become attachments.
  An embedded `resource` adds its text under a label naming its URI, or attaches its blob; a `resource_link` is listed and marked as not opened.
  An embedded `ui://` resource is an app's interface (HTML for a view), so it is named in one line and its contents are left out.
  Any block that reaches neither (an unknown type, an undecodable payload) is named in a closing note, so a result is never quietly emptied.
  A result with nothing usable at all still falls back to the raw JSON.
- `initialize` asks for protocol `2025-11-25`; the version the server picks is kept with the session and sent as `MCP-Protocol-Version`.
- It claims only what the turn can do (ADR 0x042 §4, `client_features.go`): the caller records `ClientFeatures` on the `SessionState` (`SetClientFeatures`), elicitation (form and url) is claimed only when someone can answer, and the MCP Apps extension only when a view will be shown.
  A state never given features is unattended and claims nothing, so a server that defers work to a form or view (GitHub's write tools) does it directly instead.
  Changing a state's features forgets its sessions, and the discovery cache is keyed by connector, features and address, so a tool list fetched with one set of claims is never reused under another, nor one server's list after the connector moved to another.
- A tool with a `ui://` view called on a turn that shows no views (a server that ignored the claim) gets no `UIResourceURI`, and its output ends with `ViewNotShownNote`, so the model does not read a deferral as done.
  A read-only tool's view on an unattended turn is the exception (`keepsViewUnattended`): it displays a result, and a job's or relay's thread is read later in the web app, so it keeps its `UIResourceURI` and gets no note, unless the connector has `ViewsDisabled`.
- A tool with a view also gets its `structuredContent` in the output (`withViewData`), since a view draws from it and its text is often only a title.
- Session state (`Mcp-Session-Id`, protocol version) lasts one turn, but the tool list is cached across turns, so every request to list tools, call one or read a view goes through `inSession`, which runs `initialize` only when this turn's state has no session for the server (`ensureSession`).
  Stateful servers refuse calls without a session ("Session ID is required").
  A 404 to a request that carried a session ID means the server ended it: the client starts a new session and sends the request once more.
  A 401, or an access token that ran out by our own clock, means the server did not act either: for a connector with a refresh token, `inSession` asks the `TokenRenewer` once and sends the request again in the same session, or makes the refused handshake again.
  When there is no other token, the caller gets the server's own refusal, and the connector's discovery cache is dropped, so the next turn finds out whether the sign-in ended or only this request was refused.
  An answer to an elicitation is renewed for and sent again the same way, but its refusal never repeats the call, which has started a tool.
- A renewed token is kept in the turn's `SessionState` and applied to a copy of the connector (`withTurnToken`), because other goroutines may be reading the connector itself.
  So `SessionState` holds secrets: never log or store it.
- A 403 whose Bearer challenge says `insufficient_scope` becomes an `InsufficientScopeError` (`step_up.go`) carrying the connector and the scopes the server named; discovery reports them in `DiscoveryResult.NeedScopes`.
  A connector with status `needs_more_access` stays eligible: it still works for what its token reaches.
- A reply that is an SSE stream is read event by event, not to the end first: a server request on it (elicitation) must be answered with a POST before the response arrives.
  `tools/call` runs on a client with no overall timeout, bounded instead by `streamIdleTimeout` (60s) of silence, which is paused while the person answers, and by the caller's context.
- Signals around a call (`signals.go`): every `tools/call` sends `_meta.progressToken` (its request ID), so a server that reports progress only when asked keeps a long call alive.
  When the client gives up on a call (the caller's context ends or the idle timer fires), it sends `notifications/cancelled` with the request ID in the background (so Stop never waits on the server), on its own short context, best effort.
  Discovery cache entries belong to one connector, one set of claimed features and one connection (address, key, headers, time of the sign-in), so an edit or a new sign-in lists again on the next turn in every app instance, and a token refresh does not.
  A `notifications/tools/list_changed` on a reply stream drops the connector's discovery cache, so the next turn lists again; progress messages are logged at debug, not shown.
- A connector may carry fixed arguments (issue #561, `fixed_arguments.go`), for servers that require a parameter fixed by the deployment rather than the conversation.
  `callToolRPC` and `CallAppTool` deep-merge them into the arguments just before the call, so a call does not depend on who made it; the fixed value wins and a fixed array replaces the model's.
  With none set the model's argument JSON still goes through verbatim; only when there is something to merge is it decoded and re-encoded (numbers keep their written form), and arguments that are not a JSON object are then refused.
  The model's tool schemas drop the fixed top-level keys and prune them from `required`, whole and only at the top level.
  The discovery cache keeps the schemas as the server sent them and strips on the way out, so editing a connector's fixed arguments applies on the next turn.
  Nothing in the package knows any server by name or URL.
- Connector settings (ADR 0x061):
  `newRPCRequest` sends a connector's custom headers on every request, after the ones the client sets (reserved names are refused when saved).
  `serverFeatures` drops views from what a turn claims to a connector with `ViewsDisabled`, so it is never offered MCP Apps and its discovery is cached apart.
  Discovery keeps `readOnlyHint` and `destructiveHint` as `ConnectorTool.ReadOnly` and `NonDestructive` (`annotations.go`), and reports a list cut at a cap in `DiscoveryResult.Cut`.
  `DiscoveryResult.Cached` names the connectors whose server was not asked, since a list from the cache says nothing about their health.
  A turn that claims neither elicitation nor views is unattended (`SessionState.Unattended`); on one, a call to a tool the connector's `UnattendedWrites` excludes is refused with an error naming the setting in the form's words (`UnattendedRefusal`, `UnattendedRule` in `unattended.go`), and a tool the server says nothing about counts as destructive.
- A tool whose visibility leaves out `model` (an MCP App's helper) is never in the discovered list and is refused by name; only `CallAppTool` reaches it.
- Tool invocation resolves sanitized display names back to original MCP tool names via cached discovery records.
- Eligibility filtering is state-driven (`active` and `refresh_failed` allowed by default).
- Detailed calls return tool-level errors in `CallToolResult.IsError`; their Go error value is reserved for transport or protocol failures.
  String-returning calls and agent dispatch convert tool-level failures through `CallToolResult.Err()`.
- Model-visible output is the result's text.
  Labeled structured JSON is used only when the server sent no text block: the spec has servers repeat structured data as text, so appending it doubles tokens (2x to 9x measured on real replies).
  Lines this client writes about a link or an attachment are not the server's text, so they do not stand in for it; tools with a view are the exception above.
  It is always kept on `CallToolResult.StructuredContent`.
  Non-empty output can accompany a non-nil error from either string-returning method, so callers must always check the error.
  JSON `null` is treated as absent structured content.
  Error rendering trims whitespace without changing the complete stored output.

## Testing

- `client_test.go` covers discovery, full-name parsing, and tool invocation using an HTTP test server.
- `client_features_test.go` covers the claims per feature set, the state reset on a change, an unattended `initialize`, and the cache split.
- `server_requests_test.go` covers an elicitation answered mid-stream (with ping and notifications on the stream), no handler (cancel), a handler error, the idle timer, and URL elicitation retries.
- `apps_test.go` covers app-only tools hidden from the model, which tools a view may call, reading a view, `_meta.ui` parsing, the CSP (sanitised domains, no smuggled directives), a view's data reaching the model, and a read-only tool's view kept on an unattended turn (and dropped with views off).
- `connector_settings_test.go` covers headers on every request, views off on an attended turn, and annotations through the cache; `tools_list_test.go` also checks the cut report.
- `signals_test.go` covers the progress token, `notifications/cancelled` on a stopped call (and none on a completed one), and `list_changed` dropping the cache.
- `renewal_test.go` covers which refusals ask for a new access token and how often, that the shared connector is not written to, a refused answer that does not repeat the call, and that an ended session repeats a call only once.
- `fixed_arguments_test.go` covers the merge (unset passthrough, fixed wins, nested merge, non-object arguments), the schema strip, and an end-to-end connector through a model call, an app view's call, and an edit through the cache.
- `client_test.go` also covers the nil-client default refusing a loopback server; `loopback_test.go` holds the loopback client the other tests use.
- `tool_result_test.go` covers structured output (text wins, structured fallback), tool-level errors, raw fallback, and detailed versus string-returning calls, embedded resources (text, blob and `ui://`), resource links, structured content beside links and attachments, the note for blocks not shown, and a view's data added once (`withViewData`).
- `schema_refs_test.go` covers written-out schema references and lists without `items`.
- `tool_names_test.go` covers the names tools get when their own are too long or clash.
- `tools_list_test.go` covers paged `tools/list`, a repeated cursor and both caps.
- `connector_roundtrip_test.go` exercises discovery, session headers, create/read/update/read, rejection, and verified cleanup over JSON and SSE, including legacy JSON-in-text results.
  Fault cases detect stale writes, unflagged errors, mutations after rejection, wrong targets, missing capabilities, ownership changes, and failed cleanup.
- `connector_scenario_test.go` supplies the shared scenario runner; `connector_plan_test.go` loads plans and validates each field before connecting.
  `connector_scenario_validation_test.go` verifies preflight checks, JSON-safe variables, and the whole-report privacy contract.
- `connector_diagnostics_test.go` retains underlying errors while rendering safe categories, status codes and JSON offsets.
  `connector_diagnostics_validation_test.go` verifies useful diagnostics without exposing file paths, malformed values, endpoints or response bodies.
- `connector_live_test.go` is excluded unless built with `mcp_live` and additionally requires explicit environment configuration for writes.
  See [connector verification](../../../docs/mcp-connector-verification.md) for Make targets, plan format, local receipts, and scope.
- `mcptest` is the shared fake MCP server; `internal/mcprig` runs whole turns against it, through every model API.
  Prefer them to a new hand-written server when a test needs more than one method.

## Related

- [Architecture summary](../../../docs/ARCHITECTURE_SUMMARY.md)
