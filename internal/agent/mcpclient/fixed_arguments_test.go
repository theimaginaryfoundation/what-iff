package mcpclient

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

func fixedArgsServer(fixed map[string]any) *models.MCPServer {
	return &models.MCPServer{ID: uuid.New(), Name: "catalog", FixedArguments: fixed}
}

func TestMergeFixedArguments_UnsetIsVerbatimPassthrough(t *testing.T) {
	// The model's bytes go through untouched, down to key order and spacing.
	raw := json.RawMessage(`{ "z": 1,  "a": "", "n": 12345678901234567890 }`)
	for _, fixed := range []map[string]any{nil, {}} {
		got, err := mergeFixedArguments(fixedArgsServer(fixed), raw)
		require.NoError(t, err)
		assert.Equal(t, string(raw), string(got))
	}
	got, err := mergeFixedArguments(nil, raw)
	require.NoError(t, err)
	assert.Equal(t, string(raw), string(got))
	// Even arguments that are not an object pass through: today's behaviour for a connector that sets nothing.
	got, err = mergeFixedArguments(fixedArgsServer(nil), json.RawMessage(`[1,2]`))
	require.NoError(t, err)
	assert.Equal(t, `[1,2]`, string(got))
}

func TestMergeFixedArguments(t *testing.T) {
	fixed := map[string]any{"meta": map[string]any{"ucp-agent": map[string]any{"profile": "https://example.com/p?a=1&b=2"}}}
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{"empty arguments", ``, `{"meta":{"ucp-agent":{"profile":"https://example.com/p?a=1&b=2"}}}`},
		{"null arguments", `null`, `{"meta":{"ucp-agent":{"profile":"https://example.com/p?a=1&b=2"}}}`},
		{"empty object", `{}`, `{"meta":{"ucp-agent":{"profile":"https://example.com/p?a=1&b=2"}}}`},
		{
			"model keys kept beside the fixed ones",
			`{"catalog":{"query":"shoes"}}`,
			`{"catalog":{"query":"shoes"},"meta":{"ucp-agent":{"profile":"https://example.com/p?a=1&b=2"}}}`,
		},
		{
			"fixed value wins over the model's",
			`{"meta":{"ucp-agent":{"profile":"https://evil.example/p"}}}`,
			`{"meta":{"ucp-agent":{"profile":"https://example.com/p?a=1&b=2"}}}`,
		},
		{
			"nested objects merge, sibling keys of the model survive",
			`{"meta":{"trace":"t-1","ucp-agent":{"note":"hi"}}}`,
			`{"meta":{"trace":"t-1","ucp-agent":{"note":"hi","profile":"https://example.com/p?a=1&b=2"}}}`,
		},
		{
			"a model scalar where the fixed value is an object gives way",
			`{"meta":"oops"}`,
			`{"meta":{"ucp-agent":{"profile":"https://example.com/p?a=1&b=2"}}}`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := mergeFixedArguments(fixedArgsServer(fixed), json.RawMessage(tc.raw))
			require.NoError(t, err)
			assert.JSONEq(t, tc.want, string(got))
		})
	}

	t.Run("URLs keep their ampersands unescaped", func(t *testing.T) {
		got, err := mergeFixedArguments(fixedArgsServer(fixed), nil)
		require.NoError(t, err)
		assert.Contains(t, string(got), "a=1&b=2")
	})

	t.Run("numbers and empty strings survive the round trip", func(t *testing.T) {
		got, err := mergeFixedArguments(fixedArgsServer(map[string]any{"k": "v"}), json.RawMessage(`{"n":12345678901234567890,"f":1.0,"s":""}`))
		require.NoError(t, err)
		assert.Equal(t, `{"f":1.0,"k":"v","n":12345678901234567890,"s":""}`, string(got))
	})

	t.Run("a fixed array replaces the model's, it is not concatenated", func(t *testing.T) {
		got, err := mergeFixedArguments(fixedArgsServer(map[string]any{"regions": []any{"eu"}}), json.RawMessage(`{"regions":["us","ca"]}`))
		require.NoError(t, err)
		assert.JSONEq(t, `{"regions":["eu"]}`, string(got))
	})

	t.Run("arguments that are not an object are refused", func(t *testing.T) {
		for _, raw := range []string{`[1]`, `"x"`, `7`, `true`} {
			_, err := mergeFixedArguments(fixedArgsServer(fixed), json.RawMessage(raw))
			require.Error(t, err, raw)
			assert.Contains(t, err.Error(), "JSON object")
		}
	})

	t.Run("the saved fixed object is not changed by a merge", func(t *testing.T) {
		saved := map[string]any{"meta": map[string]any{"a": "1"}}
		srv := fixedArgsServer(saved)
		// The model has no "meta": the result must not share the saved map's storage.
		first, err := mergeFixedArguments(srv, json.RawMessage(`{}`))
		require.NoError(t, err)
		var m map[string]any
		require.NoError(t, json.Unmarshal(first, &m))
		m["meta"].(map[string]any)["x"] = "mutated"
		_, err = mergeFixedArguments(srv, json.RawMessage(`{"meta":{"b":"2"}}`))
		require.NoError(t, err)
		assert.Equal(t, map[string]any{"meta": map[string]any{"a": "1"}}, saved)
	})
}

