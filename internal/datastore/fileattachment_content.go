package datastore

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/ent"
	entfileattachment "github.com/theimaginaryfoundation/what-iff/ent/fileattachment"
	"github.com/theimaginaryfoundation/what-iff/ent/predicate"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/utils"
	"go.uber.org/zap"
)

// Content writes and renames for the file workspace (ADR 0x043 §3). A file is its object graph:
// the gallery row and the chat-reuse copies that share its stored object are one file, so a save
// or a rename moves them together, while context-only rows (what a reply saw) keep the old object.

var (
	// ErrFileAttachmentPathTaken means another of the user's gallery files already has that
	// folder and name.
	ErrFileAttachmentPathTaken = errors.New("a file with that name is already in the folder")
	// ErrSkillFileImmutable means the file belongs to a skill bundle, which the gallery never
	// renames or overwrites: the skill editor manages it (ADR 0x035 §3).
	ErrSkillFileImmutable = errors.New("skill bundle files are managed in the skill editor")
)

// SwapFileObjectOptions tunes SwapFileObject.
type SwapFileObjectOptions struct {
	// AgentOnly swaps only an agent-authored row (the agent file tools' rule).
	AgentOnly bool
	// ExpectVersion, when set, refuses the swap unless the row's content_version equals it: the
	// If-Match check of a save from the file workspace.
	ExpectVersion *int
	// SizeBytes and SHA256 describe the new object and are stored on every row moved.
	SizeBytes int64
	SHA256    string
	// MoveSharedRows also repoints the owner's other rows on oldKey that are not context-only,
	// so a gallery file and its chat copies stay one file.
	MoveSharedRows bool
}

// SwapFileObject points the user's file id at newKey, a newly uploaded version, provided it still
// points at oldKey (and, with ExpectVersion, is still at that version). It bumps content_version,
// stores the new size and hash and records the change time. It returns every row it moved, for what
// is stored per row (thumbnails, search chunks); they are read in the same transaction, so a swap
// that commits always names them. None means the row changed under the caller (or is gone, or opts
// exclude it), and the caller should drop newKey and re-read.
func (d *Datastore) SwapFileObject(ctx context.Context, userID, id uuid.UUID, oldKey, newKey string, opts SwapFileObjectOptions) ([]*models.FileAttachment, error) {
	return inTxResult(ctx, d, func(tx *ent.Tx) ([]*models.FileAttachment, error) {
		now := time.Now()
		primary := tx.FileAttachment.Update().
			Where(
				entfileattachment.ID(id),
				entfileattachment.HasOwnerWith(user.ID(userID)),
				entfileattachment.S3Key(oldKey),
			)
		if opts.AgentOnly {
			primary.Where(entfileattachment.OriginEQ(entfileattachment.OriginAgent))
		}
		if opts.ExpectVersion != nil {
			primary.Where(entfileattachment.ContentVersion(*opts.ExpectVersion))
		}
		swapped, err := applySwap(primary, newKey, now, opts).Save(ctx)
		if err != nil {
			d.logger.Error("failed to swap a file's object", zap.Error(err))
			return nil, err
		}
		if swapped == 0 {
			return nil, nil
		}
		if opts.MoveSharedRows && strings.TrimSpace(oldKey) != "" {
			shared := tx.FileAttachment.Update().Where(sharesObject(userID, id, oldKey))
			if _, err := applySwap(shared, newKey, now, opts).Save(ctx); err != nil {
				d.logger.Error("failed to move a file's shared rows", zap.Error(err))
				return nil, err
			}
		}
		// newKey was unused until now, so the rows on it are the ones just moved.
		rows, err := tx.FileAttachment.Query().
			Where(entfileattachment.HasOwnerWith(user.ID(userID)), entfileattachment.S3Key(newKey)).
			WithOwner().
			All(ctx)
		if err != nil {
			d.logger.Error("failed to read the rows of a swapped file", zap.Error(err))
			return nil, err
		}
		moved := make([]*models.FileAttachment, 0, len(rows))
		for _, row := range rows {
			moved = append(moved, toFileAttachmentModel(row))
		}
		return moved, nil
	})
}

// sharesObject matches the user's other rows on the file's stored object: its chat-reuse copies, which
// are the same file. Context-only rows are what a reply saw, so they stay as they were.
func sharesObject(userID, id uuid.UUID, s3Key string) predicate.FileAttachment {
	return entfileattachment.And(
		entfileattachment.IDNEQ(id),
		entfileattachment.HasOwnerWith(user.ID(userID)),
		entfileattachment.S3Key(s3Key),
		entfileattachment.ContextOnly(false),
	)
}

