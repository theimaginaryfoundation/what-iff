package yearreview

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
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

type fakeStore struct {
	userID uuid.UUID
	year   int
	tz     string
	err    error
	block  bool
}

func (f *fakeStore) GetYearInReview(ctx context.Context, userID uuid.UUID, year int, tz string, _ time.Time) (*models.YearInReview, error) {
	f.userID, f.year, f.tz = userID, year, tz
	if f.block {
		<-ctx.Done()
		return nil, errors.New("pq: canceling statement due to user request")
	}
	if f.err != nil {
		return nil, f.err
	}
	return &models.YearInReview{Year: year, MessagesSent: 3}, nil
}

func get(t *testing.T, h *Handler, path string, userID uuid.UUID) *httptest.ResponseRecorder {
	t.Helper()
	router := mux.NewRouter()
	h.RegisterRoutes(router)
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if userID != uuid.Nil {
		req = req.WithContext(apicontext.WithUserID(req.Context(), userID))
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestGetServesTheCallersYear(t *testing.T) {
	s, me := &fakeStore{}, uuid.New()
	rec := get(t, NewHandler(s, zap.NewNop()), "/user/year/2026?tz=Europe%2FBerlin&user_id="+uuid.NewString(), me)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
	var got models.YearInReview
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	require.Equal(t, 3, got.MessagesSent)
	require.Equal(t, me, s.userID, "always the caller, whatever the query says")
	require.Equal(t, 2026, s.year)
	require.Equal(t, "Europe/Berlin", s.tz)
}

func TestGetNeedsASignedInUser(t *testing.T) {
	s := &fakeStore{}
	require.Equal(t, http.StatusUnauthorized, get(t, NewHandler(s, zap.NewNop()), "/user/year/2026", uuid.Nil).Code)
	require.Zero(t, s.year, "the store is not asked")
}

func TestGetErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		path string
		err  error
		want int
	}{
		"bad timezone":     {"/user/year/2026?tz=Mars", datastore.ErrInvalidTimezone, http.StatusBadRequest},
		"no such year":     {"/user/year/2031", datastore.ErrYearNotAvailable, http.StatusNotFound},
		"not a year":       {"/user/year/latest", nil, http.StatusNotFound},
		"no such user":     {"/user/year/2026", datastore.ErrUserNotFound, http.StatusNotFound},
		"database trouble": {"/user/year/2026", errors.New("boom"), http.StatusInternalServerError},
	} {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, tc.want, get(t, NewHandler(&fakeStore{err: tc.err}, zap.NewNop()), tc.path, uuid.New()).Code)
		})
	}
}

func TestGetGivesUpOnASlowDatabase(t *testing.T) {
	h := NewHandler(&fakeStore{block: true}, zap.NewNop())
	h.timeout = time.Millisecond
	require.Equal(t, http.StatusServiceUnavailable, get(t, h, "/user/year/2026", uuid.New()).Code)
}
