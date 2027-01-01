package mcpoauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/microcosm-cc/bluemonday"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/netguard"
	"go.uber.org/zap"
)

type Store interface {
	GetMCPServer(ctx context.Context, userID, id uuid.UUID) (*models.MCPServer, error)
	CreateMCPOAuthSession(ctx context.Context, userID uuid.UUID, connector models.MCPServer, state, codeVerifier, redirectAfter string, expiresAt time.Time) (*models.MCPOAuthSession, error)
	MCPOAuthSessionRedirect(ctx context.Context, state string) (string, error)
	ConsumeMCPOAuthSession(ctx context.Context, userID uuid.UUID, state string) (*models.MCPOAuthSession, *models.MCPServer, error)
	TakenMCPOAuthSession(ctx context.Context, userID uuid.UUID, state string) (*models.MCPOAuthSession, *models.MCPServer, error)
	SaveMCPServerOAuthTokens(ctx context.Context, userID, mcpServerID uuid.UUID, set models.MCPOAuthTokenSet) error
	MarkMCPServerOAuthRefreshFailure(ctx context.Context, userID, mcpServerID uuid.UUID, failure models.MCPOAuthRefreshFailure) error
	ListOAuthMCPServersDueForRefresh(ctx context.Context, before time.Time, limit int) ([]*models.MCPServer, error)
	MarkMCPServerOAuthExpiring(ctx context.Context, userID, mcpServerID uuid.UUID, reason string) error
}

type Service struct {
	store               Store
	httpClient          *http.Client
	logger              *zap.Logger
	redirectURL         string
	postAuthRedirectURL string
	allowedRedirects    map[string]struct{}
	// discoveryClient makes every discovery and registration request (issue #517): public
	// addresses only, never the credential transport.
	discoveryClient   *http.Client
	allowLocalhost    bool
	clientMetadataURL string
	clientName        string
	// refreshing, locks and lockSlots keep a connector's refreshes apart; see lockConnector.
	refreshing  *connectorGuard
	locks       Locker
	lockSlots   chan struct{}
	maxFailures int
}

type Config struct {
	RedirectURL         string
	PostAuthRedirectURL string
	AllowedRedirects    []string
	// ClientMetadataURL is the https URL this deployment's Client ID Metadata Document is
	// served at (issue #517). Empty derives it from RedirectURL when that is an https
	// ".../oauth/callback"; a deployment without a public https address has none, and
	// discovered connectors fall back to dynamic registration.
	ClientMetadataURL string
	// ClientName is the app's name in that document and in dynamic registrations.
	ClientName string
	// Locks keeps other app instances from refreshing a connector at the same time as this one. Nil
	// is for a deployment with a single instance.
	Locks Locker
	// MaxRefreshFailures is how many refusals in a row end a sign-in. Zero means 3.
	MaxRefreshFailures int
	// AllowLocalhost lets discovery reach MCP and sign-in servers on loopback (local development),
	// as MCP_ALLOW_LOCALHOST_CONNECTIONS does for connection tests.
	AllowLocalhost bool
}

// clientMetadataPath is where the Client ID Metadata Document is served, beside the callback.
const clientMetadataPath = "/oauth/client-metadata.json"

// clientMetadataURLFor is the metadata document's URL: configured, else next to an https
// callback; empty when there is no public https address for it.
func clientMetadataURLFor(configured, callback string) string {
	if c := strings.TrimSpace(configured); c != "" {
		u, err := url.Parse(c)
		if err != nil || u.Scheme != "https" || u.Host == "" || strings.Trim(u.Path, "/") == "" {
			return ""
		}
		return u.String()
	}
	u, err := url.Parse(callback)
	if err != nil || u.Scheme != "https" || u.Host == "" || !strings.HasSuffix(u.Path, "/oauth/callback") {
		return ""
	}
	u.Path = strings.TrimSuffix(u.Path, "/oauth/callback") + clientMetadataPath
	u.RawQuery, u.Fragment = "", ""
	return u.String()
}

var (
	oauthMessagePolicy      = bluemonday.StrictPolicy()
	oauthControlCharsRegex  = regexp.MustCompile(`[\x00-\x08\x0B\x0C\x0E-\x1F\x7F]`)
	ErrInvalidRedirectAfter = errors.New("invalid redirect_after")
)

