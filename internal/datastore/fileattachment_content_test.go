package datastore

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/filechunk"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

func TestSwapFileObject_VersionCheckAndSharedRows(t *testing.T) {
	ds, cleanup := newFileAttachmentTestDatastore(t)
	defer cleanup()
	ctx := context.Background()
	userID := createFATestUser(t, ds)
	other := createFATestUser(t, ds)

	orig, err := ds.CreateFileAttachment(ctx, userID, models.FileAttachment{Name: "notes.md", FileType: "text/markdown", S3Key: "users/u/files/v1_notes.md", Folder: "docs"})
	require.NoError(t, err)
	require.Equal(t, 1, orig.ContentVersion, "a new row starts at version 1")
	copyRow, err := ds.CreateFileAttachmentReference(ctx, userID, orig.ID)
	require.NoError(t, err)
	chatID := createFATestChat(t, ds, userID, uuid.Nil)
	msgID := createFATestChatMessage(t, ds, chatID)
	ctxRow, err := ds.CreateContextReference(ctx, userID, orig.ID, msgID)
	require.NoError(t, err)
	_, err = ds.CreateFileAttachment(ctx, other, models.FileAttachment{Name: "notes.md", FileType: "text/markdown", S3Key: "users/u/files/v1_notes.md"})
	require.NoError(t, err, "another owner's row on the same key is never touched")

	stale := 7
	moved, err := ds.SwapFileObject(ctx, userID, orig.ID, orig.S3Key, "users/u/files/v2_notes.md", SwapFileObjectOptions{ExpectVersion: &stale})
	require.NoError(t, err)
	require.Empty(t, moved, "a stale If-Match version does not swap")
	moved, err = ds.SwapFileObject(ctx, userID, orig.ID, "users/u/files/wrong.md", "users/u/files/v2_notes.md", SwapFileObjectOptions{})
	require.NoError(t, err)
	require.Empty(t, moved, "a stale old key does not swap")
	moved, err = ds.SwapFileObject(ctx, userID, orig.ID, orig.S3Key, "users/u/files/v2_notes.md", SwapFileObjectOptions{AgentOnly: true})
	require.NoError(t, err)
	require.Empty(t, moved, "AgentOnly refuses a user upload")

	v1 := 1
	moved, err = ds.SwapFileObject(ctx, userID, orig.ID, orig.S3Key, "users/u/files/v2_notes.md", SwapFileObjectOptions{
		ExpectVersion: &v1, SizeBytes: 42, SHA256: "abc", MoveSharedRows: true,
	})
	require.NoError(t, err)
	require.Len(t, moved, 2, "neither the context-only row nor another user's")
	require.ElementsMatch(t, []uuid.UUID{orig.ID, copyRow.ID}, []uuid.UUID{moved[0].ID, moved[1].ID})
	for _, row := range moved {
		require.Equal(t, 2, row.ContentVersion, "read after the move")
	}

	got, err := ds.GetFileAttachment(ctx, userID, orig.ID)
	require.NoError(t, err)
	require.Equal(t, "users/u/files/v2_notes.md", got.S3Key)
	require.Equal(t, 2, got.ContentVersion)
	require.Equal(t, "abc", got.ContentSHA256)
	require.NotNil(t, got.SizeBytes)
	require.EqualValues(t, 42, *got.SizeBytes)
	require.NotNil(t, got.UpdatedAt)

	gotCopy, err := ds.GetFileAttachment(ctx, userID, copyRow.ID)
	require.NoError(t, err)
	require.Equal(t, "users/u/files/v2_notes.md", gotCopy.S3Key, "the chat copy moves with the file")
	require.Equal(t, 2, gotCopy.ContentVersion)
	gotCtx, err := ds.GetFileAttachment(ctx, userID, ctxRow.ID)
	require.NoError(t, err)
	require.Equal(t, "users/u/files/v1_notes.md", gotCtx.S3Key, "a context-only row keeps what the reply saw")
	theirs, err := ds.FindFileAttachmentsAtPath(ctx, other, "", "notes.md")
	require.NoError(t, err)
	require.Len(t, theirs, 1)
	require.Equal(t, "users/u/files/v1_notes.md", theirs[0].S3Key)

	page, err := ds.ListFileAttachments(ctx, userID, 1, 50, models.FileAttachmentFilters{ExcludeReferenceCopies: true, Kind: models.GalleryKindFiles})
	require.NoError(t, err)
	require.Equal(t, 1, page.TotalCount, "the copy still hides behind the original in the gallery")
	require.Equal(t, orig.ID, page.Results[0].(*models.FileAttachment).ID)
}

