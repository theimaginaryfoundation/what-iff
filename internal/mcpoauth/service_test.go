package mcpoauth

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

type fakeStore struct {
	server          *models.MCPServer
	createdState    string
	createdVerifier string
	createdRedirect string
	consumeRedirect string
	savedTokenSet   *models.MCPOAuthTokenSet
	saveErr         error
}

func (f *fakeStore) GetMCPServer(context.Context, uuid.UUID, uuid.UUID) (*models.MCPServer, error) {
	return f.server, nil
}
func (f *fakeStore) CreateMCPOAuthSession(_ context.Context, _ uuid.UUID, _ models.MCPServer, state, codeVerifier, redirectAfter string, _ time.Time) (*models.MCPOAuthSession, error) {
	f.createdState = state
	f.createdVerifier = codeVerifier
	f.createdRedirect = redirectAfter
	return &models.MCPOAuthSession{State: state, CodeVerifier: codeVerifier}, nil
}
func (f *fakeStore) ConsumeMCPOAuthSessionByState(context.Context, string) (*models.MCPOAuthSession, *models.MCPServer, error) {
	return &models.MCPOAuthSession{
		UserID:        f.server.UserID,
		MCPServerID:   f.server.ID,
		State:         "state",
		CodeVerifier:  f.createdVerifier,
		RedirectAfter: f.consumeRedirect,
	}, f.server, nil
}
func (f *fakeStore) SaveMCPServerOAuthTokens(_ context.Context, _, _ uuid.UUID, set models.MCPOAuthTokenSet) error {
	copy := set
	f.savedTokenSet = &copy
	return f.saveErr
}
func (f *fakeStore) MarkMCPServerOAuthRefreshFailure(context.Context, uuid.UUID, uuid.UUID, models.MCPOAuthRefreshFailure) error {
	return nil
}
func (f *fakeStore) ListOAuthMCPServersDueForRefresh(context.Context, time.Time, int) ([]*models.MCPServer, error) {
	return nil, nil
}
func (f *fakeStore) MarkMCPServerOAuthExpiring(context.Context, uuid.UUID, uuid.UUID, string) error {
	return nil
}

func TestStartAuthBuildsAuthorizeURL(t *testing.T) {
	store := &fakeStore{
		server: &models.MCPServer{
			ID:              uuid.New(),
			UserID:          uuid.New(),
			AuthMode:        models.MCPServerAuthModeOAuth,
			OAuthAuthURL:    "https://accounts.example.com/auth",
			OAuthTokenURL:   "https://accounts.example.com/token",
			OAuthClientID:   "client-id",
			OAuthScopes:     []string{"openid", "email"},
			OAuthPKCEPolicy: models.MCPServerPKCERequired,
		},
	}
	svc := New(store, loopbackHTTPClient(), nil, Config{
		RedirectURL:      "http://localhost:8080/api/mcp-servers/oauth/callback",
		AllowedRedirects: []string{"http://localhost:4200"},
	})
	authURL, err := svc.StartAuth(context.Background(), store.server.UserID, store.server.ID, "")
	require.NoError(t, err)
	require.Contains(t, authURL, "response_type=code")
	require.Contains(t, authURL, "client_id=client-id")
	require.NotEmpty(t, store.createdState)
	require.NotEmpty(t, store.createdVerifier)
}

