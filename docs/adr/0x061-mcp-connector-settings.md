# ADR 0x061: MCP connector settings: unattended writes, interactive views, custom headers

- **Status:** Proposed
- **Date:** 2026-12-06
- **Deciders:** What Iff maintainers
- **Builds on:** ADR 0x042 §4 (what a turn claims), the per-connector fixed arguments (#562)
- **PR:** see the pull request that adds this file

## Context

Since ADR 0x042 §4 was amended, a turn claims only what it can honour.
Unattended turns (chat relays, scheduled jobs, subagents) no longer claim MCP Apps, so servers that used to defer a write to a form nobody saw now perform it.
That fixed writes that silently never happened, and it also removed an accidental brake: unattended work now has every write tool its connectors offer.

An unattended turn can be steered by people (anyone allowed to talk to a relay bot) and by content it reads (an issue, a web page, an email).
Nobody sees the write happen.
Connector owners have no way to limit this short of detaching the connector.

Two smaller gaps sit in the same place:

- Some servers authenticate with a header other than `Authorization` (for example `X-API-Key`), or need extra headers.
  Fixed arguments (#562) go only into `tools/call` arguments, so they cannot carry a header, and they are not encrypted.
- Whether a server shows its interactive views is decided by the server.
  Owners who want a server's direct path even in web chat cannot ask for it.

## Decision

### 1. Keep tool annotations

Discovery keeps each tool's `annotations.readOnlyHint` and `annotations.destructiveHint`.
Following the spec's defaults, a tool without `readOnlyHint: true` is a write, and a write without `destructiveHint: false` is destructive.
Annotations are hints from the server; they are only ever used to make the client stricter.

### 2. Unattended writes setting

Each connector gets **Unattended writes**, which applies only to unattended turns:

| Value | Unattended turns may run |
|---|---|
| `allow` (default) | every tool, as today |
| `non_destructive` | read-only tools, and writes marked `destructiveHint: false` |
| `read_only` | only tools marked `readOnlyHint: true` |

- The default is `allow`, so nothing changes on upgrade.
- A tool the setting excludes is left out of the tools offered on that turn, and a call to it anyway is refused with a tool error naming the setting.
  `load_tools` doesn't load it either: it says which tools it held back and why.
  Every one of these messages uses the form's words, the setting "When nobody is watching" and its chosen value, so the model can tell the owner what to change and where.
- Attended turns are not affected.
- The help text speaks of "when nobody is watching" (relays, scheduled jobs, subagents), not of relays alone: content an agent reads can steer it as well as people can.

### 3. Interactive views setting

Each connector gets **Show interactive views** (default on), stored as `views_disabled` so that the zero value keeps views on.
Off means the MCP Apps extension is never claimed to that connector, even on attended turns, so a server that defers to a view takes its direct path everywhere and its result views are not shown, including ones saved in earlier replies.
Servers change how they use views; this keeps the choice with the owner.

### 4. Custom request headers

Each connector gets a list of **custom headers** (name and value), sent on every request to the MCP server: `initialize`, `tools/list`, `tools/call` and `resources/read`.

- Values are secrets: encrypted at rest like the auth token, never returned by the API (the response lists names only), and kept on update unless replaced or removed.
- Names must be valid header names.
  Names the client sets itself are refused: `Authorization`, `Content-Type`, `Accept`, `Content-Length`, `Host`, `Mcp-Session-Id`, `MCP-Protocol-Version`, `Last-Event-ID`, `Accept-Encoding` (the HTTP client sets it so it can decompress responses).
  `Authorization` stays with the existing auth settings.
- At most 10 headers, values at most 4 KiB each.
- Headers are not sent to OAuth endpoints; they belong to the MCP server only.
- The form never holds a saved value: a saved header comes back as its name, and is sent back without a value to keep it.
  A connection test sends saved values only to the connector's saved server URL, the rule the OAuth token and the header token follow too.
- Moving a connector to another server URL needs the values entered again (or removed): a saved secret is only sent to the address it was saved for.
  Of two overlapping updates, one that was read before the other moved the connector is refused (409).
- A value that cannot be decrypted is left out (never sent as ciphertext) and the connector reports it, as for the auth token.

### 5. A cut tool list shows on the connector

When `tools/list` stops at its cap (ADR 0x042 §4), the connector stays active and its status reason says how many tools were kept, instead of only a log line.

## Consequences

- Owners can limit unattended work per connector; nothing changes until they do.
- Servers that need `X-API-Key` or other headers can be connected, with the value encrypted.
- New connector fields (`unattended_writes`, `views_disabled`, `custom_headers`) are added by auto-migration with defaults that keep today's behaviour, plus API fields in `openapi.yaml` and the connector form.
- The account export and connector listings do not carry these fields yet; custom header values never would (names only, values re-entered).

## Alternatives considered

- **A stricter default** (`non_destructive`, or stricter for relays only).
  Many servers do not annotate their tools, and the spec treats an unannotated tool as destructive, so existing jobs and relays would start failing after the upgrade.
  A default that depends on where a turn runs is also harder to explain than one setting with one default.
- **Carry API keys in fixed arguments.** Header auth is checked on every request, including `initialize`, which has no arguments, and fixed arguments are not encrypted.
- **Let the auth token name its header** instead of a header list.
  It covers `X-API-Key` alone, and would become a second way to set a header once a list exists.

## Open questions

1. Should the view note from ADR 0x042 §4 be skipped when a result is plainly a completed write? There is no vendor-neutral signal for "completed" yet, so it is left as is.

## Testing

- Annotations survive discovery and the cache.
- Each `unattended_writes` value with read-only, non-destructive, destructive and unannotated tools, on an attended and an unattended turn: offered tools and refused calls.
- `views_disabled` claims no MCP Apps on an attended turn, and its discovery is cached apart.
- Custom headers reach every request type, are encrypted at rest, never appear in API responses, and reserved names are refused; a connection test never sends saved values to another URL.
- A cut tool list sets the connector's status.
