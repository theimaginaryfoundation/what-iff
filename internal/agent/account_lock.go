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
	return nil
}
