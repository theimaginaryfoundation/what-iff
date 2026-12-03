# Package: `internal/handlers/accountexport`

## Role
Authenticated user account portability: ZIP export by email and additive ZIP import.

## Responsibilities
- Enqueue and track asynchronous, email-only account exports and staged account imports.
- Build an id-stripped ZIP containing conversations, personalities, memories, and a file inventory.
- Validate bounded account-import ZIPs and restore the supported sections.
- Restore all of an export, or a caller-selected subset (an optional `selection` field on
  `/account/import` lists which personalities/conversations to restore, plus a memories on/off toggle).

## Key types and entry points
- `Handler` — registers `/api/account/export`, `/api/account/import`, and `/api/account/activity`, and (public, `RegisterPublicRoutes`) `/api/export-download/{token}`.
- `DownloadExport` (`download.go`) — serves an emailed download link: verifies the `exportlink` token, then redirects to a 15-minute presigned URL, or serves the ZIP from a local store.
- `EnqueueExport`, `GetExport`, `ImportAccount`, `GetImport`, `GetActivity` — HTTP entry points.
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
  Opening it presigns afresh for 15 minutes and redirects, so the pod never proxies the bytes; on a local store it serves the file with `http.ServeContent`, so a self-hosted install's logged link works too.
  The token is still the only credential and still only emailed; the route checks the key is an `exports/{userID}/*.zip` object, answers 410 when the link has expired or the export is gone, records `downloaded` in the owner's activity log, and is kept out of traces.
  Without `PUBLIC_API_URL`, emails carry presigned URLs as before.
- The import `selection` is optional and backward-compatible: absent ⇒ import everything; present ⇒
  authoritative (only listed personalities/conversations restore, empty ⇒ none). Unselected
  personalities are skipped without inflating the `skipped` count (the user opted out, they were not
  duplicates). Memories are all-or-nothing (an account can carry thousands).
- Local development uses the filesystem store plus `email.NoopSender`, preserving the production flow without AWS.
- The OpenAI client used to regenerate memory embeddings on import is built on the server's shared provider HTTP client (passed to `NewHandler`), without a key: the transport supplies one per request.
- An import runs under the server's lifetime (`importContext`), not the request's, and as the importing account, so its embeddings use that account's provider key.
  That keeps import embeddings on the instrumented transport, and on the deny-network transport under a non-vendor `LLM_BACKEND`, like every other provider call.
- Files are an inventory only; their bytes are deliberately outside this export format.
- **Export runs in bounded memory, whatever the account's size.**
  `streamAccountZip` writes the ZIP into one end of an `io.Pipe` while `storage.UploadStream` reads the other (S3 multipart parts), so the archive is never held whole.
  Conversations stream into `conversations.json` one chat at a time (`ForEachExportConversation` + `exporter.ConversationsWriter`), and `ExportMemories` writes the nested `memories.zip` straight into its archive entry.
  The archive bytes and entry order are unchanged from the earlier buffered build; size is counted as it streams.
  A failed build or upload aborts the partial upload, and the failure is attributed to whichever side failed first.
- `conversations.json` remains Anthropic-compatible but carries `whatiff_*` state for account round-trips.
  Personality IDs are source references only; import maps them to fresh destination IDs before restoring chats.
- Import order is personalities → chats → memories.
  The nested memory ZIP is rewritten to destination chat/personality IDs before the normal memory importer regenerates embeddings in bounded OpenAI batches.
- **Round-trip is idempotent against native data.**
  Importing an export back into the account it came from does not duplicate threads or memories: each conversation carries its source chat id (`ImportConversation.SourceID`), and the chat dedup skips when a chat with that id already exists for the user even though the native chat has no `import_hash`.
  Memories the target user already owns keep their original id (via `MemoryIDsOwnedByUser`) so the importer's id-dedup skips them; memories owned elsewhere are still namespaced to `uuid.NewSHA1(targetUser, sourceID)` to keep cross-account restores free of primary-key collisions.
- Duplicate names in the nested memory ZIP (including names that collide after personality-ID remapping) are rejected instead of being merged.
- Memory-import progress includes content-free invalid-record reasons; detailed logs identify ZIP entry, line, reason, and a parsed ID when available.
- Exported checkpoint summaries make threads immediately resumable (`ready` and unarchived) and are best-effort indexed as internal Summary-scope memories for `find_context`; summary-less threads stay archived for lazy rehydration.
  Summary embeddings are generated in **bounded batches** (not one OpenAI request per conversation) and **capped** at `maxSummariesIndexed`, and the pass stops cleanly on cancellation — so a large restore cannot spend the import window on summary indexing.
  `indexSummaryMemories` takes the embed/upsert as injected dependencies so this is unit-testable.
- The optional `selection` is **size- and cardinality-bounded** (`maxSelectionBytes`, `maxSelectionIDs`) via `parseImportSelection` before the archive is even validated, so a caller can't force large allocations/UUID parsing up front.
- Interrupted (server-restart-orphaned) import/export jobs are reconciled to `failed` at startup via `datastore.FailInterruptedJobs` (staleness-bounded so a live job on another instance is never clobbered) — they run in detached in-process workers and would otherwise stay `processing` forever.
- **Metrics** (through `telemetry.Global()`): exports and imports are tracked as `account_export` / `account_import` jobs (`TrackJob`, with panic and timeout outcomes).
  The wait for an import slot (`acquireImportSlot`, capacity `maxConcurrentAccountImports`) is recorded on `whatiff.job.queue.wait`; it is the only real queue in the API.
  The import timeout (`importJobTimeout`, 30 minutes) starts before that wait and covers it, so an import stuck ahead of a queued one can't hold it forever: a queued import that times out without a slot is failed with a retry message and tracked with a `timeout` outcome.
  Imports run under the server's lifecycle context (passed to `NewHandler`), not the request that started them, so a shutdown interrupts a queued or running import: it is failed with a retry message and tracked with a `cancelled` outcome.
  Phases are timed on `whatiff.file.operation.duration` (export: `build_zip`, which includes the interleaved streaming upload, and `email`; import: `validate`, `personalities`, `conversations`, `summaries`, `memories`), and archive sizes and section counts go on `whatiff.file.size` and `whatiff.file.operation.items`.
  Memory counts are recorded by the datastore memory importer (operation `memory_import`), not repeated here.
- Account-import uploads are staged to temporary files, restored by a bounded detached worker, and deleted regardless of terminal outcome; `AccountImportProgress` carries phases and the terminal result for polling.

## Testing
- `import_test.go` covers bounded ZIP reads, archive-entry limits, duplicate nested-memory entries, reference remapping, and best-effort Summary-scope indexing candidates.
- `export_test.go` covers the streamed export against a store that only accepts readers: bytes reach the upload before the build finishes, the archive matches the buffered build entry for entry, and build failures, upload failures and build panics abort the upload without deadlocking.
- `metrics_test.go` covers the import-slot queue wait and the bounded item kinds recorded for imports and exports.
- `internal/handlers/chat/accountexport_roundtrip_test.go` verifies exported conversations round-trip through the existing importer.

## Related
- [Architecture summary](../../../docs/ARCHITECTURE_SUMMARY.md)
- [ADR 0x019](../../../docs/adr/0x019-account-export.md)
