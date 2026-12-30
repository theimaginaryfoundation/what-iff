package datastore

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/hook"
	"github.com/theimaginaryfoundation/what-iff/internal/auth"
	"github.com/theimaginaryfoundation/what-iff/internal/database"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

func signRefreshTestToken(t *testing.T, userID uuid.UUID, expires time.Time) string {
	t.Helper()
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, auth.RefreshTokenClaims{
		UserID:           userID,
		TokenID:          "some-id",
		RegisteredClaims: jwt.RegisteredClaims{ExpiresAt: jwt.NewNumericDate(expires)},
	}).SignedString([]byte(os.Getenv("JWT_REFRESH_SECRET")))
	require.NoError(t, err)
	return token
}

// A refresh token that can never work is refused as such, not reported as a server fault.
func TestRefreshRefusesUnusableTokens(t *testing.T) {
	ds := newSignInTestDatastore(t)
	u, _ := registerSignInTestUser(t, ds, "sam", "sam@example.com", "sam-password")
	for name, token := range map[string]string{
		"empty":     "",
		"malformed": "not-a-jwt",
		"expired":   signRefreshTestToken(t, u.ID, time.Now().Add(-time.Hour)),
		"other id":  signRefreshTestToken(t, u.ID, time.Now().Add(time.Hour)),
	} {
		_, err := ds.RefreshUserToken(context.Background(), token)
		require.ErrorIs(t, err, ErrInvalidCredentials, name)
	}
}

// A refresh token works once, also when two requests send it at the same time.
func TestRefreshTokenSentTwiceAtOnceWorksOnce(t *testing.T) {
	ctx := context.Background()
	ds := newSignInTestDatastore(t)
	_, tokens := registerSignInTestUser(t, ds, "sam", "sam@example.com", "sam-password")
	var other *models.TokenPair
	raced := false
	// The other request comes in once this one has read the account and is about to save.
	ds.dbClient.User.Use(hook.On(func(next ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
			if !raced {
				raced = true
				var err error
				other, err = ds.RefreshUserToken(ctx, tokens.RefreshToken)
				require.NoError(t, err)
			}
			return next.Mutate(ctx, m)
		})
	}, ent.OpUpdate))

	pair, err := ds.RefreshUserToken(ctx, tokens.RefreshToken)
	require.ErrorIs(t, err, ErrInvalidCredentials)
	require.Nil(t, pair)
	_, err = ds.RefreshUserToken(ctx, other.RefreshToken)
	require.NoError(t, err, "the one that got through keeps its session")
}

// Tokens are handed out only when their refresh token was stored, so a client never holds a pair
// that fails at its next refresh.
func TestSessionIsNotReturnedUnlessStored(t *testing.T) {
	ctx := context.Background()
	ds := newSignInTestDatastore(t)
	_, tokens := registerSignInTestUser(t, ds, "sam", "sam@example.com", "sam-password")
	ds.dbClient.User.Use(hook.On(func(ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(context.Context, ent.Mutation) (ent.Value, error) { return nil, errors.New("not saved") })
	}, ent.OpUpdate|ent.OpUpdateOne))

	pair, err := ds.RefreshUserToken(ctx, tokens.RefreshToken)
	require.Error(t, err)
	require.NotErrorIs(t, err, ErrInvalidCredentials)
	require.Nil(t, pair)
	_, pair, err = ds.GetUserByCredentials(ctx, models.UserLoginRequest{Username: "sam", Password: "sam-password"})
	require.Error(t, err)
	require.Nil(t, pair)
	_, pair, err = ds.CreateUser(ctx, models.UserRegisterRequest{Username: "new", Email: "new@example.com", Password: "new-password"})
	require.Error(t, err)
	require.Nil(t, pair)
}

// Once an identity provider manages the account's sign-in, a session started with the account's
// former local password cannot be renewed.
func TestRefreshRefusesExternallyManagedAccounts(t *testing.T) {
	ctx := context.Background()
	ds := newSignInTestDatastore(t)
	u, tokens := registerSignInTestUser(t, ds, "sam", "sam@example.com", "sam-password")
	require.NoError(t, ds.dbClient.User.UpdateOneID(u.ID).SetPasswordHash(auth.ExternalAuthPasswordPlaceholder).Exec(ctx))

	_, err := ds.RefreshUserToken(ctx, tokens.RefreshToken)
	require.ErrorIs(t, err, ErrInvalidCredentials)
}

// Changing the password ends the session that existed before it; the new one works.
func TestPasswordChangeEndsTheOldSession(t *testing.T) {
	ctx := context.Background()
	ds := newSignInTestDatastore(t)
	u, old := registerSignInTestUser(t, ds, "sam", "sam@example.com", "sam-password")

	// A refused change leaves the session alone.
	err := ds.UpdateUserPassword(ctx, u.ID, models.UpdatePasswordRequest{CurrentPassword: "wrong", NewPassword: "new-password"})
	require.ErrorIs(t, err, ErrCurrentPassword)
	old, err = ds.RefreshUserToken(ctx, old.RefreshToken)
	require.NoError(t, err)

	require.NoError(t, ds.UpdateUserPassword(ctx, u.ID, models.UpdatePasswordRequest{CurrentPassword: "sam-password", NewPassword: "new-password"}))
	_, err = ds.RefreshUserToken(ctx, old.RefreshToken)
	require.ErrorIs(t, err, ErrInvalidCredentials)

	fresh, err := ds.StartUserSession(ctx, u.ID)
	require.NoError(t, err)
	_, err = ds.RefreshUserToken(ctx, old.RefreshToken)
	require.ErrorIs(t, err, ErrInvalidCredentials)
	_, err = ds.RefreshUserToken(ctx, fresh.RefreshToken)
	require.NoError(t, err)

	_, err = ds.StartUserSession(ctx, uuid.New())
	require.ErrorIs(t, err, ErrUserNotFound)
}

// A request that read the account before its password changed cannot start a session afterwards.
func TestSessionNeedsThePasswordItWasReadWith(t *testing.T) {
	ctx := context.Background()
	ds := newSignInTestDatastore(t)
	u, _ := registerSignInTestUser(t, ds, "sam", "sam@example.com", "sam-password")
	before, err := ds.dbClient.User.Get(ctx, u.ID)
	require.NoError(t, err)
	require.NoError(t, ds.UpdateUserPassword(ctx, u.ID, models.UpdatePasswordRequest{CurrentPassword: "sam-password", NewPassword: "new-password"}))

	_, err = ds.newSession(ctx, before, func(*ent.UserUpdate) {})
	require.ErrorIs(t, err, ErrInvalidCredentials)
}

// Promoting an account to admin sets a new password for it, which ends its session like any other
// password change.
func TestAdminPromotionEndsTheOldSession(t *testing.T) {
	ctx := context.Background()
	ds := newSignInTestDatastore(t)
	createUserTestRole(t, ds, "admin")
	_, tokens := registerSignInTestUser(t, ds, "sam", "sam@example.com", "sam-password")

	result, err := database.CreateOrPromoteAdmin(ctx, ds.dbClient, zap.NewNop(), "sam@example.com", "new-password")
	require.NoError(t, err)
	require.Equal(t, database.AdminProvisionPromoted, result)
	_, err = ds.RefreshUserToken(ctx, tokens.RefreshToken)
	require.ErrorIs(t, err, ErrInvalidCredentials)
}
