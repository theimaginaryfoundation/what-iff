package datastore

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// A file the agent fetched to look at (find_context) is shown on the reply as a context-only
// reference: it shares the original's stored object, loads with the reply, and is never listed
// as a file of its own, even after the original is deleted.
func TestContextReferenceIsShownOnTheReplyButNeverListed(t *testing.T) {
	f := newFolderFixture(t)
	ctx := context.Background()
	chatID := createFATestChat(t, f.ds, f.user, createFATestModel(t, f.ds))
	replyID := createFATestChatMessageWithOrigin(t, f.ds, chatID, "Assistant")

	ref, err := f.ds.CreateContextReference(ctx, f.user, f.ids["art.png"], replyID)
	require.NoError(t, err)
	assert.True(t, ref.ContextOnly)
	assert.Equal(t, "k/art.png", ref.S3Key, "no new object: it shares the original's")
	assert.Equal(t, "art.png", ref.Name)
	assert.Equal(t, "", ref.Folder)

	loaded, err := f.ds.GetFileAttachment(ctx, f.user, ref.ID)
	require.NoError(t, err)
	require.NotNil(t, loaded.ChatMessageID)
	assert.Equal(t, replyID, *loaded.ChatMessageID, "the person sees the file on the reply")
	assert.True(t, loaded.ContextOnly, "loaded with its flag, so the relay can skip it")

	listed := func(filters models.FileAttachmentFilters) int {
		page, err := f.ds.ListFileAttachments(ctx, f.user, 1, 100, filters)
		require.NoError(t, err)
		n := 0
		for _, r := range page.Results {
			if r.(*models.FileAttachment).ID == ref.ID {
				n++
			}
		}
		return n
	}
	assert.Zero(t, listed(models.FileAttachmentFilters{}), "not in the agent's or the API's file list")
	assert.Zero(t, listed(models.FileAttachmentFilters{ExcludeReferenceCopies: true}), "not in the gallery")

	require.NoError(t, f.ds.DeleteFileAttachment(ctx, f.user, f.ids["art.png"]))
	assert.Zero(t, listed(models.FileAttachmentFilters{ExcludeReferenceCopies: true}),
		"deleting the original does not bring the reference into the gallery")
	folders, err := f.ds.ListGalleryFolders(ctx, f.user, models.GalleryKindAll)
	require.NoError(t, err)
	for _, fc := range folders {
		assert.NotEqual(t, "", fc.Path)
	}
	moved, err := f.ds.MoveFileAttachmentsToFolder(ctx, f.user, []uuid.UUID{ref.ID}, "x")
	require.NoError(t, err)
	assert.Zero(t, moved, "a context reference is not a gallery file to move")
}

// A file fetched into a reply, reused in a chat, then deleted: the chat copy is the file from then
// on, so the older context-only row must not keep it out of the gallery.
func TestExcludeReferenceCopies_AContextRowNeverHidesTheSurvivingCopy(t *testing.T) {
	ds, cleanup := newFileAttachmentTestDatastore(t)
	defer cleanup()
	ctx := context.Background()
	userID := createFATestUser(t, ds)
	chatID := createFATestChat(t, ds, userID, createFATestModel(t, ds))
	reply := createFATestChatMessageWithOrigin(t, ds, chatID, "Assistant")

	original, err := ds.CreateFileAttachment(ctx, userID, models.FileAttachment{
		Name: "chart.png", FileType: "image/png", S3Key: "users/u/images/chart.png",
	})
	require.NoError(t, err)
	fetched, err := ds.CreateContextReference(ctx, userID, original.ID, reply)
	require.NoError(t, err)
	reused, err := ds.CreateFileAttachmentReference(ctx, userID, original.ID)
	require.NoError(t, err)
	for id, age := range map[uuid.UUID]time.Duration{original.ID: 3 * time.Hour, fetched.ID: 2 * time.Hour, reused.ID: time.Hour} {
		_, err = ds.sqlDB.Exec(`UPDATE file_attachments SET created_at = ? WHERE id = ?`, time.Now().Add(-age), id.String())
		require.NoError(t, err)
	}
	require.NoError(t, ds.DeleteFileAttachment(ctx, userID, original.ID))

	page, err := ds.ListFileAttachments(ctx, userID, 1, 10, models.FileAttachmentFilters{ExcludeReferenceCopies: true})
	require.NoError(t, err)
	require.Equal(t, 1, page.TotalCount)
	assert.Equal(t, reused.ID, page.Results[0].(*models.FileAttachment).ID)
}
