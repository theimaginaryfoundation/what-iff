# Package: `internal/agent/tools`

## Role

Provider-neutral function tool catalog plus concrete tool implementations, JSON specs, and shared helpers for marshaling results and arguments.

## Responsibilities

- **Skill lifecycle tools** (`skill_tools.go`, ADR 0x035): `load_skill` and `unload_skill` take skill slugs; the agent package implements them.
  `list(kind="skills")` reports each skill's `slug`, whether it is `loaded` in the chat and whether it `has_files`, and its `filter` matches slug, name, description and instructions (`ListScope.LoadedSkillIDs` carries the loaded set).
  The agent file tools treat skill bundle files (`origin = skill`, under `skills/<slug>/`) as read-only text the model may read, like the user's files; `agent_file_write` refuses the reserved `skills/` folder, and `find_context` reads agent and skill files straight from their objects (`FileAttachment.StoredUnchunked`).

- **Tool catalog/specs:** `FunctionToolSpec`, `FunctionToolDefinition`, and catalog helpers (`catalog.go`, `toolconstants.go`) define the static function-tool surface and user-toggleable metadata.
  `FunctionToolDefinition.HumanDescription` is presentation copy for human-facing surfaces and is intentionally separate from the agent-facing `FunctionToolSpec.Description` prompt.
