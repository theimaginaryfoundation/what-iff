package agent

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/chatmessage"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/mcpclient"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// savedAppCall stores a tool call with a view, as executeToolUses saves the model's call.
func savedAppCall(t *testing.T, client *ent.Client, chatID uuid.UUID, input string, app *models.ToolCallApp) *ent.ToolCall {
	t.Helper()
	ctx := context.Background()
	msg, err := client.ChatMessage.Create().SetChatID(chatID).SetMessage("").SetOrigin(chatmessage.OriginAssistant).SetSentAt(time.Now()).Save(ctx)
	require.NoError(t, err)
	row, err := client.ToolCall.Create().SetChatMessageID(msg.ID).SetToolName("mcp__github__issue_write").SetToolInput(input).SetApp(app).Save(ctx)
	require.NoError(t, err)
	return row
}

// oversizedAppResult is a result object one byte over what a view may be sent.
func oversizedAppResult() json.RawMessage {
	big := make([]byte, mcpclient.MaxAppResultBytes+1)
	for i := range big {
		big[i] = ' '
	}
	big[0], big[len(big)-1] = '{', '}'
	return big
}

var awaitingResult = json.RawMessage(`{"isError":true,"content":[{"type":"text","text":"` + awaitingForm + `"}],"structuredContent":{"status":"awaiting_user_submission"}}`)

// A form that was submitted, then closed and opened again, shows what was done rather than the
// form: submitting it again made a second issue (issue #761).
func TestASubmittedFormReopensWithItsResult(t *testing.T) {
	ctx := context.Background()
	a, ds, client, userID, chat := newSkillsAgentFixture(t)
	a.mcpClient = mcpclient.New(loopbackMCPHTTPClient(), nil)
	github := formServer(t)
	server, err := ds.CreateMCPServer(ctx, userID, models.MCPServer{Name: "GitHub", Description: "issues", ServerURL: github.URL})
	require.NoError(t, err)
	row := savedAppCall(t, client, chat.ID, `{"method":"create","title":"Crash on save"}`,
		&models.ToolCallApp{ServerID: server.ID, ResourceURI: "ui://github/issue-write", ToolName: "issue_write", Result: awaitingResult})

	reopen := func() *MCPAppView {
		t.Helper()
		view, err := a.MCPAppView(ctx, userID, chat.ID, row.ID)
		require.NoError(t, err)
		return view
	}
	view := reopen()
	assert.JSONEq(t, `{"method":"create","title":"Crash on save"}`, string(view.ToolInput), "a form nobody has sent opens with the model's input")
	assert.JSONEq(t, string(awaitingResult), string(view.ToolResult))

	// Another tool the view calls (its labels) is not what the view shows.
	_, err = a.CallMCPAppTool(ctx, userID, chat.ID, row.ID, "list_labels", json.RawMessage(`{}`))
	require.NoError(t, err)
	assert.JSONEq(t, string(awaitingResult), string(reopen().ToolResult))

	// A refused submit keeps the form, to be corrected and sent again.
	refused, err := a.CallMCPAppTool(ctx, userID, chat.ID, row.ID, "issue_write", json.RawMessage(`{"method":"create","title":"fail","_ui_submitted":true}`))
	require.NoError(t, err)
	assert.Contains(t, string(refused), "validation failed")
	assert.JSONEq(t, string(awaitingResult), string(reopen().ToolResult))
	assert.Zero(t, github.created.Load())

	submitted := `{"method":"create","title":"Crash when saving","_ui_submitted":true}`
	out, err := a.CallMCPAppTool(ctx, userID, chat.ID, row.ID, "issue_write", json.RawMessage(submitted))
	require.NoError(t, err)
	assert.Contains(t, string(out), "issues/7", "the view gets the result as the server sent it")
	require.EqualValues(t, 1, github.created.Load())

	view = reopen()
	assert.JSONEq(t, submitted, string(view.ToolInput), "the view's input matches its result")
	assert.Contains(t, string(view.ToolResult), "issues/7", "the reopened view is sent the issue it made, not the form")
	assert.NotContains(t, string(view.ToolResult), "awaiting_user_submission")

	saved, err := ds.GetChatToolCall(ctx, userID, chat.ID, row.ID)
	require.NoError(t, err)
	assert.JSONEq(t, `{"method":"create","title":"Crash on save"}`, saved.ToolInput, "the model's record of its call is unchanged")

	// The view then tells the model; that keeps the call, and the call is still what it opens with.
	require.NoError(t, a.UpdateMCPAppModelContext(ctx, userID, chat.ID, row.ID, json.RawMessage(`{"content":[{"type":"text","text":"Issue #7 created"}]}`)))
	assert.Contains(t, string(reopen().ToolResult), "issues/7")
	assert.EqualValues(t, 1, github.created.Load(), "reopening runs nothing")

	// The form is done: a later call of its tool runs, and the view still opens with the submit.
	_, err = a.CallMCPAppTool(ctx, userID, chat.ID, row.ID, "issue_write", json.RawMessage(`{"method":"create","title":"Another","_ui_submitted":true}`))
	require.NoError(t, err)
	assert.EqualValues(t, 2, github.created.Load())
	assert.JSONEq(t, submitted, string(reopen().ToolInput))
}

