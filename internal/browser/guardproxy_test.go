package browser

import (
	"crypto/tls"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/netguard"
	"go.uber.org/zap"
)

func proxied(t *testing.T, proxy http.Handler) *http.Client {
	t.Helper()
	srv := httptest.NewServer(proxy)
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	require.NoError(t, err)
	tr := &http.Transport{Proxy: http.ProxyURL(u), TLSClientConfig: &tls.Config{InsecureSkipVerify: true}} // #nosec G402 -- test server
	t.Cleanup(tr.CloseIdleConnections)
	return &http.Client{Transport: tr}
}

func TestGuardProxy_RefusesPrivateAddresses(t *testing.T) {
	reached := false
	inside := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true })
	plain, secure := httptest.NewServer(inside), httptest.NewTLSServer(inside)
	defer plain.Close()
	defer secure.Close()
	client := proxied(t, NewGuardProxy(zap.NewNop()))

	resp, err := client.Get(plain.URL)
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)

	resp, err = client.Get("http://169.254.169.254/latest/meta-data/")
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)

	_, err = client.Get(secure.URL)
	assert.Error(t, err, "a tunnel to a private address is refused too")
	assert.False(t, reached)
}

func TestGuardProxy_PassesAllowedTraffic(t *testing.T) {
	page := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Empty(t, r.Header.Get("X-Forwarded-For"), "a site isn't told who is behind the proxy")
		_, _ = io.WriteString(w, "hello")
	})
	plain, secure := httptest.NewServer(page), httptest.NewTLSServer(page)
	defer plain.Close()
	defer secure.Close()
	client := proxied(t, newGuardProxy(zap.NewNop(), netguard.PublicOrLoopbackControl))
	for _, addr := range []string{plain.URL, secure.URL} {
		resp, err := client.Get(addr)
		require.NoError(t, err)
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		assert.Equal(t, "hello", string(body))
	}
}
