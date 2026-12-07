# Package: `internal/memorysave`

## Role

The one save path for what agents keep (ADR 0x059): store a memory, then file the fact under the entity pages of the subjects it is about.

## Responsibilities

- Store a memory (embedding plus row) for `create_memory` and other savers.
- Decide, per subject, what happens to its entity page: create it, append the fact as a bullet, leave it unchanged, or skip it with a reason.
- Carry that decision out against the datastore, turning races into the right outcome (a create that loses the name becomes an append).
- It does **not** read entities into a turn's context (pre-turn retrieval, ADR 0x056) and does **not** rewrite or condense pages (that is `entity_write`).

## Key types and entry points

- `Plan(PlanInput) PlanResult` (`plan.go`) — the pure routing decision.
  Callers can preview it; tests table-drive it.
- `Service.Save` (`service.go`) — store the memory, then file it under pages.
  A page failure never fails the save; the returned error is about the memory only.
- `Service.FileUnderEntities` — file a fact under pages without storing a memory, for a caller that stored the memory itself (the extraction loop's Tier 2 entity writes).
- `Service.Preview` — the plan against the pages as they are now, writing nothing.
- `Request.Source` (`SourceAgentTool`, `SourceExtraction`) records who saved; the rules are the same for both today.
- `Outcome` / `Result.Entities` / `Result.Note` — what happened to each page, reported back to the model in the `create_memory` result.

## Dependencies

- **Inbound:** `internal/agent/tools` (`create_memory`, and `entity_write` for `AppendLine`); the extraction loop is expected to call `FileUnderEntities`.
- **Outbound:** `internal/datastore` (entity errors; `*datastore.Datastore` satisfies `Store`), `internal/models`, `ent` (the `CreateMemory` return type).

## Non-obvious decisions

- The memory is always stored, so recall by meaning is unchanged; pages are an index by name on top.
- No page is touched for a thread-scoped memory, in a sandboxed chat, for an external (Discord relay) memory, or when the content reads like a log entry (`LooksLikeLogEntry`: only the opening is checked).
- Subjects naming the user or the assistant get no page (skipped with `ReasonSelf`; `NoEntitiesSelf` when nothing else is left): "user", "me", "you" and the like, plus `Request.UserName` (and its first word) and `Request.AssistantName`.
  They do not count toward the three.
  The result's `Note` says which.
- A page whose last writer was the user (no `last_personality_id` and no `last_chat_id`, which the Memories panel edit clears) is never changed by a save (`PageStateOf`).
- Subjects come from `about` plus `[[Name]]` links in the content, de-duplicated by normalized key, at most `MaxSubjects` (3).
- On a page, a link to the page's own subject is written as plain text, so a page never links to itself.
- An append re-checks the page it actually changes (inside the datastore's compare-and-swap), so a fact that arrived concurrently is reported `unchanged`, not doubled.

## Testing

- `plan_test.go` — the routing table (create, append, user-curated, already there, page full, links, de-duplication, the subject cap, invalid names, every no-page reason) and `LooksLikeLogEntry`.
- `service_test.go` — `Save`, `FileUnderEntities` and `Preview` against an in-memory fake store, including the create-then-exists race, write and read failures, and embedding errors.
- `internal/datastore/memorysave_integration_test.go` — the service against the real entity writes on sqlite (needs CGO, like the other datastore tests).

## Related

- `docs/adr/0x059-unified-save.md`, `docs/adr/0x034-agent-files-and-entity-wiki.md`.
