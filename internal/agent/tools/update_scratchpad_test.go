package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// UpdateScratchpadTool's cheapest branch is the invalid-JSON-args guard,
// which fires before any datastore access, so datastore can stay nil.
func TestUpdateScratchpadTool_InvalidArgsReturnsErrorResult(t *testing.T) {
	t.Parallel()

	tool := &ScratchpadTool{logger: zap.NewNop()}
	chat := &models.Chat{ID: uuid.New(), UserID: uuid.New(), PersonalityID: uuid.New()}

	out, err := tool.UpdateScratchpadTool(context.Background(), chat, []byte(`not json`))
	require.NoError(t, err)
	require.Contains(t, out, "invalid arguments")
	require.Contains(t, out, `"success":false`)
}

func runUpdateScratchpad(t *testing.T, tool *ScratchpadTool, chat *models.Chat, note string) updateScratchpadToolResult {
	t.Helper()
	args, err := json.Marshal(updateScratchpadToolArgs{Content: note})
	require.NoError(t, err)
	out, err := tool.UpdateScratchpadTool(context.Background(), chat, args)
	require.NoError(t, err)
	var res updateScratchpadToolResult
	require.NoError(t, json.Unmarshal([]byte(out), &res))
	return res
}

// The note guards run before storage, so a nil datastore proves nothing was written.
func TestUpdateScratchpadTool_RejectsEmptyAndOverlongNotes(t *testing.T) {
	t.Parallel()
	tool := &ScratchpadTool{logger: zap.NewNop()}
	chat := &models.Chat{ID: uuid.New(), UserID: uuid.New(), PersonalityID: uuid.New()}

	res := runUpdateScratchpad(t, tool, chat, "  \n ")
	require.False(t, res.Success)
	require.Contains(t, res.Error, "cannot be empty")

	res = runUpdateScratchpad(t, tool, chat, strings.Repeat("x", ScratchpadNoteMaxChars+1))
	require.False(t, res.Success)
	require.Contains(t, res.Error, "note is too long")
	require.Equal(t, ScratchpadNoteMaxChars, res.MaxLength)
}

func TestScratchpadBoundsAreSane(t *testing.T) {
	require.Greater(t, ScratchpadMaxChars, ScratchpadNoteMaxChars, "the ceiling must leave room for more than one note")
}

func newScratchpadTestTool(t *testing.T) (*ScratchpadTool, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	client := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.SQLite, db)))
	t.Cleanup(func() { _ = client.Close() })
	ds, err := datastore.NewDatastore(client, db, zap.NewNop(), "12345678901234567890123456789012", nil)
	require.NoError(t, err)
	return NewScratchpadTool(ds, zap.NewNop()), mock
}

func personalityRows(id uuid.UUID, scratchpad string) *sqlmock.Rows {
	return sqlmock.NewRows([]string{"id", "scratchpad", "scratchpad_history"}).AddRow(id, scratchpad, "[]")
}

func TestUpdateScratchpadTool_AppendsToExistingScratchpad(t *testing.T) {
	t.Parallel()
	tool, mock := newScratchpadTestTool(t)
	chat := &models.Chat{ID: uuid.New(), UserID: uuid.New(), PersonalityID: uuid.New()}

	mock.ExpectBegin()
	mock.ExpectQuery("SELECT .* FROM `personalities`").WillReturnRows(personalityRows(chat.PersonalityID, "existing notes"))
	mock.ExpectExec("UPDATE `personalities` SET `updated_at` = ., `scratchpad` = .").
		WithArgs(sqlmock.AnyArg(), "existing notes\n\nuser prefers tea", sqlmock.AnyArg()).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery("SELECT .* FROM `personalities`").WillReturnRows(personalityRows(chat.PersonalityID, "existing notes\n\nuser prefers tea"))
	mock.ExpectCommit()

	res := runUpdateScratchpad(t, tool, chat, "user prefers tea")
	require.True(t, res.Success, res.Error)
	require.Equal(t, len("existing notes\n\nuser prefers tea"), res.ContentLength)
	require.Equal(t, ScratchpadMaxChars, res.MaxLength)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestUpdateScratchpadTool_FullScratchpadIsAClearToolError(t *testing.T) {
	t.Parallel()
	tool, mock := newScratchpadTestTool(t)
	chat := &models.Chat{ID: uuid.New(), UserID: uuid.New(), PersonalityID: uuid.New()}

	mock.ExpectBegin()
	mock.ExpectQuery("SELECT .* FROM `personalities`").WillReturnRows(personalityRows(chat.PersonalityID, strings.Repeat("a", ScratchpadMaxChars-3)))
	mock.ExpectRollback()

	res := runUpdateScratchpad(t, tool, chat, "one more note")
	require.False(t, res.Success)
	require.Contains(t, res.Error, "the scratchpad is full")
	require.Contains(t, res.Error, "create_memory")
	require.NoError(t, mock.ExpectationsWereMet())
}
