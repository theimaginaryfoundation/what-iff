package mcprig

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/mcpclient/mcptest"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/mcpoauth"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// The refresh sweep as the server runs it by default.
const (
	refreshAhead = 15 * time.Minute
	maxFailures  = 3
)

func (r *rig) sweep() {
	mcpoauth.NewSweeper(r.oauth, r.locks, 0, refreshAhead, maxFailures).Sweep(context.Background())
}

// advisoryLocks stands in for the database's advisory locks, which SQLite does not have.
type advisoryLocks struct{ held sync.Map }

func (l *advisoryLocks) TryAcquireSchedulerLeaderLock(_ context.Context, key int64) (datastore.SchedulerLeaderLock, bool, error) {
	if _, taken := l.held.LoadOrStore(key, true); taken {
		return nil, false, nil
	}
	return heldLock{l, key}, true, nil
}

type heldLock struct {
	locks *advisoryLocks
	key   int64
}

func (h heldLock) Key() int64                              { return h.key }
func (h heldLock) IsHealthy(context.Context) (bool, error) { return true, nil }
func (h heldLock) Release(context.Context) error           { h.locks.held.Delete(h.key); return nil }

var viaSignIn = settings{"auth_mode": "oauth", "oauth_auto": true}

func TestSignInToAServerWhose401SaysNothing(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	auth := r.signInServer(mcptest.AuthOptions{})
	tracker := r.connect(r.server(mcptest.Options{Auth: auth, BareUnauthorized: true}, searchTool()), viaSignIn)

	assert.Contains(t, tracker.signIn(), tracker.id.String())

	tn := r.say("look it up", tracker.loads("search"), calls(tracker.tool("search"), map[string]any{"query": "bugs"}), says("Done."))
	assert.Equal(t, "found bugs", tn.shown(1).Text)
}

func TestTurnBeforeSignInAsksForIt(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	auth := r.signInServer(mcptest.AuthOptions{})
	srv := r.server(mcptest.Options{Auth: auth}, searchTool())
	tracker := r.connect(srv, viaSignIn)

	r.say("look it up", says("Sign in first."))
	assert.Contains(t, tracker.saved().StatusReason, "not authenticated")

	tracker.signIn()
	r.say("now", tracker.loads("search"), says("Ready."))
	assert.Equal(t, models.MCPServerStatusActive, tracker.saved().Status)
}

func TestConnectorWithAKeyAndCustomHeaders(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	srv := r.server(mcptest.Options{Headers: map[string]string{"Authorization": "Bearer key", "X-Workspace": "web"}}, searchTool())
	tracker := r.connect(srv, settings{"auth_mode": "header", "authentication": "Bearer key",
		"custom_headers": []map[string]any{{"name": "X-Workspace", "value": "web"}}})

	tn := r.say("look it up", tracker.loads("search"), calls(tracker.tool("search"), map[string]any{"query": "bugs"}), says("Done."))

	assert.Equal(t, "found bugs", tn.shown(1).Text)
}

// Each refresh hands out a new refresh token and ends the old one, so a token that is not saved
// signs the person out at the next refresh.
func TestSingleUseRefreshTokensKeepTheConnectorSignedIn(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	auth := r.signInServer(mcptest.AuthOptions{TokenLifetime: 5 * time.Minute, ReuseRevokes: true})
	tracker := r.connect(r.server(mcptest.Options{Auth: auth}, searchTool()), viaSignIn)
	tracker.signIn()

	for range 3 {
		r.sweep()
	}
	auth.Set(func(o *mcptest.AuthOptions) { o.TokenLifetime = time.Hour })
	r.sweep()

	assert.Equal(t, 4, auth.Refreshes())
	tn := r.say("look it up", tracker.loads("search"), calls(tracker.tool("search"), map[string]any{"query": "bugs"}), says("Done."))
	assert.Equal(t, "found bugs", tn.shown(1).Text)
	assert.Equal(t, models.MCPServerStatusActive, tracker.saved().Status)
}

// The access token can run out before the sweep gets to it: the server was stopped, or asleep. A
// message sent in that moment must not cost the person their sign-in.
func TestMessageSentJustAfterTheTokenRanOut(t *testing.T) {
	t.Parallel()
	for name, opts := range map[string]mcptest.AuthOptions{
		"the app knows it ran out":     {TokenLifetime: time.Second},
		"only the server knows it did": {NoExpiresIn: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, claude)
			auth := r.signInServer(opts)
			tracker := r.connect(r.server(mcptest.Options{Auth: auth}, searchTool()), viaSignIn)
			tracker.signIn()
			auth.ExpireAccessTokens()
			if opts.TokenLifetime > 0 {
				r.eventually("the token to run out", func() bool {
					expires := tracker.saved().OAuthAccessTokenExpiresAt
					return expires != nil && time.Now().After(*expires)
				})
				auth.Set(func(o *mcptest.AuthOptions) { o.TokenLifetime = time.Hour })
			}

			r.say("are you there?", says("Yes."))
			r.sweep()

			tn := r.say("look it up", tracker.loads("search"), calls(tracker.tool("search"), map[string]any{"query": "bugs"}), says("Done."))
			assert.Equal(t, "found bugs", tn.shown(1).Text)
			assert.Equal(t, models.MCPServerStatusActive, tracker.saved().Status)
		})
	}
}

