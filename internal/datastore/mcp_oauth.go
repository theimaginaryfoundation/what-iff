package datastore

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/ent"
	entoauth "github.com/theimaginaryfoundation/what-iff/ent/mcpoauthsession"
	entmcp "github.com/theimaginaryfoundation/what-iff/ent/mcpserver"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// CreateMCPOAuthSession starts a sign-in of connector, as the caller read it. One that was moved to
// another client or server since is refused with ErrMCPOAuthConnectorNotReady: the caller sends the
// person to the old provider, whose answer must not go to the new one.
func (d *Datastore) CreateMCPOAuthSession(ctx context.Context, userID uuid.UUID, connector models.MCPServer, state, codeVerifier, redirectAfter string, expiresAt time.Time) (*models.MCPOAuthSession, error) {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer func() {
		if v := recover(); v != nil {
			_ = tx.Rollback()
			panic(v)
		}
	}()

	// Locked, so an update that moves the connector ends this sign-in, or this sees where it moved.
	current, err := tx.MCPServer.Query().
		Where(entmcp.ID(connector.ID), entmcp.HasOwnerWith(user.ID(userID))).
		Modify(lockRowForUpdate).
		Only(ctx)
	if err != nil {
		_ = tx.Rollback()
		if ent.IsNotFound(err) {
			return nil, ErrMCPServerNotFound
		}
		return nil, err
	}
	if oauthClientChanged(current, connector) {
		_ = tx.Rollback()
		return nil, ErrMCPOAuthConnectorNotReady
	}

	s, err := tx.MCPOAuthSession.Create().
		SetOwnerID(userID).
		SetMcpServerID(connector.ID).
		SetState(strings.TrimSpace(state)).
		SetCodeVerifier(strings.TrimSpace(codeVerifier)).
		SetRedirectAfter(strings.TrimSpace(redirectAfter)).
		SetExpiresAt(expiresAt.UTC()).
		Save(ctx)
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &models.MCPOAuthSession{
		ID:            s.ID,
		UserID:        userID,
		MCPServerID:   connector.ID,
		State:         s.State,
		CodeVerifier:  s.CodeVerifier,
		ExpiresAt:     s.ExpiresAt,
		ConsumedAt:    s.ConsumedAt,
		RedirectAfter: s.RedirectAfter,
		CreatedAt:     s.CreatedAt,
		UpdatedAt:     s.UpdatedAt,
	}, nil
}

// mcpOAuthSession reads the sign-in session of state, with its owner and connector.
func mcpOAuthSession(ctx context.Context, sessions *ent.MCPOAuthSessionClient, state string) (*ent.MCPOAuthSession, error) {
	s, err := sessions.Query().
		Where(entoauth.StateEQ(strings.TrimSpace(state))).
		WithOwner().
		WithMcpServer(func(q *ent.MCPServerQuery) { q.WithOwner() }).
		Only(ctx)
	if ent.IsNotFound(err) {
		return nil, ErrMCPOAuthSessionNotFound
	}
	return s, err
}

// pendingMCPOAuthSession is mcpOAuthSession for a sign-in that can still be finished. It returns an
// error when the session was taken already or ran out of time.
func pendingMCPOAuthSession(ctx context.Context, sessions *ent.MCPOAuthSessionClient, state string) (*ent.MCPOAuthSession, error) {
	s, err := mcpOAuthSession(ctx, sessions, state)
	switch {
	case err != nil:
		return nil, err
	case s.ConsumedAt != nil:
		return nil, ErrMCPOAuthSessionConsumed
	case time.Now().UTC().After(s.ExpiresAt):
		return nil, ErrMCPOAuthSessionExpired
	}
	return s, nil
}

// MCPOAuthSessionRedirect returns where the person of an unfinished sign-in asked to return to. It
// takes no user: whoever arrives from the provider only has the state so far.
func (d *Datastore) MCPOAuthSessionRedirect(ctx context.Context, state string) (string, error) {
	s, err := pendingMCPOAuthSession(ctx, d.dbClient.MCPOAuthSession, state)
	if err != nil {
		return "", err
	}
	return s.RedirectAfter, nil
}

