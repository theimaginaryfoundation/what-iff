package datastore

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

func newMCPOAuthSessionTest(t *testing.T) (*Datastore, uuid.UUID, *models.MCPServer, func(state string, expires time.Time)) {
	t.Helper()
	ds, cleanup := newMCPServerTestDatastore(t)
	t.Cleanup(cleanup)
	userID := createMCPServerTestUser(t, ds)
	server := baseMCPServerModel()
	server.AuthMode, server.OAuthClientID = models.MCPServerAuthModeOAuth, "client"
	created, err := ds.CreateMCPServer(context.Background(), userID, server)
	require.NoError(t, err)
	return ds, userID, created, func(state string, expires time.Time) {
		t.Helper()
		connector, err := ds.GetMCPServer(context.Background(), userID, created.ID)
		require.NoError(t, err)
		_, err = ds.CreateMCPOAuthSession(context.Background(), userID, *connector, state, "verifier", "https://app.example.com/chat", expires)
		require.NoError(t, err)
	}
}

func TestConsumeMCPOAuthSession_OnceAndOnlyForItsUser(t *testing.T) {
	ds, userID, server, start := newMCPOAuthSessionTest(t)
	ctx := context.Background()
	start("state", time.Now().Add(time.Minute))
	start("old", time.Now().Add(-time.Minute))

	_, _, err := ds.ConsumeMCPOAuthSession(ctx, uuid.New(), "state")
	require.ErrorIs(t, err, ErrMCPOAuthSessionOtherUser)
	_, _, err = ds.ConsumeMCPOAuthSession(ctx, userID, "old")
	require.ErrorIs(t, err, ErrMCPOAuthSessionExpired)
	for _, state := range []string{"unknown", ""} {
		_, _, err = ds.ConsumeMCPOAuthSession(ctx, userID, state)
		require.ErrorIs(t, err, ErrMCPOAuthSessionNotFound)
	}

	// Reading where to return to leaves the session as it is.
	redirect, err := ds.MCPOAuthSessionRedirect(ctx, "state")
	require.NoError(t, err)
	require.Equal(t, "https://app.example.com/chat", redirect)

	session, got, err := ds.ConsumeMCPOAuthSession(ctx, userID, "state")
	require.NoError(t, err, "another user's try doesn't use the session up")
	require.Equal(t, "verifier", session.CodeVerifier)
	require.Equal(t, userID, session.UserID)
	require.Equal(t, server.ID, got.ID)

	_, _, err = ds.ConsumeMCPOAuthSession(ctx, userID, "state")
	require.ErrorIs(t, err, ErrMCPOAuthSessionConsumed)
	_, err = ds.MCPOAuthSessionRedirect(ctx, "state")
	require.ErrorIs(t, err, ErrMCPOAuthSessionConsumed)
}

func TestTakenMCPOAuthSession_OnlyForItsUserAndOnceTaken(t *testing.T) {
	ds, userID, server, start := newMCPOAuthSessionTest(t)
	ctx := context.Background()
	start("state", time.Now().Add(time.Minute))
	_, _, err := ds.TakenMCPOAuthSession(ctx, userID, "state")
	require.ErrorIs(t, err, ErrMCPOAuthSessionNotFound)

	taken, _, err := ds.ConsumeMCPOAuthSession(ctx, userID, "state")
	require.NoError(t, err)
	require.NoError(t, ds.SaveMCPServerOAuthTokens(ctx, userID, server.ID, models.MCPOAuthTokenSet{AccessToken: "at"}))

	session, now, err := ds.TakenMCPOAuthSession(ctx, userID, "state")
	require.NoError(t, err)
	require.WithinDuration(t, *taken.ConsumedAt, *session.ConsumedAt, time.Millisecond)
	require.Equal(t, server.ID, session.MCPServerID)
	require.True(t, now.OAuthHasAccessToken, "the connector as it is, not as it was when the sign-in was taken")
	for _, other := range []struct {
		user  uuid.UUID
		state string
	}{{uuid.New(), "state"}, {userID, "unknown"}} {
		_, _, err = ds.TakenMCPOAuthSession(ctx, other.user, other.state)
		require.ErrorIs(t, err, ErrMCPOAuthSessionNotFound)
	}
}

