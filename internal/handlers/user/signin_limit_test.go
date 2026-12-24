package user

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// passwordStore signs in anyone who sends "right"; "broken" is a failure that is nobody's fault.
type passwordStore struct {
	mockUserStore
	checks int
}

func (s *passwordStore) GetUserByCredentials(_ context.Context, req models.UserLoginRequest) (*models.UserResponse, *models.TokenPair, error) {
	s.checks++
	switch req.Password {
	case "right":
		return &models.UserResponse{Username: req.Username}, &models.TokenPair{}, nil
	case "broken":
		return nil, nil, errors.New("db down")
	}
	return nil, nil, datastore.ErrInvalidCredentials
}

// limitedHandler limits by the X-Test-Address header; a request without it has no known address.
// advance moves its clock.
func limitedHandler(store userStore) (h *Handler, advance func(time.Duration)) {
	h = NewHandler(store, zap.NewNop(), "test").WithAttemptLimits(func(r *http.Request) (string, bool) {
		a := r.Header.Get("X-Test-Address")
		return a, a != ""
	})
	now := time.Now()
	for _, l := range []*attemptLimiter{h.limits.signInByAccount, h.limits.signInByAddress, h.limits.register} {
		l.now = func() time.Time { return now }
	}
	return h, func(d time.Duration) { now = now.Add(d) }
}

func signIn(h *Handler, address, username, password string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/user/login", strings.NewReader(fmt.Sprintf(`{"username":%q,"password":%q}`, username, password)))
	r.Header.Set("X-Test-Address", address)
	rr := httptest.NewRecorder()
	h.Login(rr, r)
	return rr
}

func TestFailedSignInsToOneAccountAreLimitedPerAddress(t *testing.T) {
	store := &passwordStore{}
	h, advance := limitedHandler(store)
	for range signInAccountFailures {
		require.Equal(t, http.StatusUnauthorized, signIn(h, "a", "ada", "wrong").Code)
	}
	checks := store.checks
	rr := signIn(h, "a", " ADA ", "right")
	require.Equal(t, http.StatusTooManyRequests, rr.Code)
	require.Equal(t, "900", rr.Header().Get("Retry-After"))
	require.Equal(t, checks, store.checks, "the password is not checked")

	// The owner, somewhere else, still signs in; so does another account from the same address.
	require.Equal(t, http.StatusOK, signIn(h, "b", "ada", "right").Code)
	require.Equal(t, http.StatusOK, signIn(h, "a", "bob", "right").Code)

	advance(signInWindow)
	require.Equal(t, http.StatusOK, signIn(h, "a", "ada", "right").Code)
}

func TestFailedSignInsFromOneAddressAreLimited(t *testing.T) {
	h, _ := limitedHandler(&passwordStore{})
	for i := range signInAddressFailures {
		require.Equal(t, http.StatusUnauthorized, signIn(h, "a", fmt.Sprintf("user%d", i), "wrong").Code)
	}
	require.Equal(t, http.StatusTooManyRequests, signIn(h, "a", "ada", "right").Code)
	require.Equal(t, http.StatusOK, signIn(h, "b", "ada", "right").Code)
}

// Only refused passwords count: signing in many times, or a server fault, uses nothing up.
func TestOtherSignInsAreNotLimited(t *testing.T) {
	h, _ := limitedHandler(&passwordStore{})
	for range signInAddressFailures + 1 {
		require.Equal(t, http.StatusOK, signIn(h, "a", "ada", "right").Code)
		require.Equal(t, http.StatusInternalServerError, signIn(h, "a", "ada", "broken").Code)
	}
	// Where the visitor's address is not known, a limit would be shared by everyone.
	for range signInAddressFailures + 1 {
		require.Equal(t, http.StatusUnauthorized, signIn(h, "", "ada", "wrong").Code)
	}
}

func TestRegistrationsFromOneAddressAreLimited(t *testing.T) {
	store := &mockUserStore{}
	h, advance := limitedHandler(store)
	register := func(address string) int {
		r := httptest.NewRequest(http.MethodPost, "/user/register", strings.NewReader(`{"username":"ada","email":"ada@example.com","password":"long-enough"}`))
		r.Header.Set("X-Test-Address", address)
		rr := httptest.NewRecorder()
		h.Register(rr, r)
		return rr.Code
	}
	for range registerAttempts {
		require.Equal(t, http.StatusCreated, register("a"))
	}
	require.Equal(t, http.StatusTooManyRequests, register("a"))
	require.Equal(t, http.StatusCreated, register("b"))
	advance(registerWindow)
	require.Equal(t, http.StatusCreated, register("a"))
}

func TestAttemptLimiterMemoryIsBounded(t *testing.T) {
	l := newAttemptLimiter(1, time.Minute)
	for i := range maxTrackedKeys + 100 {
		l.take(fmt.Sprint(i))
	}
	require.LessOrEqual(t, len(l.windows), maxTrackedKeys)
}
