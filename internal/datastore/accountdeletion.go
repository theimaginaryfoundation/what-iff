package datastore

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"time"

	entsql "entgo.io/ent/dialect/sql"
	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/accountdeletion"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/utils"
)

// Account deletion storage (internal/accountdeletion owns the flow). The account_deletions row is
// the request, the lock's record and, after the purge, the tombstone. users.deletion_scheduled_for
// mirrors the lock onto the row every authenticated request already loads. Times are stored in
// UTC, so the due and claim comparisons also hold on SQLite, which compares them as text.

var (
	// ErrAccountPendingDeletion is returned for an account that is scheduled for deletion by
	// anything that would act for it (webhook auth, turns, scheduled jobs).
	ErrAccountPendingDeletion = errors.New("account is scheduled for deletion")
	// ErrAccountDeletionNotFound: the account has no deletion request in the needed state.
	ErrAccountDeletionNotFound = errors.New("account deletion not found")
	// ErrAccountDeletionClaimLost: another instance holds the row now, or a purge is under way.
	ErrAccountDeletionClaimLost = errors.New("account deletion claim lost")
)

func toAccountDeletionRecord(r *ent.AccountDeletion) *models.AccountDeletionRecord {
	return &models.AccountDeletionRecord{
		ID:            r.ID,
		UserID:        r.UserID,
		Status:        models.AccountDeletionState(r.Status),
		EmailHash:     r.EmailHash,
		CodeHash:      r.CodeHash,
		CodeExpiresAt: r.CodeExpiresAt,
		CodeAttempts:  r.CodeAttempts,
		CodeSentAt:    r.CodeSentAt,
		RequestedAt:   r.RequestedAt,
		ScheduledFor:  r.ScheduledFor,
		PurgedAt:      r.PurgedAt,
		Refs:          r.Refs,
		ClaimedBy:     r.ClaimedBy,
		ClaimedUntil:  r.ClaimedUntil,
		PurgeAttempts: r.PurgeAttempts,
		LastError:     r.LastError,
		CreatedAt:     r.CreatedAt,
	}
}

// AccountDeletionScheduledFor returns when the account's scheduled deletion runs, or nil when
// none is scheduled. A missing account is ErrUserNotFound.
func (d *Datastore) AccountDeletionScheduledFor(ctx context.Context, userID uuid.UUID) (*time.Time, error) {
	u, err := d.dbClient.User.Query().Where(user.ID(userID)).Select(user.FieldDeletionScheduledFor).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, ErrUserNotFound
		}
		return nil, err
	}
	return u.DeletionScheduledFor, nil
}

// RefuseIfAccountPendingDeletion returns ErrAccountPendingDeletion when the account is scheduled
// for deletion. Anything that acts for an account without a request from it (a turn, a
// scheduled job, a relay reply) calls it first. A missing account is not refused here: whatever
// runs next fails on it in its own way.
func (d *Datastore) RefuseIfAccountPendingDeletion(ctx context.Context, userID uuid.UUID) error {
	at, err := d.AccountDeletionScheduledFor(ctx, userID)
	if err != nil {
		if errors.Is(err, ErrUserNotFound) {
			return nil
		}
		return err
	}
	if at != nil {
		return ErrAccountPendingDeletion
	}
	return nil
}

// GetAccountDeletion returns the account's deletion row, or ErrAccountDeletionNotFound.
func (d *Datastore) GetAccountDeletion(ctx context.Context, userID uuid.UUID) (*models.AccountDeletionRecord, error) {
	r, err := d.dbClient.AccountDeletion.Query().Where(accountdeletion.UserID(userID)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, ErrAccountDeletionNotFound
		}
		return nil, err
	}
	return toAccountDeletionRecord(r), nil
}

