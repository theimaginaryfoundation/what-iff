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
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// A user-mode message moderation refuses is answered as in the app.
func TestSendChatMessage_UserModeModerationRefusals(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		err    error
		status int
		code   string
	}{
		"blocked":           {&models.ContentBlockedError{Stage: models.ModerationStageInput}, http.StatusUnavailableForLegalReasons, models.ErrCodeContentBlocked},
		"account held back": {&models.ContentBlockedError{Stage: models.ModerationStageInput, Suspended: true}, http.StatusUnavailableForLegalReasons, models.ErrCodeContentBlocked},
		"check unavailable": {fmt.Errorf("%w: down", models.ErrModerationUnavailable), http.StatusServiceUnavailable, models.ErrCodeModerationUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			agent := &mockAgent{handleUserMessageFn: func(context.Context, models.ChatMessage) (*models.ChatMessageResponse, error) {
				return nil, tc.err
			}}
			req := newWebhookRequest(t, map[string]any{"mode": "user", "message": "hello"}, uuid.New())
			req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, uuid.New()))
			rec := httptest.NewRecorder()
			NewHandler(&mockProvider{}, agent, zap.NewNop()).SendChatMessage(rec, req)

			require.Equal(t, tc.status, rec.Code)
			var body models.ErrorResponse
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
			require.Equal(t, tc.code, body.Code)
		})
	}
}
