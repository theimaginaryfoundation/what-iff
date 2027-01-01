package datastore

import (
	"context"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/internal/i18n"

	"go.uber.org/zap"
)

// inTx runs fn in a transaction, committing when it returns nil and rolling back otherwise.
//
// fn's error is returned unchanged, so a caller can still compare it with a sentinel. Work that must
// only follow a stored write (a counter, a hook, an object to delete) belongs after inTx returns: fn
// runs before the commit, which can still fail.
func (d *Datastore) inTx(ctx context.Context, fn func(tx *ent.Tx) error) error {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return err
	}
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()
	if err := fn(tx); err != nil {
		d.rollbackTx(tx)
		return err
	}
	if err := tx.Commit(); err != nil {
		d.logger.Error(i18n.T("tx.commit_failed"), zap.Error(err))
		return err
	}
	return nil
}

// inTxResult is inTx for a fn that also produces a value, such as the row it saved. The value is the
// zero one whenever there is an error, a failed commit included.
func inTxResult[T any](ctx context.Context, d *Datastore, fn func(tx *ent.Tx) (T, error)) (T, error) {
	var out T
	err := d.inTx(ctx, func(tx *ent.Tx) (err error) {
		out, err = fn(tx)
		return err
	})
	if err != nil {
		var zero T
		return zero, err
	}
	return out, nil
}

// rollbackTx rolls tx back, logging a failure: the caller already has the error that matters.
func (d *Datastore) rollbackTx(tx *ent.Tx) {
	if err := tx.Rollback(); err != nil {
		d.logger.Error(i18n.T("tx.rollback_failed"), zap.Error(err))
	}
}
