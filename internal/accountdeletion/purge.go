package accountdeletion

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"time"

	entsql "entgo.io/ent/dialect/sql"
	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/storage"
	"go.uber.org/zap"
)

// DefaultBatchSize is how many rows one purge DELETE removes. Small enough that each statement is
// a short transaction on a busy database, large enough that a big account takes minutes, not hours.
const DefaultBatchSize = 500

// PurgeStore is the storage the purge needs (internal/datastore).
type PurgeStore interface {
	GetUserByID(ctx context.Context, userID uuid.UUID) (*models.UserResponse, error)
	ExecPurgeBatch(ctx context.Context, build datastore.PurgeBatchFunc) (int64, error)
	DeleteUserRow(ctx context.Context, userID uuid.UUID) error
	MergeAccountDeletionRefs(ctx context.Context, userID uuid.UUID, refs map[string]string) error
}

// Purger deletes everything an account owns. It is idempotent: a purge cut short (a crash, a lost
// claim, a failing hook) is simply run again, and each part finds less left to do.
type Purger struct {
	store     PurgeStore
	files     storage.FileStore
	logger    *zap.Logger
	batchSize int
	steps     []Step
}

// NewPurger builds a purger over the account's rows (store) and stored objects (files, may be nil
// when the deployment stores none).
func NewPurger(store PurgeStore, files storage.FileStore, logger *zap.Logger) *Purger {
	if logger == nil {
		logger = zap.NewNop()
	}
	return &Purger{store: store, files: files, logger: logger, batchSize: DefaultBatchSize, steps: PurgeSteps()}
}

// PurgeStats counts what one purge removed.
type PurgeStats struct {
	Rows    map[string]int64
	Objects int
}

// Purge deletes the account: first the purge hooks (billing, identity provider) while the account
// still exists, then its stored objects, then its rows table by table in batches, and last the user
// row, whose cascades take whatever small rows remain. rec carries the refs earlier hooks recorded;
// it may be nil for an immediate deletion that was never scheduled. keepAlive, when set, runs
// before each hook, between pages of stored objects and between batches, so a long purge renews
// its claim throughout; an error from it (a lost claim) stops the purge.
func (p *Purger) Purge(ctx context.Context, userID uuid.UUID, rec *models.AccountDeletionRecord, keepAlive func(context.Context) error) (PurgeStats, error) {
	stats := PurgeStats{Rows: map[string]int64{}}
	if keepAlive == nil {
		keepAlive = func(context.Context) error { return nil }
	}
	if err := p.runPurgeHooks(ctx, userID, rec, keepAlive); err != nil {
		return stats, err
	}
	if err := keepAlive(ctx); err != nil {
		return stats, err
	}

	objects, err := storage.PurgeAccountObjects(ctx, p.logger, p.files, userID, keepAlive)
	stats.Objects = objects.Deleted
	if err != nil {
		return stats, fmt.Errorf("stored objects: %w", err)
	}

	for _, step := range p.steps {
		for {
			if err := keepAlive(ctx); err != nil {
				return stats, err
			}
			n, err := p.store.ExecPurgeBatch(ctx, func(b *entsql.DialectBuilder) (string, []any) {
				return step.batchDelete(b, userID, p.batchSize)
			})
			if err != nil {
				return stats, fmt.Errorf("table %s: %w", step.Table, err)
			}
			stats.Rows[step.Table] += n
			if n < int64(p.batchSize) {
				break
			}
		}
	}
	if err := p.store.DeleteUserRow(ctx, userID); err != nil {
		return stats, fmt.Errorf("user row: %w", err)
	}
	return stats, nil
}

func (p *Purger) runPurgeHooks(ctx context.Context, userID uuid.UUID, rec *models.AccountDeletionRecord, keepAlive func(context.Context) error) error {
	hooks := registeredHooks()
	if len(hooks) == 0 {
		return nil
	}
	ev := Event{UserID: userID, Refs: map[string]string{}}
	if rec != nil {
		maps.Copy(ev.Refs, rec.Refs)
		if rec.RequestedAt != nil {
			ev.RequestedAt = *rec.RequestedAt
		}
		if rec.ScheduledFor != nil {
			ev.ScheduledFor = *rec.ScheduledFor
		}
	}
	if u, err := p.store.GetUserByID(ctx, userID); err == nil {
		ev.Email = u.Email
	} else if !errors.Is(err, datastore.ErrUserNotFound) {
		return err
	}

	for _, h := range hooks {
		if h.OnPurge == nil || ev.Refs[purgeHookDoneRef(h.Name)] != "" {
			continue
		}
		// Renew the claim before each hook: a slow one (a billing API) must not run while
		// another instance has re-claimed the row and runs it too.
		if err := keepAlive(ctx); err != nil {
			return err
		}
		refs, err := h.OnPurge(ctx, ev)
		if err != nil {
			return fmt.Errorf("purge hook %s: %w", h.Name, err)
		}
		done := maps.Clone(refs)
		if done == nil {
			done = map[string]string{}
		}
		done[purgeHookDoneRef(h.Name)] = time.Now().UTC().Format(time.RFC3339)
		maps.Copy(ev.Refs, done)
		if rec != nil {
			if err := p.store.MergeAccountDeletionRefs(ctx, userID, done); err != nil {
				return fmt.Errorf("purge hook %s: record done: %w", h.Name, err)
			}
		}
	}
	return nil
}
