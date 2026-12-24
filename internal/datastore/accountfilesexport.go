package datastore

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/theimaginaryfoundation/what-iff/ent"
	entchat "github.com/theimaginaryfoundation/what-iff/ent/chat"
	entchatmessage "github.com/theimaginaryfoundation/what-iff/ent/chatmessage"
	entfileattachment "github.com/theimaginaryfoundation/what-iff/ent/fileattachment"
	entjob "github.com/theimaginaryfoundation/what-iff/ent/job"
	entpersonality "github.com/theimaginaryfoundation/what-iff/ent/personality"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// accountFilesExportBatchSize bounds the attachment rows one page of the files export holds.
const accountFilesExportBatchSize = 100

// exportFileColumns is every file_attachments column the files export reads: all but
// file_content, a legacy text column that can be large and that the export never needs (the bytes
// come from the object store).
var exportFileColumns = []string{
	entfileattachment.FieldID,
	entfileattachment.FieldName,
	entfileattachment.FieldFileType,
	entfileattachment.FieldDescription,
	entfileattachment.FieldS3Key,
	entfileattachment.FieldFolder,
	entfileattachment.FieldContextOnly,
	entfileattachment.FieldCreatedAt,
	entfileattachment.FieldOrigin,
	entfileattachment.FieldSkillID,
	entfileattachment.FieldCreatedByPersonalityID,
	entfileattachment.FieldCreatedByChatID,
	entfileattachment.FieldUpdatedAt,
	entfileattachment.FieldSizeBytes,
	entfileattachment.FieldContentVersion,
	entfileattachment.FieldOriginalID,
	entfileattachment.FieldContentSha256,
}

// ForEachExportFile calls fn with each of the user's files for the files export, in id order (a
// primary-key keyset: stable, and unaffected by rows sharing a timestamp), one stored object per
// call: reference copies (a gallery file reused in a chat, and
// context-only rows) share their original's object and are left out, the same rule the gallery
// lists by. Rows are paged and loaded without file_content or message text, so only one small page
// is held at a time. The models carry Source, ChatID and PersonalityID. An error from fn stops the
// walk and is returned.
func (d *Datastore) ForEachExportFile(ctx context.Context, userID uuid.UUID, fn func(models.FileAttachment) error) error {
	var lastID uuid.UUID
	hasCursor := false
	for {
		query := d.dbClient.FileAttachment.Query().
			Where(entfileattachment.HasOwnerWith(user.ID(userID)), excludeReferenceCopies())
		if hasCursor {
			query = query.Where(entfileattachment.IDGT(lastID))
		}
		rows, err := query.
			Select(exportFileColumns...).
			WithChatMessage(func(q *ent.ChatMessageQuery) {
				q.Select(entchatmessage.FieldID, entchatmessage.FieldOrigin)
				q.WithChat(func(cq *ent.ChatQuery) { cq.Select(entchat.FieldID) })
			}).
			WithPersonality(func(q *ent.PersonalityQuery) {
				q.Select(entpersonality.FieldID, entpersonality.FieldName)
			}).
			Order(ent.Asc(entfileattachment.FieldID)).
			Limit(accountFilesExportBatchSize).
			All(ctx)
		if err != nil {
			return err
		}
		for _, r := range rows {
			m := toFileAttachmentModel(r)
			m.UserID = userID
			if err := fn(*m); err != nil {
				return err
			}
		}
		if len(rows) < accountFilesExportBatchSize {
			return nil
		}
		lastID = rows[len(rows)-1].ID
		hasCursor = true
	}
}

// HasActiveJobOfType reports whether the user has a pending or processing job of jobType. The
// files export allows one at a time per user, across API instances.
func (d *Datastore) HasActiveJobOfType(ctx context.Context, userID uuid.UUID, jobType string) (bool, error) {
	return d.dbClient.Job.Query().
		Where(
			entjob.JobTypeEQ(jobType),
			entjob.StatusIn(entjob.Status(string(models.JobStatusPending)), entjob.Status(string(models.JobStatusProcessing))),
			entjob.HasOwnerWith(user.ID(userID)),
		).
		Exist(ctx)
}

// HasRecentJobOfType reports whether the user created a job of jobType at or after since that
// hasn't failed. It backs the account and files export cooldowns across API instances; a failed export doesn't
// count, so the user can retry it right away.
func (d *Datastore) HasRecentJobOfType(ctx context.Context, userID uuid.UUID, jobType string, since time.Time) (bool, error) {
	return d.dbClient.Job.Query().
		Where(
			entjob.JobTypeEQ(jobType),
			entjob.CreatedAtGTE(since),
			entjob.StatusNEQ(entjob.Status(string(models.JobStatusFailed))),
			entjob.HasOwnerWith(user.ID(userID)),
		).
		Exist(ctx)
}
