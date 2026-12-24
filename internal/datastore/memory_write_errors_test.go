package datastore

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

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
