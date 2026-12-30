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

// A view's own call replaces the input and result it opens with, and neither it nor a model-context
// update undoes the other (issue #761).
func TestSetToolCallAppCall(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createMCPServerTestUser(t, ds)
	chatID := createMCPServerTestChat(t, ds, userID, createMCPServerTestModel(t, ds))
	otherChatID := createMCPServerTestChat(t, ds, userID, createMCPServerTestModel(t, ds))
	msg, err := ds.dbClient.ChatMessage.Create().SetChatID(chatID).SetMessage("m").SetOrigin(chatmessage.OriginAssistant).SetSentAt(time.Now()).Save(ctx)
	require.NoError(t, err)
	app := &models.ToolCallApp{ServerID: uuid.New(), ResourceURI: "ui://github/issue-write", ToolName: "issue_write", Result: json.RawMessage(`{"isError":true,"structuredContent":{"status":"awaiting_user_submission"}}`)}
	withApp, err := ds.dbClient.ToolCall.Create().SetChatMessageID(msg.ID).SetToolName("mcp__gh__issue_write").SetToolInput(`{"title":"model's"}`).SetApp(app).Save(ctx)
	require.NoError(t, err)
	plain, err := ds.dbClient.ToolCall.Create().SetChatMessageID(msg.ID).SetToolName("recall").Save(ctx)
	require.NoError(t, err)

	require.NoError(t, ds.SetToolCallAppModelContext(ctx, userID, chatID, withApp.ID, json.RawMessage(`{"structuredContent":{"seen":"form"}}`)))
	require.NoError(t, ds.SetToolCallAppCall(ctx, userID, chatID, withApp.ID, json.RawMessage(`{"title":"sent","_ui_submitted":true}`), json.RawMessage(`{"content":[{"type":"text","text":"created #7"}]}`)))
	got, err := ds.GetChatToolCall(ctx, userID, chatID, withApp.ID)
	require.NoError(t, err)
	assert.JSONEq(t, `{"title":"sent","_ui_submitted":true}`, string(got.App.Input))
	assert.JSONEq(t, `{"content":[{"type":"text","text":"created #7"}]}`, string(got.App.Result))
	assert.JSONEq(t, `{"structuredContent":{"seen":"form"}}`, string(got.App.ModelContext), "the call keeps the model context")
	assert.Equal(t, "ui://github/issue-write", got.App.ResourceURI, "the rest of the App is kept")
	assert.Equal(t, `{"title":"model's"}`, got.ToolInput, "the model's own input does not change")

	require.NoError(t, ds.SetToolCallAppModelContext(ctx, userID, chatID, withApp.ID, json.RawMessage(`{"structuredContent":{"seen":"created"}}`)))
	got, err = ds.GetChatToolCall(ctx, userID, chatID, withApp.ID)
	require.NoError(t, err)
	assert.JSONEq(t, `{"content":[{"type":"text","text":"created #7"}]}`, string(got.App.Result), "a later model context keeps the call")
	assert.JSONEq(t, `{"title":"sent","_ui_submitted":true}`, string(got.App.Input))

	// A second submit that passed the agent's check alongside the first does not replace it.
	require.NoError(t, ds.SetToolCallAppCall(ctx, userID, chatID, withApp.ID, json.RawMessage(`{"title":"again","_ui_submitted":true}`), json.RawMessage(`{"content":[{"type":"text","text":"created #8"}]}`)))
	got, err = ds.GetChatToolCall(ctx, userID, chatID, withApp.ID)
	require.NoError(t, err)
	assert.JSONEq(t, `{"title":"sent","_ui_submitted":true}`, string(got.App.Input))
	assert.JSONEq(t, `{"content":[{"type":"text","text":"created #7"}]}`, string(got.App.Result))
	assert.JSONEq(t, `{"structuredContent":{"seen":"created"}}`, string(got.App.ModelContext))

	assert.ErrorIs(t, ds.SetToolCallAppCall(ctx, userID, chatID, plain.ID, json.RawMessage(`{}`), json.RawMessage(`{}`)), ErrToolCallNotFound, "no App")
	assert.ErrorIs(t, ds.SetToolCallAppCall(ctx, uuid.New(), chatID, withApp.ID, json.RawMessage(`{}`), json.RawMessage(`{}`)), ErrToolCallNotFound, "another account")
	assert.ErrorIs(t, ds.SetToolCallAppCall(ctx, userID, otherChatID, withApp.ID, json.RawMessage(`{}`), json.RawMessage(`{}`)), ErrToolCallNotFound, "another chat")
	assert.ErrorIs(t, ds.SetToolCallAppCall(ctx, userID, chatID, uuid.New(), json.RawMessage(`{}`), json.RawMessage(`{}`)), ErrToolCallNotFound, "no such tool call")
}
