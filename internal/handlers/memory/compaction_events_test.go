package memory

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"go.uber.org/zap"
)

// A malformed filter is refused rather than dropped: dropping it would list every checkpoint.
func TestListCompactionEventsHandler_RejectsInvalidFilters(t *testing.T) {
	h := &Handler{logger: zap.NewNop()}
	for _, param := range []string{"chat_id", "personality_id", "assistant_message_id"} {
		req := httptest.NewRequest(http.MethodGet, "/api/memory/compaction-events?"+param+"=nope", nil)
		req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, uuid.New()))
		rr := httptest.NewRecorder()
		h.ListCompactionEvents(rr, req)
		require.Equal(t, http.StatusBadRequest, rr.Code, param)
	}
}
