package mcpclient

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/modeltypes"
)

// settingsServer is an MCP server that records each request's method, its X-Api-Key header
// and what initialize claimed, and lists three tools with different annotations.
type settingsServer struct {
	mu       sync.Mutex
	keys     map[string]string
	initCaps map[string]any
}

func newSettingsServer(t *testing.T) (*settingsServer, *httptest.Server) {
	t.Helper()
	s := &settingsServer{keys: map[string]string{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			ID     any            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		_ = json.Unmarshal(body, &req)
		s.mu.Lock()
		s.keys[req.Method] = r.Header.Get("X-Api-Key")
		if req.Method == "initialize" {
			s.initCaps, _ = req.Params["capabilities"].(map[string]any)
		}
		s.mu.Unlock()
		if req.ID == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		var result any
		switch req.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": ProtocolVersion, "capabilities": map[string]any{}}
		case "tools/list":
			result = map[string]any{"tools": []any{
				map[string]any{"name": "read", "inputSchema": map[string]any{"type": "object"}, "annotations": map[string]any{"readOnlyHint": true}},
				map[string]any{"name": "tag", "inputSchema": map[string]any{"type": "object"}, "annotations": map[string]any{"destructiveHint": false}},
				map[string]any{"name": "wipe", "inputSchema": map[string]any{"type": "object"}},
			}}
		case "tools/call":
			result = map[string]any{"content": []any{map[string]any{"type": "text", "text": "ok"}}}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
	t.Cleanup(srv.Close)
	return s, srv
}

func TestCustomHeaders_SentOnEveryRequest(t *testing.T) {
	s, srv := newSettingsServer(t)
	c := New(loopbackHTTPClient(), nil)
	server := &models.MCPServer{ID: uuid.New(), Name: "keyed", ServerURL: srv.URL, AuthMode: models.MCPServerAuthModeHeader,
		CustomHeaders: []modeltypes.MCPCustomHeader{{Name: "X-Api-Key", Value: "key-123"}}}
	servers := []*models.MCPServer{server}
	sessions := make(SessionState)

	res, err := c.DiscoverToolsWithSessionState(context.Background(), servers, sessions)
	require.NoError(t, err)
	_, err = c.CallToolByFullNameWithSessionStateDetailed(context.Background(), servers, res.Tools[0].FullName, json.RawMessage(`{}`), sessions)
	require.NoError(t, err)

	s.mu.Lock()
	defer s.mu.Unlock()
	for _, method := range []string{"initialize", "notifications/initialized", "tools/list", "tools/call"} {
		assert.Equal(t, "key-123", s.keys[method], method)
	}
}

func TestViewsDisabled_NotClaimedOnAnAttendedTurn(t *testing.T) {
	s, srv := newSettingsServer(t)
	c := New(loopbackHTTPClient(), nil)
	server := &models.MCPServer{ID: uuid.New(), Name: "plain", ServerURL: srv.URL, AuthMode: models.MCPServerAuthModeHeader, ViewsDisabled: true}
	sessions := make(SessionState)
	sessions.SetClientFeatures(AttendedFeatures)

	_, err := c.DiscoverToolsWithSessionState(context.Background(), []*models.MCPServer{server}, sessions)
	require.NoError(t, err)

	s.mu.Lock()
	defer s.mu.Unlock()
	assert.Contains(t, s.initCaps, "elicitation", "elicitation is still claimed")
	assert.NotContains(t, s.initCaps, "extensions", "the MCP Apps extension is not")
	assert.NotEqual(t, discoveryCacheKey(&models.MCPServer{ID: server.ID}, sessions), discoveryCacheKey(server, sessions),
		"discovery with and without views is cached apart")
}

func TestDiscovery_KeepsAnnotations(t *testing.T) {
	_, srv := newSettingsServer(t)
	c := New(loopbackHTTPClient(), nil)
	server := &models.MCPServer{ID: uuid.New(), Name: "annotated", ServerURL: srv.URL, AuthMode: models.MCPServerAuthModeHeader}

	for pass := 0; pass < 2; pass++ { // the second pass is served from the cache
		res, err := c.DiscoverToolsWithSessionState(context.Background(), []*models.MCPServer{server}, make(SessionState))
		require.NoError(t, err)
		got := map[string][2]bool{}
		for _, tool := range res.Tools {
			got[tool.Name] = [2]bool{tool.ReadOnly, tool.NonDestructive}
		}
		assert.Equal(t, map[string][2]bool{"read": {true, false}, "tag": {false, true}, "wipe": {false, false}}, got)
	}
}

func TestDiscoveryCache_DropsExpiredEntries(t *testing.T) {
	_, srv := newSettingsServer(t)
	c := New(loopbackHTTPClient(), nil)
	c.ttl = -time.Second // every entry is stored expired
	server := &models.MCPServer{ID: uuid.New(), Name: "edited", ServerURL: srv.URL, AuthMode: models.MCPServerAuthModeHeader}

	for _, token := range []string{"one", "two", "three"} {
		server.AuthToken = token
		_, err := c.DiscoverTools(context.Background(), []*models.MCPServer{server})
		require.NoError(t, err)
	}

	assert.Len(t, c.cache, 1)
	for key := range c.cache {
		assert.NotContains(t, key, "three")
	}
}
