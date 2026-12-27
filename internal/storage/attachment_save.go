package storage

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

// saveRollbackTimeout bounds undoing a failed save, which runs on a context of its own.
const saveRollbackTimeout = 10 * time.Second

// NewAttachmentRow is the attachment row SaveAttachmentObject completes or removes. The datastore
// implements it.
type NewAttachmentRow interface {
	SetFileAttachmentS3Key(ctx context.Context, userID, id uuid.UUID, s3Key string) error
	DeleteFileAttachment(ctx context.Context, userID, id uuid.UUID) error
}

// SaveAttachmentObject stores the bytes of an attachment whose row id was just created: upload
// writes them under s3Key, then the key is recorded on the row. Both must succeed, because a row
// without its object, or without its key, is a file that is listed but cannot be opened. If either
// fails the row and the object are removed and the error is returned.
//
// The removal does not use ctx: a cancelled request is a common reason for an upload to fail, and
// its cleanup has to run all the same.
func SaveAttachmentObject(ctx context.Context, logger *zap.Logger, store FileStore, rows NewAttachmentRow, userID, id uuid.UUID, s3Key string, upload func() error) error {
	err := upload()
	if err != nil {
		err = fmt.Errorf("store attachment content: %w", err)
	} else if err = rows.SetFileAttachmentS3Key(ctx, userID, id, s3Key); err != nil {
		err = fmt.Errorf("record attachment storage key: %w", err)
	}
	if err == nil {
		return nil
	}

	logger = logger.With(zap.String("file_attachment_id", id.String()), zap.String("s3_key", s3Key))
	logger.Error("attachment could not be stored, removing its record", zap.Error(err))
	undoCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), saveRollbackTimeout)
	defer cancel()
	if delErr := rows.DeleteFileAttachment(undoCtx, userID, id); delErr != nil {
		// The object is kept: the row may still lead to it.
		logger.Error("failed to remove the record of an attachment that could not be stored", zap.Error(delErr))
		return err
	}
	if store != nil {
		if delErr := store.DeleteFile(undoCtx, s3Key); delErr != nil {
			logger.Warn("failed to delete the object of an attachment that could not be stored", zap.Error(delErr))
		}
	}
	return err
}
