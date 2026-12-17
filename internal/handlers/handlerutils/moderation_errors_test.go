package handlerutils

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

func TestRespondIfModerationRefused_Blocked(t *testing.T) {
	rec := httptest.NewRecorder()
	err := fmt.Errorf("start turn: %w", &models.ContentBlockedError{
		Stage: models.ModerationStageInput, Categories: []string{"sexual/minors"}, Strikes: 1, StrikeLimit: 3,
	})

	require.True(t, RespondIfModerationRefused(rec, zap.NewNop(), err))
	require.Equal(t, http.StatusUnavailableForLegalReasons, rec.Code)
	var body struct {
		Code    string                       `json:"code"`
		Details models.ContentBlockedDetails `json:"details"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Equal(t, models.ErrCodeContentBlocked, body.Code)
	require.Equal(t, models.ContentBlockedDetails{
		Stage: models.ModerationStageInput, Categories: []string{"sexual/minors"}, Strikes: 1, StrikeLimit: 3,
	}, body.Details)
}

func TestRespondIfModerationRefused_Unavailable(t *testing.T) {
	rec := httptest.NewRecorder()
	require.True(t, RespondIfModerationRefused(rec, zap.NewNop(), fmt.Errorf("%w: timeout", models.ErrModerationUnavailable)))
	require.Equal(t, http.StatusServiceUnavailable, rec.Code)
	body := decodeErrorBody(t, rec)
	require.Equal(t, models.ErrCodeModerationUnavailable, body.Code)
	require.NotContains(t, rec.Body.String(), "timeout", "the cause is logged, not sent")
}

func TestRespondIfModerationRefused_OtherErrors(t *testing.T) {
	rec := httptest.NewRecorder()
	require.False(t, RespondIfModerationRefused(rec, zap.NewNop(), errors.New("boom")))
	require.False(t, RespondIfModerationRefused(rec, zap.NewNop(), nil))
	require.Equal(t, http.StatusOK, rec.Code, "nothing written")
}
