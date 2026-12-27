package backgroundpolicy

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// Serial: Allows is the package's one global.
func TestCheck(t *testing.T) {
	t.Cleanup(func() { Allows = nil })
	conn := uuid.New()
	cheap, dear := &models.Model{BaseCreditsPerSlab: 1}, &models.Model{BaseCreditsPerSlab: 9}
	own := &models.Model{BaseCreditsPerSlab: 1, ConnectionID: &conn}

	require.True(t, AccountsChoose(true))
	require.False(t, AccountsChoose(false), "nothing linked: the deployment chooses")
	require.NoError(t, Check(true, dear))
	require.ErrorIs(t, Check(false, cheap), ErrModelNotAllowed)

	Allows = func(m *models.Model) bool { return m.BaseCreditsPerSlab <= 5 }
	require.True(t, AccountsChoose(false))
	require.NoError(t, Check(false, cheap))
	require.ErrorIs(t, Check(false, dear), ErrModelNotAllowed)
	require.ErrorIs(t, Check(false, own), ErrModelNotAllowed, "a connection's model isn't the deployment's to pay for")
	require.NoError(t, Check(true, dear), "accounts that pay are never limited")
}
