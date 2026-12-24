# Verify an MCP connector

There are two ways to test a connector: scenarios against a fake server, which run with every `go test ./...`, and a check against the real one, which you start yourself.

## Add a scenario

`internal/mcprig` runs whole turns: it adds a connector over the API, sends a message, and checks what the server received, what the model was shown and what was saved.
Only the MCP server and the model are fake.
A connector's tool that loads slowly, asks for more access or has an unusual schema is described in a few lines:

```go
func TestTrackerFilesAnIssue(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	srv := r.server(mcptest.Options{SSE: true}, mcptest.Tool{
		Name:        "create",
		InputSchema: args(map[string]any{"title": text("Title")}, "title"),
		Run:         func(*mcptest.Call) mcptest.Result { return mcptest.Text("filed as #7") },
	})
	tracker := r.connect(srv, nil)
	create := tracker.tool("create")

	tn := r.say("file it",
		tracker.loads("create"),
		calls(create, map[string]any{"title": "Crash"}),
		says("It is filed."))

	assert.Equal(t, "filed as #7", tn.shown(1).Text)
	assert.Equal(t, map[string]any{"title": "Crash"}, srv.Calls("create")[0].Arguments)
}
```

1. Copy the tool's definition from the connector (`make test-mcp-inventory`, below, prints it) and set `mcptest.Options` to how the server behaves.
2. `connect` saves the connector and turns it on in the chat; `add` only saves it. Settings go in as the API takes them: `settings{"fixed_arguments": …}`.
3. The arguments after the message are the model's script, one step per request. `shown(i)` is what the model was shown for its call in step `i`, counting from 0.
4. Loop over `vendors` when the scenario depends on what is sent to the model: a schema, a name, a result.
5. For a failure no option covers, answer the message yourself with `srv.Intercept`.

Run them with `go test ./internal/mcprig`, and with `MCPRIG_LOG=1` to see the app's log.
When a connector breaks in a way the scenarios did not catch, teach the fake to refuse or do the same thing first, so the scenario fails, and then fix it.

