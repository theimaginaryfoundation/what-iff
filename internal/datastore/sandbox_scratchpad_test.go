package datastore

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	entsandboxscratchpad "github.com/theimaginaryfoundation/what-iff/ent/sandboxscratchpad"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// An account-export import restores a sandboxed chat's own scratchpads, and they go when their
// personality or their chat is deleted (the foreign keys cascade).
func TestSandboxScratchpad_ImportAndCascades(t *testing.T) {
	ds, cleanup := newTestDatastore(t, createGeneratedTestSchema)
	defer cleanup()
	ctx := context.Background()

	userID := uuid.New()
	createTestUser(t, ds, userID)
	personalityID, otherPersonalityID := uuid.New(), uuid.New()
	createTestPersonality(t, ds, personalityID, userID)
	createTestPersonality(t, ds, otherPersonalityID, userID)

	now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	result, err := ds.ImportChats(ctx, userID, []models.ImportConversation{{
		Title:              "relay",
		CreatedAt:          now,
		Source:             models.ChatSourceAnthropic,
		ImportHash:         models.ConversationImportHash(uuid.NewString()),
		Messages:           []models.ChatMessage{{Message: "hi", Origin: models.MessageOriginUser, SentAt: now}},
		PersonalityID:      &personalityID,
		ContextScope:       models.ContextScopeSandbox,
		SandboxScratchpads: map[uuid.UUID]string{personalityID: "sandbox notes", otherPersonalityID: "other notes"},
		AccountExport:      true,
	}}, nil)
	require.NoError(t, err)
	require.Len(t, result.ImportedIDs, 1, "%+v", result.Errors)
	chatID := result.ImportedIDs[0]

	chat, err := ds.GetChat(ctx, userID, chatID)
	require.NoError(t, err)
	require.True(t, chat.IsSandboxed())
	require.Equal(t, "sandbox notes", chat.Scratchpad, "the imported sandbox reads its own scratchpad")

	count := func() int {
		n, err := ds.dbClient.SandboxScratchpad.Query().Where(entsandboxscratchpad.ChatID(chatID)).Count(ctx)
		require.NoError(t, err)
		return n
	}
	require.Equal(t, 2, count())

	require.NoError(t, ds.dbClient.Personality.DeleteOneID(otherPersonalityID).Exec(ctx))
	require.Equal(t, 1, count(), "deleting a personality deletes its sandbox scratchpads")

	require.NoError(t, ds.DeleteChat(ctx, userID, chatID))
	require.Equal(t, 0, count(), "deleting the chat deletes its sandbox scratchpads")
}
