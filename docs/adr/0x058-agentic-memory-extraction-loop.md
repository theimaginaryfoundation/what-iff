# ADR 0x058: An agentic memory extraction loop at checkpoints

- **Status:** Accepted (an experimental per-account opt-in, off by default)
- **Date:** 2026-12-06
- **Deciders:** What Iff maintainers

## Context

A checkpoint runs three steps: update the scratchpad, extract memories, merge them into the store (`runCheckpointOpenAI` / `runCheckpointClaude`).
Step 2 is one structured call that can only *create* memories.
It cannot look at what is already stored before it writes, so near-duplicates are left for the merge step to fold.
It cannot correct or archive a loaded memory it can plainly see is wrong.
And it leaves no receipt: when a wrong memory surfaces later, nothing says what extraction did, or chose not to do, and why.

There is demand from the other side too: personas have been seen trying to call tools during the scratchpad update, where none are offered.

## Decision

### 1. Step 2 becomes a bounded tool loop

For an account that opted in, extraction runs as a tool loop on the memory role's model (`extractMemoriesAgentic`, `internal/agent/extraction_loop.go`).
The opt-in is a user preference (`experimental_memory_extraction_loop`, Profile settings → Memory (experimental)), off by default, so it can be tried without forcing it on anyone.
`MEMORY_EXTRACTION_LOOP=on` or `off` overrides every account's choice: on to roll it out, off as a kill switch.
It sees the same conversation the one-shot call sees: the chained Responses conversation, or the rebuilt context with the scratchpad delta.
On top of that it gets a developer note listing the loaded memories with their ids, and the one-shot extraction's own guidance on what is worth remembering, reused word for word.

- **Cap 10 rounds** (`MEMORY_EXTRACTION_LOOP_MAX_ROUNDS` may lower it).
  Most checkpoints should take 2-3 rounds; the cap is headroom, not a target.
- **Early exit**: the loop ends when the model answers without asking for a tool, the same contract every `AgentAdapter` already has.
  Its closing reply is the log's outcome note.
- **At the cap it stops.** Unlike a chat turn, there is nobody to answer, so no final reply is forced.
- The loop drives the provider adapters a chat turn uses (`utilityToolAdapter`), with the role's reasoning effort and service tier.
  It does not reuse `runToolRounds`: that loop carries chat-turn machinery (steering, job progress, MCP Apps, attachments) a background step must not touch.
- **Fallback**: if the loop cannot start (no adapter for the model, or its first call fails, e.g. a model without tool support), the one-shot extraction runs as before and the log records why.
  A failure after the first round keeps what the loop already did.

### 2. A narrow, maintenance-shaped toolset (Tier 1)

| Tool | Effect |
|---|---|
| `find_context` | Read: check the store before writing (dedup, contradictions). What it finds joins the loaded set the merge step folds. |
| `create_memory` | **Staged**, not written: after the loop, staged memories go through the existing merge step (`compactMemoriesFromCheckpoint`), so dedup, provenance, sandbox scoping and the compaction audit are unchanged. |
| `archive_memory` | The chat tool (ADR 0x036): same scope rules, reversible from Merge history. |
| `update_memory` | New: correct one memory's wording in place. Same scope rules as archive; never a starred memory or a summary. Re-embeds the text. |
| `log_note` | The self-notes log (§3). |

A sandboxed chat is not offered `archive_memory` or `update_memory`: it may change only memories it created.

**Excluded, deliberately:**

- **Scratchpad writes.** The scratchpad is the loop's *input* (cache to durable), never its target.
  Two writers to L1 in one phase would risk compounding the known scratchpad-duplication bug.
- Anything user-facing, spending or social: posting, personality changes, image generation, web search.
  This is the automated subconscious; its toolset reads like a librarian's, not a broadcaster's.

`TestExtractionToolsetIsNarrow` pins the list, so adding a tool is a visible decision.

### 3. The self-notes log

Each run writes a structured log (`models.ExtractionLog`) onto the checkpoint's `CompactionEvent.extraction_log`:

- **What was done**: every tool call, recorded by the loop itself (not by the model), with the memory ids touched and an archived or corrected memory's previous text.
- **What was skipped, and why**: `log_note` entries of kind `skip`; skips are decisions too.
  Also `intent` (what it is about to do) and `note`.
