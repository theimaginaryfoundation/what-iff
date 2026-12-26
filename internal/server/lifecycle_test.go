package server

import (
	"context"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/gorilla/mux"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// A stop signal must let the requests already in flight finish. Start reporting a clean stop as an
// error would end the process while Shutdown is still waiting for them.
func TestStart_ReturnsNilOnShutdownAndLetsRequestsFinish(t *testing.T) {
	t.Parallel()
	started, release := make(chan struct{}), make(chan struct{})
	addr := freeAddress(t)
	s := &Server{logger: zap.NewNop(), server: &http.Server{
		Addr: addr,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			close(started)
			<-release
			_, _ = io.WriteString(w, "finished")
		}),
	}}

	startErr := make(chan error, 1)
	go func() { startErr <- s.Start() }()
	require.Eventually(t, func() bool {
		conn, err := net.Dial("tcp", addr)
		if err != nil {
			return false
		}
		return conn.Close() == nil
	}, 5*time.Second, 10*time.Millisecond, "the server never listened")

	body := make(chan string, 1)
	go func() { body <- getBody("http://" + addr) }()
	<-started

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	shutdownErr := make(chan error, 1)
	go func() { shutdownErr <- s.Shutdown(ctx) }()

	// Start returns as soon as the listener closes, before the request is done.
	assert.NoError(t, <-startErr)
	select {
	case <-shutdownErr:
		t.Fatal("Shutdown returned with a request still running")
	default:
	}
	close(release)
	assert.NoError(t, <-shutdownErr)
	assert.Equal(t, "finished", <-body)
}

func TestStart_ReportsAnAddressInUse(t *testing.T) {
	t.Parallel()
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer taken.Close()

	s := &Server{logger: zap.NewNop(), server: &http.Server{Addr: taken.Addr().String(), Handler: mux.NewRouter()}}
	assert.Error(t, s.Start())
}

func freeAddress(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer l.Close()
	return l.Addr().String()
}

// getBody returns the response body, or the error's text when the request or the read fails.
func getBody(url string) string { return bodyOf(http.Get(url)) } //nolint:gosec // a test server's own address

// postBody is getBody for a POST of body.
func postBody(url string, body io.Reader) string {
	return bodyOf(http.Post(url, "text/plain", body)) //nolint:gosec // a test server's own address
}

func bodyOf(resp *http.Response, err error) string {
	if err != nil {
		return err.Error()
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return err.Error()
	}
	return string(b)
}
