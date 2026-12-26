package mcptoolserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/agent"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

const testToken = "wht_test"

// fixture is the endpoint behind the real token middleware, over fakes for what it calls.
type fixture struct {
	userID      uuid.UUID
	scopes      []models.WebhookScope
	entitled    bool
	personality *models.Personality

	result agent.MCPServerResult
	err    error
	calls  []string // tool names run
	caller agent.MCPServerCaller
	args   string

	handler *Handler
	router  *mux.Router
	logs    *observer.ObservedLogs
}

func (f *fixture) AuthenticateWebhookToken(_ context.Context, raw string) (*models.WebhookAuthPrincipal, error) {
	if raw != testToken {
		return nil, datastore.ErrWebhookTokenInvalid
	}
	return &models.WebhookAuthPrincipal{UserID: f.userID, WebhookTokenID: uuid.New(), Scopes: f.scopes}, nil
}

func (f *fixture) GetPersonality(_ context.Context, userID, id uuid.UUID) (*models.Personality, error) {
	if f.personality == nil || userID != f.userID || id != f.personality.ID {
		return nil, datastore.ErrPersonalityNotFound
	}
	return f.personality, nil
}

func (f *fixture) CallMCPServerTool(_ context.Context, caller agent.MCPServerCaller, tool tools.MCPServerTool, args json.RawMessage) (agent.MCPServerResult, error) {
	f.calls = append(f.calls, tool.Spec.Name)
	f.caller, f.args = caller, string(args)
	return f.result, f.err
}

func newFixture(scopes ...models.WebhookScope) *fixture {
	core, logs := observer.New(zap.DebugLevel)
	f := &fixture{
		userID: uuid.New(), scopes: scopes, entitled: true, logs: logs,
		personality: &models.Personality{ID: uuid.New(), Name: "Vix"},
		result:      agent.MCPServerResult{Text: `{"ok":true}`},
	}
	f.handler = &Handler{
		Tools: f, Personalities: f, Logger: zap.New(core),
		Entitled:      func(_ context.Context, id uuid.UUID) bool { return id == f.userID && f.entitled },
		OriginAllowed: func(o string) bool { return o == "https://app.example" },
	}
	f.router = mux.NewRouter()
	f.router.Use(middleware.WebhookAuthMiddleware(f, zap.NewNop()))
	f.handler.RegisterRoutes(f.router)
	return f
}

func (f *fixture) do(t *testing.T, body, query string, headers ...string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, Route+query, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+testToken)
	for i := 0; i < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	var out map[string]any
	if rec.Body.Len() > 0 {
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out), rec.Body.String())
	}
	return rec, out
}

func call(tool, args string) string {
	return `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"` + tool + `","arguments":` + args + `}}`
}

func errorOf(t *testing.T, out map[string]any) (float64, string) {
	t.Helper()
	e, ok := out["error"].(map[string]any)
	require.True(t, ok, "%v", out)
	return e["code"].(float64), e["message"].(string)
}

func toolNames(t *testing.T, out map[string]any) []string {
	t.Helper()
	var names []string
	for _, tool := range out["result"].(map[string]any)["tools"].([]any) {
		names = append(names, tool.(map[string]any)["name"].(string))
	}
	return names
}

const listRequest = `{"jsonrpc":"2.0","id":"a","method":"tools/list"}`

func TestInitialize(t *testing.T) {
	f := newFixture(models.WebhookScopeMCPRead)
	for requested, want := range map[string]string{"2025-06-18": "2025-06-18", "2025-11-25": "2025-11-25", "2024-11-05": "2025-11-25", "2099-01-01": "2025-11-25"} {
		rec, out := f.do(t, `{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"`+requested+`","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`, "")
		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, "application/json", rec.Header().Get("Content-Type"))
		require.Empty(t, rec.Header().Get("Mcp-Session-Id"), "the server is stateless")
		require.Equal(t, float64(0), out["id"], "an id of 0 is an id")
		result := out["result"].(map[string]any)
		require.Equal(t, want, result["protocolVersion"], requested)
		require.Contains(t, result["capabilities"], "tools")
		require.Contains(t, result["instructions"], "find_context")
		require.NotContains(t, result["instructions"], "create_memory", "a read-only token is not told to save")
	}
}

