package browser

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"syscall"
	"time"

	"github.com/theimaginaryfoundation/what-iff/internal/netguard"
	"go.uber.org/zap"
)

// GuardProxy is the forward proxy the chromium host's pages go through. It connects to public
// addresses only: netguard checks each resolved address as the connection is made, so a redirect
// or a name that resolves inside the server's network is refused like the address itself.
type GuardProxy struct {
	dialer  *net.Dialer
	forward *httputil.ReverseProxy
	logger  *zap.Logger
	tunnels chan struct{} // holds one for each open tunnel
}

// NewGuardProxy returns the proxy, an http.Handler for a listener only Chromium can reach.
func NewGuardProxy(logger *zap.Logger) *GuardProxy {
	return newGuardProxy(logger, netguard.PublicOnlyControl)
}

func newGuardProxy(logger *zap.Logger, control func(network, address string, c syscall.RawConn) error) *GuardProxy {
	p := &GuardProxy{dialer: &net.Dialer{Timeout: 20 * time.Second, Control: control}, logger: logger, tunnels: make(chan struct{}, maxTunnels)}
	p.forward = &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.Out.Header.Del("Proxy-Authorization")
			r.Out.Header.Del("Proxy-Connection")
		},
		Transport: &http.Transport{
			Proxy:                 nil,
			DialContext:           p.dialer.DialContext,
			MaxIdleConnsPerHost:   8,
			IdleConnTimeout:       60 * time.Second,
			ResponseHeaderTimeout: 60 * time.Second,
			DisableCompression:    true,
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) { p.refuse(w, r.URL.Host, err) },
	}
	return p
}

// answer is what the page shows when the proxy can't fetch it: words for a person, not the API's
// error envelope, since Chromium is the one asking.
func answer(w http.ResponseWriter, message string, status int) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, message+"\n")
}

func (p *GuardProxy) refuse(w http.ResponseWriter, host string, err error) {
	if errors.Is(err, netguard.ErrNonPublicAddress) {
		p.logger.Warn("shared browser: refused a page's request to a private address", zap.String("host", host))
		answer(w, "This address isn't on the public internet, so the shared browser can't open it.", http.StatusForbidden)
		return
	}
	answer(w, "This address couldn't be reached.", http.StatusBadGateway)
}

func (p *GuardProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodConnect {
		p.tunnel(w, r)
		return
	}
	if r.URL.Scheme != "http" || r.URL.Host == "" {
		answer(w, "This is a proxy.", http.StatusBadRequest)
		return
	}
	p.forward.ServeHTTP(w, r)
}

func (p *GuardProxy) tunnel(w http.ResponseWriter, r *http.Request) {
	select {
	case p.tunnels <- struct{}{}:
		defer func() { <-p.tunnels }()
	default:
		answer(w, "Too many connections are open.", http.StatusServiceUnavailable)
		return
	}
	upstream, err := p.dialer.DialContext(r.Context(), "tcp", r.Host)
	if err != nil {
		p.refuse(w, r.Host, err)
		return
	}
	defer func() { _ = upstream.Close() }()
	client, buffered, err := http.NewResponseController(w).Hijack()
	if err != nil {
		answer(w, "tunnel unavailable", http.StatusInternalServerError)
		return
	}
	defer func() { _ = client.Close() }()
	_ = client.SetDeadline(time.Time{})
	if _, err := client.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n")); err != nil {
		return
	}
	done := make(chan struct{}, 2)
	pipe := func(dst net.Conn, src io.Reader) {
		_, _ = io.Copy(dst, src)
		if half, ok := dst.(interface{ CloseWrite() error }); ok {
			_ = half.CloseWrite()
		}
		done <- struct{}{}
	}
	go pipe(upstream, buffered)
	go pipe(client, upstream)
	<-done
	// One side is finished. The other gets a moment to finish too, but can't keep the tunnel open.
	deadline := time.Now().Add(tunnelLinger)
	_ = client.SetDeadline(deadline)
	_ = upstream.SetDeadline(deadline)
	<-done
}

const (
	tunnelLinger = 10 * time.Second
	// maxTunnels bounds what the pages of all browsers together can hold open.
	maxTunnels = 4000
)

// Serve runs the proxy on addr until ctx ends.
func (p *GuardProxy) Serve(ctx context.Context, addr string) error {
	server := &http.Server{Addr: addr, Handler: p, ReadHeaderTimeout: 15 * time.Second}
	go func() {
		<-ctx.Done()
		_ = server.Close()
	}()
	if err := server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
