// Package browser is the shared browser beside a chat (ADR 0x066): a remote Chromium that the
// agent drives through a tool and the person watches and uses through a live view, both over the
// Chrome DevTools Protocol. Service owns the browsers' lifetime; Page acts on one tab for one
// call; Host is where browsers run.
package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/theimaginaryfoundation/what-iff/internal/browser/cdp"
)

// Host opens and closes browsers and connects to them. Everything above it is the same for every
// host, so another vendor is one more implementation.
type Host interface {
	// Name is stored with each browser: only the host that opened one can reach it.
	Name() string
	// Open starts a browser with an empty tab.
	Open(ctx context.Context) (Remote, error)
	// Connect opens a protocol connection to a browser. Any number may be open at once, from any
	// API instance.
	Connect(ctx context.Context, r Remote) (*cdp.Conn, error)
	// Close ends a browser and everything it holds. Closing one that is gone is not an error.
	Close(ctx context.Context, r Remote) error
}

// Remote says where an open browser is.
type Remote struct {
	// SessionID is the host's id for the browser, empty on a host with only one.
	SessionID string
	// ContextID is the browser context the tabs are in, empty for the browser's own.
	ContextID string
	// TargetID is the tab in front.
	TargetID string
}

// ErrGone is wrapped by failures that mean the browser no longer exists.
var ErrGone = errors.New("the browser was closed")

// hostHTTP talks to the operator's own browser host, not to an address a user chose.
var hostHTTP = &http.Client{Timeout: 30 * time.Second}

// chromiumHost shares one Chromium between people: each gets a browser context, which has its own
// cookies, cache and storage, and whose every request goes through the guard proxy.
type chromiumHost struct {
	endpoint *url.URL
	// proxyURL is the guard proxy as Chromium reaches it.
	proxyURL string
}

// NewChromiumHost uses the Chromium whose DevTools endpoint is endpoint (http://host:9222).
// proxyURL is where that Chromium finds this server's GuardProxy; it is required, because without
// it pages could reach this server's own network.
func NewChromiumHost(endpoint, proxyURL string) (Host, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, fmt.Errorf("browser: %q is not a DevTools address like http://browser:9222", endpoint)
	}
	if proxyURL == "" {
		return nil, errors.New("browser: the chromium host needs a proxy address, so pages can't reach the server's own network")
	}
	return &chromiumHost{endpoint: u, proxyURL: proxyURL}, nil
}

func (h *chromiumHost) Name() string { return "chromium" }

// devToolsHost is the Host header sent to Chromium: it refuses any name but localhost or an IP
// address, against DNS rebinding.
const devToolsHost = "localhost"

func (h *chromiumHost) Connect(ctx context.Context, _ Remote) (*cdp.Conn, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, h.endpoint.JoinPath("json", "version").String(), nil)
	if err != nil {
		return nil, err
	}
	req.Host = devToolsHost
	var version struct {
		URL string `json:"webSocketDebuggerUrl"`
	}
	if err := doJSON(req, &version); err != nil {
		return nil, fmt.Errorf("browser host: %w", err)
	}
	ws, err := url.Parse(version.URL)
	if err != nil || ws.Path == "" {
		return nil, fmt.Errorf("browser host: unexpected debugger address %q", version.URL)
	}
	ws.Host = h.endpoint.Host
	ws.Scheme = "ws"
	if h.endpoint.Scheme == "https" {
		ws.Scheme = "wss"
	}
	return cdp.Dial(ctx, ws.String(), http.Header{"Host": {devToolsHost}})
}

func (h *chromiumHost) Open(ctx context.Context) (Remote, error) {
	conn, err := h.Connect(ctx, Remote{})
	if err != nil {
		return Remote{}, err
	}
	defer conn.Close()
	var created struct {
		ID string `json:"browserContextId"`
	}
	// "<-loopback>" takes away Chromium's exception that sends loopback addresses direct.
	if err := conn.Call(ctx, "", "Target.createBrowserContext", map[string]any{
		"disposeOnDetach": false,
		"proxyServer":     h.proxyURL,
		"proxyBypassList": "<-loopback>",
	}, &created); err != nil {
		return Remote{}, err
	}
	r := Remote{ContextID: created.ID}
	if r.TargetID, err = newTab(ctx, conn, r.ContextID, true); err != nil {
		_ = h.Close(context.WithoutCancel(ctx), r)
		return Remote{}, err
	}
	return r, nil
}

func (h *chromiumHost) Close(ctx context.Context, r Remote) error {
	if r.ContextID == "" {
		return nil
	}
	conn, err := h.Connect(ctx, r)
	if err != nil {
		return err
	}
	defer conn.Close()
	err = conn.Call(ctx, "", "Target.disposeBrowserContext", map[string]any{"browserContextId": r.ContextID}, nil)
	var refused *cdp.Error
	if errors.As(err, &refused) {
		return nil // Chromium restarted, or it is already gone.
	}
	return err
}

// The page's size while nobody has the live view open; the view sets its own.
const (
	defaultWidth  = 1280
	defaultHeight = 800
)

