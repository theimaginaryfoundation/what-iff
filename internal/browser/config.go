package browser

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/theimaginaryfoundation/what-iff/internal/metering"
	"go.uber.org/zap"
)

// Enabled reports whether the operator chose a browser host (BROWSER_HOST). Without one there is
// no tool, no pane and no route. It is read on every call, so a value from the server's .env file
// counts.
func Enabled() bool { return strings.TrimSpace(os.Getenv("BROWSER_HOST")) != "" }

// Start builds the Service the environment describes and runs its background work until ctx ends.
// A nil meter allows every browser. It returns nil when the feature is off, and an error when it is on but set up wrong.
func Start(ctx context.Context, store Store, meter metering.Meter, logger *zap.Logger) (*Service, error) {
	if !Enabled() {
		return nil, nil
	}
	limits, err := limitsFromEnv()
	if err != nil {
		return nil, err
	}
	host, proxyAddr, err := hostFromEnv(limits)
	if err != nil {
		return nil, err
	}
	if proxyAddr != "" {
		go func() {
			if err := NewGuardProxy(logger).Serve(ctx, proxyAddr); err != nil {
				// Without the proxy no page loads; it never means pages load without it.
				logger.Error("the shared browser's proxy stopped, so its pages can't load", zap.String("address", proxyAddr), zap.Error(err))
			}
		}()
	}
	s := NewService(host, store, limits, meter, logger)
	go s.Run(ctx)
	logger.Info("shared browser enabled", zap.String("host", host.Name()), zap.Duration("idle_timeout", limits.Idle),
		zap.Duration("max_duration", limits.MaxDuration), zap.Int("per_user", limits.PerUser), zap.Int("total", limits.Total))
	return s, nil
}

// HostFromEnv is the configured host by itself, for tools that need no Service (cmd/browser-check).
// proxyAddr is where the caller must serve a GuardProxy, empty when the host needs none.
func HostFromEnv() (host Host, proxyAddr string, err error) {
	if !Enabled() {
		return nil, "", errors.New("BROWSER_HOST is not set")
	}
	limits, err := limitsFromEnv()
	if err != nil {
		return nil, "", err
	}
	return hostFromEnv(limits)
}

func hostFromEnv(limits Limits) (Host, string, error) {
	switch name := strings.TrimSpace(os.Getenv("BROWSER_HOST")); name {
	case "chromium":
		proxyAddr := envOr("BROWSER_PROXY_LISTEN", "127.0.0.1:3128")
		host, err := NewChromiumHost(envOr("BROWSER_CHROMIUM_URL", "http://localhost:9222"), envOr("BROWSER_PROXY_URL", "http://127.0.0.1:3128"))
		return host, proxyAddr, err
	case "cloudflare":
		// Cloudflare's own idle limit only has to outlast ours, in case we never get to close one.
		host, err := NewCloudflareHost(envOr("BROWSER_CLOUDFLARE_ACCOUNT_ID", ""), envOr("BROWSER_CLOUDFLARE_API_TOKEN", ""), limits.Idle+time.Minute)
		return host, "", err
	default:
		return nil, "", fmt.Errorf("BROWSER_HOST is %q; use chromium or cloudflare", name)
	}
}

func limitsFromEnv() (Limits, error) {
	var l Limits
	var err error
	if l.Idle, err = envDuration("BROWSER_IDLE_TIMEOUT", 10*time.Minute); err != nil {
		return l, err
	}
	if l.MaxDuration, err = envDuration("BROWSER_MAX_DURATION", time.Hour); err != nil {
		return l, err
	}
	if l.PerUser, err = envCount("BROWSER_MAX_PER_USER", 2); err != nil {
		return l, err
	}
	l.Total, err = envCount("BROWSER_MAX_TOTAL", 10)
	return l, err
}

func envOr(name, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		return v
	}
	return fallback
}

func envDuration(name string, fallback time.Duration) (time.Duration, error) {
	d, err := time.ParseDuration(envOr(name, fallback.String()))
	if err != nil || d < time.Minute {
		return 0, fmt.Errorf("%s must be a duration of at least a minute, like 10m", name)
	}
	return d, nil
}

func envCount(name string, fallback int) (int, error) {
	n, err := strconv.Atoi(envOr(name, strconv.Itoa(fallback)))
	if err != nil || n < 1 {
		return 0, fmt.Errorf("%s must be a whole number of at least 1", name)
	}
	return n, nil
}
