package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/internal/netguard"
)

// With PROVIDER_CONNECTIONS_PUBLIC_ONLY, a connection's requests can't reach
// this machine or its network; without it, nothing changes, and a deny-network
// client under a non-vendor backend is kept as it is.
func TestConnectionBaseHTTPClient(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
	t.Cleanup(srv.Close)

	require.Nil(t, connectionBaseHTTPClient(nil, false), "the default client")

	deny := &http.Client{}
	require.Same(t, deny, connectionBaseHTTPClient(deny, true), "a non-vendor backend's client is kept")

	guarded := connectionBaseHTTPClient(nil, true)
	require.NotNil(t, guarded)
	_, err := guarded.Get(srv.URL)
	require.ErrorIs(t, err, netguard.ErrNonPublicAddress)
}
