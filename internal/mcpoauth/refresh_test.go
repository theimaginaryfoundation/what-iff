package mcpoauth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

// refreshStore holds connectors that are due for a refresh, and what a sweep did to each.
type refreshStore struct {
	fakeStore
	due      []*models.MCPServer
	current  map[uuid.UUID]*models.MCPServer // as they are now, when that differs from the list
	saved    map[uuid.UUID]models.MCPOAuthTokenSet
	failures map[uuid.UUID]models.MCPOAuthRefreshFailure
}

func newRefreshStore(due ...*models.MCPServer) *refreshStore {
	return &refreshStore{due: due, current: map[uuid.UUID]*models.MCPServer{},
		saved: map[uuid.UUID]models.MCPOAuthTokenSet{}, failures: map[uuid.UUID]models.MCPOAuthRefreshFailure{}}
}

func (s *refreshStore) ListOAuthMCPServersDueForRefresh(context.Context, time.Time, int) ([]*models.MCPServer, error) {
	return s.due, nil
}

func (s *refreshStore) GetMCPServer(_ context.Context, _, id uuid.UUID) (*models.MCPServer, error) {
	if now, ok := s.current[id]; ok {
		if now == nil {
			return nil, datastore.ErrMCPServerNotFound
		}
		return now, nil
	}
	for _, server := range s.due {
		if server.ID == id {
			return server, nil
		}
	}
	return nil, datastore.ErrMCPServerNotFound
}

func (s *refreshStore) SaveMCPServerOAuthTokens(ctx context.Context, _, id uuid.UUID, set models.MCPOAuthTokenSet) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.saved[id] = set
	return s.saveErr
}

func (s *refreshStore) MarkMCPServerOAuthRefreshFailure(_ context.Context, _, id uuid.UUID, failure models.MCPOAuthRefreshFailure) error {
	s.failures[id] = failure
	return nil
}

// tokenServer answers every token request the same way and counts them.
func tokenServer(t *testing.T, status int, body string) (url string, requests *int) {
	t.Helper()
	requests = new(int)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		*requests++
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv.URL, requests
}

func dueConnector(tokenURL string) *models.MCPServer {
	return &models.MCPServer{ID: uuid.New(), UserID: uuid.New(), AuthMode: models.MCPServerAuthModeOAuth,
		OAuthTokenURL: tokenURL, OAuthRefreshToken: "rt-old"}
}

func TestRefreshDueConnectors_SavesTheNewTokens(t *testing.T) {
	for name, tc := range map[string]struct{ body, refreshToken string }{
		"a new refresh token":              {`{"access_token":"at","refresh_token":"rt-new","expires_in":3600}`, "rt-new"},
		"none, so the old one stays valid": {`{"access_token":"at","expires_in":3600}`, "rt-old"},
	} {
		t.Run(name, func(t *testing.T) {
			tokenURL, _ := tokenServer(t, http.StatusOK, tc.body)
			server := dueConnector(tokenURL)
			store := newRefreshStore(server)

			New(store, loopbackHTTPClient(), nil, Config{}).RefreshDueConnectors(context.Background(), time.Hour, 3)

			set := store.saved[server.ID]
			assert.Equal(t, "at", set.AccessToken)
			assert.Equal(t, tc.refreshToken, set.RefreshToken)
			assert.True(t, server.OAuthSignIn().Same(set.Replaces))
			assert.Nil(t, set.AuthenticatedAt, "a refresh is not a sign-in")
			assert.WithinDuration(t, time.Now().Add(time.Hour), *set.AccessTokenExpiresAt, time.Minute)
			assert.Empty(t, store.failures)
		})
	}
}

func TestRefreshDueConnectors_AssumesTheLastLifetimeWhenNoneIsGiven(t *testing.T) {
	tokenURL, _ := tokenServer(t, http.StatusOK, `{"access_token":"at"}`)
	timed, untimed := dueConnector(tokenURL), dueConnector(tokenURL)
	issued := time.Now().Add(-50 * time.Minute)
	expires := issued.Add(time.Hour)
	timed.OAuthLastRefreshAt, timed.OAuthAccessTokenExpiresAt = &issued, &expires
	store := newRefreshStore(timed, untimed)

	New(store, loopbackHTTPClient(), nil, Config{}).RefreshDueConnectors(context.Background(), time.Hour, 3)

	require.NotNil(t, store.saved[timed.ID].AccessTokenExpiresAt)
	assert.WithinDuration(t, time.Now().Add(time.Hour), *store.saved[timed.ID].AccessTokenExpiresAt, time.Minute)
	assert.Nil(t, store.saved[untimed.ID].AccessTokenExpiresAt)
}

