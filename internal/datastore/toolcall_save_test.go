package datastore

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// What a tool returned is cleaned on its way to the database, and the calls keep their order.
func TestCreateChatMessage_ToolCallsAreCleanedAndOrdered(t *testing.T) {
	ds, cleanup := newTestDatastore(t, createGeneratedTestSchema)
	defer cleanup()
	ctx := context.Background()
	userID := createMoodTestUser(t, ds)
	chat, err := ds.dbClient.Chat.Create().SetName("c").SetOwnerID(userID).Save(ctx)
	require.NoError(t, err)

	calls := []*models.ToolCall{{
		ToolName: "fetch", ToolInput: "{\"a\":\"\x00\"}", ToolOutput: "page\x00text", ToolError: "日本"[:5],
		App: &models.ToolCallApp{ToolName: "show", ResourceURI: "ui://a\x00/b", Result: json.RawMessage(`{"content":["a\u0000"]}`)},
	}}
	for _, name := range []string{"b", "c", "d", "e", "f"} {
		calls = append(calls, &models.ToolCall{ToolName: name})
	}
	msg, err := ds.CreateChatMessage(ctx, userID, models.ChatMessage{ChatID: chat.ID, Message: "done", Origin: models.MessageOriginAssistant, ToolCalls: calls})
	require.NoError(t, err)
	require.Len(t, msg.ToolCalls, len(calls))

	slices.SortFunc(msg.ToolCalls, func(a, b *models.ToolCall) int { return a.CreatedAt.Compare(b.CreatedAt) })
	first := msg.ToolCalls[0]
	require.Equal(t, `{"a":""}`, first.ToolInput)
	require.Equal(t, "pagetext", first.ToolOutput)
	require.Equal(t, "日\uFFFD", first.ToolError)
	require.JSONEq(t, `{"content":["a"]}`, string(first.App.Result))
	require.Equal(t, "ui://a/b", first.App.ResourceURI)
	for i := 1; i < len(calls); i++ {
		require.Equal(t, calls[i].ToolName, msg.ToolCalls[i].ToolName)
		require.GreaterOrEqual(t, msg.ToolCalls[i].CreatedAt.Sub(msg.ToolCalls[i-1].CreatedAt).Microseconds(), int64(1), "distinct at the database's precision")
	}
}

// Tool calls that cannot be saved do not cost the reply: it is saved once, without them.
func TestCreateChatMessage_KeepsTheReplyWhenItsToolCallsCannotBeSaved(t *testing.T) {
	ds, cleanup := newTestDatastore(t, createGeneratedTestSchema)
	defer cleanup()
	ctx := context.Background()
	userID := createMoodTestUser(t, ds)
	chat, err := ds.dbClient.Chat.Create().SetName("c").SetOwnerID(userID).Save(ctx)
	require.NoError(t, err)

	same := uuid.New()
	msg, err := ds.CreateChatMessage(ctx, userID, models.ChatMessage{ChatID: chat.ID, Message: "the answer", Origin: models.MessageOriginAssistant,
		ToolCalls: []*models.ToolCall{{ID: same, ToolName: "a"}, {ID: same, ToolName: "b"}}})
	require.NoError(t, err)
	require.Equal(t, "the answer", msg.Message)
	require.Empty(t, msg.ToolCalls)
	require.Equal(t, 1, ds.dbClient.ChatMessage.Query().CountX(ctx))
}
