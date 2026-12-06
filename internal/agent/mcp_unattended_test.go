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
			specs := a.discoverMCPFunctionToolSpecs(context.Background(), uuid.New(), []*models.MCPServer{server}, sessions)
			var got []string
			for _, s := range specs {
				got = append(got, s.Name[strings.LastIndex(s.Name, "__")+2:])
			}
			sort.Strings(got)
			assert.Equal(t, tc.want, got)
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
	require.ErrorContains(t, err, "Unattended writes", "an unannotated tool counts as destructive")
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
