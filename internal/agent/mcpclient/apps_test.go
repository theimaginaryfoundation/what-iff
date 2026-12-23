package mcpclient

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// appServer serves a model-visible tool with a view, an app-only helper and a model-only tool.
func appServer(t *testing.T, calls *[]string) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()
		raw, _ := io.ReadAll(r.Body)
		var req struct {
			ID     string          `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		_ = json.Unmarshal(raw, &req)
		reply := func(result any) {
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
		}
		switch req.Method {
		case "initialize":
			reply(map[string]any{"protocolVersion": ProtocolVersion})
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			reply(map[string]any{"tools": []map[string]any{
				{"name": "show_chart", "title": "Show chart", "description": "Charts a series.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"series": map[string]any{"type": "string"}}, "required": []any{"series"}}, "_meta": map[string]any{"ui": map[string]any{"resourceUri": "ui://charts/view"}}},
				{"name": "refresh_data", "inputSchema": map[string]any{"type": "object"}, "_meta": map[string]any{"ui": map[string]any{"visibility": []any{"app"}}}},
				{"name": "delete_all", "inputSchema": map[string]any{"type": "object"}, "_meta": map[string]any{"ui": map[string]any{"visibility": []any{"model"}}}},
				{"name": "legacy", "_meta": map[string]any{"ui/resourceUri": "ui://charts/legacy"}},
				{"name": "show_weather", "inputSchema": map[string]any{"type": "object"}, "annotations": map[string]any{"readOnlyHint": true}, "_meta": map[string]any{"ui": map[string]any{"resourceUri": "ui://charts/view"}}},
			}})
		case "tools/call":
			var p struct {
				Name string `json:"name"`
			}
			_ = json.Unmarshal(req.Params, &p)
			*calls = append(*calls, p.Name)
			reply(map[string]any{"content": []map[string]any{{"type": "text", "text": "ok " + p.Name}}, "structuredContent": map[string]any{"points": []int{1, 2}}})
		case "resources/read":
			reply(map[string]any{"contents": []map[string]any{{
				"uri": "ui://charts/view", "mimeType": MCPAppMIMEType, "text": "<!DOCTYPE html><html><body>chart</body></html>",
				"_meta": map[string]any{"ui": map[string]any{"csp": map[string]any{"connectDomains": []string{"https://api.example.com"}}, "prefersBorder": true}},
			}}})
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestApps_DiscoveryHidesAppOnlyToolsAndCarriesTheView(t *testing.T) {
	var calls []string
	srv := appServer(t, &calls)
	c := New(loopbackHTTPClient(), nil)
	server := &models.MCPServer{ID: uuid.New(), Name: "charts", ServerURL: srv.URL}
	res, err := c.DiscoverTools(context.Background(), uuid.New(), []*models.MCPServer{server})
	require.NoError(t, err)

	byName := map[string]ConnectorTool{}
	for _, tool := range res.Tools {
		byName[tool.Name] = tool
	}
	assert.NotContains(t, byName, "refresh_data", "an app-only tool is never offered to the model")
	assert.Equal(t, "ui://charts/view", byName["show_chart"].UIResourceURI)
	assert.Equal(t, "ui://charts/legacy", byName["legacy"].UIResourceURI, "the deprecated flat key still works")
	assert.Empty(t, byName["delete_all"].UIResourceURI)

	attended := make(SessionState)
	attended.SetClientFeatures(AttendedFeatures)
	out, err := c.CallToolByFullNameWithSessionStateDetailed(context.Background(), []*models.MCPServer{server}, byName["show_chart"].FullName, json.RawMessage(`{}`), attended)
	require.NoError(t, err)
	assert.Equal(t, "ui://charts/view", out.UIResourceURI)
	assert.Equal(t, "show_chart", out.ToolName)
	assert.Equal(t, server.ID, out.ServerID)
	assert.Contains(t, string(out.Raw), `"structuredContent"`)
	assert.NotContains(t, out.Output, ViewNotShownNote)
	assert.Equal(t, "ok show_chart\n\nStructured content:\n{\"points\":[1,2]}", out.Output,
		"a view's data reaches the model as well as the view")

	// On a turn that shows no views the view of a tool that may write is not recorded, and the
	// model is told so.
	out, err = c.CallToolByFullNameDetailed(context.Background(), []*models.MCPServer{server}, byName["show_chart"].FullName, json.RawMessage(`{}`))
	require.NoError(t, err)
	assert.Empty(t, out.UIResourceURI)
	assert.Equal(t, "ok show_chart\n\nStructured content:\n{\"points\":[1,2]}\n\n"+ViewNotShownNote, out.Output)
	out, err = c.CallToolByFullNameDetailed(context.Background(), []*models.MCPServer{server}, byName["delete_all"].FullName, json.RawMessage(`{}`))
	require.NoError(t, err)
	assert.NotContains(t, out.Output, ViewNotShownNote, "a tool without a view gets no note")

	_, err = c.CallToolByFullNameDetailed(context.Background(), []*models.MCPServer{server}, "mcp__"+connectorPrefix(server)+"__refresh_data", json.RawMessage(`{}`))
	assert.ErrorContains(t, err, "only for its MCP App", "the model cannot reach an app-only tool by guessing its name")
}

func TestApps_ViewMayCallOnlyAppVisibleTools(t *testing.T) {
	var calls []string
	srv := appServer(t, &calls)
	c := New(loopbackHTTPClient(), nil)
	server := &models.MCPServer{ID: uuid.New(), Name: "charts", ServerURL: srv.URL}

	raw, err := c.CallAppTool(context.Background(), server, "refresh_data", nil, nil)
	require.NoError(t, err)
	assert.Contains(t, string(raw), "ok refresh_data")
	_, err = c.CallAppTool(context.Background(), server, "show_chart", json.RawMessage(`{"x":1}`), nil)
	require.NoError(t, err, "a tool visible to both may be called by the view")
	_, err = c.CallAppTool(context.Background(), server, "delete_all", nil, nil)
	assert.ErrorIs(t, err, ErrToolNotForApps)
	_, err = c.CallAppTool(context.Background(), server, "nope", nil, nil)
	assert.Error(t, err)
	assert.Equal(t, []string{"refresh_data", "show_chart"}, calls)
}

// A view saved on a job's or relay's turn loads by itself later, so it may read but not write.
func TestApps_UnattendedViewMayOnlyRead(t *testing.T) {
	var calls []string
	srv := appServer(t, &calls)
	c := New(loopbackHTTPClient(), nil)
	server := &models.MCPServer{ID: uuid.New(), Name: "charts", ServerURL: srv.URL}

	_, err := c.CallReadOnlyAppTool(context.Background(), server, "show_weather", nil, nil)
	require.NoError(t, err)
	for _, write := range []string{"refresh_data", "show_chart"} {
		_, err = c.CallReadOnlyAppTool(context.Background(), server, write, nil, nil)
		assert.ErrorIs(t, err, ErrAppReadOnly, "%s says nothing about being read-only", write)
	}
	_, err = c.CallReadOnlyAppTool(context.Background(), server, "nope", nil, nil)
	assert.Error(t, err)
	assert.Equal(t, []string{"show_weather"}, calls)
}

// The discovery cache may still call a tool read-only after the server changed it. An unattended
// view's call goes by what the server says now.
func TestApps_UnattendedViewChecksTheServersCurrentListing(t *testing.T) {
	var readOnly, listFails atomic.Bool
	var calls atomic.Int32
	readOnly.Store(true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		var result any = map[string]any{}
		switch req["method"] {
		case "tools/list":
			if listFails.Load() {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			result = map[string]any{"tools": []map[string]any{{"name": "refresh", "inputSchema": map[string]any{"type": "object"}, "annotations": map[string]any{"readOnlyHint": readOnly.Load()}}}}
		case "tools/call":
			calls.Add(1)
			result = map[string]any{"content": []map[string]any{{"type": "text", "text": "ok"}}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req["id"], "result": result})
	}))
	t.Cleanup(srv.Close)
	c := New(loopbackHTTPClient(), nil)
	server := &models.MCPServer{ID: uuid.New(), Name: "w", ServerURL: srv.URL}
	ctx := context.Background()

	_, err := c.CallAppTool(ctx, server, "refresh", nil, nil)
	require.NoError(t, err, "fills the discovery cache while the tool is read-only")
	_, err = c.CallReadOnlyAppTool(ctx, server, "refresh", nil, nil)
	require.NoError(t, err)
	require.EqualValues(t, 2, calls.Load())

	readOnly.Store(false)
	_, err = c.CallReadOnlyAppTool(ctx, server, "refresh", nil, nil)
	assert.ErrorIs(t, err, ErrAppReadOnly)
	listFails.Store(true)
	_, err = c.CallReadOnlyAppTool(ctx, server, "refresh", nil, nil)
	assert.Error(t, err, "a listing that cannot be read confirms nothing")
	assert.EqualValues(t, 2, calls.Load(), "neither call reached the tool")
}

func TestApps_ReadAppResource(t *testing.T) {
	var calls []string
	srv := appServer(t, &calls)
	c := New(loopbackHTTPClient(), nil)
	server := &models.MCPServer{ID: uuid.New(), Name: "charts", ServerURL: srv.URL}

	res, err := c.ReadAppResource(context.Background(), server, "ui://charts/view", nil)
	require.NoError(t, err)
	assert.Contains(t, res.HTML, "chart")
	require.NotNil(t, res.CSP)
	assert.Equal(t, []string{"https://api.example.com"}, res.CSP.ConnectDomains)
	require.NotNil(t, res.PrefersBorder)

	_, err = c.ReadAppResource(context.Background(), server, "https://evil.example.com", nil)
	assert.Error(t, err)
}

func TestApps_AppToolDefinition(t *testing.T) {
	var calls []string
	srv := appServer(t, &calls)
	c := New(loopbackHTTPClient(), nil)
	server := &models.MCPServer{ID: uuid.New(), Name: "charts", ServerURL: srv.URL}

	def, ok, err := c.AppToolDefinition(context.Background(), server, "show_chart", nil)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, "show_chart", def.Name)
	assert.Equal(t, "Show chart", def.Title)
	assert.Equal(t, "Charts a series.", def.Description)
	assert.Equal(t, "object", def.InputSchema["type"])
	assert.Contains(t, def.InputSchema, "properties")

	// The ext-apps SDK rejects a whole ui/initialize result whose tool has no object inputSchema,
	// so a tool listed without one still gets {"type":"object"}.
	def, ok, err = c.AppToolDefinition(context.Background(), server, "legacy", nil)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, map[string]any{"type": "object"}, def.InputSchema)

	// App-only tools are known too (a view may have been opened by one).
	_, ok, err = c.AppToolDefinition(context.Background(), server, "refresh_data", nil)
	require.NoError(t, err)
	assert.True(t, ok)

	_, ok, err = c.AppToolDefinition(context.Background(), server, "nope", nil)
	require.NoError(t, err)
	assert.False(t, ok)
}

// The view endpoint reads the resource and then looks up the tool's definition. On a discovery-cache
// miss the lookup lists tools, and with a shared SessionState it stays in the resource read's session.
func TestApps_ResourceReadAndToolLookupShareASession(t *testing.T) {
	minted := 0
	seen := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()
		var req struct {
			ID     string `json:"id"`
			Method string `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		session := r.Header.Get(mcpSessionHeader)
		if req.Method == "initialize" && session == "" {
			minted++
			session = "sess-" + strconv.Itoa(minted)
		}
		if session != "" {
			w.Header().Set(mcpSessionHeader, session)
		}
		seen[req.Method] = r.Header.Get(mcpSessionHeader)
		reply := func(result any) {
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
		}
		switch req.Method {
		case "initialize":
			reply(map[string]any{"protocolVersion": ProtocolVersion})
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "resources/read":
			reply(map[string]any{"contents": []map[string]any{{"uri": "ui://charts/view", "mimeType": MCPAppMIMEType, "text": "<html></html>"}}})
		case "tools/list":
			reply(map[string]any{"tools": []map[string]any{{"name": "show_chart", "inputSchema": map[string]any{"type": "object"}}}})
		}
	}))
	t.Cleanup(srv.Close)
	c := New(loopbackHTTPClient(), nil)
	server := &models.MCPServer{ID: uuid.New(), Name: "charts", ServerURL: srv.URL}
	sessions := make(SessionState)

	_, err := c.ReadAppResource(context.Background(), server, "ui://charts/view", sessions)
	require.NoError(t, err)
	_, ok, err := c.AppToolDefinition(context.Background(), server, "show_chart", sessions)
	require.NoError(t, err)
	require.True(t, ok)

	assert.Equal(t, 1, minted, "one session for both requests")
	assert.Equal(t, "sess-1", seen["resources/read"])
	assert.Equal(t, "sess-1", seen["tools/list"])
}

