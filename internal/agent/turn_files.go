package agent

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/imageutil"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/storage"
)

// saveTurnFiles saves the files a turn's tools made onto the assistant message reply (its reply, or
// the partial one of a turn that ended early), and links the ones a tool only fetched to look at.
// A file that cannot be saved is logged and left out: the reply is already in the thread, and
// failing the turn over a file would save the reply a second time as a partial.
func (a *Agent) saveTurnFiles(ctx context.Context, userID uuid.UUID, reply *models.ChatMessage, files []*models.FileAttachment) {
	shownForContext := map[uuid.UUID]bool{}
	for _, file := range files {
		if file == nil {
			continue
		}
		if file.ContextOnly {
			a.linkContextAttachment(ctx, userID, reply.ID, file, shownForContext)
			continue
		}
		if err := a.saveTurnFile(ctx, userID, reply, file); err != nil {
			a.logger.Error("failed to save a tool-generated attachment",
				zap.String("chat_message_id", reply.ID.String()),
				zap.String("name", file.Name),
				zap.Error(err),
			)
		}
	}
}

// saveTurnFile stores one file a tool made. Its row exists only while its content does: the content
// is decoded before the row is created, and the row is taken back when the upload fails, so the
// reply never shows a file that cannot be opened.
func (a *Agent) saveTurnFile(ctx context.Context, userID uuid.UUID, reply *models.ChatMessage, file *models.FileAttachment) error {
	content, err := base64.StdEncoding.DecodeString(strings.TrimSpace(file.FileContent))
	if err != nil {
		return fmt.Errorf("decode content: %w", err)
	}
	if len(content) == 0 {
		return errors.New("empty content")
	}
	name := strings.TrimSpace(file.Name)
	if name == "" {
		name = fmt.Sprintf("image_%s.png", uuid.NewString())
	}
	fileType := strings.TrimSpace(file.FileType)
	if fileType == "" {
		fileType = "image/png"
	}
	created, err := a.ds.CreateFileAttachment(ctx, userID, models.FileAttachment{
		Name:          name,
		FileType:      fileType,
		Folder:        file.Folder, // already normalized by the tool that set it
		ChatMessageID: &reply.ID,
	})
	if err != nil {
		return fmt.Errorf("create row: %w", err)
	}

	var s3Key string
	if strings.HasPrefix(fileType, models.ImageMIMEPrefix) {
		// Every tool image (generate_image, MCP tools, …) is stored as a compact PNG
		// when it is one (ADR 0x047 §9). The thumbnail the tool made is kept: it was
		// what the model saw, and looks the same.
		if fileType == "image/png" {
			content = imageutil.CompactPNGForStorage(content)
		}
		// Keep generated images on the canonical gallery path (full-size + thumb).
		s3Key = storage.FileKeyForImage(userID, created.ID, name)
		err = imageutil.UploadBytesToGalleryPath(ctx, a.fileStore, a.logger, userID, created.ID, name, fileType, content, file.Thumbnail)
	} else {
		s3Key = storage.FileKeyForAttachment(userID, created.ID, name, fileType, &reply.ChatID, nil)
		err = a.fileStore.UploadFile(ctx, s3Key, content, fileType)
	}
	if err != nil {
		if derr := a.ds.DeleteFileAttachment(ctx, userID, created.ID); derr != nil {
			a.logger.Error("failed to take back the row of a file that was not stored",
				zap.String("attachment_id", created.ID.String()), zap.Error(derr))
		}
		return fmt.Errorf("upload %s: %w", s3Key, err)
	}

	if err := a.ds.SetFileAttachmentS3Key(ctx, userID, created.ID, s3Key); err != nil {
		a.logger.Warn("failed to persist attachment s3_key after tool-generated attachment save",
			zap.String("attachment_id", created.ID.String()),
			zap.String("s3_key", s3Key),
			zap.Error(err))
	}
	return nil
}