// maxTokenResponseBytes bounds a token endpoint response. Real ones, JWT id_tokens included, are a
// few KiB; 256 KiB leaves ample headroom while keeping what a hostile endpoint can make the
// server buffer and parse small. A larger response fails with "oauth token endpoint response
// (status S) exceeds N bytes", keeping the status visible; raise this constant if a real
// provider ever needs more.
const maxTokenResponseBytes = 256 << 10

const defaultOAuthCallbackURL = "http://localhost:8080/api/mcp-servers/oauth/callback"

func New(store Store, client *http.Client, logger *zap.Logger, cfg Config) *Service {
	if client == nil {
		// Token endpoints are user-chosen, so the default reaches public addresses only.
		client = netguard.NewHTTPClient(netguard.PublicOnlyControl, 20*time.Second)
	}
	if logger == nil {
		logger = zap.NewNop()
	}
	redirectURL := sanitizeCallbackRedirectURL(strings.TrimSpace(cfg.RedirectURL), logger)
	safePostAuthURL := sanitizePostAuthRedirectURL(strings.TrimSpace(cfg.PostAuthRedirectURL))
	allowed := normalizeAllowedRedirectOrigins(cfg.AllowedRedirects)
	allowed[redirectOrigin(safePostAuthURL)] = struct{}{}

	clientName := strings.TrimSpace(cfg.ClientName)
	if clientName == "" {
		clientName = "What Iff"
	}
	return &Service{
		store:               store,
		httpClient:          client,
		logger:              logger,
		redirectURL:         redirectURL,
		postAuthRedirectURL: safePostAuthURL,
		allowedRedirects:    allowed,
		discoveryClient:     newDiscoveryClient(cfg.AllowLocalhost),
		allowLocalhost:      cfg.AllowLocalhost,
		clientMetadataURL:   clientMetadataURLFor(cfg.ClientMetadataURL, redirectURL),
		clientName:          clientName,
		refreshing:          newConnectorGuard(),
		locks:               cfg.Locks,
		lockSlots:           make(chan struct{}, maxLocksHeld),
		maxFailures:         refreshFailuresAllowed(cfg.MaxRefreshFailures),
	}
}

// CallbackURL returns the redirect_uri this deployment sends to OAuth providers
// (MCP_OAUTH_REDIRECT_URL, or the localhost default).
func (s *Service) CallbackURL() string {
	return s.redirectURL
}

func (s *Service) StartAuth(ctx context.Context, userID, connectorID uuid.UUID, redirectAfter string) (string, error) {
	server, err := s.store.GetMCPServer(ctx, userID, connectorID)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(server.AuthMode) != models.MCPServerAuthModeOAuth {
		return "", datastore.ErrMCPOAuthConnectorNotReady
	}
	if strings.TrimSpace(server.OAuthAuthURL) == "" || strings.TrimSpace(server.OAuthTokenURL) == "" || strings.TrimSpace(server.OAuthClientID) == "" {
		return "", datastore.ErrMCPOAuthConnectorNotReady
	}
	authURL, err := parseOAuthEndpointURL(server.OAuthAuthURL)
	if err != nil {
		return "", fmt.Errorf("invalid oauth auth url")
	}
	if _, err := parseOAuthEndpointURL(server.OAuthTokenURL); err != nil {
		return "", fmt.Errorf("invalid oauth token url")
	}

	normalizedRedirectAfter, ok := s.normalizeOptionalRedirect(redirectAfter)
	if !ok {
		return "", ErrInvalidRedirectAfter
	}

	state, err := randomToken(24)
	if err != nil {
		return "", err
	}
	codeVerifier := ""
	challenge := ""
	if pkceEnabled(server.OAuthPKCEPolicy) {
		codeVerifier, err = randomToken(32)
		if err != nil {
			return "", err
		}
		challenge = pkceS256Challenge(codeVerifier)
	}
	if _, err := s.store.CreateMCPOAuthSession(ctx, userID, *server, state, codeVerifier, normalizedRedirectAfter, time.Now().UTC().Add(10*time.Minute)); err != nil {
		return "", err
	}

	q := authURL.Query()
	q.Set("response_type", "code")
	q.Set("client_id", strings.TrimSpace(server.OAuthClientID))
	q.Set("redirect_uri", s.redirectURL)
	q.Set("state", state)
	if len(server.OAuthScopes) > 0 {
		q.Set("scope", strings.Join(server.OAuthScopes, " "))
	}
	if challenge != "" {
		q.Set("code_challenge", challenge)
		q.Set("code_challenge_method", "S256")
	}
	if r := strings.TrimSpace(server.OAuthResource); r != "" {
		// RFC 8707: the token is for this MCP server, and no other.
		q.Set("resource", r)
	}
	authURL.RawQuery = q.Encode()
	return authURL.String(), nil
}

