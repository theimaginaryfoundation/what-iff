package pushnotify

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
)

type countingNotifier struct{ n int }

func (c *countingNotifier) Notify(context.Context, Event) { c.n++ }

type fakeLocks struct{ deletion, access error }

func (f fakeLocks) RefuseIfAccountPendingDeletion(context.Context, uuid.UUID) error {
	return f.deletion
}
func (f fakeLocks) CheckAccountAccess(context.Context, uuid.UUID) error { return f.access }

func TestSkipLockedAccounts(t *testing.T) {
	for name, c := range map[string]struct {
		locks fakeLocks
		sent  int
	}{
		"allowed":                  {fakeLocks{}, 1},
		"scheduled for deletion":   {fakeLocks{deletion: datastore.ErrAccountPendingDeletion}, 0},
		"deletion lock unreadable": {fakeLocks{deletion: errors.New("db down")}, 1},
		"refused":                  {fakeLocks{access: &datastore.AccountRefusedError{Code: "account_paused"}}, 0},
		"access check failed":      {fakeLocks{access: datastore.ErrAccountCheckFailed}, 0},
	} {
		inner := &countingNotifier{}
		SkipLockedAccounts(inner, c.locks, zap.NewNop()).Notify(context.Background(), Event{UserID: uuid.New()})
		require.Equal(t, c.sent, inner.n, name)
	}
	require.Nil(t, SkipLockedAccounts(nil, fakeLocks{}, nil))
}
