package mcprig

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/mcpclient/mcptest"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// Every way a server may speak the protocol, with the same short turn over each.
func TestServersThatSpeakTheProtocolDifferently(t *testing.T) {
	t.Parallel()
	for name, opts := range map[string]mcptest.Options{
		"JSON replies":          {},
		"event stream replies":  {SSE: true},
		"streamed with CR LF":   {SSE: true, CRLF: true},
		"no sessions":           {Stateless: true},
		"no sessions, streamed": {Stateless: true, SSE: true},
		"version 2025-06-18":    {Versions: []string{mcptest.Version20250618}},
		"version 2025-03-26":    {Versions: []string{mcptest.Version20250326}, SSE: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, claude)
			srv := r.server(opts, searchTool())
			tracker := r.connect(srv, nil)
			search := tracker.tool("search")

			first := r.say("look it up", tracker.loads("search"), calls(search, map[string]any{"query": "bugs"}), says("Done."))
			// The tool list now comes from the cache, so this turn's call is the first thing the
			// server hears from it.
			second := r.say("again", calls(search, map[string]any{"query": "ideas"}), says("Done."))

			assert.Equal(t, "found bugs", first.shown(1).Text)
			assert.Equal(t, "found ideas", second.shown(0).Text)
			assert.Len(t, srv.Calls("search"), 2)
		})
	}
}

func numbered(n int) []mcptest.Tool {
	tools := make([]mcptest.Tool, n)
	for i := range tools {
		tools[i] = mcptest.Tool{Name: fmt.Sprintf("tool_%04d", i), Run: func(*mcptest.Call) mcptest.Result { return mcptest.Text("ran") }}
	}
	return tools
}

func TestToolOnTheLastPageCanBeUsed(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	tracker := r.connect(r.server(mcptest.Options{PageSize: 10}, numbered(35)...), nil)

	tn := r.say("use the last one", tracker.loads("tool_0034"), calls(tracker.tool("tool_0034"), nil), says("Done."))

	assert.Equal(t, "ran", tn.shown(1).Text)
	assert.Equal(t, 35, tracker.saved().ToolCount)
}

func TestServerWithMoreToolsThanCanBeUsedSaysSo(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	tracker := r.connect(r.server(mcptest.Options{PageSize: 200}, numbered(1100)...), nil)

	tn := r.say("use one", tracker.loads("tool_0999"), calls(tracker.tool("tool_0999"), nil), says("Done."))

	assert.Equal(t, "ran", tn.shown(1).Text)
	saved := tracker.saved()
	assert.Equal(t, models.MCPServerStatusActive, saved.Status)
	assert.Contains(t, saved.StatusReason, "only the first 1000 are offered")
}

func TestServerRestartedBetweenTurns(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	srv := r.server(mcptest.Options{}, searchTool())
	tracker := r.connect(srv, nil)
	search := tracker.tool("search")
	r.say("look it up", tracker.loads("search"), calls(search, map[string]any{"query": "bugs"}), says("Done."))

	srv.EndSessions()
	tn := r.say("again", calls(search, map[string]any{"query": "ideas"}), says("Done."))

	assert.Equal(t, "found ideas", tn.shown(0).Text)
}

// A server that forgets the session answers 404, and the call has to be made again in a new session.
// The refused call never ran, so the tool still runs once per call.
func TestSessionEndsBetweenTwoCallsOfOneTurn(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	srv := r.server(mcptest.Options{}, searchTool())
	tracker := r.connect(srv, nil)
	search := tracker.tool("search")

	tn := r.say("look twice",
		tracker.loads("search"),
		calls(search, map[string]any{"query": "bugs"}),
		func(rd round) answer {
			srv.EndSessions()
			return calls(search, map[string]any{"query": "ideas"})(rd)
		},
		says("Done."))

	assert.Equal(t, "found ideas", tn.shown(2).Text)
	require.Len(t, srv.Calls("search"), 2)
	assert.NotEqual(t, srv.Calls("search")[0].Session, srv.Calls("search")[1].Session)
}

// A server can say mid-call that its tools changed. The next listing must show the change, also when
// the server ended the session since.
func TestToolListChangesDuringATurn(t *testing.T) {
	t.Parallel()
	for name, sessionEnds := range map[string]bool{"in the same session": false, "after the session ended": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, claude)
			renamed := mcptest.Tool{Name: "search_project", Run: func(*mcptest.Call) mcptest.Result { return mcptest.Text("searched the project") }}
			open := mcptest.Tool{Name: "open_project", Run: func(c *mcptest.Call) mcptest.Result {
				c.ToolListChanged(renamed)
				return mcptest.Text("opened")
			}}
			srv := r.server(mcptest.Options{ListChanged: true}, open)
			tracker := r.connect(srv, nil)

			tn := r.say("open the project",
				tracker.loads("open_project"),
				calls(tracker.tool("open_project"), nil),
				func(rd round) answer {
					if sessionEnds {
						srv.EndSessions()
					}
					return tracker.loads("search_project")(rd)
				},
				says("Opened."))

			assert.Equal(t, "opened", tn.shown(1).Text)
			assert.Contains(t, tn.shown(2).Text, `"loaded":["`+tracker.tool("search_project")+`"]`)

			next := r.say("search it", calls(tracker.tool("search_project"), nil), says("Done."))
			assert.Equal(t, "searched the project", next.shown(0).Text)
		})
	}
}