// SignInAnswer is the provider's answer to a sign-in: the query parameters of its redirect back to
// the callback.
type SignInAnswer struct {
	State            string `json:"state"`
	Code             string `json:"code,omitempty"`
	Error            string `json:"error,omitempty"`
	ErrorDescription string `json:"error_description,omitempty"`
	// Iss is the RFC 9207 issuer of the authorization response, when the provider sends one.
	Iss string `json:"iss,omitempty"`
}

// signInPagePath is the web app's page that finishes a sign-in (features/connector-sign-in).
const signInPagePath = "/connector-sign-in"

// SignInPageURL is where the callback sends the browser: to the web app's sign-in page, with the
// provider's answer in the fragment, which no server and no Referer header gets to see. The answer is
// one base64url value, so nothing that rewrites the address can change a character of the code.
//
// The callback changes nothing and saves nothing. Its request carries no account, and the state only
// says who started the sign-in, not who approved it: a person can be sent a link to a sign-in that
// someone else started. So the page asks FinishSignIn, signed in, and that compares the two.
//
// A state that is unknown, used or too old gets the page for that with an error in it.
func (s *Service) SignInPageURL(ctx context.Context, a SignInAnswer) (string, error) {
	redirectAfter, err := s.store.MCPOAuthSessionRedirect(ctx, a.State)
	if err != nil {
		return withOAuthResult(s.postAuthRedirectURL, false, "OAuth session is invalid or expired. Start authentication again.", uuid.Nil), err
	}
	answer, err := json.Marshal(a)
	if err != nil {
		return "", fmt.Errorf("encode the sign-in answer: %w", err)
	}
	// The address is always this page, whatever address the sign-in was started with: only its
	// origin is limited (normalizeOptionalRedirect), and the answer is not for any other page.
	return redirectOrigin(s.chooseRedirect(redirectAfter)) + signInPagePath + "#" + base64.RawURLEncoding.EncodeToString(answer), nil
}

// SignInResult is where to send the person after a sign-in, and what happened.
type SignInResult struct {
	RedirectURL string
	Message     string
	Success     bool
	// ConnectorID is the connector that authenticated, when Success.
	ConnectorID uuid.UUID
}

// FinishSignInLimit is how long finishing a sign-in may take. The HTTP client gives the provider less.
const FinishSignInLimit = 30 * time.Second

// ErrSignInUnderWay means an earlier request is finishing this sign-in, so how it ends isn't known yet.
var ErrSignInUnderWay = errors.New("this sign-in is still being finished")

