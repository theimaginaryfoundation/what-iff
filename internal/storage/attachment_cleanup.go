package storage

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strings"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// AttachmentKeyRefs answers what object cleanup needs to know about the attachment rows that
// remain. The datastore implements it; it is an interface so object cleanup can live here without
// importing the datastore (which imports this package).
type AttachmentKeyRefs interface {
	// ReferencedFileAttachmentKeys returns the subset of keys that at least one remaining
	// FileAttachment row (of any owner) stores as its s3_key.
	ReferencedFileAttachmentKeys(ctx context.Context, keys []string) (map[string]bool, error)
	// ExistingFileAttachmentIDs returns the subset of ids whose rows still exist.
	ExistingFileAttachmentIDs(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]bool, error)
}

// ReleaseResult counts what ReleaseAttachmentObjects did.
type ReleaseResult struct {
	Deleted int // object deletes that succeeded (missing objects count as deleted)
	Kept    int // keys still referenced, plus rows (or, on a failed check, keys) left alone
	Failed  int // object deletes that returned an error
}

// ReleaseAttachmentObjects deletes the stored objects behind attachment rows that have ALREADY
// been deleted from the datastore (directly, or by a chat/personality/user cascade). Call it with
// the rows as they were read before the delete.
//
// It first confirms the rows are gone: a row that still exists (say, an FK cascade that did not
// fire) keeps all its objects. Reference copies (datastore.CreateFileAttachmentReference) share
// an s3_key with the row they were copied from, so a key is only deleted when no remaining row
// references it. Thumbnails are keyed by the attachment's own id and are never shared, so a
// deleted image row's thumbnail always goes.
//
// Best effort: failures are logged and counted, never returned, because the user-facing delete
// has already happened and must not fail on storage; anything left behind stays an orphan. A nil
// store or refs makes it a no-op.
func ReleaseAttachmentObjects(ctx context.Context, logger *zap.Logger, store FileStore, refs AttachmentKeyRefs, userID uuid.UUID, atts []models.FileAttachment) ReleaseResult {
	var res ReleaseResult
	if store == nil || refs == nil || len(atts) == 0 {
		return res
	}
	if logger == nil {
		logger = zap.NewNop()
	}

	ids := make([]uuid.UUID, len(atts))
	for i := range atts {
		ids[i] = atts[i].ID
	}
	surviving, err := refs.ExistingFileAttachmentIDs(ctx, ids)
	if err != nil {
		logger.Warn("attachment cleanup: could not confirm rows were deleted, keeping objects",
			zap.String("user_id", userID.String()), zap.Int("rows", len(atts)), zap.Error(err))
		res.Kept += len(atts)
		return res
	}

	var shared, thumbs []string
	seen := map[string]bool{}
	// rowsOf are the rows each key was released for, to ask whether it may have a preview.
	rowsOf := map[string][]*models.FileAttachment{}
	for i := range atts {
		if surviving[atts[i].ID] {
			logger.Warn("attachment cleanup: row still exists after delete, keeping its objects",
				zap.String("user_id", userID.String()), zap.String("file_attachment_id", atts[i].ID.String()))
			res.Kept++
			continue
		}
		for _, k := range attachmentReleaseKeys(userID, &atts[i]) {
			rowsOf[k] = append(rowsOf[k], &atts[i])
			if !seen[k] {
				seen[k] = true
				shared = append(shared, k)
			}
		}
		if isImageType(atts[i].FileType) {
			thumbs = append(thumbs, FileKeyForImageThumbnail(userID, atts[i].ID))
		}
	}

	referenced, err := refs.ReferencedFileAttachmentKeys(ctx, shared)
	if err != nil {
		// Without the reference check a delete could break a reference copy, so keep the shared
		// objects (they may stay orphaned). Thumbnails are not shared and can still go.
		logger.Warn("attachment cleanup: reference check failed, keeping objects",
			zap.String("user_id", userID.String()), zap.Int("keys", len(shared)), zap.Error(err))
		res.Kept += len(shared)
		shared = nil
	}

	del := func(key string) bool {
		if err := store.DeleteFile(ctx, key); err != nil {
			res.Failed++
			logger.Warn("attachment cleanup: object delete failed",
				zap.String("user_id", userID.String()), zap.String("key", key), zap.Error(err))
			return false
		}
		res.Deleted++
		return true
	}
	for _, k := range shared {
		if referenced[k] {
			res.Kept++
			continue
		}
		if del(k) && mayHavePreview(k, rowsOf[k]...) {
			DeletePreviews(ctx, logger, store, k)
		}
	}
	for _, k := range thumbs {
		del(k)
	}
	if res.Failed > 0 || res.Deleted > 0 {
		logger.Info("attachment cleanup: released objects",
			zap.String("user_id", userID.String()),
			zap.Int("deleted", res.Deleted), zap.Int("kept", res.Kept), zap.Int("failed", res.Failed))
	}
	return res
}

