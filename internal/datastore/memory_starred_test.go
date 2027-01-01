package datastore

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	entmemory "github.com/theimaginaryfoundation/what-iff/ent/memory"
	entschema "github.com/theimaginaryfoundation/what-iff/ent/schema"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// Only the user retires or rewords a memory they starred. Helpers are in memory_merge_fold_test.go.

// The caller planned from what it loaded earlier, so it can ask to absorb a memory the user has
// starred since. That one stays exactly as it was, the rest of the fold goes ahead, and undo
// restores what was folded.
func TestPersistMemoryMergeGroup_FoldLeavesAStarredMemoryActive(t *testing.T) {
	ds, userID, chatID := newFoldTestDatastore(t)
	ctx := context.Background()

	survivorID := insertFoldTestMemory(t, ds, userID, foldTestMemory{content: "Likes tea", confidence: 0.6, embedding: foldTestVector(1)})
	starredID := insertFoldTestMemory(t, ds, userID, foldTestMemory{content: "Drinks oolong", confidence: 0.6, starred: true, embedding: foldTestVector(2)})
	plainID := insertFoldTestMemory(t, ds, userID, foldTestMemory{content: "Prefers green tea", confidence: 0.6, embedding: foldTestVector(3)})
	// Its origin must not reach the survivor either.
	require.NoError(t, ds.dbClient.Memory.UpdateOneID(starredID).SetProvenance(entmemory.ProvenanceExternal).Exec(ctx))
	before := map[uuid.UUID]foldTestMemoryState{}
	for _, id := range []uuid.UUID{survivorID, starredID, plainID} {
		before[id] = foldTestState(t, ds, id)
	}
	members := []models.MemoryMergeSourceMember{
		{Content: "Likes tea", Scope: "User", MemoryID: &survivorID},
		{Content: "Drinks oolong", Scope: "User", MemoryID: &starredID},
		{Content: "Prefers green tea", Scope: "User", MemoryID: &plainID},
	}

	_, err := ds.PersistMemoryMergeGroup(ctx, userID, MemoryMergeInput{
		ChatID:           chatID,
		Group:            foldTestGroup("Likes tea, especially green"),
		DuplicatesFolded: 3,
		SurvivorMemoryID: &survivorID,
		AbsorbMemoryIDs:  []uuid.UUID{starredID, plainID},
		Embedding:        foldTestVector(9),
		SourceMembers:    members,
	})
	require.NoError(t, err)

	require.Equal(t, before[starredID], foldTestState(t, ds, starredID))
	require.Equal(t, entmemory.StatusInactive, foldTestState(t, ds, plainID).Status)
	survivor, err := ds.dbClient.Memory.Get(ctx, survivorID)
	require.NoError(t, err)
	require.Equal(t, entmemory.ProvenanceUser, survivor.Provenance)
	require.Equal(t, 2, survivor.ChainMetadata.DuplicateCount, "the starred memory is not counted")

	event := foldTestEvent(t, ds, userID, survivorID)
	require.Equal(t, 1, event.DuplicatesFolded)
	require.Len(t, event.SourceMembers, 2)
	require.Equal(t, []entschema.MemoryMergeAbsorbedMember{{MemoryID: plainID, PriorStatus: "active"}}, event.Snapshot.AbsorbedMembers)

	_, err = ds.UndoMemoryMergeEvent(ctx, userID, event.ID)
	require.NoError(t, err)
	for id, want := range before {
		require.Equal(t, want, foldTestState(t, ds, id), "memory %s restored", id)
	}
}

