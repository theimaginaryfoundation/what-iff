package mcprig

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/internal/agent"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/mcpclient/mcptest"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// A token that stops working is renewed in the turn that meets it. None of these scenarios needs the
// sweep to go on, except where they say so.

// tokenIsOld makes the connector's access token one from an hour ago. The app does not renew a token
// it has only just got.
func (c connector) tokenIsOld() {
	c.r.t.Helper()
	c.r.db.MCPServer.UpdateOneID(c.id).SetOauthLastRefreshAt(time.Now().Add(-time.Hour)).ExecX(context.Background())
}

// tokenCancelled has the provider end the connector's access token. Only the server knows.
func (c connector) tokenCancelled(auth *mcptest.AuthServer) {
	c.r.t.Helper()
	c.tokenIsOld()
	auth.ExpireAccessTokens()
}

// tokenRanOut is a token whose stated end passed while the app was asleep.
func (c connector) tokenRanOut(auth *mcptest.AuthServer) {
	c.r.t.Helper()
	c.tokenCancelled(auth)
	c.r.db.MCPServer.UpdateOneID(c.id).SetOauthAccessTokenExpiresAt(time.Now().Add(-time.Minute)).ExecX(context.Background())
}

func (c connector) searches() step {
	return calls(c.tool("search"), map[string]any{"query": "bugs"})
}

func TestTokenThatStopsWorkingBetweenMessages(t *testing.T) {
	t.Parallel()
	for name, stop := range map[string]func(connector, *mcptest.AuthServer){
		"the provider cancelled it": connector.tokenCancelled,
		"it ran out":                connector.tokenRanOut,
	} {
		for tools, listed := range map[string]bool{"with the tools listed before": true, "before the tools were listed": false} {
			t.Run(name+" "+tools, func(t *testing.T) {
				t.Parallel()
				r := newRig(t, claude)
				auth := r.signInServer(mcptest.AuthOptions{ReuseRevokes: true})
				srv := r.server(mcptest.Options{Auth: auth}, searchTool())
				tracker := r.connect(srv, viaSignIn)
				tracker.signIn()
				if listed {
					r.say("get ready", tracker.loads("search"), says("Ready."))
				}
				stop(tracker, auth)

				tn := r.say("look it up", tracker.loads("search"), tracker.searches(), says("Done."))

				assert.Equal(t, "found bugs", tn.shown(1).Text)
				assert.Len(t, srv.Calls("search"), 1)
				assert.Equal(t, 1, auth.Refreshes())
				assert.Equal(t, models.MCPServerStatusActive, tracker.saved().Status)
				assert.Empty(t, tracker.saved().StatusReason)
			})
		}
	}
}

func TestTokenCancelledInTheMiddleOfATurn(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	auth := r.signInServer(mcptest.AuthOptions{ReuseRevokes: true})
	srv := r.server(mcptest.Options{Auth: auth}, searchTool(), mcptest.Tool{Name: "create"}, mcptest.Tool{Name: "close"})
	tracker := r.connect(srv, viaSignIn)
	tracker.signIn()
	tracker.tokenIsOld()

	tn := r.say("file it", tracker.loads("*"), tracker.searches(),
		func(rd round) answer {
			auth.ExpireAccessTokens()
			return calls(tracker.tool("create"), nil)(rd)
		},
		calls(tracker.tool("close"), nil), says("Done."))

	assert.Equal(t, "ok", tn.shown(2).Text)
	assert.Equal(t, "ok", tn.shown(3).Text)
	for _, tool := range []string{"search", "create", "close"} {
		require.Len(t, srv.Calls(tool), 1, tool)
	}
	assert.Equal(t, 1, auth.Refreshes())
	assert.Equal(t, 4, srv.Requests("tools/call"), "only the first call after the end was refused")
	assert.Equal(t, srv.Calls("search")[0].Session, srv.Calls("close")[0].Session, "the turn keeps its session")
}

func TestTokenCancelledTwiceInATurn(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	auth := r.signInServer(mcptest.AuthOptions{ReuseRevokes: true})
	srv := r.server(mcptest.Options{Auth: auth}, searchTool())
	tracker := r.connect(srv, viaSignIn)
	tracker.signIn()
	searchesAfterTheEnd := func(rd round) answer {
		tracker.tokenCancelled(auth)
		return tracker.searches()(rd)
	}

	tn := r.say("look it up", tracker.loads("search"), searchesAfterTheEnd, searchesAfterTheEnd, says("Done."))

	assert.Equal(t, "found bugs", tn.shown(1).Text)
	assert.Equal(t, "found bugs", tn.shown(2).Text)
	assert.Len(t, srv.Calls("search"), 2)
	assert.Equal(t, 2, auth.Refreshes())
}

