package agent

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

func TestApplyModeSkillChanges(t *testing.T) {
	first, second, third := uuid.New(), uuid.New(), uuid.New()
	current := []uuid.UUID{first, second}
	got, err := applyModeSkillChanges(current, []uuid.UUID{second, third, third}, []uuid.UUID{first})
	require.NoError(t, err)
	require.Equal(t, []uuid.UUID{second, third}, got)
	require.Equal(t, []uuid.UUID{first, second}, current)
	full := make([]uuid.UUID, models.MaxAgentModeSkillIDs)
	for i := range full {
		full[i] = uuid.New()
	}
	_, err = applyModeSkillChanges(full, []uuid.UUID{third}, nil)
	require.ErrorContains(t, err, "at most")
	got, err = applyModeSkillChanges(full, []uuid.UUID{third}, full[:1])
	require.NoError(t, err)
	require.Len(t, got, models.MaxAgentModeSkillIDs)
	require.Contains(t, got, third)
}
