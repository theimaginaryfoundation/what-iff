package user

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"

	"go.uber.org/zap"
)

// sessionStore answers the sign-in and account calls with what a test sets.
type sessionStore struct {
	mockUserStore
	refreshErr  error
	startErr    error
	newPassword string
}

func (s *sessionStore) StartUserSession(context.Context, uuid.UUID) (*models.TokenPair, error) {
	if s.startErr != nil {
		return nil, s.startErr
	}
	return &models.TokenPair{AccessToken: "access-2", RefreshToken: "refresh-2"}, nil
}

func (s *sessionStore) UpdateUserPassword(_ context.Context, _ uuid.UUID, req models.UpdatePasswordRequest) error {
	s.newPassword = req.NewPassword
	return s.updatePasswordErr
}

func (s *sessionStore) RefreshUserToken(context.Context, string) (*models.TokenPair, error) {
	if s.refreshErr != nil {
		return nil, s.refreshErr
	}
	return &models.TokenPair{AccessToken: "access-2", RefreshToken: "refresh-2"}, nil
}

// A refresh token that cannot be used is a 401, as openapi.yaml says; only a real failure is a 500.
func TestRefreshTokenStatus(t *testing.T) {
	for _, tt := range []struct {
		name string
		err  error
		want int
	}{
		{"valid", nil, http.StatusOK},
		{"expired or malformed", fmt.Errorf("%w: token is expired", datastore.ErrInvalidCredentials), http.StatusUnauthorized},
		{"account gone", datastore.ErrUserNotFound, http.StatusUnauthorized},
		{"store failure", errors.New("db down"), http.StatusInternalServerError},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := NewHandler(&sessionStore{refreshErr: tt.err}, zap.NewNop(), "test")
			rr := httptest.NewRecorder()
			h.RefreshToken(rr, httptest.NewRequest(http.MethodPost, "/user/refresh", strings.NewReader(`{"refresh_token":"x"}`)))
			require.Equal(t, tt.want, rr.Code)
		})
	}
}

// signedIn makes a request as the given user, the way the auth middleware marks one.
func signedIn(userID uuid.UUID, method, path, body string) *http.Request {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	return r.WithContext(context.WithValue(r.Context(), middleware.UserIDKey, userID))
}

// Changing the password ends the old session, so the answer carries a new one.
func TestUpdatePasswordReturnsANewSession(t *testing.T) {
	const body = `{"current_password":"old-password","new_password":"new-password"}`
	h := NewHandler(&sessionStore{}, zap.NewNop(), "test")
	rr := httptest.NewRecorder()
	h.UpdatePassword(rr, signedIn(uuid.New(), http.MethodPut, "/user/password", body))
	require.Equal(t, http.StatusOK, rr.Code)
	require.JSONEq(t, `{"message":"Password updated successfully","access_token":"access-2","refresh_token":"refresh-2"}`, rr.Body.String())

	// The password changed even when no session could be started.
	h = NewHandler(&sessionStore{startErr: errors.New("db down")}, zap.NewNop(), "test")
	rr = httptest.NewRecorder()
	h.UpdatePassword(rr, signedIn(uuid.New(), http.MethodPut, "/user/password", body))
	require.Equal(t, http.StatusOK, rr.Code)
	require.JSONEq(t, `{"message":"Password updated successfully"}`, rr.Body.String())
}

func TestUpdatePasswordNeedsANewPassword(t *testing.T) {
	for _, body := range []string{
		`{"current_password":"old-password"}`,
		`{"current_password":"old-password","new_password":""}`,
		`{"current_password":"old-password","new_password":"seven77"}`,
		`{"current_password":"old-password","new_password":"` + strings.Repeat("x", 73) + `"}`,
	} {
		store := &sessionStore{newPassword: "unset"}
		rr := httptest.NewRecorder()
		NewHandler(store, zap.NewNop(), "test").UpdatePassword(rr, signedIn(uuid.New(), http.MethodPut, "/user/password", body))
		require.Equal(t, http.StatusBadRequest, rr.Code, body)
		require.Equal(t, "unset", store.newPassword, "nothing is stored")
	}
}

func TestRegisterChecksTheUsername(t *testing.T) {
	for username, want := range map[string]int{
		"ad": http.StatusBadRequest, strings.Repeat("a", 51): http.StatusBadRequest,
		"ada": http.StatusCreated, strings.Repeat("a", 50): http.StatusCreated,
	} {
		store := &mockUserStore{}
		rr := httptest.NewRecorder()
		NewHandler(store, zap.NewNop(), "test").Register(rr, httptest.NewRequest(http.MethodPost, "/user/register",
			strings.NewReader(`{"username":"`+username+`","email":"ada@example.com","password":"long-enough"}`)))
		require.Equal(t, want, rr.Code, username)
		require.Equal(t, want == http.StatusCreated, store.createUserCalled, username)
		if want == http.StatusBadRequest {
			require.Contains(t, rr.Body.String(), "Username must be 3 to 50 characters")
		}
	}
}

func TestRegisterChecksTheEmailAndPassword(t *testing.T) {
	register := func(email, password string) (*mockUserStore, int) {
		store := &mockUserStore{}
		rr := httptest.NewRecorder()
		NewHandler(store, zap.NewNop(), "test").Register(rr, httptest.NewRequest(http.MethodPost, "/user/register",
			strings.NewReader(`{"username":"ada","email":"`+email+`","password":"`+password+`"}`)))
		return store, rr.Code
	}
	for _, tt := range [][2]string{
		{"ada", "long-enough"}, {"Ada <ada@example.com>", "long-enough"}, {" ", "long-enough"},
		{"ada@example.com", "seven77"}, {"ada@example.com", strings.Repeat("x", 73)},
	} {
		store, status := register(tt[0], tt[1])
		require.Equal(t, http.StatusBadRequest, status, tt)
		require.False(t, store.createUserCalled, tt)
	}
	// Characters count, not bytes; the address is stored without surrounding spaces.
	store, status := register(" ada@example.com ", "éééééééé")
	require.Equal(t, http.StatusCreated, status)
	require.Equal(t, "ada@example.com", store.createUserReq.Email)
}
