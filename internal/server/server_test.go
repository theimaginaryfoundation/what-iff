package server

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gorilla/mux"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/handlerutils"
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

// Trying a sandbox door's rule, or generating a personality, takes longer than the server's write
// timeout. The handler extends its own deadline, which has to get through the middleware.
func TestMetricsMiddleware_AHandlerCanExtendItsDeadline(t *testing.T) {
	t.Parallel()
	s := &Server{router: mux.NewRouter()}
	s.router.Use(s.metricsMiddleware)
	s.router.HandleFunc("/slow", func(w http.ResponseWriter, _ *http.Request) {
		handlerutils.RefreshResponseWriteDeadline(w, time.Minute)
		time.Sleep(300 * time.Millisecond)
		_, _ = w.Write([]byte("done"))
	})
	srv := httptest.NewUnstartedServer(s.router)
	srv.Config.WriteTimeout = 100 * time.Millisecond
	srv.Start()
	defer srv.Close()

	res, err := http.Get(srv.URL + "/slow")
	require.NoError(t, err)
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	assert.Equal(t, "done", string(body))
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