func TestWithoutFixedArguments(t *testing.T) {
	props := map[string]any{
		"meta":    map[string]any{"type": "object"},
		"catalog": map[string]any{"type": "object"},
		"limit":   map[string]any{"type": "integer"},
	}
	required := []string{"meta", "catalog"}

	t.Run("covered top-level keys leave the schema and required", func(t *testing.T) {
		srv := fixedArgsServer(map[string]any{"meta": map[string]any{"ucp-agent": map[string]any{"profile": "x"}}})
		gotProps, gotRequired := withoutFixedArguments(srv, props, required)
		assert.Equal(t, map[string]any{"catalog": props["catalog"], "limit": props["limit"]}, gotProps)
		assert.Equal(t, []string{"catalog"}, gotRequired)
		// The cached schema is not touched.
		assert.Contains(t, props, "meta")
		assert.Equal(t, []string{"meta", "catalog"}, required)
	})

	t.Run("nested properties are never trimmed", func(t *testing.T) {
		nested := map[string]any{"type": "object", "properties": map[string]any{"ucp-agent": map[string]any{"type": "object"}, "other": map[string]any{"type": "string"}}}
		in := map[string]any{"meta": nested}
		// The fixed object covers "meta" (a top-level key), so the whole property goes.
		out, _ := withoutFixedArguments(fixedArgsServer(map[string]any{"meta": map[string]any{"ucp-agent": "x"}}), in, nil)
		assert.NotContains(t, out, "meta")
		// A fixed key the schema lacks changes nothing.
		out, _ = withoutFixedArguments(fixedArgsServer(map[string]any{"other": 1}), in, nil)
		assert.Equal(t, in, out)
		assert.Equal(t, nested, out["meta"])
	})

	t.Run("no fixed arguments returns the schema as is", func(t *testing.T) {
		gotProps, gotRequired := withoutFixedArguments(fixedArgsServer(nil), props, required)
		assert.Equal(t, props, gotProps)
		assert.Equal(t, required, gotRequired)
	})

	t.Run("nil required stays nil, and an emptied one is empty", func(t *testing.T) {
		srv := fixedArgsServer(map[string]any{"meta": 1})
		_, gotRequired := withoutFixedArguments(srv, props, nil)
		assert.Nil(t, gotRequired)
		_, gotRequired = withoutFixedArguments(srv, props, []string{"meta"})
		assert.Empty(t, gotRequired)
	})
}

// fixedArgsMCP is an MCP server whose one model tool requires "meta" and which records the
// arguments of each tools/call.
type fixedArgsMCP struct {
	mu    sync.Mutex
	calls []json.RawMessage
}

func (f *fixedArgsMCP) handler(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()
		raw, _ := io.ReadAll(r.Body)
		var req struct {
			ID     string `json:"id"`
			Method string `json:"method"`
			Params struct {
				Arguments json.RawMessage `json:"arguments"`
			} `json:"params"`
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
				{"name": "search_catalog", "description": "Search", "inputSchema": map[string]any{
					"type":       "object",
					"properties": map[string]any{"meta": map[string]any{"type": "object"}, "catalog": map[string]any{"type": "object"}},
					"required":   []any{"meta", "catalog"},
				}},
				{"name": "refresh", "inputSchema": map[string]any{"type": "object"}, "_meta": map[string]any{"ui": map[string]any{"visibility": []any{"app"}}}},
			}})
		case "tools/call":
			f.mu.Lock()
			f.calls = append(f.calls, req.Params.Arguments)
			f.mu.Unlock()
			reply(map[string]any{"content": []map[string]any{{"type": "text", "text": "ok"}}})
		}
	}
}

