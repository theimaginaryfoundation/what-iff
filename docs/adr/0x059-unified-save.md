# ADR 0x059: One save path for memories and entity pages

- **Status:** Proposed
- **Date:** 2026-12-06
- **Deciders:** What Iff maintainers
- **Builds on:** ADR 0x034 (agent files and the entity wiki), ADR 0x036 (agent memory archive)
- **Related:** ADR 0x056 (extended context fetching: pre-turn entity retrieval), the agentic memory extraction loop (Tier 2 entity writes call the API below)

## Context

Agents have two ways to keep a fact about a person, place or project:

- `create_memory` stores a memory that is embedded and recalled by meaning.
- `entity_write` keeps a short wiki page about one subject, looked up by exact name (ADR 0x034).

In practice agents use the first all the time and the second almost never.
A heavy user's personality saves memories several times a session, many of them written as log entries ("Today we worked on …"), and has written almost no entity pages.
Looking at the two tools from the model's side explains it:

1. **`create_memory` is always offered; the entity tools are loadable.**
   To write a page the model must first notice `entity_write` in the list of loadable tools, call `load_tools`, and only then call it.
   A tool that is one call away beats one that is three calls away every time.
2. **The entity write takes several calls and can fail.**
   `write` fails when the page exists and `update` replaces the whole page, so the safe sequence is `entity_get`, then `write` or `append`.
   `create_memory` takes one call and does not fail.
3. **The names point to different habits.**
   "Remember this" maps onto `create_memory`.
   `entity_write` with an `action` enum reads as an admin interface.
4. **Entity pages have no visible payoff.**
   Memories come back by themselves in later turns.
   An entity page comes back only if the agent reads it, which it rarely does (ADR 0x056 fixes this on the read side).
5. **Every save is a choice.**
   Memory, entity or file: the model has to classify each fact before it can save it, and the cheapest choice wins.

Embeddings are the right recall path for what agents save, so `create_memory` is the right tool to reach for.
The problem is that what it saves never reaches the entity pages.

## Decision

### 1. `create_memory` is the one save entrypoint, and it can file a fact under a subject

`create_memory` keeps its name, its required fields and its always-on place in the tool list, so existing personalities, prompts and conversation history keep working.
It gains one optional field, `about`: the names of up to three people, places, projects or things the memory is about.
`[[Name]]` links in the memory text count as `about` names too, so an agent that writes "[[Dana Lee]] prefers tea" gets the same result as one that passes `about: ["Dana Lee"]`.

The memory is always saved, so recall by meaning is unchanged.
Then the system, not the model, decides what happens to each subject's entity page.
That decision is a plain function, described next.

### 2. The routing rules

The router gets the request (content, scope, subjects, provenance, sandboxing, source) and the current state of each subject's page.
It returns one outcome per subject.

No page is touched at all when:

- the memory is **thread-scoped** (`Chat`): entity pages are account- or personality-wide, and a thread-only fact should not leak into them;
- the chat is **sandboxed**: a sandbox never writes account content (ADR 0x034 already refuses `entity_write` there);
- the memory's provenance is **external** (a Discord relay): other people's claims do not edit the owner's pages;
- the content **reads like a log entry** (a leading date or time, or an opener like "Today", "Tonight", "This session"). The memory is kept, and the result tells the agent to save any lasting fact about the subject as its own short memory. Pages collect facts, not diary lines.

A subject that names **the user or the assistant** gets no page. Facts about the user are already what memories are for, and a page named after the user or the personality only collects everything:

- The words "user", "the user", "me", "myself", "I", "you", "yourself" and "the assistant" count as such a subject.
- So does the user's name as the model is told it ("The user's name is …"), and the first word of that name when it has several, since models write the given name.
- So does the personality's name.
- Matching ignores case and applies to `[[links]]` as well as `about`.
- Each such subject comes back as skipped, with "facts about the user or yourself need no subject", and does not count toward the three.
- When it was the only subject, no page is touched and the result's note says why. The memory is saved either way.

A live A/B of the tool wording found models do put the user in `about`, so this is enforced in code as well as asked in the description.

Otherwise, for each subject, at most three (three per fact, when a checkpoint merged several new facts into one memory):

| Page state | Outcome |
|---|---|
| Invalid name (empty, over 200 characters) | skipped |
| No page with that name | **created**, with the fact as its first line |
| Page last edited by the user | **left alone** (hand-curated pages are never changed automatically); the result says so |
| Page already holds the fact (same text, ignoring case and spacing) | unchanged |
| Adding the fact would go over 5,000 characters | skipped; the result asks the agent to condense the page with `entity_write` |
| Otherwise | the fact is **appended** as a bullet |

A page counts as user-edited when it has no "last written by" personality or chat.
A user edit in the Memories panel already clears both (ADR 0x034 §9), so existing data needs no migration.

On the page, a `[[Name]]` link to the page's own subject is written as plain text, so Dana's page does not link to itself.

#### Cross-links