// ReleaseReplacedObject deletes key, the object a still-existing row pointed at before its s3_key
// was swapped to a new version (agent file edits, ADR 0x034), unless another row (a reference copy)
// still stores it. Best effort, like ReleaseAttachmentObjects: it reports whether the object was
// deleted and only logs failures.
//
// row is the file whose object key was (nil for one that cannot be a diagram, such as a skill
// file): it decides, with key, whether a preview goes too.
func ReleaseReplacedObject(ctx context.Context, logger *zap.Logger, store FileStore, refs AttachmentKeyRefs, key string, row *models.FileAttachment) bool {
	if store == nil || refs == nil || strings.TrimSpace(key) == "" {
		return false
	}
	if logger == nil {
		logger = zap.NewNop()
	}
	referenced, err := refs.ReferencedFileAttachmentKeys(ctx, []string{key})
	if err != nil {
		logger.Warn("attachment cleanup: reference check failed, keeping replaced object", zap.String("key", key), zap.Error(err))
		return false
	}
	if referenced[key] {
		return false
	}
	if err := store.DeleteFile(ctx, key); err != nil {
		logger.Warn("attachment cleanup: replaced object delete failed", zap.String("key", key), zap.Error(err))
		return false
	}
	if mayHavePreview(key, row) {
		DeletePreviews(ctx, logger, store, key)
	}
	return true
}

// PurgeUserObjects deletes everything stored for an account after it has been deleted: the
// whole users/{userID}/ prefix (attachments, thumbnails, and anything else a feature keeps there)
// and the account's export bundles under exports/{userID}/. Without an ObjectLister, or when
// listing users/{userID}/ fails, it falls back to releasing fallback, the user's attachment rows as
// read before the delete; export bundles then stay until the bucket lifecycle rule expires them.
// Best effort, like ReleaseAttachmentObjects.
//
// ListObjects stops at maxAccountExportFileObjects per prefix, so a larger account errors and
// takes the fallback, which removes only the known rows' objects.
func PurgeUserObjects(ctx context.Context, logger *zap.Logger, store FileStore, refs AttachmentKeyRefs, userID uuid.UUID, fallback []models.FileAttachment) ReleaseResult {
	var res ReleaseResult
	if store == nil {
		return res
	}
	if logger == nil {
		logger = zap.NewNop()
	}
	lister, ok := store.(ObjectLister)
	if !ok {
		return ReleaseAttachmentObjects(ctx, logger, store, refs, userID, fallback)
	}

	if err := purgePrefix(ctx, logger, store, lister, UserObjectPrefix(userID), &res, nil); err != nil {
		logger.Warn("account cleanup: listing user objects failed, releasing known attachments only",
			zap.String("user_id", userID.String()), zap.Error(err))
		r := ReleaseAttachmentObjects(ctx, logger, store, refs, userID, fallback)
		res.Deleted += r.Deleted
		res.Kept += r.Kept
		res.Failed += r.Failed
	}
	if err := purgePrefix(ctx, logger, store, lister, UserExportPrefix(userID), &res, nil); err != nil {
		logger.Warn("account cleanup: listing export bundles failed, leaving them to the bucket lifecycle rule",
			zap.String("user_id", userID.String()), zap.Error(err))
	}
	logger.Info("account cleanup: purged user objects",
		zap.String("user_id", userID.String()), zap.Int("deleted", res.Deleted), zap.Int("failed", res.Failed))
	return res
}

// purgePrefix deletes every object under prefix, counting into res. It returns an error only when
// the prefix cannot be listed. A store that pages (ObjectPageLister) is walked one page at a time,
// so memory stays bounded however many objects the prefix holds; any other lister is read whole.
// purgePrefix deletes every object under prefix. keepAlive, when set, runs before each page of
// keys (every purgePageSize deletes on an unpaged store); an error from it stops the walk.
func purgePrefix(ctx context.Context, logger *zap.Logger, store FileStore, lister ObjectLister, prefix string, res *ReleaseResult, keepAlive func(context.Context) error) error {
	if keepAlive == nil {
		keepAlive = func(context.Context) error { return nil }
	}
	if pager, ok := lister.(ObjectPageLister); ok {
		err := purgePrefixPaged(ctx, logger, store, pager, prefix, res, keepAlive)
		if !errors.Is(err, ErrPagingUnsupported) {
			return err
		}
	}
	objs, err := lister.ListObjects(ctx, prefix)
	if err != nil {
		return err
	}
	for i, o := range objs {
		if i%purgePageSize == 0 {
			if err := keepAlive(ctx); err != nil {
				return err
			}
		}
		if !strings.HasPrefix(o.Key, prefix) {
			continue
		}
		deleteObject(ctx, logger, store, o.Key, res)
	}
	return nil
}

// purgePageSize is how many keys one page of a paged purge holds: S3's own page size.
const purgePageSize = 1000

