# Package: `internal/handlers/memory`

## Role

HTTP API for **semantic memories** — CRUD, search, plus export/import portability at `/api/memory/...`.

## Responsibilities

- **`Handler`:** Memory routes wired in `handler.go`; uses datastore memory layer and vector search.
- **Batch actions:** `batch_actions.go` — `POST /memory/batch/delete` and `POST /memory/batch/patch` for bulk delete / move / archive (with `all_or_none` a failure changes nothing).
- **Batch create:** `create.go` — `POST /memory/batch` creates up to `models.MaxMemoryBatchIDs` memories; without `all_or_none` it creates what it can and lists each skipped item in `failed` by its position (the Memory Manager's CSV import maps these back to rows).
- **Write errors:** `classifyMemoryWriteError` (`create.go`) is the one mapping for every create, patch and pin route: 404 for a missing memory, thread or personality, 400 with the reason for an invalid request, 500 for the rest.
- **Embedding on write:** `embed.go` — after `POST /memory`, `POST /memory/batch`, and content-bearing `PATCH /memory/{id}` / `POST /memory/batch/patch` commit, the handler embeds whichever of the saved memories has no embedding (new rows, or rows whose content changed, since the datastore drops a stale embedding on edit).
  It is best-effort: a provider or store failure is logged, the save still returns success, and the agent's startup `BackfillMemoryEmbeddings` pass picks the row up on the next restart.
- **Scope moves:** `scope.go` — `POST /memory/{id}/scope` (`datastore.MoveMemoryScope`) moves one memory to global, a personality or a thread, from any level; refused moves (`ErrMemoryScopeMove`) are a 409 with the reason, a missing memory, thread or personality a 404.
  Content is unchanged, so it never re-embeds.
- **Entity wiki:** `entities.go` — `GET /memory/entities`, `POST /memory/entities/resolve` (looks up the live entities named by `[[Name]]` links the UI shows in memories and files, any scope, by normalized key; issue #431), `PATCH /memory/entities/{id}` (the user edits an entity's text, clearing its agent provenance), `POST /memory/entities/{id}/restore` (brings back a page an agent archived; 409 when the name is taken again; `GET ?archived=true` lists them) and `DELETE /memory/entities/{id}` back the Memories panel's Entities tab (ADR 0x034).
  The routes are registered before `/{id}` so "entities" is never read as a memory id.
- **Merge events:** `merge_events.go` — `GET /memory/merge-events` pages the merge log, newest first; `memory_id` keeps only the events whose survivor is that memory (the focus panel's list), and a malformed id is a 400.
- **Import/export:** `export.go` streams memory ZIP downloads; `import.go` accepts a ZIP upload and triggers UUID-deduped import with bounded OpenAI embedding batches and bulk persistence; an import that fails for want of the embedding provider's key answers 409 `provider_not_configured`.

## Dependencies

- **Inbound:** `internal/server`.
- **Outbound:** `internal/datastore`, `internal/models`, `mux`, `zap`.

## Non-obvious decisions

- Search parameters and filters must stay aligned with `internal/datastore/memory.go` and OpenAPI.
- `NewHandler` takes whether OpenAI is configured and an optional `*http.Client` for its OpenAI embeddings client, which is built without a key (the shared transport supplies it per request); under a non-vendor `LLM_BACKEND` (mock/local) the server passes the deny-network client so import and create/edit embeddings cannot reach the provider.
- Create, patch and pin handlers reach the datastore through the narrow `memoryWriteStore` interface (`embed.go`) so the write-then-embed flow is unit-testable without a database; `embedTexts` overrides the embeddings call in tests.
- **Provenance:** `GET /memory?provenance=user|external` filters, and `PATCH /memory/{id}` / `POST /memory/batch/patch` accept `provenance` (the owner confirming an external memory sets `user`); invalid values are a 400.

## Testing

- `import_test.go` covers import availability gating and multipart body-size enforcement.
- `batch_actions_test.go` covers batch id/patch parsing and unauthorized delete batch.
- `merge_events_test.go` covers the `memory_id` filter and its validation.
- `write_errors_test.go` covers the status and message each write route gives for a failed write.
- `embed_test.go` covers embedding on create, batch create, patch with content changed / unchanged / absent, batch patch, and saves succeeding when embedding fails.

## Related documentation

- [Architecture summary](../../../docs/ARCHITECTURE_SUMMARY.md) — memories and pgvector.