// newTab opens a tab, in a window of its own if it is the browser's first.
func newTab(ctx context.Context, conn *cdp.Conn, contextID string, first bool) (string, error) {
	params := map[string]any{"url": "about:blank"}
	if first { // Only a new window takes a size.
		params["width"], params["height"] = defaultWidth, defaultHeight
	}
	if contextID != "" {
		params["browserContextId"] = contextID
	}
	var created struct {
		ID string `json:"targetId"`
	}
	err := conn.Call(ctx, "", "Target.createTarget", params, &created)
	return created.ID, err
}

const cloudflareAPI = "https://api.cloudflare.com/client/v4"

// cloudflareHost opens browsers on Cloudflare Browser Run, one for each person. They run in
// Cloudflare's network, so they have no route into ours.
type cloudflareHost struct {
	base      string // .../accounts/{id}/browser-run/devtools
	token     string
	keepAlive time.Duration
}

// NewCloudflareHost uses Browser Run on the account. token needs the "Browser Run - Edit"
// permission. keepAlive is how long an unused browser lasts before Cloudflare ends it, which it
// allows to be 10 seconds to 20 minutes.
func NewCloudflareHost(accountID, token string, keepAlive time.Duration) (Host, error) {
	if accountID == "" || token == "" {
		return nil, errors.New("browser: the cloudflare host needs an account id and an API token")
	}
	keepAlive = min(max(keepAlive, 10*time.Second), 20*time.Minute)
	return &cloudflareHost{
		base:      cloudflareAPI + "/accounts/" + url.PathEscape(accountID) + "/browser-run/devtools",
		token:     token,
		keepAlive: keepAlive,
	}, nil
}

func (h *cloudflareHost) Name() string { return "cloudflare" }

func (h *cloudflareHost) request(ctx context.Context, method, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, h.base+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+h.token)
	return doJSON(req, out)
}

// maxOpenWait is the longest Retry-After worth waiting out: a free account may start a browser
// every 20 seconds. A longer one means a used-up allowance.
const maxOpenWait = 25 * time.Second

// requestWhenAllowed is request, but waits when Cloudflare says to try again in a moment.
func (h *cloudflareHost) requestWhenAllowed(ctx context.Context, method, path string, out any) error {
	for {
		err := h.request(ctx, method, path, out)
		var status *httpStatusError
		if !errors.As(err, &status) || status.code != http.StatusTooManyRequests || status.retryAfter <= 0 || status.retryAfter > maxOpenWait {
			return err
		}
		if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < status.retryAfter {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(status.retryAfter):
		}
	}
}

func (h *cloudflareHost) Open(ctx context.Context) (Remote, error) {
	var opened struct {
		SessionID string `json:"sessionId"`
	}
	path := "/browser?keep_alive=" + strconv.FormatInt(h.keepAlive.Milliseconds(), 10)
	if err := h.requestWhenAllowed(ctx, http.MethodPost, path, &opened); err != nil {
		return Remote{}, fmt.Errorf("cloudflare browser: %w", err)
	}
	if opened.SessionID == "" {
		return Remote{}, errors.New("cloudflare browser: the reply named no session")
	}
	r := Remote{SessionID: opened.SessionID}
	conn, err := h.Connect(ctx, r)
	if err == nil {
		defer conn.Close()
		var tabs []Tab
		if tabs, err = listTabs(ctx, conn, ""); err == nil {
			if len(tabs) > 0 {
				r.TargetID = tabs[0].ID
			} else {
				r.TargetID, err = newTab(ctx, conn, "", true)
			}
		}
	}
	if err != nil {
		_ = h.Close(context.WithoutCancel(ctx), r)
		return Remote{}, err
	}
	return r, nil
}

func (h *cloudflareHost) Connect(ctx context.Context, r Remote) (*cdp.Conn, error) {
	ws := "ws" + strings.TrimPrefix(h.base, "http") + "/browser/" + url.PathEscape(r.SessionID)
	conn, err := cdp.Dial(ctx, ws, http.Header{"Authorization": {"Bearer " + h.token}})
	if err != nil && (strings.Contains(err.Error(), "HTTP 404") || strings.Contains(err.Error(), "HTTP 410")) {
		return nil, fmt.Errorf("%w: %v", ErrGone, err)
	}
	return conn, err
}

func (h *cloudflareHost) Close(ctx context.Context, r Remote) error {
	err := h.request(ctx, http.MethodDelete, "/browser/"+url.PathEscape(r.SessionID), nil)
	var status *httpStatusError
	if errors.As(err, &status) && (status.code == http.StatusNotFound || status.code == http.StatusGone) {
		return nil
	}
	return err
}

type httpStatusError struct {
	code int
	body string
	// retryAfter is when the host said to try again, 0 if it didn't.
	retryAfter time.Duration
}

func (e *httpStatusError) Error() string { return fmt.Sprintf("HTTP %d: %s", e.code, e.body) }

func doJSON(req *http.Request, out any) error {
	resp, err := hostHTTP.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		seconds, _ := strconv.Atoi(resp.Header.Get("Retry-After"))
		return &httpStatusError{code: resp.StatusCode, body: truncate(strings.TrimSpace(string(body)), 300), retryAfter: time.Duration(seconds) * time.Second}
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(body, out)
}