// FinishSignIn takes the provider's answer to the sign-in userID started, and gets and stores the
// connector's tokens. It returns an error when there is no such sign-in to finish, or when someone
// else started it (datastore.ErrMCPOAuthSessionOtherUser); the code is then not used.
//
// It does not stop with ctx: the code works once, so tokens that a dropped connection left unsaved
// could not be asked for again. Whoever asks a second time learns how the first request went.
func (s *Service) FinishSignIn(ctx context.Context, userID uuid.UUID, a SignInAnswer) (SignInResult, error) {
	// msg may carry the provider's own words. They are cleaned here and nowhere before: cleaning
	// text twice drops what only looks like a tag once it is decoded.
	fail := func(redirect string, connectorID uuid.UUID, msg string) SignInResult {
		return SignInResult{RedirectURL: withOAuthResult(redirect, false, msg, connectorID), Message: sanitizeProviderError(msg)}
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), FinishSignInLimit)
	defer cancel()
	session, server, err := s.store.ConsumeMCPOAuthSession(ctx, userID, a.State)
	if errors.Is(err, datastore.ErrMCPOAuthSessionConsumed) {
		return s.takenSignIn(ctx, userID, a.State)
	}
	if err != nil {
		return SignInResult{}, err
	}
	redirect := s.chooseRedirect(session.RedirectAfter)
	if issuer := strings.TrimSpace(server.OAuthIssuer); issuer != "" {
		// RFC 9207 (MCP authorization): an answer naming another issuer is not acted on, nor is its
		// error shown; one with no issuer from a server that always sends it is refused too.
		iss := strings.TrimSpace(a.Iss)
		if (iss != "" && iss != issuer) || (iss == "" && server.OAuthIssParamSupported) {
			return fail(redirect, server.ID, "The sign-in answer didn't come from this connector's sign-in server. Start authentication again."), nil
		}
	}
	if strings.TrimSpace(a.Error) != "" {
		msg := "OAuth provider declined authentication."
		if sanitizeProviderError(a.ErrorDescription) != "" {
			msg = "OAuth provider declined authentication: " + a.ErrorDescription
		}
		return fail(redirect, server.ID, msg), nil
	}
	if strings.TrimSpace(a.Code) == "" {
		return fail(redirect, server.ID, "Missing OAuth code from provider callback."), nil
	}

	tokenRes, err := s.exchangeAuthorizationCode(ctx, server, a.Code, session.CodeVerifier)
	log := s.logger.With(zap.String("server_id", session.MCPServerID.String()), zap.String("user_id", session.UserID.String()))
	if err != nil {
		log.Warn("mcp oauth code exchange failed", zap.Error(err))
		if !server.OAuthHasAccessToken {
			// Only the person can finish a first sign-in, so this is not a problem to wait out. An
			// earlier sign-in is untouched and keeps its status.
			markErr := s.store.MarkMCPServerOAuthRefreshFailure(ctx, session.UserID, session.MCPServerID, models.MCPOAuthRefreshFailure{
				Reason: "Sign-in didn't finish. Select Authenticate to try again.", Terminal: true, SignIn: server.OAuthSignIn(),
			})
			if markErr != nil && !errors.Is(markErr, datastore.ErrMCPOAuthTokensReplaced) {
				log.Warn("failed to mark oauth exchange failure", zap.Error(markErr))
			}
		}
		return fail(redirect, server.ID, "Failed to exchange OAuth authorization code."), nil
	}
	now := time.Now().UTC()
	tokenSet := models.MCPOAuthTokenSet{
		AccessToken:     tokenRes.AccessToken,
		RefreshToken:    tokenRes.RefreshToken,
		AuthenticatedAt: &now,
		LastRefreshAt:   &now,
		IssuedFor:       server,
	}
	if tokenRes.ExpiresIn > 0 {
		expiresAt := now.Add(time.Duration(tokenRes.ExpiresIn) * time.Second)
		tokenSet.AccessTokenExpiresAt = &expiresAt
	}
	err = s.store.SaveMCPServerOAuthTokens(ctx, session.UserID, session.MCPServerID, tokenSet)
	if errors.Is(err, datastore.ErrMCPServerNotFound) {
		return fail(redirect, server.ID, "This connector was deleted, so there is nothing to sign in to."), nil
	}
	if errors.Is(err, datastore.ErrMCPOAuthTokensReplaced) {
		return fail(redirect, server.ID, "This connector was changed during the sign-in. Start authentication again."), nil
	}
	if err != nil {
		log.Error("failed to save mcp oauth tokens after a sign-in", zap.Error(err))
		return fail(redirect, server.ID, "Failed to persist OAuth tokens."), nil
	}
	return s.signedIn(session), nil
}

func (s *Service) signedIn(session *models.MCPOAuthSession) SignInResult {
	msg := "Connector authentication completed."
	return SignInResult{
		RedirectURL: withOAuthResult(s.chooseRedirect(session.RedirectAfter), true, msg, session.MCPServerID),
		Message:     msg,
		Success:     true,
		ConnectorID: session.MCPServerID,
	}
}

// takenSignIn answers a request to finish a sign-in that an earlier one took, from whether the
// connector was signed in since.
func (s *Service) takenSignIn(ctx context.Context, userID uuid.UUID, state string) (SignInResult, error) {
	session, server, err := s.store.TakenMCPOAuthSession(ctx, userID, state)
	if err != nil {
		return SignInResult{}, err
	}
	switch {
	case server.OAuthHasAccessToken && server.OAuthAuthenticatedAt != nil && !server.OAuthAuthenticatedAt.Before(*session.ConsumedAt):
		return s.signedIn(session), nil
	case time.Since(*session.ConsumedAt) < FinishSignInLimit:
		return SignInResult{}, ErrSignInUnderWay
	}
	return SignInResult{}, datastore.ErrMCPOAuthSessionConsumed
}

