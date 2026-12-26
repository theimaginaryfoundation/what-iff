package accountdeletion

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"go.uber.org/zap"
)

// Deletions that skip the emailed code, for callers that authenticated the request another way.
// Both leave the same tombstone and run the same hooks as the owner's flow.

// immediateDeleteTimeout bounds an immediate deletion, which runs past its HTTP request.
const immediateDeleteTimeout = 15 * time.Minute

// DeleteNow deletes the account at once: it records the deletion (requested, scheduled and claimed
// now), purges through purger, and turns the record into the tombstone. It is the immediate
// DELETE /api/user/delete, which the server only serves in test and regression deployments.
func (s *Service) DeleteNow(ctx context.Context, userID uuid.UUID, purger *Purger) error {
	if purger == nil {
		return errors.New("account deletion: no purger")
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), immediateDeleteTimeout)
	defer cancel()

	u, err := s.store.GetUserByID(ctx, userID)
	if err != nil {
		return err
	}
	now := s.now().UTC()
	owner := "immediate/" + uuid.NewString()[:8]
	rec, err := s.store.ScheduleAccountDeletionDirect(ctx, userID, EmailHash(s.emailKey, u.Email), now, now, owner, now.Add(immediateDeleteTimeout))
	if err != nil {
		return err
	}
	if _, err := purger.Purge(ctx, userID, rec, nil); err != nil {
		// The account is locked and its record is due, so the runner finishes the purge once this
		// claim lapses.
		return fmt.Errorf("purge: %w", err)
	}
	if err := s.store.FinishAccountDeletionPurge(ctx, rec.ID, owner, s.now()); err != nil {
		return err
	}
	s.logger.Info("account deleted immediately", zap.String("user_id", userID.String()))
	return nil
}

// ScheduleWithoutCode schedules the account's deletion after the grace period without the owner's
// emailed code, for a caller that is entitled to decide for the account: a partner deleting a
// user it provisioned (its users have no mailbox, so the owner's flow cannot reach them). The
// account is locked at once and can be restored with Restore until it is purged. An account
// already scheduled is ErrAlreadyScheduled.
func (s *Service) ScheduleWithoutCode(ctx context.Context, userID uuid.UUID) (time.Time, error) {
	u, err := s.store.GetUserByID(ctx, userID)
	if err != nil {
		return time.Time{}, err
	}
	now := s.now().UTC()
	scheduledFor := now.Add(s.grace)
	rec, err := s.store.ScheduleAccountDeletionDirect(ctx, userID, EmailHash(s.emailKey, u.Email), now, scheduledFor, "", time.Time{})
	if errors.Is(err, datastore.ErrAccountPendingDeletion) {
		return time.Time{}, ErrAlreadyScheduled
	}
	if err != nil {
		return time.Time{}, err
	}
	s.logger.Info("account deletion scheduled without a code",
		zap.String("user_id", userID.String()), zap.Time("scheduled_for", scheduledFor))
	ctx, cancel := afterCommit(ctx)
	defer cancel()
	s.runScheduleHooks(ctx, Event{UserID: userID, Email: u.Email, RequestedAt: now, ScheduledFor: scheduledFor, Refs: rec.Refs})
	return scheduledFor, nil
}
