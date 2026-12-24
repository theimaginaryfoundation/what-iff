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
	_ "unsafe" // for go:linkname

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"entgo.io/ent/dialect/sql/schema"
	"github.com/google/uuid"
	_ "github.com/mattn/go-sqlite3"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/internal/auth"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// The datastore's hooks, which a build sets from inside that package.
//
//go:linkname checkAccountAccess github.com/theimaginaryfoundation/what-iff/internal/datastore.checkAccountAccess
var checkAccountAccess func(ctx context.Context, d *datastore.Datastore, userID uuid.UUID) error

//go:linkname getOrCreateExternalUser github.com/theimaginaryfoundation/what-iff/internal/datastore.getOrCreateExternalUser
var getOrCreateExternalUser func(ctx context.Context, d *datastore.Datastore, sub, username, email, firstName, lastName string) (*ent.User, error)

type headerAuthenticator struct{}

func (headerAuthenticator) Authenticate(r *http.Request) (auth.ExternalIdentity, bool) {
	sub := r.Header.Get("X-Test-Subject")
	return auth.ExternalIdentity{Subject: sub}, sub != ""
}

func newAccountAccessStore(t *testing.T) (*ent.Client, *datastore.Datastore) {
	t.Helper()
	db, err := sql.Open("sqlite3", "file:"+uuid.NewString()+"?mode=memory&cache=shared&_fk=1")
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	client := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.SQLite, db)))
	t.Cleanup(func() { _ = client.Close() })
	// pgvector columns have no SQLite spelling; store them as text.
	require.NoError(t, client.Schema.Create(context.Background(), schema.WithHooks(func(next schema.Creator) schema.Creator {
		return schema.CreateFunc(func(ctx context.Context, tables ...*schema.Table) error {
			for _, tbl := range tables {
				for _, c := range tbl.Columns {
					if c.SchemaType[dialect.Postgres] != "" && c.SchemaType[dialect.SQLite] == "" {
						c.SchemaType[dialect.SQLite] = "text"
					}
				}
			}
			return next.Create(ctx, tables...)
		})
	})))
	ds, err := datastore.NewDatastore(client, db, zap.NewNop(), "12345678901234567890123456789012", nil)
	require.NoError(t, err)
	return client, ds
}

// Every way to sign in (a bearer token, an external identity, optional sign-in) asks the build
// about the account, on every route.
func TestAuthMiddleware_AccountAccess(t *testing.T) {
	t.Setenv("JWT_SECRET", "test-secret-test-secret-test-secret!")
	t.Setenv("JWT_REFRESH_SECRET", "test-refresh-test-refresh-test-refresh!")
	client, ds := newAccountAccessStore(t)
	u := client.User.Create().SetUsername("ana").SetEmail("ana@example.com").SetPasswordHash("x").SaveX(context.Background())
	tokens, _, err := auth.GenerateTokenPair(u.ID)
	require.NoError(t, err)

	prevExternal, prevAccess, prevProvider := getOrCreateExternalUser, checkAccountAccess, auth.ExternalAuthenticatorProvider
	t.Cleanup(func() {
		getOrCreateExternalUser, checkAccountAccess, auth.ExternalAuthenticatorProvider = prevExternal, prevAccess, prevProvider
	})
	getOrCreateExternalUser = func(ctx context.Context, _ *datastore.Datastore, _, _, _, _, _ string) (*ent.User, error) {
		return client.User.Get(ctx, u.ID)
	}
	auth.ExternalAuthenticatorProvider = func(*zap.Logger) auth.ExternalAuthenticator { return headerAuthenticator{} }

	reached := false
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, _ := GetUserIDFromContext(r.Context())
		reached = id == u.ID
	})
	required, optional := AuthMiddleware(client, ds, zap.NewNop())(next), OptionalAuthMiddleware(client, ds, zap.NewNop())(next)
	bearer := http.Header{"Authorization": {"Bearer " + tokens.AccessToken}}
	external := http.Header{"X-Test-Subject": {"sub-1"}}
	send := func(h http.Handler, header http.Header, path string) *httptest.ResponseRecorder {
		reached = false
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.Header = header.Clone()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		return rec
	}

	refusal := &datastore.AccountRefusedError{Code: "account_paused", Message: "This account is paused."}
	for _, c := range []struct {
		name   string
		hook   func(context.Context, *datastore.Datastore, uuid.UUID) error
		status int
		code   string
	}{
		{"no hook", nil, http.StatusOK, ""},
		{"allowed", func(context.Context, *datastore.Datastore, uuid.UUID) error { return nil }, http.StatusOK, ""},
		{"refused", func(context.Context, *datastore.Datastore, uuid.UUID) error { return refusal }, http.StatusForbidden, "account_paused"},
		{"check failed", func(context.Context, *datastore.Datastore, uuid.UUID) error { return errors.New("db down") },
			http.StatusServiceUnavailable, models.ErrCodeServiceUnavailable},
	} {
		t.Run(c.name, func(t *testing.T) {
			checkAccountAccess = c.hook
			for how, req := range map[string]struct {
				h      http.Handler
				header http.Header
			}{
				"bearer": {required, bearer}, "external": {required, external},
				"optional bearer": {optional, bearer}, "optional external": {optional, external},
			} {
				// The routes a deletion lock leaves open are not open to a refused account.
				for _, path := range []string{"/api/chat", "/api/account/deletion", "/api/user/profile"} {
					rec := send(req.h, req.header, path)
					require.Equal(t, c.status, rec.Code, "%s %s", how, path)
					require.Equal(t, c.status == http.StatusOK, reached, "%s %s", how, path)
					if c.code != "" {
						var body models.ErrorResponse
						require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
						require.Equal(t, c.code, body.Code)
						require.NotContains(t, rec.Body.String(), "db down")
					}
				}
			}
		})
	}

	// An account that is both refused and scheduled for deletion gets one answer everywhere.
	client.User.UpdateOneID(u.ID).SetDeletionScheduledFor(time.Now().Add(time.Hour)).ExecX(context.Background())
	checkAccountAccess = func(context.Context, *datastore.Datastore, uuid.UUID) error { return refusal }
	require.Contains(t, send(required, bearer, "/api/chat").Body.String(), "account_paused")
	require.Contains(t, send(required, bearer, "/api/account/deletion").Body.String(), "account_paused")
	checkAccountAccess = nil
	require.Contains(t, send(required, bearer, "/api/chat").Body.String(), models.ErrCodeAccountPendingDeletion)
	require.Equal(t, http.StatusOK, send(required, bearer, "/api/account/deletion").Code)
}

func TestWebhookAuthMiddleware_AccountAccess(t *testing.T) {
	for _, c := range []struct {
		err    error
		status int
		code   string
	}{
		{&datastore.AccountRefusedError{Code: "account_paused", Message: "This account is paused."}, http.StatusForbidden, "account_paused"},
		{fmt.Errorf("%w: db down", datastore.ErrAccountCheckFailed), http.StatusServiceUnavailable, models.ErrCodeServiceUnavailable},
	} {
		store := &mockWebhookAuthStore{authenticateFn: func(context.Context, string) (*models.WebhookAuthPrincipal, error) { return nil, c.err }}
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.Header.Set("Authorization", "Bearer wht_x")
		rec := httptest.NewRecorder()
		WebhookAuthMiddleware(store, zap.NewNop())(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			t.Error("a refused token reached the route")
		})).ServeHTTP(rec, r)
		require.Equal(t, c.status, rec.Code)
		var body models.ErrorResponse
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		require.Equal(t, c.code, body.Code)
	}
}