A green run does not prove that a real server or model vendor accepts what the app sends: the fakes refuse only what someone taught them to.
[What the scenarios do not check](../internal/mcprig/_PACKAGE_SUMMARY.md#what-it-does-not-check) lists the known gaps, and the check below covers the server's side.

## Check the real connector

The tests below exercise What Iff's in-process MCP client against a stateful connector.
Normal `make test` / `make test-ci` runs use local HTTP fixtures and require no live endpoint or credentials.
The same scenario runner is available behind the `mcp_live` build tag for an explicitly selected connector.

### Inventory first

Set `MCP_SMOKE_URL` to the HTTP MCP endpoint configured for the connector.
If authentication is needed, load its complete existing `Authorization` header into `MCP_SMOKE_AUTH_HEADER` through your local secret mechanism.
Neither value belongs in the plan or a committed file.
Like the server, the live tests dial public addresses only.
For a connector running on this machine (for example a local Foundry instance), also set `MCP_ALLOW_LOCALHOST_CONNECTIONS=true`, which allows loopback addresses as well.
Private network (LAN) addresses stay refused.

```sh
make test-mcp-inventory
```

This makes `initialize` and `tools/list` requests and prints advertised original tool names and their complete input schemas.
It makes no `tools/call` requests.
Review the manifest before sharing it: server-provided schemas and defaults may contain deployment-specific information.
The current client's discovery behavior is used, including its existing transport, session handling, and pagination limits.

### Configure a disposable-document test

Save a plan outside the checkout or in the ignored root file `mcp-smoke.local.json`.
Use the actual advertised tool names, argument schemas, and result paths from your connector.
The Foundry journal example below requires a target-world identity assertion; replace the placeholder with your selected test world's exact ID before enabling writes.
Version assertions can be added to `identity.expect` when validating a pinned deployment.

```json
{
  "identity": {
    "tool": "foundry_get_world_info",
    "arguments": {},
    "expect": {"id": "REPLACE_WITH_TEST_WORLD_ID"}
  },
  "create": {
    "tool": "foundry_create_journal",
    "arguments": {
      "name": "WhatIff smoke {{run}}",
      "pageTitle": "Connector Smoke Test",
      "pageType": "text",
      "content": "<p>{{marker}}</p>"
    }
  },
  "read": {
    "tool": "foundry_get_journal",
    "arguments": {"id": "{{id}}"},
    "expect": {
      "id": "{{id}}",
      "name": "WhatIff smoke {{run}}",
      "pages.0.content": "<p>{{marker}}</p>"
    }
  },
  "update": {
    "tool": "foundry_update_journal_page",
    "arguments": {
      "journalId": "{{id}}",
      "pageName": "Connector Smoke Test",
      "content": "<p>{{marker}}</p>"
    }
  },
  "reject": {
    "tool": "foundry_update_journal_page",
    "arguments": {
      "journalId": "{{id}}",
      "pageId": "missing-{{run}}",
      "content": "<p>Rejected test change</p>"
    }
  },
  "cleanup": {
    "tool": "foundry_delete_journal",
    "arguments": {"id": "{{id}}"}
  },
  "id_path": "id",
  "ownership_path": "name",
  "ownership_value": "WhatIff smoke {{run}}",
  "missing_error": "Journal not found"
}
```

`expect` keys and `id_path` / `ownership_path` use GJSON paths, for example `pages.0.content`.
Expected values are JSON literals compared by value, preserving distinctions such as false versus a missing field.
Assertions use `structuredContent` when supplied, or JSON in the text output for legacy connectors.
Write acknowledgements may be plain text when no assertions are configured for them; independent reads still prove the resulting state.

The runner generates a fresh `{{run}}` UUID and `{{marker}}` for each execution.
It captures `{{id}}` only from the create result and JSON-escapes all variable replacements.
The marker changes before the update, so a stale read cannot satisfy the updated-state assertion.
The ownership value must include `{{run}}`, and read, update, and cleanup arguments must reference `{{id}}`.
All configured tools must be advertised before the first tool call, and the identity assertions must pass before creation.

```sh
export MCP_SMOKE_PLAN=mcp-smoke.local.json
export MCP_SMOKE_ALLOW_WRITE=1
make test-mcp-live
```

On Windows without Make, the equivalent explicitly opted-in test is:

```powershell
$env:MCP_SMOKE_PLAN = 'mcp-smoke.local.json'
$env:MCP_SMOKE_ALLOW_WRITE = '1'
go test -tags mcp_live ./internal/agent/mcpclient -run '^TestLiveConnectorRoundTrip$' -count=1 -v
```

Set the endpoint and authorization environment variables separately through your existing local configuration.
Without the build tag, live tests are excluded even when the environment contains those variables.
With the tag but no write opt-in, the round-trip test skips; the Make target instead fails when required configuration is missing.

### Receipts and failure handling

The lifecycle is identity → create → independent read → update → independent read → rejected request → unchanged-state read → ownership read → delete → missing-document read.
The rejected request must produce an MCP tool-level `isError: true`; an HTTP or JSON-RPC error cannot masquerade as a passing negative test.
Its optional `expect` assertions can also constrain a structured error code or detail.
Deletion must be followed by `isError: true` and the configured missing-document text, so an unrelated permission failure does not count as verified deletion.

Each local receipt records a run ID, created document ID, phase, original tool name, SHA-256 hashes of submitted arguments and normalized output, and error status.
It omits endpoint, authorization headers, arguments, result bodies, and raw transport error messages.
Receipts establish ordering and correlate a run with its configured inputs; hashes alone do not diagnose an arbitrary server-side failure.
Keep the local plan and inspect redacted connector logs when more detail is needed.
Plan diagnostics identify the invalid field or JSON byte offset, and discovery/request diagnostics report safe categories such as HTTP 401, timeouts or JSON-RPC failures.
Their wrapped causes remain available to local `errors.Is` / `errors.As` inspection, while ordinary error rendering excludes raw paths, endpoints, response bodies and malformed values.

Cleanup runs on a separate 30-second context even if the main test fails or is cancelled.
It first reads the captured ID and verifies the exact unique ownership marker, then deletes that ID and verifies absence.
The content marker changes before update assertions; cleanup instead uses the immutable run UUID and captured document ID, so stale or failed updates do not weaken ownership verification.
Failed ownership checks stop deletion and leave cleanup marked failed.
If a create response provides no usable ID, completion is uncertain: the test records `unknown_created_id` and never retries or deletes by a guessed name.
Reconcile that run's unique marker before starting another write test.

### What passing establishes

The fixture suite verifies HTTP JSON, SSE replies with preceding notifications, MCP sessions, structured results, legacy JSON text, stale writes, explicit errors, rejected mutations, target checks, cleanup, and cancellation.
A live pass establishes that this checkout's MCP client can perform the configured document lifecycle through the selected endpoint.
It does not establish that the hosted service deployed this checkout, that a webhook job has the correct connector scope, or that a personality can complete the same workflow.
Validate that deployed webhook/personality path separately.

This test reads immediately after each write and never executes a macro.
For a journal-driven macro runner, separately compare the request immediately before execution and account for any intentional request restoration after execution.
Passing CRUD tests alone cannot establish that macro execution used the intended request.
