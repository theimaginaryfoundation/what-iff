package mcprig

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/internal/agent"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/mcpclient/mcptest"
)

// onePixel is a 1x1 PNG in base64, as image content carries it.
func onePixel(t *testing.T) string {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, image.NewGray(image.Rect(0, 0, 1, 1))))
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

// What the model is shown and what is saved, for each kind of result a tool can give.
func TestToolResults(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		result mcptest.Result
		// shown are parts of what the model must see.
		shown []string
		// failed is whether the call counts as failed.
		failed bool
	}{
		{name: "text", result: mcptest.Text("three open"), shown: []string{"three open"}},
		{name: "marked as an error", result: mcptest.Failed("no such project"), shown: []string{"no such project"}, failed: true},
		{name: "a JSON-RPC error", result: mcptest.Result{Error: &mcptest.RPCError{Code: -32000, Message: "quota exceeded"}},
			shown: []string{"quota exceeded"}, failed: true},
		{name: "structured content only", result: mcptest.Result{Structured: map[string]any{"open": 3}}, shown: []string{`"open":3`}},
		{name: "structured content of an error", result: mcptest.Result{Structured: map[string]any{"retryAfter": 30}, IsError: true},
			shown: []string{`"retryAfter":30`}, failed: true},
		{name: "text and structured content", result: mcptest.Result{Content: mcptest.Text(`{"open":3}`).Content, Structured: map[string]any{"open": 3}},
			shown: []string{`{"open":3}`}},
		{name: "an embedded file and a link", result: mcptest.Result{Content: []map[string]any{
			{"type": "text", "text": "downloaded"},
			{"type": "resource", "resource": map[string]any{"uri": "file:///notes.md", "mimeType": "text/markdown", "text": "# Notes from the file"}},
			{"type": "resource_link", "uri": "https://example.com/full.pdf", "name": "full.pdf"},
		}}, shown: []string{"downloaded", "# Notes from the file", "https://example.com/full.pdf"}},
		{name: "nothing", result: mcptest.Result{}, shown: nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, claude)
			tracker := r.connect(r.server(mcptest.Options{}, mcptest.Tool{Name: "count", Run: func(*mcptest.Call) mcptest.Result { return tc.result }}), nil)
			count := tracker.tool("count")

			tn := r.say("count them", tracker.loads("count"), calls(count, nil), says("Done."))

			for _, part := range tc.shown {
				assert.Contains(t, tn.shown(1).Text, part)
			}
			assert.NotEmpty(t, tn.shown(1).Text, "a vendor refuses an empty tool result")
			assert.Equal(t, tc.failed, tn.shown(1).IsError)
			assert.Equal(t, tc.failed, tn.savedOne(count).ToolError != "", "saved error: %q", tn.savedOne(count).ToolError)
		})
	}
}

func TestImageResultIsAttachedToTheReply(t *testing.T) {
	t.Parallel()
	pixel := onePixel(t)
	for _, v := range vendors {
		t.Run(v.Name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, v)
			tracker := r.connect(r.server(mcptest.Options{}, mcptest.Tool{Name: "chart", Run: func(*mcptest.Call) mcptest.Result {
				return mcptest.Result{Content: []map[string]any{{"type": "text", "text": "your chart"}, {"type": "image", "mimeType": "image/png", "data": pixel}}}
			}}), nil)

			tn := r.say("draw it", tracker.loads("chart"), calls(tracker.tool("chart"), nil), says("Here it is."))

			assert.Contains(t, tn.shown(1).Text, "your chart")
			assert.NotContains(t, tn.shown(1).Text, pixel, "the image does not go to the model as text")
			require.Len(t, tn.reply.Attachments, 1)
			assert.Equal(t, "image/png", tn.reply.Attachments[0].FileType)
		})
	}
}

const formURI = "ui://tracker/form.html"

// formView is a page that calls the tracker's own API.
var formView = mcptest.View{HTML: "<!doctype html><title>Form</title><form></form>", ConnectDomains: []string{"https://api.tracker.example.com"}}

// viewServer has a tool with an MCP App view, and a helper tool only the view may call.
func viewServer(r *rig, opts mcptest.Options, result func(*mcptest.Call) mcptest.Result) *mcptest.Server {
	srv := r.server(opts,
		mcptest.Tool{Name: "open_form", View: formURI, InputSchema: args(map[string]any{"title": text("Title")}), Run: result},
		mcptest.Tool{Name: "submit", ForViewsOnly: true, InputSchema: args(map[string]any{"title": text("Title")})})
	srv.AddView(formURI, formView)
	return srv
}

