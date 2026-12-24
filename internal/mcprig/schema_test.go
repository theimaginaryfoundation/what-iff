package mcprig

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/mcpclient/mcptest"
)

// The arguments a server's schema asks for, and the ones that are easy to lose on the way.
func TestArgumentsArriveAsTheModelWroteThem(t *testing.T) {
	t.Parallel()
	for _, v := range vendors {
		t.Run(v.name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, v)
			srv := r.server(mcptest.Options{}, mcptest.Tool{Name: "create", InputSchema: args(map[string]any{
				"title":    text("Title"),
				"body":     text("Body, may be empty"),
				"priority": map[string]any{"type": "integer"},
				"draft":    map[string]any{"type": "boolean"},
				"labels":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"fields":   map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}},
			}, "title", "body")})
			tracker := r.connect(srv, nil)
			sent := map[string]any{"title": "Größe <b>", "body": "", "priority": 0.0, "draft": false,
				"labels": []any{"a", "b"}, "fields": map[string]any{"team": "web"}}

			tn := r.say("file it", tracker.loads("create"), calls(tracker.tool("create"), sent), says("Filed."))

			require.Len(t, srv.Calls("create"), 1, "shown: %s", tn.shown(1).Text)
			assert.Equal(t, sent, srv.Calls("create")[0].Arguments)
			fields, _ := tn.rounds[1].tool(tracker.tool("create"))
			assert.NotEqual(t, false, object(object(fields.Schema["properties"])["fields"])["additionalProperties"],
				"a free-form map stays open for the model")
		})
	}
}

func TestRefusedArgumentsLetTheModelTryAgain(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	srv := r.server(mcptest.Options{}, searchTool())
	tracker := r.connect(srv, nil)
	search := tracker.tool("search")

	tn := r.say("look it up", tracker.loads("search"),
		calls(search, map[string]any{"q": "bugs"}),
		calls(search, map[string]any{"query": "bugs"}),
		says("Found."))

	assert.Contains(t, tn.shown(1).Text, "arguments.query is required")
	assert.True(t, tn.shown(1).IsError)
	assert.Equal(t, "found bugs", tn.shown(2).Text)
}
