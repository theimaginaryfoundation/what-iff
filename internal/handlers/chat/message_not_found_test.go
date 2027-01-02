package chat

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

type sendErrorAgent struct{ err error }

func (a sendErrorAgent) HandleUserMessage(context.Context, models.ChatMessage) (*models.ChatMessageResponse, error) {
	return nil, a.err
}

func (a sendErrorAgent) RegenerateTurn(context.Context, uuid.UUID, *models.TurnOptions) (*models.ChatMessageResponse, error) {
	return nil, a.err
}

func (a sendErrorAgent) RetryUserChatMessage(context.Context, uuid.UUID, uuid.UUID) (*models.ChatMessageResponse, error) {
	return nil, a.err
}

// A thread or message that is gone, or belongs to another account, is the caller's 404. Any other
// failure stays a 500.
func TestChatMessages_UnknownThreadOrMessageIs404(t *testing.T) {
	t.Parallel()

	serve := func(method, path, body string, loadErr, sendErr error) int {
		store := &retryStoreStub{fakeStore: fakeStore{
			listChatMessagesFn: func(context.Context, uuid.UUID, uuid.UUID, int, int, models.ChatMessageFilters) (*models.PaginatedResponse, error) {
				return nil, loadErr
			},
		}}
		h := &Handler{ds: store, logger: zap.NewNop(), messageAgent: sendErrorAgent{err: sendErr}}
		router := mux.NewRouter()
		h.RegisterRoutes(router)
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		rr := httptest.NewRecorder()
		router.ServeHTTP(rr, req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, uuid.New())))
		return rr.Code
	}
	thread := "/chat/" + uuid.NewString() + "/chat-message"
	missing := fmt.Errorf("load chat: %w", datastore.ErrChatNotFound)
	broken := errors.New("connection refused")

	require.Equal(t, http.StatusNotFound, serve(http.MethodGet, thread, "", datastore.ErrChatNotFound, nil))
	require.Equal(t, http.StatusInternalServerError, serve(http.MethodGet, thread, "", broken, nil))
	require.Equal(t, http.StatusNotFound, serve(http.MethodPost, thread, `{"message":"hi"}`, nil, missing))
	require.Equal(t, http.StatusInternalServerError, serve(http.MethodPost, thread, `{"message":"hi"}`, nil, broken))
	require.Equal(t, http.StatusNotFound, serve(http.MethodGet, "/chat/chat-message/"+uuid.NewString(), "", nil, nil))
}