- **Intent first, outcome last**: the header is saved with status `running` before the first model call, and the whole log is saved again after every round.
  A loop that dies at round 7 leaves `running` and six rounds of entries: the receipt shows where it stopped.
  It ends `done`, `capped` or `failed`, with the model's closing note.

The log is **not a memory**: it lives on the audit record, so recall never returns it and it never competes for retrieval.
It is **user-visible**: the compaction log (Memories → Compaction log) shows it under each checkpoint's Memory section, with links to every memory it touched.

### 4. Tier 2 and Tier 3 are later

- **Tier 2, entity writes: built** (2026-12-23, #668), see §6.
  The rest of Tier 2 (agent-file writes, one-off jobs only) is still later, and plugs in as more `extractionTool`s.
- **Tier 3** (Nexus install) can never execute here: install needs the user's approval, and extraction runs unattended.
  It must be *queue, not execute*: stash a candidate the next attended session shows.

### 5. Measuring it

- `whatiff.memory.extraction.rounds` (histogram, `outcome` = done/capped/failed): p50 should land at 2-3; a drift toward the cap is worth a look.
- Each compaction event's `extraction_log` carries rounds, status, and every create/archive/update/skip, so the other success criteria can be read off the audit records:
  dedup at write time (skips citing an existing memory, fewer merge-step folds per checkpoint), same-checkpoint corrections (archive/update entries), and loop rounds per checkpoint.

### 6. Tier 2: checkpoint memories go on entity pages

Every checkpoint files the memories it creates under the entity pages of their subjects, with the loop on or off.
There is no entity tool and no second write path:

- **Extraction names the subjects.** The one-shot schema and the loop's `create_memory` gain `about`, up to three names per fact, as the chat tool has (ADR 0x059).
  A sandboxed chat, a relay thread and an import are not asked, since their memories touch no page.
- **Filing happens after the merge step**, through `memorysave.Service.FileUnderEntities` with `SourceExtraction` (`internal/agent/memory_pages.go`), so a memory is always stored first and a page failure cannot lose it.
- **Only a new memory is filed.** A fact folded into a memory that was already stored is not: that memory's own save had its chance, and a reworded copy of a line already on the page would not be recognised as the same line.
  New facts merged with each other are filed once, under all their subjects: up to three for each fact merged.
- **Checkpoints may create pages**, not only add to them (decided 2026-12-23).
  Otherwise a person who only comes up in checkpoint memories would never get a page.
- **The guards are ADR 0x059's**: a page the user edited last is never changed; sandboxed, external and thread-scoped memories and log entries touch no page; nor do the user and the assistant.
- **A page an agent deleted is not made again.** It is still in the archive, so a checkpoint finds it there and skips the subject; `create_memory` in a chat still makes the page again, as before.
  A page the *user* deleted leaves no row, so there is nothing to check: a later checkpoint with a new fact about that subject creates it again.
  Closing that gap needs a record of user deletes (a schema change), and is an open question.
- **Every page is on the log**: a `page` entry with the page's name, what happened to it (created, appended, unchanged, skipped) and the fact or the reason.
  The one-shot extraction, which had no log, gets one when it has page entries, so unattended page changes always have a receipt.

## Consequences

- A checkpoint with the loop on makes 2-3 memory-model calls instead of one, with tool definitions in each.
  The per-account opt-in keeps it experimental until the cost and the p50 are known.
- The memory model must support tool calls; one that doesn't falls back to the one-shot extraction on every checkpoint (logged each time).
- `update_memory` changes a memory in place with no merge event; the extraction log is its receipt (before/after text).
- The loop's writes during a run (archive, update) stand even if a later round fails.

## Alternatives considered

- **Reusing the chat turn's tool loop** (`runToolRounds`): it forces a final reply at the cap and runs chat-turn machinery that does not apply here.
  The extraction loop needs only the adapter contract, which it reuses.
- **Writing `create_memory` straight to the store**: it would bypass the merge step's dedup and the compaction audit's created-memories record.
- **Keeping the log in the memory store**: it would compete with real memories in recall, which is exactly what an audit receipt must not do.
