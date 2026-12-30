package mcpserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/mcpoauth"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/modeltypes"
)

// A saved secret stays with the address it was saved for: an update that moves the connector has to
// bring the secret again or remove it, and is refused otherwise.
func TestUpdateMCPServer_SavedSecretsStayWithTheirAddress(t *testing.T) {
	t.Parallel()
	const moved = `"server_url":"https://8.8.8.8/mcp"`
	const movedTokenURL = `"oauth_token_url":"https://8.8.8.8/token"`
	header := func(s *models.MCPServer) { s.AuthToken = "saved-token" }
	customHeader := func(s *models.MCPServer) {
		s.CustomHeaders = []modeltypes.MCPCustomHeader{{Name: "X-Api-Key", Value: "saved-key"}}
	}
	oauth := func(s *models.MCPServer) {
		s.AuthMode, s.OAuthClientSecret = models.MCPServerAuthModeOAuth, "saved-secret"
		s.OAuthAuthURL, s.OAuthTokenURL, s.OAuthClientID = "https://8.8.4.4/authorize", "https://8.8.4.4/token", "client"
	}
	for _, tc := range []struct {
		name  string
		saved func(*models.MCPServer)
		body  string
		// refused is part of the message; empty when the update is saved.
		refused string
		token   models.MCPServerAuthTokenUpdate
		secret  models.MCPOAuthSecretUpdate
	}{
		{name: "token, moved", saved: header, body: `{` + moved + `}`, refused: "Enter its token again"},
		{name: "token, moved, the form's empty field", saved: header, body: `{` + moved + `,"authentication":" "}`, refused: "Enter its token again"},
		{name: "token, another path", saved: header, body: `{"server_url":"https://8.8.4.4/other"}`, refused: "Enter its token again"},
		{name: "token, moved and entered again", saved: header, body: `{` + moved + `,"authentication":"new"}`,
			token: models.MCPServerAuthTokenUpdate{Provided: true, Value: "new"}},
		{name: "token, moved and removed", saved: header, body: `{` + moved + `,"authentication":null}`,
			token: models.MCPServerAuthTokenUpdate{Provided: true, Clear: true}},
		{name: "token, same address written differently", saved: header, body: `{"server_url":"https://8.8.4.4/mcp/"}`},
		{name: "token, renamed", saved: header, body: `{"name":"renamed"}`},
		{name: "a token the connector does not use is removed", saved: func(s *models.MCPServer) { oauth(s); header(s) }, body: `{` + moved + `}`,
			token: models.MCPServerAuthTokenUpdate{Provided: true, Clear: true}},

		{name: "custom header, moved", saved: customHeader, body: `{` + moved + `}`, refused: "Enter its custom header values again"},
		{name: "custom header, moved, listed without its value", saved: customHeader, body: `{` + moved + `,"custom_headers":[{"name":"X-Api-Key"}]}`, refused: "Enter its custom header values again"},
		{name: "custom header, moved and entered again", saved: customHeader, body: `{` + moved + `,"custom_headers":[{"name":"X-Api-Key","value":"new"}]}`,
			token: models.MCPServerAuthTokenUpdate{Provided: true, Clear: true}},
		{name: "custom header, moved and removed", saved: customHeader, body: `{` + moved + `,"custom_headers":[]}`,
			token: models.MCPServerAuthTokenUpdate{Provided: true, Clear: true}},

		{name: "client secret, new token URL", saved: oauth, body: `{` + movedTokenURL + `}`, refused: "Enter the client secret again"},
		{name: "client secret, new token URL and entered again", saved: oauth, body: `{` + movedTokenURL + `,"oauth_client_secret":"new"}`,
			secret: models.MCPOAuthSecretUpdate{Provided: true, Value: "new"}},
		{name: "client secret, new token URL and removed", saved: oauth, body: `{` + movedTokenURL + `,"oauth_client_secret":null}`,
			secret: models.MCPOAuthSecretUpdate{Provided: true, Clear: true}},
		{name: "a client secret the connector does not use is removed", saved: oauth, body: `{` + movedTokenURL + `,"auth_mode":"header"}`,
			secret: models.MCPOAuthSecretUpdate{Provided: true, Clear: true}},
		{name: "client secret, new scopes", saved: oauth, body: `{"oauth_scopes":["read"]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider := &fakeProvider{getFn: func(_ context.Context, _, id uuid.UUID) (*models.MCPServer, error) {
				s := &models.MCPServer{ID: id, Name: "n", Description: "d", ServerURL: "https://8.8.4.4/mcp", AuthMode: models.MCPServerAuthModeHeader}
				tc.saved(s)
				return s, nil
			}}
			rr := httptest.NewRecorder()
			newRouter(provider, &fakeProber{}).ServeHTTP(rr, newAuthedRequest(t, http.MethodPatch, "/mcp-servers/"+uuid.NewString(), []byte(tc.body)))

			if tc.refused != "" {
				require.Equal(t, http.StatusBadRequest, rr.Code, rr.Body.String())
				require.Contains(t, rr.Body.String(), tc.refused)
				require.Nil(t, provider.updated, "a refused update saves nothing")
				return
			}
			require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
			require.Equal(t, tc.token, provider.tokenUpdate)
			require.Equal(t, tc.secret, provider.secretUpdate)
			for _, h := range provider.updated.CustomHeaders {
				require.NotEqual(t, "saved-key", h.Value)
			}
		})
	}
}

// A connector whose sign-in is read from its server keeps the person's own client when it moves, but
// not that client's secret when the new server names another token address.
func TestUpdateMCPServer_OwnClientSecretStaysWithItsTokenAddress(t *testing.T) {
	t.Parallel()
	const keep, remove = "", `,"oauth_client_secret":null`
	for _, tc := range []struct {
		tokenURL, secret string
		want             int
	}{
		{"https://8.8.4.4/token", keep, http.StatusOK},
		{"https://8.8.8.8/token", keep, http.StatusBadRequest},
		{"https://8.8.8.8/token", remove, http.StatusOK},
	} {
		provider := &fakeProvider{getFn: func(_ context.Context, _, id uuid.UUID) (*models.MCPServer, error) {
			return &models.MCPServer{
				ID: id, Name: "n", Description: "d", ServerURL: "https://8.8.4.4/mcp", AuthMode: models.MCPServerAuthModeOAuth,
				OAuthIssuer: "https://8.8.4.4", OAuthAuthURL: "https://8.8.4.4/authorize", OAuthTokenURL: "https://8.8.4.4/token",
				OAuthClientID: "mine", OAuthClientSecret: "saved-secret", OAuthClientRegistration: models.MCPOAuthRegistrationManual,
			}, nil
		}}
		oauth := &fakeOAuthService{discovery: &mcpoauth.Discovery{
			Issuer: "https://8.8.4.4", AuthorizationEndpoint: "https://8.8.4.4/authorize", TokenEndpoint: tc.tokenURL,
		}}
		rr := httptest.NewRecorder()
		newRouterWithOAuth(provider, &fakeProber{}, oauth).ServeHTTP(rr, newAuthedRequest(t, http.MethodPatch, "/mcp-servers/"+uuid.NewString(),
			[]byte(`{"server_url":"https://8.8.8.8/mcp","oauth_auto":true,"oauth_client_id":"mine"`+tc.secret+`}`)))
		require.Equal(t, tc.want, rr.Code, rr.Body.String())
		require.Equal(t, tc.want == http.StatusOK, provider.updated != nil)
		require.Equal(t, tc.secret == remove, provider.secretUpdate.Clear)
	}
}

func TestUpdateMCPServer_MovedMeanwhileIsAConflict(t *testing.T) {
	t.Parallel()
	provider := &fakeProvider{updateErr: datastore.ErrMCPServerMoved, getFn: func(_ context.Context, _, id uuid.UUID) (*models.MCPServer, error) {
		return &models.MCPServer{ID: id, Name: "n", Description: "d", ServerURL: "https://8.8.4.4/mcp", AuthMode: models.MCPServerAuthModeHeader}, nil
	}}
	rr := httptest.NewRecorder()
	newRouter(provider, &fakeProber{}).ServeHTTP(rr, newAuthedRequest(t, http.MethodPatch, "/mcp-servers/"+uuid.NewString(), []byte(`{"name":"renamed"}`)))
	require.Equal(t, http.StatusConflict, rr.Code, rr.Body.String())
	require.Contains(t, rr.Body.String(), "nothing was saved")
}
