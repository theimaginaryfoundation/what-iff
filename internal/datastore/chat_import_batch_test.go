package datastore

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/ent"
	entchat "github.com/theimaginaryfoundation/what-iff/ent/chat"
	"github.com/theimaginaryfoundation/what-iff/ent/chatmessage"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// A database caps the parameters of one statement (32,766 on SQLite, 65,535 on Postgres), so a
// very long conversation only imports if its messages are inserted in batches.
func TestImportChats_ImportsAVeryLongConversationInOrder(t *testing.T) {
	ds, cleanup := newTestDatastore(t, createGeneratedTestSchema)
	defer cleanup()
	ctx := context.Background()
	userID := uuid.New()
	createTestUser(t, ds, userID)

	const count = 8*importMessageBatchSize + 1
	now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	messages := make([]models.ChatMessage, count)
	for i := range messages {
		// Equal source times: the order must come from the archive, across batch edges too.
		messages[i] = models.ChatMessage{Message: fmt.Sprintf("message %d", i), Origin: models.MessageOriginUser, SentAt: now}
	}

	result, err := ds.ImportChats(ctx, userID, []models.ImportConversation{{
		Title: "long", CreatedAt: now, Source: models.ChatSourceOpenAI,
		ImportHash: models.ConversationImportHash("long"), Messages: messages,
	}}, nil)
	require.NoError(t, err)
	require.Empty(t, result.Errors)
	require.Equal(t, 1, result.Imported)

	rows, err := ds.dbClient.ChatMessage.Query().
		Where(chatmessage.HasChatWith(entchat.ID(result.ImportedIDs[0]))).
		Order(ent.Asc(chatmessage.FieldSentAt), ent.Asc(chatmessage.FieldID)).
		All(ctx)
	require.NoError(t, err)
	require.Len(t, rows, count)
	for i, row := range rows {
		require.Equal(t, fmt.Sprintf("message %d", i), row.Message)
	}
}
