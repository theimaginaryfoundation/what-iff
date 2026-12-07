package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/mcpclient"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	agenttools "github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// annotatedToolServer lists a read-only, a non-destructive and an unannotated tool.
func annotatedToolServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req["id"] == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		result := map[string]any{}
		if req["method"] == "tools/list" {
			schema := map[string]any{"type": "object"}
			result["tools"] = []any{
				map[string]any{"name": "read", "inputSchema": schema, "annotations": map[string]any{"readOnlyHint": true}},
				map[string]any{"name": "tag", "inputSchema": schema, "annotations": map[string]any{"destructiveHint": false}},
				map[string]any{"name": "wipe", "inputSchema": schema},
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req["id"], "result": result})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestDiscoverMCPTools_UnattendedTurnsGetWhatTheSettingAllows(t *testing.T) {
	srv := annotatedToolServer(t)
	for _, tc := range []struct {
		setting  string
		attended bool
		want     []string
	}{
		{models.MCPUnattendedWritesAllow, false, []string{"read", "tag", "wipe"}},
		{models.MCPUnattendedWritesNonDestructive, false, []string{"read", "tag"}},
		{models.MCPUnattendedWritesReadOnly, false, []string{"read"}},
		{models.MCPUnattendedWritesReadOnly, true, []string{"read", "tag", "wipe"}},
	} {
		name := tc.setting
		if tc.attended {
			name += ", attended"
		}
		t.Run(name, func(t *testing.T) {
			a := &Agent{mcpClient: mcpclient.New(loopbackMCPHTTPClient(), nil)}
			server := &models.MCPServer{ID: uuid.New(), Name: "ops", ServerURL: srv.URL, Status: models.MCPServerStatusActive, UnattendedWrites: tc.setting}
			var sessions mcpclient.SessionState // nil: a subagent's discovery, unattended
			if tc.attended {
				sessions = make(mcpclient.SessionState)
				sessions.SetClientFeatures(mcpclient.AttendedFeatures)
			}
			specs, withheld := a.discoverMCPFunctionToolSpecs(context.Background(), uuid.New(), []*models.MCPServer{server}, sessions)
			var got []string
			for _, s := range specs {
				got = append(got, s.Name[strings.LastIndex(s.Name, "__")+2:])
				assert.NotContains(t, withheld, s.Name, "an offered tool is not withheld")
			}
			sort.Strings(got)
			assert.Equal(t, tc.want, got)
			for name, reason := range withheld {
				assert.Contains(t, reason, `"When nobody is watching" setting`, name)
			}
		})
	}
}

func TestCallMCPTool_UnattendedRefusesWhatTheSettingExcludes(t *testing.T) {
	srv := annotatedToolServer(t)
	c := mcpclient.New(loopbackMCPHTTPClient(), nil)
	server := &models.MCPServer{ID: uuid.New(), Name: "ops", ServerURL: srv.URL, Status: models.MCPServerStatusActive, UnattendedWrites: models.MCPUnattendedWritesNonDestructive}
	servers := []*models.MCPServer{server}
	res, err := c.DiscoverToolsWithSessionState(context.Background(), uuid.New(), servers, nil)
	require.NoError(t, err)
	full := map[string]string{}
	for _, tool := range res.Tools {
		full[tool.Name] = tool.FullName
	}

	_, err = c.CallToolByFullNameWithSessionStateDetailed(context.Background(), servers, full["wipe"], json.RawMessage(`{}`), make(mcpclient.SessionState))
	require.ErrorContains(t, err, `"When nobody is watching" setting is "Run tools that don't delete or overwrite"`, "an unannotated tool counts as destructive")
	_, err = c.CallToolByFullNameWithSessionStateDetailed(context.Background(), servers, full["tag"], json.RawMessage(`{}`), make(mcpclient.SessionState))
	require.NoError(t, err)

	attended := make(mcpclient.SessionState)
	attended.SetClientFeatures(mcpclient.AttendedFeatures)
	_, err = c.CallToolByFullNameWithSessionStateDetailed(context.Background(), servers, full["wipe"], json.RawMessage(`{}`), attended)
	require.NoError(t, err, "attended turns are not limited")
}

func TestCutToolListReason(t *testing.T) {
	assert.Empty(t, cutToolListReason(0))
	assert.Contains(t, cutToolListReason(1000), "first 1000")
}

func readOnlyConnector(s *models.MCPServer) { s.UnattendedWrites = models.MCPUnattendedWritesReadOnly }

