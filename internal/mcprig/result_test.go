package mcprig

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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
		t.Run(v.name, func(t *testing.T) {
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