// ConsumeMCPOAuthSession takes the sign-in session of state, once, for the person who started it.
// For anyone else it returns ErrMCPOAuthSessionOtherUser and leaves the session as it is.
func (d *Datastore) ConsumeMCPOAuthSession(ctx context.Context, userID uuid.UUID, state string) (*models.MCPOAuthSession, *models.MCPServer, error) {
	raw, err := pendingMCPOAuthSession(ctx, d.dbClient.MCPOAuthSession, state)
	if err != nil {
		return nil, nil, err
	}
	if raw.Edges.Owner.ID != userID {
		return nil, nil, ErrMCPOAuthSessionOtherUser
	}
	now := time.Now().UTC()
	// The condition makes it once: of two requests that both read the session, one updates it.
	n, err := d.dbClient.MCPOAuthSession.Update().
		Where(entoauth.ID(raw.ID), entoauth.ConsumedAtIsNil()).
		SetConsumedAt(now).
		Save(ctx)
	if err != nil {
		return nil, nil, err
	}
	if n == 0 {
		return nil, nil, ErrMCPOAuthSessionConsumed
	}

	raw.ConsumedAt = &now
	return toMCPOAuthSessionModel(raw), d.toMCPServerModel(raw.Edges.McpServer), nil
}

// TakenMCPOAuthSession returns a sign-in session that ConsumeMCPOAuthSession gave out before, with its
// connector as it is now. It returns ErrMCPOAuthSessionNotFound for one that was not taken yet, or
// that another user started.
func (d *Datastore) TakenMCPOAuthSession(ctx context.Context, userID uuid.UUID, state string) (*models.MCPOAuthSession, *models.MCPServer, error) {
	raw, err := mcpOAuthSession(ctx, d.dbClient.MCPOAuthSession, state)
	if err != nil {
		return nil, nil, err
	}
	if raw.ConsumedAt == nil || raw.Edges.Owner.ID != userID {
		return nil, nil, ErrMCPOAuthSessionNotFound
	}
	return toMCPOAuthSessionModel(raw), d.toMCPServerModel(raw.Edges.McpServer), nil
}

// toMCPOAuthSessionModel needs the session's owner and connector loaded.
func toMCPOAuthSessionModel(s *ent.MCPOAuthSession) *models.MCPOAuthSession {
	return &models.MCPOAuthSession{
		ID:            s.ID,
		UserID:        s.Edges.Owner.ID,
		MCPServerID:   s.Edges.McpServer.ID,
		State:         s.State,
		CodeVerifier:  s.CodeVerifier,
		ExpiresAt:     s.ExpiresAt,
		ConsumedAt:    s.ConsumedAt,
		RedirectAfter: s.RedirectAfter,
		CreatedAt:     s.CreatedAt,
		UpdatedAt:     s.UpdatedAt,
	}
}

