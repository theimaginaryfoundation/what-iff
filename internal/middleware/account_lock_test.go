package middleware

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

func TestLockedAccountIsRefusedExceptForTheRestoreRoutes(t *testing.T) {
	when := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	locked := &ent.User{DeletionScheduledFor: &when}
	cases := []struct {
		method, path string
		allowed      bool
	}{
		{http.MethodGet, "/api/account/deletion", true},
		{http.MethodPost, "/api/account/deletion/restore", true},
		{http.MethodPost, "/api/account/deletion/code", true},
		{http.MethodGet, "/api/user/profile", true},
		{http.MethodPut, "/api/user/profile", false},
		{http.MethodGet, "/api/chat", false},
		{http.MethodPost, "/api/v1/tenants", false},
		{http.MethodGet, "/api/account/deletionx", false},
		// The owner can still take their data out.
		{http.MethodPost, "/api/account/export", true},
		{http.MethodGet, "/api/account/export/0b9f3c1e-0000-0000-0000-000000000000", true},
		{http.MethodPost, "/api/account/import", false},
		{http.MethodGet, "/api/account/activity", false},
	}
	for _, c := range cases {
		rec := httptest.NewRecorder()
		refused := refuseLockedAccount(rec, httptest.NewRequest(c.method, c.path, nil), locked, zap.NewNop())
		require.Equal(t, !c.allowed, refused, "%s %s", c.method, c.path)
		if refused {
			require.Equal(t, http.StatusForbidden, rec.Code)
			var body models.ErrorResponse
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
			require.Equal(t, models.ErrCodeAccountPendingDeletion, body.Code)
			require.Equal(t, map[string]any{"scheduled_for": "2026-12-15T10:00:00Z"}, body.Details)
		}
	}

	rec := httptest.NewRecorder()
	require.False(t, refuseLockedAccount(rec, httptest.NewRequest(http.MethodGet, "/api/chat", nil), &ent.User{}, zap.NewNop()),
		"an account that is not scheduled for deletion is never refused")
}
