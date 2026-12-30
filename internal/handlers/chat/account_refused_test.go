package chat

import (
	"context"
	"encoding/json"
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

type refusingAgent struct {
	retryAgentStub
	fakeWelcomeAgent
}

func (r *refusingAgent) HandleUserMessage(context.Context, models.ChatMessage) (*models.ChatMessageResponse, error) {
	return nil, r.retryAgentStub.err
}

// A turn the agent refuses for its account is answered with the refusal, not a 500.
func TestTurns_AccountRefused(t *testing.T) {
	chatID := uuid.New()
	for _, c := range []struct {
		err    error
		status int
		code   string
	}{
		{&datastore.AccountRefusedError{Code: "account_paused", Message: "This account is paused."}, http.StatusForbidden, "account_paused"},
		{fmt.Errorf("%w: db down", datastore.ErrAccountCheckFailed), http.StatusServiceUnavailable, models.ErrCodeServiceUnavailable},
	} {
		a := &refusingAgent{retryAgentStub: retryAgentStub{err: c.err}, fakeWelcomeAgent: fakeWelcomeAgent{err: c.err}}
		h := &Handler{
			ds: &fakeStore{
				getChatFn: func(_ context.Context, uid, id uuid.UUID) (*models.Chat, error) {
					return &models.Chat{ID: id, UserID: uid}, nil
				},
				isFirstChatFn:      func(context.Context, uuid.UUID, uuid.UUID) (bool, error) { return true, nil },
				countAllMessagesFn: func(context.Context, uuid.UUID, int) (int, error) { return 0, nil },
				getModelByNameFn: func(context.Context, string) (*models.Model, error) {
					return &models.Model{ID: uuid.New()}, nil
				},
			},
			logger: zap.NewNop(), messageAgent: a, welcomeAgent: a,
		}
		router := mux.NewRouter()
		h.RegisterRoutes(router)
		base := "/chat/" + chatID.String()
		for _, path := range []string{base + "/chat-message", base + "/chat-message/" + uuid.NewString() + "/retry", base + "/welcome-message"} {
			req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"message":"hi","origin":"User"}`))
			req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, uuid.New()))
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			require.Equal(t, c.status, w.Code, path)
			var body models.ErrorResponse
			require.NoError(t, json.NewDecoder(w.Body).Decode(&body), path)
			require.Equal(t, c.code, body.Code, path)
		}
	}
}