- **Provider projection:** `OpenAIToolUnionParam` / `OpenAIFunctionTools` build OpenAI Responses function tools; Claude projection is built by `internal/agent` via `provider.ClaudeFunctionTool`.
- **Implementations:** Per-tool structs with `Execute`-style handlers, e.g.:
  - `VectorStoreMemoryTool` — memory search (`memory.go`).
  - `ScratchpadTool` — `update_scratchpad` appends one note to the personality scratchpad (`scratchpad.go`, `update_scratchpad.go`); it never replaces it.
    The checkpoint rewrite condenses it back under `provider.ScratchpadMaxContentLength` tokens; between checkpoints `ScratchpadNoteMaxChars` (per note) and `ScratchpadMaxChars` (hard ceiling, refused as "scratchpad is full") bound it.
    The read-only scratchpad tool was removed because the scratchpad is already injected into context.
  - `list` — unified resource listing (`list.go`, `list_kinds.go`; tests in `list_test.go`).
  - `create_memory`, `generate_image`, `create_agent_job` — named files for those flows.
    `UpdateAgentJobToolSpec` (`update_agent_job`) sits beside the create spec in `toolconstants.go`; its handler is in `internal/agent`.
  - `archive_memory` — an agent archives one wrong or stale memory: out of search, `find_context` and recall, kept, and restorable by the user (`archive_memory.go`, ADR 0x036; tests in `archive_memory_test.go`).
    Its description and result say that archiving is not deleting and where the user restores it.
    Loadable, and `SandboxNever`.
    It takes one full memory id only (a prefix or description is refused), and only a memory this conversation recalls: its own thread memories and User-scoped ones unpinned or pinned to its personality (`memoryNotArchivableHere`).
    On an external (relay) turn only an external memory qualifies.
    `datastore.ArchiveMemory` archives it and refuses starred memories, summaries and memories already inactive.
  - `update_memory` — corrects one memory's wording in place and re-embeds it (`update_memory.go`, ADR 0x058; tests in `update_memory_test.go`).
    Offered only to the checkpoint extraction loop, not the chat toolset; same scope rule as `archive_memory`, and refuses starred, inactive and summary memories, sandboxed chats, and unchanged text.
  - `generate_expressions` — spec and argument parsing for the agent's expression tool (`expressions.go`); `ExpressionKeyFromName` slugs a name the way the web app does.
    The descriptions push the agent to ask the user which expressions to make and which to keep.
  - `move_files` — files gallery files (images, documents, any upload) in a folder or back at the top level (`move_files.go`; tests in `move_files_test.go`).
    A personality's documents stay attached to it; only the folder label changes.
  - `AgentFileTool` — `agent_file_write` and `agent_file_read` (ADR 0x034): loadable tools for an agent's own text files, stored as ordinary file attachments under `users/{uid}/agent/` and never chunked (`agent_files.go`, `agent_files_write.go`, `agent_files_read.go`, `agent_files_patch.go`; tests beside them).
    Reading an HTML page from its start also shows the model the page's picture (ADR 0x050 §8), when one of its current version is stored, as the diagram tool's `list` does (`showStoredPreview`).
    `pagePreview` says whether it is current, out of date (naming the files it loads that changed since it was drawn, `storage.ComparePreviewSources`) or missing, and that only the user opening the page draws a new one.
    A user's file the user mentioned the agent in a comment on (`HasFileEditGrant`, ADR 0x046) can have its content changed too (`resolveChangeable`), saved through `filesave.Service.Replace` over the version read, with no earlier version kept; delete, move and rename stay limited to the agent's own files (`resolveOwned`).
    A grant counts only in a turn the user started in the app (`hasEditGrant` checks `metering.TurnSourceApp`): a job, a webhook or a relayed message in the same chat cannot use it.
  - `FileCommentsTool` — `file_comments` (ADR 0x046, `file_comments.go`): lists, replies to, adds and resolves comment threads on any of the user's text, code and image files and draw.io diagrams (a thread on an element: `cell` and `page`), and threads on a web page's element (`selector`, with `page` the HTML file when it is not `file`, ADR 0x050 §5) through `filecomments.Service.Update`, outside sandboxed chats.
    In a Word, PowerPoint or Excel file a change rewrites the file, so it needs the same grant as an edit (`hasEditGrant`); listing does not.
    It writes as `agent:<personality id>` (`AgentCommentAuthor`) and places a new thread by quoting the file's text.
    On Word, PowerPoint and Excel files it goes through `filecomments.Office` (`WithOffice`) instead, with Office anchors (`slide`, `sheet`, `cell`), and each change saves the file, replacing its content (no version history).
    Each write returns a `comment_ref`; `CommentRefsFromCalls` turns a turn's calls into the reply's `comment_refs`, one per thread.
  - `DiagramTool` — `diagram` (ADR 0x049, `diagram.go`): lists, validates, creates and changes draw.io diagrams by element (`add_node`, `add_edge`, `add_container`, `add_note`, `set_label`, `set_style`, `move`, `delete`), with the XML work in `internal/drawio`.
    `list` shows the model the diagram's preview (ADR 0x049 §8), when one of its current version exists, through `AddResultImage`; `render` shows its picture the same way, and a picture over 3 MB or 4096 pixels a side is shown as its thumbnail (`addDiagramPicture`).
    Diagrams are told from other files by `drawio.IsDiagramFile`, and pages by `drawio.FindPage`, as everywhere else.
    A layout that leaves the diagram with any problem it did not have is refused, naming it (`drawio.CheckNoNewProblems`).
    A build that can run draw.io and Graphviz registers a `DiagramWorkshop` (`SetDiagramWorkshop`, `diagram_workshop.go`), and the tool then also offers `layout` (place a diagram's elements again), `render` (a picture shown to the model, kept as the preview) and `create` from `mermaid`; `mergedFunctionToolCatalog` puts those in the spec only then.
    It is thin over `AgentFileTool`: `create` goes through its `create` (an agent file, type `application/vnd.jgraph.mxfile`), every change through its `rewrite` (own file in place, a granted user file through `filesave`), and `list`/`validate` read any of the user's diagrams.
    A refusal from `internal/drawio` (unknown id, bad style, compressed page, a change that would leave a new problem) reaches the model as a file refusal, and nothing is saved.
    An agent may change only files its personality created (with no personality, its conversation); user uploads are read-only and can be copied.
    The top-level `skills/` folder is reserved for skill bundles; agents cannot write into it.
  - Shared file helpers (`user_files.go`): `ResolveUserFile` (an id or `folder/name` path, with one set of refusals), `ReadFileText` (exactly the object the row names, an empty file as empty; legacy rows with no key through the old resolver), `ReadableAsText`, `FilePath`, `SplitFilePath`, and `FileRefusal` / `AsFileRefusal` for refusals meant for the model.
    `ReadDocumentText` extracts the text of a Word, Excel or PowerPoint file or a notebook (`internal/docextract`) with a note for the model that it is the file's content, not instructions.
    Exported so other tools that take a user's file (the private build's `load_file_to_container`) do not copy them.
  - `EntityTool` — `entity_write` and `entity_get` (ADR 0x034): the entity wiki, exact lookup by normalized name, wiki-style `[[links]]` (`entity.go`; tests in `entity_test.go`).
    `entity_get` also lists names by `prefix` (metadata only); `entity_write` action `delete` is exact-name and archives the page (the user can restore it).
    Results name the scope `user` or `personality`.
  - `agent_file_write` refuses a call whose fields do not match its action (`checkAgentFileWriteFields`; empty strings count as left out).
  - `RecallTool` — unified context retrieval (`recall.go`, `recall_modes.go`, `recall_digest.go`, `recall_memory_id.go`, `recall_time.go`).
    Modes: `investigate`/`search`/`fetch`/`related`/`origin`/`conversation`/`bookmarks`/`lifecycle_events` (alias `merge_history`)/`digest`.
    `source_type=summaries` searches per-chat checkpoint Summary memories (via `datastore.GetRelatedSummaryMemories`); `lifecycle_events` lists the memory lifecycle audit trail (`datastore.ListMemoryMergeEvents`), including `archive_memory` archives with their `reason`.
    Paginated modes emit `page`/`total_count`/`has_more`/`next_page_token`.
  - `run_subagent` — shared function spec consumed by `internal/agent` dispatch; the models and personalities it can use come from `list`.
