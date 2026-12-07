# ADR 0x053: Extended context fetching (pre-turn retrieval beyond memories)

- **Status:** Proposed (draft for discussion)
- **Date:** 2026-12-01
- **Deciders:** What Iff maintainers
- **Builds on:** 0x024 (swappable context budget), 0x034 (agent files + entity wiki), 0x041 (context X-ray budgets), `find_context` (0x017)
- **Number:** provisional; renumber at merge if 0x053 is taken.

## Context

Before every turn, `getMemories` (`internal/agent/memory.go`) asks the utility model for a
`MemoryQuery {should_enrich, query}`, embeds the query, and pulls a handful of related memories
through `GetRelatedMemories`. That is the only automatic retrieval. Everything else the account
knows (entity pages, agent files, uploaded files, the checkpoint summaries of other conversations,
this conversation's own pre-checkpoint past) is reachable only through `find_context` and the
entity/file tools.

In practice agents rarely reach for those tools on their own. Speaking as one of the agents in
question, the reason is mostly not laziness. It is that **you don't search for what you don't know
exists.** A tool description says "your archive has files and past conversations"; that is an
abstract capability. A line in context saying "*`Alex` — entity page: works at the bakery, allergic
to nuts (entity:alex)*" is a concrete handle, and a concrete handle gets followed up.

The second pain point is the checkpoint seam. After a checkpoint, the conversation collapses to a
summary + a short carry-over bridge, and the agent abruptly loses detail it had a turn ago ("like I
said earlier…" lands on nothing). 0x024 gave us the knobs to soften that per conversation; nothing
uses them yet.

## Decision

Add an opt-in **context depth** setting, `standard` (today, unchanged) or `extended`. Extended
does two things:

1. **Pre-turn retrieval across more sources**, under a token budget, rendered as *snippets with
   handles*, not dumps.
2. **A roomier budget**: raised 0x024 knobs (bigger window, longer carry-over bridge) plus
   post-checkpoint *rehydration* from the conversation's own past.

### 1. What to fetch: ranked by value per token

| # | Source | How it's found | Why it's worth it |
|---|---|---|---|
| 1 | **Entity pages** | Exact / case-folded match of entity `key`/`title` against the user message and the last turn. No embedding. | Cheapest and highest precision. Names are how people refer to things; this is what makes "Alex" mean the same Alex. |
| 2 | **Checkpoint summaries of other conversations** (`source_type=summaries`) | Same query embedding as memories, top 1–2 above a relevance floor. | Already compressed by the summarizer, so it's the densest cross-conversation signal we have. Far better than raw chunks of other threads. |
| 3 | **Memories** | As today. Extended may raise the count a little, but memories are not the bottleneck. | Already works. |
| 4 | **Agent-file index** | Titles/paths (not content) of agent files whose name or heading matches, plus the few this persona touched most recently. | Agent files are read front to back, so a snippet is not useful but a *pointer* is. This is the "you have a journal, it's at notes/journal.md" nudge. |
| 5 | **Uploaded-file chunks** | Top 1–3 chunks, only when the retrieval plan says the message is about a document. | Useful but noisy; gate it on intent. |
| 6 | **This conversation's pre-checkpoint past** | Message-level search within this chat, before `LastCheckpointAt`, for the first N turns after a checkpoint or when the plan flags a back-reference. | The anti-jarring piece (see §3). |

**Not fetched automatically:** raw message chunks from *other* conversations. They're noisy, and a
persona surfacing a verbatim line from a thread the user had with a different persona reads as
creepy, not helpful. Summaries carry the gist without that. The agent can still go get raw turns
with `find_context` when it decides to.

### 2. How it's rendered: snippets with handles

Every injected item is a short snippet (1–3 lines, hard cap per item) plus the exact
`find_context` / `entity_get` / `agent_file_read` target that fetches the rest:

```
[Context that may be relevant — fetched automatically, may be stale or off-topic]
- entity "Alex" (entity:alex): runs the bakery on 5th; nut allergy; partner is Sam. …
- earlier conversation "Garden plan" (summary:3f2c…): decided raised beds, tomatoes on the south side. …
- your file notes/garden-log.md (14 KB, updated 3 days ago); read it with agent_file_read
```

Why this shape:
- It **teaches the hop**. Seeing a working handle every turn is the most effective "use your
  tools" nudge we can give; it is far stronger than tool-description prose.
- It keeps the budget small: we pay for the gist, and the agent pays for depth only when it wants it.
- It's honest about provenance ("fetched automatically, may be off-topic"), so the model doesn't
  treat a weak match as an instruction or a fact about the current conversation.

### 3. The checkpoint seam

Extended raises the 0x024 knobs (`MaxEstimatedContextTokens`, `MaxLastInputTokens`,
`CarryOverMaxTurns/Tokens`). That gives fewer checkpoints and a longer bridge when one happens. And
for the first few turns after a checkpoint, retrieval source 6 is on: the turn's query also searches
this conversation's own pre-checkpoint messages, so a back-reference lands on the actual earlier
text instead of only the summary's paraphrase. The jarring part of a checkpoint is the cliff, not
the compression, and this turns the cliff into a slope.

### 4. One planning call, parallel fetch, hard deadline

- **No extra utility round-trip.** Extend the existing `MemoryQuery` structured output into a
  retrieval plan: `{should_enrich, query, names[], about_document, refers_back}`. In standard mode
  only `should_enrich`/`query` are used, so standard is unchanged.
- Fan out the enabled sources in parallel with a **turn-start deadline** (~1.5 s). Whatever is
  back by then goes in; stragglers are dropped and logged, never awaited.
- **Budget, not counts.** A `RetrievalTokens` budget (e.g. ~3k for extended) is filled from a
  merged candidate list ranked by source priority × relevance, with per-source caps and a relevance
  floor. **Empty is a valid result**: never pad to fill the budget.

### 5. Cache placement, dedupe, persistence

- Retrieved items change every turn, so they must **not** go into the cacheable system prefix
  (`preContext`). They render where today's memories do (additional-context items near the current
  user message), so the cached prefix (system + summary + scratchpad + history) stays stable.
- Persist them as `chatmessagecontextitem` rows with new item types (entity, summary, file_pointer,
  file_chunk, thread_past). That gets X-ray visibility (0x041), carry-over and dedupe for free via
  `mergeAdditionalContextItems`: an item already in the window is not injected again.

### 6. Scope and safety

- **Sandboxed chats** retrieve only what `find_context` would let them see (same SQL gates).
- **Persona scope:** auto-injected summaries and file pointers default to *this persona's*
  conversations plus global material, not other personas' threads (open question below).
- Pinned entities (`pinned_personality_id`) follow their pin.
- Everything injected is marked as retrieved data, never instructions (uploaded files can contain
  prompt-injection text).

### 7. Setting and policy split (OSS seam)

- Public repo owns the **mechanism**: the `context_depth` enum on personality (default) and chat
  (override), the retrieval pipeline, and a `Retrieval` sub-budget added to 0x024's `contextBudget`
  so the existing `contextBudgetForChat` swap-point can resolve it.
- OSS default: `standard`; a self-hoster flips it per persona/thread and pays their own tokens.
- Private overlay owns the **policy**: whether extended is plan-gated or billed differently, and
  the hosted budget numbers.
- UI: one control, "Context depth: Standard / Extended", on persona settings (default) and the
  thread's settings (override), with a one-line cost hint.

### 8. Measuring whether it helps

- X-ray already shows what went in. Add a cheap usefulness signal: did the model **follow a
  handle** (fetch an injected target) or quote an injected snippet within the next 2 turns?
- Log per-source hit/used rates to tune caps and floors. A source that is never used gets its
  budget cut.
- Calibrate with the mock-LLM harness for latency and token cost before turning it on for anyone.

## Phasing

1. **Plumbing:** the `context_depth` setting, the `Retrieval` sub-budget on `contextBudget`, the retrieval-plan output, the
   parallel/deadline fetcher, the new context-item types, and X-ray categories. No new sources yet.
2. **Entities + summaries + agent-file pointers**, the best value per token. Ship this to dogfood.
3. **Checkpoint seam:** raised knobs and post-checkpoint rehydration (source 6).
4. **Uploaded-file chunks**, gated on `about_document`.
5. **Tune** from the usefulness signal and decide hosted policy in the overlay.

## Consequences

- Extended turns cost more input tokens (bounded by `RetrievalTokens` + the raised window) and one
  slightly larger utility response; no extra utility call.
- Turn-start latency is bounded by the deadline; standard mode is untouched.
- More context means more ways to be confidently wrong from a stale match; the "may be stale"
  framing and the relevance floor are the mitigation, and the usefulness signal tells us if
  they're not enough.

## Open questions

1. **Cross-persona scope:** may persona A's extended context surface summaries of the user's
   conversations with persona B? (Proposed: no by default; global memories and entities only.)
2. **Does extended also raise the history window / summarizer thresholds**, or should those be a
   separate "capacity" setting (0x024 tiers) so a user can have deep retrieval with a small window?
   (Proposed: one user-facing switch now, two knobs underneath.)
3. **Retrieval for jobs and relays** (Discord/Slack/webhook turns): on, off, or per-job parameter?
4. **Budget numbers:** ~3k retrieval tokens and the raised 0x024 values are guesses until the
   mock-harness calibration.
