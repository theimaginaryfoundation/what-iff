package middleware

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"entgo.io/ent/dialect/sql/schema"
	"github.com/google/uuid"
	_ "github.com/mattn/go-sqlite3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/internal/auth"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// newUserDB is an in-memory database that holds only what sign-in reads.
func newUserDB(t *testing.T) *ent.Client {
	t.Helper()
	t.Setenv("JWT_SECRET", "test-access-secret-0123456789abcdef")
	t.Setenv("JWT_REFRESH_SECRET", "test-refresh-secret-0123456789abcdef")
	db, err := sql.Open("sqlite3", "file:"+uuid.NewString()+"?mode=memory&cache=shared&_fk=1")
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	client := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.SQLite, db)))
	t.Cleanup(func() { _ = client.Close() })
	// SQLite lacks some column types Postgres has; text stands in for them.
	asText := func(next schema.Creator) schema.Creator {
		return schema.CreateFunc(func(ctx context.Context, tables ...*schema.Table) error {
			for _, table := range tables {
				for _, c := range table.Columns {
					if c.SchemaType[dialect.Postgres] != "" && c.SchemaType[dialect.SQLite] == "" {
						c.SchemaType[dialect.SQLite] = "text"
					}
				}
			}
			return next.Create(ctx, tables...)
		})
	}
	require.NoError(t, client.Schema.Create(t.Context(), schema.WithHooks(asText)))
	return client
}

func newUser(client *ent.Client, name string) *ent.UserCreate {
	return client.User.Create().SetUsername(name).SetEmail(name + "@example.com").SetPasswordHash("x")
}

func bearer(t *testing.T, userID uuid.UUID) string {
	t.Helper()
	pair, _, err := auth.GenerateTokenPair(userID)
	require.NoError(t, err)
	return "Bearer " + pair.AccessToken
}

// serve sends a request through mw and returns the answer, with the context the handler behind it
// ran with, or nil when mw answered itself.
func serve(mw func(http.Handler) http.Handler, method, path, authorization string) (*httptest.ResponseRecorder, context.Context) {
	var reached context.Context
	next := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { reached = r.Context() })
	req := httptest.NewRequest(method, path, nil)
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	rec := httptest.NewRecorder()
	mw(next).ServeHTTP(rec, req)
	return rec, reached
}

func TestAuthMiddlewareRefusesBadCredentials(t *testing.T) {
	client := newUserDB(t)
	deleted := newUser(client, "deleted").SaveX(t.Context())
	client.User.DeleteOne(deleted).ExecX(t.Context())
	signedIn := newUser(client, "user").SaveX(t.Context())
	pair, _, err := auth.GenerateTokenPair(signedIn.ID)
	require.NoError(t, err)

	mws := map[string]func(http.Handler) http.Handler{
		"required": AuthMiddleware(client, nil, zap.NewNop()),
		"optional": OptionalAuthMiddleware(client, nil, zap.NewNop()),
	}
	for name, authorization := range map[string]string{
		"no credentials":                 "",
		"another scheme":                 "Basic dXNlcjpwYXNz",
		"no scheme":                      pair.AccessToken,
		"no token":                       "Bearer ",
		"not a token":                    "Bearer abc",
		"a refresh token":                "Bearer " + pair.RefreshToken,
		"a token for an account deleted": bearer(t, deleted.ID),
	} {
		for kind, mw := range mws {
			t.Run(name+"/"+kind, func(t *testing.T) {
				rec, reached := serve(mw, http.MethodGet, "/api/chat", authorization)
				if kind == "optional" && authorization == "" {
					require.NotNil(t, reached, "a visitor who is not signed in may continue")
					_, ok := GetUserIDFromContext(reached)
					assert.False(t, ok)
					return
				}
				assert.Equal(t, http.StatusUnauthorized, rec.Code)
				assert.Nil(t, reached, "the handler ran")
			})
		}
	}
}