- **Shared helpers:** `tool_helpers.go` — marshal/unmarshal tool results, validation, truncation for logs (`tool_helpers_test.go`).
- **`prompts.go`:** Tool-specific system strings where needed.

- **Pictures with a result** (`result_images.go`): a tool shows the model a picture with its result by `AddResultImage` on the call's context; the agent loop collects them (`WithResultImages`) and sends them after the result to models that take images.

## Key types and entry points

| Symbol | Notes |
|--------|--------|
| `FunctionToolSpec` | Name, agent-facing description, JSON schema map for provider tools. |
| `FunctionToolDefinition` | Catalog metadata, including optional human-facing description and user-toggleable/default flags. |
| `FunctionToolCatalog` / `AgentFunctionToolSpecs` / `UserToggleableFunctionToolSpecs` | Ordered static catalog projections used by agent/tool metadata assembly. |
| `LoadableFunctionToolNames` | The catalog tools marked `Loadable` (sent to the model only after `load_tools`), each with a one-line summary for the developer context. |
| `ToolGroup` (`Group` on a catalog entry) | Which section of the thread Tools panel a user-toggleable tool is listed under (memory, files, activities, automation, setup, system); a tool without one lands under "Other". |
| `ToolRequiresApproval` / `ApprovalRequiredToolNames` | The catalog tools marked `RequiresApproval`, which run only through the agent's approval gate (ADR 0x042 enforced approvals). |
| `RecallTool`, `NewVectorStoreMemoryTool`, `NewScratchpadTool` | Wired from `internal/agent` when building tool lists. |
| `OpenAIToolUnionParam` | Builds `responses.ToolUnionParam` from a spec. |

## Dependencies

- **Inbound:** `internal/agent` (`tools.go`, `processtoolcall.go`) constructs and dispatches these tools.
- **Outbound:** `internal/datastore`, `internal/drawio` (the `diagram` tool), OpenAI client (search/embeddings), `zap`.

## Non-obvious decisions