// The test server's tools carry no annotations, so a read-only connector withholds all of them
// from a turn nobody watches.
func TestLoadTools_UnattendedNamesTheSettingInsteadOfLoading(t *testing.T) {
	ctx := context.Background()
	srv := newTestMCPRPCServer()
	defer srv.Close()
	agent, chatCtx, serverID, cleanup := newMCPLifecycleAgentFixture(t, srv.URL, readOnlyConnector)
	defer cleanup()

	raw, _ := json.Marshal(map[string]any{"mcp_server_id": serverID.String(), "tools": []string{"search"}})
	out, err := agent.loadMCPToolsTool(ctx, chatCtx, raw)
	require.NoError(t, err)
	var res mcpToolLifecycleResult
	require.NoError(t, json.Unmarshal([]byte(out), &res))
	assert.Empty(t, res.Loaded)
	require.Len(t, res.Withheld, 1)
	assert.Contains(t, res.Error, `"When nobody is watching" setting is "Only read"`)
	loaded, err := agent.ds.ListChatMCPLoadedTools(ctx, chatCtx.userID, chatCtx.chat.ID)
	require.NoError(t, err)
	assert.Empty(t, loaded[serverID], "nothing is saved as loaded")

	// The person watching loads it as usual.
	chatCtx.promptJob = &models.Job{ID: uuid.New(), UserID: chatCtx.userID}
	out, err = agent.loadMCPToolsTool(ctx, chatCtx, raw)
	require.NoError(t, err)
	res = mcpToolLifecycleResult{}
	require.NoError(t, json.Unmarshal([]byte(out), &res))
	assert.Len(t, res.Loaded, 1)
	assert.Empty(t, res.Withheld)
}

func TestDispatch_WithheldToolGetsTheSettingsReason(t *testing.T) {
	ctx := context.Background()
	srv := newTestMCPRPCServer()
	defer srv.Close()
	agent, chatCtx, _, cleanup := newMCPLifecycleAgentFixture(t, srv.URL, readOnlyConnector)
	defer cleanup()

	specs := agent.prepareTurnMCPToolSpecs(ctx, chatCtx, chatCtx.userID, chatCtx.chat.ID, nil)
	assert.Empty(t, specs, "an unattended turn is offered none of them")
	chatCtx.setOfferedTools(offeredToolNames(specs, nil))
	require.NotEmpty(t, chatCtx.withheldMCPTools)
	var name string
	for n := range chatCtx.withheldMCPTools {
		name = n
	}
	// Withheld tools are keyed by the name the model would call, the connector-prefixed full name.
	require.True(t, strings.HasPrefix(name, "mcp__"), name)

	_, _, err := agent.dispatchToolUse(ctx, chatCtx, provider.ToolUse{ID: "w1", Name: name, Input: json.RawMessage(`{}`)})
	require.Error(t, err)
	assert.Contains(t, err.Error(), `"When nobody is watching" setting is "Only read"`)
	assert.NotContains(t, err.Error(), "not available in this conversation")
}

// A connector an agent turns on mid-turn, on a turn nobody watches (a job, webhook or relay run),
// is filtered like the turn's own: tools its unattended_writes setting excludes are not offered,
// and their names keep the setting's reason for dispatch.
func TestEnableConnectors_MidTurnUnattendedWithholdsWhatTheSettingExcludes(t *testing.T) {
	srv := annotatedToolServer(t)
	a := &Agent{mcpClient: mcpclient.New(loopbackMCPHTTPClient(), nil)}
	server := &models.MCPServer{ID: uuid.New(), Name: "ops", ServerURL: srv.URL, Status: models.MCPServerStatusActive, UnattendedWrites: models.MCPUnattendedWritesReadOnly, AgentCanEnable: true}
	var added []string
	chatCtx := &chatContext{
		userID:       uuid.New(),
		offeredTools: map[string]struct{}{},
		addLateTools: func(specs []agenttools.FunctionToolSpec) bool {
			for _, s := range specs {
				added = append(added, s.Name)
			}
			return true
		},
	}
	require.False(t, chatCtx.attended())

	toolsByServer, _, usableNow := a.registerEnabledConnectorTools(context.Background(), chatCtx, []*models.MCPServer{server})
	require.True(t, usableNow)
	require.Len(t, added, 1)
	assert.True(t, strings.HasSuffix(added[0], "__read"), added[0])
	assert.Equal(t, added, toolsByServer[server.ID], "the result lists only what was offered")
	assert.Contains(t, chatCtx.offeredTools, added[0])

	require.Len(t, chatCtx.withheldMCPTools, 2)
	for name, reason := range chatCtx.withheldMCPTools {
		assert.NotContains(t, chatCtx.offeredTools, name)
		assert.Contains(t, reason, `"When nobody is watching" setting is "Only read"`, name)
	}
}
