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

func TestDBText(t *testing.T) {
	t.Parallel()
	require.Equal(t, "plain, 日本語 🙂", dbText("plain, 日本語 🙂"))
	require.Equal(t, "ab", dbText("a\x00b"))
	require.Equal(t, "日\uFFFD", dbText("日本"[:5]), "a character cut in half")
}

func TestDBJSON(t *testing.T) {
	t.Parallel()
	tests := []struct{ name, in, want string }{
		{"nothing to clean is left as written", `{ "n": 12345678901234567890, "s": "a" }`, `{ "n": 12345678901234567890, "s": "a" }`},
		{"NUL escape", `{"content":[{"text":"a\u0000b"}],"k\u0000":1}`, `{"content":[{"text":"ab"}],"k":1}`},
		{"escaped backslash before u0000 is text", `{"s":"\\u0000"}`, `{"s":"\\u0000"}`},
		{"half a surrogate pair", `{"s":"x\ud83d"}`, `{"s":"x` + "\uFFFD" + `"}`},
		{"a whole pair is kept", `{"s":"\ud83d\ude42"}`, `{"s":"🙂"}`},
		{"invalid UTF-8", "{\"s\":\"a\xff\"}", `{"s":"a` + "\uFFFD" + `"}`},
		{"large numbers survive cleaning", `{"n":12345678901234567890,"s":"\u0000"}`, `{"n":12345678901234567890,"s":""}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tt.want, string(dbJSON(json.RawMessage(tt.in))))
		})
	}
	require.Nil(t, dbJSON(json.RawMessage(`{"s":"\u0000`)), "not JSON")
	require.Nil(t, dbJSON(nil))
}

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
		App: &models.ToolCallApp{ToolName: "show", Result: json.RawMessage(`{"content":["a\u0000"]}`)},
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