// oauthTokensUpdate starts an update of a connector's OAuth state and returns the connector as it is.
// With signIn set, both the check here and the update itself apply only while the connector still has
// that sign-in; the caller's update then changes no row when it was replaced in between.
func (d *Datastore) oauthTokensUpdate(ctx context.Context, tx *ent.Tx, userID, mcpServerID uuid.UUID, signIn *models.MCPOAuthSignIn) (*ent.MCPServer, *ent.MCPServerUpdate, error) {
	// Locked, so an update that moves the connector waits for this one, or this one for that.
	current, err := tx.MCPServer.Query().
		Where(entmcp.ID(mcpServerID), entmcp.HasOwnerWith(user.ID(userID))).
		Modify(lockRowForUpdate).
		Only(ctx)
	if ent.IsNotFound(err) {
		return nil, nil, ErrMCPServerNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	upd := tx.MCPServer.Update().Where(entmcp.ID(mcpServerID), entmcp.HasOwnerWith(user.ID(userID)))
	if signIn != nil {
		// Encrypting a token twice gives two different values, so the tokens themselves are compared.
		held, err := d.decryptTokenForRead(current.OauthRefreshToken)
		if err != nil {
			return nil, nil, fmt.Errorf("read the connector's refresh token: %w", err)
		}
		if !signIn.Same(&models.MCPOAuthSignIn{RefreshToken: held, AuthenticatedAt: current.OauthAuthenticatedAt}) {
			return nil, nil, ErrMCPOAuthTokensReplaced
		}
		// Every sign-in and refresh writes the access token, and no two writes look the same.
		if current.OauthAccessToken == "" {
			upd = upd.Where(entmcp.Or(entmcp.OauthAccessTokenIsNil(), entmcp.OauthAccessTokenEQ("")))
		} else {
			upd = upd.Where(entmcp.OauthAccessTokenEQ(current.OauthAccessToken))
		}
	}
	return current, upd, nil
}

// saveOAuthTokensUpdate runs an update from oauthTokensUpdate.
func saveOAuthTokensUpdate(ctx context.Context, upd *ent.MCPServerUpdate, signIn *models.MCPOAuthSignIn) error {
	n, err := upd.Save(ctx)
	switch {
	case err != nil:
		return err
	case n > 0:
		return nil
	case signIn != nil:
		return ErrMCPOAuthTokensReplaced
	default:
		return ErrMCPServerNotFound
	}
}

func (d *Datastore) SaveMCPServerOAuthTokens(ctx context.Context, userID, mcpServerID uuid.UUID, set models.MCPOAuthTokenSet) error {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() {
		if v := recover(); v != nil {
			_ = tx.Rollback()
			panic(v)
		}
	}()

	current, upd, err := d.oauthTokensUpdate(ctx, tx, userID, mcpServerID, set.Replaces)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	if set.IssuedFor != nil && oauthClientChanged(current, *set.IssuedFor) {
		_ = tx.Rollback()
		return ErrMCPOAuthTokensReplaced
	}
	hasAccessToken := strings.TrimSpace(set.AccessToken) != ""
	if hasAccessToken {
		cipher, err := d.encryptTokenForWrite(set.AccessToken)
		if err != nil {
			_ = tx.Rollback()
			return err
		}
		upd = upd.SetOauthAccessToken(cipher)
	}
	if strings.TrimSpace(set.RefreshToken) != "" {
		cipher, err := d.encryptTokenForWrite(set.RefreshToken)
		if err != nil {
			_ = tx.Rollback()
			return err
		}
		upd = upd.SetOauthRefreshToken(cipher)
	}
	if hasAccessToken {
		// A fresh access token indicates recovery from prior OAuth auth/refresh errors. A refresh
		// carries the same scopes, though, so it doesn't settle a request for more access
		// (needs_more_access): only a sign-in (AuthenticatedAt set) does.
		upd = upd.SetOauthRefreshFailCount(0).SetOauthRefreshRetries(0).ClearOauthRefreshRetryAt()
		if set.AuthenticatedAt != nil {
			// A sign-in asked for the connector's saved scopes: record them, so a later refusal
			// can tell scopes waiting for a reconnect from scopes the provider didn't grant.
			upd = upd.SetOauthSigninScopes(current.OauthScopes)
		}
		if set.AuthenticatedAt != nil || current.Status != models.MCPServerStatusNeedsMoreAccess {
			upd = upd.SetStatus(models.MCPServerStatusActive).SetStatusReason("")
		}
	}
	switch {
	case set.AccessTokenExpiresAt != nil:
		upd = upd.SetOauthAccessTokenExpiresAt(set.AccessTokenExpiresAt.UTC())
	case hasAccessToken:
		// The old token's expiry says nothing about this one.
		upd = upd.ClearOauthAccessTokenExpiresAt()
	}
	if set.RefreshTokenExpiresAt != nil {
		upd = upd.SetOauthRefreshTokenExpiresAt(set.RefreshTokenExpiresAt.UTC())
	}
	if set.AuthenticatedAt != nil {
		upd = upd.SetOauthAuthenticatedAt(set.AuthenticatedAt.UTC())
	}
	if set.LastRefreshAt != nil {
		upd = upd.SetOauthLastRefreshAt(set.LastRefreshAt.UTC())
	}
	if err := saveOAuthTokensUpdate(ctx, upd, set.Replaces); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// MarkMCPServerOAuthRefreshFailure records a token request that brought no tokens. It returns
// ErrMCPOAuthTokensReplaced, and changes nothing, when failure.SignIn is no longer the connector's.
func (d *Datastore) MarkMCPServerOAuthRefreshFailure(ctx context.Context, userID, mcpServerID uuid.UUID, failure models.MCPOAuthRefreshFailure) error {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() {
		if v := recover(); v != nil {
			_ = tx.Rollback()
			panic(v)
		}
	}()

	current, upd, err := d.oauthTokensUpdate(ctx, tx, userID, mcpServerID, failure.SignIn)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	status := models.MCPServerStatusRefreshError
	if failure.Terminal {
		status = models.MCPServerStatusInvalid
	}
	if failure.Refused {
		upd = upd.AddOauthRefreshFailCount(1)
	}
	if failure.RetryAt != nil {
		upd = upd.AddOauthRefreshRetries(1).SetOauthRefreshRetryAt(failure.RetryAt.UTC())
	} else {
		upd = upd.SetOauthRefreshRetries(0).ClearOauthRefreshRetryAt()
	}
	// A transient failure doesn't replace needs_more_access: the sign-in it asks for fixes both,
	// and the next refresh would otherwise see no step-up to keep. A terminal one still wins.
	if failure.Terminal || current.Status != models.MCPServerStatusNeedsMoreAccess {
		upd = upd.SetStatus(status).SetStatusReason(strings.TrimSpace(failure.Reason))
	}
	if err := saveOAuthTokensUpdate(ctx, upd, failure.SignIn); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// ListOAuthMCPServersDueForRefresh returns connectors whose access token runs out before the given
// time or whose last refresh failed. Ones waiting for a later retry are left out here, not by the
// caller: enough of them would fill the limit and keep the others from being refreshed.
func (d *Datastore) ListOAuthMCPServersDueForRefresh(ctx context.Context, before time.Time, limit int) ([]*models.MCPServer, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := d.dbClient.MCPServer.Query().
		Where(
			entmcp.AuthModeEQ(models.MCPServerAuthModeOAuth),
			entmcp.StatusNotIn(models.MCPServerStatusDisabled, models.MCPServerStatusInvalid),
			entmcp.OauthAccessTokenNotNil(),
			entmcp.OauthRefreshTokenNotNil(),
			entmcp.Or(
				entmcp.OauthAccessTokenExpiresAtLTE(before),
				entmcp.StatusEQ(models.MCPServerStatusRefreshError),
			),
			entmcp.Or(entmcp.OauthRefreshRetryAtIsNil(), entmcp.OauthRefreshRetryAtLTE(time.Now().UTC())),
		).
		WithOwner().
		Limit(limit).
		Order(ent.Asc(entmcp.FieldOauthAccessTokenExpiresAt)).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*models.MCPServer, 0, len(rows))
	for _, row := range rows {
		m := d.toMCPServerModel(row)
		if m == nil {
			continue
		}
		out = append(out, m)
	}
	return out, nil
}

func (d *Datastore) MarkMCPServerOAuthExpiring(ctx context.Context, userID, mcpServerID uuid.UUID, reason string) error {
	// needs_more_access stays: a sign-in is already due, and it says more than "expiring".
	if _, err := d.dbClient.MCPServer.Update().
		Where(entmcp.ID(mcpServerID), entmcp.HasOwnerWith(user.ID(userID)),
			entmcp.StatusNEQ(models.MCPServerStatusNeedsMoreAccess)).
		SetStatus(models.MCPServerStatusExpiring).
		SetStatusReason(strings.TrimSpace(reason)).
		Save(ctx); err != nil {
		if d.logger != nil {
			d.logger.Warn("failed to mark mcp server expiring", zap.Error(err))
		}
		return err
	}
	return nil
}
