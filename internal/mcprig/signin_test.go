package mcprig

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	entuser "github.com/theimaginaryfoundation/what-iff/ent/user"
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

// sweepWhenDue is the sweep at the time a refresh that got no answer is to be tried again.
func (r *rig) sweepWhenDue() {
	r.t.Helper()
	require.NoError(r.t, r.db.MCPServer.Update().ClearOauthRefreshRetryAt().Exec(context.Background()))
	r.sweep()
}

// advisoryLocks stands in for the database's advisory locks, which SQLite does not have.
type advisoryLocks struct {
	held sync.Map
	// refused counts the tries that found a lock taken.
	refused atomic.Int32
}

func (l *advisoryLocks) TryAcquireSchedulerLeaderLock(_ context.Context, key int64) (datastore.SchedulerLeaderLock, bool, error) {
	if _, taken := l.held.LoadOrStore(key, true); taken {
		l.refused.Add(1)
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

// Whoever has the provider's answer still has to be the person who started the sign-in, and only once.
func TestSignInIsFinishedByWhoStartedIt(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	auth := r.signInServer(mcptest.AuthOptions{})
	tracker := r.connect(r.server(mcptest.Options{Auth: auth}, searchTool()), viaSignIn)
	answer := tracker.approve()
	assert.False(t, tracker.saved().OAuthHasAccessToken, "the callback alone connects nothing")

	person := r.userID
	r.userID = r.db.User.Create().SetUsername("other").SetEmail("other@example.com").SetPasswordHash("x").SaveX(t.Context()).ID
	assert.Equal(t, http.StatusForbidden, r.request("POST", "/mcp-servers/oauth/finish", answer, nil))
	r.userID = person
	assert.False(t, tracker.saved().OAuthHasAccessToken)

	r.must("POST", "/mcp-servers/oauth/finish", answer, nil)
	assert.True(t, tracker.saved().OAuthHasAccessToken)
	r.userID = r.db.User.Query().Where(entuser.Username("other")).OnlyX(t.Context()).ID
	assert.Equal(t, http.StatusBadRequest, r.request("POST", "/mcp-servers/oauth/finish", answer, nil))
}

// The provider ends a code when it is used, so a sign-in goes on without the browser that asked for
// it, and asking again tells how it went.
func TestSignInOutlivesADroppedConnection(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	connection, drop := context.WithCancel(t.Context())
	defer drop()
	var answer json.RawMessage
	exchanges, meanwhile := 0, 0
	auth := r.signInServer(mcptest.AuthOptions{OnExchange: func() {
		exchanges++
		drop()
		meanwhile = r.request("POST", "/mcp-servers/oauth/finish", answer, nil)
	}})
	tracker := r.connect(r.server(mcptest.Options{Auth: auth}, searchTool()), viaSignIn)
	answer = tracker.approve()

	r.api.ServeHTTP(httptest.NewRecorder(),
		httptest.NewRequest("POST", "/mcp-servers/oauth/finish", bytes.NewReader(answer)).WithContext(connection))
	assert.Equal(t, http.StatusConflict, meanwhile, "still being finished")
	assert.True(t, tracker.saved().OAuthHasAccessToken)

	var again struct {
		Success     bool   `json:"success"`
		RedirectURL string `json:"redirect_url"`
	}
	r.must("POST", "/mcp-servers/oauth/finish", answer, &again)
	assert.True(t, again.Success)
	assert.Contains(t, again.RedirectURL, "oauth_status=success")
	assert.Equal(t, 1, exchanges)
}

// An address change during a sign-in ends it: the answer was for the old server.
func TestSignInEndsWhenTheConnectorMoves(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	auth := r.signInServer(mcptest.AuthOptions{})
	tracker := r.connect(r.server(mcptest.Options{Auth: auth}, searchTool()), viaSignIn)
	answer := tracker.approve()

	r.must("PATCH", tracker.path(), map[string]any{"server_url": r.server(mcptest.Options{Auth: auth}, searchTool()).URL}, nil)
	assert.Equal(t, http.StatusBadRequest, r.request("POST", "/mcp-servers/oauth/finish", answer, nil))
	assert.False(t, tracker.saved().OAuthHasAccessToken)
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

// Nothing can finish a first sign-in but the person, so the connector must not look as if it only
// had to wait.
func TestFirstSignInThatDoesNotFinish(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	auth := r.signInServer(mcptest.AuthOptions{Down: true})
	tracker := r.connect(r.server(mcptest.Options{Auth: auth}, searchTool()), viaSignIn)

	assert.Contains(t, tracker.signIn(), "oauth_status=error")
	assert.Equal(t, models.MCPServerStatusInvalid, tracker.saved().Status)
	assert.Contains(t, tracker.saved().StatusReason, "Authenticate")

	auth.Set(func(o *mcptest.AuthOptions) { o.Down = false })
	tracker.signIn()
	tn := r.say("look it up", tracker.loads("search"), calls(tracker.tool("search"), map[string]any{"query": "bugs"}), says("Done."))
	assert.Equal(t, "found bugs", tn.shown(1).Text)
	assert.Empty(t, tracker.saved().StatusReason)
}

// Signing in again does not touch the earlier sign-in until it succeeds.
func TestSecondSignInThatDoesNotFinish(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	auth := r.signInServer(mcptest.AuthOptions{})
	tracker := r.connect(r.server(mcptest.Options{Auth: auth}, searchTool()), viaSignIn)
	tracker.signIn()

	auth.Set(func(o *mcptest.AuthOptions) { o.Down = true })
	assert.Contains(t, tracker.signIn(), "oauth_status=error")

	assert.Equal(t, models.MCPServerStatusActive, tracker.saved().Status)
	tn := r.say("look it up", tracker.loads("search"), calls(tracker.tool("search"), map[string]any{"query": "bugs"}), says("Done."))
	assert.Equal(t, "found bugs", tn.shown(1).Text)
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

// expires_in is optional, so a provider may leave it out of one answer and not of another. The expiry
// of an earlier token must not make a new one look expired.
func TestSignInWhoseTokenHasNoExpiry(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	auth := r.signInServer(mcptest.AuthOptions{TokenLifetime: time.Second})
	tracker := r.connect(r.server(mcptest.Options{Auth: auth}, searchTool()), viaSignIn)
	tracker.signIn()
	r.eventually("the token to run out", func() bool { return time.Now().After(*tracker.saved().OAuthAccessTokenExpiresAt) })

	auth.Set(func(o *mcptest.AuthOptions) { o.NoExpiresIn, o.TokenLifetime = true, time.Hour })
	tracker.signIn()

	assert.Nil(t, tracker.saved().OAuthAccessTokenExpiresAt)
	tn := r.say("look it up", tracker.loads("search"), calls(tracker.tool("search"), map[string]any{"query": "bugs"}), says("Done."))
	assert.Equal(t, "found bugs", tn.shown(1).Text)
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

	r.sweep()
	assert.Equal(t, models.MCPServerStatusRefreshError, tracker.saved().Status)
	assert.Contains(t, tracker.saved().StatusReason, "tried again automatically")
	for range maxFailures - 1 {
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

// An app started with another encryption secret can't read the saved tokens. Nobody refused them, so
// they work again once the secret is back.
func TestSavedTokensThatCannotBeReadForAWhile(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	r := newRig(t, claude)
	auth := r.signInServer(mcptest.AuthOptions{TokenLifetime: 5 * time.Minute})
	tracker := r.connect(r.server(mcptest.Options{Auth: auth}, searchTool()), viaSignIn)
	tracker.signIn()
	stored := r.db.MCPServer.Query().OnlyX(ctx)

	r.db.MCPServer.Update().SetOauthAccessToken("unreadable").SetOauthRefreshToken("unreadable").ExecX(ctx)
	r.say("are you there?", says("Yes."))
	assert.NotEqual(t, models.MCPServerStatusInvalid, tracker.saved().Status)
	for range maxFailures + 1 {
		r.sweepWhenDue()
	}
	assert.Equal(t, models.MCPServerStatusRefreshError, tracker.saved().Status)
	assert.NotEmpty(t, tracker.saved().ErrorMessage)
	assert.Zero(t, auth.Refreshes())

	r.db.MCPServer.Update().SetOauthAccessToken(stored.OauthAccessToken).SetOauthRefreshToken(stored.OauthRefreshToken).ExecX(ctx)
	r.sweepWhenDue()
	assert.Equal(t, models.MCPServerStatusActive, tracker.saved().Status)
	tn := r.say("look it up", tracker.loads("search"), calls(tracker.tool("search"), map[string]any{"query": "bugs"}), says("Done."))
	assert.Equal(t, "found bugs", tn.shown(1).Text)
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

// The app stops while the provider is already replacing the refresh token. The new one must be saved,
// or the next start finds a spent token and the person has to sign in again.
func TestAppStopsDuringARefresh(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	ctx, stop := context.WithCancel(context.Background())
	auth := r.signInServer(mcptest.AuthOptions{TokenLifetime: 5 * time.Minute, ReuseRevokes: true, OnRefresh: stop})
	tracker := r.connect(r.server(mcptest.Options{Auth: auth}, searchTool()), viaSignIn)
	waiting := r.connect(r.server(mcptest.Options{Auth: auth}, searchTool()), settings{"name": "Waiting", "auth_mode": "oauth", "oauth_auto": true})
	tracker.signIn()
	waiting.signIn()

	mcpoauth.NewSweeper(r.oauth, r.locks, 0, refreshAhead, maxFailures).Sweep(ctx)
	assert.Equal(t, 1, auth.Refreshes(), "no other refresh is started")

	auth.Set(func(o *mcptest.AuthOptions) { o.TokenLifetime, o.OnRefresh = time.Hour, nil })
	r.sweep()
	assert.Equal(t, models.MCPServerStatusActive, tracker.saved().Status)
	assert.Equal(t, models.MCPServerStatusActive, waiting.saved().Status)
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

	asked := tracker.saved().StatusReason
	assert.True(t, tracker.test(nil), "listing tools needs no more access")
	assert.Equal(t, models.MCPServerStatusNeedsMoreAccess, tracker.saved().Status, "it is still missing for the tool")
	assert.Equal(t, asked, tracker.saved().StatusReason)

	tracker.signIn()
	tn = r.say("now", calls(create, nil), says("Filed."))
	assert.Len(t, srv.Calls("create"), 1)
	assert.Equal(t, models.MCPServerStatusActive, tracker.saved().Status)
	assert.Empty(t, tn.savedOne(create).ToolError)
}

// What a server lists may depend on who asks. Whoever changes the key, a header or the sign-in sees
// the new list on the next message; a refresh of the token changes nothing, and asks for no new list.
func TestToolsAreListedAgainForAnotherLogin(t *testing.T) {
	t.Parallel()
	board := mcptest.Tool{Name: "list_boards", Run: func(*mcptest.Call) mcptest.Result { return mcptest.Text("two boards") }}
	for name, tc := range map[string]struct {
		saved     settings
		change    func(tracker connector)
		listAgain bool
	}{
		"another key": {settings{"authentication": "Bearer one"}, func(tracker connector) {
			tracker.r.must("PATCH", tracker.path(), map[string]any{"authentication": "Bearer two"}, nil)
		}, true},
		"another header": {nil, func(tracker connector) {
			tracker.r.must("PATCH", tracker.path(), map[string]any{"custom_headers": []map[string]any{{"name": "X-Workspace", "value": "web"}}}, nil)
		}, true},
		"another sign-in": {viaSignIn, func(tracker connector) { tracker.signIn() }, true},
		"a token refresh": {viaSignIn, func(tracker connector) { tracker.r.sweep() }, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, claude)
			opts := mcptest.Options{}
			if tc.saved["auth_mode"] == "oauth" {
				opts.Auth = r.signInServer(mcptest.AuthOptions{TokenLifetime: 5 * time.Minute})
			}
			srv := r.server(opts, searchTool())
			tracker := r.connect(srv, tc.saved)
			if opts.Auth != nil {
				tracker.signIn()
			}
			r.say("get ready", tracker.loads("search"), says("Ready."))

			srv.SetTools(board)
			tc.change(tracker)
			listed := srv.Requests("tools/list")
			if !tc.listAgain {
				r.say("still there?", says("Yes."))
				assert.Equal(t, listed, srv.Requests("tools/list"))
				return
			}
			tn := r.say("list them", tracker.loads("list_boards"), calls(tracker.tool("list_boards"), nil), says("Two."))
			assert.Equal(t, "two boards", tn.shown(1).Text)
			assert.False(t, tn.rounds[0].Offers(tracker.tool("search")))
		})
	}
}

// The connection test tries what is in the form. Only a test of the saved settings says something
// about the saved connector.
func TestConnectionTestOfUnsavedSettings(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	srv := r.server(mcptest.Options{Headers: map[string]string{"Authorization": "Bearer right"}}, searchTool())
	tracker := r.connect(srv, settings{"authentication": "Bearer wrong"})
	r.say("are you there?", says("Yes."))
	broken := tracker.saved()
	assert.Equal(t, models.MCPServerStatusInvalid, broken.Status)

	open := r.server(mcptest.Options{}, searchTool())
	stillBroken := func(form map[string]any) {
		t.Helper()
		assert.True(t, tracker.test(form))
		assert.Equal(t, broken.Status, tracker.saved().Status)
		assert.Equal(t, broken.StatusReason, tracker.saved().StatusReason)
		assert.Zero(t, tracker.saved().ToolCount)
	}
	stillBroken(map[string]any{"authentication": "Bearer right"})
	assert.False(t, tracker.test(map[string]any{"server_url": open.URL}), "the saved key is not for another server")
	stillBroken(map[string]any{"server_url": open.URL, "authentication": nil})
	srv.Set(func(o *mcptest.Options) { o.Headers = map[string]string{"X-Workspace": "web"} })
	stillBroken(map[string]any{"custom_headers": []map[string]any{{"name": "X-Workspace", "value": "web"}}})

	// The server takes the saved key after all: testing it is a way out of invalid.
	srv.Set(func(o *mcptest.Options) { o.Headers = map[string]string{"Authorization": "Bearer wrong"} })
	assert.True(t, tracker.test(nil))
	assert.Equal(t, models.MCPServerStatusActive, tracker.saved().Status)
	assert.Equal(t, 1, tracker.saved().ToolCount)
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
	assert.False(t, moved.rounds[0].Offers(tracker.tool("search")))

	next.Intercept(nil)
	tracker.signIn()
	tn := r.say("list them", tracker.loads("list_boards"), calls(tracker.tool("list_boards"), nil), says("Two."))
	assert.Equal(t, "two boards", tn.shown(1).Text)
}

// A connector with a key offers the new server's tools after a move, too.
func TestConnectorWithAKeyMovedToAnotherServer(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	opts := mcptest.Options{Headers: map[string]string{"Authorization": "Bearer key"}}
	tracker := r.connect(r.server(opts, searchTool()), settings{"authentication": "Bearer key"})
	r.say("get ready", tracker.loads("search"), says("Ready."))

	next := r.server(opts, mcptest.Tool{Name: "list_boards", Run: func(*mcptest.Call) mcptest.Result { return mcptest.Text("two boards") }})
	assert.Equal(t, http.StatusBadRequest, r.request("PATCH", tracker.path(), map[string]any{"server_url": next.URL}, nil), "the saved key stays behind")
	r.must("PATCH", tracker.path(), map[string]any{"server_url": next.URL, "authentication": "Bearer key"}, nil)

	tn := r.say("list them", tracker.loads("list_boards"), calls(tracker.tool("list_boards"), nil), says("Two."))
	assert.False(t, tn.rounds[0].Offers(tracker.tool("search")))
	assert.Equal(t, "two boards", tn.shown(1).Text)
}

// An outage of the sign-in server says nothing about the sign-in, however long it lasts.
func TestSignInServerDownDuringARefresh(t *testing.T) {
	t.Parallel()
	for name, sweeps := range map[string]int{"for a moment": 1, "for longer": maxFailures + 3} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, claude)
			auth := r.signInServer(mcptest.AuthOptions{TokenLifetime: 5 * time.Minute})
			tracker := r.connect(r.server(mcptest.Options{Auth: auth}, searchTool()), viaSignIn)
			tracker.signIn()

			auth.Set(func(o *mcptest.AuthOptions) { o.Down = true })
			for i := range sweeps {
				r.sweepWhenDue()
				r.sweep()
				assert.Equal(t, i+1, auth.Refreshes(), "one try, then a pause")
			}
			assert.Equal(t, models.MCPServerStatusRefreshError, tracker.saved().Status)
			assert.Contains(t, tracker.saved().StatusReason, "Temporary problem")

			auth.Set(func(o *mcptest.AuthOptions) { o.Down, o.TokenLifetime = false, time.Hour })
			r.sweepWhenDue()
			assert.Equal(t, models.MCPServerStatusActive, tracker.saved().Status)
			assert.Empty(t, tracker.saved().StatusReason)
			tn := r.say("look it up", tracker.loads("search"), calls(tracker.tool("search"), map[string]any{"query": "bugs"}), says("Done."))
			assert.Equal(t, "found bugs", tn.shown(1).Text)
		})
	}
}

// The access token runs out while the sign-in server is down. The turn goes on without the connector,
// and the person is not asked for a sign-in that is still good.
func TestTokenRunsOutWhileTheSignInServerIsDown(t *testing.T) {
	t.Parallel()
	r := newRig(t, claude)
	auth := r.signInServer(mcptest.AuthOptions{TokenLifetime: time.Second})
	tracker := r.connect(r.server(mcptest.Options{Auth: auth}, searchTool()), viaSignIn)
	tracker.signIn()
	auth.Set(func(o *mcptest.AuthOptions) { o.Down, o.TokenLifetime = true, time.Hour })
	r.eventually("the token to run out", func() bool { return time.Now().After(*tracker.saved().OAuthAccessTokenExpiresAt) })

	r.sweep()
	r.say("are you there?", says("Yes."))
	assert.Equal(t, models.MCPServerStatusRefreshError, tracker.saved().Status)
	assert.Contains(t, tracker.saved().StatusReason, "automatically")

	auth.Set(func(o *mcptest.AuthOptions) { o.Down = false })
	r.sweepWhenDue()
	tn := r.say("look it up", tracker.loads("search"), calls(tracker.tool("search"), map[string]any{"query": "bugs"}), says("Done."))
	assert.Equal(t, "found bugs", tn.shown(1).Text)
}