func (r *rig) viewPath(tn turn, tool string) string {
	return fmt.Sprintf("/chat/%s/tool-calls/%s/app", r.chatID, tn.savedOne(tool).ID)
}

// A tool with a view: the reply records it, the chat can open it, and the view can call the server's
// tools back. A form that waits for the person is often sent as an error, so that the model stops;
// the view must be there then as well.
func TestToolWithAView(t *testing.T) {
	t.Parallel()
	for name, waiting := range map[string]mcptest.Result{
		"as a result":  {Content: mcptest.Text("The form is open.").Content, Structured: map[string]any{"form": "new issue"}},
		"as an error":  {Content: mcptest.Text("Waiting for the person.").Content, Structured: map[string]any{"form": "new issue"}, IsError: true},
		"without text": {Structured: map[string]any{"form": "new issue"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, claude)
			srv := viewServer(r, mcptest.Options{SSE: true}, func(c *mcptest.Call) mcptest.Result {
				assert.True(t, c.ShowsViews(), "a person is watching, so the app says it can show views")
				return waiting
			})
			tracker := r.connect(srv, nil)
			open := tracker.tool("open_form")

			tn := r.say("file an issue", tracker.loads("*"), calls(open, map[string]any{"title": "Crash"}), says("Fill in the form."))

			assert.False(t, tn.rounds[1].Offers(tracker.tool("submit")), "the view's own tool is not for the model")
			require.NotNil(t, tn.savedOne(open).App, "the reply records the view")
			if !waiting.IsError {
				assert.Contains(t, tn.shown(1).Text, "new issue", "the model gets what the view draws from")
			}
			var view agent.MCPAppView
			r.must("GET", r.viewPath(tn, open), nil, &view)
			raw, err := json.Marshal(view)
			require.NoError(t, err)
			assert.Contains(t, string(raw), "new issue", "the view gets the tool's result")
			assert.Contains(t, view.HTML, "<title>Form</title>")
			assert.Contains(t, view.HTML, "Content-Security-Policy")
			assert.Contains(t, view.CSP, "connect-src https://api.tracker.example.com", "the view may call what it declared")
			require.NotNil(t, view.Tool, "a view checks the tool it is told about, and stays blank without a schema")
			assert.Equal(t, "object", view.Tool.InputSchema["type"])
			assert.Contains(t, view.Tool.InputSchema["properties"], "title")

			r.must("POST", r.viewPath(tn, open)+"/tools/call", map[string]any{"name": "submit", "arguments": map[string]any{"title": "Crash"}}, nil)
			require.Len(t, srv.Calls("submit"), 1)
			assert.Equal(t, map[string]any{"title": "Crash"}, srv.Calls("submit")[0].Arguments)
		})
	}
}

func TestViewSentInBase64(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	srv := viewServer(r, mcptest.Options{}, nil)
	encoded := formView
	encoded.AsBlob = true
	srv.AddView(formURI, encoded)
	tracker := r.connect(srv, nil)
	open := tracker.tool("open_form")
	tn := r.say("file an issue", tracker.loads("open_form"), calls(open, nil), says("Fill in the form."))

	var view agent.MCPAppView
	r.must("GET", r.viewPath(tn, open), nil, &view)
	assert.Contains(t, view.HTML, "<title>Form</title>")
}

// A widget is opened long after its turn, when nothing about the server is cached any more.
func TestViewOpenedAfterTheServerRestarted(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	srv := viewServer(r, mcptest.Options{ListChanged: true}, func(c *mcptest.Call) mcptest.Result {
		// Tells the app to forget the tool list it cached.
		c.Notify("notifications/tools/list_changed", map[string]any{})
		return mcptest.Text("The form is open.")
	})
	tracker := r.connect(srv, nil)
	open := tracker.tool("open_form")
	tn := r.say("file an issue", tracker.loads("open_form"), calls(open, nil), says("Fill in the form."))

	srv.EndSessions()

	var view agent.MCPAppView
	r.must("GET", r.viewPath(tn, open), nil, &view)
	assert.Contains(t, view.HTML, "<title>Form</title>")
}