func TestRefreshDueConnectors_OnlyARefusalCountsAgainstTheSignIn(t *testing.T) {
	for name, tc := range map[string]struct {
		status  int
		body    string
		refused bool
	}{
		"the refresh token was revoked":        {http.StatusBadRequest, `{"error":"invalid_grant"}`, true},
		"the client was removed":               {http.StatusUnauthorized, `{"error":"invalid_client"}`, true},
		"an error in a 200":                    {http.StatusOK, `{"error":"bad_refresh_token"}`, true},
		"a refusal without an error code":      {http.StatusBadRequest, `no`, true},
		"an error code with an unusual status": {http.StatusForbidden, `{"error":"access_denied"}`, true},
		"down":                                 {http.StatusServiceUnavailable, `try again later`, false},
		"failing, with an error code":          {http.StatusInternalServerError, `{"error":"invalid_grant"}`, false},
		"overloaded":                           {http.StatusTooManyRequests, `{"error":"invalid_request"}`, false},
		"temporarily unavailable":              {http.StatusBadRequest, `{"error":"temporarily_unavailable"}`, false},
		"a proxy's page":                       {http.StatusForbidden, `<html>`, false},
		"a maintenance page":                   {http.StatusOK, `<html>`, false},
		"no token in the answer":               {http.StatusOK, `{}`, false},
	} {
		t.Run(name, func(t *testing.T) {
			tokenURL, _ := tokenServer(t, tc.status, tc.body)
			server := dueConnector(tokenURL)
			server.OAuthRefreshFailCount = 2
			store := newRefreshStore(server)

			New(store, loopbackHTTPClient(), nil, Config{}).RefreshDueConnectors(context.Background(), time.Hour, 3)

			failure, ok := store.failures[server.ID]
			require.True(t, ok)
			assert.Equal(t, tc.refused, failure.Refused)
			assert.Equal(t, tc.refused, failure.Terminal, "the third refusal in a row ends the sign-in")
			assert.Equal(t, tc.refused, failure.RetryAt == nil, "a refusal is checked again at the next sweep")
			assert.True(t, server.OAuthSignIn().Same(failure.SignIn))
			assert.Empty(t, store.saved)
		})
	}
}

func TestRefreshDueConnectors_OneFailureDoesNotStopTheRest(t *testing.T) {
	tokenURL, _ := tokenServer(t, http.StatusOK, `{"access_token":"at"}`)
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	unreachable, works := dueConnector(gone.URL), dueConnector(tokenURL)
	store := newRefreshStore(unreachable, works)

	New(store, loopbackHTTPClient(), nil, Config{}).RefreshDueConnectors(context.Background(), time.Hour, 1)

	assert.False(t, store.failures[unreachable.ID].Terminal)
	assert.NotNil(t, store.failures[unreachable.ID].RetryAt)
	assert.Equal(t, "at", store.saved[works.ID].AccessToken)
}

// The rig covers a stop during the request too, but its database may not notice a cancelled save.
func TestRefreshDueConnectors_SavesWhatItGotWhenTheAppStops(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	tokens := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		stop()
		_, _ = w.Write([]byte(`{"access_token":"at"}`))
	}))
	t.Cleanup(tokens.Close)
	first, second := dueConnector(tokens.URL), dueConnector(tokens.URL)
	store := newRefreshStore(first, second)

	New(store, loopbackHTTPClient(), nil, Config{}).RefreshDueConnectors(ctx, time.Hour, 3)

	assert.Equal(t, "at", store.saved[first.ID].AccessToken)
	assert.NotContains(t, store.saved, second.ID)
	assert.Empty(t, store.failures)
}

// The list is minutes old by the time its last connectors are refreshed.
func TestRefreshDueConnectors_SkipsConnectorsThatMovedOn(t *testing.T) {
	tokenURL, requests := tokenServer(t, http.StatusOK, `{"access_token":"at"}`)
	signedInAgain, deleted := dueConnector(tokenURL), dueConnector(tokenURL)
	store := newRefreshStore(signedInAgain, deleted)
	newer := *signedInAgain
	newer.OAuthRefreshToken = "rt-newer"
	store.current[signedInAgain.ID] = &newer
	store.current[deleted.ID] = nil

	New(store, loopbackHTTPClient(), nil, Config{}).RefreshDueConnectors(context.Background(), time.Hour, 3)

	assert.Zero(t, *requests)
	assert.Empty(t, store.failures)
}