// A view whose model call succeeded and that calls its own tool again, to browse or refresh,
// opens with what the model asked for, not with where the person last went.
func TestAViewThatBrowsesOpensWithTheModelsCall(t *testing.T) {
	ctx := context.Background()
	a, ds, client, userID, chat := newSkillsAgentFixture(t)
	a.mcpClient = mcpclient.New(loopbackMCPHTTPClient(), nil)
	github := formServer(t)
	server, err := ds.CreateMCPServer(ctx, userID, models.MCPServer{Name: "GitHub", Description: "issues", ServerURL: github.URL})
	require.NoError(t, err)
	done := json.RawMessage(`{"content":[{"type":"text","text":"page A"}]}`)
	row := savedAppCall(t, client, chat.ID, `{"title":"page A"}`,
		&models.ToolCallApp{ServerID: server.ID, ResourceURI: "ui://github/issue-write", ToolName: "issue_write", Result: done})

	_, err = a.CallMCPAppTool(ctx, userID, chat.ID, row.ID, "issue_write", json.RawMessage(`{"title":"page B","_ui_submitted":true}`))
	require.NoError(t, err)
	require.EqualValues(t, 1, github.created.Load(), "the call ran")

	view, err := a.MCPAppView(ctx, userID, chat.ID, row.ID)
	require.NoError(t, err)
	assert.JSONEq(t, `{"title":"page A"}`, string(view.ToolInput))
	assert.JSONEq(t, string(done), string(view.ToolResult))
}

// The person may leave the chat as soon as the form's call returns, which cancels the request; the
// call is saved all the same.
func TestAViewsCallIsSavedAfterThePersonLeaves(t *testing.T) {
	ctx := context.Background()
	a, ds, client, userID, chat := newSkillsAgentFixture(t)
	row := savedAppCall(t, client, chat.ID, `{}`,
		&models.ToolCallApp{ServerID: uuid.New(), ResourceURI: "ui://github/issue-write", ToolName: "issue_write", Result: awaitingResult})

	gone, cancel := context.WithCancel(ctx)
	cancel()
	a.saveMCPAppCall(gone, userID, chat.ID, row.ID, awaitingResult, nil, json.RawMessage(`{"content":[{"type":"text","text":"created"}]}`))
	saved, err := ds.GetChatToolCall(ctx, userID, chat.ID, row.ID)
	require.NoError(t, err)
	assert.JSONEq(t, `{"content":[{"type":"text","text":"created"}]}`, string(saved.App.Result))
	assert.JSONEq(t, `{}`, string(saved.App.Input), "no arguments are saved as an empty object")
}

