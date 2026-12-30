# ADR 0x042: Agent questions, mid-run follow-ups, MCP elicitation and MCP Apps

- **Status:** Proposed
- **Date:** 2026-11-07
- **Deciders:** What Iff maintainers
- **Issue:** none (exploratory feature work requested in conversation)
- **PR:** see the pull request that adds this file

## Context

The Advanced (ReAct) loop (ADR 0x026) lets an agent work for many steps, but the person could only watch it.
Four things were missing:

- **Questions and approvals.** The agent had no way to ask the person something mid-run ("which format?", "can I delete these?"). It either guessed or ended the turn to ask.
- **Follow-ups.** A message sent while a turn ran was held by the composer; the only way to add information was to stop the run and start over.
- **MCP elicitation.** MCP servers can ask the user for input while a tool runs (`elicitation/create`, spec 2025-06-18 and 2025-11-25). Our client advertised no capabilities, spoke `2024-11-05`, and read a whole streamed reply before parsing it, so a server that asked would deadlock.
- **MCP Apps.** The MCP Apps extension (SEP-1865, `io.modelcontextprotocol/ui`, stable 2026-01-26) lets a tool name a `ui://` HTML view that the host renders. We dropped every tool's `_meta`.

Two constraints shape everything below:

- **No push channel.** The web client follows a turn by polling `GET /job/{id}` every second (ADR 0x039). Anything live has to ride on the job.
- **Several API instances.** The answer to a question can arrive on a different instance from the worker that asked it.

## Decision

### 1. Agent prompts: one mechanism for "the turn waits on the person"

A running turn that needs the person writes an **`agent_prompt` row** (job, chat, source, payload, status, response, expiry).
It then **blocks**, re-reading the row every second, and is woken at once when the answer lands on the same instance (`promptWaiters`).
The pending prompt is published on the job's progress (`ChatTurnProgress.prompt`), which the client already polls, so no new channel is needed.
`POST /chat/{chatId}/prompts/{promptId}/answer` validates the answer against the prompt (only offered options, form values typed to the schema, bounded text) and stores it with a conditional update.
That way two tabs cannot both answer, and an answer after expiry gets a 409.

- **Who can be asked:** only an interactive web turn (a `chat_message` job; `interactivePromptJob`).
  Scheduled runs, webhooks, relays and sub-agents have nobody to ask: `ask_user` is not offered there, and MCP elicitations are cancelled.
  In a relay thread, a turn sent from the app (turn source `app`) is interactive like any other; only the turns the relay starts are not.
- **Questions or approval, not both.** The two halves of `ask_user` are optional, but OpenAI's strict function calling (the Responses API default) treats every property as required, so the model fills the unused half with empties.
  Only a half with content counts: an approval with a blank action, or questions with no text, are ignored.
