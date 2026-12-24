package browser

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func clearEnv(t *testing.T) {
	for _, name := range []string{
		"BROWSER_HOST", "BROWSER_CHROMIUM_URL", "BROWSER_PROXY_LISTEN", "BROWSER_PROXY_URL", "BROWSER_CLOUDFLARE_ACCOUNT_ID",
		"BROWSER_CLOUDFLARE_API_TOKEN", "BROWSER_IDLE_TIMEOUT", "BROWSER_MAX_DURATION", "BROWSER_MAX_PER_USER", "BROWSER_MAX_TOTAL",
	} {
		t.Setenv(name, "")
	}
}

func TestStart_IsOffWithoutAHost(t *testing.T) {
	clearEnv(t)
	s, err := Start(context.Background(), newMemStore(), nil, zap.NewNop())
	require.NoError(t, err)
	assert.Nil(t, s)
	_, _, err = HostFromEnv()
	assert.Error(t, err)
}

func TestHostFromEnv(t *testing.T) {
	clearEnv(t)
	t.Setenv("BROWSER_HOST", "chromium")
	host, proxy, err := HostFromEnv()
	require.NoError(t, err)
	assert.Equal(t, "chromium", host.Name())
	assert.Equal(t, "127.0.0.1:3128", proxy, "by default nothing outside this machine reaches the proxy")

	t.Setenv("BROWSER_HOST", "cloudflare")
	_, _, err = HostFromEnv()
	require.Error(t, err, "it needs an account and a token")
	t.Setenv("BROWSER_CLOUDFLARE_ACCOUNT_ID", "acc")
	t.Setenv("BROWSER_CLOUDFLARE_API_TOKEN", "tok")
	host, proxy, err = HostFromEnv()
	require.NoError(t, err)
	assert.Equal(t, "cloudflare", host.Name())
	assert.Empty(t, proxy)

	t.Setenv("BROWSER_HOST", "netscape")
	_, _, err = HostFromEnv()
	assert.ErrorContains(t, err, "netscape")
}

func TestLimitsFromEnv(t *testing.T) {
	clearEnv(t)
	l, err := limitsFromEnv()
	require.NoError(t, err)
	assert.Equal(t, Limits{Idle: 10 * time.Minute, MaxDuration: time.Hour, PerUser: 2, Total: 10}, l)
	for name, bad := range map[string]string{
		"BROWSER_IDLE_TIMEOUT": "soon", "BROWSER_MAX_DURATION": "5s", "BROWSER_MAX_PER_USER": "0", "BROWSER_MAX_TOTAL": "many",
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(name, bad)
			_, err := limitsFromEnv()
			assert.ErrorContains(t, err, name)
		})
	}
}