// issueForm is a tool that writes through a form, as GitHub's does: the model's call opens the form
// and is answered as an error so that the model stops, and the form's own call of the same tool
// creates the issue.
func issueForm() mcptest.Tool {
	var created atomic.Int32
	return mcptest.Tool{
		Name: "create", View: formURI,
		InputSchema: args(map[string]any{"title": text("Title"), "_ui_submitted": map[string]any{"type": "boolean"}}, "title"),
		Run: func(c *mcptest.Call) mcptest.Result {
			if c.Arguments["_ui_submitted"] != true {
				return mcptest.Result{Content: mcptest.Text("Waiting for the person.").Content, Structured: map[string]any{"status": "awaiting_user_submission"}, IsError: true}
			}
			if c.Arguments["title"] == "" {
				return mcptest.Failed("a title is needed")
			}
			return mcptest.Text(fmt.Sprintf("created #%d", created.Add(1)))
		},
	}
}

// openView opens a saved view and returns the tool input and result it is sent.
func (r *rig) openView(path string) (input, result string) {
	r.t.Helper()
	var view agent.MCPAppView
	r.must("GET", path, nil, &view)
	return string(view.ToolInput), string(view.ToolResult)
}

// callFromView calls a tool the way a view does.
func (r *rig) callFromView(path, tool string, arguments map[string]any) {
	r.t.Helper()
	r.must("POST", path+"/tools/call", map[string]any{"name": tool, "arguments": arguments}, nil)
}

// A form the person sent, left and came back to shows what it did. It used to come back ready to
// send, and sending it again filed the issue twice (issue #761).
func TestFormThatWasSentIsNotOfferedAgain(t *testing.T) {
	t.Parallel()
	for _, v := range vendors {
		t.Run(v.Name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, v)
			srv := r.server(mcptest.Options{SSE: true}, issueForm())
			srv.AddView(formURI, formView)
			tracker := r.connect(srv, nil)
			create := tracker.tool("create")

			tn := r.say("file an issue", tracker.loads("create"), calls(create, map[string]any{"title": "Crash"}), says("Fill in the form."))
			form := r.viewPath(tn, create)

			input, result := r.openView(form)
			assert.JSONEq(t, `{"title":"Crash"}`, input, "a form nobody has sent opens with what the model filled in")
			assert.Contains(t, result, "awaiting_user_submission")

			r.callFromView(form, "create", map[string]any{"title": "", "_ui_submitted": true})
			_, result = r.openView(form)
			assert.Contains(t, result, "awaiting_user_submission", "a refused form stays, to be corrected and sent again")

			r.callFromView(form, "create", map[string]any{"title": "Crash on save", "_ui_submitted": true})
			r.must("PUT", form+"/model-context", map[string]any{"content": []map[string]any{{"type": "text", "text": "The person filed issue one."}}}, nil)

			// Another copy of the app has nothing of this one's memory.
			input, result = r.anotherInstance().openView(form)
			assert.JSONEq(t, `{"title":"Crash on save","_ui_submitted":true}`, input, "the input is the one the result belongs to")
			assert.Contains(t, result, "created #1")
			assert.NotContains(t, result, "awaiting_user_submission")
			assert.Len(t, srv.Calls("create"), 3, "opening a form calls nothing")

			next := r.say("did it work?", says("Yes."))
			assert.Contains(t, next.rounds[0].Body, "The person filed issue one.", "the model hears what happened in the form")
		})
	}
}

// A view may call its own tool to browse. It opens where the model left it, not where the person
// last looked.
func TestViewThatBrowsesOpensWithTheModelsCall(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	srv := r.server(mcptest.Options{}, mcptest.Tool{
		Name: "board", View: formURI, Annotations: mcptest.ReadOnly(), InputSchema: args(map[string]any{"page": text("Page")}, "page"),
		Run: func(c *mcptest.Call) mcptest.Result { return mcptest.Text("page " + c.Arguments["page"].(string)) },
	})
	srv.AddView(formURI, formView)
	tracker := r.connect(srv, nil)
	board := tracker.tool("board")
	tn := r.say("show me the board", tracker.loads("board"), calls(board, map[string]any{"page": "one"}), says("Here."))
	view := r.viewPath(tn, board)

	r.callFromView(view, "board", map[string]any{"page": "two"})

	require.Len(t, srv.Calls("board"), 2)
	input, result := r.openView(view)
	assert.JSONEq(t, `{"page":"one"}`, input)
	assert.Contains(t, result, "page one")
}
