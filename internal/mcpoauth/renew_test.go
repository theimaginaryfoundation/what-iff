package mcpoauth

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// signedIn is a connector whose access token has been in use for an hour.
func signedIn(tokenURL string) *models.MCPServer {
	server := dueConnector(tokenURL)
	hourAgo := time.Now().Add(-time.Hour)
	server.ServerURL, server.Status = "https://mcp.example.com/mcp", models.MCPServerStatusActive
	server.OAuthAccessToken, server.OAuthHasRefreshToken, server.OAuthLastRefreshAt = "at-old", true, &hourAgo
	return server
}

func TestRenewAccessToken_AsksOnlyWhenItCanHelp(t *testing.T) {
	soon, longAgo, justNow := time.Now().Add(time.Minute), time.Now().Add(-time.Minute), time.Now().Add(-10*time.Second)
	for name, tc := range map[string]struct {
		saved func(*models.MCPServer)
		asks  bool
		want  string // the token that comes back, when nobody is asked
	}{
		"a token in use for a while":             {func(*models.MCPServer) {}, true, ""},
		"a connector from before this was noted": {func(s *models.MCPServer) { s.OAuthLastRefreshAt = nil }, true, ""},
		"a new token":                            {func(s *models.MCPServer) { s.OAuthLastRefreshAt = &justNow }, false, ""},
		"a new token that ran out": {func(s *models.MCPServer) {
			s.OAuthLastRefreshAt, s.OAuthAccessTokenExpiresAt = &justNow, &justNow
		}, true, ""},
		"replaced meanwhile":             {func(s *models.MCPServer) { s.OAuthAccessToken = "at-new" }, false, "at-new"},
		"replaced, for another address":  {func(s *models.MCPServer) { s.OAuthAccessToken, s.ServerURL = "at-new", "https://other.example.com/mcp" }, false, ""},
		"signed out meanwhile":           {func(s *models.MCPServer) { s.OAuthAccessToken, s.OAuthRefreshToken = "", "" }, false, ""},
		"changed to a key":               {func(s *models.MCPServer) { s.AuthMode = models.MCPServerAuthModeHeader }, false, ""},
		"a refresh token it can't read":  {func(s *models.MCPServer) { s.OAuthRefreshToken = "" }, false, ""},
		"a pause after no answer":        {func(s *models.MCPServer) { s.OAuthRefreshRetryAt = &soon }, false, ""},
		"after the pause":                {func(s *models.MCPServer) { s.OAuthRefreshRetryAt = &longAgo }, true, ""},
		"a refusal counted before":       {func(s *models.MCPServer) { s.OAuthRefreshFailCount = 1 }, false, ""},
		"failed, so it is the sweep's":   {func(s *models.MCPServer) { s.Status = models.MCPServerStatusRefreshError }, false, ""},
		"invalid":                        {func(s *models.MCPServer) { s.Status = models.MCPServerStatusInvalid }, false, ""},
		"turned off":                     {func(s *models.MCPServer) { s.Status = models.MCPServerStatusDisabled }, false, ""},
		"a request for more access open": {func(s *models.MCPServer) { s.Status = models.MCPServerStatusNeedsMoreAccess }, true, ""},
	} {
		t.Run(name, func(t *testing.T) {
			tokenURL, requests := tokenServer(t, http.StatusOK, `{"access_token":"at","expires_in":3600}`)
			refused := signedIn(tokenURL)
			saved := *refused
			tc.saved(&saved)
			store := newRefreshStore(&saved)

			got := New(store, loopbackHTTPClient(), nil, Config{}).RenewAccessToken(context.Background(), refused)

			assert.Equal(t, tc.asks, *requests == 1)
			assert.Equal(t, tc.asks, store.saved[saved.ID].AccessToken == "at")
			if tc.want == "" {
				assert.Nil(t, got, "this store does not hand out what was saved")
			} else {
				require.NotNil(t, got)
				assert.Equal(t, tc.want, got.OAuthAccessToken)
			}
		})
	}
}