func TestHandleCallbackExchangesAndStoresTokens(t *testing.T) {
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"at","refresh_token":"rt","expires_in":3600}`))
	}))
	defer tokenSrv.Close()

	store := &fakeStore{
		server: &models.MCPServer{
			ID:                uuid.New(),
			UserID:            uuid.New(),
			AuthMode:          models.MCPServerAuthModeOAuth,
			OAuthTokenURL:     tokenSrv.URL,
			OAuthClientID:     "client-id",
			OAuthClientSecret: "secret",
		},
	}
	svc := New(store, loopbackHTTPClient(), nil, Config{
		RedirectURL:         "http://localhost:8080/api/mcp-servers/oauth/callback",
		PostAuthRedirectURL: "http://localhost:4200/integrations",
		AllowedRedirects:    []string{"http://localhost:4200"},
	})
	store.createdVerifier = "verifier"
	res, err := svc.HandleCallback(context.Background(), CallbackParams{State: "state", Code: "auth-code"})
	redirectURL, success := res.RedirectURL, res.Success
	require.NoError(t, err)
	require.True(t, success)
	require.Contains(t, redirectURL, "oauth_status=success")
	require.NotNil(t, store.savedTokenSet)
	require.Equal(t, "at", store.savedTokenSet.AccessToken)
	require.Equal(t, "rt", store.savedTokenSet.RefreshToken)
	require.Same(t, store.server, store.savedTokenSet.IssuedFor)
}

func TestStartAuthRejectsNonOAuthConnector(t *testing.T) {
	store := &fakeStore{
		server: &models.MCPServer{
			ID:       uuid.New(),
			UserID:   uuid.New(),
			AuthMode: models.MCPServerAuthModeHeader,
		},
	}
	svc := New(store, loopbackHTTPClient(), nil, Config{
		RedirectURL:      "http://localhost:8080/api/mcp-servers/oauth/callback",
		AllowedRedirects: []string{"http://localhost:4200"},
	})
	_, err := svc.StartAuth(context.Background(), store.server.UserID, store.server.ID, "")
	require.ErrorIs(t, err, datastore.ErrMCPOAuthConnectorNotReady)
}

func TestStartAuthRejectsInvalidURLs(t *testing.T) {
	store := &fakeStore{
		server: &models.MCPServer{
			ID:            uuid.New(),
			UserID:        uuid.New(),
			AuthMode:      models.MCPServerAuthModeOAuth,
			OAuthAuthURL:  "not-a-url",
			OAuthTokenURL: "https://oauth.example.com/token",
			OAuthClientID: "client-id",
		},
	}
	svc := New(store, loopbackHTTPClient(), nil, Config{
		RedirectURL:      "http://localhost:8080/api/mcp-servers/oauth/callback",
		AllowedRedirects: []string{"http://localhost:4200"},
	})
	_, err := svc.StartAuth(context.Background(), store.server.UserID, store.server.ID, "")
	require.Error(t, err)
	require.Contains(t, err.Error(), "invalid oauth auth url")
}

func TestHandleCallbackFailsOnMalformedTokenJSON(t *testing.T) {
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`not-json`))
	}))
	defer tokenSrv.Close()

	store := &fakeStore{
		server: &models.MCPServer{
			ID:                uuid.New(),
			UserID:            uuid.New(),
			AuthMode:          models.MCPServerAuthModeOAuth,
			OAuthTokenURL:     tokenSrv.URL,
			OAuthClientID:     "client-id",
			OAuthClientSecret: "secret",
		},
	}
	svc := New(store, loopbackHTTPClient(), nil, Config{
		RedirectURL:         "http://localhost:8080/api/mcp-servers/oauth/callback",
		PostAuthRedirectURL: "http://localhost:4200/integrations",
		AllowedRedirects:    []string{"http://localhost:4200"},
	})
	store.createdVerifier = "verifier"
	res, err := svc.HandleCallback(context.Background(), CallbackParams{State: "state", Code: "auth-code"})
	redirectURL, message, success := res.RedirectURL, res.Message, res.Success
	require.NoError(t, err)
	require.False(t, success)
	require.Contains(t, message, "Failed to exchange OAuth authorization code")
	require.Contains(t, redirectURL, "oauth_status=error")
	require.Nil(t, store.savedTokenSet)
}

func TestWithOAuthResult_SanitizesOAuthMessage(t *testing.T) {
	redirect := withOAuthResult("http://localhost:4200/integrations", false, `<script>alert("xss")</script> oauth <b>error</b>`, uuid.New())
	parsed, err := url.Parse(redirect)
	require.NoError(t, err)
	raw := parsed.Query().Get("oauth_message")
	require.NotContains(t, strings.ToLower(raw), "<script")
	require.NotContains(t, strings.ToLower(raw), "</script")
	require.Equal(t, "oauth error", raw)
}

func TestHandleCallback_MessageReadsAsPlainText(t *testing.T) {
	store := &fakeStore{server: &models.MCPServer{ID: uuid.New(), UserID: uuid.New(), OAuthIssuer: "https://sign-in.example.com"}}
	svc := New(store, loopbackHTTPClient(), nil, Config{PostAuthRedirectURL: "http://localhost:4200/integrations"})

	for name, tc := range map[string]struct {
		params CallbackParams
		want   string
	}{
		"our own words": {
			CallbackParams{State: "state", Iss: "https://other.example.com"},
			"The sign-in answer didn't come from this connector's sign-in server. Start authentication again.",
		},
		"the provider's words": {
			CallbackParams{State: "state", Error: "access_denied", ErrorDescription: `You can't use "R&D" here: ask for &lt;read&gt; <b>first</b>`},
			`OAuth provider declined authentication: You can't use "R&D" here: ask for <read> first`,
		},
		"only markup": {
			CallbackParams{State: "state", Error: "access_denied", ErrorDescription: "<b></b>"},
			"OAuth provider declined authentication.",
		},
	} {
		t.Run(name, func(t *testing.T) {
			res, err := svc.HandleCallback(context.Background(), tc.params)
			require.NoError(t, err)
			parsed, err := url.Parse(res.RedirectURL)
			require.NoError(t, err)
			require.Equal(t, tc.want, parsed.Query().Get("oauth_message"))
			require.Equal(t, tc.want, res.Message)
		})
	}
}