// StoreAccountDeletionCode records a freshly emailed verification code: it creates the request,
// or replaces the code (and resets the attempts) of one still awaiting verification. An account
// already scheduled or purged is ErrAccountPendingDeletion.
func (d *Datastore) StoreAccountDeletionCode(ctx context.Context, userID uuid.UUID, emailHash, codeHash string, sentAt, expiresAt time.Time) error {
	sentAt, expiresAt = sentAt.UTC(), expiresAt.UTC()
	return d.inTx(ctx, func(tx *ent.Tx) error {
		existing, err := tx.AccountDeletion.Query().Where(accountdeletion.UserID(userID)).Only(ctx)
		switch {
		case ent.IsNotFound(err):
			return tx.AccountDeletion.Create().
				SetUserID(userID).
				SetStatus(accountdeletion.StatusAwaitingVerification).
				SetEmailHash(emailHash).
				SetCodeHash(codeHash).
				SetCodeSentAt(sentAt).
				SetCodeExpiresAt(expiresAt).
				SetCodeAttempts(0).
				Exec(ctx)
		case err != nil:
			return err
		case existing.Status != accountdeletion.StatusAwaitingVerification:
			return ErrAccountPendingDeletion
		}
		return tx.AccountDeletion.UpdateOneID(existing.ID).
			SetEmailHash(emailHash).
			SetCodeHash(codeHash).
			SetCodeSentAt(sentAt).
			SetCodeExpiresAt(expiresAt).
			SetCodeAttempts(0).
			Exec(ctx)
	})
}

// DiscardAccountDeletionCode drops the request awaiting the code with this hash, for a code that
// could not be emailed: nobody can enter it, and the owner may ask for another at once. A newer
// code, or a scheduled deletion, is left alone.
func (d *Datastore) DiscardAccountDeletionCode(ctx context.Context, userID uuid.UUID, codeHash string) error {
	_, err := d.dbClient.AccountDeletion.Delete().
		Where(
			accountdeletion.UserID(userID),
			accountdeletion.StatusEQ(accountdeletion.StatusAwaitingVerification),
			accountdeletion.CodeHash(codeHash),
		).
		Exec(ctx)
	return err
}

// TakeAccountDeletionCodeAttempt spends one of the request's code attempts before the code is
// compared, in a single conditional UPDATE: only while the request awaits verification, has fewer
// than maxAttempts spent, and its code is unexpired at now. Counting before comparing, atomically,
// means parallel guesses can't all pass the check: each one needs its own row update, and the
// cap stops them. ErrAccountDeletionNotFound when no attempt is left (or there is no code).
func (d *Datastore) TakeAccountDeletionCodeAttempt(ctx context.Context, userID uuid.UUID, maxAttempts int, now time.Time) error {
	n, err := d.dbClient.AccountDeletion.Update().
		Where(
			accountdeletion.UserID(userID),
			accountdeletion.StatusEQ(accountdeletion.StatusAwaitingVerification),
			accountdeletion.CodeAttemptsLT(maxAttempts),
			accountdeletion.CodeExpiresAtGT(now.UTC()),
		).
		AddCodeAttempts(1).
		Save(ctx)
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrAccountDeletionNotFound
	}
	return nil
}

// ScheduleAccountDeletion turns the verified request into a scheduled deletion and locks the
// account, in one transaction. codeHash must still be the stored one, the code unexpired at
// requestedAt and no more than maxAttempts spent (the confirming attempt is one of them), so two
// confirms racing with the same code schedule once and the loser gets ErrAccountDeletionNotFound.
func (d *Datastore) ScheduleAccountDeletion(ctx context.Context, userID uuid.UUID, codeHash string, maxAttempts int, requestedAt, scheduledFor time.Time) (*models.AccountDeletionRecord, error) {
	requestedAt, scheduledFor = requestedAt.UTC(), scheduledFor.UTC()
	var out *ent.AccountDeletion
	err := d.inTx(ctx, func(tx *ent.Tx) error {
		n, err := tx.AccountDeletion.Update().
			Where(
				accountdeletion.UserID(userID),
				accountdeletion.StatusEQ(accountdeletion.StatusAwaitingVerification),
				accountdeletion.CodeHash(codeHash),
				accountdeletion.CodeAttemptsLTE(maxAttempts),
				accountdeletion.CodeExpiresAtGT(requestedAt),
			).
			SetStatus(accountdeletion.StatusScheduled).
			SetRequestedAt(requestedAt).
			SetScheduledFor(scheduledFor).
			ClearCodeHash().
			ClearCodeExpiresAt().
			ClearCodeSentAt().
			SetCodeAttempts(0).
			Save(ctx)
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrAccountDeletionNotFound
		}
		if err := tx.User.UpdateOneID(userID).SetDeletionScheduledFor(scheduledFor).Exec(ctx); err != nil {
			if ent.IsNotFound(err) {
				return ErrUserNotFound
			}
			return err
		}
		out, err = tx.AccountDeletion.Query().Where(accountdeletion.UserID(userID)).Only(ctx)
		return err
	})
	if err != nil {
		return nil, err
	}
	return toAccountDeletionRecord(out), nil
}

