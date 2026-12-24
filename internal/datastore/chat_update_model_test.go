package datastore

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// Callers of UpdateChat load the chat, change what was asked for and save the whole record, so the
// chat's own model rides along with every rename or archive. Only picking a different model may be
// refused because of the model.
func TestUpdateChat_ChecksTheModelOnlyWhenItChanges(t *testing.T) {
	ds, cleanup := newTestDatastore(t, createGeneratedTestSchema)
	defer cleanup()
	ctx := context.Background()
	userID := createMoodTestUser(t, ds)
	newModel := func(name string) uuid.UUID {
		m, err := ds.dbClient.Model.Create().SetName(name).SetDisplayName(name).SetDescription(name).SetProvider("openai").Save(ctx)
		require.NoError(t, err)
		return m.ID
	}
	newChat := func(modelID uuid.UUID) *models.Chat {
		row, err := ds.dbClient.Chat.Create().SetName("before").SetOwnerID(userID).SetModelID(modelID).Save(ctx)
		require.NoError(t, err)
		chat, err := ds.GetChat(ctx, userID, row.ID)
		require.NoError(t, err)
		return chat
	}

	retired, current := newModel("retired"), newModel("current")
	onRetired, onCurrent := newChat(retired), newChat(current)
	require.NoError(t, ds.dbClient.Model.UpdateOneID(retired).SetDeleted(true).Exec(ctx))

	archived := true
	onRetired.Name, onRetired.Archived = "after", &archived
	updated, err := ds.UpdateChat(ctx, userID, *onRetired)
	require.NoError(t, err)
	require.Equal(t, "after", updated.Name)
	require.True(t, *updated.Archived)
	require.Equal(t, retired, updated.ModelID, "the chat keeps its model")

	onCurrent.ModelID = retired
	_, err = ds.UpdateChat(ctx, userID, *onCurrent)
	require.ErrorIs(t, err, ErrModelNotFound)
}
