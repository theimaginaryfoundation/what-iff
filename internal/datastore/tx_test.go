package datastore

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/ent"
)

func TestInTx(t *testing.T) {
	ctx := context.Background()
	failure := errors.New("write refused")
	createUser := func(tx *ent.Tx) error {
		return tx.User.Create().SetUsername("in-tx").SetEmail("in-tx@example.com").SetPasswordHash("hash").Exec(ctx)
	}
	newDatastore := func(t *testing.T) *Datastore {
		t.Helper()
		ds, cleanup := newTestDatastore(t, createMemoryImportTestSchema, createAccountBackupTestSchema)
		t.Cleanup(cleanup)
		return ds
	}

	t.Run("commits what fn wrote", func(t *testing.T) {
		ds := newDatastore(t)
		require.NoError(t, ds.inTx(ctx, createUser))
		require.Equal(t, 1, ds.dbClient.User.Query().CountX(ctx))
	})

	t.Run("rolls back and returns fn's error unchanged", func(t *testing.T) {
		ds := newDatastore(t)
		err := ds.inTx(ctx, func(tx *ent.Tx) error {
			require.NoError(t, createUser(tx))
			return failure
		})
		require.True(t, err == failure, "the error must not be wrapped: callers compare it with ==")
		require.Zero(t, ds.dbClient.User.Query().CountX(ctx))
	})

	t.Run("rolls back and panics again", func(t *testing.T) {
		ds := newDatastore(t)
		require.PanicsWithValue(t, "boom", func() {
			_ = ds.inTx(ctx, func(tx *ent.Tx) error {
				require.NoError(t, createUser(tx))
				panic("boom")
			})
		})
		require.Zero(t, ds.dbClient.User.Query().CountX(ctx))
	})

	t.Run("inTxResult returns the value, and the zero one with an error", func(t *testing.T) {
		ds := newDatastore(t)
		got, err := inTxResult(ctx, ds, func(*ent.Tx) (int, error) { return 7, nil })
		require.NoError(t, err)
		require.Equal(t, 7, got)

		got, err = inTxResult(ctx, ds, func(*ent.Tx) (int, error) { return 7, failure })
		require.ErrorIs(t, err, failure)
		require.Zero(t, got)
	})
}