// The caller refreshes what is stored per row for the rows a swap returns. A swap that commits
// without naming them would leave the chat copies with the old thumbnails and search text.
func TestSwapFileObject_MovesNothingWhenTheMovedRowsCannotBeRead(t *testing.T) {
	ds, cleanup := newFileAttachmentTestDatastore(t)
	defer cleanup()
	ctx := context.Background()
	userID := createFATestUser(t, ds)
	orig, err := ds.CreateFileAttachment(ctx, userID, models.FileAttachment{Name: "p.png", FileType: "image/png", S3Key: "v1"})
	require.NoError(t, err)
	copyRow, err := ds.CreateFileAttachmentReference(ctx, userID, orig.ID)
	require.NoError(t, err)

	dbDown := errors.New("db down")
	failReads := true
	ds.dbClient.FileAttachment.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
		return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
			if failReads {
				return nil, dbDown
			}
			return next.Query(ctx, q)
		})
	}))
	moved, err := ds.SwapFileObject(ctx, userID, orig.ID, "v1", "v2", SwapFileObjectOptions{MoveSharedRows: true})
	require.ErrorIs(t, err, dbDown)
	require.Empty(t, moved)

	failReads = false
	for _, id := range []uuid.UUID{orig.ID, copyRow.ID} {
		got, err := ds.GetFileAttachment(ctx, userID, id)
		require.NoError(t, err)
		require.Equal(t, "v1", got.S3Key)
		require.Equal(t, 1, got.ContentVersion)
	}
}

// createFileChunkTestSchema adds the file_chunks table the SQLite fixtures lack (chunk tests
// otherwise use sqlmock); the embedding column is a blob here, since SQLite has no vector type.
func createFileChunkTestSchema(t *testing.T, db *sql.DB) {
	t.Helper()
	_, err := db.Exec(`CREATE TABLE IF NOT EXISTS file_chunks (
		id uuid PRIMARY KEY,
		content text NOT NULL,
		embedding blob,
		sequence integer NOT NULL,
		metadata json,
		file_chunk_file_attachment uuid
	)`)
	require.NoError(t, err)
}

func TestFileChunks_FollowTheVersionTheyWereMadeFrom(t *testing.T) {
	ds, cleanup := newTestDatastore(t, createMemoryImportTestSchema, createAccountBackupTestSchema, createFileAttachmentTestSchema, alterChatsTableForAgentJobTests, createFileChunkTestSchema)
	defer cleanup()
	ctx := context.Background()
	userID := createFATestUser(t, ds)
	att, err := ds.CreateFileAttachment(ctx, userID, models.FileAttachment{Name: "a.txt", FileType: "text/plain", S3Key: "v1"})
	require.NoError(t, err)
	chunk := func(text string) []FileChunkInput {
		return []FileChunkInput{{Content: text, Embedding: []float32{1}, Metadata: map[string]string{}}}
	}
	requireIndex := func(status string, want ...string) {
		t.Helper()
		got, err := ds.GetFileAttachment(ctx, userID, att.ID)
		require.NoError(t, err)
		require.Equal(t, status, got.ChunkStatus)
		texts, err := ds.dbClient.FileChunk.Query().Select(filechunk.FieldContent).Strings(ctx)
		require.NoError(t, err)
		require.ElementsMatch(t, want, texts)
	}
	require.NoError(t, ds.CreateFileChunks(ctx, att.ID, chunk("upload")))
	require.ErrorIs(t, ds.CreateFileChunks(ctx, att.ID, chunk("again")), ErrAlreadyChunked)
	requireIndex("chunked", "upload")

	cleared, err := ds.ClearFileChunks(ctx, att.ID, "v1")
	require.NoError(t, err)
	require.True(t, cleared)
	requireIndex("pending")

	swapped, err := ds.SwapFileObject(ctx, userID, att.ID, "v1", "v2", SwapFileObjectOptions{})
	require.NoError(t, err)
	require.Len(t, swapped, 1)
	stored, err := ds.ReplaceFileChunks(ctx, att.ID, "v2", chunk("second"))
	require.NoError(t, err)
	require.True(t, stored)
	requireIndex("chunked", "second")

	// The first save's run finishes last.
	stored, err = ds.ReplaceFileChunks(ctx, att.ID, "v1", chunk("first"))
	require.NoError(t, err)
	require.False(t, stored)
	cleared, err = ds.ClearFileChunks(ctx, att.ID, "v1")
	require.NoError(t, err)
	require.False(t, cleared)
	requireIndex("chunked", "second")

	stored, err = ds.ReplaceFileChunks(ctx, att.ID, "v2", nil)
	require.NoError(t, err)
	require.True(t, stored)
	requireIndex("chunked")
}