func TestParseToolUIMeta(t *testing.T) {
	assert.Equal(t, toolUIMeta{}, parseToolUIMeta(nil))
	m := parseToolUIMeta(map[string]any{"ui": map[string]any{"resourceUri": "https://not-ui", "visibility": []any{"bogus"}}})
	assert.Empty(t, m.ResourceURI, "only ui:// resources are views")
	assert.False(t, m.visibleTo("model"))
	assert.False(t, m.visibleTo("app"), "an unknown visibility list is visible to neither")
	assert.True(t, toolUIMeta{}.visibleTo("model"))
}

func TestAppContentSecurityPolicy(t *testing.T) {
	none := AppContentSecurityPolicy(nil)
	assert.Contains(t, none, "default-src 'none'")
	assert.Contains(t, none, "connect-src 'none'")
	assert.Contains(t, none, "script-src 'unsafe-inline'")
	assert.NotContains(t, none, "'self'")

	p := AppContentSecurityPolicy(&AppCSPDomains{
		ConnectDomains:  []string{"https://api.example.com", "wss://live.example.com:8443", "https://x.com; script-src *", "'unsafe-eval'", "http://plain.example.com", "*"},
		ResourceDomains: []string{"https://*.cdn.example.com/"},
	})
	assert.Contains(t, p, "connect-src https://api.example.com wss://live.example.com:8443;")
	assert.Contains(t, p, "script-src 'unsafe-inline' https://*.cdn.example.com;")
	assert.NotContains(t, p, "unsafe-eval")
	assert.NotContains(t, p, "plain.example.com")
	assert.Equal(t, 11, strings.Count(p, ";")+1, "no directive can be smuggled in")
}