func TestRefreshDueConnectors_FailedSaveIsNotARefusal(t *testing.T) {
	tokenURL, _ := tokenServer(t, http.StatusOK, `{"access_token":"at"}`)
	store := newRefreshStore(dueConnector(tokenURL))
	store.saveErr = errors.New("database is away")

	New(store, loopbackHTTPClient(), nil, Config{}).RefreshDueConnectors(context.Background(), time.Hour, 1)

	assert.Empty(t, store.failures)
}

// slowStore takes a while to read a connector, and finds it deleted.
type slowStore struct {
	*refreshStore
	reads int
}

func (s *slowStore) GetMCPServer(context.Context, uuid.UUID, uuid.UUID) (*models.MCPServer, error) {
	s.reads++
	time.Sleep(maxSweepTime * 2 / 3)
	return nil, datastore.ErrMCPServerNotFound
}

func TestRefreshDueConnectors_LeavesTheRestToTheNextSweepAfterAWhile(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &slowStore{refreshStore: newRefreshStore(dueConnector(""), dueConnector(""), dueConnector(""), dueConnector(""))}

		New(store, loopbackHTTPClient(), nil, Config{}).RefreshDueConnectors(context.Background(), time.Hour, 3)

		assert.Equal(t, 2, store.reads)
	})
}

type brokenLocker struct{}

func (brokenLocker) TryAcquireSchedulerLeaderLock(context.Context, int64) (datastore.SchedulerLeaderLock, bool, error) {
	return nil, false, errors.New("this database has no advisory locks")
}

func TestSweep_RefreshesWithoutALockWhereThereIsNone(t *testing.T) {
	tokenURL, _ := tokenServer(t, http.StatusOK, `{"access_token":"at"}`)
	server := dueConnector(tokenURL)
	store := newRefreshStore(server)

	NewSweeper(New(store, loopbackHTTPClient(), nil, Config{}), brokenLocker{}, 0, 0, 0).Sweep(context.Background())

	assert.Equal(t, "at", store.saved[server.ID].AccessToken)
}

func TestRefreshRetryDelay(t *testing.T) {
	assert.Equal(t, time.Minute, refreshRetryDelay(0))
	assert.Equal(t, 2*time.Minute, refreshRetryDelay(1))
	assert.Equal(t, 16*time.Minute, refreshRetryDelay(4))
	assert.Equal(t, maxRefreshRetry, refreshRetryDelay(5))
	assert.Equal(t, maxRefreshRetry, refreshRetryDelay(1000))
}

// The log is the only place that says why a sign-in or a refresh failed. It must not hold the token
// endpoint's query, where a person may have put a key, nor a token.
func TestTokenFailuresAreLogged(t *testing.T) {
	refusing, _ := tokenServer(t, http.StatusBadRequest, `{"error":"invalid_grant","error_description":"token was revoked"}`)
	working, _ := tokenServer(t, http.StatusOK, `{"access_token":"at-secret"}`)
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	for name, tc := range map[string]struct {
		tokenURL, want string
		saveErr        error
	}{
		"refused":      {tokenURL: refusing, want: "invalid_grant: token was revoked"},
		"unreachable":  {tokenURL: gone.URL + "?key=k-secret", want: "oauth token request to " + strings.TrimPrefix(gone.URL, "http://") + " failed"},
		"save failure": {tokenURL: working, saveErr: errors.New("database is away"), want: "database is away"},
	} {
		t.Run(name, func(t *testing.T) {
			core, logs := observer.New(zap.WarnLevel)
			server := dueConnector(tc.tokenURL)
			store := newRefreshStore(server)
			store.server, store.saveErr = server, tc.saveErr
			svc := New(store, loopbackHTTPClient(), zap.New(core), Config{})
			logs.TakeAll()

			_, err := svc.FinishSignIn(context.Background(), server.UserID, SignInAnswer{State: "state", Code: "code-secret"})
			require.NoError(t, err)
			svc.RefreshDueConnectors(context.Background(), time.Hour, 3)

			entries := logs.All()
			require.Len(t, entries, 2, "one for the sign-in, one for the refresh")
			for _, e := range entries {
				fields := e.ContextMap()
				assert.Equal(t, server.ID.String(), fields["server_id"])
				assert.Equal(t, server.UserID.String(), fields["user_id"])
				assert.Contains(t, fields["error"], tc.want)
				assert.NotContains(t, fmt.Sprint(fields), "secret")
			}
		})
	}
}
