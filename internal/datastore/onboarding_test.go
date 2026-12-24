package datastore

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/ent/auditlog"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

func TestOnboardingStateMachine(t *testing.T) {
	setUserTestJWTSecrets(t)
	ds, cleanup := newUserTestDatastore(t)
	defer cleanup()
	createUserTestRole(t, ds, "user")
	ctx := context.Background()
	userID := createProvisionedTestUser(t, ds, "onboarder")

	st, err := ds.GetOnboardingState(ctx, userID)
	require.NoError(t, err)
	require.Empty(t, st.Status, "never offered until marked")

	// Choosing or skipping needs a pending account.
	claimed, err := ds.ClaimOnboardingChoice(ctx, userID, "eddy")
	require.NoError(t, err)
	require.False(t, claimed)
	require.ErrorIs(t, ds.SkipOnboarding(ctx, userID), ErrOnboardingNotPending)

	marked, err := ds.MarkOnboardingPending(ctx, userID)
	require.NoError(t, err)
	require.True(t, marked)
	marked, err = ds.MarkOnboardingPending(ctx, userID)
	require.NoError(t, err)
	require.False(t, marked, "marking is once only")

	claimed, err = ds.ClaimOnboardingChoice(ctx, userID, "eddy")
	require.NoError(t, err)
	require.True(t, claimed)
	claimed, err = ds.ClaimOnboardingChoice(ctx, userID, "pip")
	require.NoError(t, err)
	require.False(t, claimed, "a second claim (double click, second tab) gets nothing")

	// A failed install releases the claim, and only a claim for that option.
	require.NoError(t, ds.ReleaseOnboardingChoice(ctx, userID, "pip"))
	st, err = ds.GetOnboardingState(ctx, userID)
	require.NoError(t, err)
	require.Equal(t, OnboardingChosen, st.Status)
	require.NoError(t, ds.ReleaseOnboardingChoice(ctx, userID, "eddy"))
	st, err = ds.GetOnboardingState(ctx, userID)
	require.NoError(t, err)
	require.Equal(t, OnboardingPending, st.Status)
	require.Empty(t, st.OptionID)

	claimed, err = ds.ClaimOnboardingChoice(ctx, userID, "saffron")
	require.NoError(t, err)
	require.True(t, claimed)
	guide, err := ds.CreatePersonality(ctx, userID, models.Personality{Name: "Saffron", SystemPrompt: "cook"})
	require.NoError(t, err)
	require.NoError(t, ds.RecordOnboardingChoice(ctx, OnboardingChoiceRecord{
		UserID: userID, OptionID: "saffron", PersonalityID: guide.ID, PersonalityName: guide.Name, Source: "inline",
	}))
	st, err = ds.GetOnboardingState(ctx, userID)
	require.NoError(t, err)
	require.Equal(t, OnboardingState{Status: OnboardingChosen, OptionID: "saffron", PersonalityID: &guide.ID}, st)
	require.NoError(t, ds.ReleaseOnboardingChoice(ctx, userID, "saffron"))
	st, err = ds.GetOnboardingState(ctx, userID)
	require.NoError(t, err)
	require.Equal(t, OnboardingChosen, st.Status, "a finished choice is never released")

	prefs, err := ds.GetUserPreferences(ctx, userID)
	require.NoError(t, err)
	require.NotNil(t, prefs.StarterPersonalityID)
	require.Equal(t, guide.ID, *prefs.StarterPersonalityID)
	require.Equal(t, "chosen", prefs.OnboardingStatus)

	// A failed install is audited too.
	require.NoError(t, ds.RecordOnboardingChoice(ctx, OnboardingChoiceRecord{UserID: userID, OptionID: "x", Err: errors.New("db down")}))
	rows, err := ds.dbClient.AuditLog.Query().Where(auditlog.CategoryEQ(auditCategoryOnboarding)).All(ctx)
	require.NoError(t, err)
	actions := map[string]string{}
	for _, r := range rows {
		actions[r.Action] = r.Message
	}
	require.Contains(t, actions, "starter_installed")
	require.Contains(t, actions["starter_failed"], "db down")
	require.True(t, strings.Contains(actions["starter_installed"], "Saffron"))
}

