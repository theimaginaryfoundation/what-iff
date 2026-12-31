package datastore

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/auth"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

func newSignInTestDatastore(t *testing.T) *Datastore {
	t.Helper()
	setUserTestJWTSecrets(t)
	t.Setenv("BCRYPT_COST", "4")
	ds, cleanup := newUserTestDatastore(t)
	t.Cleanup(cleanup)
	createUserTestRole(t, ds, "user")
	createUserTestDefaultModel(t, ds)
	return ds
}

func registerSignInTestUser(t *testing.T, ds *Datastore, username, email, password string) (*models.UserResponse, *models.TokenPair) {
	t.Helper()
	u, tokens, err := ds.CreateUser(context.Background(), models.UserRegisterRequest{Username: username, Email: email, Password: password})
	require.NoError(t, err)
	return u, tokens
}

// storeSignInTestUser writes a row directly, for accounts today's uniqueness checks would refuse.
func storeSignInTestUser(t *testing.T, ds *Datastore, username, email, password string) {
	t.Helper()
	hash := auth.ExternalAuthPasswordPlaceholder
	if password != "" {
		var err error
		hash, err = auth.HashPassword(password)
		require.NoError(t, err)
	}
	_, err := ds.dbClient.User.Create().SetUsername(username).SetEmail(email).SetPasswordHash(hash).Save(context.Background())
	require.NoError(t, err)
}

// Signing in finds one account whatever names and addresses other accounts have.
func TestSignInIsNotAffectedByOtherAccounts(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name            string
		username, email string // the other account
	}{
		{"email containing the username", "other", "samantha@example.com"},
		{"email containing the whole email", "other", "xsam@example.com"},
		{"username in another case", "SAM", "other@example.com"},
		{"email in another case", "other", "SAM@example.com"},
		{"username equal to the email", "sam@example.com", "other@example.com"},
		{"email equal to the username", "other", "sam"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ds := newSignInTestDatastore(t)
			storeSignInTestUser(t, ds, tt.username, tt.email, "other-password")
			storeSignInTestUser(t, ds, "sam", "sam@example.com", "sam-password")

			for _, identifier := range []string{"sam", "Sam", "sam@example.com", "Sam@Example.com", " sam@example.com "} {
				u, _, err := ds.GetUserByCredentials(ctx, models.UserLoginRequest{Username: identifier, Password: "sam-password"})
				require.NoError(t, err, identifier)
				require.Equal(t, "sam", u.Username, identifier)

				_, _, err = ds.GetUserByCredentials(ctx, models.UserLoginRequest{Username: identifier, Password: "neither"})
				require.ErrorIs(t, err, ErrInvalidCredentials, identifier)
			}
		})
	}
}

// A sign-in for a name nobody has, or for an account without a password, does the same hashing as a
// wrong password, so the time it takes does not say which it was. Cost 10 takes tens of milliseconds;
// the lookup alone takes well under one.
func TestSignInHashesWhenThereIsNoPasswordToCheck(t *testing.T) {
	ds := newSignInTestDatastore(t)
	storeSignInTestUser(t, ds, "external", "external@example.com", "")
	t.Setenv("BCRYPT_COST", "10")
	for _, identifier := range []string{"nobody", "external"} {
		for _, password := range []string{"a-password", strings.Repeat("long", 40)} {
			start := time.Now()
			_, _, err := ds.GetUserByCredentials(context.Background(), models.UserLoginRequest{Username: identifier, Password: password})
			require.ErrorIs(t, err, ErrInvalidCredentials)
			require.Greater(t, time.Since(start), 10*time.Millisecond, identifier)
		}
	}
}

func TestSignInNeedsTheWholeIdentifier(t *testing.T) {
	ds := newSignInTestDatastore(t)
	registerSignInTestUser(t, ds, "sam", "sam@example.com", "sam-password")
	for _, identifier := range []string{"", " ", "sam@", "example.com", "%"} {
		_, _, err := ds.GetUserByCredentials(context.Background(), models.UserLoginRequest{Username: identifier, Password: "sam-password"})
		require.ErrorIs(t, err, ErrInvalidCredentials, identifier)
	}
}