func TestSanitizeProviderError_CutsBetweenCharacters(t *testing.T) {
	require.Equal(t, strings.Repeat("é", maxOAuthMessageRunes)+"...", sanitizeProviderError(strings.Repeat("é", maxOAuthMessageRunes+1)))
	require.Equal(t, strings.Repeat("é", maxOAuthMessageRunes), sanitizeProviderError(strings.Repeat("é", maxOAuthMessageRunes)))
}

func TestStartAuthRejectsDisallowedRedirectAfter(t *testing.T) {
	store := &fakeStore{
		server: &models.MCPServer{
			ID:            uuid.New(),
			UserID:        uuid.New(),
			AuthMode:      models.MCPServerAuthModeOAuth,
			OAuthAuthURL:  "https://accounts.example.com/auth",
			OAuthTokenURL: "https://oauth.example.com/token",
			OAuthClientID: "client-id",
		},
	}
	svc := New(store, loopbackHTTPClient(), nil, Config{
		RedirectURL:         "http://localhost:8080/api/mcp-servers/oauth/callback",
		PostAuthRedirectURL: "http://localhost:4200/integrations",
		AllowedRedirects:    []string{"http://localhost:4200"},
	})
	_, err := svc.StartAuth(context.Background(), store.server.UserID, store.server.ID, "https://evil.example/steal")
	require.ErrorIs(t, err, ErrInvalidRedirectAfter)
}