func applySwap(u *ent.FileAttachmentUpdate, newKey string, now time.Time, opts SwapFileObjectOptions) *ent.FileAttachmentUpdate {
	u.SetS3Key(newKey).SetUpdatedAt(now).AddContentVersion(1)
	if opts.SizeBytes > 0 || opts.SHA256 != "" {
		u.SetSizeBytes(opts.SizeBytes)
	}
	if opts.SHA256 != "" {
		u.SetContentSha256(opts.SHA256)
	}
	return u
}

// UpdateFileAttachmentName renames one of the user's gallery files. The name is normalized
// (models.NormalizeFileName, so a name without an extension keeps the current one) and must be
// free in the file's folder (ErrFileAttachmentPathTaken); skill bundle files are refused
// (ErrSkillFileImmutable). When the extension changes to one the upload allowlist knows, and the
// file stays an image or stays a non-image, file_type follows it. The chat copies that share the
// stored object are renamed with it. The object key never changes.
func (d *Datastore) UpdateFileAttachmentName(ctx context.Context, userID, id uuid.UUID, name string) (*models.FileAttachment, error) {
	return inTxResult(ctx, d, func(tx *ent.Tx) (*models.FileAttachment, error) {
		row, err := tx.FileAttachment.Query().
			Where(entfileattachment.ID(id), entfileattachment.HasOwnerWith(user.ID(userID)), entfileattachment.ContextOnly(false)).
			Only(ctx)
		if ent.IsNotFound(err) {
			return nil, ErrFileAttachmentNotFound
		}
		if err != nil {
			return nil, err
		}
		if row.Origin == entfileattachment.OriginSkill {
			return nil, ErrSkillFileImmutable
		}
		newName, err := models.NormalizeFileName(name, row.Name)
		if err != nil {
			return nil, err
		}
		if newName != row.Name {
			if err := ensurePathFreeTx(ctx, tx, userID, row, newName); err != nil {
				return nil, err
			}
		}
		if err := renameFileAndCopiesTx(ctx, tx, userID, row, newName); err != nil {
			return nil, err
		}

		renamed, err := tx.FileAttachment.Query().
			Where(entfileattachment.ID(id)).
			WithOwner().
			WithChatMessage(func(q *ent.ChatMessageQuery) { q.WithChat() }).
			Only(ctx)
		if err != nil {
			return nil, err
		}
		return toFileAttachmentModel(renamed), nil
	})
}

// ensurePathFreeTx returns ErrFileAttachmentPathTaken when another gallery file in the file's folder
// has the name.
func ensurePathFreeTx(ctx context.Context, tx *ent.Tx, userID uuid.UUID, file *ent.FileAttachment, name string) error {
	taken, err := tx.FileAttachment.Query().
		Where(galleryFiles(userID, models.GalleryKindAll)...).
		Where(
			entfileattachment.IDNEQ(file.ID),
			entfileattachment.FolderEQ(file.Folder),
			entfileattachment.NameEqualFold(name),
		).
		Exist(ctx)
	if err != nil {
		return err
	}
	if taken {
		return ErrFileAttachmentPathTaken
	}
	return nil
}

func renameFileAndCopiesTx(ctx context.Context, tx *ent.Tx, userID uuid.UUID, file *ent.FileAttachment, name string) error {
	fileType := renamedFileType(file.Name, name, file.FileType)
	if name == file.Name && fileType == file.FileType {
		return nil
	}
	if err := tx.FileAttachment.Update().
		Where(entfileattachment.ID(file.ID)).
		SetName(name).SetFileType(fileType).
		Exec(ctx); err != nil {
		return err
	}
	key := strings.TrimSpace(file.S3Key)
	if key == "" {
		return nil
	}
	return tx.FileAttachment.Update().
		Where(sharesObject(userID, file.ID, key)).
		SetName(name).SetFileType(fileType).
		Exec(ctx)
}

// renamedFileType returns the MIME type a file has after being renamed from oldName to newName:
// the allowlist's type for the new extension when it changed and the file stays an image or stays
// a non-image, else current.
func renamedFileType(oldName, newName, current string) string {
	oldExt, newExt := strings.ToLower(models.FileExtension(oldName)), strings.ToLower(models.FileExtension(newName))
	if newExt == "" || newExt == oldExt {
		return current
	}
	info, err := utils.GetFileType(newName)
	if err != nil {
		return current
	}
	wasImage := strings.HasPrefix(current, models.ImageMIMEPrefix)
	isImage := strings.HasPrefix(info.ContentType, models.ImageMIMEPrefix)
	if wasImage != isImage {
		return current
	}
	return info.ContentType
}
