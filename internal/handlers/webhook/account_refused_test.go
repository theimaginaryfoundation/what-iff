package webhook

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// A turn the agent refuses for its account is answered with the refusal, not a 500.
func TestSendChatMessage_AccountRefused(t *testing.T) {
	for _, c := range []struct {
		err    error
		status int
		code   string
	}{
		{&datastore.AccountRefusedError{Code: "account_paused", Message: "This account is paused."}, http.StatusForbidden, "account_paused"},
		{fmt.Errorf("%w: db down", datastore.ErrAccountCheckFailed), http.StatusServiceUnavailable, models.ErrCodeServiceUnavailable},
	} {
		a := &mockAgent{}
		a.handleUserMessageFn = func(context.Context, models.ChatMessage) (*models.ChatMessageResponse, error) { return nil, c.err }
		a.handleBackgroundAsyncFn = func(context.Context, uuid.UUID, string, *uuid.UUID, *uuid.UUID) (*models.ChatMessageResponse, error) {
			return nil, c.err
		}
		for _, mode := range []string{"user", "background"} {
			req := newWebhookRequest(t, map[string]any{"mode": mode, "message": "hi"}, uuid.New())
			req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, uuid.New()))
			rec := httptest.NewRecorder()
			NewHandler(&mockProvider{}, a, zap.NewNop()).SendChatMessage(rec, req)
			require.Equal(t, c.status, rec.Code, mode)
			var body models.ErrorResponse
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
			require.Equal(t, c.code, body.Code, mode)
		}
	}
}
