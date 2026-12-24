package user

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// answeringStore answers the account methods with err, or with fixed values when err is nil.
type answeringStore struct {
	mockUserStore
	err        error
	askedFor   uuid.UUID
	start, end time.Time
}

var (
	testUser   = &models.UserResponse{ID: uuid.New(), Username: "ada"}
	testTokens = &models.TokenPair{AccessToken: "access", RefreshToken: "refresh"}
)

func (s *answeringStore) GetUserByCredentials(context.Context, models.UserLoginRequest) (*models.UserResponse, *models.TokenPair, error) {
	return testUser, testTokens, s.err
}

func (s *answeringStore) RefreshUserToken(context.Context, string) (*models.TokenPair, error) {
	return testTokens, s.err
}

func (s *answeringStore) GetUserByID(_ context.Context, id uuid.UUID) (*models.UserResponse, error) {
	s.askedFor = id
	return testUser, s.err
}

func (s *answeringStore) UpdateUserProfile(_ context.Context, id uuid.UUID, _ models.UpdateUserRequest) (*models.UserResponse, error) {
	s.askedFor = id
	return testUser, s.err
}

func (s *answeringStore) UpdateUserPassword(_ context.Context, id uuid.UUID, _ models.UpdatePasswordRequest) error {
	s.askedFor = id
	return s.err
}

func (s *answeringStore) GetUsageStats(_ context.Context, start, end time.Time, id uuid.UUID) (*models.UsageStats, error) {
	s.askedFor, s.start, s.end = id, start, end
	return &models.UsageStats{}, s.err
}

func TestAccountRoutesAnswerStoreErrors(t *testing.T) {
	const (
		login    = `{"username":"ada","password":"correct horse battery"}`
		refresh  = `{"refresh_token":"token"}`
		profile  = `{"timezone":"Europe/Oslo"}`
		password = `{"current_password":"correct horse battery","new_password":"another horse battery"}`
	)
	// The text of an unexpected error is for the log, never for the client.
	unexpected := errors.New("connection to 10.0.0.1 refused")
	for _, c := range []struct {
		name    string
		handle  func(*Handler, http.ResponseWriter, *http.Request)
		body    string
		err     error
		status  int
		message string
	}{
		{"login", (*Handler).Login, login, nil, http.StatusOK, ""},
		{"login", (*Handler).Login, login, datastore.ErrInvalidCredentials, http.StatusUnauthorized, "Invalid credentials"},
		{"login", (*Handler).Login, login, unexpected, http.StatusInternalServerError, "Error during login"},
		{"login", (*Handler).Login, "{", nil, http.StatusBadRequest, "Invalid request payload"},

		// The web app signs out when a refresh is rejected and keeps the session on a server error.
		{"refresh", (*Handler).RefreshToken, refresh, nil, http.StatusOK, ""},
		{"refresh", (*Handler).RefreshToken, refresh, datastore.ErrInvalidCredentials, http.StatusUnauthorized, "Invalid refresh token"},
		{"refresh", (*Handler).RefreshToken, refresh, datastore.ErrUserNotFound, http.StatusUnauthorized, "Invalid refresh token"},
		{"refresh", (*Handler).RefreshToken, refresh, unexpected, http.StatusInternalServerError, "Error refreshing token"},
		{"refresh", (*Handler).RefreshToken, "{", nil, http.StatusBadRequest, "Invalid request payload"},

		{"get profile", (*Handler).GetProfile, "", nil, http.StatusOK, ""},
		{"get profile", (*Handler).GetProfile, "", datastore.ErrUserNotFound, http.StatusNotFound, "User not found"},
		{"get profile", (*Handler).GetProfile, "", unexpected, http.StatusInternalServerError, "Error fetching user profile"},

		{"update profile", (*Handler).UpdateProfile, profile, nil, http.StatusOK, ""},
		{"update profile", (*Handler).UpdateProfile, profile, datastore.ErrUserNotFound, http.StatusNotFound, "User not found"},
		{"update profile", (*Handler).UpdateProfile, profile, datastore.ErrEmailExists, http.StatusConflict, "Email already in use"},
		{"update profile", (*Handler).UpdateProfile, profile, datastore.ErrInvalidTimezone, http.StatusBadRequest, "Invalid timezone: must be a valid IANA timezone (e.g. America/New_York)"},
		{"update profile", (*Handler).UpdateProfile, profile, unexpected, http.StatusInternalServerError, "Error updating user profile"},
		{"update profile", (*Handler).UpdateProfile, "{", nil, http.StatusBadRequest, "Invalid request payload"},

		{"update password", (*Handler).UpdatePassword, password, datastore.ErrUserNotFound, http.StatusNotFound, "User not found"},
		{"update password", (*Handler).UpdatePassword, password, datastore.ErrCurrentPassword, http.StatusUnauthorized, "Current password is incorrect"},
		{"update password", (*Handler).UpdatePassword, password, unexpected, http.StatusInternalServerError, "Error updating password"},
		{"update password", (*Handler).UpdatePassword, "{", nil, http.StatusBadRequest, "Invalid request payload"},

		{"usage", (*Handler).GetUsageStats, "", nil, http.StatusOK, ""},
		{"usage", (*Handler).GetUsageStats, "", unexpected, http.StatusInternalServerError, "Error fetching usage stats"},
	} {
		t.Run(c.name+"/"+http.StatusText(c.status), func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(c.body))
			c.handle(NewHandler(&answeringStore{err: c.err}, zap.NewNop(), "test"), rec, req.WithContext(
				context.WithValue(req.Context(), middleware.UserIDKey, uuid.New())))

			require.Equal(t, c.status, rec.Code, rec.Body.String())
			if c.status == http.StatusOK {
				return
			}
			var body models.ErrorResponse
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
			assert.Equal(t, c.message, body.Message)
			assert.NotContains(t, rec.Body.String(), "10.0.0.1")
		})
	}
}

