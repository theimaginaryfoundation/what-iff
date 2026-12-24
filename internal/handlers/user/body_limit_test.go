package user

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// The routes anyone can call read only a small body: one over the limit is answered 413 and never
// reaches the store (whose sign-in methods panic in these tests).
func TestPublicAccountRoutes_RefuseAnOversizedBody(t *testing.T) {
	store := &mockUserStore{}
	h := NewHandler(store, zap.NewNop(), "dev")
	long := strings.Repeat("a", maxAccountBodyBytes)
	for name, tc := range map[string]struct {
		serve http.HandlerFunc
		body  string
	}{
		"register": {h.Register, `{"username":"u","email":"u@example.com","password":"` + long + `"}`},
		"login":    {h.Login, `{"username":"u","password":"` + long + `"}`},
		"refresh":  {h.RefreshToken, `{"refresh_token":"` + long + `"}`},
	} {
		t.Run(name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			tc.serve(rec, httptest.NewRequest(http.MethodPost, "/api/user/"+name, strings.NewReader(tc.body)))
			require.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)
			var got models.ErrorResponse
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
			require.Equal(t, models.ErrCodePayloadTooLarge, got.Code)
		})
	}
	require.False(t, store.createUserCalled)
}
