package server

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/job"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// Plugins end their work beside the HTTP server's own shutdown, on a lifecycle context that still
// runs, and Shutdown waits for them.
func TestShutdownRunsTheDrainsBeforeItEndsTheLifecycle(t *testing.T) {
	t.Parallel()
	lifecycle, cancel := context.WithCancel(context.Background())
	background, cancelBackground := context.WithCancel(context.Background())
	httpStopped, release := make(chan struct{}), make(chan struct{})
	s := &Server{
		logger: zap.NewNop(), server: &http.Server{},
		backgroundCancel: cancelBackground, lifecycleCtx: lifecycle, lifecycleCancel: cancel,
	}
	s.server.RegisterOnShutdown(func() { close(httpStopped) })
	drain := func(ctx context.Context) {
		_, bounded := ctx.Deadline()
		assert.True(t, bounded)
		<-httpStopped // neither waits for the other
		assert.Error(t, background.Err(), "work that can be done again does not wait for the drains")
		<-release
		assert.NoError(t, lifecycle.Err())
	}
	s.drains = append(s.drains, drain, drain)

	done := make(chan error, 1)
	go func() { done <- s.Shutdown(context.Background()) }()
	<-httpStopped
	select {
	case <-done:
		t.Fatal("Shutdown returned with a drain still running")
	case <-time.After(20 * time.Millisecond):
	}
	close(release)
	require.NoError(t, <-done)
	assert.Error(t, lifecycle.Err())
}

// What was cut off is recorded only once the drains are over: until then a turn may still finish, and
// a relay may be waiting for it.
func TestShutdownRecordsWhatWasCutOffAfterTheDrains(t *testing.T) {
	t.Parallel()
	drained, recorded := false, false
	s := &Server{logger: zap.NewNop(), server: &http.Server{}}
	s.drains = append(s.drains, func(context.Context) { drained = true })
	s.waitForTransfers = func(context.Context) error {
		assert.True(t, drained)
		recorded = true
		return nil
	}

	require.NoError(t, s.Shutdown(context.Background()))
	assert.True(t, recorded)
}

// The process must not end while a connector's new tokens are only in its memory.
func TestShutdownWaitsForATokenRefreshUnderWay(t *testing.T) {
	t.Parallel()
	for name, refreshing := range map[string]func(s *Server, saved chan struct{}){
		"by the sweep": func(s *Server, saved chan struct{}) { s.oauthSweeperDone = saved },
		"by a turn": func(s *Server, saved chan struct{}) {
			s.stopTokenRefreshes = func(context.Context) error { <-saved; return nil }
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			saved := make(chan struct{})
			s := &Server{logger: zap.NewNop(), server: &http.Server{}}
			refreshing(s, saved)

			done := make(chan error, 1)
			go func() { done <- s.Shutdown(context.Background()) }()
			select {
			case <-done:
				t.Fatal("Shutdown returned with a token refresh still running")
			case <-time.After(100 * time.Millisecond):
			}
			close(saved)
			require.NoError(t, <-done)
		})
	}
}

// A scheduled run that does not heed its cancelled context costs the shutdown its time for requests
// and drains, and nothing after that.
func TestShutdownGoesOnWithoutAScheduledRunThatDoesNotStop(t *testing.T) {
	t.Parallel()
	stuck := make(chan struct{})
	defer close(stuck)
	recorded := false
	s := &Server{
		logger: zap.NewNop(), server: &http.Server{},
		agentJobSchedulerCancel: func() { <-stuck },
		waitForTransfers:        func(context.Context) error { recorded = true; return nil },
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	done := make(chan error, 1)
	go func() { done <- s.Shutdown(ctx) }()
	select {
	case err := <-done:
		require.NoError(t, err)
		assert.True(t, recorded)
	case <-time.After(10 * time.Second):
		t.Fatal("Shutdown waited for the scheduled run")
	}
}

// An imported thread whose summary is cut off is released, so its next use starts the summary again
// rather than waiting for one that will never come.
func TestShutdownReleasesAThreadBeingSummarized(t *testing.T) {
	s, c := newTestServer(t)
	ctx := context.Background()
	u := c.User.Create().SetUsername("owner").SetEmail("owner@example.com").SetPasswordHash("x").SaveX(ctx)
	ch := c.Chat.Create().SetName("imported").SetSource("openai").SetOwner(u).SaveX(ctx)
	reading, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	var once sync.Once
	c.ChatMessage.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
		return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
			once.Do(func() { close(reading) })
			<-release
			return next.Query(ctx, q)
		})
	}))
	require.True(t, s.chatAgent.EnqueueThreadRehydration(ctx, u.ID, ch.ID, false))
	<-reading

	require.NoError(t, s.Shutdown(ctx))
	assert.Equal(t, job.StatusFailed, c.Job.Query().OnlyX(ctx).Status)
	assert.NotEqual(t, models.RehydrationStateProcessing, c.Chat.GetX(ctx, ch.ID).RehydrationState)
}

// A clean stop is no error: Start reporting one would end the process while Shutdown is still at
// work.
func TestStartReportsNoErrorForAShutdown(t *testing.T) {
	t.Parallel()
	s := &Server{logger: zap.NewNop(), server: &http.Server{Addr: "127.0.0.1:0"}}
	started := make(chan error, 1)
	go func() { started <- s.Start() }()
	require.NoError(t, s.Shutdown(context.Background()))
	assert.NoError(t, <-started) // also when the shutdown came first
}
