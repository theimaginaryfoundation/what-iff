package mcptest

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

// AuthOptions is how the sign-in server behaves. The zero value gives out hour-long tokens with
// single-use refresh tokens, and a client registers itself.
type AuthOptions struct {
	// Scopes are the scopes a person may grant. A sign-in asking for another is refused.
	Scopes []string
	// TokenLifetime is how long an access token works. Zero means an hour.
	TokenLifetime time.Duration
	// NoExpiresIn leaves expires_in out of token responses, as some providers do.
	NoExpiresIn bool
	// RefuseRefresh answers every refresh with invalid_grant.
	RefuseRefresh bool
	// Down answers every token request with a 503.
	Down bool
	// ReuseRevokes makes a refresh token used twice end the whole sign-in, as OAuth 2.1 advises.
	ReuseRevokes bool
	// OnRefresh runs before a refresh is handled, so a test can hold two of them side by side.
	OnRefresh func()
	// OnExchange runs before a sign-in's code is exchanged, so a test can act while the app waits.
	OnExchange func()
}

// AuthServer is an OAuth authorization server for a Server's Options.Auth. Everyone who opens its
// authorization page grants what was asked.
type AuthServer struct {
	// URL is the issuer.
	URL string

	mu         sync.Mutex
	opts       AuthOptions
	clients    map[string]oauthClient
	codes      map[string]*grant
	access     map[string]*token
	refresh    map[string]*token
	refreshes  int
	violations []string
}

type oauthClient struct {
	redirectURI string
}

// grant is one person's sign-in, from the authorization page on.
type grant struct {
	clientID    string
	redirectURI string
	challenge   string
	resource    string
	scopes      []string
	revoked     bool
}

type token struct {
	grant   *grant
	expires time.Time
	used    bool
}

// NewAuthServer starts a sign-in server that stops with the test.
func NewAuthServer(t testing.TB, opts AuthOptions) *AuthServer {
	t.Helper()
	a := &AuthServer{
		opts: opts, clients: map[string]oauthClient{}, codes: map[string]*grant{},
		access: map[string]*token{}, refresh: map[string]*token{},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/oauth-authorization-server", a.serveMetadata)
	mux.HandleFunc("POST /register", a.serveRegister)
	mux.HandleFunc("GET /authorize", a.serveAuthorize)
	mux.HandleFunc("POST /token", a.serveToken)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	a.URL = srv.URL
	return a
}

// Set changes how the running sign-in server behaves.
func (a *AuthServer) Set(change func(*AuthOptions)) {
	a.mu.Lock()
	defer a.mu.Unlock()
	change(&a.opts)
}

// Refreshes counts the refresh requests received.
func (a *AuthServer) Refreshes() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.refreshes
}

// ExpireAccessTokens ends every access token given out so far. Refresh tokens keep working.
func (a *AuthServer) ExpireAccessTokens() {
	a.mu.Lock()
	defer a.mu.Unlock()
	clear(a.access)
}

// Violations returns what the client did that OAuth or the MCP authorization spec does not allow.
func (a *AuthServer) Violations() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.violations)
}

// refuse answers with an OAuth error and records it as the client's mistake.
func (a *AuthServer) refuse(w http.ResponseWriter, code, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	a.violations = append(a.violations, msg)
	oauthError(w, http.StatusBadRequest, code, msg)
}

func oauthError(w http.ResponseWriter, status int, code, description string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code, "error_description": description})
}

func (a *AuthServer) serveMetadata(w http.ResponseWriter, _ *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	meta := map[string]any{
		"issuer":                                         a.URL,
		"authorization_endpoint":                         a.URL + "/authorize",
		"token_endpoint":                                 a.URL + "/token",
		"response_types_supported":                       []string{"code"},
		"grant_types_supported":                          []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":               []string{"S256"},
		"token_endpoint_auth_methods_supported":          []string{"none"},
		"authorization_response_iss_parameter_supported": true,
	}
	if a.opts.Scopes != nil {
		meta["scopes_supported"] = a.opts.Scopes
	}
	meta["registration_endpoint"] = a.URL + "/register"
	writeJSON(w, meta)
}