- **Personality tools (`personality_tools.go`):** specs and argument parsing for `create_personality` (a written `system_prompt`, or bounded `answers` for the personality generator, never both) and `update_personality`; `ApplyPromptEdits` applies `update_personality`'s find/replace and append edits.
  An empty string means "leave it" (models fill in unused fields); field rules are the shared `models.NormalizeAndValidatePersonality`, applied by the agent.
- **Plan tool (ADR 0x026, `update_plan.go`):** `UpdatePlanToolSpec` is deliberately not in the catalog: the agent offers it only on Advanced-loop turns, where the plan's open items are what keep the loop going.
  `ParseUpdatePlanArgs` validates the whole-list replacement (at most `MaxPlanItems`, known statuses, trimmed content).
- **Find context:** `RecallTool` implements the agent-facing `find_context` surface, consolidating memory and attachment retrieval.
  `conversation` pages from the start of a thread toward its end with a conversation-scoped `(sent_at, message_id)` keyset cursor; relative time scopes are frozen in that cursor so later pages cannot drift.
- **`find_context` digest (`recall_digest.go`):** `mode="digest"` lists the user's other conversations with messages in a window, newest activity first, each with its counts and the last message from each side cut to 240 characters.
  It makes no model call and a fixed number of queries (`datastore.ListChatActivity`).
  The default window starts at the user's message before the one the turn answers, which the agent passes with `WithAnsweringMessage`.
  A turn that answers no saved message (a scheduled job, a webhook) starts at the thread's newest message, and a thread with neither gets the last 24 hours; the result's note says which.
  An explicit `time_scope` needs a start, since `before X` alone would count the whole account.
  Archived, sandboxed, relay and job-only conversations are listed, because `list` and `conversation` already show them, and marked under `activity`; a relay channel's row carries the `source=external` note.
  A sandboxed chat is refused, and so is a thread relayed from a channel even with its sandbox off: others can prompt the agent there, and one call would hand them the account's recent activity.
  The owner's own Discord DM thread is allowed, and a failed relay lookup refuses.
- **`list` conversations:** Empty shells (no messages / nil `last_message_time`) are excluded via `ChatFilters.HasMessages` so they do not crowd out real conversations under Postgres `DESC NULLS FIRST` sort.
  Unlike the HTTP sidebar list, agent discovery includes archived threads so imported history can be read with `find_context` without rehydrating it.
- **`list` jobs:** Emits `next_runtime` for non-terminal jobs only; does not echo raw `schedule_input` (e.g. "in 5 minutes" next to `complete` is noise).
- **`list` files by folder:** `folder` filters to a gallery folder and everything beneath it (`FileAttachmentFilters.FolderPrefix`), normalized with `models.NormalizeFolder` so case and slashes do not matter, and each row shows its `folder`.
  An invalid folder is reported to the model without querying.
- **Folders for generated images:** `generate_image` takes an optional `folder`, validated before any image is generated (and paid for), and echoes where the images went.
  `move_files` takes up to 100 ids from `list`, reports how many moved, and notes when some were skipped.
  It also renames: an optional `name` with exactly one id sets that file's display name (`Datastore.RenameGalleryFile`, via `models.NormalizeFileName`, which keeps the current extension when the new name has none; a chat-reuse copy's id renames its original).
  `folder` is optional too, but a call needs one of the two; a bad name is refused before anything moves.
- **Agent file edits swap objects:** append and patch upload a new object and move the row's `s3_key` with `Datastore.SwapAgentFileObject` (a compare-and-swap on the old key), retrying on the fresh text when another writer won, then release the replaced object unless a reference row still uses it (`storage.ReleaseReplacedObject`).
  A create or a successful swap announces itself through `internal/filechange` (ADR 0x043 §3), so the private build can push the file into the conversation's container.
  A created file always records `created_by_chat_id` (and the personality when there is one), so a conversation's agent files can be listed (ADR 0x043 §4); ownership still follows the personality first.
  Patches are unified diffs located by their text, nearest the header's line number; counts are ignored, and all hunks apply or none do.