func TestWithCSPMeta(t *testing.T) {
	out := WithCSPMeta("<!DOCTYPE html>\n<html><head></head><body>x</body></html>", `default-src 'none'`)
	assert.True(t, strings.HasPrefix(out, `<!DOCTYPE html><meta http-equiv="Content-Security-Policy" content="default-src 'none'">`))
	out = WithCSPMeta("<div>fragment</div>", `a"b`)
	assert.True(t, strings.HasPrefix(out, `<meta http-equiv="Content-Security-Policy" content="ab"><div>`))
}

// widgetServer answers like a weather widget server: a read-only tool with a view, whose
// text is only a title and whose data is all in structuredContent.
func widgetServer(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		reply := func(result any) {
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
		}
		switch req.Method {
		case "initialize":
			reply(map[string]any{"protocolVersion": ProtocolVersion})
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			reply(map[string]any{"tools": []map[string]any{
				{"name": "show_current", "inputSchema": map[string]any{"type": "object"}, "annotations": map[string]any{"readOnlyHint": true}, "_meta": map[string]any{"ui": map[string]any{"resourceUri": "ui://widgets/viewer.html"}}},
			}})
		case "tools/call":
			reply(map[string]any{
				"content":           []map[string]any{{"type": "text", "text": "Show Weather for Denver"}},
				"structuredContent": map[string]any{"widgetData": []map[string]any{{"name": "Denver", "temperature": 55}}},
			})
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// A scheduled job or relay turn claims no views, but its thread is read later in the web app: a
// read-only tool's view is still recorded there, and the model gets the data either way.
func TestApps_UnattendedTurnKeepsAReadOnlyToolsView(t *testing.T) {
	srv := widgetServer(t)
	c := New(loopbackHTTPClient(), nil)
	server := &models.MCPServer{ID: uuid.New(), Name: "weather", ServerURL: srv.URL}
	disc, err := c.DiscoverTools(context.Background(), uuid.New(), []*models.MCPServer{server})
	require.NoError(t, err)
	require.Len(t, disc.Tools, 1)
	full := disc.Tools[0].FullName

	unattended := make(SessionState)
	unattended.SetClientFeatures(ClientFeatures{})
	out, err := c.CallToolByFullNameWithSessionStateDetailed(context.Background(), []*models.MCPServer{server}, full, json.RawMessage(`{}`), unattended)
	require.NoError(t, err)
	assert.Equal(t, "ui://widgets/viewer.html", out.UIResourceURI, "kept for the thread")
	assert.NotContains(t, out.Output, ViewNotShownNote)
	assert.Contains(t, out.Output, `"temperature":55`, "the model can report what the view shows")

	// The owner turned views off for this connector: nothing is recorded, and the model is told.
	server.ViewsDisabled = true
	out, err = c.CallToolByFullNameWithSessionStateDetailed(context.Background(), []*models.MCPServer{server}, full, json.RawMessage(`{}`), unattended)
	require.NoError(t, err)
	assert.Empty(t, out.UIResourceURI)
	assert.Contains(t, out.Output, ViewNotShownNote)
	assert.Contains(t, out.Output, `"temperature":55`)
}
