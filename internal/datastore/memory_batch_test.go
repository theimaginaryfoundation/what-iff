package datastore

import (
	"context"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/ent"
	entchat "github.com/theimaginaryfoundation/what-iff/ent/chat"
	"github.com/theimaginaryfoundation/what-iff/ent/hook"
	entmemory "github.com/theimaginaryfoundation/what-iff/ent/memory"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// This file extends memory2_test.go's batch delete/patch coverage. It reuses
// that file's helpers (newMemoryTestDatastore, createTestUser, createTestChat,
// createTestPersonality) since they live in the same package.

// --- DeleteMemoriesBatch: gaps not covered by memory2_test.go ---

func TestDeleteMemoriesBatch_EmptyIDsNoOp(t *testing.T) {
	ctx := context.Background()
	ds, cleanup := newMemoryTestDatastore(t)
	defer cleanup()

	result, err := ds.DeleteMemoriesBatch(ctx, uuid.New(), models.BatchDeleteMemoryInput{})
	require.NoError(t, err)
	require.Equal(t, 0, result.DeletedCount)
}

func TestDeleteMemoriesBatch_PartialSkipsWrongOwnerMemory(t *testing.T) {
	ctx := context.Background()
	ds, cleanup := newMemoryTestDatastore(t)
	defer cleanup()

	ownerID := uuid.New()
	createTestUser(t, ds, ownerID)
	otherUserID := uuid.New()
	createTestUser(t, ds, otherUserID)

	theirs, err := ds.CreateMemoryFromInput(ctx, otherUserID, models.CreateMemoryInput{Content: "not yours", Level: models.MemoryLevelGlobal})
	require.NoError(t, err)
	mine, err := ds.CreateMemoryFromInput(ctx, ownerID, models.CreateMemoryInput{Content: "mine", Level: models.MemoryLevelGlobal})
	require.NoError(t, err)

	result, err := ds.DeleteMemoriesBatch(ctx, ownerID, models.BatchDeleteMemoryInput{
		IDs:       []uuid.UUID{theirs.ID, mine.ID},
		AllOrNone: false,
	})
	require.NoError(t, err)
	require.Equal(t, 1, result.DeletedCount, "wrong-owner id is skipped like a missing one in partial mode")

	exists, err := ds.dbClient.Memory.Query().Where(entmemory.ID(theirs.ID)).Exist(ctx)
	require.NoError(t, err)
	require.True(t, exists, "a delete request from a non-owner must never remove someone else's memory")

	exists, err = ds.dbClient.Memory.Query().Where(entmemory.ID(mine.ID)).Exist(ctx)
	require.NoError(t, err)
	require.False(t, exists)
}

func TestDeleteMemoriesBatch_AllOrNoneWrongOwnerRollsBack(t *testing.T) {
	ctx := context.Background()
	ds, cleanup := newMemoryTestDatastore(t)
	defer cleanup()

	ownerID := uuid.New()
	createTestUser(t, ds, ownerID)
	otherUserID := uuid.New()
	createTestUser(t, ds, otherUserID)

	theirs, err := ds.CreateMemoryFromInput(ctx, otherUserID, models.CreateMemoryInput{Content: "not yours", Level: models.MemoryLevelGlobal})
	require.NoError(t, err)
	mine, err := ds.CreateMemoryFromInput(ctx, ownerID, models.CreateMemoryInput{Content: "mine", Level: models.MemoryLevelGlobal})
	require.NoError(t, err)

	_, err = ds.DeleteMemoriesBatch(ctx, ownerID, models.BatchDeleteMemoryInput{
		IDs:       []uuid.UUID{mine.ID, theirs.ID},
		AllOrNone: true,
	})
	require.ErrorIs(t, err, ErrMemoryNotFound)

	exists, err := ds.dbClient.Memory.Query().Where(entmemory.ID(mine.ID)).Exist(ctx)
	require.NoError(t, err)
	require.True(t, exists, "all_or_none must roll back the whole transaction, including ids that would have succeeded")

	exists, err = ds.dbClient.Memory.Query().Where(entmemory.ID(theirs.ID)).Exist(ctx)
	require.NoError(t, err)
	require.True(t, exists)
}

// --- PatchMemoriesBatch: this datastore method had no coverage beyond the
// too-many-ids guard before this file. ---

func TestPatchMemoriesBatch_EmptyIDsNoOp(t *testing.T) {
	ctx := context.Background()
	ds, cleanup := newMemoryTestDatastore(t)
	defer cleanup()

	result, err := ds.PatchMemoriesBatch(ctx, uuid.New(), models.BatchPatchMemoryInput{})
	require.NoError(t, err)
	require.Equal(t, 0, result.UpdatedCount)
	require.Empty(t, result.Results)
}

func TestPatchMemoriesBatch_HappyPathMultiple(t *testing.T) {
	ctx := context.Background()
	ds, cleanup := newMemoryTestDatastore(t)
	defer cleanup()

	userID := uuid.New()
	createTestUser(t, ds, userID)

	first, err := ds.CreateMemoryFromInput(ctx, userID, models.CreateMemoryInput{Content: "one", Level: models.MemoryLevelGlobal})
	require.NoError(t, err)
	second, err := ds.CreateMemoryFromInput(ctx, userID, models.CreateMemoryInput{Content: "two", Level: models.MemoryLevelGlobal})
	require.NoError(t, err)

	starred := true
	result, err := ds.PatchMemoriesBatch(ctx, userID, models.BatchPatchMemoryInput{
		IDs:   []uuid.UUID{first.ID, second.ID},
		Patch: models.MemoryPatch{Starred: &starred},
	})
	require.NoError(t, err)
	require.Equal(t, 2, result.UpdatedCount)
	require.Len(t, result.Results, 2)
	for _, mem := range result.Results {
		require.True(t, mem.Starred)
	}

	reloaded, err := ds.GetMemory(ctx, userID, first.ID)
	require.NoError(t, err)
	require.True(t, reloaded.Starred, "batch patch must persist, not just echo back the requested change")
}

func TestPatchMemoriesBatch_RejectsMoveThatIncludesThreadMemoryBeforeWriting(t *testing.T) {
	ctx := context.Background()
	ds, cleanup := newMemoryTestDatastore(t)
	defer cleanup()

	userID := uuid.New()
	createTestUser(t, ds, userID)
	personalityID := uuid.New()
	createTestPersonality(t, ds, personalityID, userID)
	chatID := uuid.New()
	createTestChat(t, ds, chatID, userID)

	global, err := ds.CreateMemoryFromInput(ctx, userID, models.CreateMemoryInput{
		Content: "global",
		Level:   models.MemoryLevelGlobal,
	})
	require.NoError(t, err)
	thread, err := ds.CreateMemoryFromInput(ctx, userID, models.CreateMemoryInput{
		Content: "thread",
		Level:   models.MemoryLevelThread,
		ChatID:  &chatID,
	})
	require.NoError(t, err)

	personalityLevel := models.MemoryLevelPersonality
	result, err := ds.PatchMemoriesBatch(ctx, userID, models.BatchPatchMemoryInput{
		IDs: []uuid.UUID{global.ID, thread.ID},
		Patch: models.MemoryPatch{
			Level:                  &personalityLevel,
			SetPinnedPersonalityID: true,
			PinnedPersonalityID:    &personalityID,
		},
		AllOrNone: true,
	})
	require.ErrorIs(t, err, ErrInvalidRequestBody)
	require.Nil(t, result)

	reloaded, err := ds.GetMemory(ctx, userID, global.ID)
	require.NoError(t, err)
	require.Equal(t, models.MemoryLevelGlobal, reloaded.Level)
	require.Nil(t, reloaded.PinnedPersonalityID)
}

func TestUpdateMemory_MovingUserMemoryPreservesSourceChat(t *testing.T) {
	ctx := context.Background()
	ds, cleanup := newMemoryTestDatastore(t)
	defer cleanup()

	userID := uuid.New()
	createTestUser(t, ds, userID)
	personalityID := uuid.New()
	createTestPersonality(t, ds, personalityID, userID)
	chatID := uuid.New()
	createTestChat(t, ds, chatID, userID)

	sourceMemory, err := ds.dbClient.Memory.Create().
		SetContent("user memory with source chat").
		SetScope(entmemory.ScopeUser).
		SetOwnerID(userID).
		SetChatID(chatID).
		Save(ctx)
	require.NoError(t, err)

	personalityLevel := models.MemoryLevelPersonality
	updated, err := ds.UpdateMemory(ctx, userID, sourceMemory.ID, models.MemoryPatch{
		Level:                  &personalityLevel,
		SetPinnedPersonalityID: true,
		PinnedPersonalityID:    &personalityID,
	})
	require.NoError(t, err)
	require.Equal(t, models.MemoryLevelPersonality, updated.Level)
	require.Equal(t, chatID, updated.ChatID)
	require.Equal(t, personalityID, *updated.PinnedPersonalityID)

	hasChat, err := ds.dbClient.Memory.Query().
		Where(entmemory.ID(sourceMemory.ID), entmemory.HasChatWith(entchat.ID(chatID))).
		Exist(ctx)
	require.NoError(t, err)
	require.True(t, hasChat)
}

func TestPatchMemoriesBatch_AllOrNoneChangesNothingWhenOneIsMissing(t *testing.T) {
	ctx := context.Background()
	ds, cleanup := newMemoryTestDatastore(t)
	defer cleanup()

	userID := uuid.New()
	createTestUser(t, ds, userID)

	kept, err := ds.CreateMemoryFromInput(ctx, userID, models.CreateMemoryInput{Content: "original", Level: models.MemoryLevelGlobal})
	require.NoError(t, err)

	// The missing id sorts after every other, so the real memory is patched before the batch fails.
	newContent := "patched before the batch failed"
	result, err := ds.PatchMemoriesBatch(ctx, userID, models.BatchPatchMemoryInput{
		IDs:       []uuid.UUID{kept.ID, uuid.Max},
		Patch:     models.MemoryPatch{Content: &newContent},
		AllOrNone: true,
	})
	require.ErrorIs(t, err, ErrMemoryNotFound)
	require.Nil(t, result)

	reloaded, err := ds.GetMemory(ctx, userID, kept.ID)
	require.NoError(t, err)
	require.Equal(t, "original", reloaded.Content)
}

func TestPatchMemoriesBatch_AllOrNoneReturnsResultsInRequestOrder(t *testing.T) {
	ctx := context.Background()
	ds, cleanup := newMemoryTestDatastore(t)
	defer cleanup()

	userID := uuid.New()
	createTestUser(t, ds, userID)
	ids := make([]uuid.UUID, 4)
	for i := range ids {
		mem, err := ds.CreateMemoryFromInput(ctx, userID, models.CreateMemoryInput{Content: "m", Level: models.MemoryLevelGlobal})
		require.NoError(t, err)
		ids[i] = mem.ID
	}

	starred := true
	result, err := ds.PatchMemoriesBatch(ctx, userID, models.BatchPatchMemoryInput{
		IDs: ids, Patch: models.MemoryPatch{Starred: &starred}, AllOrNone: true,
	})
	require.NoError(t, err)
	require.Equal(t, 4, result.UpdatedCount)
	for i, mem := range result.Results {
		require.Equal(t, ids[i], mem.ID)
		require.True(t, mem.Starred)
	}
}

// An all-or-none batch holds its rows until the commit, so a delete and a patch over the same
// memories must take them in the same order, whatever order each request names them in.
func TestMemoryBatches_AllOrNoneTakeRowsInOneOrder(t *testing.T) {
	ctx := context.Background()
	ds, cleanup := newMemoryTestDatastore(t)
	defer cleanup()
	userID := uuid.New()
	createTestUser(t, ds, userID)

	var ids []uuid.UUID
	for _, content := range []string{"one", "two", "three", "four"} {
		mem, err := ds.CreateMemoryFromInput(ctx, userID, models.CreateMemoryInput{Content: content, Level: models.MemoryLevelGlobal})
		require.NoError(t, err)
		ids = append(ids, mem.ID)
	}
	inOrder := sortedIDs(ids)
	reversed := slices.Clone(inOrder)
	slices.Reverse(reversed)

	var written []uuid.UUID
	ds.dbClient.Memory.Use(func(next ent.Mutator) ent.Mutator {
		return hook.MemoryFunc(func(ctx context.Context, m *ent.MemoryMutation) (ent.Value, error) {
			if id, ok := m.ID(); ok {
				written = append(written, id)
			}
			return next.Mutate(ctx, m)
		})
	})

	starred := true
	_, err := ds.PatchMemoriesBatch(ctx, userID, models.BatchPatchMemoryInput{IDs: reversed, Patch: models.MemoryPatch{Starred: &starred}, AllOrNone: true})
	require.NoError(t, err)
	require.Equal(t, inOrder, written)

	written = nil
	_, err = ds.DeleteMemoriesBatch(ctx, userID, models.BatchDeleteMemoryInput{IDs: reversed, AllOrNone: true})
	require.NoError(t, err)
	require.Equal(t, inOrder, written)
}

func TestPatchMemoriesBatch_PartialSkipsMissingAndWrongOwnerContinues(t *testing.T) {
	ctx := context.Background()
	ds, cleanup := newMemoryTestDatastore(t)
	defer cleanup()

	userID := uuid.New()
	createTestUser(t, ds, userID)
	otherUserID := uuid.New()
	createTestUser(t, ds, otherUserID)

	first, err := ds.CreateMemoryFromInput(ctx, userID, models.CreateMemoryInput{Content: "one", Level: models.MemoryLevelGlobal})
	require.NoError(t, err)
	theirs, err := ds.CreateMemoryFromInput(ctx, otherUserID, models.CreateMemoryInput{Content: "not yours", Level: models.MemoryLevelGlobal})
	require.NoError(t, err)
	second, err := ds.CreateMemoryFromInput(ctx, userID, models.CreateMemoryInput{Content: "two", Level: models.MemoryLevelGlobal})
	require.NoError(t, err)

	starred := true
	result, err := ds.PatchMemoriesBatch(ctx, userID, models.BatchPatchMemoryInput{
		IDs:       []uuid.UUID{first.ID, uuid.New(), theirs.ID, second.ID},
		Patch:     models.MemoryPatch{Starred: &starred},
		AllOrNone: false,
	})
	require.NoError(t, err)
	require.Equal(t, 2, result.UpdatedCount, "missing id and wrong-owner id are both skipped like ErrMemoryNotFound")

	gotIDs := []uuid.UUID{result.Results[0].ID, result.Results[1].ID}
	require.ElementsMatch(t, []uuid.UUID{first.ID, second.ID}, gotIDs)

	otherReloaded, err := ds.GetMemory(ctx, otherUserID, theirs.ID)
	require.NoError(t, err)
	require.False(t, otherReloaded.Starred, "a patch request from a non-owner must never modify someone else's memory")
}

func TestPatchMemoriesBatch_PartialPropagatesNonNotFoundError(t *testing.T) {
	ctx := context.Background()
	ds, cleanup := newMemoryTestDatastore(t)
	defer cleanup()

	userID := uuid.New()
	createTestUser(t, ds, userID)
	otherUserID := uuid.New()
	createTestUser(t, ds, otherUserID)
	ownPersonalityID := uuid.New()
	createTestPersonality(t, ds, ownPersonalityID, userID)
	foreignPersonalityID := uuid.New()
	createTestPersonality(t, ds, foreignPersonalityID, otherUserID)

	// Personality-level memories so the shared patch's pinned_personality_id
	// clears validateLevelInput and reaches the ownership check.
	first, err := ds.CreateMemoryFromInput(ctx, userID, models.CreateMemoryInput{Content: "one", Level: models.MemoryLevelPersonality, PinnedPersonalityID: &ownPersonalityID})
	require.NoError(t, err)
	second, err := ds.CreateMemoryFromInput(ctx, userID, models.CreateMemoryInput{Content: "two", Level: models.MemoryLevelPersonality, PinnedPersonalityID: &ownPersonalityID})
	require.NoError(t, err)

	// A patch that fails validation (here: re-pinning to a personality the
	// caller doesn't own) aborts the whole partial batch immediately — it is
	// not silently skipped the way ErrMemoryNotFound is.
	result, err := ds.PatchMemoriesBatch(ctx, userID, models.BatchPatchMemoryInput{
		IDs: []uuid.UUID{first.ID, second.ID},
		Patch: models.MemoryPatch{
			SetPinnedPersonalityID: true,
			PinnedPersonalityID:    &foreignPersonalityID,
		},
		AllOrNone: false,
	})
	require.ErrorIs(t, err, ErrPersonalityNotFound)
	require.Nil(t, result)

	reloaded, err := ds.GetMemory(ctx, userID, second.ID)
	require.NoError(t, err)
	require.Equal(t, ownPersonalityID, *reloaded.PinnedPersonalityID, "the batch must stop at the first failing id rather than continuing to the rest")
}

func TestPatchMemoriesBatch_AllOrNonePropagatesNonNotFoundError(t *testing.T) {
	ctx := context.Background()
	ds, cleanup := newMemoryTestDatastore(t)
	defer cleanup()

	userID := uuid.New()
	createTestUser(t, ds, userID)
	otherUserID := uuid.New()
	createTestUser(t, ds, otherUserID)
	ownPersonalityID := uuid.New()
	createTestPersonality(t, ds, ownPersonalityID, userID)
	foreignPersonalityID := uuid.New()
	createTestPersonality(t, ds, foreignPersonalityID, otherUserID)

	first, err := ds.CreateMemoryFromInput(ctx, userID, models.CreateMemoryInput{Content: "one", Level: models.MemoryLevelPersonality, PinnedPersonalityID: &ownPersonalityID})
	require.NoError(t, err)

	result, err := ds.PatchMemoriesBatch(ctx, userID, models.BatchPatchMemoryInput{
		IDs: []uuid.UUID{first.ID},
		Patch: models.MemoryPatch{
			SetPinnedPersonalityID: true,
			PinnedPersonalityID:    &foreignPersonalityID,
		},
		AllOrNone: true,
	})
	require.ErrorIs(t, err, ErrPersonalityNotFound)
	require.Nil(t, result)
}