// RefreshDueConnectors gets new access tokens for the connectors whose tokens run out within
// horizon, or whose last refresh failed.
func (s *Service) RefreshDueConnectors(ctx context.Context, horizon time.Duration, maxFailures int) {
	maxFailures = refreshFailuresAllowed(maxFailures)
	before := time.Now().UTC().Add(horizon)
	started := time.Now()
	servers, err := s.store.ListOAuthMCPServersDueForRefresh(ctx, before, 100)
	if err != nil {
		s.logger.Warn("oauth refresh sweep list failed", zap.Error(err))
		return
	}
	for _, server := range servers {
		if ctx.Err() != nil || time.Since(started) > maxSweepTime {
			return
		}
		if server != nil {
			s.refreshConnector(ctx, server, maxFailures)
		}
	}
}

// refreshFailuresAllowed is a configured number of refusals, or the default.
func refreshFailuresAllowed(configured int) int {
	if configured <= 0 {
		return 3
	}
	return configured
}

// maxSweepTime is when a sweep starts no more refreshes. The next one takes the rest, so a sign-in
// server that times out for many connectors does not hold up the others for long.
const maxSweepTime = 5 * time.Minute

const (
	// firstRefreshRetry is less than the usual time between sweeps, so the next sweep tries again.
	firstRefreshRetry = time.Minute
	// maxRefreshRetry is also about how long a connector may stay unusable after a long outage ends.
	maxRefreshRetry = 30 * time.Minute
)

// refreshRetryDelay is how long to wait after a refresh that got no usable answer, retries others
// having gone the same way just before.
func refreshRetryDelay(retries int) time.Duration {
	return min(firstRefreshRetry<<min(max(retries, 0), 10), maxRefreshRetry)
}

// refreshFailure is what to record of a refresh of server that brought no tokens. Only refusals end
// the sign-in, after maxFailures in a row; a sign-in server that is down keeps being asked.
func refreshFailure(server *models.MCPServer, err error, maxFailures int) models.MCPOAuthRefreshFailure {
	failure := models.MCPOAuthRefreshFailure{SignIn: server.OAuthSignIn()}
	var refused *refusedError
	if errors.As(err, &refused) {
		failure.Refused = true
		failure.Terminal = server.OAuthRefreshFailCount+1 >= maxFailures
		failure.Reason = "The sign-in server refused to renew access. This is tried again automatically, or select Reauthenticate to sign in now."
		if failure.Terminal {
			failure.Reason = "Failed to refresh OAuth access token. Reauthenticate connector."
		}
		return failure
	}
	retryAt := time.Now().UTC().Add(refreshRetryDelay(server.OAuthRefreshRetries))
	failure.RetryAt = &retryAt
	if errors.Is(err, errUnreadableToken) {
		// There is no token to compare with what the connector holds.
		failure.SignIn = nil
		failure.Reason = "Access was due for renewal, but the saved sign-in can't be read. This is tried again automatically."
		return failure
	}
	failure.Reason = "Temporary problem: the sign-in server didn't answer when access was due for renewal. This is tried again automatically."
	return failure
}

// refreshConnector gets a new access token for a connector from the sweep's list.
func (s *Service) refreshConnector(ctx context.Context, listed *models.MCPServer, maxFailures int) {
	log := s.connectorLog(listed)
	unlock, err := s.lockConnector(ctx, listed.ID)
	if err != nil {
		log.Info("left a connector's oauth refresh to the next sweep", zap.Error(err))
		return
	}
	defer unlock()
	// The connectors before this one may have taken minutes, enough for the person to sign in again.
	server, err := s.store.GetMCPServer(ctx, listed.UserID, listed.ID)
	if err != nil {
		if !errors.Is(err, datastore.ErrMCPServerNotFound) {
			log.Warn("failed to read a connector before its oauth refresh", zap.Error(err))
		}
		return
	}
	if !server.OAuthSignIn().Same(listed.OAuthSignIn()) || refreshedSince(listed, server) {
		return
	}
	s.refreshTokens(ctx, server, maxFailures)
}

