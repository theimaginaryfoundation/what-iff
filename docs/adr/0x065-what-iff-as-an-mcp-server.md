# ADR 0x065: What Iff as an MCP server

- **Status:** Proposed
- **Date:** 2026-12-22
- **Deciders:** What Iff maintainers

## Context

What Iff is already an MCP *client*: a thread can use the tools of other servers.
Nothing goes the other way.
Someone who has built up memories, entity pages, files and a personality in What Iff cannot use any of it from Claude Code, Cursor or an agent of their own, and those agents have nowhere to put what they learn.

The webhook surface (ADR 0x023) is not the answer.
It posts messages and reads threads; it deliberately never serves memories or prompts, and every client would need code written for it.
MCP is what those clients already speak.

On a hosted deployment this must be for accounts with an active subscription.

## Decision

### 1. One endpoint, on the API that already runs

`POST /api/mcp` on the existing API server speaks MCP's Streamable HTTP transport.
There is no separate service, port, container or load balancer rule: an MCP server over HTTP is a JSON-RPC route.

It is **stateless**.
Every request is authenticated and answered on its own with a JSON body, and no session id is issued, so any instance can answer any request and a deploy drops nothing.
The transport allows this.
What it gives up is server-initiated messages (progress, sampling, elicitation, list-changed notices); `GET` (the stream they would use) answers 405.

The protocol layer is a small package of our own (`internal/mcptoolserver`).
A tools-only stateless server is four methods (`initialize`, `ping`, `tools/list`, `tools/call`), and the repository's client is hand-written too.
If we add sessions, resources or elicitation, moving to the official Go SDK should be reconsidered first.

### 2. The same tools the agent has, run without a thread

Calls run the agent's own tool implementations, not copies, so scoping, ownership checks and limits stay in one place.
Those tools expect a conversation; an MCP call has none.
It runs with an empty one: the user, optionally a personality, and no thread.

- Memories are always saved with `User` scope. There is no thread for `Chat` scope to mean.
- Nothing in the app shows a thread as the source of the call, because none was.

The list is an explicit allowlist with descriptions written for an outside agent (`tools.MCPServerTools`).
A tool added to the agent, or contributed by a build, is **not** served until someone adds it there.

| Tool | Scope | |
|---|---|---|
| `find_context` | `mcp:read` | Without `investigate`; see §5 |
| `list` | `mcp:read` | Without `mcp_servers` |
| `entity_get` | `mcp:read` | |
| `agent_file_read` | `mcp:read` | |
| `get_personality` | `mcp:read` | New; needs a personality |
| `create_memory` | `mcp:write` | |
| `archive_memory` | `mcp:write` | |
| `entity_write` | `mcp:write` | |
| `move_files` | `mcp:write` | |
| `update_scratchpad` | `mcp:write` | Needs a personality |
| `agent_file_write` | `mcp:write` | Needs a personality, which owns the files |
| `create_agent_job`, `update_agent_job` | `mcp:jobs` | |

`get_personality` returns the personality's prompt and scratchpad, so another agent can pick up its voice and its notes.

Left out:

- **Sub-agents and code containers:** the calling agent has its own, and ours cost credits.
- **`web_search`, `fetch_page`:** the same.
- **`generate_image`, `generate_expressions`:** they attach their result to a chat message, and spend credits that nothing outside a turn records. Worth adding once that is solved.
- **Approval-gated tools** (create or change a personality, mode or skill; turn on a connector): the approval card needs a person in the app. They must not be served with the gate skipped.
- **Turn and thread plumbing** (`load_tools`, `ask_user`, `update_plan`, modes, skill loading), **diagrams** and **file comments**.

### 3. A personality is chosen in the address

`/api/mcp?personality=<id>` acts as that personality: it sees the memories, entity pages and files pinned to it, and what it writes follows its pinning settings.
Without it, the connection sees only what every personality sees.
An id that is not one of the account's is refused with 404, rather than quietly acting as none.

It is an address parameter and not a property of the token because it is a preference, not a permission: the token already belongs to the whole account.
It also needs no schema change, and one token can serve several setups.

### 4. Access: the existing tokens, new scopes

Clients authenticate with the account API tokens that already exist (`wht_…`, Tools → Webhooks): stored hashed, shown once, revocable, paused with an account that is being deleted.
Three scopes are added:

- `mcp:read`: search and read memories, entity pages, files, past threads and personality prompts.
- `mcp:write`: save and archive memories, and change entity pages, scratchpads and personalities' files.
- `mcp:jobs`: create and change scheduled jobs.

No existing token gains anything, and `chat:read` does not imply `mcp:read`: ADR 0x023 promised that scope never exposes prompts or memories.
Jobs are separate because a job is a standing instruction that later runs inside What Iff, spends credits, and may use the account's connectors, which is a much larger thing to hand an outside agent than a note.

A client is shown only the tools its token may call.

### 5. Paid accounts only, without knowing about plans

Every request asks `featuregate.IsEntitled`, the seam that already gates subscriber features.
The hosted gate answers from the subscription's status; a build with no gate linked, such as a self-hosted one, serves everybody.
It is asked on each request, so a subscription that lapses stops working at once, without the token being revoked, and works again when it is renewed.

MCP calls use no credits, so nothing served may run up model cost:

- `find_context` drops `investigate`, which has a model write the answer. The caller is a model and can read the results itself; the default becomes `search`.
- What remains is a query embedding per search or save, and parsing a job's schedule.
- A per-account rate limit (120 tool calls a minute, on each instance) bounds that.

Jobs use credits when they run, as any job does, within the plan's limits (ADR 0x062).

### 6. Memories saved this way are the owner's

They are stored with `user` provenance, not `external`.
`external` means "said by someone outside the account" (a Discord user); here the owner has connected their own agent.
Marking them unverified would make the feature useless for its main purpose.

The cost is that an outside agent that has been fooled by a web page can write something false into memory.
The in-app agent, which also reads the web, carries the same risk.
Token, tool and outcome are logged for every call (never arguments or results), and archiving is reversible.

## Consequences

- Any MCP client that can send a header works: Claude Code, Cursor, VS Code, Codex, agent SDKs.
- **Clients that only offer an OAuth sign-in do not work yet**, notably custom connectors on claude.ai and ChatGPT. See below.
- No migration, no new infrastructure and no new dependency. A hosted deployment serves it as soon as it runs this code.
- The token page is still called Webhooks, which no longer covers everything a token does.

## Follow-ups

1. **OAuth.** Protected-resource metadata, dynamic client registration and an authorization page with these same scopes. It is the difference between "developers can use it" and "everyone can", and is the largest piece left.
2. **Showing where a memory came from.** Recording the token's name on what it saved would let the owner review or undo one agent's writes. Needs a column.
3. **`generate_image`**, with its own metering.
4. **Skills as MCP prompts**, so a skill written here can be used elsewhere.
5. **A shared rate limit** across instances, if the per-instance one proves too loose.

## Alternatives considered

- **A separate MCP service.** More to deploy and pay for, and it would need the datastore, embeddings and tools the API already has.
- **A proxy that turns the REST API into tools.** The REST API is shaped for the app's screens. Agents do better with the tools already written for agents.
- **A hidden thread behind each connection.** Tools would need no changes, but it leaves threads nobody opened in the account, and `Chat`-scoped memories nobody could reach.
- **Serving every tool in the catalog, minus a denylist.** A tool added later would be exposed to outside agents by default.
