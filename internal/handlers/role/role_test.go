package role

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/ent"
	entrole "github.com/theimaginaryfoundation/what-iff/ent/role"
)

// newRoleTestServer serves the role routes to an admin, over a database holding the given roles.
// It returns the roles' ids by name.
func newRoleTestServer(t *testing.T, names ...string) (func(method, path, body string) *httptest.ResponseRecorder, map[string]uuid.UUID, *ent.Client) {
	t.Helper()
	send, client := roleRoutes(t)
	ids := map[string]uuid.UUID{}
	for _, name := range names {
		ids[name] = client.Role.Create().SetName(name).SaveX(context.Background()).ID
	}
	return func(method, path, body string) *httptest.ResponseRecorder {
		return send("admin", method, path, body)
	}, ids, client
}

// The code finds the built-in roles by name, so they keep their names and cannot be deleted.
func TestBuiltinRolesCannotBeRenamedOrDeleted(t *testing.T) {
	do, ids, client := newRoleTestServer(t, "user", "admin", "super_admin")
	for name, id := range ids {
		path := "/roles/" + id.String()
		require.Equal(t, http.StatusConflict, do(http.MethodPut, path, `{"name":"renamed"}`).Code, name)
		require.Equal(t, http.StatusConflict, do(http.MethodDelete, path, "").Code, name)
		require.Equal(t, name, client.Role.GetX(context.Background(), id).Name)

		// Editing the description, with the name sent back unchanged, is fine.
		rr := do(http.MethodPut, path, `{"name":"`+name+`","description":"what it is for"}`)
		require.Equal(t, http.StatusOK, rr.Code, name)
		require.Contains(t, rr.Body.String(), "what it is for")
	}
}

func TestOtherRolesCannotTakeABuiltinName(t *testing.T) {
	do, ids, _ := newRoleTestServer(t, "user", "admin", "editor")
	for _, name := range []string{"super_admin", "Super_Admin", "ADMIN", " user "} {
		require.Equal(t, http.StatusConflict, do(http.MethodPut, "/roles/"+ids["editor"].String(), `{"name":"`+name+`"}`).Code, name)
	}
	for _, name := range []string{"User", "ADMIN", "Super_Admin", "admin "} {
		require.Equal(t, http.StatusConflict, do(http.MethodPost, "/roles", `{"name":"`+name+`"}`).Code, name)
	}
	// Startup does not create super_admin, so an install that wants it can add it once.
	require.Equal(t, http.StatusCreated, do(http.MethodPost, "/roles", `{"name":"super_admin"}`).Code)
	require.Equal(t, http.StatusConflict, do(http.MethodPost, "/roles", `{"name":"super_admin"}`).Code)
}

func TestCustomRolesCanBeManaged(t *testing.T) {
	do, _, client := newRoleTestServer(t, "user", "admin")
	require.Equal(t, http.StatusCreated, do(http.MethodPost, "/roles", `{"name":"editor"}`).Code)
	id := client.Role.Query().Where(entrole.Name("editor")).OnlyX(context.Background()).ID
	require.Equal(t, http.StatusOK, do(http.MethodPut, "/roles/"+id.String(), `{"name":"writer"}`).Code)
	require.Equal(t, http.StatusNoContent, do(http.MethodDelete, "/roles/"+id.String(), "").Code)
	require.Equal(t, http.StatusNotFound, do(http.MethodDelete, "/roles/"+id.String(), "").Code)
}
