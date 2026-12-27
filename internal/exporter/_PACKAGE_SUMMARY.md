# internal/exporter

Clean, id-stripped **projection** of a user account into an export ZIP tree. It
deliberately drops raw Postgres identity so an export loads into any account without primary-key
collisions — unlike the admin ZIP backup (`internal/datastore/accountbackup.go`), which preserves
source UUIDs for clone-style restore.

## What it produces (into a `Tree` sink)

- `conversations.json` — Anthropic (Claude) shape, so exports round-trip back through our own importer
  (`internal/handlers/chat/anthropic_import.go`). `chat.ID` is emitted only as the dedup `uuid`, never
  persisted as a DB key on import. Optional `whatiff_*` fields preserve checkpoint/window, personality
  association, and continuation UI state without affecting standard Anthropic consumers. `ParseConversations`
  reverses this for the account-import path.
  `whatiff_context_scope` carries a chat's context scope; it is omitted for an ordinary (`account`) chat, and an export without it imports as `account`.
  `whatiff_folder` carries the folder or shared sandbox the chat is in (id, name, scope); its shared scratchpads are written on each of its conversations.
  Each message can carry its own `whatiff_*` fields (`MessageExtras`: kept out of memory, bookmarked, the model, personality and mode of a reply).
- `personalities/{id}/personality.json` — source personality ID, name, system prompt, scratchpad with its update prompt, auto-pin, look, voice, background model and turn settings
  (self-contained).
  `expressions_enabled` is a pointer: absent in an older export, which reads as on. Source IDs are relationship references and are remapped on import.
  An imported SillyTavern card's passthrough blob rides along as `character_card` so account import keeps it.
- `personalities/{id}/sillytavern.json` — the personality as a `chara_card_v2` document (`WriteSillyTavernCards`, built by `internal/stcard` with the account's username as `creator`).
  It is a courtesy export for other tools; account import reads `personality.json`, not this file.
- `entities.json`, `skills.json`, `modes.json`, `jobs.json` (`sections.go`) — JSON arrays of allowlisted fields, written by `WriteSection` and read by `ParseSection`.
  Models are named rather than identified, a mode's recommended model included, since their ids differ between deployments.
- `files/manifest.json` — inventory of the user's S3 objects (keys/sizes/etags); no bytes (those are in the files export).
- The files export's projection (`filesbundle.go`): `FileExportCategoryOf` classifies each file row, and `FileExportPath` places it in a part (category directory, sanitized folder and name, id prefix; never outside the archive).
  `ShouldDeflate` picks deflate for text and store for media, and `StorageAreaOf`/`StorageTally` build the summary comparing stored objects with exported ones.
  The manifest shapes (`FilesManifestHeader`, `FilesManifestEntry`, `FilesExportSummary`) and the not-included list (`FilesNotIncluded`) live here.
- `manifest.json` — schema version, export time, account, per-section counts.
  The conversation count is what `conversations.json` holds (`ConversationsWriter.Written`): chats with no exportable message are omitted from both.

(Memories are not projected here; the export embeds them as a nested `memories.zip` in the existing
memory-export format so `ds.ImportMemories` consumes them directly.)

## Shape

- `Tree` is the sink: `ZipTree` (production, over `archive/zip`) or `MemTree` (tests). The projection
  is pure and unit-tested; conversation output is deterministic (canonical ordering).
- `ConversationsWriter` streams `conversations.json` one conversation at a time (callers add them in canonical order), and `ZipTree.Create` opens an entry for such streamed content.
  Its bytes are identical to encoding the whole array at once; `BuildConversationsJSON` sorts and then uses it, and a test pins the equivalence.
- Orchestration (fetch → project → ZIP → S3 → presign → email; and import) lives in
  `internal/handlers/accountexport`; the datastore fetchers are in `internal/datastore/accountexport.go`.

The richer git-bundle projection (per-checkpoint history replay, `gitbundle` subpackage) is deferred
to branch `export-account-followup`.
