package relaykit

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// Defaults for Recovery's times when zero.
const (
	// DefaultRecoveryWindow is how far back a new leader looks for messages without an answer. An
	// older one is left: its author has moved on.
	DefaultRecoveryWindow = 30 * time.Minute
	DefaultRecoveryEvery  = 15 * time.Second
)

// Recovery is what an instance does when it starts leading: it looks through the relay's recent
// inbound messages for those a server that ended left without an answer. A reply that was saved but
// not posted is posted, and the people whose turn ended without one are told to ask again. A turn is
// never run again: its tools may have acted already, and it would cost the owner twice.
//
// What it finds is in the database, so it covers a server that was killed as well as one that ran
// out of time while stopping.
type Recovery[L any] struct {
	// Unanswered lists the relay's inbound messages since a time whose reply is neither posted nor
	// being posted and whose author was not told, oldest first, with the other messages of their turn.
	Unanswered func(ctx context.Context, since time.Time) ([]L, error)
	// Of is a message's saved user message (nil when its turn never began), when it came in, and
	// whether its author was told that there is no reply.
	Of func(L) (turn *uuid.UUID, at time.Time, told bool)
	// Job is the newest job of a saved user message's turn, or nil.
	Job func(ctx context.Context, turn uuid.UUID) (*models.Job, error)
	// Post posts the saved reply to a turn's messages; false asks for another try at the next look.
	Post func(ctx context.Context, from []L, job *models.Job, reply uuid.UUID) bool
	// Tell gives the authors of a turn's messages the restart notice, unless they have it.
	Tell func(ctx context.Context, from []L, told *Told)

	Stopping *Stopping
	Logger   *zap.Logger
	RecoveryTiming
}

// RecoveryTiming paces a Recovery (zero fields take the defaults).
type RecoveryTiming struct {
	Window, Every time.Duration
	// Stale is how long a turn may go without a sign of life before it counts as ended
	// (datastore.TurnJobStaleAfter, the same as for the app's own turns).
	Stale time.Duration
}

// Run looks now and again every Every, until every turn a dead server left has gone stale or until
// is closed. A turn another server is still running shows life and is left alone.
func (r Recovery[L]) Run(ctx context.Context, until <-chan struct{}) {
	if r.Window <= 0 {
		r.Window = DefaultRecoveryWindow
	}
	if r.Every <= 0 {
		r.Every = DefaultRecoveryEvery
	}
	if r.Stale <= 0 {
		r.Stale = datastore.TurnJobStaleAfter
	}
	told, posted := &Told{}, map[uuid.UUID]bool{}
	tick := time.NewTicker(r.Every)
	defer tick.Stop()
	for began := time.Now(); ; {
		looked := time.Now()
		r.look(ctx, began, until, told, posted)
		if looked.After(began.Add(r.Stale + r.Every)) {
			return
		}
		select {
		case <-until:
			return
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// look goes through the unanswered messages from before began once, one turn's together. Later ones
// came to this server, which is answering them.
func (r Recovery[L]) look(ctx context.Context, began time.Time, until <-chan struct{}, told *Told, posted map[uuid.UUID]bool) {
	links, err := r.Unanswered(ctx, time.Now().Add(-r.Window))
	if err != nil {
		if ctx.Err() == nil {
			r.Logger.Warn("relay: look for unanswered messages", zap.Error(err))
		}
		return
	}
	type turn struct {
		id     *uuid.UUID
		newest time.Time
		told   bool // someone was
		from   []L
	}
	var turns []*turn
	byID := map[uuid.UUID]*turn{}
	for _, l := range links {
		id, at, wasTold := r.Of(l)
		if at.After(began) {
			continue
		}
		var t *turn
		if id != nil {
			t = byID[*id]
		}
		if t == nil {
			t = &turn{id: id}
			turns = append(turns, t)
			if id != nil {
				byID[*id] = t
			}
		}
		t.newest, t.told, t.from = at, t.told || wasTold, append(t.from, l)
	}
	var ended []*turn
	for _, t := range turns {
		select {
		case <-until:
			return
		default:
		}
		if t.id != nil && posted[*t.id] {
			continue
		}
		// Begun apart from the look, so a server that stops now still ends this one in order.
		work, end, ok := r.Stopping.Begin(ctx)
		if !ok {
			return
		}
		func() {
			defer end()
			defer Recover(r.Logger, "a message left without an answer") // the others still get theirs
			reply, over, job := r.outcome(work, t.id, t.newest)
			switch {
			case reply != nil && !t.told: // else someone would get the notice and the reply
				posted[*t.id] = r.Post(work, t.from, job, *reply)
			case over:
				ended = append(ended, t)
			}
		}()
	}
	// Newest first: someone with several gets one notice, under the newest (Told).
	for _, t := range slices.Backward(ended) {
		select {
		case <-until:
			return
		default:
		}
		work, end, ok := r.Stopping.Begin(ctx)
		if !ok {
			return
		}
		func() {
			defer end()
			defer Recover(r.Logger, "a notice after a restart")
			r.Tell(work, t.from, told)
		}()
	}
}

// outcome is how a turn ended: with a saved reply, or without one (ended), or not yet.
func (r Recovery[L]) outcome(ctx context.Context, id *uuid.UUID, newest time.Time) (reply *uuid.UUID, ended bool, job *models.Job) {
	stale := func(at time.Time) bool { return time.Since(at) > r.Stale }
	if id == nil {
		return nil, stale(newest), nil
	}
	job, err := r.Job(ctx, *id)
	switch {
	case err != nil:
		r.Logger.Warn("relay: read an unanswered message's turn", zap.String("message_id", id.String()), zap.Error(err))
		return nil, false, nil
	case job == nil:
		return nil, stale(newest), nil
	}
	if reply := SavedReply(job); reply != nil {
		return reply, true, job
	}
	switch job.Status {
	case models.JobStatusFailed:
		return nil, true, job
	case models.JobStatusPending, models.JobStatusProcessing:
		return nil, stale(job.UpdatedAt), job
	}
	return nil, false, job // cancelled by the owner, or over without a reply to post
}

// SavedReply is the reply a turn's job has saved, or nil. A failed or cancelled job may name a
// partial one, which is not an answer. Any other job names its reply only once the whole reply is
// saved, a moment before its status says so (datastore.SettleTurnReply).
func SavedReply(job *models.Job) *uuid.UUID {
	switch job.Status {
	case models.JobStatusFailed, models.JobStatusCancelled:
		return nil
	}
	return job.ResultID
}