// A turn may have refreshed a connector after the sweep listed it. Its sign-in can look the same as
// before: a provider may let it keep its refresh token, and a failure changes neither token.
func TestRefreshConnector_LeavesOneThatWasJustRefreshed(t *testing.T) {
	for name, refreshed := range map[string]func(*models.MCPServer){
		"with a new token": func(s *models.MCPServer) { s.OAuthAccessToken = "at-new" },
		"but refused":      func(s *models.MCPServer) { s.OAuthRefreshFailCount++ },
		"without answer":   func(s *models.MCPServer) { s.OAuthRefreshRetries++ },
	} {
		t.Run(name, func(t *testing.T) {
			tokenURL, requests := tokenServer(t, http.StatusOK, `{"access_token":"at"}`)
			listed := signedIn(tokenURL)
			current := *listed
			refreshed(&current)
			store := newRefreshStore(listed)
			store.current[listed.ID] = &current

			New(store, loopbackHTTPClient(), nil, Config{}).RefreshDueConnectors(context.Background(), time.Hour, 3)

			assert.Zero(t, *requests)
		})
	}
}

// keepingStore has one connector and hands out the tokens that were saved for it.
type keepingStore struct {
	fakeStore
	mu     sync.Mutex
	server models.MCPServer
}

func (s *keepingStore) GetMCPServer(context.Context, uuid.UUID, uuid.UUID) (*models.MCPServer, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	current := s.server
	return &current, nil
}

