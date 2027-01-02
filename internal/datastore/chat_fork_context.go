package datastore

import (
	"context"
	"errors"
	"sort"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/ent"
	entchat "github.com/theimaginaryfoundation/what-iff/ent/chat"
	"github.com/theimaginaryfoundation/what-iff/ent/chatmessage"
	entsnap "github.com/theimaginaryfoundation/what-iff/ent/checkpointsnapshot"
	entcompaction "github.com/theimaginaryfoundation/what-iff/ent/compactionevent"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// ErrForkHistoryNotLogged was returned for a thread whose earlier history was summarized outside the
// checkpoint log (an imported, rehydrated or older thread, or a branch).
//
// Deprecated: ForkChat branches these threads too (ADR 0x063 section 6) and never returns it. It
// stays for callers that still check for it.
var ErrForkHistoryNotLogged = errors.New("thread history before its checkpoint log cannot be branched")

// forkExtraCheckpointSegments is how many of the parent's checkpoint segments a branch carries as
// raw messages on top of the summary it starts from (ADR 0x063). With one, a branch copies from the
// start of the segment before the one it branches in, and starts from the summary of everything
// older: that segment is what carried-over turns and extended context read, and it is the history a
// person may edit in the branch. Zero would start the branch at the newest usable checkpoint.
const forkExtraCheckpointSegments = 1

// forkReadableMessages is how many of a branch's messages a reply reads besides its summary: the
// agent's history page, which remote sync's catch-up limit also matches.
const forkReadableMessages = remoteSyncCatchUpAfter

// forkThreadMessage is one live message of the parent, in thread order.
type forkThreadMessage struct {
	id     uuid.UUID
	sentAt time.Time
	origin chatmessage.Origin
}

// forkThreadOrder lists the parent's live (not superseded) messages in thread order: sent_at, then
// id, the order the thread is shown and sent to the model in. ForkChat works on positions in this
// list, not on timestamp comparisons, so messages that share a sent_at are still cut in one place.
func forkThreadOrder(ctx context.Context, tx *ent.Tx, parentID uuid.UUID) ([]forkThreadMessage, error) {
	rows, err := tx.ChatMessage.Query().
		Where(chatmessage.HasChatWith(entchat.ID(parentID)), chatmessage.SupersededAtIsNil()).
		Order(chatmessage.BySentAt(), chatmessage.ByID(sql.OrderAsc())).
		Select(chatmessage.FieldID, chatmessage.FieldSentAt, chatmessage.FieldOrigin).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]forkThreadMessage, len(rows))
	for i, r := range rows {
		out[i] = forkThreadMessage{id: r.ID, sentAt: r.SentAt, origin: r.Origin}
	}
	return out, nil
}

// forkCheckpoint is one of the parent's checkpoints that a branch can start from: a compaction
// event whose summary was written and whose boundary (the reply whose turn tripped it) is still a
// live message of the parent.
type forkCheckpoint struct {
	createdAt time.Time
	// boundary is the position of the boundary reply in the parent's thread order.
	boundary      int
	newSummaryID  uuid.UUID
	oldSummaryID  *uuid.UUID
	summary       string
	summaryLoaded bool
}

// forkContextPlan is how a branch gets its context: which parent messages it copies (positions
// first..last in thread order, inclusive; empty when last < first) and what summary, window pointer
// and checkpoint cadence it starts with.
type forkContextPlan struct {
	source      models.ForkContextSource
	first, last int
	// summary and lastCheckpointAt describe the checkpoint path's starting state.
	summary          string
	lastCheckpointAt *time.Time
	// countThrough is the position of the newest eligible checkpoint's boundary, or -1: the branch's
	// checkpoint counter is the number of copied replies at or before it (forkCheckpointCount).
	countThrough int
	// needsSummary is set when the branch copies more messages than a reply reads and no summary
	// covers the older ones, so its next use summarizes them first (RehydrationStateStale).
	needsSummary bool
}

