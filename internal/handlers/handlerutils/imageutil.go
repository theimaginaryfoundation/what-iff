package handlerutils

import (
	"context"
	"os"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/imageutil"
	"github.com/theimaginaryfoundation/what-iff/internal/storage"
	"go.uber.org/zap"
)

// Re-export for convenience so callers within the handlers layer don't need a
// second import just for the constant.
const DefaultThumbnailMaxPx = imageutil.DefaultThumbnailMaxPx

// GenerateImageThumbnail is a thin wrapper around imageutil.GenerateThumbnail.
func GenerateImageThumbnail(data []byte, maxPx int) ([]byte, error) {
	return imageutil.GenerateThumbnail(data, maxPx)
}

// UploadThumbnailFromPath reads the file at tempFilePath, generates a JPEG thumbnail,
// and uploads it to the FileKeyForImageThumbnail path. Best-effort: failures are logged.
func UploadThumbnailFromPath(
	ctx context.Context,
	fileStore storage.FileStore,
	logger *zap.Logger,
	userID, attachmentID uuid.UUID,
	tempFilePath string,
) {
	if fileStore == nil || tempFilePath == "" {
		return
	}
	data, err := os.ReadFile(tempFilePath)
	if err != nil {
		logger.Warn("thumbnail upload: failed to read temp file",
			zap.String("attachment_id", attachmentID.String()),
			zap.Error(err))
		return
	}
	imageutil.UploadThumbnail(ctx, fileStore, logger, userID, attachmentID, data, nil)
}
