# Package: `internal/utils`

## Role

Small **shared utilities** with no business domain — currently text encoding normalization for file ingestion pipelines.

## Responsibilities

- **`DecodeTextToUTF8`:** Normalizes bytes to UTF-8, supporting UTF-8 (with optional BOM) and UTF-16 LE/BE when BOM is present (`textdecode.go`).
- **`TruncateBytes`, `StorableText`, `StorableJSON`** (`text.go`): a byte limit that never cuts a character in half, and outside text or JSON made safe for the database's text and jsonb columns (no NULs, no invalid UTF-8).
- **`GetFileType`:** the upload allowlist (`fileutils.go`), extension to MIME type and whether the file is chunked for search.
  ADR 0x043 added `.ipynb` (`application/x-ipynb+json`), `.jsonl`, `.tsv`, `.yaml` and `.yml` (chunked).
  `.docx`, `.xlsx`, `.pptx` and `.ipynb` are chunked by the text `internal/docextract` reads out of them.
  ADR 0x050 added the web project sources the preview compiles: `.tsx` and `.mts` (`application/typescript`), `.jsx` and `.mjs` (`text/javascript`), `.scss` (`text/x-scss`) and `.sass` (`text/x-sass`), all chunked.
  `.svg` stays out: it is `image/*` to every image path (normalization, thumbnails, vision input) but is markup, so it needs its own handling first.

## Dependencies

- **Inbound:** `internal/agent` (prompts, a connector's health text), `internal/datastore` (saved tool calls), `internal/agent/filechunker` and any upload path that must accept legacy encodings; `handlerutils.ProcessUpload` and `datastore.UpdateFileAttachmentName` (the type a renamed extension maps to).
- **Outbound:** Standard library only.

## Non-obvious decisions

- Invalid UTF-8 without UTF-16 BOM returns an error — callers must handle or pre-detect binary files.

## Testing

- `textdecode_test.go` — BOM and encoding cases.
- `text_test.go` — cuts around multi-byte characters, and cleaned text.

## Related documentation

- [Architecture summary](../../docs/ARCHITECTURE_SUMMARY.md) — file attachment pipeline.
