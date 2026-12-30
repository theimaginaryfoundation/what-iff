# Package: `internal/filedelete`

## Role

Deletes a user's file attachments and the stored objects they leave behind.
It is the one implementation behind `DELETE /image-gallery/{id}`, `DELETE /file-attachment/{id}` and the gallery's bulk `POST /image-gallery/delete`.

## Responsibilities

- **`Service.DeleteFile`:** any attachment.
  Deletes the row, then releases the stored objects and an image's thumbnail through `storage.ReleaseAttachmentObjects` (best effort, with `context.WithoutCancel`; an object another row still points at is kept).
- **`Service.DeleteImage`:** the same for images only (`ErrNotImage` otherwise).
- **`Service.DeleteMany`:** `DeleteFile` for each id, eight at a time, deduplicated, in input order.
  Returns `BulkResult{Deleted, Failed}`; one failure never stops the rest.
  It runs to completion even if the request is cancelled.
- **Errors:** `ErrNotFound` (not the caller's row, or missing), `ErrNotImage`, and `*StepError` naming the `Stage` that failed (`lookup`, `record`).
  `StageOf` lets each route keep its own statuses; `PublicMessage` is the user-safe text in a bulk failure.

## Dependencies

- **Inbound:** `internal/handlers/imagegallery`, `internal/handlers/fileattachment`.
- **Outbound:** `internal/datastore` (`ErrFileAttachmentNotFound`), `internal/storage`, `internal/models`, `golang.org/x/sync/errgroup`.
- **`Store`** is the narrow datastore surface (get, delete, `storage.AttachmentKeyRefs`); `*datastore.Datastore` satisfies it.

## Non-obvious decisions

- **The row goes before the object, for images too.**
  A chat copy, or an image a reply shows, shares the original's stored object, and only once the deleted row is gone can the reference check tell whether another row still needs it.
  The cost is that an object the store refuses to delete is logged and stays orphaned, instead of failing the delete.
- **Ownership is the datastore's.**
  Every lookup and delete is scoped to the caller, so an id that is someone else's is `ErrNotFound`, reported per id in a bulk delete rather than failing the batch.
- **Nothing is deleted at a provider.**
  Uploads used to be mirrored to OpenAI's Files API and deleting a file deleted that copy; they no longer are, so a legacy row's `file_id` is ignored.
- **Bulk deletes reuse the single-row datastore calls** rather than a batch query: each row needs its own storage steps anyway, and the route caps a batch at 500 ids.

## Testing

- `filedelete_test.go` — table-driven per-kind cleanup (keys, derived legacy key, thumbnail best effort, objects shared with a copy or a context-only row kept, a storage failure leaving an orphan) and the failing stage of each step.
  Also an image and its copy deleted in either order, `DeleteImage` refusals, a legacy `file_id` being ignored, `DeleteMany` (mixed kinds, strangers' and missing ids, duplicates, a failure mid-batch, order, cancelled context) and `PublicMessage`.
- Route-level behavior is tested in `internal/handlers/imagegallery/delete_test.go` and `internal/handlers/fileattachment`.

## Related documentation

- [Architecture summary](../../docs/ARCHITECTURE_SUMMARY.md) — attachments and S3.
- `internal/storage/_PACKAGE_SUMMARY.md` — `ReleaseAttachmentObjects`.
