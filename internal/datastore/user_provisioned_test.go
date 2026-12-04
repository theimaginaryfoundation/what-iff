package datastore

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/ent/auditlog"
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

func TestClaimStarterProvisioningOnce(t *testing.T) {
	setUserTestJWTSecrets(t)
	ds, cleanup := newUserTestDatastore(t)
	defer cleanup()
	createUserTestRole(t, ds, "user")
	ctx := context.Background()
	userID := createProvisionedTestUser(t, ds, "claimer")

	claimed, err := ds.ClaimStarterProvisioning(ctx, userID)
	require.NoError(t, err)
	require.True(t, claimed)

	claimed, err = ds.ClaimStarterProvisioning(ctx, userID)
	require.NoError(t, err)
	require.False(t, claimed, "the claim is one-time")

	claimed, err = ds.ClaimStarterProvisioning(ctx, uuid.New())
	require.NoError(t, err)
	require.False(t, claimed, "an unknown account claims nothing")
}

func TestRecordStarterPersonality(t *testing.T) {
	setUserTestJWTSecrets(t)
	ds, cleanup := newUserTestDatastore(t)
	defer cleanup()
	createUserTestRole(t, ds, "user")
	ctx := context.Background()
	userID := createProvisionedTestUser(t, ds, "starter")

	prefs, err := ds.GetUserPreferences(ctx, userID)
	require.NoError(t, err)
	require.Nil(t, prefs.StarterPersonalityID, "no starter until onboarding records one")

	guide, err := ds.CreatePersonality(ctx, userID, models.Personality{Name: "Guide", SystemPrompt: "hi"})
	require.NoError(t, err)
	require.NoError(t, ds.RecordStarterPersonality(ctx, StarterProvisioningRecord{
		UserID:          userID,
		PersonalityID:   guide.ID,
		PersonalityName: guide.Name,
		Source:          "builtin",
		FallbackReason:  "not configured",
	}))

	prefs, err = ds.GetUserPreferences(ctx, userID)
	require.NoError(t, err)
	require.NotNil(t, prefs.StarterPersonalityID)
	require.Equal(t, guide.ID, *prefs.StarterPersonalityID)

	row, err := ds.dbClient.AuditLog.Query().Where(auditlog.Category(auditCategoryOnboarding)).Only(ctx)
	require.NoError(t, err)
	require.Equal(t, "starter_installed", row.Action)
	require.True(t, strings.Contains(row.Message, `"fallback_reason":"not configured"`), row.Message)

	// A total failure is audited but stores nothing.
	require.NoError(t, ds.RecordStarterPersonality(ctx, StarterProvisioningRecord{UserID: userID, Err: errors.New("db down")}))
	failed, err := ds.dbClient.AuditLog.Query().
		Where(auditlog.Category(auditCategoryOnboarding), auditlog.Action("starter_failed")).
		Only(ctx)
	require.NoError(t, err)
	require.Contains(t, failed.Message, "db down")
}
