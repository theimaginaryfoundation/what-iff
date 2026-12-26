package agent

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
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
// A file that cannot be saved leaves nothing behind and is mentioned at the end of the reply
// (noteUnsavedFiles): the reply is already in the thread, and failing the turn over a file would
// save the reply a second time as a partial. The turn's own end (a Stop) does not cut the uploads
// short; turnFilesTimeout does.
func (a *Agent) saveTurnFiles(ctx context.Context, userID uuid.UUID, reply *models.ChatMessage, files []*models.FileAttachment) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), turnFilesTimeout)
	defer cancel()
	unsaved := 0
	shownForContext := map[uuid.UUID]bool{}
	for _, file := range files {
		if file == nil {
			continue
		}
		if file.ContextOnly {
			a.linkContextAttachment(ctx, userID, reply.ID, file, shownForContext)
			continue
		}
		if strings.TrimSpace(file.FileContent) == "" {
			a.logger.Warn("skipping empty tool-generated attachment",
				zap.String("chat_message_id", reply.ID.String()))
			continue
		}
		if err := a.saveGeneratedFile(ctx, userID, reply, file); err != nil {
			unsaved++
			a.logger.Error("failed to save a tool-generated attachment",
				zap.String("chat_message_id", reply.ID.String()),
				zap.String("name", file.Name),
				zap.Error(err),
			)
		}
	}
	a.noteUnsavedFiles(ctx, userID, reply.ID, unsaved)
}