- **Timeout (Gori's call):** a prompt waits `AGENT_PROMPT_TIMEOUT` (default 10 min, max 1 h).
  An unanswered `ask_user` tells the model to stop and ask in its reply. The tool round ends there, and an Advanced run ends with the new end reason **`needs_input`**, which is unfinished, so its open plan carries into the next turn.
  The person answers later as a normal message, and no worker is held indefinitely.
- **Stop** cancels the turn's context, which cancels the pending prompt.
- **Time spent waiting** does not count against the Advanced run's duration limit (`chatContext.promptWaited`).
  The turn's job keeps its heartbeat, so the gate's two-minute staleness rule never fires while it waits.

### 2. `ask_user`

A turn-only tool (offered next to `update_plan` through `turnOnlyToolSpecs`), shaped like Claude Code's question tool:

- either 1–4 questions, each with 2–4 options (single or multi-select) or none (free text); the person can always write their own answer;
  a question can be marked `optional` (e.g. "Anything else I should know?"), and a prompt whose questions are all optional may be sent with no answers;
- or an `approval` (`action`, `details`), answered Approve / Deny with an optional note.

The result the model reads is JSON: the answers, `approved` with the note, `declined`, or `no_answer` with the instruction to stop.

**The card** docks above the composer, at the composer's width, and is built like the question tools in Claude Code and Cursor:

- **One question at a time.** With more than one, compact tabs carry each question's `header` (a tick once answered) above "Question 2 of 4"; Back and Next move between them and the tabs jump.
  The send button appears on the last question, or as soon as everything is answered, and stays disabled (with "Still to answer: …") until every required question has an answer.
- **Answers are stacked rows** with a radio or checkbox, the option's description underneath, and the agent's " (Recommended)" shown as a tag.
  Clicking a single-select question's first answer moves on to the next question; arrow keys don't.
  Enter moves on, and sends from the last question.
- **Text boxes only when asked for.** "Other…" is the last row of every question with options and opens its box when picked.
  An optional open question offers "Nothing to add" / "Add something…" and only shows a box for the second; a required open question has nothing to pick, so its box is there from the start.
  An approval's note is behind "Add a note for the agent".
- The header's ✕ dismisses without answering: `decline` for the agent's questions, `cancel` for an MCP elicitation, whose own footer keeps an explicit Decline.
- Actions use the compact `xs` button size; the radio is the shared `ui-radio`, and the tabs are `ui-tabs` at `size="sm"`.

**Approval gating started agent-asked only (Gori's call); enforced approvals followed (2026-12).**
Enforced gating means the app, not the agent, asks before certain tools run. It reuses this mechanism with a third `source`, `tool_approval`:

- A catalog tool is marked `RequiresApproval` (`internal/agent/tools/catalog.go`). Today that is `create_personality`, `update_personality` and `enable_connectors`.
- The dispatcher (`dispatchToolUse`) runs such a tool through the gate (`internal/agent/tool_approval.go`), never through a plain handler: a handler registered under an approval-required name is refused.
- The gate first *prepares* the call: it validates the arguments and works out the exact change without making it. A bad call fails here as an ordinary tool error, and nobody is asked.
- It then shows an approval card built from the prepared change (`payload.changes`: field, label, before, after), not from the model's description of it, and blocks like `ask_user`.
- Approve runs the tool. Decline, dismiss, Stop or no answer in time returns a result saying nothing changed and not to retry unasked; the tool never runs. No answer also ends the turn (`awaitingUser`).
- It fails closed. A turn nobody can answer (agent-job runs, webhooks, relay-driven turns, sub-agents: no `promptJob`) is not offered these tools (`disableApprovalToolsWithoutHuman` in `buildTurnToolPolicy`), and the gate refuses if one is called anyway. The exceptions are in `preApprovableWithoutHuman`: `enable_connectors` can still turn on connectors the user set to turn on without asking, and nothing else (see below), and `post_to_discord`, `post_to_slack` and `post_to_buzz` can still make the posts that need no approval (ADR 0x025 §4).
- A build can watch the gate (`watchToolApproval`, `internal/agent/tool_approval_watch.go`): it gets a copy of each prepared call and its turn, and is told how the call ended. It can't change the outcome, so an automatic review can be tried next to people's decisions first. Nothing in this repository sets it.
- A build can also change what asks (`decideToolApproval`, `internal/agent/tool_approval_decide.go`), so it can let people choose. For each call it says to ask first, not to ask, or to keep the tool's own rule (the default). Nothing in this repository sets it.
  - It covers every tool the app runs, connectors' included, not only those marked `RequiresApproval`. A tool with no prepared change gets a card with its name and its whole input. Tools a vendor runs on its own side, and calls an MCP App's view makes, are not covered.
  - It fails closed. A panic or an unknown answer asks. Where nobody can answer, "ask" refuses the call and "don't ask" is ignored, so an unattended run gets nothing the tool's own rule would not give it.
  - Skipping the card skips only the card: the call is still validated, prepared and audited (with no prompt id), and its result does not say the user approved.
- An approved update re-reads what it changes before saving. If a field moved on while the person decided, it saves nothing (`conflict`): they approved that change, not one over different text.
- The card shows the change in full: long text (a prompt) whole for a create and as a line diff for an update; short values as before → after. A footer says WhatIff will always ask before this kind of change (per tool, e.g. "before updating a personality").

The personality tools are the first users:

- `create_personality` takes either a system prompt the agent wrote (with a name), or `answers`: free-form question-and-answer pairs that the guide's personality generator (`GeneratePersonalityFromAnswers`) turns into the prompt and name ideas before the card is shown. The tool description points the agent at `ask_user` to gather answers first. The name is optional with answers (the first idea is used; the others are listed on the card). It sets no accent colour (not worth the tokens), and there is no description field on personalities.
- `update_personality` changes only the personality the chat speaks as. It can change the prompt, name, accent colour, expressions on/off, and the labels of existing expressions.
- `update_personality` edits the prompt in place rather than taking it whole (changed after QA, 2026-12): `prompt_edits` (find/replace, each find matching exactly once) and `prompt_append`. A whole `system_prompt` is kept for a rewrite from scratch, and can't be combined with edits.
  Resending the full prompt was fragile, and a model asked to "start from your current prompt" can't tell its personality's text from the base instructions it also sees. In QA it pasted the base prompt into its own.
  So new text that copies two or more lines of the base instructions is refused. A find that misses gets the personality prompt back to copy from, and a find in the base instructions is told those can't be changed.
- Both validate with the REST handlers' rules (`models.NormalizeAndValidatePersonality`). Both save through the REST paths: a prompt edit lands in the prompt history, where it can be reverted.
- Both write an audit-log entry (category `personality`, action `agent_create` / `agent_update`, with the approval's prompt id).
- Both are `SandboxNever` (a sandbox sees no account content) and `Loadable`. They are user-toggleable in the Tools tab, and a build's allowlist or a Mode's tool gating applies to them like any catalog tool.

`enable_connectors` (2026-12) turns on, in the thread, connectors the user has installed but not attached to it. Before it, an agent asked for something a missing connector does would guess, work around it, or tell the user it couldn't reach the service.

- Discovery: `list(kind="mcp_servers")` lists the user's other connectors under `other_installed` with their ids, without discovering their tools. The developer context names none of them, to keep the per-turn cost flat. It adds one hint instead (`enableConnectorsDeveloperNote`): if no relevant tool is there, check the connectors that are off, because the user may have forgotten one. Both appear only when the tool is offered.
- It is offered only where there is something to turn on: the turn may use MCP tools and the user has a connector that is not in the turn's scope (`applyEnableConnectorsPolicy`). It is `Loadable`, like the personality tools: its definition is sent once loaded, and the developer note's hint names it.
- The card lists the connectors that turn on ("Turning on"). Its message is the agent's one-line reason, the connectors already on, and a warning for a connector whose status needs attention. It has no before → after: the card strikes out a before value, which would read as removing the connectors already on.
- **Pre-approval.** A connector has an `agent_can_enable` flag ("Let agents turn this on without asking", off by default). When every connector a call turns on has it, the gate runs the call without a card (`pendingApproval.preApproved`); one connector without it means the whole call asks. Where nobody can answer (a job, webhook or relay run: no `promptJob`), only such connectors can be turned on. The tool is offered there only while one of them is off in the thread (`applyEnableConnectorsPolicy`), and the gate refuses any call that would need a card, including a mixed call (`runApprovalGated`, `preApprovableWithoutHuman`).
- It attaches through `AddMCPServerToChat`, the thread picker's path, and writes an audit entry (category `connector`, action `agent_enable`, with the prompt id or `pre_approved`). It never detaches.
- **Same turn.** A connector attached mid-turn would normally be usable only from the next turn, since a turn registers its tools with the adapter when it starts. So the agent loop gives the chat context an adder for its adapter (`lateToolAdder`: `provider.ClaudeToolAdder`, `ResponsesToolAdder` or `ChatCompletionToolAdder`), and the tool adds the new connector's tools to the adapter and the offered set. Like every MCP tool they stay hidden until `load_tools`, and the result lists them so the agent can load them straight away. Where the adapter can't take tools, the result tells the agent to end the turn and use them next time.
- Left out on purpose: model, provider, reasoning effort and agent loop (cost), connectors and skills, voice, portrait, expression images, image style and the scratchpad (which has its own tool).

### 3. Follow-ups while a turn runs (steering)

A message sent while the person's own turn is generating is saved like any message, and its job is created with **`steer = true`**.
The job waits in the per-chat turn gate as usual.
Before each model call, the running turn **claims** queued steer jobs in its chat (`ClaimSteerMessages`).
A claim is a conditional update that moves the job from pending/processing to cancelled with error code `delivered_to_running_turn`.
The claimed job's worker sees the cancel (`watchChatJobCancel`) and exits without running a turn.

- **Where the text goes:** a **user turn of its own**, right after the round's tool results (`provider.UserNoteAppender`, implemented by every built-in adapter).
  The person's words stay theirs: not a system message, which would promote their text above the conversation, and not text inside a tool's output.
  A user message after tool results is already what the Chat Completions adapters send in `ForceFinalResponse`, and Anthropic merges it with the tool-result turn.
  An adapter without the hook gets the old fallback: the note is folded into the last tool result, framed as coming from the user.
  When an Advanced step ends with an answer, the follow-up becomes a continuation and the run goes on, even if its plan was done.
  It is also kept in `chatContext.steerNotes` so a compacted run's work log still has it.
- **Tagged as mid-run:** the turn starts with `[Sent mid-run, while you were still working on my request]`, so the model reads it as the user adding to (or changing) the request it is working on, not as a new request after a finished one.
- **A Standard turn's final answer:** when the model is already writing its final answer with no further tool call, the follow-up isn't forced in. The turn is functionally done, so the message runs as the next turn (decided with Gori).
- **Nothing is lost:** a message the running turn never reaches (a Standard turn's final answer, a limit, the run ending first) is still a queued turn and runs next. The claim is conditional, so a message is either taken in or answered by its own turn, never both.
- **Client:** while the person's own turn generates, Enter and Send still work, but only for text. Attachments and slash commands wait, because the running turn cannot take files.
  The message is posted with `steer: true` and the running turn stays the one followed.
  A scheduled job's run is not steerable.

### 4. MCP elicitation, and protocol 2025-11-25

- `initialize` asks for **`2025-11-25`**.
  The version the server picks is stored with the turn's session and sent back as `MCP-Protocol-Version`.
- **`initialize` claims only what the turn can honour.**
  A capability is a promise, and servers act on it: one that sees the MCP Apps extension may hand a tool's work to a view or form instead of doing it.
  On a turn nobody watches (a chat relay, a scheduled job, a subagent) that work would silently never happen, while the result still read like success.
  A turn is attended when it has a prompt job, the same condition that gives it an elicitation handler.
  Attended turns claim `elicitation: {form, url}` and the MCP Apps extension; unattended turns claim neither; an open MCP App view claims the extension but not elicitation.
  What a turn claims is kept with its sessions (`ClientFeatures` on the `SessionState`), and the discovery cache is keyed by connector and claim, so nothing obtained under one claim is reused under another.
- **A view that will not be shown is said so.**
  If a tool with a `ui://` view still runs on a turn without views (a server that lists the view whatever the client claims), the view is not recorded and the output ends with a fixed note that anything waiting in a view or form has not happened.
  The exception is a tool the server marks read-only (`readOnlyHint: true`): its view displays a result rather than waiting on a form, and an unattended thread (a job's run, a relay thread) is read later in the web app, so the view is recorded and no note is added.
  Such a view loads by itself when the thread is opened, so it may call only tools the server's current listing (not the discovery cache) marks read-only; a write would get past the connector's `unattended_writes` setting (ADR 0x061).
  A connector whose owner turned views off records none, read-only or not, and views saved before that no longer load.
- **What a view shows, the model can read.**
  A view draws from the result's `structuredContent`, and a server writing for one often sends only a title as text, so a tool with a view also gets its `structuredContent` in the model's text.
  For other tools the text is the model's rendering, and `structuredContent` is added only when the server sent no text block (a line this client writes about a link or an attachment does not count).
- **A form is shown even though its result is an error.**
  A server that hands a write to a form can mark that result `isError`, so that the model stops rather than carrying on as if the write happened (GitHub's MCP server does).
  The model gets the error, and the view is still recorded and shown under the reply.
  A read-only tool's error records no view: there is nothing to submit or show.
  A turn that opened a view may end without any text, since such a server tells the model to wait silently.
- **Tool results keep every content block.**
  Embedded resources reach the model as text or an attachment, resource links are listed as not opened, and a block that cannot be shown is named rather than dropped.
  An embedded `ui://` resource is an app's interface, not content: it is named in one line and its HTML is left out.
  `tools/list` follows `nextCursor`, capped at 50 pages and 1,000 tools; a repeated cursor also ends the list, and a cut list is logged.
- A streamed reply is now **read event by event**.
  Server requests on the stream are answered with a POST of their own: `elicitation/create` goes to the handler on the context, `ping` gets an empty result, and anything else gets -32601.
  Notifications are skipped as before.
- The handler (`mcpElicitor`) shows the request as a prompt with `source = mcp_elicitation` and the connector's name.
  A form is generated from the requested schema, validated on both ends.
  URL mode shows the full link and host, and is only accepted after the person opens it.
  Up to 5 elicitations are allowed per tool call and 10 per turn; beyond that, or for anything the card cannot show, the request is cancelled or declined without asking.
- A `-32042` URLElicitationRequiredError asks for each listed URL elicitation and, if all are accepted, retries the call once.
- **`tools/call` loses its 15 s overall timeout.**
  It runs on a client without one, bounded by 60 s of silence (the idle timer is paused while the person answers) and by the turn's context.
  A slow tool that streams progress no longer fails at 15 s.

### 5. MCP Apps

- **Discovery** keeps each tool's `_meta.ui` (`resourceUri`, and the deprecated flat `ui/resourceUri`) and `visibility`.
  Tools whose visibility leaves out `model` are never offered to the model and are refused if it guesses their name.
- **After a call**, a tool with a view saves `ToolCall.app` with the connector id, the `ui://` URI, the tool's own name and its raw `CallToolResult` (capped at 256 KB).
- **`GET /chat/{chatId}/tool-calls/{toolCallId}/app`** reads the view (`resources/read`, HTML only, at most 2 MB) and returns it with a **Content-Security-Policy meta** inserted after its doctype, plus the tool's input and result.
  The policy is built server-side from the view's declared domains, keeping only `https`/`wss` origins (with an optional `*.` wildcard).
  When nothing is declared, the view gets no network at all.
- **`POST …/app/tools/call`** proxies the view's `tools/call` to its own connector, only for tools visible to apps.
  When the saved result is an error and the view then calls its own tool (the one that opened it) successfully, that call is saved on `ToolCall.App` as `input` and `result`, and the view is sent those when it opens again, in place of the model's input and the first result (issue #761).
  A server that hands a write to a form (GitHub's) answers the model with "waiting for the form", marked `isError` so the model stops, and the form submits through that same tool; reopened with the first result, the form came back ready to submit, and submitting again wrote twice.
  Nothing else is saved.
  A call marked `isError` leaves the form as it was, to be corrected and sent again.
  Once a call is saved, or when the model's own call succeeded, later calls are not, so a view that browses or refreshes through its own tool still opens with what the model asked for, and the row is not rewritten on every call.
  Two submits sent together both pass that check before either is saved, so the save itself, under the row lock, keeps a call already saved: the first stays.
  Both still reach the connector; GitHub's form disables its submit button while one is in flight, and a server-side guard was left out.
  Only `isError` marks the model's call as unfinished, so a form whose server answers the model with a success is not covered, and a view that calls its tool twice to finish (a preview, then the write) keeps the first.
  A result over the 256 KB cap saves neither, so a view never gets one call's input with another call's result.
  The tool has already run, so a failed save is logged rather than returned, and the save does not stop when the person leaves the chat.
  The tool call's own `tool_input` stays the model's.
- **Rendering (Gori's call): `srcdoc` iframe with `sandbox="allow-scripts allow-forms"` and no `allow-same-origin`.**
  The view gets an opaque origin, with no access to the app's DOM, storage or cookies, and talks to the chat only through `postMessage`.
  The spec's sandbox-proxy page on a separate origin is the hardened follow-up.
  Views that need `localStorage` will not work until then.
- **The host bridge** (`McpAppBridge`) implements:
  - `ui/initialize` (theme, inline display, max height, locale, and the chat's theme as the spec's `styles.variables`, resolved from the live theme tokens);
  - `ui/notifications/host-context-changed` with the new theme and variables when the chat's theme changes;
  - after `ui/notifications/initialized`: `tool-input` then `tool-result`;
  - `tools/call`;
  - `ui/open-link` (http/https only, after the person confirms in the app's dialog, which names the host);
  - `ui/message`, which goes **into the composer for the person to send**, never straight to the agent;
  - `size-changed`, logging and `ping`.
  - `ui/update-model-context`, saved through **`PUT …/app/model-context`** on `ToolCall.App.model_context` (each update replaces the view's last; identical repeats are skipped in the browser).
    Later turns carry it after the persisted tool results, framed as the connector's report about what the person sees, not as instructions, while the tool call is in the post-checkpoint history.

  Only `inline` display is offered.
- Views render under the saved reply and load when they scroll near the screen.
  Each sits in a card with a header (the tool's name, the connector, and a button to fold it away), a placeholder until the view finishes its handshake (or 1.5 s after its document loads), and a retry on errors.
  The frame's `color-scheme` follows the chat's theme, so a view that follows the theme it is given is transparent over the card rather than painted an opaque page color.
  `prefersBorder: false` drops the card's border and background.

### 6. Mock LLM directives (development)

In mock mode (`LLM_BACKEND=mock`, echo), lines like `/mock-tool <name> <json>` and `/mock-wait <duration>` in a message make the mock call those tools round by round, and `/mock-say <text>` streams text before the next tool call, as a model narrates before using a tool. `/mock-commentary <text>` does the same with the text labelled commentary, as OpenAI's phase does.
It then answers with the rest of the message and a summary of the results.
Mock turns now also offer the turn-only tools and the chat's MCP tools (a chat without connectors discovers nothing, so mock e2e stays hermetic).
`cmd/mcp-demo-server` is a small unauthenticated MCP server with an elicitation form, a URL elicitation and an MCP App counter, for trying all of this locally.

## Alternatives considered

- **End the turn to ask (no blocking).** It is durable and holds no worker, but mid-run approvals become impossible, and MCP elicitation must be answered inside the tool call anyway. The timeout keeps the blocking bounded.
- **Store answers on the job row.** A JSON column on `job` would save a table, but prompts need a conditional answer, an expiry and a history across a turn's several prompts; a row each is simpler to reason about.
- **Steering as a separate endpoint and table.** A queue of notes on the running job would need its own fallback for notes the turn never reaches. Reusing the message and turn-gate queue makes that fallback free, and the follow-up shows in the thread as the message it is.
- **Folding the follow-up into the last tool result.** It was the first version: accepted by every provider, but it put the person's words inside a tool's output. A user turn of its own reads right to the model and is already a shape every adapter sends, so the fold is only the fallback.
- **A system message for the follow-up.** It would raise the person's text above the conversation (a prompt-injection shape), and Anthropic takes no system messages mid-conversation.
- **Render MCP Apps on a separate sandbox origin now.** It is the spec's recommendation and the right end state, but it needs a second origin with its own deploy (overlay infra). The opaque-origin sandbox is safe for the host and good enough to start.

## Consequences

- New table `agent_prompts`; new columns `jobs.steer` and `tool_calls.app` (auto-migrated).
- An interactive turn can now hold a worker for up to `AGENT_PROMPT_TIMEOUT` per question.
- Every MCP connector is now initialized as `2025-11-25`, claiming the capabilities the turn can honour (§4). A server that only supports an older version answers with it and is handled as before.
- MCP tool calls can run longer than 15 s.
- The thread history shows `ask_user` as an ordinary tool call (its input and the answer JSON).

## Not done yet

- **Enforced tool approvals** (§2) cover the personality tools only. MCP tools (by annotation) and the other built-in side-effect tools (relay posts, agent jobs) could opt in by joining the gate.
- **Live MCP Apps.** Views render on the saved reply only, not while the turn is still running (live timeline rows have no saved tool-call id).
- **MCP Apps:** the separate-origin sandbox proxy; `ui/update-model-context` into the next turn; fullscreen/pip; `resources/read` from the view; the `permissions` (camera, microphone…) allow list; the view in Advanced runs' collapsed notes.
- **Elicitation** in sub-agents and agent jobs (cancelled today), and `notifications/elicitation/complete`, which is ignored; the person confirms instead.
- **Steering** for Standard turns that end without another tool round. The message runs as the next turn, which is correct but slower.
- The account backup does not carry `tool_calls.app`.
- OpenAPI covers the new endpoints. The overlay's metering does not need to change, since waiting makes no model calls.