// With only starred memories to absorb and no new fact there is nothing to fold: no row changes and
// no event is written. A new fact still folds into the survivor.
func TestPersistMemoryMergeGroup_OnlyStarredToAbsorb(t *testing.T) {
	ds, userID, chatID := newFoldTestDatastore(t)
	ctx := context.Background()

	survivorID := insertFoldTestMemory(t, ds, userID, foldTestMemory{content: "Likes tea", confidence: 0.6, embedding: foldTestVector(1)})
	starredID := insertFoldTestMemory(t, ds, userID, foldTestMemory{content: "Drinks oolong", confidence: 0.6, starred: true, embedding: foldTestVector(2)})
	survivorBefore, starredBefore := foldTestState(t, ds, survivorID), foldTestState(t, ds, starredID)

	mem, err := ds.PersistMemoryMergeGroup(ctx, userID, MemoryMergeInput{
		ChatID:           chatID,
		Group:            foldTestGroup("Likes tea, especially oolong"),
		DuplicatesFolded: 2,
		SurvivorMemoryID: &survivorID,
		AbsorbMemoryIDs:  []uuid.UUID{starredID},
		Embedding:        foldTestVector(9),
	})
	require.NoError(t, err)
	require.Equal(t, survivorID, mem.ID)
	require.Equal(t, survivorBefore, foldTestState(t, ds, survivorID))
	require.Equal(t, starredBefore, foldTestState(t, ds, starredID))
	events, err := ds.dbClient.MemoryMergeEvent.Query().Count(ctx)
	require.NoError(t, err)
	require.Zero(t, events)

	_, err = ds.PersistMemoryMergeGroup(ctx, userID, MemoryMergeInput{
		ChatID:           chatID,
		Group:            foldTestGroup("Likes tea, especially oolong"),
		DuplicatesFolded: 3,
		SurvivorMemoryID: &survivorID,
		AbsorbMemoryIDs:  []uuid.UUID{starredID},
		Embedding:        foldTestVector(9),
		NewMemberOrigin:  &models.MemoryOrigin{},
	})
	require.NoError(t, err)
	require.Equal(t, "Likes tea, especially oolong", foldTestState(t, ds, survivorID).Content)
	require.Equal(t, starredBefore, foldTestState(t, ds, starredID))
	require.Equal(t, 1, foldTestEvent(t, ds, userID, survivorID).DuplicatesFolded)
}

// A fold can record a member that was already inactive. If the user has since brought it back and
// starred it, undoing the fold does not retire it again.
func TestUndoFoldLive_DoesNotRetireAStarredMemory(t *testing.T) {
	ds, userID, chatID := newFoldTestDatastore(t)
	ctx := context.Background()

	survivorID := insertFoldTestMemory(t, ds, userID, foldTestMemory{content: "Likes tea", confidence: 0.6})
	starredLater := insertFoldTestMemory(t, ds, userID, foldTestMemory{content: "Drinks oolong", confidence: 0.6})
	plain := insertFoldTestMemory(t, ds, userID, foldTestMemory{content: "Prefers green tea", confidence: 0.6})
	inactive := []uuid.UUID{starredLater, plain}
	require.NoError(t, ds.dbClient.Memory.Update().Where(entmemory.IDIn(inactive...)).SetStatus(entmemory.StatusInactive).Exec(ctx))

	_, err := ds.PersistMemoryMergeGroup(ctx, userID, MemoryMergeInput{ChatID: chatID, Group: foldTestGroup("Likes tea"), DuplicatesFolded: 3, SurvivorMemoryID: &survivorID, AbsorbMemoryIDs: inactive})
	require.NoError(t, err)
	require.NoError(t, ds.dbClient.Memory.Update().Where(entmemory.IDIn(inactive...)).SetStatus(entmemory.StatusActive).Exec(ctx))
	require.NoError(t, ds.dbClient.Memory.UpdateOneID(starredLater).SetStarred(true).Exec(ctx))

	_, err = ds.UndoMemoryMergeEvent(ctx, userID, foldTestEvent(t, ds, userID, survivorID).ID)
	require.NoError(t, err)
	require.Equal(t, entmemory.StatusActive, foldTestState(t, ds, starredLater).Status)
	require.Equal(t, entmemory.StatusInactive, foldTestState(t, ds, plain).Status)
}

// UnlessStarred is the agent's guard: it refuses a starred memory and changes nothing. The user's
// own edit of a starred memory still goes through.
func TestUpdateMemory_UnlessStarred(t *testing.T) {
	ds, userID, _ := newFoldTestDatastore(t)
	ctx := context.Background()
	starredID := insertFoldTestMemory(t, ds, userID, foldTestMemory{content: "Likes tea", confidence: 0.6, starred: true, embedding: foldTestVector(1)})
	plainID := insertFoldTestMemory(t, ds, userID, foldTestMemory{content: "Likes tea", confidence: 0.6})
	before := foldTestState(t, ds, starredID)
	content := "Likes coffee"

	_, err := ds.UpdateMemory(ctx, userID, starredID, models.MemoryPatch{Content: &content, UnlessStarred: true})
	require.ErrorIs(t, err, ErrMemoryStarred)
	require.Equal(t, before, foldTestState(t, ds, starredID))

	for id, patch := range map[uuid.UUID]models.MemoryPatch{
		plainID:   {Content: &content, UnlessStarred: true},
		starredID: {Content: &content},
	} {
		updated, err := ds.UpdateMemory(ctx, userID, id, patch)
		require.NoError(t, err)
		require.Equal(t, content, updated.Content)
	}
}
