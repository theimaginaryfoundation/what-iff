# Package: `internal/mcptoolserver`

## Role

Serves What Iff's own tools to outside agents over the Model Context Protocol: a stateless, tools-only server at `POST /api/mcp` (ADR 0x065).

This is What Iff as an MCP *server*.
The other direction, the servers What Iff connects *to*, is `internal/agent/mcpclient` and `internal/handlers/mcpserver`.

## Responsibilities

- **Protocol** (`protocol.go`): JSON-RPC envelopes and version negotiation for `initialize`, `ping`, `tools/list` and `tools/call`.
- **Access** (`handler.go`, `connect`): every request needs an allowed `Origin` (if it sends one), a token with an `mcp:` scope, an entitled account, and, when the address names a personality, one that is the account's.
- **Tools:** lists the tools the token's scopes and the connection's personality allow, and refuses the rest with what is missing.
- **Rate limit** (`ratelimit.go`): 120 tool calls a minute for each account, on each instance.
- Logs each call's tool, account, token and outcome, never its arguments or result.

## Key types and entry points

| Symbol | Notes |
|--------|--------|
| `Handler` | Takes its collaborators as fields; `RegisterRoutes` mounts it. Must sit behind `middleware.WebhookAuthMiddleware`. |
| `ToolRunner` | Runs a tool; `*agent.Agent` through `CallMCPServerTool`. |

## Dependencies

- **Inbound:** `internal/server` (router setup).
- **Outbound:** `internal/agent` and `internal/agent/tools` (the served tools), `internal/middleware`, `internal/models`, `internal/datastore` (errors), `internal/buildinfo`.

## Non-obvious decisions

- **No sessions.**
  Nothing is remembered between requests, so any instance answers any request; the cost is that the server cannot send messages of its own.
- **The tool list is `tools.MCPServerTools`, an allowlist.**
  A tool added to the agent is not served until it is added there.
- **Refusals before the body is read** use an HTTP status, so clients can tell a bad token from a failed call; errors about a well-formed request are JSON-RPC errors with status 200, and a tool's own refusal is a result with `isError`.
- **The tool timeout is below the server's write timeout**, so a slow call ends in an answer and not in a dropped connection.

## Testing

- `handler_test.go` — the endpoint behind the real token middleware: negotiation, malformed messages, scopes, entitlement, origins, personalities, results, logging and the rate limit.
- `internal/agent/mcp_server_tools_test.go` — the tools themselves, run without a conversation.
- `internal/agent/tools/mcp_server_tools_test.go` — the allowlist and what `PrepareArguments` drops and refuses.

## Related documentation

- [ADR 0x065: What Iff as an MCP server](../../docs/adr/0x065-what-iff-as-an-mcp-server.md)
- [Integration reference](../../docs/integrations.md)
- [Architecture summary](../../docs/ARCHITECTURE_SUMMARY.md)
