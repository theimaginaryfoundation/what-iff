package learning

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"github.com/stretchr/testify/assert"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/apicontext"
	"github.com/theimaginaryfoundation/what-iff/internal/learning"
)

type fakeService struct {
	err       error
	completed string
}

func (f *fakeService) Progress(context.Context, uuid.UUID) (learning.Progress, error) {
	return learning.Progress{Completed: []string{}, Rewards: map[string]int64{"first-look": 100}}, f.err
}

func (f *fakeService) Complete(_ context.Context, _ uuid.UUID, lessonID string) (learning.Completion, error) {
	f.completed = lessonID
	return learning.Completion{
		Progress:       learning.Progress{Completed: []string{lessonID}, Rewards: map[string]int64{}},
		GrantedCredits: 100,
	}, f.err
}

func serve(t *testing.T, svc Service, method, path, body string, authed bool) *httptest.ResponseRecorder {
	t.Helper()
	router := mux.NewRouter()
	NewHandler(svc, zap.NewNop()).RegisterRoutes(router)
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if authed {
		req = req.WithContext(apicontext.WithUserID(req.Context(), uuid.New()))
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestGetProgress(t *testing.T) {
	rec := serve(t, &fakeService{}, http.MethodGet, "/learning", "", true)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.JSONEq(t, `{"completed":[],"rewards":{"first-look":100}}`, rec.Body.String())

	assert.Equal(t, http.StatusUnauthorized, serve(t, &fakeService{}, http.MethodGet, "/learning", "", false).Code)
	assert.Equal(t, http.StatusInternalServerError, serve(t, &fakeService{err: errors.New("db down")}, http.MethodGet, "/learning", "", true).Code)
}

func TestComplete(t *testing.T) {
	svc := &fakeService{}
	rec := serve(t, svc, http.MethodPost, "/learning/complete", `{"lesson_id":"first-look"}`, true)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.JSONEq(t, `{"completed":["first-look"],"rewards":{},"granted_credits":100}`, rec.Body.String())
	assert.Equal(t, "first-look", svc.completed)

	cases := []struct {
		name string
		err  error
		body string
		want int
	}{
		{"not JSON", nil, `first-look`, http.StatusBadRequest},
		{"bad id", learning.ErrInvalidLessonID, `{}`, http.StatusBadRequest},
		{"too many", learning.ErrTooManyLessons, `{"lesson_id":"x"}`, http.StatusBadRequest},
		{"store failure", errors.New("db down"), `{"lesson_id":"x"}`, http.StatusInternalServerError},
	}
	for _, tc := range cases {
		rec := serve(t, &fakeService{err: tc.err}, http.MethodPost, "/learning/complete", tc.body, true)
		assert.Equal(t, tc.want, rec.Code, tc.name)
	}
	assert.Equal(t, http.StatusUnauthorized, serve(t, &fakeService{}, http.MethodPost, "/learning/complete", `{"lesson_id":"x"}`, false).Code)
}
