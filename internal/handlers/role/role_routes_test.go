package role

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/google/uuid"
	"github.com/gorilla/mux"
	_ "github.com/mattn/go-sqlite3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

type sendAs func(role, method, path, body string) *httptest.ResponseRecorder

// roleRoutes serves the role routes over an empty in-memory database, whose client it returns too.
// The function it returns sends a request as a user holding role, or as nobody when role is "".
func roleRoutes(t *testing.T) (sendAs, *ent.Client) {
	t.Helper()
	db, err := sql.Open("sqlite3", "file:"+uuid.NewString()+"?mode=memory&cache=shared&_fk=1")
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	client := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.SQLite, db)))
	t.Cleanup(func() { _ = client.Close() })
	for _, table := range []string{
		`CREATE TABLE roles (id uuid PRIMARY KEY, created_at datetime NOT NULL, updated_at datetime NOT NULL, name text NOT NULL UNIQUE, description text)`,
		`CREATE TABLE user_roles (user_id uuid NOT NULL, role_id uuid NOT NULL, PRIMARY KEY (user_id, role_id))`,
	} {
		_, err := db.Exec(table)
		require.NoError(t, err)
	}
	ds, err := datastore.NewDatastore(client, db, zap.NewNop(), "12345678901234567890123456789012", nil)
	require.NoError(t, err)
	router := mux.NewRouter()
	NewHandler(ds, zap.NewNop()).RegisterRoutes(router)

	return func(role, method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if role != "" {
			req = req.WithContext(context.WithValue(req.Context(), middleware.UserRoleKey, role))
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}, client
}

func createRole(t *testing.T, do sendAs, name string) models.Role {
	t.Helper()
	rec := do("admin", http.MethodPost, "/roles", `{"name":"`+name+`","description":"about `+name+`"}`)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var created models.Role
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &created))
	return created
}

func TestRoleCreateReadUpdateDelete(t *testing.T) {
	do, _ := roleRoutes(t)
	created := createRole(t, do, "tester")
	createRole(t, do, "writer")
	path := "/roles/" + created.ID.String()

	var got models.Role
	rec := do("super_admin", http.MethodGet, path, "")
	require.Equal(t, http.StatusOK, rec.Code)
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	assert.Equal(t, "tester", got.Name)
	require.NotNil(t, got.Description)
	assert.Equal(t, "about tester", *got.Description)

	names := func(query string) []string {
		rec := do("admin", http.MethodGet, "/roles"+query, "")
		require.Equal(t, http.StatusOK, rec.Code)
		var page struct{ Results []models.Role }
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &page))
		var out []string
		for _, r := range page.Results {
			out = append(out, r.Name)
		}
		return out
	}
	assert.ElementsMatch(t, []string{"tester", "writer"}, names(""))
	assert.Equal(t, []string{"writer"}, names("?search=writ"))
	assert.Len(t, names("?limit=1"), 1)

	rec = do("admin", http.MethodPut, path, `{"description":"new"}`)
	require.Equal(t, http.StatusOK, rec.Code)
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	assert.Equal(t, "tester", got.Name, "a field left out keeps its value")
	assert.Equal(t, "new", *got.Description)

	assert.Equal(t, http.StatusNoContent, do("admin", http.MethodDelete, path, "").Code)
	assert.Equal(t, http.StatusNotFound, do("admin", http.MethodGet, path, "").Code)
	assert.Equal(t, []string{"writer"}, names(""))
}

func TestRoleRequestsRefused(t *testing.T) {
	do, _ := roleRoutes(t)
	createRole(t, do, "writer")
	tester := "/roles/" + createRole(t, do, "tester").ID.String()
	unknown := "/roles/" + uuid.NewString()

	for _, c := range []struct {
		name, method, path, body string
		status                   int
	}{
		{"create a name in use", http.MethodPost, "/roles", `{"name":"writer"}`, http.StatusConflict},
		{"create without a name", http.MethodPost, "/roles", `{}`, http.StatusBadRequest},
		{"create with a broken body", http.MethodPost, "/roles", `{`, http.StatusBadRequest},
		{"rename to a name in use", http.MethodPut, tester, `{"name":"writer"}`, http.StatusConflict},
		{"rename to nothing", http.MethodPut, tester, `{"name":""}`, http.StatusBadRequest},
		{"update nothing", http.MethodPut, tester, `{}`, http.StatusBadRequest},
		{"update with a broken body", http.MethodPut, tester, `{`, http.StatusBadRequest},
		{"read an unknown role", http.MethodGet, unknown, "", http.StatusNotFound},
		{"update an unknown role", http.MethodPut, unknown, `{"name":"new"}`, http.StatusNotFound},
		{"delete an unknown role", http.MethodDelete, unknown, "", http.StatusNotFound},
		{"read a role by name", http.MethodGet, "/roles/tester", "", http.StatusBadRequest},
		{"update a role by name", http.MethodPut, "/roles/tester", `{"name":"new"}`, http.StatusBadRequest},
		{"delete a role by name", http.MethodDelete, "/roles/tester", "", http.StatusBadRequest},
	} {
		t.Run(c.name, func(t *testing.T) {
			rec := do("admin", c.method, c.path, c.body)
			assert.Equal(t, c.status, rec.Code, rec.Body.String())
		})
	}
	for _, role := range []string{"", "user"} {
		assert.Equal(t, http.StatusForbidden, do(role, http.MethodDelete, tester, "").Code, "role %q", role)
	}
	assert.Equal(t, http.StatusOK, do("admin", http.MethodGet, tester, "").Code)
}
