package agent

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"go.uber.org/zap"
)

// refuseLockedAccount stops a turn for an account scheduled for deletion
// (internal/accountdeletion) with datastore.ErrAccountPendingDeletion. The API refuses a locked
// account's own requests before they get here; this catches what acts for an account without
// one: scheduled agent jobs, webhook and relay turns (Discord, Slack, Buzz), plugin completions,
// retries.
//
// A failed lookup lets the turn go on: the lock is a pause, and a turn that cannot read the
// database fails on its own reads anyway.
//
// It also stops a turn for an account the build refuses (datastore.CheckAccountAccess). There a
// failed check stops the turn too.
func (a *Agent) refuseLockedAccount(ctx context.Context, userID uuid.UUID) error {
	if a == nil || a.ds == nil || userID == uuid.Nil {
		return nil
	}
	err := a.ds.RefuseIfAccountPendingDeletion(ctx, userID)
	if errors.Is(err, datastore.ErrAccountPendingDeletion) {
		return err
	}
	if err != nil && a.logger != nil {
		a.logger.Warn("could not check whether the account is scheduled for deletion",
			zap.String("user_id", userID.String()), zap.Error(err))
	}
	return a.ds.CheckAccountAccess(ctx, userID)
}

// stoppedForAccount reports whether a turn did not start because the build refuses its account or
// could not check it (datastore.CheckAccountAccess).
func stoppedForAccount(err error) bool {
	var refused *datastore.AccountRefusedError
	return errors.As(err, &refused) || errors.Is(err, datastore.ErrAccountCheckFailed)
}