// The server's question can wait for minutes, and the token may end meanwhile. The tool has started,
// so the answer is sent again and the call is not.
func TestTokenCancelledWhileThePersonIsAsked(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	auth := r.signInServer(mcptest.AuthOptions{ReuseRevokes: true})
	srv := r.server(mcptest.Options{Auth: auth}, askingTool())
	tracker := r.connect(srv, viaSignIn)
	tracker.signIn()

	job := r.send("file it", tracker.loads("create"), calls(tracker.tool("create"), nil), says("Done."))
	asked := r.question(job)
	tracker.tokenCancelled(auth)
	r.respond(asked, "accept", map[string]any{"project": "web"})
	tn := r.finish(job)

	assert.Equal(t, "filed in web", tn.shown(1).Text)
	assert.Len(t, srv.Calls("create"), 1)
	assert.Equal(t, 1, auth.Refreshes())
}

func TestTokenCancelledBeforeAViewIsUsed(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	auth := r.signInServer(mcptest.AuthOptions{ReuseRevokes: true})
	srv := viewServer(r, mcptest.Options{Auth: auth}, nil)
	tracker := r.connect(srv, viaSignIn)
	tracker.signIn()
	open := tracker.tool("open_form")
	tn := r.say("file an issue", tracker.loads("*"), calls(open, map[string]any{"title": "Crash"}), says("Fill in the form."))

	tracker.tokenCancelled(auth)
	var view agent.MCPAppView
	r.must("GET", r.viewPath(tn, open), nil, &view)
	assert.Contains(t, view.HTML, "<title>Form</title>")

	tracker.tokenCancelled(auth)
	r.must("POST", r.viewPath(tn, open)+"/tools/call", map[string]any{"name": "submit", "arguments": map[string]any{"title": "Crash"}}, nil)
	assert.Len(t, srv.Calls("submit"), 1)
	assert.Equal(t, 2, auth.Refreshes())
}

// holdRefreshes keeps the sign-in server from answering a refresh until release is called. begun
// counts the refreshes that wait, or have waited, for it.
func (r *rig) holdRefreshes(auth *mcptest.AuthServer) (begun *atomic.Int32, release func()) {
	begun = &atomic.Int32{}
	held := make(chan struct{})
	release = sync.OnceFunc(func() { close(held) })
	r.t.Cleanup(release)
	auth.Set(func(o *mcptest.AuthOptions) {
		o.OnRefresh = func() {
			begun.Add(1)
			<-held
		}
	})
	return begun, release
}

// A refresh token that works once is sent once, however many turns meet the ended access token.
func TestTwoTurnsMeetTheEndedTokenAtOnce(t *testing.T) {
	t.Parallel()
	for name, twoInstances := range map[string]bool{"in one app": false, "in two app instances": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, claude)
			auth := r.signInServer(mcptest.AuthOptions{ReuseRevokes: true})
			srv := r.server(mcptest.Options{Auth: auth}, searchTool())
			tracker := r.connect(srv, viaSignIn)
			tracker.signIn()
			other := *r
			if twoInstances {
				other = *r.anotherInstance()
			} else {
				other.chatID = r.newChat()
			}
			connector{&other, tracker.id}.attach()
			r.say("get ready", tracker.loads("search"), says("Ready."))
			other.say("get ready", tracker.loads("search"), says("Ready."))
			tracker.tokenCancelled(auth)
			begun, release := r.holdRefreshes(auth)
			refused := srv.Requests("initialize") + 2

			var jobs [2]string
			message := map[string]any{"message": "look it up", "origin": models.MessageOriginUser}
			if twoInstances {
				jobs = [2]string{r.sendMessage(message, tracker.searches(), says("Done.")), other.sendMessage(message, tracker.searches(), says("Done."))}
			} else {
				// One model serves both: each turn makes its call before either is answered.
				jobs = [2]string{r.sendMessage(message, tracker.searches(), tracker.searches(), says("Done."), says("Done.")), other.post(message)}
			}
			r.eventually("both turns to be refused", func() bool { return srv.Requests("initialize") >= refused })
			if twoInstances {
				r.eventually("one turn to wait for the other", func() bool { return r.locks.refused.Load() > 0 || begun.Load() > 1 })
			}
			release()
			r.eventually("both turns to end", func() bool { return r.ended(jobs[0]) && r.ended(jobs[1]) })

			assert.Len(t, srv.Calls("search"), 2)
			assert.Equal(t, 1, auth.Refreshes())
			assert.Equal(t, models.MCPServerStatusActive, tracker.saved().Status)
			r.sweep()
			tracker.tokenCancelled(auth)
			tn := r.say("once more", tracker.searches(), says("Done."))
			assert.Equal(t, "found bugs", tn.shown(0).Text, "the person is still signed in")
		})
	}
}