// planForkContext decides how a branch of parent gets its context (ADR 0x063). order is the
// parent's live messages in thread order and last is the position of the last message the branch
// copies (the pivot, or the message before it); -1 when the branch copies nothing.
//
// Checkpoints split the thread into segments. A checkpoint is eligible when its boundary comes
// before the last copied message, so its summary covers only history the branch shares. With them
// in order, the base is the one forkExtraCheckpointSegments places before the newest: the branch
// starts from the base's summary and copies from the message after the base boundary, which is the
// start of the segment before the one it branches in.
//
// With too few eligible checkpoints there is no base and the branch copies from the thread start
// with no summary, which is short by construction (the first checkpoint fires after a few turns).
// A parent with a summary its checkpoint log does not explain (an import, a rehydrated or a pre-log
// thread, or a branch) can have a long history before its first checkpoint, so it is planned by
// planPreLogFork instead.
func (d *Datastore) planForkContext(ctx context.Context, tx *ent.Tx, userID uuid.UUID, parent *ent.Chat, order []forkThreadMessage, last int) (forkContextPlan, error) {
	if last < 0 {
		// Nothing to copy: the branch starts empty, like a new thread.
		return forkContextPlan{source: models.ForkContextFromThreadStart, first: 0, last: -1, countThrough: -1}, nil
	}

	usable, err := forkUsableCheckpoints(ctx, tx, userID, parent.ID, order)
	if err != nil {
		return forkContextPlan{}, err
	}
	var eligible []*forkCheckpoint
	for _, cp := range usable {
		if cp.boundary < last {
			eligible = append(eligible, cp)
		}
	}
	countThrough := -1
	if n := len(eligible); n > 0 {
		countThrough = eligible[n-1].boundary
	}

	// Walk back from the n-1 base past any checkpoint whose summary snapshot is gone or empty: an
	// older base copies more raw messages but never leaks history the branch does not share.
	for i := len(eligible) - 1 - forkExtraCheckpointSegments; i >= 0; i-- {
		base := eligible[i]
		if err := loadForkCheckpointSummary(ctx, tx, userID, base); err != nil {
			return forkContextPlan{}, err
		}
		if base.summary == "" {
			continue
		}
		// The agent's history window is a timestamp pointer: start it just after the base boundary
		// (checkpointWindowStartAfter's precision step), so it holds exactly the copies.
		windowStart := order[base.boundary].sentAt.Add(time.Microsecond)
		return forkContextPlan{
			source:           models.ForkContextFromCheckpoint,
			first:            base.boundary + 1,
			last:             last,
			summary:          base.summary,
			lastCheckpointAt: &windowStart,
			countThrough:     countThrough,
		}, nil
	}

	preLog, err := forkParentHasPreLogSummary(ctx, tx, userID, parent, usable)
	if err != nil {
		return forkContextPlan{}, err
	}
	if preLog {
		return planPreLogFork(ctx, tx, userID, parent, order, last, eligible, countThrough)
	}
	return forkContextPlan{source: models.ForkContextFromThreadStart, first: 0, last: last, countThrough: countThrough}, nil
}

