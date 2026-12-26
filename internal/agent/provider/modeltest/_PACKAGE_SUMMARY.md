# Package: `internal/agent/provider/modeltest`

## Role

A fake of the model vendors' APIs for tests: OpenAI's Responses API, Anthropic's Messages API, and Chat Completions as Google and the others serve it.
Only tests import it.

## How it works

- `NewModel(t)` starts it, and `Model.Client()` is the HTTP client to give `agent.AgentConfig.HTTPClient`.
  Requests keep the host they were meant for, which picks the API.
- `Model.Play` sets the script: one `Step` per request, such as `Uses("list", args)`, `Says("Done.")` or `Fails(529, "overloaded")`.
  One script works for every API.
- `Model.Received` returns the requests as `Round`s: the tools offered, the tool results shown, and the raw body.
- A request the vendor is known to refuse is refused and listed in `Model.Refused`: an unanswered tool call, a repeated or too long tool name, a schema reference that points nowhere.
- Requests to `BackgroundModel` are answered by `Model.Background`, apart from the script, because the app's own calls come in any order beside a turn.
- Ids are numbered, so the same script gives the same requests on every run.

## Used by

- `internal/mcprig`: MCP connector scenarios.
- `internal/agent` (`snapshot_*_test.go`): the context snapshots.