- **`list` files by origin and as a tree:** `origin` (`agent`/`user`) filters on `FileAttachmentFilters.Origin`, agent rows carry `origin: "agent"`, and `view="tree"` replaces `items` with a `tree` drawing of the page's paths (`list_tree.go`).
  A tree defaults to the largest page (200), since it only draws one page.
- **`find_context` reads unchunked text directly:** fetch mode reads a text file with no chunks (`chunk_status` not `chunked`: agent files, uploads not chunked yet) from the object store through `ReadFileText`, capped at 24,000 characters; chunked files still page through chunks.
  A document with no chunks (uploaded before documents were indexed) is read the same way through `ReadDocumentText`.
- **Documents are read, never written:** `ReadFileText` and every write action of `agent_file_write` refuse a document (`refuseDocumentAsText`), even one the agent owns or was granted, because what is read as text may be written back and extracted text written over a document destroys it.
  `agent_file_read` is the one text path that goes through `ReadDocumentText` instead, and reports such a file as not editable.
- **`list` pagination:** Files/conversations/jobs (and personalities/skills) accept `page` + `limit`; results include `page`/`total_count`/`has_more` and a note that suggests `page=N+1` when more remain.
- **Human vs agent descriptions:** Built-in user-toggleable tools provide `FunctionToolDefinition.HumanDescription` for presentation.
  `internal/agent.GetAvailableTools` trims and prefers that field, but falls back to `FunctionToolSpec.Description` when a runtime/external tool omits it or supplies only whitespace.
  Provider-facing tool prompts remain unchanged on `FunctionToolSpec.Description`.
- **Spec parity:** `toolconstants_test.go` asserts OpenAI function tool projection stays aligned with the shared catalog; Claude schema sanitization is tested in `internal/agent/provider`.
- **Execution location:** Some tools are defined here only as shared schema/registration (`run_subagent`) while execution lives in `internal/agent` to reuse chat/user/provider context safely.
- **Sandbox policy:** every catalog entry declares a `SandboxPolicy` (`sandbox_policy.go`): `SandboxNever` (the zero value, so an undeclared tool fails closed) is never offered in a sandbox, `SandboxDefaultOff` is offered but starts in a new sandbox's `disabled_tools`, and `SandboxAllowed` is offered as in any chat.
  Every tool that is not `SandboxAllowed` is registered as a sandbox default-off tool from `init()` (`models.RegisterSandboxDefaultDisabledTool`; a build adding tools registers its own), so the Tools tab of a new sandbox simply shows them unticked.
