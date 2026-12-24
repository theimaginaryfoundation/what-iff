package chat

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

func TestGetChatMessages_LimitsThePageSize(t *testing.T) {
	var got int
	store := &fakeStore{listChatMessagesFn: func(_ context.Context, _, _ uuid.UUID, _, pageSize int, _ models.ChatMessageFilters) (*models.PaginatedResponse, error) {
		got = pageSize
		return &models.PaginatedResponse{Results: []any{}}, nil
	}}
	h := NewHandler(store, zap.NewNop(), nil, HandlerConfig{})
	for limit, want := range map[string]int{"100000000": maxMessagePageSize, "250": 250, "": 10} {
		req := httptest.NewRequest(http.MethodGet, "/?limit="+limit, nil)
		req = req.WithContext(middleware.ContextWithUser(req.Context(), uuid.New(), ""))
		rec := httptest.NewRecorder()
		h.GetChatMessages(rec, mux.SetURLVars(req, map[string]string{"chatId": uuid.NewString()}))
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		require.Equal(t, want, got, limit)
	}
}
