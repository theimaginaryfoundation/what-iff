package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/mux"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/handlers/handlerutils"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry/telemetrytest"
)

// testServerTimeout stands in for Config's ReadTimeout and WriteTimeout.
const testServerTimeout = 300 * time.Millisecond

// serveThroughMiddleware serves handler at / behind the server's own middleware, which wraps the
// ResponseWriter handlers get, with short timeouts.
func serveThroughMiddleware(t *testing.T, handler http.HandlerFunc) string {
	t.Helper()
	tm := telemetrytest.New(t)
	s := &Server{router: mux.NewRouter(), config: &Config{}, telemetry: &telemetry.Telemetry{Metrics: tm.Metrics}}
	s.setupMiddleware()
	s.router.HandleFunc("/", handler)
	ts := httptest.NewUnstartedServer(s.router)
	ts.Config.ReadTimeout, ts.Config.WriteTimeout = testServerTimeout, testServerTimeout
	ts.Start()
	t.Cleanup(ts.Close)
	return ts.URL
}

func TestDeadlines_ASlowHandlerThatAskedForTimeIsAnswered(t *testing.T) {
	t.Parallel()
	url := serveThroughMiddleware(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		handlerutils.RefreshResponseWriteDeadline(w, zap.NewNop(), 10*time.Second)
		select {
		case <-time.After(3 * testServerTimeout):
			_, _ = io.WriteString(w, "answered")
		case <-r.Context().Done():
			_, _ = io.WriteString(w, "the request was cancelled")
		}
	})
	require.Equal(t, "answered", postBody(url, strings.NewReader("{}")))
}

func TestDeadlines_ASlowUploadThatAskedForTimeIsRead(t *testing.T) {
	t.Parallel()
	url := serveThroughMiddleware(t, func(w http.ResponseWriter, r *http.Request) {
		handlerutils.AllowSlowUpload(w, zap.NewNop(), 1<<20)
		b, err := io.ReadAll(r.Body)
		if err != nil {
			_, _ = io.WriteString(w, err.Error())
			return
		}
		_, _ = w.Write(b)
	})
	require.Equal(t, "first second", postBody(url, slowBody("first ", "second", 2*testServerTimeout)))
}

// slowBody sends first, waits, then sends second.
func slowBody(first, second string, wait time.Duration) io.Reader {
	pr, pw := io.Pipe()
	go func() {
		_, _ = io.Copy(pw, strings.NewReader(first))
		time.Sleep(wait)
		_, _ = io.Copy(pw, strings.NewReader(second))
		_ = pw.Close()
	}()
	return pr
}
