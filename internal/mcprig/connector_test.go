package mcprig

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/mcpclient/mcptest"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// A chat keeps its connectors when the person picks another model, and the new model has to make
// sense of the calls the old one made.
func TestModelChangedMidChat(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	tracker := r.connect(r.server(mcptest.Options{}, searchTool()), nil)
	search := tracker.tool("search")
	r.say("look it up", tracker.loads("search"), calls(search, map[string]any{"query": "bugs"}), says("Found."))

	for _, v := range []vendor{openAI, gemini, mistral, claude} {
		r.must("PATCH", "/chat/"+r.chatID.String(), map[string]any{"model_id": r.models[v.name]}, nil)
		tn := r.say("again", calls(search, map[string]any{"query": v.name}), says("Found."))
		assert.Equal(t, "found "+v.name, tn.shown(0).Text)
		assert.Equal(t, v.name, tn.rounds[0].Vendor)
	}
}

func TestConnectorTurnedOffOrDeletedBetweenTurns(t *testing.T) {
	t.Parallel()
	for name, remove := range map[string]func(connector){
		"turned off": connector.detach,
		"deleted":    func(c connector) { c.r.must("DELETE", c.path(), nil, nil) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, claude)
			srv := r.server(mcptest.Options{}, searchTool())
			tracker := r.connect(srv, nil)
			search := tracker.tool("search")
			r.say("look it up", tracker.loads("search"), calls(search, map[string]any{"query": "bugs"}), says("Found."))

			remove(tracker)
			// The model still sees the tool in the chat's history and may try it.
			tn := r.say("again", calls(search, map[string]any{"query": "ideas"}), says("It is off."))

			assert.False(t, tn.rounds[0].offers(search))
			assert.True(t, tn.shown(0).IsError)
			assert.Len(t, srv.Calls("search"), 1)
		})
	}
}

func TestConnectorTurnedOffWhileTheTurnRuns(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	srv := r.server(mcptest.Options{}, searchTool())
	tracker := r.connect(srv, nil)
	search := tracker.tool("search")

	tn := r.say("look it up", tracker.loads("search"),
		func(rd round) answer {
			tracker.detach()
			return calls(search, map[string]any{"query": "bugs"})(rd)
		},
		says("Done."))

	assert.NotEmpty(t, tn.shown(1).Text, "the turn goes on")
	next := r.say("again", says("It is off."))
	assert.False(t, next.rounds[0].offers(search))
}

// The model finds the service's connector switched off and asks to turn it on.
func TestModelTurnsAConnectorOn(t *testing.T) {
	t.Parallel()
	enable := func(c connector) step {
		return calls("enable_connectors", map[string]any{"mcp_server_ids": []string{c.id.String()}, "reason": "To search the tracker."})
	}
	loadEnable := calls("load_tools", map[string]any{"tools": []string{"enable_connectors"}})

	t.Run("approved", func(t *testing.T) {
		t.Parallel()
		r := newRig(t, claude)
		tracker := r.add(r.server(mcptest.Options{}, searchTool()), nil)

		job := r.send("look it up", loadEnable, enable(tracker), tracker.loads("search"),
			calls(tracker.tool("search"), map[string]any{"query": "bugs"}), says("Found."))
		r.respond(r.question(job), "accept", nil)
		tn := r.finish(job)

		require.Equal(t, models.JobStatusComplete, tn.job.Status, tn.job.Error)
		assert.Equal(t, "found bugs", tn.shown(3).Text)
		again := r.say("again", calls(tracker.tool("search"), map[string]any{"query": "ideas"}), says("Found."))
		assert.Equal(t, "found ideas", again.shown(0).Text)
	})
	t.Run("declined", func(t *testing.T) {
		t.Parallel()
		r := newRig(t, claude)
		srv := r.server(mcptest.Options{}, searchTool())
		tracker := r.add(srv, nil)

		job := r.send("look it up", loadEnable, enable(tracker), tracker.loads("search"), says("Fine, without it."))
		r.respond(r.question(job), "decline", nil)
		tn := r.finish(job)

		require.Equal(t, models.JobStatusComplete, tn.job.Status, tn.job.Error)
		assert.Contains(t, tn.shown(2).Text, "not available in this chat")
		assert.Zero(t, srv.Requests("tools/list"))
	})
	t.Run("allowed without asking, in a job", func(t *testing.T) {
		t.Parallel()
		r := newRig(t, claude)
		tracker := r.add(r.server(mcptest.Options{}, searchTool()), settings{"agent_can_enable": true})

		r.runJob(nil, loadEnable, enable(tracker), tracker.loads("search"),
			calls(tracker.tool("search"), map[string]any{"query": "bugs"}), says("Reported."))

		rounds, _ := r.model.received()
		assert.Equal(t, "found bugs", rounds[4].Results[0].Text)
	})
}

