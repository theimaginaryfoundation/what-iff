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
)

func TestRespondIfMessageLinkMissing(t *testing.T) {
	for _, err := range []error{datastore.ErrFileAttachmentNotFound, datastore.ErrInvalidRequestBody} {
		w := httptest.NewRecorder()
		require.True(t, RespondIfMessageLinkMissing(w, zap.NewNop(), fmt.Errorf("failed to create chat message: %w", err)))
		require.Equal(t, http.StatusBadRequest, w.Code)
	}
	w := httptest.NewRecorder()
	require.False(t, RespondIfMessageLinkMissing(w, zap.NewNop(), errors.New("other")))
	require.Empty(t, w.Body.String())
}
