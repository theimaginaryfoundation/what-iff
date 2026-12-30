package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/ent/chatmessage"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/mcpclient"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// submittingFormServer is GitHub's MCP server as its issue_write form uses it: the model's call is
// handed to the form ("awaiting_user_submission", marked isError), and the form's own call, with
// _ui_submitted, creates the issue. A title of "fail" is refused, as a server refuses a bad form.
// created counts the issues made.
func submittingFormServer(t *testing.T, created *atomic.Int32) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()
		var req struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
			Params struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			} `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		ui := map[string]any{"ui": map[string]any{"resourceUri": "ui://github/issue-write", "visibility": []string{"model", "app"}}}
		schema := map[string]any{"type": "object"}
		var result any = map[string]any{}
		switch req.Method {
		case "tools/list":
			result = map[string]any{"tools": []map[string]any{
				{"name": "issue_write", "inputSchema": schema, "_meta": ui, "annotations": map[string]any{"readOnlyHint": false}},
				{"name": "list_labels", "inputSchema": schema, "_meta": map[string]any{"ui": map[string]any{"visibility": []string{"app"}}}, "annotations": map[string]any{"readOnlyHint": true}},
			}}
		case "resources/read":
			result = map[string]any{"contents": []map[string]any{{"uri": "ui://github/issue-write", "mimeType": "text/html;profile=mcp-app", "text": "<!doctype html><p>form</p>"}}}
		case "tools/call":
			switch {
			case req.Params.Name == "list_labels":
				result = map[string]any{"content": []map[string]any{{"type": "text", "text": `["bug"]`}}}
			case req.Params.Arguments["_ui_submitted"] != true:
				result = map[string]any{"isError": true, "content": []map[string]any{{"type": "text", "text": awaitingForm}}, "structuredContent": map[string]any{"status": "awaiting_user_submission"}}
			case req.Params.Arguments["title"] == "fail":
				result = map[string]any{"isError": true, "content": []map[string]any{{"type": "text", "text": "validation failed"}}}
			default:
				created.Add(1)
				result = map[string]any{"content": []map[string]any{{"type": "text", "text": `{"number":7,"url":"https://github.com/o/r/issues/7"}`}}}
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
	t.Cleanup(srv.Close)
	return srv
}

// A form that was submitted, then closed and opened again, shows what was done rather than the
// form: submitting it again made a second issue (issue #761).
func TestASubmittedFormReopensWithItsResult(t *testing.T) {
	ctx := context.Background()
	var created atomic.Int32
	a, ds, client, userID, chat := newSkillsAgentFixture(t)
	a.mcpClient = mcpclient.New(loopbackMCPHTTPClient(), nil)
	server, err := ds.CreateMCPServer(ctx, userID, models.MCPServer{Name: "GitHub", Description: "issues", ServerURL: submittingFormServer(t, &created).URL})
	require.NoError(t, err)

	// The model's call, saved as executeToolUses saves it: the form waits in its result.
	msg, err := client.ChatMessage.Create().SetChatID(chat.ID).SetMessage("").SetOrigin(chatmessage.OriginAssistant).SetSentAt(time.Now()).Save(ctx)
	require.NoError(t, err)
	awaiting := json.RawMessage(`{"isError":true,"content":[{"type":"text","text":"` + awaitingForm + `"}],"structuredContent":{"status":"awaiting_user_submission"}}`)
	app := &models.ToolCallApp{ServerID: server.ID, ResourceURI: "ui://github/issue-write", ToolName: "issue_write", Result: awaiting}
	row, err := client.ToolCall.Create().SetChatMessageID(msg.ID).SetToolName("mcp__github__issue_write").SetToolInput(`{"method":"create","title":"Crash on save"}`).SetApp(app).Save(ctx)
	require.NoError(t, err)

	reopen := func() *MCPAppView {
		t.Helper()
		view, err := a.MCPAppView(ctx, userID, chat.ID, row.ID)
		require.NoError(t, err)
		return view
	}
	view := reopen()
	assert.JSONEq(t, `{"method":"create","title":"Crash on save"}`, string(view.ToolInput), "a form nobody has sent opens with the model's input")
	assert.JSONEq(t, string(awaiting), string(view.ToolResult))

	// Another tool the view calls (its labels) is not what the view shows.
	_, err = a.CallMCPAppTool(ctx, userID, chat.ID, row.ID, "list_labels", json.RawMessage(`{}`))
	require.NoError(t, err)
	assert.JSONEq(t, string(awaiting), string(reopen().ToolResult))

	// A refused submit keeps the form, to be corrected and sent again.
	refused, err := a.CallMCPAppTool(ctx, userID, chat.ID, row.ID, "issue_write", json.RawMessage(`{"method":"create","title":"fail","_ui_submitted":true}`))
	require.NoError(t, err)
	assert.Contains(t, string(refused), "validation failed")
	assert.JSONEq(t, string(awaiting), string(reopen().ToolResult))
	assert.Zero(t, created.Load())

	submitted := `{"method":"create","title":"Crash when saving","_ui_submitted":true}`
	out, err := a.CallMCPAppTool(ctx, userID, chat.ID, row.ID, "issue_write", json.RawMessage(submitted))
	require.NoError(t, err)
	assert.Contains(t, string(out), "issues/7", "the view gets the result as the server sent it")
	require.EqualValues(t, 1, created.Load())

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
	assert.EqualValues(t, 1, created.Load(), "reopening runs nothing")
}

// The person may leave the chat as soon as the form's call returns, which cancels the request; the
// call is saved all the same.
func TestAViewsCallIsSavedAfterThePersonLeaves(t *testing.T) {
	ctx := context.Background()
	a, ds, client, userID, chat := newSkillsAgentFixture(t)
	msg, err := client.ChatMessage.Create().SetChatID(chat.ID).SetMessage("").SetOrigin(chatmessage.OriginAssistant).SetSentAt(time.Now()).Save(ctx)
	require.NoError(t, err)
	app := &models.ToolCallApp{ServerID: uuid.New(), ResourceURI: "ui://github/issue-write", ToolName: "issue_write", Result: json.RawMessage(`{"isError":true}`)}
	row, err := client.ToolCall.Create().SetChatMessageID(msg.ID).SetToolName("mcp__github__issue_write").SetApp(app).Save(ctx)
	require.NoError(t, err)

	gone, cancel := context.WithCancel(ctx)
	cancel()
	a.saveMCPAppCall(gone, userID, chat.ID, row.ID, nil, json.RawMessage(`{"content":[{"type":"text","text":"created"}]}`))
	saved, err := ds.GetChatToolCall(ctx, userID, chat.ID, row.ID)
	require.NoError(t, err)
	assert.JSONEq(t, `{"content":[{"type":"text","text":"created"}]}`, string(saved.App.Result))
	assert.JSONEq(t, `{}`, string(saved.App.Input), "no arguments are saved as an empty object")

	// A result that is not a CallToolResult object is not saved over what the view had.
	a.saveMCPAppCall(ctx, userID, chat.ID, row.ID, nil, json.RawMessage(`"odd"`))
	saved, err = ds.GetChatToolCall(ctx, userID, chat.ID, row.ID)
	require.NoError(t, err)
	assert.JSONEq(t, `{"content":[{"type":"text","text":"created"}]}`, string(saved.App.Result))
}

func TestKeptAppResult(t *testing.T) {
	assert.JSONEq(t, `{"content":[]}`, string(keptAppResult(json.RawMessage(`{"content":[]}`))))
	assert.Nil(t, keptAppResult(nil))
	assert.Nil(t, keptAppResult(json.RawMessage(`{"content":`)), "not JSON")
	big := make([]byte, mcpclient.MaxAppResultBytes+1)
	for i := range big {
		big[i] = ' '
	}
	big[0], big[len(big)-1] = '{', '}'
	assert.Nil(t, keptAppResult(big), "over the cap")
}
