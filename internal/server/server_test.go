package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gorilla/mux"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry/telemetrytest"
)

func TestMetricsMiddlewareRecordsRouteTemplateAndStatusClass(t *testing.T) {
	t.Parallel()
	tm := telemetrytest.New(t)
	s := &Server{router: mux.NewRouter(), telemetry: &telemetry.Telemetry{Metrics: tm.Metrics}}
	s.router.Use(s.metricsMiddleware)
	s.router.HandleFunc("/chat/{id}", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}).Methods(http.MethodGet)

	s.router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/chat/123", nil))

	require.Equal(t, uint64(1), tm.HistogramCount(t, telemetry.HTTPServerDuration.Name,
		telemetry.AttrHTTPMethod.String(http.MethodGet),
		telemetry.AttrHTTPRoute.String("/chat/{id}"),
		telemetry.AttrHTTPStatusClass.String("4xx"),
	))
}

// Exports and imports stop when the background context is cancelled and then write how they ended,
// so Shutdown cancels it first and does not return, letting the process exit, before they have.
func TestShutdownWaitsForInterruptedTransfers(t *testing.T) {
	t.Parallel()
	background, cancel := context.WithCancel(context.Background())
	defer cancel()
	ended := false
	s := &Server{server: &http.Server{}, backgroundCancel: cancel, waitForTransfers: func(ctx context.Context) error {
		require.NoError(t, ctx.Err())
		_, bounded := ctx.Deadline()
		require.True(t, bounded, "a stuck transfer must not hold the process")
		require.Error(t, background.Err())
		ended = true
		return nil
	}}

	drained, stop := context.WithCancel(context.Background())
	stop() // the HTTP drain used up its time
	_ = s.Shutdown(drained)
	require.True(t, ended)
}

func TestNormalizeMetricRoutePattern(t *testing.T) {
	t.Parallel()

	tests := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"   ", ""},
		{"/api/foo", "/api/foo"},
		{"api/foo", "/api/foo"},
		{"/api//v1//x", "/api/v1/x"},
		{"  /x/y  ", "/x/y"},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%q", tt.in), func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.want, normalizeMetricRoutePattern(tt.in))
		})
	}
}

func TestMetricHTTPRoute_matchedUsesTemplate(t *testing.T) {
	t.Parallel()

	r := mux.NewRouter()
	var got string
	r.HandleFunc("/api/widgets/{id}", func(w http.ResponseWriter, req *http.Request) {
		got = metricHTTPRoute(req)
	}).Methods(http.MethodGet)

	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/widgets/abc", nil))
	assert.Equal(t, "/api/widgets/{id}", got)
}

func TestMetricHTTPRoute_unmatched(t *testing.T) {
	t.Parallel()

	r := mux.NewRouter()
	var got string
	r.NotFoundHandler = http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		got = metricHTTPRoute(req)
	})
	r.HandleFunc("/ok", func(http.ResponseWriter, *http.Request) {}).Methods(http.MethodGet)

	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/no-such-path", nil))
	assert.Equal(t, metricRouteUnmatched, got)
}

func TestUnmatchedRoutesCarryCORSHeaders(t *testing.T) {
	t.Parallel()
	const origin = "https://app.example.com"
	s := &Server{router: mux.NewRouter(), config: &Config{AllowedOrigins: []string{origin}}}
	s.setupMiddleware()
	// Same shape as setupRoutes: API routes live on an /api subrouter.
	api := s.router.PathPrefix("/api").Subrouter()
	api.HandleFunc("/known", func(w http.ResponseWriter, _ *http.Request) {}).Methods(http.MethodGet)

	for _, tt := range []struct {
		name, method, path string
		want               int
	}{
		{"switched-off plugin route", http.MethodGet, "/api/buzz/bindings", http.StatusNotFound},
		{"wrong method", http.MethodDelete, "/api/known", http.StatusMethodNotAllowed},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			req := httptest.NewRequest(tt.method, tt.path, nil)
			req.Header.Set("Origin", origin)
			rec := httptest.NewRecorder()
			s.router.ServeHTTP(rec, req)
			assert.Equal(t, tt.want, rec.Code)
			assert.Equal(t, origin, rec.Header().Get("Access-Control-Allow-Origin"), "a cross-origin caller must be able to read the status")
		})
	}
}

// The CORS headers depend on the caller's origin, so a cache must keep one answer per origin, also of
// an origin that was refused.
func TestAnswersVaryByOrigin(t *testing.T) {
	t.Parallel()
	s := &Server{router: mux.NewRouter(), config: &Config{AllowedOrigins: []string{"https://app.example.com"}}}
	s.setupMiddleware()
	s.router.HandleFunc("/known", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Add("Vary", "Accept")
	}).Methods(http.MethodGet)

	for _, origin := range []string{"https://app.example.com", "https://other.example.com", ""} {
		for _, method := range []string{http.MethodGet, http.MethodOptions} {
			for _, path := range []string{"/known", "/unknown"} {
				req := httptest.NewRequest(method, path, nil)
				req.Header.Set("Origin", origin)
				rec := httptest.NewRecorder()
				s.router.ServeHTTP(rec, req)
				assert.Contains(t, rec.Header().Values("Vary"), "Origin", "%s %s from %q", method, path, origin)
			}
		}
	}
}

// Share links and export download links carry their credential in the path, so they are never traced.
func TestTraced_LeavesLinksWithCredentialsOut(t *testing.T) {
	for path, want := range map[string]bool{
		"/api/shared/AAAAAAAAAAAAAAAAAAAAAA":                  false,
		"/api/shared/AAAAAAAAAAAAAAAAAAAAAA/files/index.html": false,
		"/api/export-download/token":                          false,
		"/api/export-download/token/file":                     false,
		"/api/share-links/files/abc":                          true,
		"/api/chat":                                           true,
	} {
		require.Equal(t, want, traced(httptest.NewRequest(http.MethodGet, path, nil)), path)
	}
}