// ScheduleAccountDeletionDirect schedules a deletion without an emailed code, for callers that
// have already authenticated the request some other way: the immediate deletion (scheduledFor is
// now, and claimOwner claims the row so the caller purges it at once) and a partner deleting one
// of its users. It creates the row or converts one awaiting verification, and locks the account,
// in one transaction. An account already scheduled is ErrAccountPendingDeletion.
func (d *Datastore) ScheduleAccountDeletionDirect(ctx context.Context, userID uuid.UUID, emailHash string, requestedAt, scheduledFor time.Time, claimOwner string, claimUntil time.Time) (*models.AccountDeletionRecord, error) {
	requestedAt, scheduledFor, claimUntil = requestedAt.UTC(), scheduledFor.UTC(), claimUntil.UTC()
	var out *ent.AccountDeletion
	err := d.inTx(ctx, func(tx *ent.Tx) error {
		existing, err := tx.AccountDeletion.Query().Where(accountdeletion.UserID(userID)).Only(ctx)
		switch {
		case ent.IsNotFound(err):
			c := tx.AccountDeletion.Create().
				SetUserID(userID).
				SetStatus(accountdeletion.StatusScheduled).
				SetEmailHash(emailHash).
				SetRequestedAt(requestedAt).
				SetScheduledFor(scheduledFor)
			if claimOwner != "" {
				c.SetClaimedBy(claimOwner).SetClaimedUntil(claimUntil).SetPurgeAttempts(1)
			}
			if out, err = c.Save(ctx); err != nil {
				return err
			}
		case err != nil:
			return err
		case existing.Status != accountdeletion.StatusAwaitingVerification:
			return ErrAccountPendingDeletion
		default:
			u := tx.AccountDeletion.UpdateOneID(existing.ID).
				SetStatus(accountdeletion.StatusScheduled).
				SetEmailHash(emailHash).
				SetRequestedAt(requestedAt).
				SetScheduledFor(scheduledFor).
				ClearCodeHash().
				ClearCodeExpiresAt().
				ClearCodeSentAt().
				SetCodeAttempts(0)
			if claimOwner != "" {
				u.SetClaimedBy(claimOwner).SetClaimedUntil(claimUntil).SetPurgeAttempts(1)
			}
			if out, err = u.Save(ctx); err != nil {
				return err
			}
		}
		if err := tx.User.UpdateOneID(userID).SetDeletionScheduledFor(scheduledFor).Exec(ctx); err != nil {
			if ent.IsNotFound(err) {
				return ErrUserNotFound
			}
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return toAccountDeletionRecord(out), nil
}

// AuditAccountDeletion records an account-deletion event about the account, without content.
func (d *Datastore) AuditAccountDeletion(ctx context.Context, userID uuid.UUID, action, message string, metadata map[string]any) {
	subject := userID
	d.writeAuditLog(ctx, auditEntry{
		Category:      auditCategoryAccountDeletion,
		Action:        action,
		Message:       message,
		SubjectUserID: &subject,
		Metadata:      metadata,
	})
}

// MergeAccountDeletionRefs adds refs to the row's billing references (later keys win).
func (d *Datastore) MergeAccountDeletionRefs(ctx context.Context, userID uuid.UUID, refs map[string]string) error {
	if len(refs) == 0 {
		return nil
	}
	return d.inTx(ctx, func(tx *ent.Tx) error {
		r, err := tx.AccountDeletion.Query().Where(accountdeletion.UserID(userID)).Only(ctx)
		if err != nil {
			if ent.IsNotFound(err) {
				return ErrAccountDeletionNotFound
			}
			return err
		}
		merged := maps.Clone(r.Refs)
		if merged == nil {
			merged = map[string]string{}
		}
		maps.Copy(merged, refs)
		return tx.AccountDeletion.UpdateOneID(r.ID).SetRefs(merged).Exec(ctx)
	})
}

// RestoreAccountDeletion cancels a scheduled deletion that no instance is purging: it deletes the
// request row and unlocks the account in one transaction, and returns the row as it was (its refs
// tell the restore hooks what the schedule hooks did). A deletion whose purge is under way cannot
// be restored (ErrAccountDeletionClaimLost); none scheduled is ErrAccountDeletionNotFound.
func (d *Datastore) RestoreAccountDeletion(ctx context.Context, userID uuid.UUID, now time.Time) (*models.AccountDeletionRecord, error) {
	now = now.UTC()
	var out *ent.AccountDeletion
	err := d.inTx(ctx, func(tx *ent.Tx) error {
		r, err := tx.AccountDeletion.Query().
			Where(accountdeletion.UserID(userID), accountdeletion.StatusEQ(accountdeletion.StatusScheduled)).
			Only(ctx)
		if err != nil {
			if ent.IsNotFound(err) {
				return ErrAccountDeletionNotFound
			}
			return err
		}
		// Delete only while unclaimed (or the claim lapsed), so a restore never races a purge
		// already running on another instance, and never one past its scheduled time: once due,
		// the purge may have started deleting even if its claim has since lapsed.
		n, err := tx.AccountDeletion.Delete().
			Where(
				accountdeletion.ID(r.ID),
				accountdeletion.ScheduledForGT(now),
				accountdeletion.Or(accountdeletion.ClaimedUntilIsNil(), accountdeletion.ClaimedUntilLT(now)),
			).
			Exec(ctx)
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrAccountDeletionClaimLost
		}
		if err := tx.User.UpdateOneID(userID).ClearDeletionScheduledFor().Exec(ctx); err != nil && !ent.IsNotFound(err) {
			return err
		}
		out = r
		return nil
	})
	if err != nil {
		return nil, err
	}
	return toAccountDeletionRecord(out), nil
}

// DeleteExpiredAccountDeletionRequests removes requests whose code expired before `before`
// without being confirmed. They never locked anything; this only tidies the table.
func (d *Datastore) DeleteExpiredAccountDeletionRequests(ctx context.Context, before time.Time) (int, error) {
	before = before.UTC()
	return d.dbClient.AccountDeletion.Delete().
		Where(
			accountdeletion.StatusEQ(accountdeletion.StatusAwaitingVerification),
			accountdeletion.Or(accountdeletion.CodeExpiresAtIsNil(), accountdeletion.CodeExpiresAtLT(before)),
		).
		Exec(ctx)
}

// ClaimDueAccountDeletion claims one scheduled deletion whose time has come and that no live
// claim holds, for owner until `until`, and returns ErrAccountDeletionNotFound when nothing is
// due. The claim is a conditional update, so of several instances racing for a row exactly one
// wins; the others move on to the next candidate.
func (d *Datastore) ClaimDueAccountDeletion(ctx context.Context, now time.Time, owner string, until time.Time) (*models.AccountDeletionRecord, error) {
	now, until = now.UTC(), until.UTC()
	unclaimed := accountdeletion.Or(accountdeletion.ClaimedUntilIsNil(), accountdeletion.ClaimedUntilLT(now))
	candidates, err := d.dbClient.AccountDeletion.Query().
		Where(
			accountdeletion.StatusEQ(accountdeletion.StatusScheduled),
			accountdeletion.ScheduledForLTE(now),
			unclaimed,
		).
		Order(ent.Asc(accountdeletion.FieldScheduledFor)).
		Limit(5).
		IDs(ctx)
	if err != nil {
		return nil, err
	}
	for _, id := range candidates {
		n, err := d.dbClient.AccountDeletion.Update().
			Where(accountdeletion.ID(id), accountdeletion.StatusEQ(accountdeletion.StatusScheduled), unclaimed).
			SetClaimedBy(owner).
			SetClaimedUntil(until).
			AddPurgeAttempts(1).
			Save(ctx)
		if err != nil {
			return nil, err
		}
		if n == 1 {
			r, err := d.dbClient.AccountDeletion.Get(ctx, id)
			if err != nil {
				return nil, err
			}
			return toAccountDeletionRecord(r), nil
		}
	}
	return nil, ErrAccountDeletionNotFound
}

// ExtendAccountDeletionClaim pushes owner's claim on the row out to `until`. A claim another
// instance took over is ErrAccountDeletionClaimLost, and the caller must stop.
func (d *Datastore) ExtendAccountDeletionClaim(ctx context.Context, id uuid.UUID, owner string, until time.Time) error {
	until = until.UTC()
	n, err := d.dbClient.AccountDeletion.Update().
		Where(accountdeletion.ID(id), accountdeletion.ClaimedBy(owner), accountdeletion.StatusEQ(accountdeletion.StatusScheduled)).
		SetClaimedUntil(until).
		Save(ctx)
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrAccountDeletionClaimLost
	}
	return nil
}

// FinishAccountDeletionPurge turns owner's claimed row into the tombstone.
func (d *Datastore) FinishAccountDeletionPurge(ctx context.Context, id uuid.UUID, owner string, purgedAt time.Time) error {
	purgedAt = purgedAt.UTC()
	n, err := d.dbClient.AccountDeletion.Update().
		Where(accountdeletion.ID(id), accountdeletion.ClaimedBy(owner)).
		SetStatus(accountdeletion.StatusPurged).
		SetPurgedAt(purgedAt).
		ClearClaimedBy().
		ClearClaimedUntil().
		ClearLastError().
		Save(ctx)
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrAccountDeletionClaimLost
	}
	return nil
}

