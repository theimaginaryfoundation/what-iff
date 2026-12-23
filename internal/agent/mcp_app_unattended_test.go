package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/mcpclient"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// weatherServer has a read-only tool with a view, and a write its view may also call.
func weatherServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		ui := map[string]any{"ui": map[string]any{"resourceUri": "ui://weather/view"}}
		schema := map[string]any{"type": "object"}
		var result any = map[string]any{}
		switch req["method"] {
		case "tools/list":
			result = map[string]any{"tools": []map[string]any{
				{"name": "show_weather", "inputSchema": schema, "_meta": ui, "annotations": map[string]any{"readOnlyHint": true}},
				{"name": "save_place", "inputSchema": schema, "_meta": ui},
			}}
		case "tools/call":
			result = map[string]any{
				"content":           []map[string]any{{"type": "text", "text": "Show Weather for Denver"}},
				"structuredContent": map[string]any{"temperature": 55},
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req["id"], "result": result})
	}))
	t.Cleanup(srv.Close)
	return srv
}

// A job's or relay's reply keeps a view that only shows something. It loads by itself when the
// thread is opened, so it may read but not write; one from a turn someone watched may do both.
func TestAViewSavedUnattendedMayOnlyRead(t *testing.T) {
	srv := weatherServer(t)
	a := &Agent{mcpClient: mcpclient.New(loopbackMCPHTTPClient(), nil)}
	server := &models.MCPServer{ID: uuid.New(), Name: "weather", ServerURL: srv.URL}
	ctx := context.Background()

	_, call := callMCPTool(t, srv.URL, "show_weather", false)
	require.NotNil(t, call.App)
	assert.True(t, call.App.Unattended)
	assert.False(t, openedMCPApp([]*models.ToolCall{call}), "no form waits in it, so a reply that says nothing still fails the turn")
	assert.Contains(t, call.ToolOutput, `"temperature":55`, "the model can read what the view shows")
	_, err := a.callToolForApp(ctx, server, call.App, "show_weather", nil)
	require.NoError(t, err)
	_, err = a.callToolForApp(ctx, server, call.App, "save_place", nil)
	assert.ErrorIs(t, err, mcpclient.ErrAppReadOnly)

	_, call = callMCPTool(t, srv.URL, "show_weather", true)
	require.NotNil(t, call.App)
	assert.False(t, call.App.Unattended)
	_, err = a.callToolForApp(ctx, server, call.App, "save_place", nil)
	assert.NoError(t, err)
}

func TestSavedViewsStopWhenTheOwnerTurnsThemOff(t *testing.T) {
	assert.NoError(t, appViewsAllowed(&models.MCPServer{}))
	assert.ErrorIs(t, appViewsAllowed(&models.MCPServer{ViewsDisabled: true}), ErrMCPAppViewsOff)
}
