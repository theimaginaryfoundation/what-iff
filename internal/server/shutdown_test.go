package server

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// Plugins end their work beside the HTTP server's own shutdown, on a lifecycle context that still
// runs, and Shutdown waits for them.
func TestShutdownRunsTheDrainsBeforeItEndsTheLifecycle(t *testing.T) {
	t.Parallel()
	lifecycle, cancel := context.WithCancel(context.Background())
	httpStopped, release := make(chan struct{}), make(chan struct{})
	s := &Server{logger: zap.NewNop(), server: &http.Server{}, lifecycleCtx: lifecycle, lifecycleCancel: cancel}
	s.server.RegisterOnShutdown(func() { close(httpStopped) })
	drain := func(ctx context.Context) {
		_, bounded := ctx.Deadline()
		assert.True(t, bounded)
		<-httpStopped // neither waits for the other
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
