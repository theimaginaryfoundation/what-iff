package agent

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/imageutil"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/storage"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"
	"go.uber.org/zap"
)

// saveGeneratedFile stores a file a tool made during the turn as an attachment of the reply, or
// leaves nothing behind and returns why.
func (a *Agent) saveGeneratedFile(ctx context.Context, userID uuid.UUID, reply *models.ChatMessage, file *models.FileAttachment) error {
	name := strings.TrimSpace(file.Name)
	if name == "" {
		name = fmt.Sprintf("image_%s.png", uuid.NewString())
	}
	fileType := strings.TrimSpace(file.FileType)
	if fileType == "" {
		fileType = "image/png"
	}
	content, err := base64.StdEncoding.DecodeString(strings.TrimSpace(file.FileContent))
	if err != nil {
		return fmt.Errorf("decode content: %w", err)
	}
	if len(content) == 0 {
		return errors.New("content is empty")
	}
	if a.fileStore == nil {
		return errors.New("no file store is configured")
	}

	created, err := a.ds.CreateFileAttachment(ctx, userID, models.FileAttachment{
		Name:          name,
		FileType:      fileType,
		Folder:        file.Folder, // already normalized by the tool that set it
		ChatMessageID: &reply.ID,
	})
	if err != nil {
		return fmt.Errorf("create file attachment: %w", err)
	}

	// Generated images go to the canonical gallery path.
	isImage := strings.HasPrefix(fileType, models.ImageMIMEPrefix)
	s3Key := storage.FileKeyForAttachment(userID, created.ID, name, fileType, &reply.ChatID, nil)
	if isImage {
		s3Key = storage.FileKeyForImage(userID, created.ID, name)
	}
	if fileType == "image/png" {
		// Every tool image (generate_image, MCP tools, …) is stored as a compact PNG when it is
		// one (ADR 0x047 §9).
		content = imageutil.CompactPNGForStorage(content)
	}
	if err := storage.SaveAttachmentObject(ctx, a.logger, a.fileStore, a.ds, userID, created.ID, s3Key, func() error {
		return a.fileStore.UploadFile(ctx, s3Key, content, fileType)
	}); err != nil {
		return err
	}
	if isImage {
		// The thumbnail the tool made is kept: it was what the model saw, and looks the same.
		imageutil.UploadThumbnail(ctx, a.fileStore, a.logger, userID, created.ID, content, file.Thumbnail)
	}
	return nil
}

// unsavedFilesNote is what a reply says about files it made that could not be stored.
func unsavedFilesNote(n int) string {
	if n == 1 {
		return "_A file made for this reply could not be saved, so it is not shown here._"
	}
	return fmt.Sprintf("_%d files made for this reply could not be saved, so they are not shown here._", n)
}

// noteUnsavedFiles counts the n files of a saved reply that could not be stored, and ends the reply
// with a note about them; none does nothing. The note is part of the reply's text so that it is seen
// wherever the reply is, and so the model knows on later turns that the file does not exist.
func (a *Agent) noteUnsavedFiles(ctx context.Context, userID, replyID uuid.UUID, n int) {
	if n == 0 {
		return
	}
	a.metrics().Add(ctx, telemetry.GeneratedFilesUnsaved, int64(n))
	// A turn stopped while its files were being stored still gets the note.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := a.ds.AppendToChatMessage(ctx, userID, replyID, unsavedFilesNote(n)); err != nil {
		a.logger.Error("failed to note unsaved files on the reply",
			zap.String("chat_message_id", replyID.String()),
			zap.Error(err))
	}
}
