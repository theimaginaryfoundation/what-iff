# Package: `internal/handlers/accountexport`

## Role
Authenticated user account portability: ZIP export by email, a separate files export by email, and additive ZIP import.

## Responsibilities
- Enqueue and track asynchronous, email-only account exports and staged account imports.
- Build an id-stripped ZIP containing conversations, personalities, memories, entity pages, skills, modes, jobs, and a file inventory.
- Build the files export: the bytes of every stored file, streamed into one or more ZIP parts with a manifest per part, delivered like the account export.
- Validate bounded account-import ZIPs and restore the supported sections.
- Restore all of an export, or a caller-selected subset (an optional `selection` field on
  `/account/import` lists which personalities/conversations to restore, plus on/off toggles for memories with entity pages, and for skills, modes and jobs).

## Key types and entry points
- `Handler` — registers `/api/account/export`, `/api/account/files-export`, `/api/account/import`, and `/api/account/activity`, and (public, `RegisterPublicRoutes`) `/api/export-download/{token}` and `/api/export-download/{token}/file`.
- `ExportDownloadPage` (`download_page.go`) — where an emailed download link lands: an HTML page that starts the download and has a button for it.
- `DownloadExport` (`download.go`) — the file behind that page (`…/file`): verifies the `exportlink` token, then redirects to a 15-minute presigned URL, or serves the ZIP from a local store.
- `EnqueueExport`, `GetExport`, `EnqueueFilesExport`, `GetFilesExport`, `ImportAccount`, `GetImport`, `GetActivity` — HTTP entry points.
- `filesArchiver` (`files_archive.go`) streams file rows' objects into ZIP parts; `runFilesExport` (`files_export.go`) runs the job around it.
- `sections.go` — writes and restores `entities.json`, `skills.json`, `modes.json` and `jobs.json`, and turns the names of models into this deployment's ids.
- `pipedUpload` (`upload.go`) is the pipe from an archive writer into `storage.UploadStream`, shared by both exports.
- `GetActivity` returns the user's recent import/export audit rows (`ListAccountActivity`) for the
  screen's activity log — account exports (`account_export`), account restores (`account_import`),
  and ChatGPT/Claude imports (`chat_import`).
  The datastore exposes safe display metadata as a structured field rather than making the client
  interpret the persisted audit-message encoding.

## Dependencies
- **Inbound:** `internal/server`.
- **Outbound:** `internal/datastore`, `internal/exporter`, `internal/storage`, `internal/email`, `internal/agent/embedding`.

## Non-obvious decisions
- Export download URLs are emailed only and never stored on the `Job` response.
- **Emailed links outlive the signing credentials.**
  A presigned S3 URL dies when the credentials that signed it expire, and ECS task-role credentials rotate every few hours, well inside the promised 72 hours (`presignTTL`, for both exports).
  With `PUBLIC_API_URL` set (`UseDownloadLinks`), `presignBundle` emails an API link holding a signed token (object key + expiry, `internal/exportlink`) instead.
  Requesting its file presigns afresh for 15 minutes and redirects, so the pod never proxies the bytes; on a local store it serves the file with `http.ServeContent`, so a self-hosted install's logged link works too.
  The token is still the only credential and still only emailed; both routes check the key is an `exports/{userID}/*.zip` object, answer 410 when the link has expired or the export is gone, and are kept out of traces.
  Without `PUBLIC_API_URL`, emails carry presigned URLs as before.
- **An emailed link opens a page, not the file.**
  A browser or extension that blocked the redirect to storage left a blank tab, with nothing to say why.
  The page starts the download from a hidden frame, so it needs no script and stays on screen, button and advice included, when the frame is blocked.
  Its CSP allows only its own style (by hash) and frames from this server and the storage origin; `frame-src` applies to redirects, so the origin is read from a presigned URL that is never put in the page.
  Opening the page records nothing: `downloaded` goes in the owner's activity log when the file is requested by GET without a Range header, so a link preview that only reads the page is not a download.
  Scripts and other non-browser clients use the file address directly.
- The import `selection` is optional and backward-compatible: absent ⇒ import everything; present ⇒
  authoritative (only listed personalities/conversations restore, empty ⇒ none). Unselected
  personalities are skipped without inflating the `skipped` count (the user opted out, they were not
  duplicates). Memories are all-or-nothing (an account can carry thousands).
- Local development uses the filesystem store plus `email.NoopSender`, preserving the production flow without AWS.
- The OpenAI client used to regenerate memory embeddings on import is built on the server's shared provider HTTP client (passed to `NewHandler`), without a key: the transport supplies one per request.
- One API task builds two account exports at a time (`maxConcurrentAccountExports`); the rest wait in the `queued` phase, refreshing their job, and their timeout starts when they get a slot.
  A user gets one at a time per task (409), because an export can outlast its cooldown and a second would take a slot from someone else.
  That check is in process, like the slots, so a job left behind by a task that died never refuses the next export.
- **Cooldowns** (10 minutes for account exports and imports, an hour for files exports) are held in process and checked against recent jobs, so they hold across API tasks.
  A request that created no job gives its cooldown back, and so does a failed export.
  A failed import does so only if it never began restoring (an unusable archive, or no slot in time), because a later failure may have spent most of an import's embeddings.
