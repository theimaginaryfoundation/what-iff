package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// Every action that asks for the current password counts wrong ones together, so none of them is a
// way around the limit of another. Signing in is a separate matter and stays possible.
func TestWrongCurrentPasswordsAreLimitedAcrossActions(t *testing.T) {
	s, client := newTestServer(t)
	client.Role.Create().SetName("user").SaveX(t.Context()) // what a new account gets
	register := func(name string) string {
		rec := call(t, s, "", http.MethodPost, "/user/register",
			fmt.Sprintf(`{"username":%q,"email":"%s@example.com","password":"the-password"}`, name, name))
		require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
		var answer models.LoginResponse
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &answer))
		return answer.AccessToken
	}
	actions := []struct {
		method, path, body string // body takes the current password
		refused            int
	}{
		{http.MethodPut, "/user/password", `{"new_password":"another-password","current_password":%q}`, http.StatusUnauthorized},
		{http.MethodPut, "/user/profile", `{"email":"new@example.com","current_password":%q}`, http.StatusForbidden},
		{http.MethodPut, "/provider-keys/openai", `{"key":"sk-test-abcd1234","current_password":%q}`, http.StatusForbidden},
		{http.MethodPost, "/provider-connections", `{"preset":"openai","key":"sk-test-abcd1234","current_password":%q}`, http.StatusForbidden},
	}
	ada, bob := register("ada"), register("bob")

	for i := range 10 {
		a := actions[i%len(actions)]
		rec := call(t, s, ada, a.method, a.path, fmt.Sprintf(a.body, "wrong"))
		require.Equal(t, a.refused, rec.Code, "%s %s: %s", a.method, a.path, rec.Body.String())
	}
	for _, a := range actions {
		rec := call(t, s, ada, a.method, a.path, fmt.Sprintf(a.body, "the-password"))
		assert.Equal(t, http.StatusTooManyRequests, rec.Code, "%s %s: %s", a.method, a.path, rec.Body.String())
		assert.NotEmpty(t, rec.Header().Get("Retry-After"), "%s %s", a.method, a.path)
	}

	rec := call(t, s, "", http.MethodPost, "/user/login", `{"username":"ada","password":"the-password"}`)
	require.Equal(t, http.StatusOK, rec.Code, "the owner can still sign in")
	rec = call(t, s, bob, actions[0].method, actions[0].path, fmt.Sprintf(actions[0].body, "the-password"))
	require.Equal(t, http.StatusOK, rec.Code, "other accounts are not affected: %s", rec.Body.String())
}
