package mcpclient

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// stepUpServer lists one tool and answers tools/list or tools/call with the given 403 challenge.
func stepUpServer(t *testing.T, refuse string, challenge string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
		}
		_ = json.Unmarshal(body, &req)
		if req.ID == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		if req.Method == refuse {
			if challenge != "" {
				w.Header().Set("WWW-Authenticate", challenge)
			}
			w.WriteHeader(http.StatusForbidden)
			return
		}
		var result any
		switch req.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": ProtocolVersion, "capabilities": map[string]any{}}
		case "tools/list":
			result = map[string]any{"tools": []any{map[string]any{"name": "write", "inputSchema": map[string]any{"type": "object"}}}}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
	t.Cleanup(srv.Close)
	return srv
}

const scopeChallenge = `Bearer error="insufficient_scope", scope="repo:read repo:write", error_description="Writing needs repo:write"`

func TestToolCall_InsufficientScope(t *testing.T) {
	srv := stepUpServer(t, "tools/call", scopeChallenge)
	c := New(loopbackHTTPClient(), nil)
	server := &models.MCPServer{ID: uuid.New(), Name: "repo", ServerURL: srv.URL, AuthMode: models.MCPServerAuthModeHeader}

	_, err := c.CallToolByFullNameWithSessionStateDetailed(context.Background(), []*models.MCPServer{server}, "mcp__"+connectorPrefix(server)+"__write", json.RawMessage(`{}`), make(SessionState))
	var scopeErr *InsufficientScopeError
	require.True(t, errors.As(err, &scopeErr), "got %v", err)
	assert.Equal(t, server.ID, scopeErr.ServerID)
	assert.Equal(t, []string{"repo:read", "repo:write"}, scopeErr.Scopes)
	assert.Equal(t, "Writing needs repo:write", scopeErr.Description)
}

func TestToolCall_ForbiddenWithoutScopeChallengeStaysAStatusError(t *testing.T) {
	for name, challenge := range map[string]string{
		"no challenge":     "",
		"another error":    `Bearer error="invalid_token"`,
		"not a bearer one": `Basic realm="x"`,
	} {
		t.Run(name, func(t *testing.T) {
			srv := stepUpServer(t, "tools/call", challenge)
			c := New(loopbackHTTPClient(), nil)
			server := &models.MCPServer{ID: uuid.New(), Name: "repo", ServerURL: srv.URL, AuthMode: models.MCPServerAuthModeHeader}
			_, err := c.CallToolByFullNameWithSessionStateDetailed(context.Background(), []*models.MCPServer{server}, "mcp__"+connectorPrefix(server)+"__write", json.RawMessage(`{}`), make(SessionState))
			var scopeErr *InsufficientScopeError
			assert.False(t, errors.As(err, &scopeErr))
			var statusErr *StatusError
			require.True(t, errors.As(err, &statusErr), "got %v", err)
			assert.Equal(t, http.StatusForbidden, statusErr.Status)
		})
	}
}

func TestDiscovery_InsufficientScopeReportsTheScopes(t *testing.T) {
	srv := stepUpServer(t, "tools/list", scopeChallenge)
	c := New(loopbackHTTPClient(), nil)
	server := &models.MCPServer{ID: uuid.New(), Name: "repo", ServerURL: srv.URL, AuthMode: models.MCPServerAuthModeHeader}

	res, _ := c.DiscoverToolsWithSessionState(context.Background(), uuid.New(), []*models.MCPServer{server}, make(SessionState))
	assert.Equal(t, []string{"repo:read", "repo:write"}, res.NeedScopes[server.ID])
	assert.NotEmpty(t, res.Errors[server.ID])
}

func TestConnectorEligible_NeedsMoreAccess(t *testing.T) {
	assert.True(t, connectorEligible(&models.MCPServer{Status: models.MCPServerStatusNeedsMoreAccess}), "a connector that needs more access still works for the rest")
}