// refreshedSince reports whether another refresh of listed was made, with or without success, before it
// was read again as server. After a failure the next try has to wait for the next sweep.
func refreshedSince(listed, server *models.MCPServer) bool {
	return server.OAuthAccessToken != listed.OAuthAccessToken ||
		server.OAuthRefreshFailCount != listed.OAuthRefreshFailCount || server.OAuthRefreshRetries != listed.OAuthRefreshRetries
}

func (s *Service) connectorLog(server *models.MCPServer) *zap.Logger {
	return s.logger.With(zap.String("server_id", server.ID.String()), zap.String("user_id", server.UserID.String()))
}

// refreshTokens asks the sign-in server for new tokens for server, as it is saved now, and saves them
// or records the failure. The caller holds the connector's lock. Once started it does not stop with
// ctx: the provider may already have ended the old refresh token, and then the answer is all that is
// left of the sign-in. The HTTP client's timeout limits how long that takes.
func (s *Service) refreshTokens(ctx context.Context, server *models.MCPServer, maxFailures int) {
	ctx = context.WithoutCancel(ctx)
	log := s.connectorLog(server)
	if server.OAuthAccessTokenExpiresAt != nil && time.Until(*server.OAuthAccessTokenExpiresAt) <= 10*time.Minute {
		_ = s.store.MarkMCPServerOAuthExpiring(ctx, server.UserID, server.ID, "OAuth access token is nearing expiration.")
	}
	tokenRes, err := s.refreshToken(ctx, server)
	if err != nil {
		failure := refreshFailure(server, err, maxFailures)
		log.Warn("mcp oauth refresh failed", zap.Bool("refused", failure.Refused), zap.Bool("sign_in_ended", failure.Terminal), zap.Error(err))
		markErr := s.store.MarkMCPServerOAuthRefreshFailure(ctx, server.UserID, server.ID, failure)
		if markErr != nil && !errors.Is(markErr, datastore.ErrMCPOAuthTokensReplaced) {
			log.Warn("failed to mark oauth refresh failure", zap.Error(markErr))
		}
		return
	}
	now := time.Now().UTC()
	set := models.MCPOAuthTokenSet{
		AccessToken:   tokenRes.AccessToken,
		RefreshToken:  server.OAuthRefreshToken,
		LastRefreshAt: &now,
		Replaces:      server.OAuthSignIn(),
	}
	if strings.TrimSpace(tokenRes.RefreshToken) != "" {
		set.RefreshToken = tokenRes.RefreshToken
	}
	lifetime := time.Duration(tokenRes.ExpiresIn) * time.Second
	if lifetime <= 0 && server.OAuthAccessTokenExpiresAt != nil && server.OAuthLastRefreshAt != nil {
		// Some providers say how long a token lasts on the sign-in only. Assuming the same again keeps
		// the refreshes ahead of the expiry.
		lifetime = server.OAuthAccessTokenExpiresAt.Sub(*server.OAuthLastRefreshAt)
	}
	if lifetime > 0 {
		expiresAt := now.Add(lifetime)
		set.AccessTokenExpiresAt = &expiresAt
	}
	err = s.store.SaveMCPServerOAuthTokens(ctx, server.UserID, server.ID, set)
	if err != nil && !errors.Is(err, datastore.ErrMCPOAuthTokensReplaced) {
		log.Error("failed to save refreshed mcp oauth tokens", zap.Error(err))
	}
}

// errUnreadableToken means the saved refresh token could not be decrypted. An app started with the wrong
// encryption secret meets this for every connector, and the tokens work again with the right one.
var errUnreadableToken = errors.New("the saved refresh token can't be read")

// refusedError is a token request that the sign-in server refused, or that can't be made at all, so
// another try gives the same answer. Any other error says nothing about the sign-in.
type refusedError struct{ err error }

func (e *refusedError) Error() string { return e.err.Error() }
func (e *refusedError) Unwrap() error { return e.err }

// isRefusal reports whether an answer without tokens is the sign-in server's own no: it names an
// OAuth error, or has a status RFC 6749 §5.2 gives one. A server that is down or overloaded, and a
// proxy in front of it, answer with something else.
func isRefusal(status int, oauthError string) bool {
	if status >= 500 || status == http.StatusTooManyRequests || status == http.StatusRequestTimeout {
		return false
	}
	switch oauthError = strings.TrimSpace(oauthError); oauthError {
	case "temporarily_unavailable", "server_error", "slow_down":
		return false
	}
	return oauthError != "" || status == http.StatusBadRequest || status == http.StatusUnauthorized
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
	Error        string `json:"error"`
	ErrorDesc    string `json:"error_description"`
}

