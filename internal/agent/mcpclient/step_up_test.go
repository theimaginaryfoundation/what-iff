package mcpclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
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

func TestInsufficientScopeFrom(t *testing.T) {
	id := uuid.New()
	h := http.Header{}
	h.Add("WWW-Authenticate", `Bearer error="invalid_token"`)
	h.Add("WWW-Authenticate", `Bearer error="insufficient_scope", scope="a b"`)
	got := insufficientScopeFrom(id, "tools/call", h)
	require.NotNil(t, got, "a later insufficient_scope challenge is found")
	assert.Equal(t, []string{"a", "b"}, got.Scopes)

	many := make([]string, 0, 50)
	for i := 0; i < 50; i++ {
		many = append(many, fmt.Sprintf("s%d", i))
	}
	long := strings.Repeat("x", maxChallengeScopeSize+1)
	h = http.Header{}
	h.Set("WWW-Authenticate", `Bearer error="insufficient_scope", scope="`+long+" "+strings.Join(many, " ")+`"`)
	got = insufficientScopeFrom(id, "tools/call", h)
	require.NotNil(t, got)
	assert.Len(t, got.Scopes, maxChallengeScopes, "the list is bounded")
	assert.NotContains(t, got.Scopes, long, "an oversized scope is dropped")
}