func TestHandleCallbackFallsBackWhenSessionRedirectNotAllowed(t *testing.T) {
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"at","refresh_token":"rt","expires_in":3600}`))
	}))
	defer tokenSrv.Close()

	store := &fakeStore{
		server: &models.MCPServer{
			ID:                uuid.New(),
			UserID:            uuid.New(),
			AuthMode:          models.MCPServerAuthModeOAuth,
			OAuthTokenURL:     tokenSrv.URL,
			OAuthClientID:     "client-id",
			OAuthClientSecret: "secret",
		},
		consumeRedirect: "https://evil.example/capture",
	}
	svc := New(store, loopbackHTTPClient(), nil, Config{
		RedirectURL:         "http://localhost:8080/api/mcp-servers/oauth/callback",
		PostAuthRedirectURL: "http://localhost:4200/integrations",
		AllowedRedirects:    []string{"http://localhost:4200"},
	})
	store.createdVerifier = "verifier"
	res, err := svc.HandleCallback(context.Background(), CallbackParams{State: "state", Code: "auth-code"})
	redirectURL, success := res.RedirectURL, res.Success
	require.NoError(t, err)
	require.True(t, success)
	require.True(t, strings.HasPrefix(redirectURL, "http://localhost:4200/integrations"))
}

func TestNew_InvalidRedirectURLFallsBackToDefaultCallback(t *testing.T) {
	store := &fakeStore{
		server: &models.MCPServer{
			ID:            uuid.New(),
			UserID:        uuid.New(),
			AuthMode:      models.MCPServerAuthModeOAuth,
			OAuthAuthURL:  "https://accounts.example.com/auth",
			OAuthTokenURL: "https://oauth.example.com/token",
			OAuthClientID: "client-id",
		},
	}
	svc := New(store, loopbackHTTPClient(), nil, Config{
		RedirectURL:      "://bad",
		AllowedRedirects: []string{"http://localhost:4200"},
	})
	authURL, err := svc.StartAuth(context.Background(), store.server.UserID, store.server.ID, "")
	require.NoError(t, err)
	require.Contains(t, authURL, url.QueryEscape(defaultOAuthCallbackURL))
	require.Equal(t, defaultOAuthCallbackURL, svc.CallbackURL())
}

func TestCallbackURL_ReportsConfiguredRedirect(t *testing.T) {
	svc := New(&fakeStore{}, loopbackHTTPClient(), nil, Config{RedirectURL: "https://api.example.com/api/mcp-servers/oauth/callback"})
	require.Equal(t, "https://api.example.com/api/mcp-servers/oauth/callback", svc.CallbackURL())
}

func TestTokenRequest_HTTPErrorIncludesProviderDescription(t *testing.T) {
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"bad code"}`))
	}))
	defer tokenSrv.Close()

	svc := New(&fakeStore{}, loopbackHTTPClient(), nil, Config{})
	_, err := svc.tokenRequest(context.Background(), &models.MCPServer{OAuthTokenURL: tokenSrv.URL}, url.Values{"grant_type": {"authorization_code"}})
	require.EqualError(t, err, "oauth token endpoint error (400): invalid_grant: bad code")
}

func TestTokenRequest_HTTPErrorNonJSONBody(t *testing.T) {
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`not-json`))
	}))
	defer tokenSrv.Close()

	svc := New(&fakeStore{}, loopbackHTTPClient(), nil, Config{})
	_, err := svc.tokenRequest(context.Background(), &models.MCPServer{OAuthTokenURL: tokenSrv.URL}, url.Values{"grant_type": {"authorization_code"}})
	require.EqualError(t, err, fmt.Sprintf("oauth token endpoint returned HTTP %d with non-JSON body", http.StatusBadRequest))
}

func TestTokenRequest_RejectsOversizedResponse(t *testing.T) {
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"access_token":"` + strings.Repeat("a", maxTokenResponseBytes) + `"}`))
	}))
	defer tokenSrv.Close()

	svc := New(&fakeStore{}, loopbackHTTPClient(), nil, Config{})
	_, err := svc.tokenRequest(context.Background(), &models.MCPServer{OAuthTokenURL: tokenSrv.URL}, url.Values{"grant_type": {"authorization_code"}})
	require.ErrorContains(t, err, "(status 200) exceeds")
}

func TestHandleCallback_ConnectorDeletedMeanwhile(t *testing.T) {
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"access_token":"at"}`))
	}))
	defer tokenSrv.Close()
	store := &fakeStore{
		server:  &models.MCPServer{ID: uuid.New(), UserID: uuid.New(), OAuthTokenURL: tokenSrv.URL},
		saveErr: datastore.ErrMCPServerNotFound,
	}
	svc := New(store, loopbackHTTPClient(), nil, Config{})
	res, err := svc.HandleCallback(context.Background(), CallbackParams{State: "state", Code: "auth-code"})
	require.NoError(t, err)
	require.False(t, res.Success)
	require.Contains(t, res.Message, "deleted")
}
