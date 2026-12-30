package mcpclient

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// An OAuth connector's access token can stop working while it is in use: the provider cancelled it,
// or it ran out while the app was asleep. The client then gets a new one and repeats the request.
// The server acted on neither: a 401 refuses the request, and a token that ran out by our own clock
// is not sent.

// TokenRenewer returns a connector with the access token to use instead of the one in refused, which
// the connector's server refused or which ran out. It returns nil when there is none, for whatever
// reason; the caller then reports the refusal it had. refused is only read, and only its ID, owner,
// address and access token are sure to be there.
type TokenRenewer func(ctx context.Context, refused *models.MCPServer) *models.MCPServer

// WithTokenRenewer makes the client replace access tokens that stop working. Without one a refusal
// goes straight to the caller.
func (c *Client) WithTokenRenewer(renew TokenRenewer) *Client {
	c.renewToken = renew
	return c
}

// errAccessTokenRanOut keeps a request from being sent with a token that is past its end.
var errAccessTokenRanOut = errors.New("oauth access token is expired; a new one is requested automatically, so this may work again in a few minutes")

// tokenStoppedWorking reports whether err is the refusal of server's access token, and the connector
// can get another one without the person. A 403 is about what the token may do, not whether it works.
func tokenStoppedWorking(server *models.MCPServer, err error) bool {
	if strings.TrimSpace(server.AuthMode) != models.MCPServerAuthModeOAuth || !server.OAuthHasRefreshToken {
		return false
	}
	var statusErr *StatusError
	return errors.Is(err, errAccessTokenRanOut) || (errors.As(err, &statusErr) && statusErr.Status == http.StatusUnauthorized)
}

// renewed asks for a new access token for server when err says the one in use stopped working, and
// reports whether the turn has another one now.
func (c *Client) renewed(ctx context.Context, server *models.MCPServer, sessions SessionState, err error) bool {
	if c.renewToken == nil || sessions == nil || !tokenStoppedWorking(server, err) {
		return false
	}
	inUse := withTurnToken(server, sessions)
	next := c.renewToken(ctx, inUse)
	if next == nil || next.OAuthAccessToken == "" || next.OAuthAccessToken == inUse.OAuthAccessToken {
		// The next turn asks for the tools again, not the cache. That tells a sign-in that ended from a
		// server that refuses this one request and nothing else.
		c.Invalidate(server.ID)
		sessions[renewalFailedKey(server)] = "true"
		return false
	}
	c.logger.Debug("mcp access token replaced; sending the request again", zap.String("server_id", server.ID.String()))
	setTurnToken(sessions, server, next)
	return true
}

// turnToken is an access token the turn got after its connectors were loaded. It is kept in the
// turn's SessionState and not in the connector, which other goroutines may be reading.
type turnToken struct {
	// Replaces is the token in the connector the turn holds. One loaded again has the new token itself.
	Replaces  string     `json:"replaces"`
	Token     string     `json:"token"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

// renewalFailedKey marks a connector whose token could not be renewed in this turn. Tools the turn lists
// after that are not cached, so that the next turn still asks for them.
func renewalFailedKey(server *models.MCPServer) string {
	return "renewal-failed:" + sessionKeyForServer(server)
}

func turnTokenKey(server *models.MCPServer) string {
	return "access-token:" + sessionKeyForServer(server)
}

func setTurnToken(sessions SessionState, server, next *models.MCPServer) {
	raw, err := json.Marshal(turnToken{Replaces: server.OAuthAccessToken, Token: next.OAuthAccessToken, ExpiresAt: next.OAuthAccessTokenExpiresAt})
	if err == nil {
		sessions[turnTokenKey(server)] = string(raw)
	}
}

// withTurnToken returns server with the turn's newer access token, or server itself when there is none.
// The copy has only what a request's sign-in and a TokenRenewer read. Copying everything would also
// read what the turn may be changing while a background notice is sent.
func withTurnToken(server *models.MCPServer, sessions SessionState) *models.MCPServer {
	if server == nil || strings.TrimSpace(server.AuthMode) != models.MCPServerAuthModeOAuth {
		return server
	}
	var newer turnToken
	if json.Unmarshal([]byte(sessions[turnTokenKey(server)]), &newer) != nil || newer.Replaces != server.OAuthAccessToken {
		return server
	}
	return &models.MCPServer{
		ID: server.ID, UserID: server.UserID, ServerURL: server.ServerURL, AuthMode: server.AuthMode,
		OAuthAccessToken: newer.Token, OAuthAccessTokenExpiresAt: newer.ExpiresAt, OAuthHasRefreshToken: true,
	}
}