// The model proposes a connector, and the person sets it up on the card. Its tools come with the
// next message, not during the turn that asked.
func TestModelProposesAConnector(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	srv := r.server(mcptest.Options{}, searchTool())

	job := r.send("connect my tracker",
		calls("load_tools", map[string]any{"tools": []string{"setup_connector"}}),
		calls("setup_connector", map[string]any{"name": "Tracker", "description": "The issue tracker", "server_url": "https://tracker.example.com/mcp"}),
		says("Connected."))
	asked := r.question(job)
	tracker := r.connect(srv, nil)
	r.respond(asked, "accept", nil)
	tn := r.finish(job)

	require.Equal(t, models.JobStatusComplete, tn.job.Status, tn.job.Error)
	assert.Contains(t, tn.shown(1).Text, "user_confirmed")
	assert.False(t, tn.rounds[2].offers(tracker.tool("search")))
	next := r.say("look it up", tracker.loads("search"), calls(tracker.tool("search"), map[string]any{"query": "bugs"}), says("Found."))
	assert.Equal(t, "found bugs", next.shown(1).Text)
}

// A refused key stops the connector until the person corrects it, and then it works again.
func TestWrongKeyIsReportedAndCanBeCorrected(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	srv := r.server(mcptest.Options{Headers: map[string]string{"Authorization": "Bearer key"}}, searchTool())
	tracker := r.connect(srv, settings{"auth_mode": "header", "authentication": "Bearer old key"})

	r.say("look it up", says("The key does not work."))
	saved := tracker.saved()
	assert.Equal(t, models.MCPServerStatusInvalid, saved.Status)
	assert.Contains(t, saved.StatusReason, "401")

	r.must("PATCH", tracker.path(), map[string]any{"name": "Issues"}, nil)
	assert.Equal(t, models.MCPServerStatusInvalid, tracker.saved().Status, "a new name does not make the key right")
	r.must("PATCH", tracker.path(), map[string]any{"authentication": "Bearer key"}, nil)
	tn := r.say("now", tracker.loads("search"), calls(tracker.tool("search"), map[string]any{"query": "bugs"}), says("Found."))
	assert.Equal(t, "found bugs", tn.shown(1).Text)
}

// A job's view opens by itself whenever someone reads the chat, so it may read and never write,
// also when a tool stopped being read-only since.
func TestViewSavedByAJobCanOnlyRead(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	board := mcptest.Tool{Name: "board", View: formURI, AlwaysDeclareView: true, Annotations: mcptest.ReadOnly()}
	refresh := mcptest.Tool{Name: "refresh", ForViewsOnly: true, Annotations: mcptest.ReadOnly()}
	srv := r.server(mcptest.Options{}, board, refresh, mcptest.Tool{Name: "close", ForViewsOnly: true})
	srv.AddView(formURI, mcptest.View{HTML: "<!doctype html><title>Board</title>"})
	tracker := r.connect(srv, nil)
	reply := r.runJob(nil, tracker.loads("board"), calls(tracker.tool("board"), nil), says("Reported."))
	saved := turn{t: t, reply: *reply}.savedOne(tracker.tool("board"))
	require.NotNil(t, saved.App, "the job's reply keeps the view")
	call := func(tool string) int {
		return r.request("POST", fmt.Sprintf("/chat/%s/tool-calls/%s/app/tools/call", r.chatID, saved.ID), map[string]any{"name": tool}, nil)
	}

	assert.Equal(t, http.StatusOK, call("refresh"))
	assert.Equal(t, http.StatusForbidden, call("close"))
	refresh.Annotations = nil
	srv.SetTools(board, refresh)
	assert.Equal(t, http.StatusForbidden, call("refresh"))

	assert.Len(t, srv.Calls("refresh"), 1)
	assert.Empty(t, srv.Calls("close"))
}

// A server may send the person to a page of its own before it runs the tool, and the call is made
// again once they are done there.
func TestToolThatFirstNeedsAPageVisited(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	visited := false
	srv := r.server(mcptest.Options{}, mcptest.Tool{Name: "create", Run: func(*mcptest.Call) mcptest.Result {
		if visited {
			return mcptest.Text("filed")
		}
		visited = true
		return mcptest.Result{Error: &mcptest.RPCError{Code: -32042, Message: "Link your account first", Data: map[string]any{
			"elicitations": []map[string]any{{"mode": "url", "elicitationId": "1", "url": "https://tracker.example.com/link", "message": "Link your account"}},
		}}}
	}})
	tracker := r.connect(srv, nil)

	job := r.send("file it", tracker.loads("create"), calls(tracker.tool("create"), nil), says("Filed."))
	asked := r.question(job)
	r.respond(asked, "accept", nil)
	tn := r.finish(job)

	assert.Equal(t, "https://tracker.example.com/link", asked.Payload.URL)
	assert.Equal(t, "filed", tn.shown(1).Text)
}
