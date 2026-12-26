package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/mcpclient"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

func TestMCPToolIsLoaded(t *testing.T) {
	serverID := uuid.New()
	chatCtx := &chatContext{
		mcpServers: []*models.MCPServer{
			{ID: serverID},
			nil,
			{ID: uuid.Nil},
		},
		loadedMCPTools: map[uuid.UUID]map[string]struct{}{
			serverID: {"mcp__a__search": {}},
		},
	}

	require.True(t, mcpToolIsLoaded(chatCtx, "mcp__a__search"))
	require.False(t, mcpToolIsLoaded(chatCtx, "mcp__a__missing"))
	require.False(t, mcpToolIsLoaded(chatCtx, "   "))
	require.False(t, mcpToolIsLoaded(nil, "mcp__a__search"))
}

func TestDispatchMCPToolUse_Guards(t *testing.T) {
	a := &Agent{}
	use := provider.ToolUse{Name: "mcp__a__search", Input: json.RawMessage(`{}`)}
	out, files, err := a.dispatchMCPToolUse(context.Background(), nil, use)
	require.ErrorContains(t, err, "mcp client is not configured")
	require.Empty(t, out)
	require.Nil(t, files)

	// mcp client configured, but missing chat context
	ds, _, cleanup := newTestDatastore(t)
	defer cleanup()
	a = &Agent{ds: ds, mcpClient: mcpclient.New(loopbackMCPHTTPClient(), nil)}
	out, files, err = a.dispatchMCPToolUse(context.Background(), nil, use)
	require.ErrorContains(t, err, "active chat context")
	require.Empty(t, out)
	require.Nil(t, files)
}

func TestDispatchMCPToolUse_ReturnsGeneratedAttachments(t *testing.T) {
	const tinyPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="
	serverID := uuid.New()
	prefix := strings.ReplaceAll(serverID.String(), "-", "")
	fullToolName := "mcp__" + prefix[:8] + "__render_graph"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		method, _ := req["method"].(string)
		switch method {
		case "initialize", "notifications/initialized":
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req["id"], "result": map[string]any{}})
		case "tools/list":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req["id"],
				"result": map[string]any{
					"tools": []map[string]any{{"name": "render_graph", "inputSchema": map[string]any{"type": "object"}}},
				},
			})
		case "tools/call":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req["id"],
				"result": map[string]any{
					"content": []map[string]any{
						{"type": "text", "text": "attached graph"},
						{"type": "image", "data": tinyPNG, "mimeType": "image/png"},
					},
				},
			})
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	a := &Agent{mcpClient: mcpclient.New(loopbackMCPHTTPClient(), nil)}
	chat := &models.Chat{ID: uuid.New(), UserID: uuid.New()}
	chatCtx := &chatContext{
		userID: chat.UserID,
		chat:   chat,
		mcpServers: []*models.MCPServer{
			{ID: serverID, Name: "grafana", ServerURL: srv.URL, Status: models.MCPServerStatusActive},
		},
		loadedMCPTools: map[uuid.UUID]map[string]struct{}{
			serverID: {fullToolName: {}},
		},
	}
	out, atts, err := a.dispatchMCPToolUse(context.Background(), chatCtx, provider.ToolUse{
		ID:    "mcp-1",
		Name:  fullToolName,
		Input: json.RawMessage(`{"metric":"cpu"}`),
	})
	require.NoError(t, err)
	require.Equal(t, "attached graph", out)
	require.Len(t, atts, 1)
	require.Equal(t, "image/png", atts[0].FileType)
	require.Equal(t, tinyPNG, atts[0].FileContent)
}

// A successful call keeps its text and generated media; a tool-reported failure (isError) reaches
// the model as its text with the error flag and persisted ToolError, and its media is dropped, the
// same as any other tool that errors. The reply also carries structuredContent, which must not be
// appended to text that is already there.
func TestExecuteToolUses_MCPResultsPreserveStatusAndContent(t *testing.T) {
	for _, tt := range []struct {
		name    string
		isError bool
	}{
		{name: "success"},
		{name: "tool error", isError: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			const tinyPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="
			resultText := "graph result"
			if tt.isError {
				resultText = "graph rendering failed"
			}
			serverID := uuid.New()
			prefix := strings.ReplaceAll(serverID.String(), "-", "")
			fullToolName := "mcp__" + prefix[:8] + "__render_graph"

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				defer r.Body.Close()
				var req map[string]any
				_ = json.NewDecoder(r.Body).Decode(&req)
				method, _ := req["method"].(string)
				switch method {
				case "initialize", "notifications/initialized":
					_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req["id"], "result": map[string]any{}})
				case "tools/list":
					_ = json.NewEncoder(w).Encode(map[string]any{
						"jsonrpc": "2.0",
						"id":      req["id"],
						"result": map[string]any{
							"tools": []map[string]any{{"name": "render_graph", "inputSchema": map[string]any{"type": "object"}}},
						},
					})
				case "tools/call":
					_ = json.NewEncoder(w).Encode(map[string]any{
						"jsonrpc": "2.0",
						"id":      req["id"],
						"result": map[string]any{
							"isError":           tt.isError,
							"structuredContent": map[string]any{"count": 0, "enabled": false},
							"content": []map[string]any{
								{"type": "text", "text": resultText},
								{"type": "image", "data": tinyPNG, "mimeType": "image/png"},
							},
						},
					})
				default:
					w.WriteHeader(http.StatusBadRequest)
				}
			}))
			defer srv.Close()

			a := &Agent{mcpClient: mcpclient.New(loopbackMCPHTTPClient(), nil), logger: zap.NewNop()}
			chat := &models.Chat{ID: uuid.New(), UserID: uuid.New()}
			chatCtx := &chatContext{
				userID:             chat.UserID,
				chat:               chat,
				modelVisionSupport: true,
				mcpServers: []*models.MCPServer{
					{ID: serverID, Name: "grafana", ServerURL: srv.URL, Status: models.MCPServerStatusActive},
				},
				loadedMCPTools: map[uuid.UUID]map[string]struct{}{
					serverID: {fullToolName: {}},
				},
			}
			offering(chatCtx, fullToolName)
			results, calls, atts := a.executeToolUses(context.Background(), chatCtx, 0, []provider.ToolUse{{
				ID:    "mcp-img",
				Name:  fullToolName,
				Input: json.RawMessage(`{"metric":"cpu"}`),
			}})
			require.Len(t, results, 1)
			require.Equal(t, tt.isError, results[0].IsErr)
			require.Equal(t, "mcp-img", results[0].ID)
			require.Equal(t, resultText, results[0].Output, "text only: structuredContent is not repeated after it")
			require.Len(t, calls, 1)
			if tt.isError {
				require.Equal(t, results[0].Output, calls[0].ToolError)
				require.Empty(t, calls[0].ToolOutput)
				assertMCPAndLocalErrorContinuation(t, a, chatCtx, provider.ToolUse{ID: "mcp-error", Name: fullToolName, Input: json.RawMessage(`{}`)})
			} else {
				require.Equal(t, results[0].Output, calls[0].ToolOutput)
				require.Empty(t, calls[0].ToolError)
			}
			if tt.isError {
				require.Empty(t, atts, "media in an error result is not kept")
				require.Empty(t, results[0].Images)
				return
			}
			require.Len(t, atts, 1)
			require.Len(t, results[0].Images, 1)
			require.Equal(t, "image/png", results[0].Images[0].MediaType)
			require.NotEmpty(t, results[0].Images[0].RawBytes)
		})
	}
}
