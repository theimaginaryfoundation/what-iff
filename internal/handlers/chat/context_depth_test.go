package chat

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

func TestPatchChat_ContextDepth(t *testing.T) {
	t.Parallel()
	extended := models.ContextDepthExtended
	cases := map[string]struct {
		body       string
		wantStatus int
		wantSet    bool
		want       *models.ContextDepth
	}{
		"sets on its own": {body: `{"context_depth":"extended"}`, wantStatus: http.StatusOK, wantSet: true, want: &extended},
		"empty clears":    {body: `{"context_depth":""}`, wantStatus: http.StatusOK, wantSet: true},
		"omitted keeps":   {body: `{"name":"Renamed"}`, wantStatus: http.StatusOK},
		"unknown value":   {body: `{"context_depth":"deep"}`, wantStatus: http.StatusBadRequest},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			userID, chatID := uuid.New(), uuid.New()
			existing := &models.Chat{ID: chatID, UserID: userID, Name: "Original", ContextDepth: &extended}
			var got *models.Chat
			store := &fakeStore{
				getChatFn: func(ctx context.Context, uid, id uuid.UUID) (*models.Chat, error) { return existing, nil },
				updateChatFn: func(ctx context.Context, uid uuid.UUID, chat models.Chat) (*models.Chat, error) {
					got = &chat
					return &chat, nil
				},
			}
			h := NewHandler(store, zap.NewNop(), nil, HandlerConfig{})
			router := mux.NewRouter()
			h.RegisterRoutes(router)

			req := httptest.NewRequest(http.MethodPatch, "/chat/"+chatID.String(), strings.NewReader(tc.body))
			req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, userID))
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)

			if w.Code != tc.wantStatus {
				t.Fatalf("status %d, want %d: %s", w.Code, tc.wantStatus, w.Body.String())
			}
			if tc.wantStatus != http.StatusOK {
				return
			}
			if got == nil {
				t.Fatal("UpdateChat not called")
			}
			if got.SetContextDepth != tc.wantSet {
				t.Fatalf("SetContextDepth = %v, want %v", got.SetContextDepth, tc.wantSet)
			}
			if tc.wantSet && !equalPtr(got.ContextDepth, tc.want) {
				t.Fatalf("ContextDepth = %v, want %v", got.ContextDepth, tc.want)
			}
		})
	}
}
