# Package: `internal/agent/filechunker`

## Role

**File chunking** for RAG: detect text-like MIME types and extensions, extract the text of documents, split content into overlapping chunks, and **pipeline** chunk creation + embedding + datastore persistence.

## Responsibilities

- **`ChunkText`:** Size/overlap splitting with Unicode awareness (`chunker.go`; well tested).
- **`FileChunkPipeline`:** Orchestrates processing after upload (`pipeline.go`) — uses OpenAI embeddings and datastore.
- **`IsTextType` / `IsTextFileByExtension`:** Gate whether to run the text pipeline vs skip.
  The lists include YAML, JSON Lines and TSV (ADR 0x043), which the upload allowlist accepts.
  They include a web project's sources too: `.tsx`, `.mts`, `.jsx`, `.mjs`, `.scss` and `.sass` (ADR 0x050).
- **`Indexable`:** whether a file can be indexed at all: text by the two checks above, or a document `internal/docextract` reads (Word, Excel, PowerPoint, notebooks), which `ProcessAndStore` turns into text first.
  A document that cannot be read fails with the reason and keeps no chunk status, so the read tools try it themselves and tell the model why.
- **`ProcessAndStore`** indexes a new upload, and leaves a file that already has a `chunk_status` alone.
- **`Reindex`** indexes a version saved over the old one (`internal/filesave`): it replaces the chunks (`datastore.ReplaceFileChunks`), or stores nothing when the file has a newer version by then.
  It takes every row of the file that search covers and embeds the content once for all of them.

## Dependencies

- **Inbound:** Attachment ingestion flows from agent or handlers.
- **Outbound:** `internal/agent/embedding`, `internal/datastore`, `internal/docextract`, `internal/utils` (`DecodeTextToUTF8`), OpenAI client.

## Non-obvious decisions

- **`application/octet-stream`** with `.txt`-like extension may still be processed as text (see `pipeline_test.go` cases).
- **Metrics:** `ProcessAndStore` and `Reindex` time their `chunk`, `embed` and `store` stages on `whatiff.file.operation.duration` (operation `upload`) and records the chunk count by outcome on `whatiff.file.operation.items`, through `telemetry.Global()`.
  Chunks are embedded in batches of `embedBatchSize` (one `embedding.CreateEmbeddings` request per batch), so the `embed` stage grows with the number of batches, not chunks.
  Each batch request is recorded as its own gen_ai embeddings operation by the embedding package; a failed batch fails the whole file and counts all its chunks as failed.

## Testing

- `chunker_test.go` — chunk boundaries, Unicode, defaults.
- `pipeline_test.go` — MIME/extension gating and unsupported types, documents that cannot be read, plus stage metrics on an embedding failure and per-batch embedding requests (stub OpenAI server).

## Related documentation

- [Architecture summary](../../../docs/ARCHITECTURE_SUMMARY.md) — file attachments and memory search.