func TestMessagesThatNeedNoAnswer(t *testing.T) {
	f := newFixture(models.WebhookScopeMCPRead)
	rec, _ := f.do(t, `{"jsonrpc":"2.0","method":"notifications/initialized"}`, "")
	require.Equal(t, http.StatusAccepted, rec.Code)
	require.Empty(t, rec.Body.String())

	rec, out := f.do(t, `{"jsonrpc":"2.0","id":1,"method":"ping"}`, "")
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, map[string]any{}, out["result"])
}

func TestNoStreamAndNoSession(t *testing.T) {
	f := newFixture(models.WebhookScopeMCPRead)
	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		req := httptest.NewRequest(method, Route, nil)
		req.Header.Set("Authorization", "Bearer "+testToken)
		rec := httptest.NewRecorder()
		f.router.ServeHTTP(rec, req)
		require.Equal(t, http.StatusMethodNotAllowed, rec.Code, method)
	}
}

func TestMalformedMessages(t *testing.T) {
	f := newFixture(models.WebhookScopeMCPRead)
	for name, tc := range map[string]struct {
		body   string
		status int
		code   float64
	}{
		"not json":         {`{`, 400, codeParseError},
		"empty":            {``, 400, codeParseError},
		"batch":            {`[` + listRequest + `]`, 400, codeInvalidRequest},
		"not json-rpc 2.0": {`{"id":1,"method":"ping"}`, 400, codeInvalidRequest},
		"null id":          {`{"jsonrpc":"2.0","id":null,"method":"ping"}`, 400, codeInvalidRequest},
		"object id":        {`{"jsonrpc":"2.0","id":{},"method":"ping"}`, 400, codeInvalidRequest},
		"unknown method":   {`{"jsonrpc":"2.0","id":1,"method":"resources/list"}`, 200, codeMethodNotFound},
		"call no params":   {`{"jsonrpc":"2.0","id":1,"method":"tools/call"}`, 200, codeInvalidParams},
		"unknown tool":     {call("run_subagent", `{}`), 200, codeInvalidParams},
		"too large":        {`{"x":"` + strings.Repeat("a", maxRequestBytes) + `"}`, 413, codeInvalidRequest},
	} {
		t.Run(name, func(t *testing.T) {
			rec, out := f.do(t, tc.body, "")
			require.Equal(t, tc.status, rec.Code)
			code, _ := errorOf(t, out)
			require.Equal(t, tc.code, code)
			require.Contains(t, out, "id")
		})
	}
	rec, _ := f.do(t, listRequest, "", protocolVersionHeader, "1999-01-01")
	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Empty(t, f.calls)
}

func TestWhoMayConnect(t *testing.T) {
	t.Run("a bad token is told to authenticate", func(t *testing.T) {
		f := newFixture(models.WebhookScopeMCPRead)
		rec, _ := f.do(t, listRequest, "", "Authorization", "Bearer nope")
		require.Equal(t, http.StatusUnauthorized, rec.Code)
		require.Contains(t, rec.Header().Get("WWW-Authenticate"), "Bearer")
	})
	t.Run("webhook scopes give no MCP access", func(t *testing.T) {
		f := newFixture(models.WebhookScopeMessagesWrite, models.WebhookScopeChatRead)
		rec, out := f.do(t, listRequest, "")
		require.Equal(t, http.StatusForbidden, rec.Code)
		_, msg := errorOf(t, out)
		require.Contains(t, msg, "mcp:read")
	})
	t.Run("a lapsed subscription stops a working token", func(t *testing.T) {
		f := newFixture(models.WebhookScopeMCPRead)
		rec, _ := f.do(t, listRequest, "")
		require.Equal(t, http.StatusOK, rec.Code)

		f.entitled = false
		for _, body := range []string{listRequest, call("list", `{"kind":"files"}`)} {
			rec, out := f.do(t, body, "")
			require.Equal(t, http.StatusForbidden, rec.Code)
			_, msg := errorOf(t, out)
			require.Contains(t, msg, "subscription")
		}
		require.Empty(t, f.calls)
	})
	t.Run("web pages only from allowed origins", func(t *testing.T) {
		f := newFixture(models.WebhookScopeMCPRead)
		rec, _ := f.do(t, listRequest, "", "Origin", "https://evil.example")
		require.Equal(t, http.StatusForbidden, rec.Code)
		rec, _ = f.do(t, listRequest, "", "Origin", "https://app.example")
		require.Equal(t, http.StatusOK, rec.Code)
	})
}