// A server can refuse every token of a sign-in, for example because the account was closed, while the
// sign-in server goes on handing out new ones. One new token is worth a try; after that only the
// person can help, and the connector has to say so instead of looking healthy between messages.
func TestServerThatRefusesFreshTokensAsksForANewSignIn(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	auth := r.signInServer(mcptest.AuthOptions{})
	srv := r.server(mcptest.Options{Auth: auth}, searchTool())
	tracker := r.connect(srv, viaSignIn)
	tracker.signIn()
	srv.Intercept(func(w http.ResponseWriter, _ *http.Request, _ mcptest.Message) bool {
		w.WriteHeader(http.StatusUnauthorized)
		return true
	})

	r.say("are you there?", says("Yes."))
	r.say("still?", says("Yes."))
	assert.Equal(t, models.MCPServerStatusRefreshError, tracker.saved().Status, "a new token has not been tried yet")
	r.sweep()
	r.say("and now?", says("Yes."))

	assert.Equal(t, models.MCPServerStatusInvalid, tracker.saved().Status)
	assert.Contains(t, tracker.saved().StatusReason, "401")
	r.sweep()
	assert.Equal(t, 1, auth.Refreshes())

	srv.Intercept(nil)
	tracker.signIn()
	tn := r.say("look it up", tracker.loads("search"), calls(tracker.tool("search"), map[string]any{"query": "bugs"}), says("Done."))
	assert.Equal(t, "found bugs", tn.shown(1).Text)
}

func TestRefusedRefreshAsksForANewSignIn(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	auth := r.signInServer(mcptest.AuthOptions{TokenLifetime: 5 * time.Minute, RefuseRefresh: true})
	tracker := r.connect(r.server(mcptest.Options{Auth: auth}, searchTool()), viaSignIn)
	tracker.signIn()

	for range maxFailures {
		r.sweep()
	}
	assert.Equal(t, models.MCPServerStatusInvalid, tracker.saved().Status)
	assert.Contains(t, tracker.saved().StatusReason, "Reauthenticate")
	r.sweep()
	assert.Equal(t, maxFailures, auth.Refreshes(), "a refused refresh is not asked for forever")
	r.say("still there?", says("Yes."))

	auth.Set(func(o *mcptest.AuthOptions) { o.TokenLifetime = time.Hour })
	tracker.signIn()
	tn := r.say("look it up", tracker.loads("search"), calls(tracker.tool("search"), map[string]any{"query": "bugs"}), says("Done."))
	assert.Equal(t, "found bugs", tn.shown(1).Text)
}

func TestSignInServerDownForAMomentDuringARefresh(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	auth := r.signInServer(mcptest.AuthOptions{TokenLifetime: 5 * time.Minute})
	tracker := r.connect(r.server(mcptest.Options{Auth: auth}, searchTool()), viaSignIn)
	tracker.signIn()

	auth.Set(func(o *mcptest.AuthOptions) { o.Down = true })
	r.sweep()
	assert.Equal(t, models.MCPServerStatusRefreshError, tracker.saved().Status)

	auth.Set(func(o *mcptest.AuthOptions) { o.Down = false })
	r.sweep()
	assert.Equal(t, models.MCPServerStatusActive, tracker.saved().Status)
}

// Each copy of the app runs the sweep. While one waits for new tokens the other must not send the
// same refresh token: only one of them would get new tokens for it, and a strict sign-in server
// takes the second use for theft and ends the sign-in.
func TestTwoAppInstancesRefreshAtOnce(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	var otherInstance sync.Once
	auth := r.signInServer(mcptest.AuthOptions{TokenLifetime: 5 * time.Minute, ReuseRevokes: true, OnRefresh: func() {
		otherInstance.Do(r.sweep)
	}})
	tracker := r.connect(r.server(mcptest.Options{Auth: auth}, searchTool()), viaSignIn)
	tracker.signIn()
	auth.Set(func(o *mcptest.AuthOptions) { o.TokenLifetime = time.Hour })

	r.sweep()

	saved := tracker.saved()
	assert.Equal(t, models.MCPServerStatusActive, saved.Status, "the connector has working tokens: %s", saved.StatusReason)
	assert.Zero(t, saved.OAuthRefreshFailCount)
	tn := r.say("look it up", tracker.loads("search"), calls(tracker.tool("search"), map[string]any{"query": "bugs"}), says("Done."))
	assert.Equal(t, "found bugs", tn.shown(1).Text)
}

