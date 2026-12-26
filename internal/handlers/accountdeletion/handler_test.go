package accountdeletion

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gorilla/mux"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	core "github.com/theimaginaryfoundation/what-iff/internal/accountdeletion"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// The settings page chooses what to show from the status and code.
func TestFlowErrorAnswers(t *testing.T) {
	for _, c := range []struct {
		name       string
		err        error
		status     int
		code       string
		message    string
		retryAfter string
	}{
		{"not self-service", &core.NotSelfServiceError{Reason: "Ask your administrator"},
			http.StatusForbidden, models.ErrCodeAccountDeletionNotSelfService, "Ask your administrator", ""},
		{"code sent too recently", &core.ResendTooSoonError{RetryAfter: 41 * time.Second},
			http.StatusTooManyRequests, "", "A code was just sent. You can ask for another in 41 seconds", "41"},
		{"wrong code", core.ErrCodeInvalid,
			http.StatusBadRequest, models.ErrCodeAccountDeletionCodeInvalid, "That code is wrong or has expired. Ask for a new one", ""},
		{"already scheduled", core.ErrAlreadyScheduled,
			http.StatusConflict, "", "This account is already scheduled for deletion", ""},
		{"nothing to restore", core.ErrNothingToRestore,
			http.StatusConflict, "", "This account is not scheduled for deletion", ""},
		{"too late to restore", core.ErrTooLateToRestore,
			http.StatusGone, "", "This account's deletion has already started and can no longer be undone", ""},
		{"anything else", errors.New("connection to 10.0.0.1 refused"),
			http.StatusInternalServerError, "", "the fallback", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			NewHandler(nil, zap.NewNop()).respondFlowError(rec, fmt.Errorf("confirm: %w", c.err), "the fallback")

			assert.Equal(t, c.status, rec.Code)
			assert.Equal(t, c.retryAfter, rec.Header().Get("Retry-After"))
			var body models.ErrorResponse
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
			assert.Equal(t, c.message, body.Message)
			if c.code != "" {
				assert.Equal(t, c.code, body.Code)
			}
		})
	}
}

func TestRoutesNeedASignedInUser(t *testing.T) {
	router := mux.NewRouter()
	NewHandler(nil, zap.NewNop()).RegisterRoutes(router) // no service: reaching it would panic

	checked := 0
	require.NoError(t, router.Walk(func(r *mux.Route, _ *mux.Router, _ []*mux.Route) error {
		path, err := r.GetPathTemplate()
		require.NoError(t, err)
		methods, err := r.GetMethods()
		require.NoError(t, err)
		for _, method := range methods {
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
			assert.Equal(t, http.StatusUnauthorized, rec.Code, "%s %s", method, path)
			checked++
		}
		return nil
	}))
	assert.Equal(t, 4, checked)
}