// A connection that drops after the request was sent may have run the tool, so the call must not be
// repeated: creating the same issue twice is worse than an error the model can look into.
func TestDroppedConnectionIsNotRepeated(t *testing.T) {
	t.Parallel()
	for _, v := range vendors {
		t.Run(v.Name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, v)
			srv := r.server(mcptest.Options{}, mcptest.Tool{Name: "create", Run: (*mcptest.Call).Drop})
			tracker := r.connect(srv, nil)
			create := tracker.tool("create")

			tn := r.say("file it", tracker.loads("create"), calls(create, nil), says("It may not have worked."))

			assert.Len(t, srv.Calls("create"), 1)
			assert.NotEmpty(t, tn.savedOne(create).ToolError)
			assert.NotEmpty(t, tn.shown(1).Text, "the model is told the call failed")
		})
	}
}

// A tool may take longer than any other request is given: the MCP client's timeout is not for tool
// calls.
func TestToolThatTakesLongerThanTheRequestTimeout(t *testing.T) {
	t.Parallel()
	const timeout = 3 * time.Second
	for name, opts := range map[string]mcptest.Options{"JSON reply": {}, "event stream reply": {SSE: true}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRigWithTimeout(t, claude, timeout)
			srv := r.server(opts, mcptest.Tool{Name: "export", Run: func(*mcptest.Call) mcptest.Result {
				time.Sleep(timeout + time.Second)
				return mcptest.Text("exported")
			}})
			tracker := r.connect(srv, nil)

			tn := r.say("export it all", tracker.loads("export"), calls(tracker.tool("export"), nil), says("Done."))

			assert.Equal(t, "exported", tn.shown(1).Text)
		})
	}
}

// A server may check mid-call that the client is still there.
func TestServerPingsDuringACall(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	srv := r.server(mcptest.Options{}, mcptest.Tool{Name: "export", Run: func(c *mcptest.Call) mcptest.Result {
		c.Ping()
		return mcptest.Text("exported")
	}})
	tracker := r.connect(srv, nil)

	tn := r.say("export it all", tracker.loads("export"), calls(tracker.tool("export"), nil), says("Done."))

	assert.Equal(t, "exported", tn.shown(1).Text)
}

// A server that pings while it lists its tools, and then does not want the answer, has a passing
// problem. Only the person can bring back a connector marked invalid, so it must not become one.
func TestServerThatRefusesTheAnswerToItsPing(t *testing.T) {
	t.Parallel()
	for _, status := range []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			t.Parallel()
			r := newRig(t, claude)
			srv := r.server(mcptest.Options{Headers: map[string]string{"Authorization": "Bearer key"}}, searchTool())
			tracker := r.connect(srv, settings{"auth_mode": "header", "authentication": "Bearer key"})
			srv.Intercept(func(w http.ResponseWriter, _ *http.Request, msg mcptest.Message) bool {
				switch msg.Method {
				case "tools/list":
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = fmt.Fprint(w, "data: {\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"ping\"}\n\n")
				case "": // the answer
					w.WriteHeader(status)
				default:
					return false
				}
				return true
			})

			r.say("are you there?", says("Yes."))
			assert.Equal(t, models.MCPServerStatusRefreshError, tracker.saved().Status)
			assert.Contains(t, tracker.saved().StatusReason, "refused our answer")

			srv.Intercept(nil)
			tn := r.say("look it up", tracker.loads("search"), tracker.searches(), says("Done."))
			assert.Equal(t, "found bugs", tn.shown(1).Text)
		})
	}
}

func TestServerErrorIsShownToTheModelAndTheTurnGoesOn(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	srv := r.server(mcptest.Options{}, searchTool())
	tracker := r.connect(srv, nil)
	search := tracker.tool("search")
	srv.Intercept(func(w http.ResponseWriter, _ *http.Request, msg mcptest.Message) bool {
		if msg.Method != "tools/call" {
			return false
		}
		http.Error(w, "tracker is down for maintenance", http.StatusBadGateway)
		return true
	})

	tn := r.say("look it up", tracker.loads("search"), calls(search, map[string]any{"query": "bugs"}), says("It is down."))

	assert.Contains(t, tn.shown(1).Text, "down for maintenance")
	assert.True(t, tn.shown(1).IsError)
	assert.Contains(t, tn.savedOne(search).ToolError, "502")
	assert.Equal(t, 1, srv.Requests("tools/call"))
}

func TestServerThatIsDownLeavesTheChatWorking(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	srv := r.server(mcptest.Options{}, searchTool())
	tracker := r.connect(srv, nil)
	srv.Intercept(func(w http.ResponseWriter, _ *http.Request, _ mcptest.Message) bool {
		mcptest.Drop(w)
		return true
	})

	tn := r.say("hello", says("Hi."))

	assert.Equal(t, "Hi.", tn.reply.Message)
	assert.Equal(t, models.MCPServerStatusRefreshError, tracker.saved().Status, "a passing failure is retried, not final")

	srv.Intercept(nil)
	r.say("back?", tracker.loads("search"), says("Yes."))
	assert.Equal(t, models.MCPServerStatusActive, tracker.saved().Status)
}
