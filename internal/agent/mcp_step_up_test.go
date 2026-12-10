package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/mcpclient"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

func oauthConnector(scopes ...string) func(*models.MCPServer) {
	return func(s *models.MCPServer) {
		s.AuthMode = models.MCPServerAuthModeOAuth
		s.OAuthScopes = scopes
	}
}

func TestStepUp_OAuthAsksForTheSavedScopesPlusTheNewOnes(t *testing.T) {
	ctx := context.Background()
	agent, chatCtx, id, cleanup := newMCPLifecycleAgentFixture(t, "https://8.8.8.8/mcp", oauthConnector("repo:read", "user"))
	defer cleanup()
	server, err := agent.ds.GetMCPServer(ctx, chatCtx.userID, id)
	require.NoError(t, err)

	up := agent.stepUpMCPAccess(ctx, chatCtx.userID, server, &mcpclient.InsufficientScopeError{ServerID: id, Scopes: []string{"repo:read", "repo:write"}})
	require.True(t, up.marked)
	assert.Contains(t, up.message, "Reconnect for more access")

	saved, err := agent.ds.GetMCPServer(ctx, chatCtx.userID, id)
	require.NoError(t, err)
	assert.Equal(t, []string{"repo:read", "user", "repo:write"}, saved.OAuthScopes, "nothing already granted is dropped")
	assert.Equal(t, models.MCPServerStatusNeedsMoreAccess, saved.Status)
	assert.Contains(t, saved.StatusReason, "repo:write")
}

func TestStepUp_ScopesAlreadyAskedForAreNotAskedForAgain(t *testing.T) {
	ctx := context.Background()
	agent, chatCtx, id, cleanup := newMCPLifecycleAgentFixture(t, "https://8.8.8.8/mcp", oauthConnector("repo:read", "repo:write"))
	defer cleanup()
	server, err := agent.ds.GetMCPServer(ctx, chatCtx.userID, id)
	require.NoError(t, err)

	up := agent.stepUpMCPAccess(ctx, chatCtx.userID, server, &mcpclient.InsufficientScopeError{ServerID: id, Scopes: []string{"repo:write"}})
	assert.False(t, up.marked, "no loop: the provider didn't grant what the last sign-in asked for")
	assert.Contains(t, up.message, "didn't grant")

	saved, err := agent.ds.GetMCPServer(ctx, chatCtx.userID, id)
	require.NoError(t, err)
	assert.NotEqual(t, models.MCPServerStatusNeedsMoreAccess, saved.Status)
	assert.Equal(t, []string{"repo:read", "repo:write"}, saved.OAuthScopes)
}

func TestStepUp_HeaderTokenIsNotSteppedUp(t *testing.T) {
	ctx := context.Background()
	agent, chatCtx, id, cleanup := newMCPLifecycleAgentFixture(t, "https://8.8.8.8/mcp")
	defer cleanup()
	server, err := agent.ds.GetMCPServer(ctx, chatCtx.userID, id)
	require.NoError(t, err)

	up := agent.stepUpMCPAccess(ctx, chatCtx.userID, server, &mcpclient.InsufficientScopeError{ServerID: id, Scopes: []string{"repo:write"}})
	assert.False(t, up.marked)
	assert.Contains(t, up.message, "replace the token")
}

// A server that answers every tools/call with a 403 asking for repo:write.
func newScopeRefusingMCPServer(t *testing.T) *httptest.Server {
	return newScopeRefusingMCPServerFor(t, "tools/call")
}

// newScopeRefusingMCPServerFor answers the given method with a 403 asking for repo:write.
func newScopeRefusingMCPServerFor(t *testing.T, refuse string) *httptest.Server {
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
			w.Header().Set("WWW-Authenticate", `Bearer error="insufficient_scope", scope="repo:write"`)
			w.WriteHeader(http.StatusForbidden)
			return
		}
		var result any
		switch req.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": mcpclient.ProtocolVersion, "capabilities": map[string]any{}}
		case "tools/list":
			result = map[string]any{"tools": []any{map[string]any{"name": "write", "inputSchema": map[string]any{"type": "object"}}}}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestDispatch_InsufficientScopeGetsAPlainReason(t *testing.T) {
	ctx := context.Background()
	srv := newScopeRefusingMCPServer(t)
	agent, chatCtx, id, cleanup := newMCPLifecycleAgentFixture(t, srv.URL)
	defer cleanup()

	raw, _ := json.Marshal(map[string]any{"mcp_server_id": id.String(), "tools": []string{"write"}})
	out, err := agent.loadMCPToolsTool(ctx, chatCtx, raw)
	require.NoError(t, err)
	var loaded mcpToolLifecycleResult
	require.NoError(t, json.Unmarshal([]byte(out), &loaded))
	require.Len(t, loaded.Loaded, 1)

	_, _, err = agent.dispatchMCPToolUse(ctx, chatCtx, provider.ToolUse{ID: "c1", Name: loaded.Loaded[0], Input: json.RawMessage(`{}`)})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "repo:write")
	assert.Contains(t, err.Error(), "replace the token", "a header-token connector is told to get a token with that access")
}

func TestStepUpError_KeepsTheCause(t *testing.T) {
	cause := &mcpclient.InsufficientScopeError{Scopes: []string{"repo:write"}}
	err := error(&stepUpError{message: "plain message", cause: cause})
	assert.Equal(t, "plain message", err.Error(), "the model sees only the plain message")
	var got *mcpclient.InsufficientScopeError
	require.True(t, errors.As(err, &got), "callers can still inspect the client's error")
	assert.Equal(t, []string{"repo:write"}, got.Scopes)
}