- An account export runs under the server's lifetime too, so a shutdown stops it and marks its job failed.
  `Server.Shutdown` calls `Handler.Wait`, which gives interrupted exports and imports a few seconds to write that; a job whose process died first is reconciled at a later startup.
  An archive whose link could not be made or emailed is deleted, on a context of its own because the export's may have ended.
- An import runs under the server's lifetime (`importContext`), not the request's, and as the importing account, so its embeddings use that account's provider key.
  That keeps import embeddings on the instrumented transport, and on the deny-network transport under a non-vendor `LLM_BACKEND`, like every other provider call.
- Files are an inventory only in the account export; their bytes are in the separate files export (chats and files export separately).
- **The files export runs in bounded memory, whatever the account's size.**
  Each object is opened as a stream (`storage.OpenStream`) and copied through one reused 256 KiB buffer into the ZIP, which feeds a `pipedUpload` (one 8 MiB S3 part in flight).
  Media and archives are stored, not deflated; text is deflated at `BestSpeed` through pooled compressors.
  Each part's manifest entries are spooled to a temp file and copied into `manifest.json` when the part closes, and file rows come from `ForEachExportFile` a page at a time, so nothing grows per file.
  `files_archive_test.go` streams 288 MiB of generated objects and asserts total allocation stays under 40 MiB.
- **Files export limits.**
  A new part starts before a file that would take the current part past 2 GiB (`filesExportPartMaxBytes`); a single larger file gets a part of its own.
  More than 25 parts (`filesExportMaxParts`, about 50 GiB) fails the job with a message rather than running for hours on a small task.
  One files export per user at a time (409, checked in-process and against non-terminal jobs), one per hour (429), and one build per API task (`maxConcurrentFilesExports`); the rest wait in the `queued` phase.
  A run is bounded by `filesExportJobTimeout` (3 h, including the wait) and the server's background context, which ends as soon as a shutdown begins.
  Any failure, panic, timeout or shutdown marks the job failed, audits `files_failed` and deletes the parts already uploaded.
  The job refreshes its row at least every 5 minutes while waiting or building, so the reaper's one-hour staleness bound never fails a live export on another instance.
- **Files export coverage.**
  Every file row is exported once per stored object (reference copies and context-only rows share their original's object), categorised by `exporter.FileExportCategoryOf`; a row whose object is gone is listed as `missing`.
  The last part's summary compares the objects stored under each area of `users/{id}/` with those exported, and lists what is deliberately not included (`exporter.FilesNotIncluded`).
  Each included entry's `sha256` is computed while the file is copied (the row's `content_sha256` is only set by content edits), and an agent file with no message names the chat it was written in.
  An account with no stored files gets no archive and no email: the job completes with "You have no stored files to export."
  Job and error messages state facts only ("Files export ready.", the part limit); how links are delivered is the frontend's delivery copy, so a self-hosted install never reads "emailed".
  "Size" is the files' own bytes everywhere (job `bytes`, audit `size`, email `TotalBytes`); only each emailed part carries its ZIP download size.
- **Export runs in bounded memory, whatever the account's size.**
  `streamAccountZip` writes the ZIP into one end of an `io.Pipe` while `storage.UploadStream` reads the other (S3 multipart parts), so the archive is never held whole.
  Conversations stream into `conversations.json` one chat at a time (`ForEachExportConversation` + `exporter.ConversationsWriter`), and `ExportMemories` writes the nested `memories.zip` straight into its archive entry.
  The archive bytes and entry order are unchanged from the earlier buffered build; size is counted as it streams.
  A failed build or upload aborts the partial upload, and the failure is attributed to whichever side failed first.
- `conversations.json` remains Anthropic-compatible but carries `whatiff_*` state for account round-trips.
  Personality IDs are source references only; import maps them to fresh destination IDs before restoring chats.
- **Every schema column has a decision (`inventory_test.go`).**
  It says whether an export followed by an import gives a column back, or why not, and fails for a new column or table until someone decides.
  A build that adds tables lists its own in `inventory_ext_test.go`.
- **What an import never brings.**
  Credentials, connectors, relays, share links, approvals and billing are not in the archive.
  Jobs that could run come in paused and their schedules are checked like new ones; a sandboxed chat stays sandboxed, and a context scope this server doesn't know fails that conversation instead of becoming an ordinary one.
  Its folder or shared sandbox is found again by id or import hash, or made; past the account's limit, or when the scopes disagree, the chat comes in outside any.
- **References are resolved, not trusted.**
  Every id in the archive is looked up in the maps built while importing, so a crafted file can only link rows the import made or matched.
  A skill, entity page or job whose personality was not imported is skipped, never widened to the whole account.
  A skill whose slug is taken links to the account's own skill only when that one is offered to the same personality, and a mode with the name and prompt of one the account has is that one only when it also has the links; otherwise it is created beside it.
- **A personality is created whole.**
  A retry matches personalities by name and leaves them alone, so one is written with all its settings in one transaction: an interrupted import leaves nothing half-made that a retry would skip.
