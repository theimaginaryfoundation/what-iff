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

	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/signup"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

type mockUserStore struct {
	updatePasswordErr error
	createUserCalled  bool
	createUserReq     models.UserRegisterRequest
	deleteUserErr     error
	deletedUserID     uuid.UUID
	attachmentRefs    []models.FileAttachment
	prefs             *models.UserPreferences
	updatePrefsErr    error
	refreshErr        error
	currentTimezone   string
	pauseOnReport     bool
	resumed           bool
	lastReportedAt    time.Time
}

func (m *mockUserStore) SetUserCurrentTimezoneAt(_ context.Context, _ uuid.UUID, tz string, reportedAt time.Time) (models.CurrentTimezoneReport, error) {
	m.lastReportedAt = reportedAt
	if _, err := time.LoadLocation(tz); err != nil || tz == "" {
		return models.CurrentTimezoneReport{}, datastore.ErrInvalidTimezone
	}
	if m.pauseOnReport {
		now := time.Now()
		return models.CurrentTimezoneReport{FollowingPausedAt: &now, PausedNow: true}, nil
	}
	m.currentTimezone = tz
	return models.CurrentTimezoneReport{CurrentTimezone: tz}, nil
}

func (m *mockUserStore) ResumeTimezoneFollowing(context.Context, uuid.UUID) error {
	m.resumed = true
	return nil
}

func (m *mockUserStore) CreateUser(_ context.Context, req models.UserRegisterRequest) (*models.UserResponse, *models.TokenPair, error) {
	m.createUserCalled = true
	m.createUserReq = req
	return &models.UserResponse{
		ID:       uuid.New(),
		Username: req.Username,
		Email:    req.Email,
		Role:     "user",
		Status:   "active",
	}, &models.TokenPair{
		AccessToken:  "access-token",
		RefreshToken: "refresh-token",
	}, nil
}

func (m *mockUserStore) GetUserByCredentials(context.Context, models.UserLoginRequest) (*models.UserResponse, *models.TokenPair, error) {
	panic("not implemented")
}

func (m *mockUserStore) GetUserByID(context.Context, uuid.UUID) (*models.UserResponse, error) {
	panic("not implemented")
}

func (m *mockUserStore) UpdateUserProfile(context.Context, uuid.UUID, models.UpdateUserRequest) (*models.UserResponse, error) {
	panic("not implemented")
}

func (m *mockUserStore) UpdateUserPassword(context.Context, uuid.UUID, models.UpdatePasswordRequest) error {
	return m.updatePasswordErr
}

func (m *mockUserStore) DeleteUser(_ context.Context, id uuid.UUID) error {
	m.deletedUserID = id
	return m.deleteUserErr
}

func (m *mockUserStore) ListUserFileAttachmentObjectRefs(context.Context, uuid.UUID) ([]models.FileAttachment, error) {
	return m.attachmentRefs, nil
}

// ExistingFileAttachmentIDs: after the account is deleted none of its rows exist.
func (m *mockUserStore) ExistingFileAttachmentIDs(context.Context, []uuid.UUID) (map[uuid.UUID]bool, error) {
	return map[uuid.UUID]bool{}, nil
}

// ReferencedFileAttachmentKeys: after the account is deleted no row references anything.
func (m *mockUserStore) ReferencedFileAttachmentKeys(context.Context, []string) (map[string]bool, error) {
	return map[string]bool{}, nil
}

func (m *mockUserStore) RefreshUserToken(context.Context, string) (*models.TokenPair, error) {
	return nil, m.refreshErr
}

func (m *mockUserStore) GetUserPreferences(context.Context, uuid.UUID) (*models.UserPreferences, error) {
	return m.prefs, nil
}

func (m *mockUserStore) UpdateUserPreferences(context.Context, uuid.UUID, models.UserPreferences) (*models.UserPreferences, error) {
	return m.prefs, m.updatePrefsErr
}

func (m *mockUserStore) GetUsageStats(context.Context, time.Time, time.Time, uuid.UUID) (*models.UsageStats, error) {
	return nil, nil
}

// The web app signs out when a refresh is rejected and keeps the session on a server error.
func TestRefreshTokenStatusTellsRejectionFromFailure(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		status int
	}{
		{"rejected token", datastore.ErrInvalidCredentials, http.StatusUnauthorized},
		{"deleted user", datastore.ErrUserNotFound, http.StatusUnauthorized},
		{"database down", errors.New("connection refused"), http.StatusInternalServerError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			handler := &Handler{store: &mockUserStore{refreshErr: tc.err}, logger: zap.NewNop()}
			rr := httptest.NewRecorder()
			handler.RefreshToken(rr, httptest.NewRequest(http.MethodPost, "/user/refresh", strings.NewReader(`{"refresh_token":"t"}`)))
			if rr.Code != tc.status {
				t.Fatalf("expected status %d, got %d", tc.status, rr.Code)
			}
		})
	}
}

