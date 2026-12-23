package mcpclient

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

func TestParseToolCallResult_Output(t *testing.T) {
	tests := []struct {
		name       string
		input      string
		output     string
		isError    bool
		structured string
	}{
		{
			name:   "text remains unchanged",
			input:  `{"content":[{"type":"text","text":"done"}]}`,
			output: "done",
		},
		{
			// The text already is the model-facing rendering (the spec has servers repeat the JSON
			// there), so the structured payload is kept on the result but not appended to Output.
			name:       "structured content alongside text is not appended",
			input:      `{"content":[{"type":"text","text":"created"}],"structuredContent":{"id":"new","count":0,"enabled":false}}`,
			output:     "created",
			structured: `{"id":"new","count":0,"enabled":false}`,
		},
		{
			name:       "structured content alongside an image only",
			input:      `{"content":[{"type":"image","data":"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==","mimeType":"image/png"}],"structuredContent":{"id":"new"}}`,
			output:     "Structured content:\n{\"id\":\"new\"}",
			structured: `{"id":"new"}`,
		},
		{
			name:       "structured content without text",
			input:      `{"content":[],"structuredContent":{"id":"new"}}`,
			output:     "Structured content:\n{\"id\":\"new\"}",
			structured: `{"id":"new"}`,
		},
		{
			name:    "error without content",
			input:   `{"content":[],"isError":true}`,
			output:  "MCP tool reported an error",
			isError: true,
		},
		{
			name:       "error with text and structured content keeps the text",
			input:      `{"content":[{"type":"text","text":"rejected"}],"isError":true,"structuredContent":{"code":"conflict"}}`,
			output:     "rejected",
			isError:    true,
			structured: `{"code":"conflict"}`,
		},
		{
			name:       "error with structured content only reports the structured details",
			input:      `{"content":[],"isError":true,"structuredContent":{"code":"conflict"}}`,
			output:     "Structured content:\n{\"code\":\"conflict\"}",
			isError:    true,
			structured: `{"code":"conflict"}`,
		},
		{
			name:       "explicit success with empty structured object",
			input:      `{"content":[],"isError":false,"structuredContent":{}}`,
			output:     "Structured content:\n{}",
			structured: `{}`,
		},
		{
			name:   "null structured content keeps text",
			input:  `{"content":[{"type":"text","text":"done"}],"structuredContent": null}`,
			output: "done",
		},
		{
			name:   "whitespace surrounded null keeps error status",
			input:  "{\"content\":[],\"isError\":true,\"structuredContent\": \n null \t}",
			output: "MCP tool reported an error", isError: true,
		},
		{
			name:   "known text survives unknown blocks, which are named",
			input:  `{"content":[{"type":"future-block","value":"ignored"},{"type":"text","text":"known"}]}`,
			output: "known\n(The tool returned 1 content block of type \"future-block\" that could not be shown here.)",
		},
		{
			// GitHub's get_file_contents: a confirmation line plus the file as an embedded resource.
			name: "embedded text resource reaches the model",
			input: `{"content":[{"type":"text","text":"successfully downloaded text file (SHA: abc123)"},` +
				`{"type":"resource","resource":{"uri":"repo://o/r/contents/README.md","mimeType":"text/markdown","text":"# Title\nBody\n"}}]}`,
			output: "successfully downloaded text file (SHA: abc123)\nResource repo://o/r/contents/README.md (text/markdown):\n# Title\nBody",
		},
		{
			name:   "resource link is listed as not opened",
			input:  `{"content":[{"type":"resource_link","uri":"file:///logs/app.log","name":"app.log","mimeType":"text/plain"}]}`,
			output: "Resource link \"app.log\" file:///logs/app.log (text/plain) (not opened; its contents are not in this result)",
		},
		{
			// mcp-ui style: the app's HTML embedded in the result. It is for a view to run, not
			// for the model to read.
			name: "embedded app interface is named, not pasted",
			input: `{"content":[{"type":"text","text":"rendered"},` +
				`{"type":"resource","resource":{"uri":"ui://widgets/chart.html","mimeType":"text/html","text":"<html><script>draw()</script></html>"}}]}`,
			output: "rendered\nResource ui://widgets/chart.html (text/html) is an app interface; its contents are left out of this result.",
		},
		{
			// The line about the link is this client's, not the server's text, so the data is kept.
			name:       "structured content alongside a resource link only",
			input:      `{"content":[{"type":"resource_link","uri":"file:///r.csv","name":"r.csv"}],"structuredContent":{"rows":2}}`,
			output:     "Resource link \"r.csv\" file:///r.csv (not opened; its contents are not in this result)\nStructured content:\n{\"rows\":2}",
			structured: `{"rows":2}`,
		},
		{
			name:       "structured content alongside an embedded blob only",
			input:      `{"content":[{"type":"resource","resource":{"uri":"x://a.bin","mimeType":"text/plain","blob":"aGVsbG8="}}],"structuredContent":{"size":5}}`,
			output:     "Resource x://a.bin (text/plain) was attached as a file.\nStructured content:\n{\"size\":5}",
			structured: `{"size":5}`,
		},
		{
			name:       "structured content alongside text and a resource link is not appended",
			input:      `{"content":[{"type":"text","text":"2 rows"},{"type":"resource_link","uri":"file:///r.csv"}],"structuredContent":{"rows":2}}`,
			output:     "2 rows\nResource link file:///r.csv (not opened; its contents are not in this result)",
			structured: `{"rows":2}`,
		},
		{
			name:   "unusable resource blocks are named",
			input:  `{"content":[{"type":"text","text":"see below"},{"type":"resource","resource":{"uri":"x://empty"}},{"type":"resource_link"},{"type":"resource_link"}]}`,
			output: "see below\n(The tool returned 1 content block of type \"resource\", 2 content blocks of type \"resource_link\" that could not be shown here.)",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, ok := New(loopbackHTTPClient(), nil).parseToolCallResult(json.RawMessage(tt.input))
			require.True(t, ok)
			require.Equal(t, tt.output, result.Output)
			require.Equal(t, tt.isError, result.IsError)
			if tt.structured == "" {
				require.Empty(t, result.StructuredContent)
			} else {
				require.JSONEq(t, tt.structured, string(result.StructuredContent))
			}
			if tt.isError {
				require.EqualError(t, result.Err(), tt.output)
			} else {
				require.NoError(t, result.Err())
			}
		})
	}
}