Dogfooding showed saved pages standing alone: they named other people and projects in plain text, so entity lookup had nothing to follow.
The system links them, not the model (#621).
When the page line is built, the first mention of each other entity is written as `[[Name]]` (or `[[Name|as written]]` when the wording differs from the page's title).
The entities it may link to are the pages the conversation can see, plus the other subjects of the same save, whose pages exist once the save is done.
The stored memory is never rewritten, only the page line, so recall and embeddings are unaffected.

To keep it from becoming noise:

- a name is linked once per line and not again where the page already links it, so a page links an entity where it first says it;
- at most four links a line, none inside code, an existing link or a URL;
- a title that starts with a capital letter is linked only from a capitalised mention, and names under three characters are never linked;
- a link the model wrote by hand is left as it is, and counts as the entity's link;
- a fact that differs from one already on the page only in its link markup is the same fact.

The tool wording also asks the model to write the other people and projects a fact turns on as `[[Name]]`, which is how a name with no page yet gets one (it counts toward the three subjects).

The save also takes an optional `confidence`: `low`, `medium` or `high`, the same three levels checkpoint extraction uses.
Three is enough: a model can tell what someone said plainly from its own guess, but not 70% from 80%.
`high` is described as something the person said or confirmed, so it is not the answer for everything.
A missing or unknown value is saved as `medium`, and never fails the save.

### 3. The result shows what happened

The `create_memory` result keeps its fields (`success`, `memory_id`, `content`, `scope`) and adds `entities`: for each subject, the page name and what happened (`created`, `appended`, `unchanged`, `skipped`) with the reason.
The model sees every page change it caused in the same turn, and so does the user, on the tool-call card.
A page failure (a write that loses a race three times, a database error) never fails the save: the memory is already stored, and the outcome says the page was skipped.

### 4. `entity_write` is for curating pages

`entity_write` and `entity_get` stay loadable.
Their job is now curation: rewriting or condensing a page, merging duplicates, deleting a wrong one.
Two changes make that easier:

- `append` creates the page when it does not exist, instead of failing, so adding a fact is one call either way.
- The description starts by saying that single facts go through `create_memory` with `about`, and that `entity_write` is for editing a page as a whole.

### 5. An internal API for automatic saves

The routing and writing live in `internal/memorysave`, not in the tool:

- `Service.Save(ctx, Request)` stores the memory and routes it to entity pages (what `create_memory` calls).
- `Service.FileUnderEntities(ctx, Request)` routes a fact to entity pages without storing a memory, for a caller that saved the memory itself.
- `Plan(...)` is the pure routing decision, so callers and tests can see what would happen without writing anything.

`Request.UserName` and `Request.AssistantName` carry the names the router keeps out of pages. The `create_memory` handler fills them from the turn: the user's name as the model is told it, and the chat's personality name. A caller that leaves them empty still gets the generic words ("user", "me", …) dropped.

`Request.Source` says who is saving: `agent_tool` or `extraction`.
The rules are the same for both but one: an extraction save never makes a page again that an agent deleted while its archived copy is still there (`HasArchivedAgentEntity`).
A checkpoint runs unattended, so it should not undo a delete; an agent saving a fact in a chat still makes the page again.

Every checkpoint calls this API for the memories it creates (ADR 0x058 §6), with the extraction loop on or off, so automatic writes follow the same guards: user-edited pages are never touched, and every change comes back as an outcome in the compaction log.

## Alternatives considered

- **A new `save` tool replacing `create_memory` and `entity_write`.** Cleaner name, but it breaks every prompt and personality that names `create_memory`, and the model's existing habit is the whole asset. Rejected; `create_memory` grows instead.
- **Make the entity tools always-on.** Costs their schemas (about 1,000 tokens) on every request and still leaves the classification choice with the model. Rejected.
- **A background model decides the subjects and rewrites the page.** It would catch facts the agent did not tag and keep pages tidy, but it costs a model call per save, is hard to test, and makes page changes harder to explain. The agent already knows what it is talking about. Kept as a possible later step (see open questions).
- **Infer subjects from capitalised words.** Too noisy: sentence starts, product names and the user's own name would all become pages. Rejected; the agent names subjects, or links them.
- **Route log-style memories into a "Timeline" section of the page.** Pages would fill up with diary lines and hit the 5,000-character cap within weeks. Rejected for now.

## Consequences

- An agent that already saves memories builds entity pages without learning a new tool. It only has to say who or what the memory is about.
- A fact can now exist twice: as a memory and as a line on a page. Pre-turn retrieval (ADR 0x056) should prefer the page and drop memories it already covers.
- Pages grow by appending bullets. Over time they need condensing, which is `entity_write`'s job (by the agent, or later by the extraction loop).
- The tool-call card is the only record of an agent's page change. There is still no page history (ADR 0x043).

## Open questions

1. Should user-edited pages be fully closed to automatic appends, or accept appends that the user can see and undo? Today they are closed.
2. Is the log-entry check right? It looks only at how the text starts, so it catches "Today we …" and dated entries but not every log-style memory.
3. Is three subjects per memory the right limit?
4. Should the extraction loop condense pages that get close to the cap, with a background model?
5. Does each page need a short change history (what was appended, by which save, with undo)?
   Checkpoints now write pages unattended (ADR 0x058 §6) without one: the compaction log lists each change, but there is no undo.
6. Pages read like a log (#622). Is that structural? Yes: nothing in the save path ever composes a page, it only appends the memory's own sentence, so a page is the memories in the order they arrived.
   The issue asks to observe first; this ADR does not change the shape yet.
   If it persists, the sketch is a bounded "compose" step run when an append would take a page past a soft size (say 3,000 of its 5,000 characters), not on every save: a utility-model call that rewrites the page as a two-or-three sentence summary plus a deduplicated fact list.
   It must keep every `[[link]]`, never run on a page the user edited last, fall back to the plain append on any failure or on output that drops a link or goes over the cap, and be undoable.
   That last point is question 5 again, and it is why composing is not done here: it replaces agent-written text, so it needs the change history first.
   Provenance (which memories a line came from) needs a place to live: a column or table of memory ids per page, since a marker inside the body would show to the user and the model.
