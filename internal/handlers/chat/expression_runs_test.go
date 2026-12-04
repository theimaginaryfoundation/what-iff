package chat

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/apicontext"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// expressionRunStore answers ListChatExpressionCandidateJobs for one account's one chat.
type expressionRunStore struct {
	fakeStore
	owner, chat uuid.UUID
	jobs        []*models.Job
	err         error
	limit       int
}

func (s *expressionRunStore) ListChatExpressionCandidateJobs(_ context.Context, userID, chatID uuid.UUID, limit int) ([]*models.Job, error) {
	s.limit = limit
	if s.err != nil {
		return nil, s.err
	}
	if userID != s.owner || chatID != s.chat {
		return nil, nil
	}
	return s.jobs, nil
}

func serveExpressionRuns(t *testing.T, store *expressionRunStore, path string, user uuid.UUID) *httptest.ResponseRecorder {
	t.Helper()
	h := &Handler{ds: store, logger: zap.NewNop()}
	router := mux.NewRouter()
	router.HandleFunc("/chat/{chatId}/expression-runs", h.ListExpressionRuns).Methods("GET")
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if user != uuid.Nil {
		req = req.WithContext(apicontext.WithUserID(req.Context(), user))
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestListExpressionRuns(t *testing.T) {
	t.Parallel()
	owner, chatID, pid, img := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	done := &models.Job{
		ID: uuid.New(), Reference: pid.String(), Status: models.JobStatusComplete, CreatedAt: time.Now(),
		Progress: `{"mode":"candidates","expressions":["smug"],"origin":"agent","chat_id":"` + chatID.String() + `","personality_name":"Vix","requested":1,` +
			`"candidates":[{"expression_key":"smug","image_id":"` + img.String() + `"}]}`,
	}
	store := &expressionRunStore{owner: owner, chat: chatID, jobs: []*models.Job{done}}
	path := "/chat/" + chatID.String() + "/expression-runs"

	rec := serveExpressionRuns(t, store, path, owner)
	require.Equal(t, http.StatusOK, rec.Code)
	var runs []models.ChatExpressionRun
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &runs))
	require.Len(t, runs, 1)
	require.Equal(t, done.ID.String(), runs[0].JobID)
	require.Equal(t, "complete", runs[0].Status)
	require.Equal(t, pid.String(), runs[0].PersonalityID)
	require.Equal(t, "Vix", runs[0].PersonalityName)
	require.Equal(t, []models.ChatExpressionRunCandidate{{CandidateID: img.String(), Expression: "smug"}}, runs[0].Candidates)
	require.Equal(t, expressionRunsLimit, store.limit)

	// Another account's chat: an empty list, not an error.
	rec = serveExpressionRuns(t, store, path, uuid.New())
	require.Equal(t, http.StatusOK, rec.Code)
	require.JSONEq(t, `[]`, rec.Body.String())

	require.Equal(t, http.StatusBadRequest, serveExpressionRuns(t, store, "/chat/nope/expression-runs", owner).Code)
	require.Equal(t, http.StatusUnauthorized, serveExpressionRuns(t, store, path, uuid.Nil).Code)

	store.err = errors.New("db down")
	require.Equal(t, http.StatusInternalServerError, serveExpressionRuns(t, store, path, owner).Code)
}
