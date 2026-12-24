# Package: `internal/mcprig`

## Role

Whole-turn scenarios for MCP connectors.
The package has no code besides its tests.

## How it works

- `newRig(t, vendor)` starts the real HTTP handlers, agent, MCP client, sign-in service and datastore (SQLite) for one person with one chat.
- `rig.anotherInstance` starts a second copy of the app on the same database, for what two instances could do to each other.
- The MCP server is `mcpclient/mcptest`.
- `model_test.go` and `model_apis_test.go` play the model: one script drives the OpenAI Responses, Claude, Gemini and Chat Completions APIs, each in its own wire format.
  They refuse requests the vendors are known to refuse, such as one with an unanswered tool call, a repeated or too long tool name, or a schema reference that points nowhere.
- A scenario fails when the app broke the MCP or OAuth protocol, or a model API refused a request, even if its own checks pass.

## Where things are

- `turn_test.go`: the whole path through every vendor, from sign-in to the next turn, and several calls in one answer.
- `protocol_test.go`: reply formats, sessions, versions, paging, changed tool lists, slow tools, dropped connections.
- `schema_test.go`: arguments, schemas and tool names.
- `result_test.go`: kinds of results, images and views.
- `signin_test.go`: OAuth, refresh, scopes, keys and headers.
- `renewal_test.go`: access tokens that stop working while a connector is in use.
- `person_test.go`: questions to the person, stopping, skills, jobs and sub-agents.
- `connector_test.go`: turning connectors on, off and over to another model.

## What it does not check

- The model APIs' refusals are written from their documentation and from errors met before, not from recorded traffic.
  A green run means the app did nothing the fakes know to be wrong, not that a vendor accepted the request.
- Only Claude's and plain Chat Completions' tool arguments arrive in pieces; other answers come as one event.
- Turns that start in Slack, Discord or a webhook are not covered; turns nobody watches are covered through jobs and sub-agents.
- An event stream that closes before its reply and is resumed is not covered, as the client does not resume one.
- The locks that let one app instance refresh tokens at a time are a stand-in, since SQLite has none; Postgres' own is not run here.

## Non-obvious decisions

- Loopback is reached through the same opt-in as `MCP_ALLOW_LOCALHOST_CONNECTIONS`, so the address guard itself runs.
- Waits are on conditions with a deadline (`rig.eventually`), never on a fixed time.
- `MCPRIG_LOG=1` prints the app's log while a scenario runs.

## Related

- [How to add a scenario](../../docs/mcp-connector-verification.md)