// A database that cannot be read says nothing about the session: answered as 401, it would have the
// app and API clients drop a sign-in that is still good.
func TestAuthMiddlewareKeepsTheSessionWhenTheAccountCannotBeRead(t *testing.T) {
	client := newUserDB(t)
	u := newUser(client, "user").SaveX(t.Context())
	require.NoError(t, client.Close())

	for name, mw := range map[string]func(http.Handler) http.Handler{
		"required": AuthMiddleware(client, nil, zap.NewNop()),
		"optional": OptionalAuthMiddleware(client, nil, zap.NewNop()),
	} {
		t.Run(name, func(t *testing.T) {
			rec, reached := serve(mw, http.MethodGet, "/api/chat", bearer(t, u.ID))
			assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
			assert.Nil(t, reached, "the handler ran")
		})
	}
}

func TestAuthMiddlewarePutsTheUserInContext(t *testing.T) {
	client := newUserDB(t)
	admin := client.Role.Create().SetName("admin").SaveX(t.Context())
	u := newUser(client, "user").SetTimezone("Europe/Oslo").AddRoles(admin).SaveX(t.Context())

	for name, mw := range map[string]func(http.Handler) http.Handler{
		"required": AuthMiddleware(client, nil, zap.NewNop()),
		"optional": OptionalAuthMiddleware(client, nil, zap.NewNop()),
	} {
		t.Run(name, func(t *testing.T) {
			_, reached := serve(mw, http.MethodGet, "/api/chat", bearer(t, u.ID))
			require.NotNil(t, reached)
			id, ok := GetUserIDFromContext(reached)
			assert.True(t, ok)
			assert.Equal(t, u.ID, id)
			role, _ := GetUserRoleFromContext(reached)
			assert.Equal(t, "admin", role)
			tz, _ := GetClientTimezoneFromContext(reached)
			assert.Equal(t, "Europe/Oslo", tz)
		})
	}
}

func TestAuthMiddlewareLocksAnAccountScheduledForDeletion(t *testing.T) {
	client := newUserDB(t)
	u := newUser(client, "leaving").SetDeletionScheduledFor(time.Now().Add(time.Hour)).SaveX(t.Context())
	mw := AuthMiddleware(client, nil, zap.NewNop())

	rec, reached := serve(mw, http.MethodGet, "/api/chat", bearer(t, u.ID))
	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.Equal(t, models.ErrCodeAccountPendingDeletion, errorBody(t, rec).Code)
	assert.Nil(t, reached)

	_, reached = serve(mw, http.MethodPost, "/api/account/deletion/restore", bearer(t, u.ID))
	assert.NotNil(t, reached, "the owner can still restore the account")
}

// externalIdentity is an external provider that signs every request in as the same identity.
type externalIdentity struct {
	auth.ExternalIdentity
	found bool
}

func (e externalIdentity) Authenticate(*http.Request) (auth.ExternalIdentity, bool) {
	return e.ExternalIdentity, e.found
}

func useExternalProvider(t *testing.T, e externalIdentity) {
	t.Helper()
	previous := auth.ExternalAuthenticatorProvider
	t.Cleanup(func() { auth.ExternalAuthenticatorProvider = previous })
	auth.ExternalAuthenticatorProvider = func(*zap.Logger) auth.ExternalAuthenticator { return e }
}

