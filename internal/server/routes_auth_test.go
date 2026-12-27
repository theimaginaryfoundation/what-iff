package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/internal/auth"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// publicRoutes are the routes that run without a signed-in user or a webhook token, with why.
// Add a route here only when it is meant to be open to anyone.
var publicRoutes = map[string]string{
	"GET /health":       "health check",
	"GET /health/live":  "health check",
	"GET /health/ready": "health check",
	"GET /version":      "build information",
	"GET /model":        "the model catalogue; a signed-in user also sees their own models",

	"POST /user/register": "creates the account",
	"POST /user/login":    "signs in",
	"POST /user/refresh":  "the refresh token in the body is the credential",

	// The key in the path is the credential, with the link's passcode when it has one.
	"GET /shared/{key:[A-Za-z0-9_-]{22}}":                  "share link",
	"GET /shared/{key:[A-Za-z0-9_-]{22}}/content":          "share link",
	"HEAD /shared/{key:[A-Za-z0-9_-]{22}}/content":         "share link",
	"GET /shared/{key:[A-Za-z0-9_-]{22}}/files":            "share link",
	"GET /shared/{key:[A-Za-z0-9_-]{22}}/files/{path:.+}":  "share link",
	"HEAD /shared/{key:[A-Za-z0-9_-]{22}}/files/{path:.+}": "share link",
	"POST /shared/{key:[A-Za-z0-9_-]{22}}/unlock":          "share link",

	// The signed token in the path is the credential.
	"GET /export-download/{token}":       "emailed export link",
	"HEAD /export-download/{token}":      "emailed export link",
	"GET /export-download/{token}/file":  "emailed export link",
	"HEAD /export-download/{token}/file": "emailed export link",

	// Used during an MCP OAuth sign-in: the provider sends the browser to the callback, and sign-in
	// servers fetch the metadata.
	"GET /mcp-servers/oauth/callback":             "the provider sends the browser here",
	"GET /mcp-servers/oauth/client-metadata.json": "public client metadata",
	"GET /mcp-server/oauth/callback":              "alias of /mcp-servers",
	"GET /mcp-server/oauth/client-metadata.json":  "alias of /mcp-servers",
	"GET /browser/live":                           "a single-use ticket stands in for the header",
}

// missingCredentials is what the sign-in and webhook-token middlewares answer without an
// Authorization header. The test looks for it, not just for a 401, because a handler can answer 401
// itself: a route mounted on the wrong router would look protected.
const missingCredentials = "Authorization header missing"

func TestEveryRouteNeedsCredentialsUnlessListedAsPublic(t *testing.T) {
	s, _ := newTestServer(t)

	served := map[string]bool{}
	for _, r := range apiRoutes(t, s) {
		served[r.String()] = true
		path := fillPath(r.path, placeholder)
		requireServedBy(t, s, r, path)

		rec := call(t, s, "", r.method, path, "{}")
		refused := rec.Code == http.StatusUnauthorized && errorMessage(rec.Body.Bytes()) == missingCredentials
		if _, public := publicRoutes[r.String()]; public {
			assert.False(t, refused, "%s is listed as public but asks for credentials", r)
		} else {
			assert.True(t, refused, "%s ran without credentials (status %d). Register it on the authenticated router, "+
				"or list it in publicRoutes if anyone may call it", r, rec.Code)
		}
	}
	for r := range publicRoutes {
		assert.True(t, served[r], "publicRoutes lists %s, which the server does not serve", r)
	}
}

func TestStaffRoutesRefuseOtherUsers(t *testing.T) {
	s, client := newTestServer(t)
	user := signUp(t, client, "user", "user")
	admin := signUp(t, client, "admin", "admin")

	checked := 0
	for _, r := range apiRoutes(t, s) {
		if !strings.HasPrefix(r.path, "/v1/") {
			continue
		}
		checked++
		path := fillPath(r.path, placeholder)
		rec := call(t, s, user, r.method, path, "{}")
		assert.Equal(t, http.StatusForbidden, rec.Code, "%s answered a user who is not staff", r)
		rec = call(t, s, admin, r.method, path, "{}")
		assert.NotContains(t, []int{http.StatusUnauthorized, http.StatusForbidden}, rec.Code, "%s refused an admin", r)
	}
	require.Positive(t, checked)
}

// A browser sends the preflight without credentials, so every route must answer it before sign-in is
// checked, and only the app's own origin may be allowed in.
func TestPreflightOnEveryRoute(t *testing.T) {
	s, _ := newTestServer(t)
	for _, r := range apiRoutes(t, s) {
		for _, origin := range []string{appOrigin, "https://other.example.com"} {
			req := httptest.NewRequest(http.MethodOptions, "/api"+fillPath(r.path, placeholder), nil)
			req.Header.Set("Origin", origin)
			req.Header.Set("Access-Control-Request-Method", r.method)
			rec := httptest.NewRecorder()
			s.router.ServeHTTP(rec, req)

			assert.Equal(t, http.StatusOK, rec.Code, "%s", r)
			if origin != appOrigin {
				assert.Empty(t, rec.Header().Get("Access-Control-Allow-Origin"), "%s lets %s in", r, origin)
				continue
			}
			assert.Equal(t, appOrigin, rec.Header().Get("Access-Control-Allow-Origin"), "%s", r)
			assert.Contains(t, rec.Header().Get("Access-Control-Allow-Headers"), "Authorization", "%s", r)
			if r.method != http.MethodHead { // browsers never ask about HEAD
				assert.Contains(t, rec.Header().Get("Access-Control-Allow-Methods"), r.method, "%s", r)
			}
		}
	}
}

// placeholder fills a path parameter with a value its route accepts and no record has.
func placeholder(name string) string {
	switch name {
	case "key":
		return "abcdefghijklmnopqrstuv" // a share link's key is 22 characters
	default:
		return uuid.NewString()
	}
}

// requireServedBy checks that path reaches r, so a test of r does not test another route that
// matches first.
func requireServedBy(t *testing.T, s *Server, r route, path string) {
	t.Helper()
	req, err := http.NewRequest(r.method, "/api"+path, nil)
	require.NoError(t, err)
	var match mux.RouteMatch
	require.True(t, s.router.Match(req, &match), "%s does not match %s", path, r)
	template, err := match.Route.GetPathTemplate()
	require.NoError(t, err)
	require.Equal(t, "/api"+r.path, template, "%s is served by another route", r)
}

// signUp creates a user holding role and returns their access token.
func signUp(t *testing.T, client *ent.Client, name, role string) string {
	t.Helper()
	ctx := t.Context()
	r := client.Role.Create().SetName(role).SaveX(ctx)
	u := client.User.Create().SetUsername(name).SetEmail(name + "@example.com").SetPasswordHash("x").AddRoles(r).SaveX(ctx)
	return accessToken(t, u.ID)
}

func accessToken(t *testing.T, userID uuid.UUID) string {
	t.Helper()
	tokens, _, err := auth.GenerateTokenPair(userID)
	require.NoError(t, err)
	return tokens.AccessToken
}

// errorMessage is the message of an error response, or "" for any other body.
func errorMessage(body []byte) string {
	var e models.ErrorResponse
	_ = json.Unmarshal(body, &e)
	return e.Message
}
