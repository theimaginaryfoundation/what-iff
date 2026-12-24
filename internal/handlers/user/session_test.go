package user

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"

	"go.uber.org/zap"
)

// sessionStore answers the sign-in and account calls with what a test sets.
type sessionStore struct {
	mockUserStore
	refreshErr error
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
