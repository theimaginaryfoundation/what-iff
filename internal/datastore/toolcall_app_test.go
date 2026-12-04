package datastore

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/ent/chatmessage"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

func TestSetToolCallAppModelContext(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createMCPServerTestUser(t, ds)
	chatID := createMCPServerTestChat(t, ds, userID, createMCPServerTestModel(t, ds))
	msg, err := ds.dbClient.ChatMessage.Create().SetChatID(chatID).SetMessage("m").SetOrigin(chatmessage.OriginAssistant).SetSentAt(time.Now()).Save(ctx)
	require.NoError(t, err)
	app := &models.ToolCallApp{ServerID: uuid.New(), ResourceURI: "ui://w/forecast", ToolName: "forecast", Result: json.RawMessage(`{"content":[]}`)}
	withApp, err := ds.dbClient.ToolCall.Create().SetChatMessageID(msg.ID).SetToolName("mcp__w__forecast").SetApp(app).Save(ctx)
	require.NoError(t, err)
	plain, err := ds.dbClient.ToolCall.Create().SetChatMessageID(msg.ID).SetToolName("recall").Save(ctx)
	require.NoError(t, err)

	require.NoError(t, ds.SetToolCallAppModelContext(ctx, userID, chatID, withApp.ID, json.RawMessage(`{"structuredContent":{"day":"mon"}}`)))
	require.NoError(t, ds.SetToolCallAppModelContext(ctx, userID, chatID, withApp.ID, json.RawMessage(`{"structuredContent":{"day":"tue"}}`)))
	got, err := ds.GetChatToolCall(ctx, userID, chatID, withApp.ID)
	require.NoError(t, err)
	assert.JSONEq(t, `{"structuredContent":{"day":"tue"}}`, string(got.App.ModelContext), "the latest update replaces the last")
	assert.Equal(t, "ui://w/forecast", got.App.ResourceURI, "the rest of the App is kept")
	assert.JSONEq(t, `{"content":[]}`, string(got.App.Result))

	require.NoError(t, ds.SetToolCallAppModelContext(ctx, userID, chatID, withApp.ID, nil))
	got, err = ds.GetChatToolCall(ctx, userID, chatID, withApp.ID)
	require.NoError(t, err)
	assert.Empty(t, got.App.ModelContext, "nil clears")

	assert.ErrorIs(t, ds.SetToolCallAppModelContext(ctx, userID, chatID, plain.ID, json.RawMessage(`{}`)), ErrToolCallNotFound, "no App")
	assert.ErrorIs(t, ds.SetToolCallAppModelContext(ctx, uuid.New(), chatID, withApp.ID, json.RawMessage(`{}`)), ErrToolCallNotFound, "another account")
}