func TestToolsFollowScopesAndPersonality(t *testing.T) {
	f := newFixture(models.WebhookScopeMCPRead)
	_, out := f.do(t, listRequest, "")
	require.Equal(t, []string{"find_context", "list", "entity_get", "agent_file_read"}, toolNames(t, out))
	first := out["result"].(map[string]any)["tools"].([]any)[0].(map[string]any)
	require.Equal(t, "object", first["inputSchema"].(map[string]any)["type"])
	require.Equal(t, map[string]any{"readOnlyHint": true, "destructiveHint": false, "openWorldHint": false}, first["annotations"])

	_, out = f.do(t, listRequest, "?personality="+f.personality.ID.String())
	require.Contains(t, toolNames(t, out), "get_personality")

	f.scopes = []models.WebhookScope{models.WebhookScopeMCPJobs}
	_, out = f.do(t, listRequest, "")
	require.Equal(t, []string{"create_agent_job", "update_agent_job"}, toolNames(t, out))

	// What is not listed cannot be called either, and the error says what is missing.
	f.scopes = []models.WebhookScope{models.WebhookScopeMCPRead}
	_, out = f.do(t, call("create_memory", `{"content":"x"}`), "")
	_, msg := errorOf(t, out)
	require.Contains(t, msg, "mcp:write")
	_, out = f.do(t, call("get_personality", `{}`), "")
	_, msg = errorOf(t, out)
	require.Contains(t, msg, "?personality=")
	require.Empty(t, f.calls)
}

func TestPersonality(t *testing.T) {
	f := newFixture(models.WebhookScopeMCPRead)
	_, _ = f.do(t, call("list", `{"kind":"files"}`), "")
	require.Nil(t, f.caller.Personality)
	require.Equal(t, f.userID, f.caller.UserID)

	_, _ = f.do(t, call("list", `{"kind":"files"}`), "?personality="+f.personality.ID.String())
	require.Equal(t, f.personality, f.caller.Personality)

	rec, _ := f.do(t, listRequest, "?personality="+uuid.NewString())
	require.Equal(t, http.StatusNotFound, rec.Code, "someone else's, or gone: never quietly none")
	rec, _ = f.do(t, listRequest, "?personality=Vix")
	require.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestToolResults(t *testing.T) {
	f := newFixture(models.WebhookScopeMCPRead)
	f.result = agent.MCPServerResult{Text: `{"note":"secret-result"}`, Images: []agent.MCPServerImage{{MIMEType: "image/png", Data: "QUJD"}}}
	_, out := f.do(t, call("find_context", `{"mode":"fetch","target":"secret-args.png"}`), "")
	require.Equal(t, map[string]any{
		"isError": false,
		"content": []any{
			map[string]any{"type": "text", "text": `{"note":"secret-result"}`},
			map[string]any{"type": "image", "data": "QUJD", "mimeType": "image/png"},
		},
	}, out["result"])
	require.JSONEq(t, `{"mode":"fetch","target":"secret-args.png"}`, f.args)

	f.err = errors.New("pq: secret-internal")
	rec, out := f.do(t, call("find_context", `{}`), "")
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, true, out["result"].(map[string]any)["isError"])
	require.NotContains(t, rec.Body.String(), "secret-internal")

	require.Equal(t, 2, f.logs.FilterField(zap.String("tool", "find_context")).Len(), "every call is logged")
	for _, entry := range f.logs.All() {
		for _, v := range entry.ContextMap() {
			s, _ := v.(string)
			require.NotContains(t, s, "secret-args")
			require.NotContains(t, s, "secret-result")
		}
	}
}

func TestRateLimit(t *testing.T) {
	f := newFixture(models.WebhookScopeMCPRead)
	now := time.Now()
	f.handler.limiter = newRateLimiter(2, time.Minute)
	f.handler.limiter.now = func() time.Time { return now }
	body := call("list", `{"kind":"files"}`)
	for range 2 {
		rec, _ := f.do(t, body, "")
		require.Equal(t, http.StatusOK, rec.Code)
	}
	now = now.Add(20 * time.Second)
	rec, _ := f.do(t, body, "")
	require.Equal(t, http.StatusTooManyRequests, rec.Code)
	require.Equal(t, "40", rec.Header().Get("Retry-After"))
	require.Len(t, f.calls, 2)

	rec, _ = f.do(t, listRequest, "")
	require.Equal(t, http.StatusOK, rec.Code, "only tool calls count")
	ok, _ := f.handler.limiter.allow(uuid.New())
	require.True(t, ok, "accounts are counted apart")

	now = now.Add(40 * time.Second)
	rec, _ = f.do(t, body, "")
	require.Equal(t, http.StatusOK, rec.Code)
}
