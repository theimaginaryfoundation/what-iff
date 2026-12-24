package mcprig

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/mcpclient/mcptest"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

func searchTool() mcptest.Tool {
	return mcptest.Tool{
		Name: "search", Description: "Search the tracker.", Annotations: mcptest.ReadOnly(),
		InputSchema: args(map[string]any{"query": text("What to look for")}, "query"),
		Run: func(c *mcptest.Call) mcptest.Result {
			return mcptest.Text("found " + c.Arguments["query"].(string))
		},
	}
}

// A model can make several calls in one answer, and a vendor refuses the next request when the
// result of one of them is missing.
func TestTwoCallsInOneAnswer(t *testing.T) {
	t.Parallel()
	for _, v := range vendors {
		t.Run(v.name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, v)
			srv := r.server(mcptest.Options{}, searchTool())
			tracker := r.connect(srv, nil)
			search := tracker.tool("search")

			tn := r.say("look up both", tracker.loads("search"),
				callsEach(newCall(search, map[string]any{"query": "bugs"}), newCall(search, map[string]any{"query": "ideas"})),
				says("Found both."))

			require.Len(t, tn.rounds[2].Results, 2)
			assert.Equal(t, "found bugs", tn.rounds[2].Results[0].Text)
			assert.Equal(t, "found ideas", tn.rounds[2].Results[1].Text)
			assert.Len(t, srv.Calls("search"), 2)
			assert.Len(t, tn.saved(search), 2)
		})
	}
}

// The whole path a connector's tool takes, through each vendor's API: sign in, load the tool, call
// it, show the model the result, save it, and use the tool again in the next turn without loading it.
func TestConnectorToolWorksThroughEveryVendor(t *testing.T) {
	t.Parallel()
	for _, v := range vendors {
		t.Run(v.name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, v)
			auth := r.signInServer(mcptest.AuthOptions{Scopes: []string{"read"}})
			srv := r.server(mcptest.Options{Auth: auth, ListScope: "read"}, searchTool())
			tracker := r.connect(srv, settings{"auth_mode": "oauth", "oauth_auto": true})
			tracker.signIn()
			search := tracker.tool("search")

			first := r.say("look it up",
				tracker.loads("search"),
				calls(search, map[string]any{"query": "bugs"}),
				says("There is one bug."))

			assert.False(t, first.rounds[0].offers(search), "a tool costs nothing until it is loaded")
			assert.True(t, first.rounds[1].offers(search), "a tool loaded in a turn can be called in that turn")
			assert.Equal(t, "found bugs", first.shown(1).Text)
			assert.Equal(t, "There is one bug.", first.reply.Message)
			saved := first.savedOne(search)
			assert.Equal(t, "found bugs", saved.ToolOutput)
			assert.Empty(t, saved.ToolError)
			assert.JSONEq(t, `{"query":"bugs"}`, saved.ToolInput)

			second := r.say("and again", calls(search, map[string]any{"query": "ideas"}), says("None."))

			assert.True(t, second.rounds[0].offers(search), "a loaded tool stays loaded in the chat")
			assert.Equal(t, "found ideas", second.shown(0).Text)
			require.Len(t, srv.Calls("search"), 2)
			assert.NotEqual(t, srv.Calls("search")[0].Session, srv.Calls("search")[1].Session, "each turn has its own session")
			assert.Equal(t, models.MCPServerStatusActive, tracker.saved().Status)
			assert.Equal(t, 1, tracker.saved().ToolCount)
		})
	}
}