// The sweep and a turn want a new token at the same moment, in two copies of the app.
func TestSweepAndTurnRenewAtOnce(t *testing.T) {
	t.Parallel()
	for name, sweepFirst := range map[string]bool{"the sweep is first": true, "the turn is first": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, claude)
			auth := r.signInServer(mcptest.AuthOptions{TokenLifetime: 5 * time.Minute, ReuseRevokes: true})
			srv := r.server(mcptest.Options{Auth: auth}, searchTool())
			tracker := r.connect(srv, viaSignIn)
			tracker.signIn()
			other := r.anotherInstance()
			r.say("get ready", tracker.loads("search"), says("Ready."))
			tracker.tokenCancelled(auth)
			auth.Set(func(o *mcptest.AuthOptions) { o.TokenLifetime = time.Hour })
			begun, release := r.holdRefreshes(auth)

			swept := make(chan struct{})
			sweep := func() {
				defer close(swept)
				other.sweep()
			}
			var job string
			if sweepFirst {
				go sweep()
				r.eventually("the refresh to begin", func() bool { return begun.Load() > 0 })
				job = r.send("look it up", tracker.searches(), says("Done."))
			} else {
				job = r.send("look it up", tracker.searches(), says("Done."))
				r.eventually("the refresh to begin", func() bool { return begun.Load() > 0 })
				go sweep()
			}
			r.eventually("the second to wait for the first", func() bool { return r.locks.refused.Load() > 0 || begun.Load() > 1 })
			release()
			tn := r.finish(job)
			<-swept

			assert.Equal(t, "found bugs", tn.shown(0).Text)
			assert.Equal(t, 1, auth.Refreshes())
			assert.Equal(t, models.MCPServerStatusActive, tracker.saved().Status)
		})
	}
}

// The turn goes on without the connector, asks the sign-in server once, and leaves the rest to the
// sweep.
func TestTokenStopsWorkingWhileTheSignInServerIsDown(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	auth := r.signInServer(mcptest.AuthOptions{ReuseRevokes: true})
	tracker := r.connect(r.server(mcptest.Options{Auth: auth}, searchTool()), viaSignIn)
	tracker.signIn()
	tracker.tokenCancelled(auth)
	auth.Set(func(o *mcptest.AuthOptions) { o.Down = true })

	for range 3 {
		r.say("are you there?", says("Yes."))
		assert.Equal(t, 1, auth.Refreshes())
		assert.Equal(t, models.MCPServerStatusRefreshError, tracker.saved().Status)
		assert.Contains(t, tracker.saved().StatusReason, "Temporary problem", "the reason says what is wrong")
	}
	r.sweep()
	assert.Equal(t, 1, auth.Refreshes(), "the sweep keeps to the pause as well")

	auth.Set(func(o *mcptest.AuthOptions) { o.Down = false })
	r.sweepWhenDue()
	tn := r.say("look it up", tracker.loads("search"), tracker.searches(), says("Done."))
	assert.Equal(t, "found bugs", tn.shown(1).Text)
	assert.Equal(t, models.MCPServerStatusActive, tracker.saved().Status)
}

func TestTokenStopsWorkingAndTheRefreshIsRefused(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	auth := r.signInServer(mcptest.AuthOptions{RefuseRefresh: true})
	tracker := r.connect(r.server(mcptest.Options{Auth: auth}, searchTool()), viaSignIn)
	tracker.signIn()
	r.say("get ready", tracker.loads("search"), says("Ready."))
	tracker.tokenCancelled(auth)

	tn := r.say("look it up", tracker.searches(), tracker.searches(), says("I can't."))
	assert.Contains(t, tn.shown(0).Text, "401")
	assert.True(t, tn.shown(1).IsError)
	r.say("and now?", says("No."))
	assert.Equal(t, 1, auth.Refreshes(), "a turn does not use up the sign-in's chances")
	assert.Equal(t, models.MCPServerStatusRefreshError, tracker.saved().Status)
	assert.Contains(t, tracker.saved().StatusReason, "refused to renew")

	for range maxFailures {
		r.sweep()
	}
	assert.Equal(t, maxFailures, auth.Refreshes())
	assert.Equal(t, models.MCPServerStatusInvalid, tracker.saved().Status)
	assert.Contains(t, tracker.saved().StatusReason, "Reauthenticate")
}

