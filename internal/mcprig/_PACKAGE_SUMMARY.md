# Package: `internal/mcprig`

## Role

Whole-turn scenarios for MCP connectors.
The package has no code besides its tests.

## How it works

- `newRig(t, vendor)` starts the real HTTP handlers, agent, MCP client, sign-in service and datastore (SQLite) for one person with one chat.
- The MCP server is `mcpclient/mcptest`.
- `model_test.go` and `model_apis_test.go` play the model: one script drives the OpenAI Responses, Claude, Gemini and Chat Completions APIs, each in its own wire format.
  They refuse what the vendors refuse, such as an unanswered tool call, a repeated or too long tool name, or a schema reference that points nowhere.
- A scenario fails when the app broke the MCP or OAuth protocol, or a vendor refused a request, even if its own checks pass.

## Where things are

- `turn_test.go`: the whole path through every vendor, from sign-in to the next turn.
- `protocol_test.go`: reply formats, sessions, versions, paging, changed tool lists, dropped connections.
- `schema_test.go`: arguments, schemas and tool names.
- `result_test.go`: kinds of results, images and views.
- `signin_test.go`: OAuth, refresh, scopes, keys and headers.
- `person_test.go`: questions to the person, stopping, skills, jobs and sub-agents.
- `connector_test.go`: turning connectors on, off and over to another model.

## Non-obvious decisions

- Loopback is reached through the same opt-in as `MCP_ALLOW_LOCALHOST_CONNECTIONS`, so the address guard itself runs.
- Waits are on conditions with a deadline (`rig.eventually`), never on a fixed time.
- `MCPRIG_LOG=1` prints the app's log while a scenario runs.

## Related

- [How to add a scenario](../../docs/mcp-connector-verification.md)