func TestStepUp_NoScopesNamedIsNotSteppedUp(t *testing.T) {
	ctx := context.Background()
	agent, chatCtx, id, cleanup := newMCPLifecycleAgentFixture(t, "https://8.8.8.8/mcp", oauthConnector("repo:read"))
	defer cleanup()
	server, err := agent.ds.GetMCPServer(ctx, chatCtx.userID, id)
	require.NoError(t, err)

	up := agent.stepUpMCPAccess(ctx, chatCtx.userID, server, &mcpclient.InsufficientScopeError{ServerID: id, Scopes: nil})
	assert.False(t, up.marked, "a reconnect would ask for the same scopes again: no loop")
	assert.Contains(t, up.message, "didn't say which")

	saved, err := agent.ds.GetMCPServer(ctx, chatCtx.userID, id)
	require.NoError(t, err)
	assert.NotEqual(t, models.MCPServerStatusNeedsMoreAccess, saved.Status)
	assert.Equal(t, []string{"repo:read"}, saved.OAuthScopes)
}

// QA TC3/TC4: a second refusal before anyone reconnects still says to reconnect, and the
// connector stays marked; once a sign-in has asked for the scopes, a refusal means the provider
// didn't grant them.
func TestStepUp_WaitingScopesStayWaitingUntilASignIn(t *testing.T) {
	ctx := context.Background()
	agent, chatCtx, id, cleanup := newMCPLifecycleAgentFixture(t, "https://8.8.8.8/mcp", oauthConnector("repo:read"))
	defer cleanup()
	refuse := &mcpclient.InsufficientScopeError{ServerID: id, Scopes: []string{"repo:write"}}

	server, err := agent.ds.GetMCPServer(ctx, chatCtx.userID, id)
	require.NoError(t, err)
	require.True(t, agent.stepUpMCPAccess(ctx, chatCtx.userID, server, refuse).marked)

	// Before a reconnect, on a fresh read (as the next turn would see it).
	server, err = agent.ds.GetMCPServer(ctx, chatCtx.userID, id)
	require.NoError(t, err)
	again := agent.stepUpMCPAccess(ctx, chatCtx.userID, server, refuse)
	assert.True(t, again.marked, "still waiting for a reconnect")
	assert.Contains(t, again.message, "Reconnect for more access")

	// Even if something replaced the status in between (an expiring or failed refresh).
	require.NoError(t, agent.ds.UpdateMCPServerRuntimeState(ctx, chatCtx.userID, id, models.MCPServerStatusActive, "", 1, nil, nil))
	server, err = agent.ds.GetMCPServer(ctx, chatCtx.userID, id)
	require.NoError(t, err)
	assert.True(t, agent.stepUpMCPAccess(ctx, chatCtx.userID, server, refuse).marked, "the mark comes back")

	// After a sign-in that asked for repo:write, a refusal for it is the provider's.
	now := time.Now().UTC()
	require.NoError(t, agent.ds.SaveMCPServerOAuthTokens(ctx, chatCtx.userID, id, models.MCPOAuthTokenSet{AccessToken: "t", AuthenticatedAt: &now, LastRefreshAt: &now}))
	server, err = agent.ds.GetMCPServer(ctx, chatCtx.userID, id)
	require.NoError(t, err)
	assert.Equal(t, []string{"repo:read", "repo:write"}, server.OAuthSignInScopes)
	after := agent.stepUpMCPAccess(ctx, chatCtx.userID, server, refuse)
	assert.False(t, after.marked)
	assert.Contains(t, after.message, "didn't grant")
}

// Discovery: a server that refuses tools/list for lack of access steps up an OAuth connector that
// hasn't been signed in for that scope, and leaves the rest invalid, as before.
func TestDiscovery_InsufficientScopeStatuses(t *testing.T) {
	for _, tc := range []struct {
		name     string
		opts     []func(*models.MCPServer)
		signedIn bool
		want     string
	}{
		{"header token", nil, false, models.MCPServerStatusInvalid},
		{"oauth, scope not signed in for", []func(*models.MCPServer){oauthConnector("repo:read")}, true, models.MCPServerStatusNeedsMoreAccess},
		{"oauth, scope already signed in for", []func(*models.MCPServer){oauthConnector("repo:read", "repo:write")}, true, models.MCPServerStatusInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			srv := newScopeRefusingMCPServerFor(t, "tools/list")
			agent, chatCtx, id, cleanup := newMCPLifecycleAgentFixture(t, srv.URL, tc.opts...)
			defer cleanup()
			if tc.signedIn {
				now := time.Now().UTC()
				require.NoError(t, agent.ds.SaveMCPServerOAuthTokens(ctx, chatCtx.userID, id, models.MCPOAuthTokenSet{AccessToken: "t", AuthenticatedAt: &now, LastRefreshAt: &now}))
			}
			server, err := agent.ds.GetMCPServer(ctx, chatCtx.userID, id)
			require.NoError(t, err)

			agent.discoverMCPFunctionToolSpecs(ctx, chatCtx.userID, []*models.MCPServer{server}, nil)

			got, err := agent.ds.GetMCPServer(ctx, chatCtx.userID, id)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got.Status, got.StatusReason)
			assert.Contains(t, got.StatusReason, "repo:write")
		})
	}
}