// A turn that began before the token ended knows the connector as healthy, and has only a saved list
// of its tools to show for that. The connector must not look healthy to the sweep because of it.
func TestSlowTurnDoesNotHideAFailedRenewal(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	auth := r.signInServer(mcptest.AuthOptions{})
	slow := r.server(mcptest.Options{}, mcptest.Tool{Name: "export"})
	other := *r
	other.chatID = r.newChat()
	// Tools are listed from the newest connector to the oldest, so the tracker's before the slow one's.
	connector{&other, r.add(slow, nil).id}.attach()
	tracker := r.connect(r.server(mcptest.Options{Auth: auth}, searchTool()), viaSignIn)
	connector{&other, tracker.id}.attach()
	tracker.signIn()
	r.say("get ready", tracker.loads("search"), says("Ready."))
	auth.Set(func(o *mcptest.AuthOptions) { o.Down = true })
	tracker.tokenCancelled(auth)

	held := make(chan struct{})
	release := sync.OnceFunc(func() { close(held) })
	t.Cleanup(release)
	slow.Intercept(func(http.ResponseWriter, *http.Request, mcptest.Message) bool {
		<-held
		return false
	})
	message := map[string]any{"message": "look it up", "origin": models.MessageOriginUser}
	slowTurn := other.sendMessage(message, tracker.searches(), says("I can't."), says("Done."))
	r.eventually("the other turn to wait for its slow connector", func() bool { return slow.Requests("initialize") > 0 })
	quickTurn := r.post(message)
	r.eventually("the quick turn to end", func() bool { return r.ended(quickTurn) })
	require.Equal(t, models.MCPServerStatusRefreshError, tracker.saved().Status)
	release()
	r.eventually("the slow turn to end", func() bool { return r.ended(slowTurn) })

	assert.Equal(t, models.MCPServerStatusRefreshError, tracker.saved().Status)
	auth.Set(func(o *mcptest.AuthOptions) { o.Down = false })
	r.sweepWhenDue()
	tn := r.say("look it up", tracker.searches(), says("Done."))
	assert.Equal(t, "found bugs", tn.shown(0).Text)
}

// The sign-in server goes on handing out tokens that the MCP server refuses.
func TestServerThatRefusesEveryTokenIsNotAskedWithNewOnesForever(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	auth := r.signInServer(mcptest.AuthOptions{})
	srv := r.server(mcptest.Options{Auth: auth}, searchTool())
	tracker := r.connect(srv, viaSignIn)
	tracker.signIn()
	tracker.tokenIsOld()
	srv.Intercept(func(w http.ResponseWriter, _ *http.Request, _ mcptest.Message) bool {
		w.WriteHeader(http.StatusUnauthorized)
		return true
	})

	for range 3 {
		r.say("are you there?", says("Yes."))
	}
	assert.Equal(t, 1, auth.Refreshes())
	r.sweep()
	r.say("and now?", says("Yes."))

	assert.Equal(t, models.MCPServerStatusInvalid, tracker.saved().Status, "only the person can help")
	assert.Contains(t, tracker.saved().StatusReason, "401")
	r.sweep()
	r.say("still?", says("Yes."))
	assert.Equal(t, 2, auth.Refreshes())
}

// refusesDelete makes the server answer 401 for its delete tool, whatever the token.
func refusesDelete(srv *mcptest.Server) {
	srv.Intercept(func(w http.ResponseWriter, _ *http.Request, msg mcptest.Message) bool {
		var params struct {
			Name string `json:"name"`
		}
		if msg.Method != "tools/call" || json.Unmarshal(msg.Params, &params) != nil || params.Name != "delete" {
			return false
		}
		w.WriteHeader(http.StatusUnauthorized)
		return true
	})
}