// FailAccountDeletionPurge records why owner's attempt failed and holds the row until retryAt,
// when any instance may claim it again. A claim another instance took over is
// ErrAccountDeletionClaimLost: nothing was recorded, and that instance owns the row now.
func (d *Datastore) FailAccountDeletionPurge(ctx context.Context, id uuid.UUID, owner, reason string, retryAt time.Time) error {
	retryAt = retryAt.UTC()
	// The reason can quote another service's answer, and must not itself be what fails to save.
	reason = utils.TruncateBytes(utils.StorableText(reason), 1000)
	n, err := d.dbClient.AccountDeletion.Update().
		Where(accountdeletion.ID(id), accountdeletion.ClaimedBy(owner)).
		SetClaimedUntil(retryAt).
		SetLastError(reason).
		Save(ctx)
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrAccountDeletionClaimLost
	}
	return nil
}

// DeleteUserRow deletes the user row itself. The account purge calls it last, after it has
// batch-deleted the large tables, so the FK cascades it sets off only reach what is left.
func (d *Datastore) DeleteUserRow(ctx context.Context, userID uuid.UUID) error {
	err := d.dbClient.User.DeleteOneID(userID).Exec(ctx)
	if ent.IsNotFound(err) {
		return nil
	}
	return err
}

// PurgeBatchFunc builds one batched DELETE in the database's dialect.
type PurgeBatchFunc func(b *entsql.DialectBuilder) (query string, args []any)