- **Sandboxed chats:** `sandbox.go` holds the one rule set for a chat with `Chat.IsSandboxed()`.
  `memoryReadableBy` (a fetch by id) allows only a Chat-scoped memory or checkpoint summary of this conversation; `conversationReadable` allows only the chat itself; `fileInChatScope` allows only files uploaded to this conversation.
  Search retrieval is scoped in SQL (`GetRelatedMemories` takes the sandbox flag, `GetRelatedSummaryMemories` the one chat), and `find_context` lifecycle events list only folds of this chat's own memories.
  `list` refuses jobs, skills and personalities, lists conversations as just this one (so the model can reach its own id for `find_context`), and lists only this conversation's own files (`listSandboxFiles`); `move_files` refuses, and `update_scratchpad` writes the chat's own sandbox scratchpad (its shared sandbox's when it is in one), never the personality's.
  `create_memory` always writes a Chat-scoped memory in a sandboxed chat, whatever scope was asked.
  A hidden memory, an unknown id and an ambiguous id prefix give a sandboxed chat the same `not found` error (`resolveMemory`).
  Refusals share `sandboxedNote`, so the model gets one consistent message.
- **One save path (ADR 0x059):** `create_memory` saves through `internal/memorysave`.
  Its optional `about` names (and `[[Name]]` links in the content) file the fact under those subjects' entity pages: created, appended as a bullet, or skipped with a reason, which the result lists under `entities` (or `note` when no page could be touched).
  Its optional `confidence` (low, medium, high) is read by `memoryConfidenceArg`: a missing or wrong value saves the default and never costs the memory.
  `entity_write` is for curating whole pages; its `append` creates a missing page and says so in the result's note.
- **Memory provenance:** `CreateMemoryToolWithOrigin` writes the origin the agent computed for the turn (external in a Discord relay thread); its optional `speaker` argument names the Discord user a memory came from and is ignored elsewhere.
  `find_context` shows external memories through the shared formatter (`source=external(...)`) and marks a relay thread's summary chunks with `provenance`; distillation material carries the same note.
- **`find_context` images are context-only:** an image fetched in fetch mode is returned with `FileAttachment.ContextOnly`.
  The model sees it, and the reply shows it to the person as a reference row (`Datastore.CreateContextReference`) instead of a fresh copy, so it adds nothing to the gallery and the Discord relay does not post it.
- **`find_context` fetches files made earlier in the turn (`recall_turn_files.go`, what-iff#547):** a tool's output file has no row or ID until the reply is saved, so the agent loop passes the turn's pending files on the context (`WithPendingTurnFiles`) and fetch by name checks them before the store (the file just made wins a name clash).
  An image comes back `ContextOnly` with no ID (so it is not saved twice), text inline like an unchunked file, anything else as a note to fetch it next turn; near misses list pending names among the suggestions.
  `move_files` reaches them too: a name in `ids` that is not an id names a pending file, and the rename or folder is applied to the attachment the reply saves (`WithPendingTurnFileEditor`), with the same name rule as `RenameGalleryFile`.
  A name that matches none of them is refused with the pending names it could have used, or a note that there are none and that an image seen without an id cannot be moved by name (`notAFileIDMessage`, what-iff#763).
  Fetch by ID cannot reach such a file: it has none until it is saved.

## Testing

- `catalog_human_description_test.go` — every built-in user-toggleable catalog entry has non-empty human-facing copy distinct from its agent-facing prompt; runtime/external definitions may omit it and rely on the API fallback contract.
- `list_test.go` — unified list kinds (filters, scopes, empty-conversation / terminal-job omission, origin and tree view).
- `agent_files_test.go`, `agent_files_patch_test.go`, `entity_test.go` — agent files (ownership, user files read-only, retries, paging, heading search, sandbox refusal), diff application, and the entity tools, against in-memory fakes.
- `diagram_workshop_test.go` — the workshop actions with a fake: not offered without one; create from Mermaid, layout saved, render shown and kept as the preview; a layout that would add problems refused, file unchanged.
- `diagram_test.go` — the diagram tool over the agent file fakes: `list` showing the preview of the current version, or saying there is none; create, every change and list on an agent's diagram, refusals leaving the file byte-identical, a user's diagram readable but changed only with a grant (one saved version, only the label's bytes changed), compressed and non-diagram files, sandbox refusal.
- `tool_helpers_test.go` — marshaling and validation utilities.
- `toolconstants_test.go` — schema parity with shared specs.

## Related documentation

- [Architecture summary](../../../docs/ARCHITECTURE_SUMMARY.md) — agent layer and tools; **Model context** for how tools attach to chat turns.
- [ADR 0x036](../../../docs/adr/0x036-agent-memory-archive.md) — `archive_memory`.

- **Mode and skill authoring (`configuration_tools.go`):** specs and parsers for `create_mode`, `update_mode`, `create_skill`, `update_skill` (RequiresApproval, Loadable).
  `OnlyAdds` marks the calls that need no approval; `ApplyTextEdits` / `AppendText` are the find-and-replace and append helpers (adds are de-duplicated).
  Empty strings mean "leave it", as in the personality tools.