// A server may answer 401 for a tool the account has no right to. The rest works, so the token is
// not the problem.
func TestToolThatIsAlwaysRefused(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	auth := r.signInServer(mcptest.AuthOptions{ReuseRevokes: true})
	srv := r.server(mcptest.Options{Auth: auth}, searchTool(), mcptest.Tool{Name: "delete"})
	tracker := r.connect(srv, viaSignIn)
	tracker.signIn()
	tracker.tokenIsOld()
	refusesDelete(srv)
	remove := calls(tracker.tool("delete"), nil)

	tn := r.say("delete it", tracker.loads("*"), remove, remove, tracker.searches(), remove, says("I can't."))
	r.say("try again", remove, says("I can't."))

	assert.Contains(t, tn.shown(1).Text, "401")
	assert.Equal(t, "found bugs", tn.shown(3).Text)
	assert.Equal(t, 1, auth.Refreshes())
	assert.Equal(t, models.MCPServerStatusActive, tracker.saved().Status)
}

// The refresh token no longer works, which only the refused tool brings to light. The access token
// has no end and still does, so the next turn finds the connector healthy and the sweep lets it be.
func TestRefusedToolDoesNotEndASignInThatStillWorks(t *testing.T) {
	t.Parallel()
	for name, usesAnother := range map[string]bool{"the turn ends there": false, "the turn goes on with another tool": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, claude)
			auth := r.signInServer(mcptest.AuthOptions{RefuseRefresh: true, NoExpiresIn: true})
			srv := r.server(mcptest.Options{Auth: auth}, searchTool(), mcptest.Tool{Name: "delete"})
			tracker := r.connect(srv, viaSignIn)
			tracker.signIn()
			tracker.tokenIsOld()
			refusesDelete(srv)

			first := []step{tracker.loads("*"), calls(tracker.tool("delete"), nil)}
			if usesAnother {
				first = append(first, tracker.searches())
			}
			r.say("delete it", append(first, says("I can't."))...)
			for range maxFailures {
				tn := r.say("look it up", tracker.searches(), says("Done."))
				assert.Equal(t, "found bugs", tn.shown(0).Text)
				assert.Equal(t, models.MCPServerStatusActive, tracker.saved().Status)
				r.sweep()
			}
			assert.Equal(t, 1, auth.Refreshes())
		})
	}
}

// Stopping ends the turn at once, and the refresh token already spent still brings its new one.
func TestPersonStopsTheTurnDuringARenewal(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	auth := r.signInServer(mcptest.AuthOptions{ReuseRevokes: true})
	srv := r.server(mcptest.Options{Auth: auth}, searchTool())
	tracker := r.connect(srv, viaSignIn)
	tracker.signIn()
	r.say("get ready", tracker.loads("search"), says("Ready."))
	tracker.tokenCancelled(auth)
	begun, release := r.holdRefreshes(auth)

	job := r.send("look it up", tracker.searches())
	r.eventually("the refresh to begin", func() bool { return begun.Load() > 0 })
	r.must("POST", "/job/"+job+"/cancel", nil, nil)
	assert.Equal(t, models.JobStatusCancelled, r.finish(job).job.Status)
	release()
	r.eventually("the new tokens to be saved", func() bool { return time.Since(*tracker.saved().OAuthLastRefreshAt) < time.Minute })

	tn := r.say("look it up after all", tracker.searches(), says("Done."))
	assert.Equal(t, "found bugs", tn.shown(0).Text)
	assert.Len(t, srv.Calls("search"), 1)
	assert.Equal(t, 1, auth.Refreshes())
}

// The refusal came from the old address, so it says nothing about the connector as it is now.
func TestPersonMovesTheConnectorDuringARenewal(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	auth := r.signInServer(mcptest.AuthOptions{ReuseRevokes: true})
	next := r.server(mcptest.Options{Auth: auth}, searchTool())
	tracker := r.connect(r.server(mcptest.Options{Auth: auth}, searchTool()), viaSignIn)
	tracker.signIn()
	tracker.tokenCancelled(auth)
	begun, release := r.holdRefreshes(auth)

	job := r.send("are you there?", says("Yes."))
	r.eventually("the refresh to begin", func() bool { return begun.Load() > 0 })
	r.must("PATCH", tracker.path(), map[string]any{"server_url": next.URL}, nil)
	tracker.signIn()
	release()
	assert.Equal(t, models.JobStatusComplete, r.finish(job).job.Status)

	assert.Equal(t, models.MCPServerStatusActive, tracker.saved().Status, tracker.saved().StatusReason)
	tn := r.say("look it up", tracker.loads("search"), tracker.searches(), says("Done."))
	assert.Equal(t, "found bugs", tn.shown(1).Text)
}