func TestCallToolResult_ErrWithoutOutput(t *testing.T) {
	require.EqualError(t, (CallToolResult{IsError: true}).Err(), "MCP tool reported an error")
}

// Callers tell a failure the server reported (the model's to recover from) from a transport or
// protocol error by type, so they can log the two differently.
func TestCallToolResult_ErrIsATypedToolReportedError(t *testing.T) {
	var reported *ToolReportedError
	require.ErrorAs(t, (CallToolResult{IsError: true, Output: "rejected"}).Err(), &reported)
	require.Equal(t, "rejected", reported.Message)
	require.ErrorAs(t, (CallToolResult{IsError: true}).Err(), &reported, "the fallback message is typed too")
	require.NoError(t, (CallToolResult{Output: "fine"}).Err())
}

func TestCallToolResult_ErrTrimsRenderingOnly(t *testing.T) {
	for _, tt := range []struct{ output, want string }{
		{" \n rejected \t", "rejected"},
		{" \n\t ", "MCP tool reported an error"},
	} {
		result := CallToolResult{IsError: true, Output: tt.output}
		require.EqualError(t, result.Err(), tt.want)
		require.Equal(t, tt.output, result.Output)
	}
}

// A view tool's data goes to the model once, wherever the parser put it.
func TestWithViewData_AddsStructuredContentOnce(t *testing.T) {
	const data = "Structured content:\n{\"t\":55}"
	for input, want := range map[string]string{
		`{"content":[{"type":"text","text":"Weather"}],"structuredContent":{"t":55}}`:               "Weather\n\n" + data,
		`{"content":[{"type":"resource_link","uri":"ui://w"}],"structuredContent":{"t":55}}`:        "Resource link ui://w (not opened; its contents are not in this result)\n" + data,
		`{"content":[],"structuredContent":{"t":55}}`:                                               data,
		`{"content":[{"type":"text","text":"failed"}],"isError":true,"structuredContent":{"t":55}}`: "failed",
	} {
		result, ok := New(loopbackHTTPClient(), nil).parseToolCallResult(json.RawMessage(input))
		require.True(t, ok, input)
		require.Equal(t, want, withViewData(result), input)
	}
}

