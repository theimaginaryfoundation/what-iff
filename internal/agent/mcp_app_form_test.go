package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/mcpclient"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

const awaitingForm = "An interactive form has been shown to the user. STOP. Wait silently for the user to review and click Submit."

// formServer answers every call as GitHub's MCP server does when it hands a write to its form: a
// result marked isError, so the model stops, from tools whose _meta.ui names the form. get_issue is
// a read that fails for real.
func formServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		ui := map[string]any{"ui": map[string]any{"resourceUri": "ui://github/issue-write"}}
		schema := map[string]any{"type": "object"}
		var result any = map[string]any{}
		switch req["method"] {
		case "tools/list":
			result = map[string]any{"tools": []map[string]any{
				{"name": "issue_write", "inputSchema": schema, "_meta": ui, "annotations": map[string]any{"readOnlyHint": false}},
				{"name": "get_issue", "inputSchema": schema, "_meta": ui, "annotations": map[string]any{"readOnlyHint": true}},
			}}
		case "tools/call":
			result = map[string]any{
				"isError":           true,
				"content":           []map[string]any{{"type": "text", "text": awaitingForm}},
				"structuredContent": map[string]any{"status": "awaiting_user_submission"},
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req["id"], "result": result})
	}))
	t.Cleanup(srv.Close)
	return srv
}

// callMCPTool runs one MCP tool call through the agent loop's executor, in a web chat turn when
// attended and as a job or relay would otherwise.
func callMCPTool(t *testing.T, srvURL, tool string, attended bool) (provider.ToolResult, *models.ToolCall) {
	t.Helper()
	serverID := uuid.New()
	full := "mcp__" + strings.ReplaceAll(serverID.String(), "-", "")[:8] + "__" + tool
	a := &Agent{mcpClient: mcpclient.New(loopbackMCPHTTPClient(), nil), logger: zap.NewNop()}
	chat := &models.Chat{ID: uuid.New(), UserID: uuid.New()}
	chatCtx := &chatContext{
		userID:         chat.UserID,
		chat:           chat,
		mcpServers:     []*models.MCPServer{{ID: serverID, Name: "GitHub", ServerURL: srvURL, Status: models.MCPServerStatusActive}},
		loadedMCPTools: map[uuid.UUID]map[string]struct{}{serverID: {full: {}}},
	}
	if attended {
		chatCtx.promptJob = &models.Job{ID: uuid.New()}
	}
	offering(chatCtx, full)
	results, calls, _ := a.executeToolUses(context.Background(), chatCtx, 0, []provider.ToolUse{{ID: "call-1", Name: full, Input: json.RawMessage(`{}`)}})
	require.Len(t, results, 1)
	require.Len(t, calls, 1)
	return results[0], calls[0]
}

// The model must still see an error, so it stops; the person must still get the form.
func TestAFormMarkedAsAnErrorIsKeptForThePerson(t *testing.T) {
	srv := formServer(t)

	res, call := callMCPTool(t, srv.URL, "issue_write", true)
	assert.True(t, res.IsErr, "the model is told to stop")
	assert.Equal(t, awaitingForm, call.ToolError)
	require.NotNil(t, call.App, "the form is saved for the chat to show")
	assert.Equal(t, "ui://github/issue-write", call.App.ResourceURI)
	assert.Equal(t, "issue_write", call.App.ToolName)
	assert.Contains(t, string(call.App.Result), "awaiting_user_submission", "the form gets the server's own result")
	assert.True(t, openedMCPApp([]*models.ToolCall{call}), "so a reply that says nothing is still a reply")
}

func TestAFailedReadShowsNoView(t *testing.T) {
	_, call := callMCPTool(t, formServer(t).URL, "get_issue", true)
	assert.NotEmpty(t, call.ToolError)
	assert.Nil(t, call.App)
	assert.False(t, openedMCPApp([]*models.ToolCall{call, nil}))
}

// Nobody can submit a form on a job's or relay's turn, so none is kept and the model is told so.
func TestAFormIsNotKeptWhenNobodyIsWatching(t *testing.T) {
	_, call := callMCPTool(t, formServer(t).URL, "issue_write", false)
	assert.Nil(t, call.App)
	assert.Contains(t, call.ToolError, mcpclient.ViewNotShownNote)
}

// A reply that was only a form stays in the history, so the next turn knows it was shown and what
// the person did in it. One with neither text nor a view stays out.
func TestTheNextTurnKnowsWhatHappenedInASilentForm(t *testing.T) {
	_, form := callMCPTool(t, formServer(t).URL, "issue_write", true)
	form.App.ModelContext = json.RawMessage(`{"content":[{"type":"text","text":"Created issue 42"}]}`)
	chat := &models.Chat{ID: uuid.New(), UserID: uuid.New()}

	nextTurn := func(call *models.ToolCall) string {
		b := testMessageContextBuilder(t)
		b.recentMessagesOverride = func(context.Context, uuid.UUID, uuid.UUID, int, models.ChatMessageFilters) []*models.ChatMessage {
			return []*models.ChatMessage{ // newest first, as the datastore lists them
				{ID: uuid.New(), Origin: models.MessageOriginAssistant, ToolCalls: []*models.ToolCall{call}},
				{ID: uuid.New(), Origin: models.MessageOriginUser, Message: "file an issue"},
			}
		}
		mc, _, _, err := b.buildHistoryContext(context.Background(), chat.UserID, chat, contextBudget{HistoryPageSize: 20}, nil, false, false, "", "")
		require.NoError(t, err)
		var all []string
		for _, s := range mc.Segments {
			if s.Kind == provider.SegmentKindHistoryTurn {
				assert.NotEmpty(t, strings.TrimSpace(s.Content), "an empty reply is never replayed as a turn")
			}
			all = append(all, s.Content)
		}
		return strings.Join(all, "\n")
	}

	got := nextTurn(form)
	assert.Contains(t, got, "Created issue 42")
	assert.Contains(t, got, historyToolCallsNotePrefix, "and that the tool was called")

	form.App = nil
	assert.NotContains(t, nextTurn(form), historyToolCallsNotePrefix)
}