func TestUpdateFileAttachmentName_Hardening(t *testing.T) {
	ds, cleanup := newFileAttachmentTestDatastore(t)
	defer cleanup()
	ctx := context.Background()
	userID := createFATestUser(t, ds)

	a, err := ds.CreateFileAttachment(ctx, userID, models.FileAttachment{Name: "report.md", FileType: "text/markdown", S3Key: "users/u/files/a.md", Folder: "docs"})
	require.NoError(t, err)
	_, err = ds.CreateFileAttachment(ctx, userID, models.FileAttachment{Name: "Taken.md", FileType: "text/markdown", S3Key: "users/u/files/b.md", Folder: "docs"})
	require.NoError(t, err)
	copyRow, err := ds.CreateFileAttachmentReference(ctx, userID, a.ID)
	require.NoError(t, err)

	_, err = ds.UpdateFileAttachmentName(ctx, userID, a.ID, "taken.MD")
	require.ErrorIs(t, err, ErrFileAttachmentPathTaken, "case-insensitive clash in the same folder")
	_, err = ds.UpdateFileAttachmentName(ctx, userID, a.ID, "bad/name.md")
	require.ErrorIs(t, err, models.ErrInvalidFileName)

	// A new extension the allowlist knows changes the type; the chat copy follows.
	renamed, err := ds.UpdateFileAttachmentName(ctx, userID, a.ID, "report.txt")
	require.NoError(t, err)
	require.Equal(t, "report.txt", renamed.Name)
	require.Equal(t, "text/plain", renamed.FileType)
	require.Nil(t, renamed.UpdatedAt, "a rename is not a content change")
	gotCopy, err := ds.GetFileAttachment(ctx, userID, copyRow.ID)
	require.NoError(t, err)
	require.Equal(t, "report.txt", gotCopy.Name)
	require.Equal(t, "text/plain", gotCopy.FileType)

	// No extension keeps the current one; an unknown extension keeps the type.
	renamed, err = ds.UpdateFileAttachmentName(ctx, userID, a.ID, "summary")
	require.NoError(t, err)
	require.Equal(t, "summary.txt", renamed.Name)
	renamed, err = ds.UpdateFileAttachmentName(ctx, userID, a.ID, "summary.weird")
	require.NoError(t, err)
	require.Equal(t, "text/plain", renamed.FileType)

	// An image stays an image whatever the new extension says.
	img, err := ds.CreateFileAttachment(ctx, userID, models.FileAttachment{Name: "pic.png", FileType: "image/png", S3Key: "users/u/images/pic.png"})
	require.NoError(t, err)
	renamed, err = ds.UpdateFileAttachmentName(ctx, userID, img.ID, "pic.txt")
	require.NoError(t, err)
	require.Equal(t, "image/png", renamed.FileType)
	renamed, err = ds.UpdateFileAttachmentName(ctx, userID, img.ID, "pic.jpg")
	require.NoError(t, err)
	require.Equal(t, "image/jpeg", renamed.FileType)

	// Skill bundle files are refused.
	skill, err := ds.CreateFileAttachment(ctx, userID, models.FileAttachment{Name: "SKILL.md", FileType: "text/markdown", S3Key: "users/u/skills/s/x.md", Folder: "skills/demo/references", Origin: models.FileOriginSkill, SkillID: ptrUUID(uuid.New())})
	if err == nil {
		_, err = ds.UpdateFileAttachmentName(ctx, userID, skill.ID, "other.md")
		require.ErrorIs(t, err, ErrSkillFileImmutable)
	}
}