func TestPersonSignsInAgainDuringARenewal(t *testing.T) {
	t.Parallel()
	for name, refused := range map[string]bool{"the refresh works": false, "the refresh is refused": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, claude)
			auth := r.signInServer(mcptest.AuthOptions{RefuseRefresh: refused})
			tracker := r.connect(r.server(mcptest.Options{Auth: auth}, searchTool()), viaSignIn)
			tracker.signIn()
			r.say("get ready", tracker.loads("search"), says("Ready."))
			tracker.tokenCancelled(auth)
			auth.Set(func(o *mcptest.AuthOptions) {
				o.OnRefresh = func() {
					auth.Set(func(o *mcptest.AuthOptions) { o.OnRefresh = nil })
					tracker.signIn()
				}
			})

			tn := r.say("look it up", tracker.searches(), says("Done."))

			assert.Equal(t, "found bugs", tn.shown(0).Text)
			saved := tracker.saved()
			assert.True(t, saved.OAuthLastRefreshAt.Equal(*saved.OAuthAuthenticatedAt), "the refresh replaced the new sign-in's tokens")
			assert.Equal(t, models.MCPServerStatusActive, saved.Status, saved.StatusReason)
			assert.Zero(t, saved.OAuthRefreshFailCount)
		})
	}
}

// A new token carries the old scopes, so the request for more access stands, whether or not the
// renewal works.
func TestRenewalKeepsTheRequestForMoreAccess(t *testing.T) {
	t.Parallel()
	for name, down := range map[string]bool{"the refresh works": false, "the sign-in server is down": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, claude)
			auth := r.signInServer(mcptest.AuthOptions{Scopes: []string{"read", "write"}})
			srv := r.server(mcptest.Options{Auth: auth, ListScope: "read"}, searchTool(), mcptest.Tool{Name: "create", Scope: "write"})
			tracker := r.connect(srv, viaSignIn)
			tracker.signIn()
			r.say("file it", tracker.loads("*"), calls(tracker.tool("create"), nil), says("Reconnect the tracker."))
			asked := tracker.saved()
			require.Equal(t, models.MCPServerStatusNeedsMoreAccess, asked.Status)
			tracker.tokenCancelled(auth)
			auth.Set(func(o *mcptest.AuthOptions) { o.Down = down })
			restarted := r.anotherInstance() // which has to list the tools again
			connector{restarted, tracker.id}.attach()

			restarted.say("are you there?", says("Yes."))
			restarted.say("still?", says("Yes."))

			assert.Equal(t, 1, auth.Refreshes())
			assert.Equal(t, models.MCPServerStatusNeedsMoreAccess, tracker.saved().Status)
			assert.Equal(t, asked.StatusReason, tracker.saved().StatusReason)
		})
	}
}

// The settings page's test renews the saved connector's token too. A test of settings that are not
// saved spends nothing that belongs to the saved ones.
func TestConnectionTestAfterTheTokenEnded(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	auth := r.signInServer(mcptest.AuthOptions{ReuseRevokes: true})
	tracker := r.connect(r.server(mcptest.Options{Auth: auth}, searchTool()), viaSignIn)
	tracker.signIn()
	tracker.tokenCancelled(auth)

	assert.False(t, tracker.test(map[string]any{"custom_headers": []map[string]any{{"name": "X-Workspace", "value": "web"}}}))
	assert.Zero(t, auth.Refreshes())

	assert.True(t, tracker.test(nil))
	assert.Equal(t, 1, auth.Refreshes())
	assert.Equal(t, models.MCPServerStatusActive, tracker.saved().Status)
}

// The test says what to do about an ended token: wait only where something will renew it.
func TestConnectionTestSaysWhetherTheTokenIsRenewed(t *testing.T) {
	t.Parallel()
	for status, advice := range map[string]string{
		models.MCPServerStatusRefreshError: "requested automatically",
		models.MCPServerStatusInvalid:      "reauthenticate",
		models.MCPServerStatusDisabled:     "reauthenticate",
	} {
		t.Run(status, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, claude)
			auth := r.signInServer(mcptest.AuthOptions{RefuseRefresh: true})
			tracker := r.connect(r.server(mcptest.Options{Auth: auth}, searchTool()), viaSignIn)
			tracker.signIn()
			tracker.tokenRanOut(auth)
			r.db.MCPServer.UpdateOneID(tracker.id).SetStatus(status).ExecX(context.Background())

			passed, message := tracker.testSays(nil)

			assert.False(t, passed)
			assert.Contains(t, message, advice)
			assert.Zero(t, auth.Refreshes())
		})
	}
}