// ExecPurgeBatch runs one batched DELETE built for the database's dialect and returns how many
// rows it removed. internal/accountdeletion builds the statements; this only executes them. The
// rows to delete are picked by a subquery in the database, so the purge holds none in memory.
func (d *Datastore) ExecPurgeBatch(ctx context.Context, build PurgeBatchFunc) (int64, error) {
	dialectName, err := d.sqlDialect(ctx)
	if err != nil {
		return 0, err
	}
	query, args := build(entsql.Dialect(dialectName))
	res, err := d.sqlDB.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, fmt.Errorf("purge batch: %w", err)
	}
	return res.RowsAffected()
}

// sqlDialect reports the ent driver's dialect. The client does not expose it, so it is read off a
// selector once, from a query that matches nothing, and kept on the Datastore.
func (d *Datastore) sqlDialect(ctx context.Context) (string, error) {
	if v, ok := d.dialectName.Load().(string); ok && v != "" {
		return v, nil
	}
	var name string
	if _, err := d.dbClient.AccountDeletion.Query().
		Where(func(s *entsql.Selector) {
			name = s.Dialect()
			s.Where(entsql.False())
		}).
		Exist(ctx); err != nil {
		return "", err
	}
	if name == "" {
		return "", errors.New("could not determine the SQL dialect")
	}
	d.dialectName.Store(name)
	return name, nil
}
