# Package: `internal/handlers/handlerutils`

## Role

**Shared HTTP helpers** reused across resource handlers — e.g. multipart file attachment parsing, validation, and response helpers.

## Responsibilities

- **`fileattachment.go`:** Utilities for reading uploads and binding to models (see tests for expected behavior).
  It also owns the upload metrics for every upload path (chat, personality, image gallery), through `telemetry.Global()`.
  `UploadFileAttachment` is the multipart wrapper over `ProcessUpload`, which holds the steps that need no HTTP: type check, buffering to a temp file (at most `MaxUploadBytes`, 30 MB; exported so callers that already hold the bytes can check up front), and image normalization; the temp file is the bytes the caller then stores.
  Image normalization (`imageutil.NormalizeForUpload`) re-encodes every accepted image (PNG, JPEG, GIF, WebP) capped at 2048px (ADR 0x047 §9): a JPEG stays JPEG (quality 90, EXIF orientation applied), anything else becomes a compact PNG (`imageutil.CompactPNG`: exact palette up to 256 colours, near-lossless otherwise).
  An image whose pixels would take over 200 MB to decode is refused before it is decoded (`imageutil.ErrTooLarge`, a 400 that says so), and the images being processed at one time share that same amount of memory.
  So a WebP upload is stored, thumbnailed and sent to vendors as PNG, and the file is renamed to match.
  `ProcessUpload` returns an `*UploadError` (the status and message a client sees; it wraps `ErrUnsupportedFileType` or `ErrFileTooLarge` where they apply), and `RespondWithUploadError` writes one.
  `StoreAttachment` is the storage half of every upload: the record, the object under the caller's key, a thumbnail for an image, and chunking.
  If the object or its key cannot be saved, nothing is left behind, even when the request was cancelled (`storage.SaveAttachmentObject`).
  The gallery import and the personality upload call it with their own keys, and `StoreChatAttachment` with a chat's (images under the gallery path, other files under the chat).
  The chat upload handler and the plugin attachment seam (`internal/server/plugin_attachments.go`) both call it.
  `ProcessUpload` records the spooled size (`whatiff.file.size`, operation `upload`) and the image `normalize` stage time.
  `whatiff.file.uploads` counts each upload once: failures in `ProcessUpload`, the multipart parse in `UploadFileAttachment`, or `AbandonFileAttachmentUpload`, success in `TriggerAsyncFileChunking`, which every path calls exactly once after the attachment is stored.
  `TriggerAsyncFileChunking` runs its embeddings as the attachment's owner (`apicontext.WithUserID`), so they use that account's provider key after the request has ended.
  Callers must not count uploads themselves.
  A caller that turns a processed upload away calls `AbandonFileAttachmentUpload`, which counts the failure and removes the temp file.
