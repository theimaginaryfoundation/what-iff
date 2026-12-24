# Package: `internal/agent/mcpclient/mcptest`

## Role

A fake MCP server, and the OAuth sign-in server in front of it, for tests.
It speaks Streamable HTTP over loopback and is strict, so a test fails on what a real server would refuse.

## Key types and entry points

- `NewServer(t, Options, tools...)` starts a server that stops with the test; `Server.URL` is the connector address.
- `Options` sets how it behaves: JSON or event stream replies, protocol versions, sessions, paging, required headers, sign-in.
  `Server.Set` changes them while it runs.
- `Tool` is one tool: its schema, hints, view, needed scope, and `Run`, which gets the `Call` and answers a `Result`.
  A `Call` can send notifications, ask the person (`Elicit`), check the client is there (`Ping`), change the tool list, drop the connection, or wait to be cancelled.
- `Server.AddView` serves a `View`, the page of an MCP App.
- `Server.EndSessions` forgets every session, as a restart does; `Server.Intercept` answers a message in the server's place, for a fault no option covers.
- `Server.Calls`, `Requests` and `CancelReasons` say what arrived; `Violations` lists the protocol mistakes the client made.
- `NewAuthServer(t, AuthOptions)` is the sign-in server: metadata, dynamic registration, authorization with PKCE, and a token endpoint whose refresh tokens work once.

## Non-obvious decisions

- An unknown or ended session gets a 404, as the specification says, and is not a violation: the client is expected to start over.
- `Violations` is not checked by the package itself, because a test may provoke one on purpose; helpers built on it check it when the test ends.
- It imports nothing from `mcpclient`, so that package's own tests can use it too.

## Related

- [How to write a scenario](../../../../docs/mcp-connector-verification.md)
