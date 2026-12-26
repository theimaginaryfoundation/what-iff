package datastore

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

func TestMarkMCPServerNeedsMoreAccess_RefreshKeepsItSignInClearsIt(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createMCPServerTestUser(t, ds)
	server := baseMCPServerModel()
	server.AuthMode = models.MCPServerAuthModeOAuth
	server.OAuthScopes = []string{"repo:read"}
	created, err := ds.CreateMCPServer(ctx, userID, server)
	require.NoError(t, err)

	require.ErrorIs(t, ds.MarkMCPServerNeedsMoreAccess(ctx, uuid.New(), created.ID, []string{"x"}, nil, "r"), ErrMCPServerNotFound, "another user's connector")
	require.NoError(t, ds.MarkMCPServerNeedsMoreAccess(ctx, userID, created.ID, []string{"repo:read", "repo:write"}, []string{"repo:read"}, "needs repo:write"))
	got, err := ds.GetMCPServer(ctx, userID, created.ID)
	require.NoError(t, err)
	require.Equal(t, models.MCPServerStatusNeedsMoreAccess, got.Status)
	require.Equal(t, "needs repo:write", got.StatusReason)
	require.Equal(t, []string{"repo:read", "repo:write"}, got.OAuthScopes)

	// A refresh carries the old scopes, so it doesn't settle the request.
	now := time.Now().UTC()
	require.NoError(t, ds.SaveMCPServerOAuthTokens(ctx, userID, created.ID, models.MCPOAuthTokenSet{AccessToken: "refreshed", LastRefreshAt: &now}))
	got, err = ds.GetMCPServer(ctx, userID, created.ID)
	require.NoError(t, err)
	require.Equal(t, models.MCPServerStatusNeedsMoreAccess, got.Status)
	require.Equal(t, "needs repo:write", got.StatusReason)

	// A sign-in does.
	require.NoError(t, ds.SaveMCPServerOAuthTokens(ctx, userID, created.ID, models.MCPOAuthTokenSet{AccessToken: "signed-in", AuthenticatedAt: &now, LastRefreshAt: &now}))
	got, err = ds.GetMCPServer(ctx, userID, created.ID)
	require.NoError(t, err)
	require.Equal(t, models.MCPServerStatusActive, got.Status)
	require.Equal(t, "", got.StatusReason)
	require.Equal(t, []string{"repo:read", "repo:write"}, got.OAuthScopes, "the scopes asked for are kept")
}

// QA TC8: a refresh close to expiry first marks the connector expiring; that mustn't replace
// needs_more_access, or the refresh after it would clear it.
func TestMarkMCPServerOAuthExpiring_KeepsNeedsMoreAccess(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()
	userID := createMCPServerTestUser(t, ds)
	server := baseMCPServerModel()
	server.AuthMode = models.MCPServerAuthModeOAuth
	created, err := ds.CreateMCPServer(ctx, userID, server)
	require.NoError(t, err)

	require.NoError(t, ds.MarkMCPServerNeedsMoreAccess(ctx, userID, created.ID, []string{"repo:write"}, nil, "needs repo:write"))
	require.NoError(t, ds.MarkMCPServerOAuthExpiring(ctx, userID, created.ID, "expires soon"))
	now := time.Now().UTC()
	require.NoError(t, ds.SaveMCPServerOAuthTokens(ctx, userID, created.ID, models.MCPOAuthTokenSet{AccessToken: "refreshed", LastRefreshAt: &now}))
	got, err := ds.GetMCPServer(ctx, userID, created.ID)
	require.NoError(t, err)
	require.Equal(t, models.MCPServerStatusNeedsMoreAccess, got.Status)
	require.Nil(t, got.OAuthSignInScopes, "a refresh isn't a sign-in")
}

// A transient refresh failure keeps needs_more_access (and the refresh after it keeps it too);
// a terminal one replaces it.
func TestMarkMCPServerOAuthRefreshFailure_TransientKeepsNeedsMoreAccess(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()
	userID := createMCPServerTestUser(t, ds)
	server := baseMCPServerModel()
	server.AuthMode = models.MCPServerAuthModeOAuth
	created, err := ds.CreateMCPServer(ctx, userID, server)
	require.NoError(t, err)

	require.NoError(t, ds.MarkMCPServerNeedsMoreAccess(ctx, userID, created.ID, []string{"repo:write"}, nil, "needs repo:write"))
	require.NoError(t, ds.MarkMCPServerOAuthRefreshFailure(ctx, userID, created.ID, models.MCPOAuthRefreshFailure{Reason: "refresh failed", Refused: true}))
	now := time.Now().UTC()
	require.NoError(t, ds.SaveMCPServerOAuthTokens(ctx, userID, created.ID, models.MCPOAuthTokenSet{AccessToken: "refreshed", LastRefreshAt: &now}))
	got, err := ds.GetMCPServer(ctx, userID, created.ID)
	require.NoError(t, err)
	require.Equal(t, models.MCPServerStatusNeedsMoreAccess, got.Status)
	require.Equal(t, "needs repo:write", got.StatusReason)

	require.NoError(t, ds.MarkMCPServerOAuthRefreshFailure(ctx, userID, created.ID, models.MCPOAuthRefreshFailure{Reason: "refresh token revoked", Refused: true, Terminal: true}))
	got, err = ds.GetMCPServer(ctx, userID, created.ID)
	require.NoError(t, err)
	require.Equal(t, models.MCPServerStatusInvalid, got.Status)
}