- **`download.go`:** `SetAttachmentHeaders` names and types a download; every handler that sends a file uses it, so a name with accents or emoji arrives intact (`filename*`) and older clients still find a plain `filename="…"`.
- **`httpresponse.go`:** The response helpers every handler writes through — `RespondWithJSON`, `RespondWithHTML`, `RespondWithNoContent`, and `RespondWithError` (`RespondWithErrorDetails` adds the envelope's structured `details`).
  The last takes a code as its fourth argument: either a specific code from the models taxonomy, or `CodeNotSet` where none has been assigned yet, in which case the helper fills in the generic code for the status.
  A blank or whitespace-only code is treated as `CodeNotSet`.
  A 400 whose error is a `*http.MaxBytesError` goes out as a 413, so a handler answers a failed decode one way and an oversized body still gets the right status.
- **`params.go`:** `PageParam` and `PageSizeParam` read a list's page and page size; a list should return at most `MaxPageSize` (200) rows a page unless its handler names another limit.
- **`json.go`:** `JSONBody` is the request body readable up to `MaxJSONBodyBytes` (8 MiB), and `DecodeJSON` decodes through it.
  A JSON route should read its body through one of them, or through its own smaller `http.MaxBytesReader`, rather than from `r.Body` directly.

- **`deadlines.go`:** More time for a request than the server's timeouts give, for handlers that move large files or wait on another service.
  `AllowSlowUpload` and `AllowSlowDownload` size the time to the route's limit or the file, at about 1 Mbps (at most an hour); `RefreshResponseWriteDeadline` gives the response a fixed time.

## Dependencies

- **Inbound:** `internal/handlers/chat`, `internal/handlers/personality`, and other upload paths.
- **Outbound:** Standard library HTTP, `internal/apicontext`, `internal/reauth`, `internal/models`, `internal/storage`, `internal/utils`, `internal/agent/filechunker`.
  Deliberately **not** `internal/agent` — see below.

## Non-obvious decisions

- Keep helpers **free of business rules** that belong in datastore or agent — pass dependencies explicitly.
- **This package must stay leaf-level.**
  It used to import `internal/agent` for the provider upload call, which formed `handlerutils → agent → middleware → handlerutils` and made the response helpers unreachable from `internal/middleware`.
  That upload (to OpenAI's Files API) is gone, so uploads need nothing from the agent layer at all.
  Re-introducing an `internal/agent` import here would close that ring again.
- **`RespondWithJSON` sets `X-Content-Type-Options: nosniff`.**
  `http.Error` sets it automatically; hand-written JSON responses do not, so call sites converted away from `http.Error` would otherwise silently lose it.
- **`RespondWithJSON` handles its own marshal failure inline.**
  It cannot call `RespondWithError`, which calls it back, so it marshals the envelope directly.
  That is why nothing in the codebase needs `http.Error` any more — a failed marshal reflects one unmarshalable caller value, not a broken encoder, so the envelope can still be sent.
  `TestHTTPErrorIsNeverUsed` enforces this with an empty allow list.
- **The `err` argument to the error helpers is logged, never serialized.**
  It routinely carries driver and constraint text; the response body says only what the handler chose to say via `message`.
  Anything a client should see goes in `message` or `details` deliberately.
- **Extend a deadline before the slow part, and after the caller is authorized.**
  One that has passed cannot be moved, and only an authorized caller should be able to hold a connection for longer.
- **Pass `CodeNotSet`, never the generic constant that matches the status.**
  Writing `models.ErrCodeNotFound` next to `http.StatusNotFound` duplicates information already in the call, and the two then drift apart the first time someone changes the status and forgets the code.
  `CodeNotSet` keeps one source of truth.
- **`CodeNotSet` is also the progress marker.**
  Its occurrence count is how many call sites still lack a specific code, so `grep -c` measures what remains of the move to specific codes.

- **Error details:** `RespondWithErrorDetails` is `RespondWithError` plus `models.ErrorResponse.Details`, for a specific code whose contract includes structured details; the envelope is still built only in `httpresponse.go`.
- **Missing provider key:** `RespondIfProviderNotConfigured` answers an error caused by `providerkeys.NotConfiguredError` with 409, code `provider_not_configured` and `details.provider`, and reports whether it did; handlers call it before their generic failure response.
- **Moderation refusals (ADR 0x055):** `RespondIfModerationRefused` answers a turn refused by the deployment's content moderation with 451 `content_blocked` and `models.ContentBlockedDetails`, or 503 `moderation_unavailable`, and reports whether it did.
- **Attempt limits:** `RespondTooManyAttempts` answers 429 with `Retry-After`; `RespondIfTooManyAttempts` does so for an owner check refused by its limit (`reauth.Limited`), and reports whether it did.
- **Refused accounts:** `RespondIfAccountRefused` answers for an account the build does not allow (`datastore.CheckAccountAccess`) with 403 and the build's code and message, or 503 when it could not be checked, and reports whether it did.
- **Message links:** `RespondIfMessageLinkMissing` answers 400 when a sent message names a file or skill the account does not have, and reports whether it did.
- **Background work that can't run:** `RespondIfUtilityRoleUnavailable` does the same for `models.UtilityRoleUnavailableError`: 409, code `utility_model_not_set`, `utility_role_off` or `utility_model_unavailable`, and `details.role`.

## Testing

- `provider_errors_test.go` — the 409 envelope through wrapping, with no transport detail in the body; other errors are left to the caller.
- `moderation_errors_test.go` — the 451 envelope with its details through wrapping, the 503 with no cause in the body, other errors left alone.
- `account_refused_test.go` — the 403 and 503 envelopes, with no cause in the body.
- `fileattachment_test.go` — multipart and edge cases.
- `fileattachment_ingest_test.go` — `ProcessUpload` without HTTP (type, size, normalization including WebP to PNG, provider failure) and `StoreAttachment` and `StoreChatAttachment` (key routing, thumbnail, rollback, cleanup).
- `fileattachment_failures_test.go` — the failure paths: unparseable/partial multipart, unreadable source, undecodable image, an unsaved S3 key, and what `TriggerAsyncFileChunking` does with files it will not chunk.
- `fileattachment_metrics_test.go` — upload size/kind, the normalize stage, that each upload is counted exactly once, and provider-file cleanup for abandoned uploads.
- `deadlines_test.go` — the time given per size, a slow upload accepted by a server with short timeouts, and "too large" said only of a file that is.
- `json_test.go` — the JSON body limit and the 413 it is answered with.
- `httpresponse_test.go` — that raw errors never reach the body, and that every error response carries a code (including unmapped statuses).

## Related documentation

- [Architecture summary](../../../docs/ARCHITECTURE_SUMMARY.md) — HTTP layer.
