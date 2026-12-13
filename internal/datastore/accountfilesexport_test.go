package datastore

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// The files export walks one row per stored object: reference copies and context-only rows share
// their original's object and are left out, other users' rows never appear, and paging visits
// every row exactly once with Source and ChatID populated.
func TestForEachExportFile_OneRowPerObjectAcrossPages(t *testing.T) {
	ds, cleanup := newFileAttachmentTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createFATestUser(t, ds)
	otherUserID := createFATestUser(t, ds)
	chatID := createFATestChat(t, ds, userID, createFATestModel(t, ds))
	assistantMsg := createFATestChatMessageWithOrigin(t, ds, chatID, "Assistant")
	userMsg := createFATestChatMessageWithOrigin(t, ds, chatID, "User")

	original, err := ds.CreateFileAttachment(ctx, userID, models.FileAttachment{Name: "cat.png", FileType: "image/png", S3Key: "users/u/images/cat.png"})
	require.NoError(t, err)
	_, err = ds.sqlDB.Exec(`UPDATE file_attachments SET created_at = ? WHERE id = ?`, time.Now().Add(-time.Hour), original.ID.String())
	require.NoError(t, err)
	_, err = ds.CreateFileAttachmentReference(ctx, userID, original.ID)
	require.NoError(t, err)
	_, err = ds.CreateContextReference(ctx, userID, original.ID, assistantMsg)
	require.NoError(t, err)

	output, err := ds.CreateFileAttachment(ctx, userID, models.FileAttachment{Name: "chart.png", FileType: "image/png", S3Key: "users/u/images/chart.png", ChatMessageID: &assistantMsg})
	require.NoError(t, err)
	upload, err := ds.CreateFileAttachment(ctx, userID, models.FileAttachment{Name: "notes.txt", FileType: "text/plain", S3Key: "users/u/chats/c/notes.txt", ChatMessageID: &userMsg})
	require.NoError(t, err)
	want := map[uuid.UUID]bool{original.ID: true, output.ID: true, upload.ID: true}
	// Enough plain rows to span several pages.
	for i := range accountFilesExportBatchSize + 5 {
		row, err := ds.CreateFileAttachment(ctx, userID, models.FileAttachment{Name: fmt.Sprintf("f%03d.pdf", i), FileType: "application/pdf"})
		require.NoError(t, err)
		want[row.ID] = true
	}
	_, err = ds.CreateFileAttachment(ctx, otherUserID, models.FileAttachment{Name: "theirs.png", FileType: "image/png", S3Key: "users/u/images/cat.png"})
	require.NoError(t, err)

	seen := map[uuid.UUID]models.FileAttachment{}
	require.NoError(t, ds.ForEachExportFile(ctx, userID, func(f models.FileAttachment) error {
		_, dup := seen[f.ID]
		require.False(t, dup, "row %s visited twice", f.ID)
		seen[f.ID] = f
		return nil
	}))
	require.Len(t, seen, len(want))
	for id := range want {
		require.Contains(t, seen, id)
	}
	require.Equal(t, models.FileAttachmentSourceGenerated, seen[output.ID].Source)
	require.Equal(t, models.FileAttachmentSourceImported, seen[upload.ID].Source)
	require.NotNil(t, seen[upload.ID].ChatID)
	require.Equal(t, chatID, *seen[upload.ID].ChatID)
	require.Equal(t, userID, seen[upload.ID].UserID)
}

func TestFilesExportJobChecks(t *testing.T) {
	ds, cleanup := newJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()
	userID := createJobTestUser(t, ds)

	active, err := ds.HasActiveJobOfType(ctx, userID, models.JobTypeAccountFilesExport)
	require.NoError(t, err)
	require.False(t, active)

	job, err := ds.CreateJob(ctx, userID, models.Job{JobType: models.JobTypeAccountFilesExport, Reference: userID.String(), Status: models.JobStatusPending})
	require.NoError(t, err)
	active, err = ds.HasActiveJobOfType(ctx, userID, models.JobTypeAccountFilesExport)
	require.NoError(t, err)
	require.True(t, active)
	other, err := ds.HasActiveJobOfType(ctx, userID, models.JobTypeAccountExport)
	require.NoError(t, err)
	require.False(t, other, "the account export is a different job type")

	recent, err := ds.HasRecentJobOfType(ctx, userID, models.JobTypeAccountFilesExport, time.Now().Add(-time.Hour))
	require.NoError(t, err)
	require.True(t, recent)

	_, err = ds.UpdateJobStatus(ctx, userID, job.ID, models.JobStatusFailed, "boom")
	require.NoError(t, err)
	active, err = ds.HasActiveJobOfType(ctx, userID, models.JobTypeAccountFilesExport)
	require.NoError(t, err)
	require.False(t, active)
	recent, err = ds.HasRecentJobOfType(ctx, userID, models.JobTypeAccountFilesExport, time.Now().Add(-time.Hour))
	require.NoError(t, err)
	require.False(t, recent, "a failed export doesn't hold the cooldown")
}
