package datastore

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// A memory import looks up every id its archive names. A database caps the parameters of one
// statement (32,766 on SQLite, 65,535 on Postgres), so a large archive needs several lookups.
func TestMemoryImportIDLookups_AcceptMoreIDsThanOneStatement(t *testing.T) {
	ctx := context.Background()
	ds, cleanup := newMemoryTestDatastore(t)
	defer cleanup()
	userID, chatID, personalityID := uuid.New(), uuid.New(), uuid.New()
	createTestUser(t, ds, userID)
	createTestChat(t, ds, chatID, userID)
	createTestPersonality(t, ds, personalityID, userID)
	created, err := ds.CreateMemoryFromInput(ctx, userID, models.CreateMemoryInput{Content: "tea", Level: models.MemoryLevelGlobal})
	require.NoError(t, err)

	// idsWith is a long list of unknown ids with the known one at both ends.
	idsWith := func(known uuid.UUID) []uuid.UUID {
		ids := make([]uuid.UUID, 40_000)
		for i := range ids {
			ids[i] = uuid.New()
		}
		ids[0], ids[len(ids)-1] = known, known
		return ids
	}
	for name, tc := range map[string]struct {
		known  uuid.UUID
		lookup func(ids []uuid.UUID) (map[uuid.UUID]struct{}, error)
	}{
		"memories": {created.ID, func(ids []uuid.UUID) (map[uuid.UUID]struct{}, error) { return ds.existingAnyMemoryIDs(ctx, ids) }},
		"own memories": {created.ID, func(ids []uuid.UUID) (map[uuid.UUID]struct{}, error) {
			return ds.MemoryIDsOwnedByUser(ctx, userID, ids)
		}},
		"chats": {chatID, func(ids []uuid.UUID) (map[uuid.UUID]struct{}, error) { return ds.existingChatIDs(ctx, userID, ids) }},
		"personalities": {personalityID, func(ids []uuid.UUID) (map[uuid.UUID]struct{}, error) {
			return ds.existingPersonalityIDs(ctx, userID, ids)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := tc.lookup(idsWith(tc.known))
			require.NoError(t, err)
			require.Equal(t, map[uuid.UUID]struct{}{tc.known: {}}, got)
		})
	}
}

// An account import finds its restored chats by hash, one for each conversation in the archive.
func TestImportedChatIDsByHash_AcceptsMoreHashesThanOneStatement(t *testing.T) {
	ctx := context.Background()
	ds, cleanup := newMemoryTestDatastore(t)
	defer cleanup()
	userID, chatID := uuid.New(), uuid.New()
	createTestUser(t, ds, userID)
	createTestChat(t, ds, chatID, userID)
	require.NoError(t, ds.dbClient.Chat.UpdateOneID(chatID).SetImportHash("known").Exec(ctx))

	hashes := make([]string, 40_000)
	for i := range hashes {
		hashes[i] = uuid.NewString()
	}
	hashes[len(hashes)-1] = "known"
	got, err := ds.ImportedChatIDsByHash(ctx, userID, hashes)
	require.NoError(t, err)
	require.Equal(t, map[string]uuid.UUID{"known": chatID}, got)

	got, err = ds.ImportedChatIDsByHash(ctx, userID, nil)
	require.NoError(t, err)
	require.Empty(t, got)
}
