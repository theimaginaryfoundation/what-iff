# Package: `internal/memorysave`

## Role

The one save path for what agents keep (ADR 0x059): store a memory, then file the fact under the entity pages of the subjects it is about.

## Responsibilities

- Store a memory (embedding plus row) for `create_memory` and other savers.
- Decide, per subject, what happens to its entity page: create it, append the fact as a bullet, leave it unchanged, or skip it with a reason.
- Carry that decision out against the datastore, turning races into the right outcome (a create that loses the name becomes an append).
- Link the page line to the other pages it mentions (`LinkMentions`, `link.go`), so pages built from saves form a graph instead of isolated pages.
- It does **not** read entities into a turn's context (pre-turn retrieval, ADR 0x056) and does **not** rewrite or condense pages (that is `entity_write`).

## Key types and entry points

- `Plan(PlanInput) PlanResult` (`plan.go`) — the pure routing decision.
  Callers can preview it; tests table-drive it.
- `LinkMentions(text, known, exclude)` (`link.go`) — the deterministic linker: writes the first mention of each known entity as `[[Title]]` (or `[[Title|shown]]`).
- `Service.Save` (`service.go`) — store the memory, then file it under pages.
  A page failure never fails the save; the returned error is about the memory only.
- `Service.FileUnderEntities` — file a fact under pages without storing a memory, for a caller that stored the memory itself (a checkpoint's memory extraction, ADR 0x058 §6).
- `Service.Preview` — the plan against the pages as they are now, writing nothing.
- `Request.Source` (`SourceAgentTool`, `SourceExtraction`) records who saved; the rules are the same for both but the deleted-page one below.
- `Outcome` / `Result.Entities` / `Result.Note` — what happened to each page, reported back to the model in the `create_memory` result.
  `Outcome.Written` is the line put on the page, with its links, so the model can report what it saved.

## Dependencies

- **Inbound:** `internal/agent/tools` (`create_memory`, and `entity_write` for `AppendLine`); `internal/agent` (`memory_pages.go`: checkpoints call `FileUnderEntities`).
- **Outbound:** `internal/datastore` (entity errors; `*datastore.Datastore` satisfies `Store`), `internal/models`, `ent` (the `CreateMemory` return type).

## Non-obvious decisions

- The memory is always stored, so recall by meaning is unchanged; pages are an index by name on top.
- No page is touched for a thread-scoped memory, in a sandboxed chat, for an external (Discord relay) memory, or when the content reads like a log entry (`LooksLikeLogEntry`: only the opening is checked).
- Subjects naming the user or the assistant get no page (skipped with `ReasonSelf`; `NoEntitiesSelf` when nothing else is left): "user", "me", "you" and the like, plus `Request.UserName` (and its first word) and `Request.AssistantName`.
  They do not count toward the three.
  The result's `Note` says which.
- A page whose last writer was the user (no `last_personality_id` and no `last_chat_id`, which the Memories panel edit clears) is never changed by a save (`PageStateOf`).
- An extraction save never makes a page again that an agent deleted (`PageState.Deleted`, read from the archive with `HasArchivedAgentEntity`; skipped with `ReasonDeleted`).
  An agent's own save does, and a user's delete removes the row, so nothing can be checked for it.
- Subjects come from `about` plus `[[Name]]` links in the content, de-duplicated by normalized key, at most `MaxSubjects` (3).
- On a page, a link to the page's own subject is written as plain text, so a page never links to itself.
- Cross-links (#621) are added by code, not asked of the model, to the page line only; the stored memory is never changed, so its embedding and recall stay as written.
  The pages a line may link to are the ones the conversation sees (`ListVisibleAgentEntities`, names only, at most 500) and the other subjects of the same save.
  A name is linked where it is first mentioned: not inside code, a link or a URL, not when the page already links it, at most `MaxAutoLinks` (4) a line.
  A title that starts with a capital is linked only from a capitalised mention (a page "Home" is not linked from "home"), and names under three characters are never linked.
  A subject the text does not name gets no link, since nothing is appended to the fact as written.
  A failed name list means no links to existing pages, never a failed save.
- Duplicate checks ignore link markup, so a fact written with and without `[[ ]]` is the same fact.
- An append re-checks the page it actually changes (inside the datastore's compare-and-swap), so a fact that arrived concurrently is reported `unchanged`, not doubled.

## Testing

- `link_test.go` — the linker (first mention, capital rule, masking, caps, idempotence).
- `plan_test.go` — the routing table (create, append, user-curated, already there, page full, links, de-duplication, the subject cap, invalid names, every no-page reason) and `LooksLikeLogEntry`.
- `service_test.go` — `Save`, `FileUnderEntities` and `Preview` against an in-memory fake store, including the create-then-exists race, write and read failures, and embedding errors.
- `internal/datastore/memorysave_integration_test.go` — the service against the real entity writes on sqlite (needs CGO, like the other datastore tests).

## Related

- `docs/adr/0x059-unified-save.md`, `docs/adr/0x034-agent-files-and-entity-wiki.md`.