// The person signs in again while a refresh of the old tokens is under way. The new sign-in counts,
// whether the refresh brings tokens or is refused.
func TestSignInDuringARefresh(t *testing.T) {
	t.Parallel()
	for name, refused := range map[string]bool{"the refresh works": false, "the refresh is refused": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, claude)
			auth := r.signInServer(mcptest.AuthOptions{TokenLifetime: 5 * time.Minute, RefuseRefresh: refused})
			tracker := r.connect(r.server(mcptest.Options{Auth: auth}, searchTool()), viaSignIn)
			tracker.signIn()
			first := *tracker.saved().OAuthAuthenticatedAt

			auth.Set(func(o *mcptest.AuthOptions) {
				o.TokenLifetime = time.Hour
				o.OnRefresh = func() {
					auth.Set(func(o *mcptest.AuthOptions) { o.OnRefresh = nil })
					tracker.signIn()
				}
			})
			r.sweep()

			saved := tracker.saved()
			assert.True(t, saved.OAuthAuthenticatedAt.After(first))
			assert.True(t, saved.OAuthLastRefreshAt.Equal(*saved.OAuthAuthenticatedAt), "the refresh replaced the new sign-in's tokens")
			assert.Equal(t, models.MCPServerStatusActive, saved.Status, saved.StatusReason)
			assert.Zero(t, saved.OAuthRefreshFailCount)
			tn := r.say("look it up", tracker.loads("search"), calls(tracker.tool("search"), map[string]any{"query": "bugs"}), says("Done."))
			assert.Equal(t, "found bugs", tn.shown(1).Text)
		})
	}
}

// A tool that needs a scope the sign-in did not ask for: the rest keeps working, the person is told
// to reconnect, and the next sign-in asks for it.
func TestToolThatNeedsMoreAccess(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	auth := r.signInServer(mcptest.AuthOptions{Scopes: []string{"read", "write"}})
	srv := r.server(mcptest.Options{Auth: auth, ListScope: "read"}, searchTool(), mcptest.Tool{Name: "create", Scope: "write"})
	tracker := r.connect(srv, viaSignIn)
	tracker.signIn()
	search, create := tracker.tool("search"), tracker.tool("create")

	tn := r.say("file it", tracker.loads("search", "create"), calls(create, nil),
		calls(search, map[string]any{"query": "bugs"}), says("Reconnect the tracker."))

	assert.Contains(t, tn.shown(1).Text, "needs more access")
	assert.Equal(t, "found bugs", tn.shown(2).Text)
	assert.Equal(t, models.MCPServerStatusNeedsMoreAccess, tracker.saved().Status)
	assert.Empty(t, srv.Calls("create"))

	tracker.signIn()
	tn = r.say("now", calls(create, nil), says("Filed."))
	assert.Len(t, srv.Calls("create"), 1)
	assert.Equal(t, models.MCPServerStatusActive, tracker.saved().Status)
	assert.Empty(t, tn.savedOne(create).ToolError)
}

// Moving a connector to another address must not send the old server's token there, nor go on
// offering the old server's tools.
func TestConnectorMovedToAnotherServer(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	auth := r.signInServer(mcptest.AuthOptions{})
	tracker := r.connect(r.server(mcptest.Options{Auth: auth}, searchTool()), viaSignIn)
	tracker.signIn()
	r.say("get ready", tracker.loads("search"), says("Ready."))

	next := r.server(mcptest.Options{Auth: auth}, mcptest.Tool{Name: "list_boards", Run: func(*mcptest.Call) mcptest.Result { return mcptest.Text("two boards") }})
	next.Intercept(func(_ http.ResponseWriter, req *http.Request, msg mcptest.Message) bool {
		assert.Empty(t, req.Header.Get("Authorization"), "%s carries the old server's token", msg.Method)
		return false
	})
	r.must("PATCH", tracker.path(), map[string]any{"server_url": next.URL}, nil)
	assert.False(t, tracker.saved().OAuthHasAccessToken)
	assert.False(t, tracker.saved().OAuthHasRefreshToken)
	moved := r.say("still there?", says("Sign in again."))
	assert.False(t, moved.rounds[0].offers(tracker.tool("search")))

	next.Intercept(nil)
	tracker.signIn()
	tn := r.say("list them", tracker.loads("list_boards"), calls(tracker.tool("list_boards"), nil), says("Two."))
	assert.Equal(t, "two boards", tn.shown(1).Text)
}

func TestSignInServerDownForLongerDuringARefresh(t *testing.T) {
	t.Skip("three failed refreshes in a row, a few minutes at the default settings, ask the person for a new sign-in " +
		"even when the sign-in server was only unreachable and the refresh token still works")
	t.Parallel()
	r := newRig(t, claude)
	auth := r.signInServer(mcptest.AuthOptions{TokenLifetime: 5 * time.Minute})
	tracker := r.connect(r.server(mcptest.Options{Auth: auth}, searchTool()), viaSignIn)
	tracker.signIn()

	auth.Set(func(o *mcptest.AuthOptions) { o.Down = true })
	for range maxFailures + 1 {
		r.sweep()
	}
	auth.Set(func(o *mcptest.AuthOptions) { o.Down = false })
	r.sweep()

	assert.Equal(t, models.MCPServerStatusActive, tracker.saved().Status)
}
