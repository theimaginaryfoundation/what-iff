package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// recordingMCPServer lists a read-only tool ("read") and an unannotated one ("wipe"), and records
// the names of the tools called on it.
func recordingMCPServer(t *testing.T) (*httptest.Server, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var called []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
			Params struct {
				Name string `json:"name"`
			} `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.ID == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		result := map[string]any{}
		switch req.Method {
		case "tools/list":
			schema := map[string]any{"type": "object"}
			result["tools"] = []any{
				map[string]any{"name": "read", "inputSchema": schema, "annotations": map[string]any{"readOnlyHint": true}},
				map[string]any{"name": "wipe", "inputSchema": schema},
			}
		case "tools/call":
			mu.Lock()
			called = append(called, req.Params.Name)
			mu.Unlock()
			result["content"] = []any{map[string]any{"type": "text", "text": "called"}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
	t.Cleanup(srv.Close)
	return srv, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), called...)
	}
}

// toolCallingModel is a fake model endpoint: its first reply calls the tool named tool, every
// later one is the text "done". It keeps the request bodies it received.
func toolCallingModel(t *testing.T, tool func() string, callBody func(name string) string, doneBody string) (string, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var requests []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var raw json.RawMessage
		_ = json.NewDecoder(r.Body).Decode(&raw)
		mu.Lock()
		requests = append(requests, string(raw))
		first := len(requests) == 1
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if first {
			_, _ = w.Write([]byte(callBody(tool())))
			return
		}
		_, _ = w.Write([]byte(doneBody))
	}))
	t.Cleanup(srv.Close)
	return srv.URL, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), requests...)
	}
}

// subagentToolCallProviders are the three request shapes a sub-agent runs on.
var subagentToolCallProviders = []struct {
	name, model string
	callBody    func(tool string) string
	doneBody    string
	use         func(a *Agent, baseURL string)
}{
	{
		name: "anthropic messages", model: "claude-sonnet-4-6",
		callBody: func(tool string) string {
			return `{"id":"m1","type":"message","role":"assistant","model":"c","stop_reason":"tool_use",` +
				`"content":[{"type":"tool_use","id":"t1","name":"` + tool + `","input":{}}],"usage":{"input_tokens":1,"output_tokens":1}}`
		},
		doneBody: claudeMessageTextJSONBody("m2", "done"),
		use:      func(a *Agent, u string) { a.ClaudeProvider = newHTTPTestClaudeProvider(u) },
	},
	{
		name: "openai responses", model: "gpt-5.1",
		callBody: func(tool string) string {
			return `{"id":"r1","object":"response","status":"completed","model":"gpt-5.1","output":[` +
				`{"type":"function_call","id":"f1","call_id":"t1","name":"` + tool + `","arguments":"{}","status":"completed"}],` +
				`"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`
		},
		doneBody: `{"id":"r2","object":"response","status":"completed","model":"gpt-5.1","output":[` +
			`{"type":"message","id":"o1","role":"assistant","status":"completed","content":[{"type":"output_text","text":"done","annotations":[]}]}],` +
			`"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`,
		use: func(a *Agent, u string) { a.OpenAIProvider = newHTTPTestOpenAIProvider(u) },
	},
	{
		name: "chat completions", model: "mistral-medium-3-5",
		callBody: func(tool string) string {
			return `{"id":"c1","object":"chat.completion","created":1,"model":"m","choices":[{"index":0,"finish_reason":"tool_calls",` +
				`"message":{"role":"assistant","content":"","tool_calls":[{"id":"t1","type":"function","function":{"name":"` + tool + `","arguments":"{}"}}]}}],` +
				`"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`
		},
		doneBody: chatCompletionTextBody("done"),
		use:      func(a *Agent, u string) { a.MistralProvider = newSubagentChatCompletionsAgent(u).MistralProvider },
	},
}

// skillConnectorToolName is the full name of tool on the connector, as the model calls it.
func skillConnectorToolName(connectorID uuid.UUID, tool string) string {
	return "mcp__" + strings.ReplaceAll(connectorID.String(), "-", "")[:8] + "__" + tool
}

// A skill's connector tools are offered to a sub-agent, which has no load_tools: a call to one
// must reach the connector.
func TestCallSubagentModel_RunsTheSkillsConnectorTools(t *testing.T) {
	for _, p := range subagentToolCallProviders {
		t.Run(p.name, func(t *testing.T) {
			mcp, called := recordingMCPServer(t)
			agent, chatCtx, _, cleanup := newMCPLifecycleAgentFixture(t, mcp.URL)
			defer cleanup()
			connectorID, skillID := newSkillOnlyConnector(t, agent, chatCtx, mcp.URL)
			url, requests := toolCallingModel(t, func() string { return skillConnectorToolName(connectorID, "read") }, p.callBody, p.doneBody)
			p.use(agent, url)

			out, err := agent.callSubagentModel(context.Background(), chatCtx.userID, p.model,
				buildSubagentModelContext("", "", "", "read it"), []uuid.UUID{skillID}, false)
			require.NoError(t, err)
			assert.Equal(t, "done", out.Output)
			assert.Equal(t, []string{"read"}, called(), "the connector received the call")
			require.Len(t, requests(), 2)
			assert.NotContains(t, requests()[1], "load_tools", "the sub-agent is not told to use a tool it does not have")
		})
	}
}

// Nobody watches a sub-agent's tool calls, whatever turn started it: a connector limited to
// reading when unattended neither offers nor runs its other tools there.
func TestCallSubagentModel_ConnectorsUnattendedLimitApplies(t *testing.T) {
	for _, p := range subagentToolCallProviders {
		t.Run(p.name, func(t *testing.T) {
			mcp, called := recordingMCPServer(t)
			agent, chatCtx, _, cleanup := newMCPLifecycleAgentFixture(t, mcp.URL)
			defer cleanup()
			connectorID, skillID := newSkillOnlyConnector(t, agent, chatCtx, mcp.URL)
			connector, err := agent.ds.GetMCPServer(context.Background(), chatCtx.userID, connectorID)
			require.NoError(t, err)
			connector.UnattendedWrites = models.MCPUnattendedWritesReadOnly
			_, err = agent.ds.UpdateMCPServer(context.Background(), chatCtx.userID, *connector, models.MCPServerAuthTokenUpdate{}, models.MCPOAuthSecretUpdate{}, nil)
			require.NoError(t, err)
			wipe := skillConnectorToolName(connectorID, "wipe")
			url, requests := toolCallingModel(t, func() string { return wipe }, p.callBody, p.doneBody)
			p.use(agent, url)

			_, err = agent.callSubagentModel(context.Background(), chatCtx.userID, p.model,
				buildSubagentModelContext("", "", "", "wipe it"), []uuid.UUID{skillID}, false)
			require.NoError(t, err)
			assert.Contains(t, requests()[0], skillConnectorToolName(connectorID, "read"))
			assert.NotContains(t, requests()[0], wipe, "not offered")
			assert.Empty(t, called(), "not run when called anyway")
		})
	}
}