func TestSkipOnboarding(t *testing.T) {
	setUserTestJWTSecrets(t)
	ds, cleanup := newUserTestDatastore(t)
	defer cleanup()
	createUserTestRole(t, ds, "user")
	ctx := context.Background()
	userID := createProvisionedTestUser(t, ds, "skipper")

	_, err := ds.MarkOnboardingPending(ctx, userID)
	require.NoError(t, err)
	require.NoError(t, ds.SkipOnboarding(ctx, userID))
	require.ErrorIs(t, ds.SkipOnboarding(ctx, userID), ErrOnboardingNotPending)
	st, err := ds.GetOnboardingState(ctx, userID)
	require.NoError(t, err)
	require.Equal(t, OnboardingSkipped, st.Status)

	none, err := ds.GetOnboardingState(ctx, uuid.New())
	require.NoError(t, err)
	require.Empty(t, none.Status)
}

func TestRestartOnboarding(t *testing.T) {
	setUserTestJWTSecrets(t)
	ds, cleanup := newUserTestDatastore(t)
	defer cleanup()
	createUserTestRole(t, ds, "user")
	ctx := context.Background()
	userID := createProvisionedTestUser(t, ds, "restarter")

	// Never offered (an account from before the deployment had onboarding): it can open the
	// chooser from the personalities page.
	require.NoError(t, ds.RestartOnboarding(ctx, userID))
	st, err := ds.GetOnboardingState(ctx, userID)
	require.NoError(t, err)
	require.Equal(t, OnboardingPending, st.Status)
	// Still pending: nothing to restart.
	require.ErrorIs(t, ds.RestartOnboarding(ctx, userID), ErrOnboardingNotRestartable)
	marked, err := ds.MarkOnboardingPending(ctx, userID)
	require.NoError(t, err)
	require.False(t, marked, "already pending")

	// A choice that is still installing (no starter recorded) is not restartable.
	claimed, err := ds.ClaimOnboardingChoice(ctx, userID, "saffron")
	require.NoError(t, err)
	require.True(t, claimed)
	require.ErrorIs(t, ds.RestartOnboarding(ctx, userID), ErrOnboardingNotRestartable)
	st, err = ds.GetOnboardingState(ctx, userID)
	require.NoError(t, err)
	require.False(t, st.Abandoned)

	// Unless it is too old to be running still: its server stopped before it could record or
	// release the choice.
	_, err = ds.dbClient.UserPreference.Update().SetOnboardingUpdatedAt(time.Now().Add(-onboardingClaimTimeout - time.Second)).Save(ctx)
	require.NoError(t, err)
	st, err = ds.GetOnboardingState(ctx, userID)
	require.NoError(t, err)
	require.True(t, st.Abandoned)
	require.NoError(t, ds.RestartOnboarding(ctx, userID))
	claimed, err = ds.ClaimOnboardingChoice(ctx, userID, "saffron")
	require.NoError(t, err)
	require.True(t, claimed)

	// Once the starter is recorded and the person has deleted it, they can start over.
	starter, err := ds.CreatePersonality(ctx, userID, models.Personality{Name: "Saffron", SystemPrompt: "sp", ImageStyle: "auto"})
	require.NoError(t, err)
	require.NoError(t, ds.RecordOnboardingChoice(ctx, OnboardingChoiceRecord{UserID: userID, OptionID: "saffron", PersonalityID: starter.ID, PersonalityName: "Saffron", Source: "inline"}))
	has, err := ds.HasPersonality(ctx, userID)
	require.NoError(t, err)
	require.True(t, has)
	// An account that still has personalities may start over too (the "add" card on the
	// personalities page): keeping them is the app's concern, not a reason to refuse.
	require.NoError(t, ds.RestartOnboarding(ctx, userID))
	st, err = ds.GetOnboardingState(ctx, userID)
	require.NoError(t, err)
	require.Equal(t, OnboardingPending, st.Status)
	require.NoError(t, ds.SkipOnboarding(ctx, userID))
	require.NoError(t, ds.dbClient.Personality.DeleteOneID(starter.ID).Exec(ctx))
	has, err = ds.HasPersonality(ctx, userID)
	require.NoError(t, err)
	require.False(t, has)
	require.NoError(t, ds.RestartOnboarding(ctx, userID))
	st, err = ds.GetOnboardingState(ctx, userID)
	require.NoError(t, err)
	require.Equal(t, OnboardingPending, st.Status)
	require.Empty(t, st.OptionID)
	require.Nil(t, st.PersonalityID)

	// A second restart (a double click) is refused, and the chooser can be skipped and restarted.
	require.ErrorIs(t, ds.RestartOnboarding(ctx, userID), ErrOnboardingNotRestartable)
	require.NoError(t, ds.SkipOnboarding(ctx, userID))
	require.NoError(t, ds.RestartOnboarding(ctx, userID))
}
