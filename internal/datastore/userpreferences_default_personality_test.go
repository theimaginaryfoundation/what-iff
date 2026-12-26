package datastore

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
	"github.com/theimaginaryfoundation/what-iff/ent/userpreference"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

func TestUpdateUserPreferences_DefaultPersonalityMustBeTheUsers(t *testing.T) {
	ctx := context.Background()
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	userID, otherUserID := createAgentJobTestUser(t, ds), createAgentJobTestUser(t, ds)
	_, err := ds.dbClient.UserPreference.Create().SetUserID(userID).Save(ctx)
	require.NoError(t, err)
	mine, theirs := createAgentJobTestPersonality(t, ds, userID), createAgentJobTestPersonality(t, ds, otherUserID)

	prefs, err := ds.UpdateUserPreferences(ctx, userID, models.UserPreferences{Theme: "dark", DefaultPersonalityID: mine})
	require.NoError(t, err)
	require.Equal(t, mine, prefs.DefaultPersonalityID)

	// Another user's personality and one that does not exist get the same answer, and nothing
	// else in the request is saved.
	for name, id := range map[string]uuid.UUID{"another user's": theirs, "unknown": uuid.New()} {
		_, err = ds.UpdateUserPreferences(ctx, userID, models.UserPreferences{Theme: "light", DefaultPersonalityID: id})
		require.ErrorIs(t, err, ErrPersonalityNotFound, name)
		prefs, err = ds.GetUserPreferences(ctx, userID)
		require.NoError(t, err)
		require.Equal(t, mine, prefs.DefaultPersonalityID, name)
		require.Equal(t, "dark", prefs.Theme, name)
	}

	// The zero UUID still clears it.
	prefs, err = ds.UpdateUserPreferences(ctx, userID, models.UserPreferences{Theme: "dark"})
	require.NoError(t, err)
	require.Equal(t, uuid.Nil, prefs.DefaultPersonalityID)
}

// Clients write the whole record back, so the stored default rides along with every save. One that
// would not pass the check today must not make a theme change fail.
func TestUpdateUserPreferences_UnchangedDefaultPersonalityIsNotRechecked(t *testing.T) {
	ctx := context.Background()
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	userID, otherUserID := createAgentJobTestUser(t, ds), createAgentJobTestUser(t, ds)
	stored := createAgentJobTestPersonality(t, ds, otherUserID)
	_, err := ds.dbClient.UserPreference.Create().SetUserID(userID).SetPersonalityID(stored).Save(ctx)
	require.NoError(t, err)

	_, err = ds.UpdateUserPreferences(ctx, userID, models.UserPreferences{Theme: "light", DefaultPersonalityID: stored})
	require.NoError(t, err)

	row, err := ds.dbClient.UserPreference.Query().Where(userpreference.HasUserWith(user.ID(userID))).Only(ctx)
	require.NoError(t, err)
	require.Equal(t, userpreference.ThemeLight, row.Theme)
	require.Equal(t, stored, *row.DefaultPersonality)
}