func (a *AuthServer) serveRegister(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var body struct {
		RedirectURIs []string `json:"redirect_uris"`
		GrantTypes   []string `json:"grant_types"`
		AuthMethod   string   `json:"token_endpoint_auth_method"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.RedirectURIs) != 1 {
		a.refuse(w, "invalid_client_metadata", "registration needs one redirect_uri")
		return
	}
	if !slices.Contains(body.GrantTypes, "refresh_token") || body.AuthMethod != "none" {
		a.refuse(w, "invalid_client_metadata", "registration asked for grants %v and auth method %q", body.GrantTypes, body.AuthMethod)
		return
	}
	id := "client-" + uuid.NewString()
	a.clients[id] = oauthClient{redirectURI: body.RedirectURIs[0]}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"client_id": id, "redirect_uris": body.RedirectURIs, "token_endpoint_auth_method": "none",
	})
}

// serveAuthorize is the page where the person grants access; here they always do.
func (a *AuthServer) serveAuthorize(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	q := r.URL.Query()
	client, ok := a.clients[q.Get("client_id")]
	switch {
	case !ok:
		a.refuse(w, "invalid_client", "sign-in with an unknown client_id %q", q.Get("client_id"))
		return
	case q.Get("redirect_uri") != client.redirectURI:
		a.refuse(w, "invalid_request", "sign-in with redirect_uri %q, registered %q", q.Get("redirect_uri"), client.redirectURI)
		return
	case q.Get("response_type") != "code" || q.Get("state") == "":
		a.refuse(w, "invalid_request", "sign-in needs response_type=code and a state")
		return
	case q.Get("code_challenge") == "" || q.Get("code_challenge_method") != "S256":
		a.refuse(w, "invalid_request", "sign-in without an S256 code_challenge")
		return
	case q.Get("resource") == "":
		a.refuse(w, "invalid_target", "sign-in without the resource it is for")
		return
	}
	scopes := strings.Fields(q.Get("scope"))
	back := url.Values{"state": {q.Get("state")}, "iss": {a.URL}}
	if i := slices.IndexFunc(scopes, func(s string) bool { return !slices.Contains(a.opts.Scopes, s) }); i >= 0 {
		back.Set("error", "invalid_scope")
		back.Set("error_description", "unknown scope "+scopes[i])
	} else {
		code := "code-" + uuid.NewString()
		a.codes[code] = &grant{clientID: q.Get("client_id"), redirectURI: client.redirectURI,
			challenge: q.Get("code_challenge"), resource: q.Get("resource"), scopes: scopes}
		back.Set("code", code)
	}
	http.Redirect(w, r, client.redirectURI+"?"+back.Encode(), http.StatusFound)
}

func (a *AuthServer) serveToken(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	hold := map[string]func(){"refresh_token": a.opts.OnRefresh, "authorization_code": a.opts.OnExchange}
	a.mu.Unlock()
	if err := r.ParseForm(); err != nil {
		oauthError(w, http.StatusBadRequest, "invalid_request", "unreadable form")
		return
	}
	if before := hold[r.PostForm.Get("grant_type")]; before != nil {
		before()
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if r.PostForm.Get("grant_type") == "refresh_token" {
		a.refreshes++
	}
	if a.opts.Down {
		plain(w, http.StatusServiceUnavailable, "try again later")
		return
	}
	switch r.PostForm.Get("grant_type") {
	case "authorization_code":
		a.exchangeCode(w, r.PostForm)
	case "refresh_token":
		a.exchangeRefresh(w, r.PostForm)
	default:
		a.refuse(w, "unsupported_grant_type", "token request with grant_type %q", r.PostForm.Get("grant_type"))
	}
}

func (a *AuthServer) exchangeCode(w http.ResponseWriter, form url.Values) {
	g := a.codes[form.Get("code")]
	delete(a.codes, form.Get("code"))
	sum := sha256.Sum256([]byte(form.Get("code_verifier")))
	switch {
	case g == nil:
		a.refuse(w, "invalid_grant", "unknown or used authorization code")
	case form.Get("client_id") != g.clientID || form.Get("redirect_uri") != g.redirectURI:
		a.refuse(w, "invalid_grant", "the code was issued to another client or redirect_uri")
	case base64.RawURLEncoding.EncodeToString(sum[:]) != g.challenge:
		a.refuse(w, "invalid_grant", "code_verifier does not match the code_challenge")
	case form.Get("resource") != g.resource:
		a.refuse(w, "invalid_target", "token asked for resource %q, signed in for %q", form.Get("resource"), g.resource)
	default:
		a.issue(w, g)
	}
}

func (a *AuthServer) exchangeRefresh(w http.ResponseWriter, form url.Values) {
	if a.opts.RefuseRefresh {
		oauthError(w, http.StatusBadRequest, "invalid_grant", "refresh token revoked")
		return
	}
	t := a.refresh[form.Get("refresh_token")]
	switch {
	case t == nil:
		a.refuse(w, "invalid_grant", "unknown refresh token")
	case t.grant.revoked:
		oauthError(w, http.StatusBadRequest, "invalid_grant", "the sign-in was ended")
	case t.used:
		if a.opts.ReuseRevokes {
			t.grant.revoked = true
		}
		oauthError(w, http.StatusBadRequest, "invalid_grant", "refresh token already used")
	case form.Get("client_id") != t.grant.clientID:
		a.refuse(w, "invalid_grant", "the refresh token was issued to another client")
	default:
		t.used = true
		a.issue(w, t.grant)
	}
}

func (a *AuthServer) issue(w http.ResponseWriter, g *grant) {
	lifetime := a.opts.TokenLifetime
	if lifetime == 0 {
		lifetime = time.Hour
	}
	access, refresh := "at-"+uuid.NewString(), "rt-"+uuid.NewString()
	a.access[access] = &token{grant: g, expires: time.Now().Add(lifetime)}
	a.refresh[refresh] = &token{grant: g}
	body := map[string]any{"access_token": access, "refresh_token": refresh, "token_type": "Bearer", "scope": strings.Join(g.scopes, " ")}
	if !a.opts.NoExpiresIn {
		body["expires_in"] = int(lifetime.Seconds())
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, body)
}

// check returns the live token in an Authorization header, or nil.
func (a *AuthServer) check(header, resource string) *token {
	raw, ok := strings.CutPrefix(header, "Bearer ")
	if !ok {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	t := a.access[raw]
	if t == nil || t.grant.revoked || time.Now().After(t.expires) || t.grant.resource != resource {
		return nil
	}
	return t
}

func (s *Server) serveResourceMetadata(w http.ResponseWriter, _ *http.Request) {
	opts := s.options()
	if opts.Auth == nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	writeJSON(w, map[string]any{"resource": s.URL, "authorization_servers": []string{opts.Auth.URL}, "resource_name": "mcptest"})
}

// authorized answers a request without a working token with a 401, naming the resource metadata and
// the scope listing needs unless Options.BareUnauthorized is set.
func (s *Server) authorized(w http.ResponseWriter, r *http.Request, opts Options) (*token, bool) {
	if opts.Auth == nil {
		return nil, true
	}
	if t := opts.Auth.check(r.Header.Get("Authorization"), s.URL); t != nil {
		return t, true
	}
	if !opts.BareUnauthorized {
		challenge := fmt.Sprintf(`Bearer resource_metadata="%s/.well-known/oauth-protected-resource%s"`, s.http.URL, Path)
		if opts.ListScope != "" {
			challenge += fmt.Sprintf(`, scope="%s"`, opts.ListScope)
		}
		w.Header().Set("WWW-Authenticate", challenge)
	}
	plain(w, http.StatusUnauthorized, "unauthorized")
	return nil, false
}

// hasScope answers a request whose token lacks scope with a step-up challenge.
func (s *Server) hasScope(w http.ResponseWriter, _ *http.Request, opts Options, t *token, scope string) bool {
	if scope == "" || opts.Auth == nil || slices.Contains(t.grant.scopes, scope) {
		return true
	}
	w.Header().Set("WWW-Authenticate", fmt.Sprintf(
		`Bearer error="insufficient_scope", scope="%s", resource_metadata="%s/.well-known/oauth-protected-resource%s"`,
		strings.Join(append(slices.Clone(t.grant.scopes), scope), " "), s.http.URL, Path))
	plain(w, http.StatusForbidden, "insufficient scope")
	return false
}