func TestAuthMiddlewareWithAnExternalProvider(t *testing.T) {
	client := newUserDB(t)
	u := newUser(client, "user").SaveX(t.Context())
	store, err := datastore.NewDatastore(client, nil, zap.NewNop(), "12345678901234567890123456789012", nil)
	require.NoError(t, err)

	t.Run("a request it does not know falls back to the built-in token", func(t *testing.T) {
		useExternalProvider(t, externalIdentity{})
		_, reached := serve(AuthMiddleware(client, store, zap.NewNop()), http.MethodGet, "/api/chat", bearer(t, u.ID))
		require.NotNil(t, reached)
		rec, reached := serve(AuthMiddleware(client, store, zap.NewNop()), http.MethodGet, "/api/chat", "")
		assert.Equal(t, http.StatusUnauthorized, rec.Code)
		assert.Nil(t, reached)
	})
	for name, identity := range map[string]auth.ExternalIdentity{
		"an identity with no subject":      {Subject: "  ", Email: "user@example.com"},
		"an identity that matches no user": {Subject: "subject", Email: "user@example.com"},
	} {
		t.Run(name, func(t *testing.T) {
			useExternalProvider(t, externalIdentity{identity, true})
			for _, mw := range []func(http.Handler) http.Handler{
				AuthMiddleware(client, store, zap.NewNop()),
				OptionalAuthMiddleware(client, store, zap.NewNop()),
			} {
				// A built-in token on the same request must not stand in for the failed identity.
				rec, reached := serve(mw, http.MethodGet, "/api/chat", bearer(t, u.ID))
				assert.Equal(t, http.StatusInternalServerError, rec.Code)
				assert.Nil(t, reached)
			}
		})
	}
}

func TestRespondExternalSignInError(t *testing.T) {
	for _, c := range []struct {
		err    error
		status int
		code   string
	}{
		{&datastore.SignupRefusedError{Code: "a_code", Message: "a message"}, http.StatusForbidden, "a_code"},
		{datastore.ErrSignupRestricted, http.StatusForbidden, models.ErrCodeSignupRestricted},
		{datastore.ErrExternalEmailMissing, http.StatusBadRequest, "bad_request"},
		{datastore.ErrExternalUsernameInvalid, http.StatusBadRequest, "bad_request"},
		{datastore.ErrEmailExists, http.StatusConflict, "conflict"},
		{datastore.ErrUsernameExists, http.StatusConflict, "conflict"},
		{errors.New("connection to 10.0.0.1 refused"), http.StatusInternalServerError, "internal_error"},
	} {
		t.Run(c.err.Error(), func(t *testing.T) {
			rec := httptest.NewRecorder()
			respondExternalSignInError(rec, zap.NewNop(), fmt.Errorf("resolve user: %w", c.err))
			assert.Equal(t, c.status, rec.Code)
			body := errorBody(t, rec)
			assert.Equal(t, c.code, body.Code)
			assert.NotContains(t, body.Message, "resolve user", "the internal error text reached the client")
		})
	}
}

func TestPrimaryRoleName(t *testing.T) {
	for _, c := range []struct {
		roles []string
		want  string
	}{
		{nil, "user"},
		{[]string{"user"}, "user"},
		{[]string{"tester", "user"}, "tester"},
		{[]string{"user", "admin"}, "admin"},
		{[]string{"admin", "user"}, "admin"},
		{[]string{"user", "super_admin"}, "super_admin"},
	} {
		u := &ent.User{}
		for _, name := range c.roles {
			u.Edges.Roles = append(u.Edges.Roles, &ent.Role{Name: name})
		}
		assert.Equal(t, c.want, primaryRoleName(u), "%v", c.roles)
	}
}

func TestRequireRole(t *testing.T) {
	for _, c := range []struct {
		name    string
		ctx     context.Context
		allowed bool
	}{
		{"an allowed role", context.WithValue(t.Context(), UserRoleKey, "admin"), true},
		{"the other allowed role", context.WithValue(t.Context(), UserRoleKey, "super_admin"), true},
		{"another role", context.WithValue(t.Context(), UserRoleKey, "user"), false},
		{"a role that only starts the same", context.WithValue(t.Context(), UserRoleKey, "administrator"), false},
		{"an empty role", context.WithValue(t.Context(), UserRoleKey, ""), false},
		{"no signed-in user", t.Context(), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			reached := false
			next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true })
			rec := httptest.NewRecorder()
			RequireRole(zap.NewNop(), "admin", "super_admin")(next).
				ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil).WithContext(c.ctx))
			assert.Equal(t, c.allowed, reached)
			if !c.allowed {
				assert.Equal(t, http.StatusForbidden, rec.Code)
			}
		})
	}
}

func errorBody(t *testing.T, rec *httptest.ResponseRecorder) models.ErrorResponse {
	t.Helper()
	var body models.ErrorResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	return body
}