func TestConsumeMCPOAuthSession_RequestsAtTheSameTime(t *testing.T) {
	ds, userID, _, start := newMCPOAuthSessionTest(t)
	start("state", time.Now().Add(time.Minute))
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		wg.Go(func() { _, _, errs[i] = ds.ConsumeMCPOAuthSession(context.Background(), userID, "state") })
	}
	wg.Wait()
	taken := 0
	for _, err := range errs {
		if err == nil {
			taken++
		} else if !errors.Is(err, ErrMCPOAuthSessionConsumed) {
			t.Errorf("unexpected error: %v", err)
		}
	}
	require.Equal(t, 1, taken)
}

// The provider's address was taken from the copy that was read, so the session must be for that one too.
func TestCreateMCPOAuthSession_RefusesAConnectorThatMovedSinceItWasRead(t *testing.T) {
	ds, userID, server, _ := newMCPOAuthSessionTest(t)
	ctx := context.Background()
	read, err := ds.GetMCPServer(ctx, userID, server.ID)
	require.NoError(t, err)
	moved := *read
	moved.OAuthTokenURL = "https://elsewhere.example.com/token"
	_, err = ds.UpdateMCPServer(ctx, userID, moved, models.MCPServerAuthTokenUpdate{}, models.MCPOAuthSecretUpdate{}, nil)
	require.NoError(t, err)

	_, err = ds.CreateMCPOAuthSession(ctx, userID, *read, "state", "verifier", "", time.Now().Add(time.Minute))
	require.ErrorIs(t, err, ErrMCPOAuthConnectorNotReady)
	_, err = ds.MCPOAuthSessionRedirect(ctx, "state")
	require.ErrorIs(t, err, ErrMCPOAuthSessionNotFound)
	_, err = ds.CreateMCPOAuthSession(ctx, uuid.New(), *read, "state", "verifier", "", time.Now().Add(time.Minute))
	require.ErrorIs(t, err, ErrMCPServerNotFound)
}

// A sign-in under way is for the connector as it was: neither it nor its tokens carry over to another
// server or client.
func TestUpdateMCPServer_EndsASignInWhenTheConnectorMoves(t *testing.T) {
	ds, userID, server, start := newMCPOAuthSessionTest(t)
	ctx := context.Background()
	update := func(change func(*models.MCPServer)) {
		t.Helper()
		next, err := ds.GetMCPServer(ctx, userID, server.ID)
		require.NoError(t, err)
		change(next)
		_, err = ds.UpdateMCPServer(ctx, userID, *next, models.MCPServerAuthTokenUpdate{}, models.MCPOAuthSecretUpdate{}, nil)
		require.NoError(t, err)
	}

	start("renamed", time.Now().Add(time.Minute))
	update(func(s *models.MCPServer) { s.Name = "Renamed" })
	_, asked, err := ds.ConsumeMCPOAuthSession(ctx, userID, "renamed")
	require.NoError(t, err)

	start("moved", time.Now().Add(time.Minute))
	began := time.Now().UTC()
	require.NoError(t, ds.SaveMCPServerOAuthTokens(ctx, userID, server.ID, models.MCPOAuthTokenSet{
		AccessToken: "at", RefreshToken: "rt", AuthenticatedAt: &began, IssuedFor: asked}))
	refreshing, err := ds.GetMCPServer(ctx, userID, server.ID)
	require.NoError(t, err)
	update(func(s *models.MCPServer) { s.ServerURL = "https://elsewhere.example.com/mcp" })

	_, _, err = ds.ConsumeMCPOAuthSession(ctx, userID, "moved")
	require.ErrorIs(t, err, ErrMCPOAuthSessionNotFound)
	for name, set := range map[string]models.MCPOAuthTokenSet{
		"a sign-in's tokens": {AccessToken: "late", AuthenticatedAt: &began, IssuedFor: asked},
		"a refresh's tokens": {AccessToken: "late", Replaces: refreshing.OAuthSignIn()},
	} {
		require.ErrorIs(t, ds.SaveMCPServerOAuthTokens(ctx, userID, server.ID, set), ErrMCPOAuthTokensReplaced, name)
	}
	got, err := ds.GetMCPServer(ctx, userID, server.ID)
	require.NoError(t, err)
	require.Empty(t, got.OAuthAccessToken)
}
