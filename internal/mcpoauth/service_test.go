package mcpoauth

import (
	"context"
	"encoding/base64"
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
	sessionErr      error
	consumed        int
	taken           *models.MCPOAuthSession
	takenErr        error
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
func (f *fakeStore) MCPOAuthSessionRedirect(context.Context, string) (string, error) {
	return f.consumeRedirect, f.sessionErr
}
func (f *fakeStore) ConsumeMCPOAuthSession(_ context.Context, userID uuid.UUID, _ string) (*models.MCPOAuthSession, *models.MCPServer, error) {
	if f.sessionErr != nil {
		return nil, nil, f.sessionErr
	}
	if userID != f.server.UserID {
		return nil, nil, datastore.ErrMCPOAuthSessionOtherUser
	}
	f.consumed++
	return &models.MCPOAuthSession{
		UserID:        f.server.UserID,
		MCPServerID:   f.server.ID,
		State:         "state",
		CodeVerifier:  f.createdVerifier,
		RedirectAfter: f.consumeRedirect,
	}, f.server, nil
}
func (f *fakeStore) TakenMCPOAuthSession(context.Context, uuid.UUID, string) (*models.MCPOAuthSession, *models.MCPServer, error) {
	return f.taken, f.server, f.takenErr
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

func TestFinishSignInExchangesAndStoresTokens(t *testing.T) {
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
	res, err := svc.FinishSignIn(context.Background(), store.server.UserID, SignInAnswer{State: "state", Code: "auth-code"})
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

func TestFinishSignInFailsOnMalformedTokenJSON(t *testing.T) {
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
	res, err := svc.FinishSignIn(context.Background(), store.server.UserID, SignInAnswer{State: "state", Code: "auth-code"})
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

func TestFinishSignIn_MessageReadsAsPlainText(t *testing.T) {
	store := &fakeStore{server: &models.MCPServer{ID: uuid.New(), UserID: uuid.New(), OAuthIssuer: "https://sign-in.example.com"}}
	svc := New(store, loopbackHTTPClient(), nil, Config{PostAuthRedirectURL: "http://localhost:4200/integrations"})

	for name, tc := range map[string]struct {
		params SignInAnswer
		want   string
	}{
		"our own words": {
			SignInAnswer{State: "state", Iss: "https://other.example.com"},
			"The sign-in answer didn't come from this connector's sign-in server. Start authentication again.",
		},
		"the provider's words": {
			SignInAnswer{State: "state", Error: "access_denied", ErrorDescription: `You can't use "R&D" here: ask for &lt;read&gt; <b>first</b>`},
			`OAuth provider declined authentication: You can't use "R&D" here: ask for <read> first`,
		},
		"only markup": {
			SignInAnswer{State: "state", Error: "access_denied", ErrorDescription: "<b></b>"},
			"OAuth provider declined authentication.",
		},
	} {
		t.Run(name, func(t *testing.T) {
			res, err := svc.FinishSignIn(context.Background(), store.server.UserID, tc.params)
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

func TestFinishSignInFallsBackWhenSessionRedirectNotAllowed(t *testing.T) {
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
	res, err := svc.FinishSignIn(context.Background(), store.server.UserID, SignInAnswer{State: "state", Code: "auth-code"})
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

func TestFinishSignIn_ConnectorDeletedMeanwhile(t *testing.T) {
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"access_token":"at"}`))
	}))
	defer tokenSrv.Close()
	store := &fakeStore{
		server:  &models.MCPServer{ID: uuid.New(), UserID: uuid.New(), OAuthTokenURL: tokenSrv.URL},
		saveErr: datastore.ErrMCPServerNotFound,
	}
	svc := New(store, loopbackHTTPClient(), nil, Config{})
	res, err := svc.FinishSignIn(context.Background(), store.server.UserID, SignInAnswer{State: "state", Code: "auth-code"})
	require.NoError(t, err)
	require.False(t, res.Success)
	require.Contains(t, res.Message, "deleted")
}

// The callback's request names no account, so it only hands the answer to the web app's page: no code
// is exchanged, no session used up and nothing saved.
func TestSignInPageURL_PassesTheAnswerOnAndChangesNothing(t *testing.T) {
	exchanges := 0
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		exchanges++
		_, _ = w.Write([]byte(`{"access_token":"at"}`))
	}))
	defer tokenSrv.Close()
	for name, tc := range map[string]struct{ redirectAfter, origin string }{
		"the default page":                 {"", "http://localhost:4200"},
		"started from an allowed address":  {"https://app.example.com/chat/1?a=b", "https://app.example.com"},
		"started from an address like it":  {"https://app.example.com.evil.example/", "http://localhost:4200"},
		"an address no longer in the list": {"https://old.example.com/chat/1", "http://localhost:4200"},
	} {
		t.Run(name, func(t *testing.T) {
			store := &fakeStore{server: &models.MCPServer{ID: uuid.New(), UserID: uuid.New(), OAuthTokenURL: tokenSrv.URL}, consumeRedirect: tc.redirectAfter}
			svc := New(store, loopbackHTTPClient(), nil, Config{
				PostAuthRedirectURL: "http://localhost:4200/integrations", AllowedRedirects: []string{"http://localhost:4200", "https://app.example.com"},
			})
			got, err := svc.SignInPageURL(context.Background(), SignInAnswer{State: "st&te", Code: "c#1+/=", Iss: "https://auth.example.com", Error: "e", ErrorDescription: "d é"})
			require.NoError(t, err)

			page, answer, _ := strings.Cut(got, "#")
			require.Equal(t, tc.origin+"/connector-sign-in", page)
			decoded, err := base64.RawURLEncoding.DecodeString(answer)
			require.NoError(t, err)
			require.JSONEq(t, `{"state":"st&te","code":"c#1+/=","iss":"https://auth.example.com","error":"e","error_description":"d é"}`, string(decoded))
			require.Zero(t, store.consumed)
			require.Nil(t, store.savedTokenSet)
		})
	}
	require.Zero(t, exchanges)
}

func TestSignInPageURL_AnUnknownSignInGoesBackWithAnError(t *testing.T) {
	store := &fakeStore{sessionErr: datastore.ErrMCPOAuthSessionExpired}
	svc := New(store, loopbackHTTPClient(), nil, Config{PostAuthRedirectURL: "http://localhost:4200/integrations"})
	got, err := svc.SignInPageURL(context.Background(), SignInAnswer{State: "state", Code: "code"})
	require.ErrorIs(t, err, datastore.ErrMCPOAuthSessionExpired)
	require.True(t, strings.HasPrefix(got, "http://localhost:4200/integrations?"))
	require.Contains(t, got, "oauth_status=error")
	require.NotContains(t, got, "code=code")
}

func TestFinishSignIn_OnlyForTheUserWhoStartedIt(t *testing.T) {
	exchanges := 0
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		exchanges++
		_, _ = w.Write([]byte(`{"access_token":"at"}`))
	}))
	defer tokenSrv.Close()
	store := &fakeStore{server: &models.MCPServer{ID: uuid.New(), UserID: uuid.New(), OAuthTokenURL: tokenSrv.URL}}
	svc := New(store, loopbackHTTPClient(), nil, Config{})

	_, err := svc.FinishSignIn(context.Background(), uuid.New(), SignInAnswer{State: "state", Code: "code"})
	require.ErrorIs(t, err, datastore.ErrMCPOAuthSessionOtherUser)
	require.Zero(t, exchanges)
	require.Nil(t, store.savedTokenSet)

	res, err := svc.FinishSignIn(context.Background(), store.server.UserID, SignInAnswer{State: "state", Code: "code"})
	require.NoError(t, err)
	require.True(t, res.Success)
	require.Same(t, store.server, store.savedTokenSet.IssuedFor)
}

func TestFinishSignIn_AskedAgainTellsHowItWent(t *testing.T) {
	at := func(d time.Duration) *time.Time { v := time.Now().Add(d); return &v }
	for name, tc := range map[string]struct {
		taken         *time.Time
		authenticated *time.Time
		takenErr      error
		want          error
	}{
		"signed in":                        {taken: at(-time.Minute), authenticated: at(-59 * time.Second)},
		"still being finished":             {taken: at(-time.Second), want: ErrSignInUnderWay},
		"still, with an earlier sign-in":   {taken: at(-time.Second), authenticated: at(-time.Hour), want: ErrSignInUnderWay},
		"failed":                           {taken: at(-time.Minute), want: datastore.ErrMCPOAuthSessionConsumed},
		"failed, with an earlier sign-in":  {taken: at(-time.Minute), authenticated: at(-time.Hour), want: datastore.ErrMCPOAuthSessionConsumed},
		"another person's, or gone by now": {taken: at(0), takenErr: datastore.ErrMCPOAuthSessionNotFound, want: datastore.ErrMCPOAuthSessionNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			server := &models.MCPServer{ID: uuid.New(), UserID: uuid.New(), OAuthAuthenticatedAt: tc.authenticated, OAuthHasAccessToken: tc.authenticated != nil}
			store := &fakeStore{
				server: server, sessionErr: datastore.ErrMCPOAuthSessionConsumed, takenErr: tc.takenErr,
				taken: &models.MCPOAuthSession{MCPServerID: server.ID, ConsumedAt: tc.taken},
			}
			svc := New(store, loopbackHTTPClient(), nil, Config{PostAuthRedirectURL: "http://localhost:4200/integrations"})
			res, err := svc.FinishSignIn(context.Background(), server.UserID, SignInAnswer{State: "state", Code: "code"})
			require.ErrorIs(t, err, tc.want)
			require.Equal(t, tc.want == nil, res.Success)
			if tc.want == nil {
				require.Equal(t, server.ID, res.ConnectorID)
				require.Contains(t, res.RedirectURL, "oauth_status=success")
			}
		})
	}
}

func TestFinishSignIn_ConnectorChangedMeanwhile(t *testing.T) {
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"access_token":"at"}`))
	}))
	defer tokenSrv.Close()
	store := &fakeStore{
		server:  &models.MCPServer{ID: uuid.New(), UserID: uuid.New(), OAuthTokenURL: tokenSrv.URL},
		saveErr: datastore.ErrMCPOAuthTokensReplaced,
	}
	res, err := New(store, loopbackHTTPClient(), nil, Config{}).FinishSignIn(context.Background(), store.server.UserID, SignInAnswer{State: "state", Code: "code"})
	require.NoError(t, err)
	require.False(t, res.Success)
	require.Contains(t, res.Message, "changed during the sign-in")
}
