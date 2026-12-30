package mcpoauth

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// minTokenAge is how long a refused access token must have been in use for a new one to be worth
// asking for. A server may refuse every token of a sign-in, or answer 401 for a single tool.
const minTokenAge = 5 * time.Minute

// RenewAccessToken returns a connector with another access token than the one in refused, which its
// server refused or which ran out, or nil when there is none to be had now. It is what a turn uses
// (mcpclient.TokenRenewer) to go on without waiting for the sweep.
//
// The sign-in server is asked at most once per incident: what it answers is recorded on the
// connector, and after a failure the sweep takes over.
func (s *Service) RenewAccessToken(ctx context.Context, refused *models.MCPServer) *models.MCPServer {
	if refused == nil {
		return nil
	}
	// Most callers that can't be helped, or no longer need it, are done here, without the lock.
	if current, ask := s.savedInstead(ctx, refused); !ask {
		return current
	}
	unlock, err := s.lockConnector(ctx, refused.ID)
	if err != nil {
		s.logger.Info("left a connector's refused access token as it is",
			zap.String("server_id", refused.ID.String()), zap.Error(err))
		return nil
	}
	done := make(chan *models.MCPServer, 1)
	go func() {
		defer unlock()
		defer close(done)
		defer func() {
			if r := recover(); r != nil {
				s.logger.Error("oauth token renewal recovered from panic", zap.Any("panic", r))
			}
		}()
		// Again, as another refresh may have ended while this one waited.
		current, ask := s.savedInstead(ctx, refused)
		if ask {
			// Not stopped by ctx from here on (see refreshTokens), only no longer waited for.
			ctx := context.WithoutCancel(ctx)
			s.refreshTokens(ctx, current, s.maxFailures)
			if current, ask = s.savedInstead(ctx, refused); ask {
				current = nil // it still has the refused token
			}
		}
		done <- current
	}()
	select {
	case current := <-done:
		return current
	case <-ctx.Done():
		return nil
	}
}

// savedInstead looks up the connector whose access token was refused. When it holds another token
// by now, that connector is returned. Otherwise ask is whether to ask the sign-in server for one, and
// the connector is returned only if so.
//
// The access tokens are compared, not the sign-ins (MCPOAuthSignIn): a provider may let a sign-in
// keep its refresh token, and two of them would then look the same before and after a refresh.
func (s *Service) savedInstead(ctx context.Context, refused *models.MCPServer) (current *models.MCPServer, ask bool) {
	current, err := s.store.GetMCPServer(ctx, refused.UserID, refused.ID)
	if err != nil {
		if ctx.Err() == nil && !errors.Is(err, datastore.ErrMCPServerNotFound) {
			s.logger.Warn("failed to read a connector whose access token was refused",
				zap.String("server_id", refused.ID.String()), zap.Error(err))
		}
		return nil, false
	}
	// A token is for one server: one of a connector that was moved must not go to the old address.
	if current == nil || current.AuthMode != models.MCPServerAuthModeOAuth || current.OAuthAccessToken == "" ||
		strings.TrimSpace(current.ServerURL) != strings.TrimSpace(refused.ServerURL) {
		return nil, false
	}
	switch current.Status {
	case models.MCPServerStatusDisabled, models.MCPServerStatusInvalid:
		return nil, false
	}
	if current.OAuthAccessToken != strings.TrimSpace(refused.OAuthAccessToken) {
		return current, false
	}
	if !mayRenewNow(current, time.Now()) {
		return nil, false
	}
	return current, true
}

// mayRenewNow reports whether a turn may ask for a new access token in place of the one server has.
// Whatever it says no to is left to the sweep, or to the person.
func mayRenewNow(server *models.MCPServer, now time.Time) bool {
	switch {
	case server.OAuthRefreshToken == "":
		return false // none, or it can't be read
	case server.Status == models.MCPServerStatusRefreshError, server.OAuthRefreshFailCount > 0:
		return false // refusals are counted, so a turn must not use up the sign-in's chances
	case server.OAuthRefreshRetryAt != nil && now.Before(*server.OAuthRefreshRetryAt):
		return false
	}
	ranOut := server.OAuthAccessTokenExpiresAt != nil && now.After(*server.OAuthAccessTokenExpiresAt)
	return ranOut || server.OAuthLastRefreshAt == nil || now.Sub(*server.OAuthLastRefreshAt) >= minTokenAge
}

// StopRefreshes starts no more refreshes and returns when the ones under way have ended, or with ctx's
// error. It is for the end of the process: a refresh that is cut off may take the connector's only
// working refresh token with it, and turns run on until the very end.
func (s *Service) StopRefreshes(ctx context.Context) error {
	return s.refreshing.stop(ctx)
}