func TestUpdatePasswordReturnsBadRequestForExternalAuthUsers(t *testing.T) {
	handler := &Handler{
		store:  &mockUserStore{updatePasswordErr: datastore.ErrExternalPasswordUnsupported},
		logger: zap.NewNop(),
	}

	body := `{"current_password":"old-pass","new_password":"newPass123"}`
	req := httptest.NewRequest(http.MethodPut, "/user/password", strings.NewReader(body))
	ctx := context.WithValue(req.Context(), middleware.UserIDKey, uuid.New())
	req = req.WithContext(ctx)

	rr := httptest.NewRecorder()

	handler.UpdatePassword(rr, req)

	res := rr.Result()
	defer res.Body.Close()

	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected status %d, got %d", http.StatusBadRequest, res.StatusCode)
	}

	var errResp models.ErrorResponse
	if err := json.NewDecoder(res.Body).Decode(&errResp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	if errResp.Message != "Password is managed by your identity provider" {
		t.Fatalf("unexpected error message: %q", errResp.Message)
	}
}

func TestRegisterBlocksPlusEmailAliasInProduction(t *testing.T) {
	store := &mockUserStore{}
	handler := NewHandler(store, zap.NewNop(), "prod")

	body := `{"username":"testuser","email":"testuser+starter@example.com","password":"newPass123","terms_accepted":true}`
	req := httptest.NewRequest(http.MethodPost, "/user/register", strings.NewReader(body))
	rr := httptest.NewRecorder()

	handler.Register(rr, req)

	res := rr.Result()
	defer res.Body.Close()

	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected status %d, got %d", http.StatusBadRequest, res.StatusCode)
	}
	if store.createUserCalled {
		t.Fatal("expected CreateUser not to be called")
	}

	var errResp models.ErrorResponse
	if err := json.NewDecoder(res.Body).Decode(&errResp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if errResp.Message != "Email aliases with + are not allowed for signup" {
		t.Fatalf("unexpected error message: %q", errResp.Message)
	}
}

func TestRegisterAllowsPlusEmailAliasOutsideProduction(t *testing.T) {
	store := &mockUserStore{}
	handler := NewHandler(store, zap.NewNop(), "dev")

	body := `{"username":"testuser","email":"testuser+dev@example.com","password":"newPass123","terms_accepted":true}`
	req := httptest.NewRequest(http.MethodPost, "/user/register", strings.NewReader(body))
	rr := httptest.NewRecorder()

	handler.Register(rr, req)

	res := rr.Result()
	defer res.Body.Close()

	if res.StatusCode != http.StatusCreated {
		t.Fatalf("expected status %d, got %d", http.StatusCreated, res.StatusCode)
	}
	if !store.createUserCalled {
		t.Fatal("expected CreateUser to be called")
	}
	if store.createUserReq.Email != "testuser+dev@example.com" {
		t.Fatalf("unexpected email passed to CreateUser: %q", store.createUserReq.Email)
	}
}

func TestRegisterAllowsArbitraryEmailInDevelopmentWithNoAllowlist(t *testing.T) {
	store := &mockUserStore{}
	handler := NewHandler(store, zap.NewNop(), "development")

	body := `{"username":"stranger","email":"stranger@example.com","password":"newPass123","terms_accepted":true}`
	req := httptest.NewRequest(http.MethodPost, "/user/register", strings.NewReader(body))
	rr := httptest.NewRecorder()

	handler.Register(rr, req)

	res := rr.Result()
	defer res.Body.Close()

	if res.StatusCode != http.StatusCreated {
		t.Fatalf("expected status %d, got %d", http.StatusCreated, res.StatusCode)
	}
	if !store.createUserCalled {
		t.Fatal("expected CreateUser to be called")
	}
}

func mustSignupPolicy(t *testing.T, domains string) signup.Policy {
	t.Helper()
	p, err := signup.ParseDomains(domains)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRegisterAllowsEmailInAllowedDomain(t *testing.T) {
	store := &mockUserStore{}
	handler := NewHandler(store, zap.NewNop(), "development").WithSignupPolicy(mustSignupPolicy(t, "example.com"))

	body := `{"username":"stranger","email":"stranger@example.com","password":"newPass123","terms_accepted":true}`
	req := httptest.NewRequest(http.MethodPost, "/user/register", strings.NewReader(body))
	rr := httptest.NewRecorder()

	handler.Register(rr, req)

	res := rr.Result()
	defer res.Body.Close()

	if res.StatusCode != http.StatusCreated {
		t.Fatalf("expected status %d, got %d", http.StatusCreated, res.StatusCode)
	}
	if !store.createUserCalled {
		t.Fatal("expected CreateUser to be called")
	}
}

func TestRegisterBlocksEmailOutsideAllowedDomains(t *testing.T) {
	store := &mockUserStore{}
	handler := NewHandler(store, zap.NewNop(), "development").WithSignupPolicy(mustSignupPolicy(t, "allowed.example"))

	body := `{"username":"stranger","email":"stranger@example.com","password":"newPass123","terms_accepted":true}`
	req := httptest.NewRequest(http.MethodPost, "/user/register", strings.NewReader(body))
	rr := httptest.NewRecorder()

	handler.Register(rr, req)

	res := rr.Result()
	defer res.Body.Close()

	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("expected status %d, got %d", http.StatusForbidden, res.StatusCode)
	}
	if store.createUserCalled {
		t.Fatal("expected CreateUser not to be called")
	}

	var errResp models.ErrorResponse
	if err := json.NewDecoder(res.Body).Decode(&errResp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if errResp.Message != "Registration is currently restricted. Contact support if you believe this is an error." {
		t.Fatalf("unexpected error message: %q", errResp.Message)
	}
	if errResp.Code != models.ErrCodeSignupRestricted {
		t.Fatalf("code = %q, want %q", errResp.Code, models.ErrCodeSignupRestricted)
	}
}
