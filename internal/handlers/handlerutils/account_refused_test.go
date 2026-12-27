package handlerutils

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

func TestRespondIfAccountRefused(t *testing.T) {
	rec := httptest.NewRecorder()
	refusal := &datastore.AccountRefusedError{Code: "account_paused", Message: "This account is paused."}
	require.True(t, RespondIfAccountRefused(rec, zap.NewNop(), fmt.Errorf("start turn: %w", refusal)))
	require.Equal(t, http.StatusForbidden, rec.Code)
	body := decodeErrorBody(t, rec)
	require.Equal(t, "account_paused", body.Code)
	require.Equal(t, "This account is paused.", body.Message)

	rec = httptest.NewRecorder()
	require.True(t, RespondIfAccountRefused(rec, zap.NewNop(), fmt.Errorf("%w: db down", datastore.ErrAccountCheckFailed)))
	require.Equal(t, http.StatusServiceUnavailable, rec.Code)
	require.Equal(t, models.ErrCodeServiceUnavailable, decodeErrorBody(t, rec).Code)
	require.NotContains(t, rec.Body.String(), "db down", "the cause is logged, not sent")

	rec = httptest.NewRecorder()
	require.False(t, RespondIfAccountRefused(rec, zap.NewNop(), errors.New("boom")))
	require.False(t, RespondIfAccountRefused(rec, zap.NewNop(), nil))
	require.Equal(t, http.StatusOK, rec.Code, "nothing written")
}