func TestLoginAndRefreshReturnTheTokens(t *testing.T) {
	h := NewHandler(&answeringStore{}, zap.NewNop(), "test")

	rec := httptest.NewRecorder()
	h.Login(rec, httptest.NewRequest(http.MethodPost, "/user/login", strings.NewReader(`{"username":"ada","password":"correct horse battery"}`)))
	var login models.LoginResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &login))
	assert.Equal(t, "access", login.AccessToken)
	assert.Equal(t, "refresh", login.RefreshToken)
	assert.Equal(t, "ada", login.User.Username)

	rec = httptest.NewRecorder()
	h.RefreshToken(rec, httptest.NewRequest(http.MethodPost, "/user/refresh", strings.NewReader(`{"refresh_token":"token"}`)))
	var refresh models.RefreshTokenResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &refresh))
	assert.Equal(t, models.RefreshTokenResponse{AccessToken: "access", RefreshToken: "refresh"}, refresh)
}

func TestAccountRoutesActOnTheSignedInUser(t *testing.T) {
	for name, handle := range map[string]func(*Handler, http.ResponseWriter, *http.Request){
		"get profile":     (*Handler).GetProfile,
		"update profile":  (*Handler).UpdateProfile,
		"update password": (*Handler).UpdatePassword,
		"usage":           (*Handler).GetUsageStats,
	} {
		t.Run(name, func(t *testing.T) {
			// The body names another account, which must make no difference. The error ends each
			// handler right after it asked the store.
			send := func(store *answeringStore, ctx context.Context) *httptest.ResponseRecorder {
				body := `{"id":"` + uuid.NewString() + `","user_id":"` + uuid.NewString() + `","new_password":"another horse battery"}`
				rec := httptest.NewRecorder()
				handle(NewHandler(store, zap.NewNop(), "test"), rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)).WithContext(ctx))
				return rec
			}
			store, userID := &answeringStore{err: datastore.ErrUserNotFound}, uuid.New()
			send(store, context.WithValue(t.Context(), middleware.UserIDKey, userID))
			assert.Equal(t, userID, store.askedFor)

			store = &answeringStore{}
			assert.Equal(t, http.StatusUnauthorized, send(store, t.Context()).Code)
			assert.Zero(t, store.askedFor, "the store was asked without a signed-in user")
		})
	}
}

func TestUsagePeriods(t *testing.T) {
	for query, start := range map[string]func(end time.Time) time.Time{
		"?period=day":    func(end time.Time) time.Time { return end.AddDate(0, 0, -1) },
		"?period=week":   func(end time.Time) time.Time { return end.AddDate(0, 0, -7) },
		"?period=month":  func(end time.Time) time.Time { return end.AddDate(0, -1, 0) },
		"?period=decade": func(end time.Time) time.Time { return end.AddDate(0, 0, -30) },
		"":               func(end time.Time) time.Time { return end.AddDate(0, 0, -30) },
	} {
		t.Run(query, func(t *testing.T) {
			store := &answeringStore{}
			req := httptest.NewRequest(http.MethodGet, "/user/usage"+query, nil)
			NewHandler(store, zap.NewNop(), "test").GetUsageStats(httptest.NewRecorder(),
				req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, uuid.New())))
			assert.WithinDuration(t, time.Now(), store.end, time.Minute)
			assert.Equal(t, start(store.end), store.start)
		})
	}
}
