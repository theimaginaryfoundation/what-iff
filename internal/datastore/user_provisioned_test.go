package datastore

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

func createProvisionedTestUser(t *testing.T, ds *Datastore, name string) uuid.UUID {
	t.Helper()
	resp, _, err := ds.CreateUser(context.Background(), models.UserRegisterRequest{
		Username: name,
		Email:    name + "@example.com",
		Password: "supersecret",
	})
	require.NoError(t, err)
	return resp.ID
}

func TestCreateUserRunsProvisionedHooksAfterCommit(t *testing.T) {
	setUserTestJWTSecrets(t)
	ds, cleanup := newUserTestDatastore(t)
	defer cleanup()
	createUserTestRole(t, ds, "user")

	var calls []string
	ds.OnUserProvisioned(func(ctx context.Context, userID uuid.UUID) {
		// After commit: the account is readable outside the creation transaction.
		_, err := ds.dbClient.User.Get(ctx, userID)
		require.NoError(t, err)
		calls = append(calls, "first:"+userID.String())
	})
	ds.OnUserProvisioned(func(context.Context, uuid.UUID) { panic("a broken hook") })
	ds.OnUserProvisioned(func(_ context.Context, userID uuid.UUID) {
		calls = append(calls, "third:"+userID.String())
	})

	userID := createProvisionedTestUser(t, ds, "hooked")
	require.Equal(t, []string{"first:" + userID.String(), "third:" + userID.String()}, calls,
		"hooks run in order, once, and a panicking hook neither fails signup nor stops the rest")
}