- **Additive format.**
  New `whatiff_*` fields and section files are ignored by an older server, and a field missing from an older export leaves the default, so the manifest's schema version is unchanged.
  Skills, modes and jobs need `include_setup` in a `selection`, so a client that doesn't know the field imports what it always did.
- Import order is personalities → skills → modes → chats → entity pages → jobs → memories.
  Memories are last because their embeddings can use up the import's time.
  The nested memory ZIP is rewritten to destination chat/personality IDs before the normal memory importer regenerates embeddings in bounded OpenAI batches.
- **Round-trip is idempotent against native data.**
  Importing an export back into the account it came from does not duplicate threads or memories: each conversation carries its source chat id (`ImportConversation.SourceID`), and the chat dedup skips when a chat with that id already exists for the user even though the native chat has no `import_hash`.
  Memories the target user already owns keep their original id (via `MemoryIDsOwnedByUser`) so the importer's id-dedup skips them; memories owned elsewhere are still namespaced to `uuid.NewSHA1(targetUser, sourceID)` to keep cross-account restores free of primary-key collisions.
- Duplicate names in the nested memory ZIP are rejected.
  Entries of different personalities that were restored as one (personalities match by name, ignoring case) are joined, so an account with two same-named personalities keeps its memories.
- Memory-import progress includes content-free invalid-record reasons; detailed logs identify ZIP entry, line, reason, and a parsed ID when available.
- Exported checkpoint summaries make threads immediately resumable (`ready`, and unarchived unless the export says otherwise) and are best-effort indexed as internal Summary-scope memories for `find_context`; summary-less threads from an export without `whatiff_archived` stay archived for lazy rehydration.
  Summary embeddings are generated in **bounded batches** (not one OpenAI request per conversation) and **capped** at `maxSummariesIndexed`, and the pass stops cleanly on cancellation — so a large restore cannot spend the import window on summary indexing.
  `indexSummaryMemories` takes the embed/upsert as injected dependencies so this is unit-testable.
- The optional `selection` is **size- and cardinality-bounded** (`maxSelectionBytes`, `maxSelectionIDs`) via `parseImportSelection` before the archive is even validated, so a caller can't force large allocations/UUID parsing up front.
- Interrupted (server-restart-orphaned) import/export jobs are reconciled to `failed` by the server, at startup and every minute after, via `datastore.FailInterruptedJobs` (staleness-bounded so a live job on another instance is never clobbered) — they run in detached in-process workers and would otherwise stay `processing` forever.
- **Metrics** (through `telemetry.Global()`): exports and imports are tracked as `account_export` / `account_import` jobs (`TrackJob`, with panic and timeout outcomes).
  The wait for an import slot (`acquireImportSlot`, capacity `maxConcurrentAccountImports`) and for an export slot (`waitExportSlot`, for both kinds of export) is recorded on `whatiff.job.queue.wait`.
  The import timeout (`importJobTimeout`, 30 minutes) starts before that wait and covers it, so an import stuck ahead of a queued one can't hold it forever: a queued import that times out without a slot is failed with a retry message and tracked with a `timeout` outcome.
  Imports run under the server's background context (passed to `NewHandler`), not the request that started them, so a shutdown interrupts a queued or running import: it is failed with a retry message and tracked with a `cancelled` outcome.
  Phases are timed on `whatiff.file.operation.duration` (export: `build_zip`, which includes the interleaved streaming upload, and `email`; import: `validate`, `personalities`, `conversations`, `summaries`, `memories`), and archive sizes and section counts go on `whatiff.file.size` and `whatiff.file.operation.items`.
  Memory counts are recorded by the datastore memory importer (operation `memory_import`), not repeated here.
- Account-import uploads are staged to temporary files, restored by a bounded detached worker, and deleted regardless of terminal outcome; `AccountImportProgress` carries phases and the terminal result for polling.

## Testing
- `roundtrip_test.go` exports an account in which every carried column has a value of its own, imports it on another server and compares column by column; it also covers a repeated import, a crafted archive naming another account's rows, older exports, and an archive scan for secrets.
- `import_test.go` covers bounded ZIP reads, archive-entry limits, duplicate nested-memory entries, reference remapping, and best-effort Summary-scope indexing candidates.
- `files_archive_test.go` covers the files export's bounded memory, every category and manifest field, part splitting, the part limit, read and upload failures (no parts left behind), and open retries.
- `files_export_test.go` covers the files-export job: the email lists every part, one per user, the cooldown, the per-instance slot, shutdown, failures and panics.
- `export_test.go` covers the streamed export against a store that only accepts readers: bytes reach the upload before the build finishes, the archive matches the buffered build entry for entry, and build failures, upload failures and build panics abort the upload without deadlocking.
- `jobs_test.go` runs account export jobs through the handler over a real schema: the wait for a slot, one export per user, shutdown, undelivered archives, and the export and import cooldowns.
- `metrics_test.go` covers the import-slot queue wait and the bounded item kinds recorded for imports and exports.

## Related
- [Architecture summary](../../../docs/ARCHITECTURE_SUMMARY.md)
