package datastore

import (
	"context"
	"errors"
	"strings"
	"testing"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// A level that does not fit the ids sent with it is the caller's mistake, which the handlers tell
// apart from a server fault by ErrInvalidRequestBody.
func TestValidateLevelInput_MismatchIsAnInvalidRequest(t *testing.T) {
	id := uuid.New()
	for name, input := range map[string]models.CreateMemoryInput{
		"global with a personality":   {Level: models.MemoryLevelGlobal, PinnedPersonalityID: &id},
		"personality without one":     {Level: models.MemoryLevelPersonality},
		"thread without a chat":       {Level: models.MemoryLevelThread},
		"thread with a personality":   {Level: models.MemoryLevelThread, ChatID: &id, PinnedPersonalityID: &id},
		"summary without a chat":      {Level: models.MemoryLevelSummary},
		"summary with a personality":  {Level: models.MemoryLevelSummary, ChatID: &id, PinnedPersonalityID: &id},
		"a level that does not exist": {Level: "galaxy"},
	} {
		require.ErrorIs(t, validateLevelInput(input), ErrInvalidRequestBody, name)
	}
}

func TestUpdateMemoryPin_RefusalsAreTheCallersErrors(t *testing.T) {
	ctx := context.Background()
	ds, cleanup := newMemoryTestDatastore(t)
	defer cleanup()
	userID, chatID := uuid.New(), uuid.New()
	createTestUser(t, ds, userID)
	createTestChat(t, ds, chatID, userID)
	global, err := ds.CreateMemoryFromInput(ctx, userID, models.CreateMemoryInput{Content: "g", Level: models.MemoryLevelGlobal})
	require.NoError(t, err)
	thread, err := ds.CreateMemoryFromInput(ctx, userID, models.CreateMemoryInput{Content: "t", Level: models.MemoryLevelThread, ChatID: &chatID})
	require.NoError(t, err)

	missing := uuid.New()
	_, err = ds.UpdateMemoryPin(ctx, userID, global.ID, &missing)
	require.ErrorIs(t, err, ErrPersonalityNotFound)
	_, err = ds.UpdateMemoryPin(ctx, userID, thread.ID, nil)
	require.ErrorIs(t, err, ErrInvalidRequestBody)
}

func TestUpdateMemory_EmptyTypeIsAnInvalidRequest(t *testing.T) {
	ctx := context.Background()
	ds, cleanup := newMemoryTestDatastore(t)
	defer cleanup()
	userID := uuid.New()
	createTestUser(t, ds, userID)
	mem, err := ds.CreateMemoryFromInput(ctx, userID, models.CreateMemoryInput{Content: "g", Level: models.MemoryLevelGlobal})
	require.NoError(t, err)

	empty := models.MemoryType("")
	_, err = ds.UpdateMemory(ctx, userID, mem.ID, models.MemoryPatch{Type: &empty})
	require.ErrorIs(t, err, ErrInvalidRequestBody)
}

// UpdateMemory writes every column back, so it must hold the row from its read on. SQLite has no
// row locks, so this checks the statement sent to Postgres.
func TestUpdateMemory_LocksTheRowItReads(t *testing.T) {
	var read string
	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherFunc(func(_, actual string) error {
		read = actual
		return nil
	})))
	require.NoError(t, err)
	defer db.Close()
	ds, err := NewDatastore(ent.NewClient(ent.Driver(entsql.OpenDB(dialect.Postgres, db))), db, zap.NewNop(), "12345678901234567890123456789012", nil)
	require.NoError(t, err)
	stop := errors.New("the read is all this test needs")
	mock.ExpectBegin()
	mock.ExpectQuery("").WillReturnError(stop)
	mock.ExpectRollback()

	starred := true
	_, err = ds.UpdateMemory(context.Background(), uuid.New(), uuid.New(), models.MemoryPatch{Starred: &starred})
	require.ErrorIs(t, err, stop)
	require.True(t, strings.HasSuffix(read, "FOR UPDATE"), read)
}