func purgePrefixPaged(ctx context.Context, logger *zap.Logger, store FileStore, pager ObjectPageLister, prefix string, res *ReleaseResult, keepAlive func(context.Context) error) error {
	// Deleted keys drop out of the next listing by themselves; the cursor only has to step past
	// the ones whose delete failed, so a stuck object cannot make the walk loop forever. Each
	// attempt walks the prefix once; objects that keep failing are logged one by one and counted
	// in Failed, and the purge's retry backoff spaces out the rescans.
	startAfter := ""
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := keepAlive(ctx); err != nil {
			return err
		}
		page, err := pager.ListObjectPage(ctx, prefix, startAfter, purgePageSize)
		if err != nil {
			return err
		}
		if len(page) == 0 {
			return nil
		}
		for _, o := range page {
			if strings.HasPrefix(o.Key, prefix) {
				deleteObject(ctx, logger, store, o.Key, res)
			}
			startAfter = o.Key
		}
	}
}

func deleteObject(ctx context.Context, logger *zap.Logger, store FileStore, key string, res *ReleaseResult) {
	if err := store.DeleteFile(ctx, key); err != nil {
		res.Failed++
		logger.Warn("account cleanup: object delete failed", zap.String("key", key), zap.Error(err))
		return
	}
	res.Deleted++
}

// PurgeAccountObjects deletes everything stored under the account's prefixes (users/{id}/ and
// exports/{id}/) and reports what it did. Unlike PurgeUserObjects it fails when a prefix cannot
// be listed or an object cannot be deleted, so a caller that retries (the scheduled account
// purge) knows the account still has objects; it never falls back to attachment rows. keepAlive,
// when set, runs before each page of keys, so the caller can renew a lease on a long purge; an
// error from it stops the purge.
func PurgeAccountObjects(ctx context.Context, logger *zap.Logger, store FileStore, userID uuid.UUID, keepAlive func(context.Context) error) (ReleaseResult, error) {
	var res ReleaseResult
	if store == nil {
		return res, nil
	}
	if logger == nil {
		logger = zap.NewNop()
	}
	lister, ok := store.(ObjectLister)
	if !ok {
		logger.Error("account purge: the file store cannot list objects, so the account's files cannot be found",
			zap.String("store", fmt.Sprintf("%T", store)), zap.String("user_id", userID.String()))
		return res, fmt.Errorf("file store %T cannot list objects, so the account's files cannot be found", store)
	}
	for _, prefix := range []string{UserObjectPrefix(userID), UserExportPrefix(userID)} {
		if err := purgePrefix(ctx, logger, store, lister, prefix, &res, keepAlive); err != nil {
			return res, fmt.Errorf("purge %s: %w", prefix, err)
		}
	}
	if res.Failed > 0 {
		return res, fmt.Errorf("%d of the account's objects could not be deleted", res.Failed)
	}
	return res, nil
}

// UserObjectPrefix is the key prefix the user's uploaded and generated files live under.
func UserObjectPrefix(userID uuid.UUID) string {
	return path.Join("users", userID.String()) + "/"
}

// ExportBundleRoot is the top-level prefix account export bundles are written under, as
// exports/{userID}/account-export-*.zip. It sits outside users/{userID}/ and is expired by a bucket
// lifecycle rule.
const ExportBundleRoot = "exports"

// UserExportPrefix is the key prefix of userID's account export bundles.
func UserExportPrefix(userID uuid.UUID) string {
	return path.Join(ExportBundleRoot, userID.String()) + "/"
}

// attachmentReleaseKeys is where an attachment's bytes live: its s3_key, or for legacy rows
// without one, every key the readers fall back to (all embed the attachment id).
func attachmentReleaseKeys(userID uuid.UUID, att *models.FileAttachment) []string {
	if k := strings.TrimSpace(att.S3Key); k != "" {
		return []string{k}
	}
	return legacyAttachmentKeys(userID, att)
}

// legacyAttachmentKeys are the derived keys ResolveAttachmentTextContent,
// ResolveAttachmentImageBytes and the download handler try when s3_key is empty.
func legacyAttachmentKeys(userID uuid.UUID, att *models.FileAttachment) []string {
	keys := make([]string, 0, 4)
	if isImageType(att.FileType) {
		keys = append(keys, FileKeyForImage(userID, att.ID, att.Name))
	}
	if att.ChatID != nil && *att.ChatID != uuid.Nil {
		keys = append(keys, FileKeyForChat(userID, *att.ChatID, att.ID, att.Name))
	}
	if att.PersonalityID != nil && *att.PersonalityID != uuid.Nil {
		keys = append(keys, FileKeyForPersonality(userID, *att.PersonalityID, att.ID, att.Name))
	}
	keys = append(keys, FileKeyFallback(userID, att.ID, att.Name))
	return keys
}

func isImageType(fileType string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(fileType)), models.ImageMIMEPrefix)
}