func (s *Service) exchangeAuthorizationCode(ctx context.Context, server *models.MCPServer, code, codeVerifier string) (*tokenResponse, error) {
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", strings.TrimSpace(code))
	form.Set("redirect_uri", s.redirectURL)
	if strings.TrimSpace(codeVerifier) != "" {
		form.Set("code_verifier", strings.TrimSpace(codeVerifier))
	}
	if r := strings.TrimSpace(server.OAuthResource); r != "" {
		form.Set("resource", r)
	}
	return s.tokenRequest(ctx, server, form)
}

func (s *Service) refreshToken(ctx context.Context, server *models.MCPServer) (*tokenResponse, error) {
	if strings.TrimSpace(server.OAuthRefreshToken) == "" {
		if server.OAuthHasRefreshToken {
			return nil, errUnreadableToken
		}
		return nil, &refusedError{errors.New("missing refresh token")}
	}
	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", strings.TrimSpace(server.OAuthRefreshToken))
	if r := strings.TrimSpace(server.OAuthResource); r != "" {
		form.Set("resource", r)
	}
	return s.tokenRequest(ctx, server, form)
}

// tokenRequest posts form to server's token endpoint, with the client's credentials sent the
// way it was registered: HTTP Basic for client_secret_basic (RFC 6749 §2.3.1, each part
// form-encoded first), else client_id and any secret in the form.
func (s *Service) tokenRequest(ctx context.Context, server *models.MCPServer, form url.Values) (*tokenResponse, error) {
	parsedTokenURL, err := parseOAuthEndpointURL(server.OAuthTokenURL)
	if err != nil {
		return nil, &refusedError{errors.New("invalid oauth token url")}
	}
	clientID := strings.TrimSpace(server.OAuthClientID)
	secret := strings.TrimSpace(server.OAuthClientSecret)
	basic := secret != "" && strings.TrimSpace(server.OAuthTokenAuthMethod) == models.MCPOAuthTokenAuthBasic
	if !basic {
		form.Set("client_id", clientID)
		if secret != "" {
			form.Set("client_secret", secret)
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, parsedTokenURL.String(), strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	if basic {
		req.SetBasicAuth(url.QueryEscape(clientID), url.QueryEscape(secret))
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := s.httpClient.Do(req)
	if err != nil {
		// A *url.Error spells out the whole address, and one typed in may carry a key.
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return nil, fmt.Errorf("oauth token request to %s failed: %w", parsedTokenURL.Host, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxTokenResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("oauth token endpoint read failed: %w", err)
	}
	if len(body) > maxTokenResponseBytes {
		return nil, fmt.Errorf("oauth token endpoint response (status %d) exceeds %d bytes", resp.StatusCode, maxTokenResponseBytes)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, parseOAuthTokenHTTPError(resp.StatusCode, body)
	}

	var tr tokenResponse
	if err := json.Unmarshal(body, &tr); err != nil {
		return nil, fmt.Errorf("oauth token endpoint returned malformed json")
	}
	if strings.TrimSpace(tr.Error) != "" {
		err := fmt.Errorf("oauth token error: %s", sanitizeProviderError(tr.Error))
		if isRefusal(resp.StatusCode, tr.Error) {
			err = &refusedError{err}
		}
		return nil, err
	}
	if strings.TrimSpace(tr.AccessToken) == "" {
		return nil, fmt.Errorf("oauth token endpoint returned no access_token")
	}
	return &tr, nil
}

// maxOAuthMessageRunes bounds what is shown or logged of a provider's message.
const maxOAuthMessageRunes = 180

// sanitizeProviderError makes a provider's message plain text for a log or a text element: no tags,
// no control characters, not too long. The result is not escaped, so it is not safe as HTML.
func sanitizeProviderError(msg string) string {
	// The policy escapes what it keeps, which would show "didn&#39;t" to the person.
	msg = html.UnescapeString(oauthMessagePolicy.Sanitize(msg))
	msg = strings.TrimSpace(oauthControlCharsRegex.ReplaceAllString(msg, ""))
	if runes := []rune(msg); len(runes) > maxOAuthMessageRunes {
		return string(runes[:maxOAuthMessageRunes]) + "..."
	}
	return msg
}

func pkceEnabled(policy string) bool {
	switch strings.TrimSpace(policy) {
	case models.MCPServerPKCERequired, models.MCPServerPKCESupported:
		return true
	default:
		return false
	}
}

func pkceS256Challenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func randomToken(size int) (string, error) {
	b := make([]byte, size)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func withOAuthResult(base string, success bool, message string, connectorID uuid.UUID) string {
	base = strings.TrimSpace(base)
	if base == "" {
		base = "http://localhost:4200/integrations"
	}
	u, err := url.Parse(base)
	if err != nil {
		u, _ = url.Parse("http://localhost:4200/integrations")
	}
	q := u.Query()
	if success {
		q.Set("oauth_status", "success")
	} else {
		q.Set("oauth_status", "error")
	}
	if connectorID != uuid.Nil {
		q.Set("connector_id", connectorID.String())
	}
	if strings.TrimSpace(message) != "" {
		q.Set("oauth_message", sanitizeProviderError(message))
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func sanitizePostAuthRedirectURL(raw string) string {
	parsed, err := parseOAuthEndpointURL(raw)
	if err != nil {
		return "http://localhost:4200/integrations"
	}
	return parsed.String()
}

func sanitizeCallbackRedirectURL(raw string, logger *zap.Logger) string {
	parsed, err := parseOAuthEndpointURL(raw)
	if err != nil {
		if logger != nil {
			logger.Warn("invalid MCP_OAUTH_REDIRECT_URL, falling back to default callback URL", zap.String("redirect_url", raw))
		}
		return defaultOAuthCallbackURL
	}
	return parsed.String()
}

func parseOAuthTokenHTTPError(statusCode int, body []byte) error {
	var tr tokenResponse
	decodeErr := json.Unmarshal(body, &tr)
	err := oauthTokenHTTPError(statusCode, tr, decodeErr == nil)
	if isRefusal(statusCode, tr.Error) {
		return &refusedError{err}
	}
	return err
}

func oauthTokenHTTPError(statusCode int, tr tokenResponse, isJSON bool) error {
	if isJSON {
		providerErr := sanitizeProviderError(tr.Error)
		providerDesc := sanitizeProviderError(tr.ErrorDesc)
		switch {
		case providerErr != "" && providerDesc != "":
			return fmt.Errorf("oauth token endpoint error (%d): %s: %s", statusCode, providerErr, providerDesc)
		case providerErr != "":
			return fmt.Errorf("oauth token endpoint error (%d): %s", statusCode, providerErr)
		case providerDesc != "":
			return fmt.Errorf("oauth token endpoint error (%d): %s", statusCode, providerDesc)
		}
		return fmt.Errorf("oauth token endpoint error (%d)", statusCode)
	}
	return fmt.Errorf("oauth token endpoint returned HTTP %d with non-JSON body", statusCode)
}

func normalizeAllowedRedirectOrigins(in []string) map[string]struct{} {
	out := make(map[string]struct{}, len(in))
	for _, raw := range in {
		parsed, err := parseOAuthEndpointURL(raw)
		if err != nil {
			continue
		}
		out[redirectOrigin(parsed.String())] = struct{}{}
	}
	return out
}

func redirectOrigin(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	return strings.ToLower(parsed.Scheme) + "://" + strings.ToLower(parsed.Host)
}

func (s *Service) chooseRedirect(sessionRedirect string) string {
	if normalized, ok := s.normalizeOptionalRedirect(sessionRedirect); ok && normalized != "" {
		return normalized
	}
	return s.postAuthRedirectURL
}

func (s *Service) normalizeOptionalRedirect(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", true
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return "", false
	}
	// Allow only absolute redirects to configured origins.
	if !parsed.IsAbs() {
		return "", false
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", false
	}
	if strings.TrimSpace(parsed.Host) == "" {
		return "", false
	}
	origin := strings.ToLower(parsed.Scheme) + "://" + strings.ToLower(parsed.Host)
	if _, ok := s.allowedRedirects[origin]; !ok {
		return "", false
	}
	return parsed.String(), true
}

func parseOAuthEndpointURL(rawURL string) (*url.URL, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil, err
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return nil, fmt.Errorf("scheme must be http or https")
	}
	if strings.TrimSpace(parsed.Host) == "" {
		return nil, fmt.Errorf("host is required")
	}
	return parsed, nil
}
