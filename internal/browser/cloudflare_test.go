package browser

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCloudflareHost_WaitsWhenToldTo(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		retryAfter string
		limit      time.Duration
		calls      int32
		ok         bool
	}{
		"a moment":                     {"1", time.Minute, 2, true},
		"longer than a person waits":   {"3600", time.Minute, 1, false},
		"no word on when":              {"", time.Minute, 1, false},
		"longer than the caller waits": {"5", time.Second, 1, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "Bearer secret", r.Header.Get("Authorization"))
				if calls.Add(1) == 1 {
					w.Header().Set("Retry-After", tc.retryAfter)
					w.WriteHeader(http.StatusTooManyRequests)
					_, _ = io.WriteString(w, "Rate limit exceeded")
					return
				}
				_, _ = io.WriteString(w, `{"sessionId":"abc"}`)
			}))
			defer srv.Close()
			ctx, cancel := context.WithTimeout(context.Background(), tc.limit)
			defer cancel()
			var got struct{ SessionID string }
			err := (&cloudflareHost{base: srv.URL, token: "secret"}).requestWhenAllowed(ctx, http.MethodPost, "/browser", &got)
			assert.Equal(t, tc.calls, calls.Load())
			if tc.ok {
				require.NoError(t, err)
				assert.Equal(t, "abc", got.SessionID)
				return
			}
			require.ErrorContains(t, err, "429")
		})
	}
}