// Two accounts that differ only by case may share a password: the exact spelling picks the account.
// Settings send the unchanged address with every save, so an older account that has it in another
// case must not stop the rest from being saved.
func TestProfileIsSavedWhenAnotherAccountHasTheEmailInAnotherCase(t *testing.T) {
	ctx := context.Background()
	ds := newSignInTestDatastore(t)
	sam, _ := registerSignInTestUser(t, ds, "sam", "sam@example.com", "sam-password")
	storeSignInTestUser(t, ds, "other", "SAM@example.com", "other-password")

	name := "Sam"
	saved, err := ds.UpdateUserProfile(ctx, sam.ID, models.UpdateUserRequest{Email: "sam@example.com", FirstName: &name})
	require.NoError(t, err)
	require.Equal(t, name, saved.FirstName)
	require.Equal(t, "sam@example.com", saved.Email)

	_, err = ds.UpdateUserProfile(ctx, sam.ID, models.UpdateUserRequest{Email: "Sam@Example.com"})
	require.ErrorIs(t, err, ErrEmailExists)
}

func TestSignInPrefersTheExactSpelling(t *testing.T) {
	ds := newSignInTestDatastore(t)
	storeSignInTestUser(t, ds, "sam", "sam@example.com", "shared-password")
	storeSignInTestUser(t, ds, "SAM", "SAM@example.com", "shared-password")
	for identifier, want := range map[string]string{"sam": "sam", "SAM": "SAM", "sam@example.com": "sam", "SAM@example.com": "SAM"} {
		u, _, err := ds.GetUserByCredentials(context.Background(), models.UserLoginRequest{Username: identifier, Password: "shared-password"})
		require.NoError(t, err)
		require.Equal(t, want, u.Username)
	}
}

// A username or email that signs in to one account can't be taken by another, in either field or in
// another case.
func TestAccountNamesAreUniqueIgnoringCase(t *testing.T) {
	ctx := context.Background()
	ds := newSignInTestDatastore(t)
	registerSignInTestUser(t, ds, "sam", "sam@example.com", "sam-password")
	other, _ := registerSignInTestUser(t, ds, "other", "other@example.com", "other-password")

	_, _, err := ds.CreateUser(ctx, models.UserRegisterRequest{Username: "SAM", Email: "new@example.com", Password: "new-password"})
	require.ErrorIs(t, err, ErrUsernameExists)
	_, _, err = ds.CreateUser(ctx, models.UserRegisterRequest{Username: "new", Email: "Sam@Example.com", Password: "new-password"})
	require.ErrorIs(t, err, ErrEmailExists)
	_, err = ds.UpdateUserProfile(ctx, other.ID, models.UpdateUserRequest{Email: "SAM@example.com"})
	require.ErrorIs(t, err, ErrEmailExists)

	_, _, err = ds.CreateUser(ctx, models.UserRegisterRequest{Username: "SAM@example.com", Email: "new@example.com", Password: "new-password"})
	require.ErrorIs(t, err, ErrUsernameExists, "a username equal to another account's email")
	registerSignInTestUser(t, ds, "pat@example.com", "pat@example.com", "pat-password") // its own email is fine
	registerSignInTestUser(t, ds, "kim@example.com", "kim@example.org", "kim-password")
	_, _, err = ds.CreateUser(ctx, models.UserRegisterRequest{Username: "new", Email: "Kim@example.com", Password: "new-password"})
	require.ErrorIs(t, err, ErrEmailExists, "an email equal to another account's username")
	_, err = ds.UpdateUserProfile(ctx, other.ID, models.UpdateUserRequest{Email: "Kim@example.com"})
	require.ErrorIs(t, err, ErrEmailExists)

	// The account's own address in another case is not a conflict.
	u, err := ds.UpdateUserProfile(ctx, other.ID, models.UpdateUserRequest{Email: "Other@example.com"})
	require.NoError(t, err)
	require.Equal(t, "Other@example.com", u.Email)
}