func TestParseToolCallResult_RawFallback(t *testing.T) {
	for _, input := range []string{`{"status":"ok"}`, `{"content":[{"type":"unknown"}]}`, `{"structuredContent":null}`, `{"structuredContent":invalid}`, `not json`} {
		_, ok := New(loopbackHTTPClient(), nil).parseToolCallResult(json.RawMessage(input))
		require.False(t, ok, input)
	}
}

func TestParseToolCallResult_NullKeepsAttachments(t *testing.T) {
	result, ok := New(loopbackHTTPClient(), nil).parseToolCallResult(json.RawMessage(`{"structuredContent":null,"content":[{"type":"blob","data":"aGVsbG8=","mimeType":"text/plain"}]}`))
	require.True(t, ok)
	require.Empty(t, result.Output)
	require.Empty(t, result.StructuredContent)
	require.Len(t, result.GeneratedAttachments, 1)
	require.Equal(t, "aGVsbG8=", result.GeneratedAttachments[0].FileContent)
}

func TestCallToolByFullName_ToolError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()
		var req struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		var result any = map[string]any{}
		switch req.Method {
		case "tools/list":
			result = map[string]any{"tools": []map[string]any{{"name": "create", "inputSchema": map[string]any{"type": "object"}}}}
		case "tools/call":
			result = map[string]any{"isError": true, "content": []map[string]any{{"type": "text", "text": "creation rejected"}}}
		}
		if err := json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result}); err != nil {
			t.Errorf("encode response: %v", err)
		}
	}))
	defer srv.Close()
	client := New(loopbackHTTPClient(), nil)
	server := &models.MCPServer{ID: uuid.New(), Name: "example", ServerURL: srv.URL, Status: models.MCPServerStatusActive}
	servers := []*models.MCPServer{server}
	fullName := "mcp__" + connectorPrefix(server) + "__create"
	ctx := context.Background()
	args := json.RawMessage(`{}`)

	detailed, err := client.CallToolByFullNameDetailed(ctx, servers, fullName, args)
	require.NoError(t, err, "detailed calls keep tool-level failures in the result")
	require.True(t, detailed.IsError)
	require.EqualError(t, detailed.Err(), "creation rejected")
	detailed, err = client.CallToolByFullNameWithSessionStateDetailed(ctx, servers, fullName, args, make(SessionState))
	require.NoError(t, err)
	require.True(t, detailed.IsError)

	output, err := client.CallToolByFullName(ctx, servers, fullName, args)
	require.Equal(t, "creation rejected", output)
	require.EqualError(t, err, output)
	output, err = client.CallToolByFullNameWithSessionState(ctx, servers, fullName, args, make(SessionState))
	require.Equal(t, "creation rejected", output)
	require.EqualError(t, err, output)
}

func TestParseToolCallResult_EmbeddedBlobResourceIsAttached(t *testing.T) {
	const tinyPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="
	input := `{"content":[{"type":"resource","resource":{"uri":"repo://o/r/contents/logo.png","mimeType":"image/png","blob":"` + tinyPNG + `"}}]}`
	result, ok := New(loopbackHTTPClient(), nil).parseToolCallResult(json.RawMessage(input))
	require.True(t, ok)
	require.Equal(t, "Resource repo://o/r/contents/logo.png (image/png) was attached as a file.", result.Output)
	require.Len(t, result.GeneratedAttachments, 1)
	require.Equal(t, "image/png", result.GeneratedAttachments[0].FileType)
	require.Equal(t, tinyPNG, result.GeneratedAttachments[0].FileContent)
}