func (s *keepingStore) SaveMCPServerOAuthTokens(_ context.Context, _, _ uuid.UUID, set models.MCPOAuthTokenSet) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.server.OAuthAccessToken, s.server.OAuthRefreshToken, s.server.OAuthLastRefreshAt = set.AccessToken, set.RefreshToken, set.LastRefreshAt
	return nil
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Turns that meet the ended token at once share one refresh, and one that is stopped does not take it
// from the others.
func TestRenewAccessToken_OneRefreshForEveryoneWaiting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		requests, answer := 0, make(chan struct{})
		signInServer := &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
			requests++
			<-answer
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"access_token":"at-new"}`))}, nil
		})}
		refused := signedIn("https://auth.example.com/token")
		svc := New(&keepingStore{server: *refused}, signInServer, nil, Config{})
		stopped, stop := context.WithCancel(context.Background())

		var turns sync.WaitGroup
		turns.Go(func() { assert.Nil(t, svc.RenewAccessToken(stopped, refused)) })
		synctest.Wait()
		for range 3 {
			turns.Go(func() {
				got := svc.RenewAccessToken(context.Background(), refused)
				if assert.NotNil(t, got) {
					assert.Equal(t, "at-new", got.OAuthAccessToken)
				}
			})
		}
		synctest.Wait()
		stop()
		synctest.Wait()
		close(answer)
		turns.Wait()

		assert.Equal(t, 1, requests)
	})
}

func TestRenewAccessToken_WithoutDatabaseLocks(t *testing.T) {
	tokenURL, requests := tokenServer(t, http.StatusOK, `{"access_token":"at"}`)
	server := signedIn(tokenURL)

	New(newRefreshStore(server), loopbackHTTPClient(), nil, Config{Locks: brokenLocker{}}).RenewAccessToken(context.Background(), server)

	assert.Equal(t, 1, *requests)
}

// otherInstance holds every lock until it is released, as another app instance would.
type otherInstance struct {
	mu       sync.Mutex
	released bool
	keys     []int64
	// err is the answer instead, when set.
	err error
}

func (o *otherInstance) TryAcquireSchedulerLeaderLock(_ context.Context, key int64) (datastore.SchedulerLeaderLock, bool, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.keys = append(o.keys, key)
	if o.released {
		return freeLock{}, true, nil
	}
	return nil, false, o.err
}

type freeLock struct{}

func (freeLock) IsHealthy(context.Context) (bool, error) { return true, nil }
func (freeLock) Release(context.Context) error           { return nil }
func (freeLock) Key() int64                              { return 0 }

func TestLockConnector_WaitsForAnotherInstance(t *testing.T) {
	for name, lockErr := range map[string]error{
		"that holds the lock":           nil,
		"when there is no answer":       context.DeadlineExceeded,
		"when the database is too busy": errors.New("pq: canceling statement due to user request"), // the driver's own words for a timeout
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				other := &otherInstance{err: lockErr}
				svc := New(newRefreshStore(), loopbackHTTPClient(), nil, Config{Locks: other})
				id := uuid.New()

				started := time.Now()
				_, err := svc.lockConnector(context.Background(), id)
				require.ErrorIs(t, err, context.DeadlineExceeded)
				assert.Equal(t, maxLockWait, time.Since(started))

				stopped, stop := context.WithCancel(context.Background())
				stop()
				started = time.Now()
				_, err = svc.lockConnector(stopped, id)
				require.ErrorIs(t, err, context.Canceled)
				assert.Zero(t, time.Since(started))

				time.AfterFunc(time.Second, func() {
					other.mu.Lock()
					defer other.mu.Unlock()
					other.released = true
				})
				unlock, err := svc.lockConnector(context.Background(), id)
				require.NoError(t, err, "giving up leaves nothing locked")
				unlock()
				assert.Equal(t, connectorLockKey(id), other.keys[0])
			})
		})
	}
}

func TestConnectorLockKey(t *testing.T) {
	id := uuid.New()
	assert.Equal(t, connectorLockKey(id), connectorLockKey(id))
	assert.NotEqual(t, connectorLockKey(id), connectorLockKey(uuid.New()))
}

// Every refresh needs a database connection besides the one its lock holds.
func TestLockConnector_LeavesConnectionsForSaving(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		svc := New(newRefreshStore(), loopbackHTTPClient(), nil, Config{Locks: &otherInstance{released: true}})
		var unlock func()
		for range maxLocksHeld {
			var err error
			unlock, err = svc.lockConnector(context.Background(), uuid.New())
			require.NoError(t, err)
		}
		waiting := uuid.New()
		_, err := svc.lockConnector(context.Background(), waiting)
		require.ErrorIs(t, err, context.DeadlineExceeded)

		time.AfterFunc(time.Second, unlock)
		_, err = svc.lockConnector(context.Background(), waiting)
		require.NoError(t, err)
	})
}

func TestStopRefreshes_WaitsForTheOnesUnderWay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		svc := New(newRefreshStore(), loopbackHTTPClient(), nil, Config{})
		unlock, err := svc.lockConnector(context.Background(), uuid.New())
		require.NoError(t, err)

		short, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		require.ErrorIs(t, svc.StopRefreshes(short), context.DeadlineExceeded)
		time.AfterFunc(time.Second, unlock)
		require.NoError(t, svc.StopRefreshes(context.Background()))
	})
}

// Turns go on until the process ends. One that sent a refresh token now would not live to save the
// answer.
func TestStopRefreshes_StartsNoMore(t *testing.T) {
	tokenURL, requests := tokenServer(t, http.StatusOK, `{"access_token":"at"}`)
	server := signedIn(tokenURL)
	svc := New(newRefreshStore(server), loopbackHTTPClient(), nil, Config{})
	require.NoError(t, svc.StopRefreshes(context.Background()))

	assert.Nil(t, svc.RenewAccessToken(context.Background(), server))
	assert.Zero(t, *requests)
}

func TestStopRefreshes_EndsTheWaitForAnotherInstance(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		svc := New(newRefreshStore(), loopbackHTTPClient(), nil, Config{Locks: &otherInstance{}})
		waited := make(chan error, 1)
		go func() {
			_, err := svc.lockConnector(context.Background(), uuid.New())
			waited <- err
		}()
		synctest.Wait()
		started := time.Now()

		require.NoError(t, svc.StopRefreshes(context.Background()))

		require.ErrorIs(t, <-waited, context.Canceled)
		assert.Zero(t, time.Since(started))
	})
}
