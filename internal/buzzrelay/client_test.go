package buzzrelay

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/buzzrelay/nostr"
)

// Which failed Publish calls certainly left no message, as the client reports them.
func TestNotTaken(t *testing.T) {
	keys, err := nostr.GenerateKeys()
	require.NoError(t, err)
	signer := Signer{Keys: keys}
	ev, err := MessageEvent(signer, "chan-1", "x", nil, nil, nil)
	require.NoError(t, err)
	for name, tt := range map[string]struct {
		status int // 0: nothing is listening
		body   string
		want   bool
	}{
		"no connection": {0, "", true},
		"not accepted":  {http.StatusOK, `{"accepted":false,"message":"invalid: x"}`, true},
		"no access":     {http.StatusForbidden, `{}`, true},
		"rate limited":  {http.StatusTooManyRequests, `{}`, true},
		"a 502":         {http.StatusBadGateway, `{}`, false},
		"a cut answer":  {http.StatusOK, `{"accep`, false},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer srv.Close()
			if tt.status == 0 {
				srv.Close()
			}
			err := NewClient(true).Publish(context.Background(), Endpoint{HTTP: srv.URL}, signer, ev)
			require.Error(t, err)
			assert.Equal(t, tt.want, notTaken(err), err)
		})
	}
}
