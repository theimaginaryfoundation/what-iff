package mcpserver

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/mcpoauth"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
)

func TestTheCallbackOnlyPassesTheAnswerOn(t *testing.T) {
	provider, prober := &fakeProvider{}, &fakeProber{}
	for name, pageErr := range map[string]error{"a sign-in under way": nil, "an old one": datastore.ErrMCPOAuthSessionExpired, "an unreadable one": errors.New("database is away")} {
		t.Run(name, func(t *testing.T) {
			oauth := &fakeOAuthService{pageURL: "http://localhost:4200/connector-sign-in#state=s", pageErr: pageErr}
			rr := httptest.NewRecorder()
			oauthRouter(provider, prober, oauth).ServeHTTP(rr, httptest.NewRequest(http.MethodGet,
				"/mcp-servers/oauth/callback?state=s&code=c&iss=https%3A%2F%2Fauth.example.com&error=e&error_description=d", nil))
			require.Equal(t, http.StatusFound, rr.Code)
			assert.Equal(t, oauth.pageURL, rr.Header().Get("Location"))
			assert.Equal(t, "no-store", rr.Header().Get("Cache-Control"))
			assert.Equal(t, "no-referrer", rr.Header().Get("Referrer-Policy"))
			assert.Equal(t, mcpoauth.SignInAnswer{State: "s", Code: "c", Iss: "https://auth.example.com", Error: "e", ErrorDescription: "d"}, oauth.lastAnswer)
			assert.Zero(t, oauth.finished)
			assert.Zero(t, prober.calls)
		})
	}
}

func TestFinishingASignIn(t *testing.T) {
	const back = "http://localhost:4200/integrations?oauth_status=error"
	for name, tc := range map[string]struct {
		result mcpoauth.SignInResult
		err    error
		status int
		want   string
	}{
		"declined at the provider": {result: mcpoauth.SignInResult{Message: "declined", RedirectURL: back}, status: http.StatusOK,
			want: `{"success":false,"message":"declined","redirect_url":"` + back + `"}`},
		"started by another account": {err: datastore.ErrMCPOAuthSessionOtherUser, status: http.StatusForbidden, want: "started from another account"},
		"unknown":                    {err: datastore.ErrMCPOAuthSessionNotFound, status: http.StatusBadRequest, want: "Start authentication again"},
		"finished before":            {err: datastore.ErrMCPOAuthSessionConsumed, status: http.StatusBadRequest, want: "Start authentication again"},
		"being finished":             {err: mcpoauth.ErrSignInUnderWay, status: http.StatusConflict, want: "still being finished"},
		"too old":                    {err: datastore.ErrMCPOAuthSessionExpired, status: http.StatusBadRequest, want: "Start authentication again"},
		"not saved":                  {err: errors.New("database is away"), status: http.StatusInternalServerError, want: "Failed to finish"},
	} {
		t.Run(name, func(t *testing.T) {
			prober := &fakeProber{}
			oauth := &fakeOAuthService{finish: tc.result, finishErr: tc.err}
			req := newAuthedRequest(t, http.MethodPost, "/mcp-servers/oauth/finish", []byte(`{"state":" s ","code":"c","iss":"i","error":"e","error_description":"d"}`))
			rr := httptest.NewRecorder()
			oauthRouter(&fakeProvider{}, prober, oauth).ServeHTTP(rr, req)

			require.Equal(t, tc.status, rr.Code, rr.Body.String())
			if tc.status == http.StatusOK {
				assert.JSONEq(t, tc.want, rr.Body.String())
			} else {
				assert.Contains(t, rr.Body.String(), tc.want)
				assert.NotContains(t, rr.Body.String(), "database")
			}
			assert.Equal(t, req.Context().Value(middleware.UserIDKey), oauth.lastUserID)
			assert.Equal(t, mcpoauth.SignInAnswer{State: "s", Code: "c", Iss: "i", Error: "e", ErrorDescription: "d"}, oauth.lastAnswer)
			assert.Zero(t, prober.calls, "tools are only listed after a sign-in that worked")
		})
	}
}

// deadlineRecorder records the deadline a handler asks for.
type deadlineRecorder struct {
	*httptest.ResponseRecorder
	deadline time.Time
}

func (d *deadlineRecorder) SetWriteDeadline(t time.Time) error {
	d.deadline = t
	return nil
}

func TestFinishingASignInHasTimeForASlowProvider(t *testing.T) {
	rr := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	oauthRouter(&fakeProvider{}, &fakeProber{}, &fakeOAuthService{}).ServeHTTP(rr,
		newAuthedRequest(t, http.MethodPost, "/mcp-servers/oauth/finish", []byte(`{"state":"s","code":"c"}`)))
	require.Equal(t, http.StatusOK, rr.Code)
	assert.Greater(t, time.Until(rr.deadline), 30*time.Second)
}

func TestFinishingASignInNeedsAnAccount(t *testing.T) {
	oauth := &fakeOAuthService{finish: mcpoauth.SignInResult{Success: true, ConnectorID: uuid.New()}}
	rr := httptest.NewRecorder()
	oauthRouter(&fakeProvider{}, &fakeProber{}, oauth).ServeHTTP(rr, httptest.NewRequest(http.MethodPost, "/mcp-servers/oauth/finish", http.NoBody))
	require.Equal(t, http.StatusUnauthorized, rr.Code)
	assert.Zero(t, oauth.finished)
}