// planPreLogFork plans a branch of a parent that started from a summary, when it has too few logged
// checkpoints for the normal rule (ADR 0x063 section 6). It uses the first of these that covers only
// history the branch shares, each a summary the parent already has:
//
//  1. a branch's own starting summary, which covers what came before its first message;
//  2. the newest eligible checkpoint, without the extra segment (where that one starts is unknown);
//  3. the parent's current summary, when the branch point is in its live window.
//
// Otherwise the branch point is inside what was only ever summarized as a whole, or never was, and
// the branch copies from the thread start.
//
// A branch left with more messages than a reply reads is flagged to be summarized on its next use,
// so none of its history is out of reach.
func planPreLogFork(ctx context.Context, tx *ent.Tx, userID uuid.UUID, parent *ent.Chat, order []forkThreadMessage, last int, eligible []*forkCheckpoint, countThrough int) (forkContextPlan, error) {
	fromSummary := func(summary string, first int, windowStart time.Time, countThrough int) forkContextPlan {
		return forkContextPlan{
			source:           models.ForkContextFromCheckpoint,
			first:            first,
			last:             last,
			summary:          summary,
			lastCheckpointAt: &windowStart,
			countThrough:     countThrough,
			needsSummary:     last-first+1 > forkReadableMessages,
		}
	}

	start, err := forkStartingSummary(ctx, tx, userID, parent)
	if err != nil {
		return forkContextPlan{}, err
	}
	if start != "" {
		return fromSummary(start, 0, order[0].sentAt, countThrough), nil
	}
	if n := len(eligible); n > 0 {
		newest := eligible[n-1]
		if err := loadForkCheckpointSummary(ctx, tx, userID, newest); err != nil {
			return forkContextPlan{}, err
		}
		if newest.summary != "" {
			windowStart := order[newest.boundary].sentAt.Add(time.Microsecond)
			return fromSummary(newest.summary, newest.boundary+1, windowStart, countThrough), nil
		}
	}
	if parent.CheckpointSummary != "" && parent.LastCheckpointAt != nil {
		first := sort.Search(len(order), func(i int) bool { return !order[i].sentAt.Before(*parent.LastCheckpointAt) })
		if first <= last {
			return fromSummary(parent.CheckpointSummary, first, *parent.LastCheckpointAt, first-1), nil
		}
	}
	return forkContextPlan{
		source:       models.ForkContextFromThreadStart,
		first:        0,
		last:         last,
		countThrough: countThrough,
		needsSummary: last+1 > forkReadableMessages,
	}, nil
}

// forkStartingSummary returns the summary a branch was created with, which covers only what came
// before its first message, or "" for a thread that is not a branch or started without one. It is
// what the branch's oldest logged checkpoint started from, or its current summary while it has
// logged none. A branch that was itself summarized on first use (planPreLogFork's last case) has a
// summary of its own messages instead, so it has no starting summary.
func forkStartingSummary(ctx context.Context, tx *ent.Tx, userID uuid.UUID, parent *ent.Chat) (string, error) {
	if parent.ForkedFromChatID == nil || parent.Source != "" || parent.RehydrationState != models.RehydrationStateNone {
		return "", nil
	}
	summary, logged, err := forkOldestLoggedStart(ctx, tx, userID, parent.ID)
	if err != nil || logged {
		return summary, err
	}
	return parent.CheckpointSummary, nil
}

// forkUsableCheckpoints returns the parent's checkpoints a branch can start from, in thread order.
// Events are written when a checkpoint starts and get their new summary when it is written, so an
// event without one (failed or still running) is skipped, as is one whose boundary message is gone
// or superseded (its turn was taken back or regenerated), which is one not in order. If a checkpoint
// was re-run on the same reply, only the latest run is used, so a re-run never counts as an extra
// segment.
func forkUsableCheckpoints(ctx context.Context, tx *ent.Tx, userID, parentID uuid.UUID, order []forkThreadMessage) ([]*forkCheckpoint, error) {
	events, err := tx.CompactionEvent.Query().
		Where(
			entcompaction.UserID(userID),
			entcompaction.ChatID(parentID),
			entcompaction.NewSummaryIDNotNil(),
			entcompaction.AssistantMessageIDNotNil(),
		).
		Select(
			entcompaction.FieldCreatedAt,
			entcompaction.FieldAssistantMessageID,
			entcompaction.FieldNewSummaryID,
			entcompaction.FieldOldSummaryID,
		).
		All(ctx)
	if err != nil {
		return nil, err
	}
	if len(events) == 0 {
		return nil, nil
	}

	position := make(map[uuid.UUID]int, len(order))
	for i, m := range order {
		position[m.id] = i
	}
	byBoundary := make(map[int]*forkCheckpoint, len(events))
	for _, e := range events {
		at, live := position[*e.AssistantMessageID]
		if !live {
			continue
		}
		if prev, seen := byBoundary[at]; seen && !e.CreatedAt.After(prev.createdAt) {
			continue
		}
		byBoundary[at] = &forkCheckpoint{
			createdAt:    e.CreatedAt,
			boundary:     at,
			newSummaryID: *e.NewSummaryID,
			oldSummaryID: e.OldSummaryID,
		}
	}
	out := make([]*forkCheckpoint, 0, len(byBoundary))
	for _, cp := range byBoundary {
		out = append(out, cp)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].boundary < out[j].boundary })
	return out, nil
}

