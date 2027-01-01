package mcpclient

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/mcpclient/mcptest"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// tokenServer takes the access token "new" and refuses any other with status.
func tokenServer(t *testing.T, status int) *mcptest.Server {
	t.Helper()
	srv := mcptest.NewServer(t, mcptest.Options{}, mcptest.Tool{Name: "create"})
	srv.Intercept(func(w http.ResponseWriter, r *http.Request, _ mcptest.Message) bool {
		if r.Header.Get("Authorization") == "Bearer new" {
			return false
		}
		w.WriteHeader(status)
		return true
	})
	return srv
}

func signedInWith(srv *mcptest.Server, accessToken string) *models.MCPServer {
	return &models.MCPServer{ID: uuid.New(), UserID: uuid.New(), Name: "Tracker", ServerURL: srv.URL, AuthMode: models.MCPServerAuthModeOAuth,
		Status: models.MCPServerStatusActive, OAuthAccessToken: accessToken, OAuthHasRefreshToken: true}
}

// renewerOf hands out token and counts how often it was asked.
func renewerOf(token string) (renew TokenRenewer, asked *int) {
	asked = new(int)
	return func(_ context.Context, refused *models.MCPServer) *models.MCPServer {
		*asked++
		current := *refused
		current.OAuthAccessToken, current.OAuthAccessTokenExpiresAt = token, nil
		return &current
	}, asked
}

func TestRenewedToken_IsKeptForTheTurnAndNotWrittenToTheConnector(t *testing.T) {
	srv := tokenServer(t, http.StatusUnauthorized)
	past := time.Now().Add(-time.Minute)
	refused, ranOut := signedInWith(srv, "old"), signedInWith(srv, "old")
	ranOut.OAuthAccessTokenExpiresAt = &past
	for name, server := range map[string]*models.MCPServer{"refused": refused, "ran out": ranOut} {
		t.Run(name, func(t *testing.T) {
			before := *server
			renew, asked := renewerOf("new")
			c := New(loopbackHTTPClient(), nil).WithTokenRenewer(renew)
			sessions := make(SessionState)

			for range 3 {
				res, err := c.CallToolByFullNameWithSessionStateDetailed(context.Background(), []*models.MCPServer{server},
					"mcp__"+connectorPrefix(server)+"__create", nil, sessions)
				require.NoError(t, err)
				assert.Equal(t, "ok", res.Output)
			}

			assert.Equal(t, 1, *asked)
			assert.Equal(t, before, *server, "other goroutines may be reading it")
			assert.Empty(t, srv.Violations())

			reloaded := *server
			reloaded.OAuthAccessToken = "newer still"
			assert.Same(t, &reloaded, withTurnToken(&reloaded, sessions), "a connector loaded again has its own token")
		})
	}
}

func TestRenewedToken_IsAskedForOncePerRequest(t *testing.T) {
	for name, tc := range map[string]struct {
		status  int
		change  func(*models.MCPServer)
		renewed string
		asked   int
	}{
		"the new one is refused as well": {http.StatusUnauthorized, nil, "useless", 1},
		"there is no other one":          {http.StatusUnauthorized, nil, "old", 1},
		"it may not do this":             {http.StatusForbidden, nil, "new", 0},
		"the server is down":             {http.StatusServiceUnavailable, nil, "new", 0},
		"no refresh token":               {http.StatusUnauthorized, func(s *models.MCPServer) { s.OAuthHasRefreshToken = false }, "new", 0},
		"a key, not a sign-in": {http.StatusUnauthorized, func(s *models.MCPServer) {
			s.AuthMode, s.AuthToken = models.MCPServerAuthModeHeader, "Bearer old"
		}, "new", 0},
	} {
		t.Run(name, func(t *testing.T) {
			srv := tokenServer(t, tc.status)
			server := signedInWith(srv, "old")
			if tc.change != nil {
				tc.change(server)
			}
			renew, asked := renewerOf(tc.renewed)

			_, err := New(loopbackHTTPClient(), nil).WithTokenRenewer(renew).ProbeConnection(context.Background(), server)

			var statusErr *StatusError
			require.ErrorAs(t, err, &statusErr, "the caller sees the server's own answer")
			assert.Equal(t, tc.status, statusErr.Status)
			assert.Equal(t, tc.asked, *asked)
		})
	}
}

// A tool that asks something has started, so its call must not be made again when the answer to its
// question is refused.
func TestRenewedToken_RefusedAnswerDoesNotRepeatTheCall(t *testing.T) {
	for name, tc := range map[string]struct{ status, asked int }{
		"the token ended":   {http.StatusUnauthorized, 1},
		"the session ended": {http.StatusNotFound, 0},
	} {
		t.Run(name, func(t *testing.T) {
			srv := mcptest.NewServer(t, mcptest.Options{}, mcptest.Tool{Name: "create", Run: func(c *mcptest.Call) mcptest.Result {
				c.Ping()
				return mcptest.Text("ok")
			}})
			srv.Intercept(func(w http.ResponseWriter, _ *http.Request, msg mcptest.Message) bool {
				if msg.Method != "" {
					return false
				}
				w.WriteHeader(tc.status)
				return true
			})
			server := signedInWith(srv, "old")
			renew, asked := renewerOf("new")

			_, err := New(loopbackHTTPClient(), nil).WithTokenRenewer(renew).CallToolByFullName(context.Background(),
				[]*models.MCPServer{server}, "mcp__"+connectorPrefix(server)+"__create", nil)

			require.ErrorContains(t, err, "refused our answer")
			assert.Len(t, srv.Calls("create"), 1)
			assert.Equal(t, tc.asked, *asked)
		})
	}
}

// Each reason to repeat a request counts once, or a server that never gets better is asked forever.
func TestCall_IsRepeatedOnceForAnEndedSession(t *testing.T) {
	srv := mcptest.NewServer(t, mcptest.Options{}, mcptest.Tool{Name: "create"})
	srv.Intercept(func(w http.ResponseWriter, _ *http.Request, msg mcptest.Message) bool {
		if msg.Method != "tools/call" {
			return false
		}
		// The test must end even if the client goes on.
		if srv.Requests("tools/call") > 5 {
			w.WriteHeader(http.StatusTeapot)
			return true
		}
		w.WriteHeader(http.StatusNotFound)
		return true
	})
	server := signedInWith(srv, "token")

	_, err := New(loopbackHTTPClient(), nil).CallToolByFullName(context.Background(),
		[]*models.MCPServer{server}, "mcp__"+connectorPrefix(server)+"__create", nil)

	var statusErr *StatusError
	require.ErrorAs(t, err, &statusErr)
	assert.Equal(t, http.StatusNotFound, statusErr.Status)
	assert.Equal(t, 2, srv.Requests("tools/call"))
}
