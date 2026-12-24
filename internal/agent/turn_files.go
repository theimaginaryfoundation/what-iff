package agent

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/imageutil"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/storage"
)

const (
	// turnFilesTimeout bounds saving a turn's files. Stop does not end it, so without a bound a
	// storage call that hangs would keep the thread busy. It is longer than a status write
	// (jobTerminalPersistTimeout) because it uploads.
	turnFilesTimeout = 2 * time.Minute
	// partialTurnFilesMessage is the partial reply of a turn that ended before it wrote anything,
	// when its tools had made files. It does not mention them: they are saved after it, and one may
	// not be.
	partialTurnFilesMessage = "_The reply stopped before it finished._"
)

// noteTurnFilesInDraft gives a turn that is ending early a partial reply to hold the files its tools
// made, when it streamed no text of its own: a partial is only saved for a draft that says
// something. An Advanced run's partial is built from its notes and tool calls instead, and ignores
// this text.
func (a *Agent) noteTurnFilesInDraft(ctx context.Context, job *models.Job, chatCtx *chatContext) {
	if len(chatCtx.pendingTurnFiles()) == 0 {
		return
	}
	current, err := a.ds.GetJob(ctx, job.UserID, job.ID)
	if err == nil && strings.TrimSpace(strings.Join(current.DraftDeltas, "")) == "" {
		err = a.ds.AppendJobDraftDeltas(ctx, job.UserID, job.ID, []string{partialTurnFilesMessage})
	}
	if err != nil {
		a.logger.Warn("failed to keep a reply for the files of a turn that ended early",
			zap.String("job_id", job.ID.String()), zap.Error(err))
	}
}

// savePartialTurnFiles saves the files a turn's tools made onto the partial reply of a turn that
// failed or was stopped: they were made, and charged for, whether or not the reply was finished.
// replyID is nil when the turn left no partial.
func (a *Agent) savePartialTurnFiles(ctx context.Context, userID, chatID uuid.UUID, replyID *uuid.UUID, chatCtx *chatContext) {
	files := chatCtx.pendingTurnFiles()
	if replyID == nil || len(files) == 0 {
		return
	}
	a.saveTurnFiles(ctx, userID, &models.ChatMessage{ID: *replyID, ChatID: chatID}, files)
}

// saveTurnFiles saves the files a turn's tools made onto the assistant message reply (its reply, or
// the partial one of a turn that ended early), and links the ones a tool only fetched to look at.
// A file that cannot be saved is logged and left out: the reply is already in the thread, and
// failing the turn over a file would save the reply a second time as a partial. The turn's own end
// (a Stop) does not cut it short; turnFilesTimeout does.
func (a *Agent) saveTurnFiles(ctx context.Context, userID uuid.UUID, reply *models.ChatMessage, files []*models.FileAttachment) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), turnFilesTimeout)
	defer cancel()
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
		// The upload may have failed because ctx ended, so the row is taken back on a context of its own.
		undoCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), jobTerminalPersistTimeout)
		defer cancel()
		if derr := a.ds.DeleteFileAttachment(undoCtx, userID, created.ID); derr != nil {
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