// loadForkCheckpointSummary reads a checkpoint's summary snapshot; a missing snapshot leaves it empty.
func loadForkCheckpointSummary(ctx context.Context, tx *ent.Tx, userID uuid.UUID, cp *forkCheckpoint) error {
	if cp.summaryLoaded {
		return nil
	}
	content, err := forkSnapshotContent(ctx, tx, userID, cp.newSummaryID)
	if err != nil {
		return err
	}
	cp.summary, cp.summaryLoaded = content, true
	return nil
}

func forkSnapshotContent(ctx context.Context, tx *ent.Tx, userID, snapshotID uuid.UUID) (string, error) {
	snap, err := tx.CheckpointSnapshot.Query().
		Where(entsnap.ID(snapshotID), entsnap.UserID(userID)).
		Select(entsnap.FieldContent).
		Only(ctx)
	if ent.IsNotFound(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return snap.Content, nil
}

// forkParentHasPreLogSummary reports whether the parent had a running summary that its checkpoint
// log does not explain, so copying "from the thread start" could mean copying a long, already
// summarized history verbatim. That is the case for imported threads (summarized or not), threads
// with a summary but no usable checkpoint events (rehydrated, or from before the log), and threads
// whose oldest logged checkpoint already started from a summary (pre-log history, or pruned events).
func forkParentHasPreLogSummary(ctx context.Context, tx *ent.Tx, userID uuid.UUID, parent *ent.Chat, usable []*forkCheckpoint) (bool, error) {
	if parent.Source != "" {
		return true, nil
	}
	if len(usable) == 0 {
		return parent.LastCheckpointAt != nil || parent.CheckpointSummary != "", nil
	}
	summary, _, err := forkOldestLoggedStart(ctx, tx, userID, parent.ID)
	return summary != "", err
}

// forkOldestLoggedStart returns the summary the thread's oldest logged checkpoint started from (""
// for none), and whether the thread has logged any checkpoint.
func forkOldestLoggedStart(ctx context.Context, tx *ent.Tx, userID, chatID uuid.UUID) (summary string, logged bool, err error) {
	oldest, err := tx.CompactionEvent.Query().
		Where(entcompaction.UserID(userID), entcompaction.ChatID(chatID)).
		Order(ent.Asc(entcompaction.FieldCreatedAt)).
		Select(entcompaction.FieldOldSummaryID).
		First(ctx)
	if ent.IsNotFound(err) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if oldest.OldSummaryID == nil {
		return "", true, nil
	}
	summary, err = forkSnapshotContent(ctx, tx, userID, *oldest.OldSummaryID)
	return summary, true, err
}

// forkCheckpointCount is the branch's checkpoint_user_message_count. The agent decides a checkpoint
// from "replies since the last checkpoint" = (the chat's live reply count) - (this counter)
// (decideCheckpoint in internal/agent/postprocessing_policy.go). Setting it to the number of copied
// replies at or before the newest eligible checkpoint makes the branch's count equal to the
// parent's at the branch point: the replies after that checkpoint. So the branch's next checkpoint
// comes on the parent's cadence, counted from that checkpoint, rather than on the first turn after
// forking (a zero counter would count every copied reply, the extra segment included, as new).
// A branch with no summary is held to the agent's first-checkpoint threshold, as any such thread is.
func forkCheckpointCount(order []forkThreadMessage, plan forkContextPlan) int {
	n := 0
	for i := plan.first; i <= plan.countThrough && i <= plan.last; i++ {
		if order[i].origin == chatmessage.OriginAssistant {
			n++
		}
	}
	return n
}
