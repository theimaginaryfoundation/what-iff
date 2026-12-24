package user

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/reauth"
)

// profileStore holds one account and records the update that reached it.
type profileStore struct {
	mockUserStore
	account  models.UserResponse
	updated  *models.UpdateUserRequest
	checkErr error
}

func (s *profileStore) GetUserByID(context.Context, uuid.UUID) (*models.UserResponse, error) {
	return &s.account, nil
}

func (s *profileStore) UpdateUserProfile(_ context.Context, _ uuid.UUID, req models.UpdateUserRequest) (*models.UserResponse, error) {
	s.updated = &req
	return &s.account, nil
}

func (s *profileStore) CheckUserPassword(_ context.Context, _ uuid.UUID, password string) (bool, error) {
	return s.account.HasPassword && password == "the-password", s.checkErr
}

func updateProfile(t *testing.T, store *profileStore, body string) *httptest.ResponseRecorder {
	t.Helper()
	rr := httptest.NewRecorder()
	NewHandler(store, zap.NewNop(), "test").WithReauth(reauth.NewLimited(reauth.New(store))).
		UpdateProfile(rr, signedIn(uuid.New(), http.MethodPut, "/user/profile", body))
	return rr
}

func errorCode(t *testing.T, rr *httptest.ResponseRecorder) string {
	t.Helper()
	var body models.ErrorResponse
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &body))
	return body.Code
}

// Exports and deletion codes go to the account's email, so a session alone cannot change it.
func TestEmailChangeNeedsTheCurrentPassword(t *testing.T) {
	for _, tt := range []struct {
		name, body string
		wantStatus int
	}{
		{"no password", `{"email":"new@example.com"}`, http.StatusForbidden},
		{"wrong password", `{"email":"new@example.com","current_password":"wrong"}`, http.StatusForbidden},
		{"another case is another address", `{"email":"ADA@example.com"}`, http.StatusForbidden},
		{"not an address", `{"email":"ada","current_password":"the-password"}`, http.StatusBadRequest},
		{"address with a name", `{"email":"Ada <new@example.com>","current_password":"the-password"}`, http.StatusBadRequest},
		{"current password", `{"email":" new@example.com ","current_password":"the-password"}`, http.StatusOK},
	} {
		t.Run(tt.name, func(t *testing.T) {
			store := &profileStore{account: models.UserResponse{Email: "ada@example.com", HasPassword: true}}
			rr := updateProfile(t, store, tt.body)
			require.Equal(t, tt.wantStatus, rr.Code, rr.Body.String())
			if tt.wantStatus == http.StatusOK {
				require.Equal(t, "new@example.com", store.updated.Email)
				return
			}
			require.Nil(t, store.updated, "nothing is saved")
			if tt.wantStatus == http.StatusForbidden {
				require.Equal(t, models.ErrCodeReauthenticationRequired, errorCode(t, rr))
			}
		})
	}
}

func TestEmailOfAnExternallyManagedAccountIsFixed(t *testing.T) {
	store := &profileStore{account: models.UserResponse{Email: "ada@example.com"}}
	rr := updateProfile(t, store, `{"email":"new@example.com","current_password":"the-password"}`)
	require.Equal(t, http.StatusBadRequest, rr.Code)
	require.Nil(t, store.updated)
}

// Settings forms send the email on every save: an unchanged one needs no password, for any account.
func TestProfileUpdateWithoutAnEmailChangeNeedsNoPassword(t *testing.T) {
	for _, hasPassword := range []bool{true, false} {
		for _, body := range []string{`{"email":"ada@example.com","first_name":"Ada"}`, `{"first_name":"Ada"}`} {
			store := &profileStore{account: models.UserResponse{Email: "ada@example.com", HasPassword: hasPassword}}
			require.Equal(t, http.StatusOK, updateProfile(t, store, body).Code)
			require.NotNil(t, store.updated.FirstName)
			require.Equal(t, "Ada", *store.updated.FirstName)
			require.Empty(t, store.updated.Email, "the store checks an address it is given against every other account's")
		}
	}
}

func TestEmailChangeIsRefusedWhenItCannotBeConfirmed(t *testing.T) {
	const body = `{"email":"new@example.com","current_password":"the-password"}`
	store := &profileStore{account: models.UserResponse{Email: "ada@example.com", HasPassword: true}, checkErr: errors.New("db down")}
	require.Equal(t, http.StatusInternalServerError, updateProfile(t, store, body).Code)
	require.Nil(t, store.updated)

	// A handler built without a way to confirm refuses every change.
	store.checkErr = nil
	rr := httptest.NewRecorder()
	NewHandler(store, zap.NewNop(), "test").UpdateProfile(rr, signedIn(uuid.New(), http.MethodPut, "/user/profile", body))
	require.Equal(t, http.StatusForbidden, rr.Code)
	require.Nil(t, store.updated)
}