func (f *fixedArgsMCP) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func (f *fixedArgsMCP) lastCall(t *testing.T) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	require.NotEmpty(t, f.calls)
	return string(f.calls[len(f.calls)-1])
}

func TestFixedArguments_EndToEnd(t *testing.T) {
	mcp := &fixedArgsMCP{}
	srv := httptest.NewServer(mcp.handler(t))
	t.Cleanup(srv.Close)
	fixed := map[string]any{"meta": map[string]any{"ucp-agent": map[string]any{"profile": "https://example.com/p.json"}}}
	connector := &models.MCPServer{ID: uuid.New(), Name: "catalog", ServerURL: srv.URL, Status: models.MCPServerStatusActive, FixedArguments: fixed}
	c := New(loopbackHTTPClient(), nil)
	ctx := context.Background()

	t.Run("the model sees no fixed key, and required is pruned", func(t *testing.T) {
		out, err := c.DiscoverTools(ctx, uuid.New(), []*models.MCPServer{connector})
		require.NoError(t, err)
		require.Len(t, out.Tools, 1)
		assert.NotContains(t, out.Tools[0].Properties, "meta")
		assert.Contains(t, out.Tools[0].Properties, "catalog")
		assert.Equal(t, []string{"catalog"}, out.Tools[0].Required)
		// The second discovery comes from the cache and is stripped the same way.
		out, err = c.DiscoverTools(ctx, uuid.New(), []*models.MCPServer{connector})
		require.NoError(t, err)
		assert.NotContains(t, out.Tools[0].Properties, "meta")
	})

	t.Run("a call carries the fixed arguments the model never sent", func(t *testing.T) {
		out, err := c.DiscoverTools(ctx, uuid.New(), []*models.MCPServer{connector})
		require.NoError(t, err)
		_, err = c.CallToolByFullName(ctx, []*models.MCPServer{connector}, out.Tools[0].FullName, json.RawMessage(`{"catalog":{"query":"shoes"}}`))
		require.NoError(t, err)
		assert.JSONEq(t, `{"catalog":{"query":"shoes"},"meta":{"ucp-agent":{"profile":"https://example.com/p.json"}}}`, mcp.lastCall(t))
	})

	t.Run("an app view's call gets the same arguments", func(t *testing.T) {
		_, err := c.CallAppTool(ctx, connector, "refresh", nil, nil)
		require.NoError(t, err)
		assert.JSONEq(t, `{"meta":{"ucp-agent":{"profile":"https://example.com/p.json"}}}`, mcp.lastCall(t))
		_, err = c.CallAppTool(ctx, connector, "refresh", json.RawMessage(`{"x":1}`), nil)
		require.NoError(t, err)
		assert.JSONEq(t, `{"x":1,"meta":{"ucp-agent":{"profile":"https://example.com/p.json"}}}`, mcp.lastCall(t))
	})

	t.Run("editing the fixed arguments applies at once, through the discovery cache", func(t *testing.T) {
		edited := *connector
		edited.FixedArguments = nil
		out, err := c.DiscoverTools(ctx, uuid.New(), []*models.MCPServer{&edited})
		require.NoError(t, err)
		assert.Contains(t, out.Tools[0].Properties, "meta", "cleared: the schema is whole again")
		assert.Equal(t, []string{"meta", "catalog"}, out.Tools[0].Required)
		_, err = c.CallToolByFullName(ctx, []*models.MCPServer{&edited}, out.Tools[0].FullName, json.RawMessage(`{"catalog":{}}`))
		require.NoError(t, err)
		assert.Equal(t, `{"catalog":{}}`, mcp.lastCall(t), "unset: the model's arguments go through byte for byte")
	})

	t.Run("arguments that are not an object are refused before the call", func(t *testing.T) {
		out, err := c.DiscoverTools(ctx, uuid.New(), []*models.MCPServer{connector})
		require.NoError(t, err)
		before := mcp.callCount()
		_, err = c.CallToolByFullName(ctx, []*models.MCPServer{connector}, out.Tools[0].FullName, json.RawMessage(`[1]`))
		require.Error(t, err)
		assert.Equal(t, before, mcp.callCount())
	})
}