// Two submits sent together (two tabs) both read the form still waiting, so both pass the check
// before either is saved. The first one saved stays, and the view reopens with what it did.
func TestOverlappingSubmitsKeepTheFirst(t *testing.T) {
	ctx := context.Background()
	a, ds, client, userID, chat := newSkillsAgentFixture(t)
	row := savedAppCall(t, client, chat.ID, `{}`,
		&models.ToolCallApp{ServerID: uuid.New(), ResourceURI: "ui://github/issue-write", ToolName: "issue_write", Result: awaitingResult})

	a.saveMCPAppCall(ctx, userID, chat.ID, row.ID, awaitingResult, json.RawMessage(`{"title":"first","_ui_submitted":true}`), json.RawMessage(`{"content":[{"type":"text","text":"created #7"}]}`))
	a.saveMCPAppCall(ctx, userID, chat.ID, row.ID, awaitingResult, json.RawMessage(`{"title":"second","_ui_submitted":true}`), json.RawMessage(`{"content":[{"type":"text","text":"created #8"}]}`))

	saved, err := ds.GetChatToolCall(ctx, userID, chat.ID, row.ID)
	require.NoError(t, err)
	assert.JSONEq(t, `{"title":"first","_ui_submitted":true}`, string(saved.App.Input))
	assert.JSONEq(t, `{"content":[{"type":"text","text":"created #7"}]}`, string(saved.App.Result))
}

// What a view opens with stays one call's input and that call's own result, and only a call that
// finishes a failed one replaces it.
func TestWhichOfAViewsCallsAreSaved(t *testing.T) {
	ctx := context.Background()
	a, ds, client, userID, chat := newSkillsAgentFixture(t)
	row := savedAppCall(t, client, chat.ID, `{}`,
		&models.ToolCallApp{ServerID: uuid.New(), ResourceURI: "ui://github/issue-write", ToolName: "issue_write", Result: awaitingResult})
	args := json.RawMessage(`{"title":"x","_ui_submitted":true}`)
	created := json.RawMessage(`{"content":[{"type":"text","text":"created"}]}`)
	unchanged := func(t *testing.T) {
		t.Helper()
		saved, err := ds.GetChatToolCall(ctx, userID, chat.ID, row.ID)
		require.NoError(t, err)
		assert.Empty(t, saved.App.Input)
		assert.JSONEq(t, string(awaitingResult), string(saved.App.Result))
	}

	for name, result := range map[string]json.RawMessage{
		"refused":       json.RawMessage(`{"isError":true,"content":[{"type":"text","text":"validation failed"}]}`),
		"null":          json.RawMessage(`null`),
		"not an object": json.RawMessage(`"odd"`),
		"not JSON":      json.RawMessage(`{"content":`),
		"too large":     oversizedAppResult(),
	} {
		t.Run("result "+name, func(t *testing.T) {
			a.saveMCPAppCall(ctx, userID, chat.ID, row.ID, awaitingResult, args, result)
			unchanged(t)
		})
	}

	for name, stored := range map[string]json.RawMessage{
		"succeeded":        json.RawMessage(`{"content":[{"type":"text","text":"page A"}]}`),
		"was not kept":     nil,
		"is not an object": json.RawMessage(`null`),
	} {
		t.Run("the saved call "+name, func(t *testing.T) {
			a.saveMCPAppCall(ctx, userID, chat.ID, row.ID, stored, args, created)
			unchanged(t)
		})
	}
}

func TestAppCallFailed(t *testing.T) {
	for raw, want := range map[string][2]bool{
		`{"isError":true}`:  {true, true},
		`{"isError":false}`: {false, true},
		`{"content":[]}`:    {false, true},
		`{}`:                {false, true},
		`null`:              {false, false},
		`"odd"`:             {false, false},
		`[]`:                {false, false},
		``:                  {false, false},
	} {
		failed, ok := appCallFailed(json.RawMessage(raw))
		assert.Equal(t, want, [2]bool{failed, ok}, raw)
	}
}

func TestKeptAppResult(t *testing.T) {
	assert.JSONEq(t, `{"content":[]}`, string(keptAppResult(json.RawMessage(`{"content":[]}`))))
	assert.Nil(t, keptAppResult(nil))
	assert.Nil(t, keptAppResult(json.RawMessage(`{"content":`)), "not JSON")
	assert.Nil(t, keptAppResult(oversizedAppResult()), "over the cap")
}
