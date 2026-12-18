package datastore

import (
	"context"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/ent"
	entchat "github.com/theimaginaryfoundation/what-iff/ent/chat"
	"github.com/theimaginaryfoundation/what-iff/ent/chatmessage"
	entsnap "github.com/theimaginaryfoundation/what-iff/ent/checkpointsnapshot"
	entcompaction "github.com/theimaginaryfoundation/what-iff/ent/compactionevent"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// forkExtraCheckpointSegments is how many of the parent's checkpoint segments a branch carries as
// raw messages on top of the summary it starts from (ADR 0x063). With one, the branch starts from
// the second-to-last checkpoint before its branch point: the turns since that checkpoint are copied
// verbatim (one segment, plus whatever came after the last checkpoint), so the model sees recent
// shared history word for word and everything older as summary. Raising it copies more turns and
// summarizes fewer; zero would start the branch at the newest usable checkpoint.
const forkExtraCheckpointSegments = 1

// forkCheckpoint is one of the parent's checkpoints that a branch can start from: a compaction
// event whose summary was written and whose boundary (the reply whose turn tripped it) is still a
// live message of the parent.
type forkCheckpoint struct {
	createdAt     time.Time
	boundaryAt    time.Time
	newSummaryID  uuid.UUID
	oldSummaryID  *uuid.UUID
	summary       string
	summaryLoaded bool
}

// forkContextPlan is how a branch gets its context: which parent messages it copies and what
// summary, window pointer and checkpoint cadence it starts with.
type forkContextPlan struct {
	source models.ForkContextSource
	// copyAfter, when set, limits the copy to messages sent strictly after it (the base boundary).
	copyAfter *time.Time
	// summary, lastCheckpointAt and countThrough describe the checkpoint path's starting state.
	summary          string
	lastCheckpointAt *time.Time
	// countThrough, when set, is the boundary of the latest eligible checkpoint: the branch's
	// checkpoint counter is the number of copied replies sent at or before it (forkCheckpointCount).
	countThrough *time.Time
}

// planForkContext decides how a branch of parent at pivot gets its context (ADR 0x063).
//
// Let the last copied message be the pivot (includeMessage) or the newest live message before it.
// A checkpoint is eligible when its boundary is strictly before that message, so its summary covers
// only history the branch shares. With them sorted by boundary, the base is the one
// forkExtraCheckpointSegments places before the newest: the branch starts from the base's summary,
// copies only the messages after the base boundary, and its window starts just after that boundary.
//
// With too few eligible checkpoints there is no base and the branch copies from the thread start
// with no summary, which is short by construction (the first checkpoint fires after a few turns),
// unless the parent had a summary before its checkpoint log began (an import, a rehydrated or a
// pre-log thread): then the old full-prefix behaviour applies (ForkContextFullPrefix).
func (d *Datastore) planForkContext(ctx context.Context, tx *ent.Tx, userID uuid.UUID, parent *ent.Chat, pivot *ent.ChatMessage, includeMessage bool) (forkContextPlan, error) {
	lastCopiedAt, ok, err := forkLastCopiedAt(ctx, tx, parent.ID, pivot, includeMessage)
	if err != nil {
		return forkContextPlan{}, err
	}
	if !ok {
		// Nothing to copy: the branch starts empty, like a new thread.
		return forkContextPlan{source: models.ForkContextFromThreadStart}, nil
	}

	usable, err := forkUsableCheckpoints(ctx, tx, userID, parent.ID)
	if err != nil {
		return forkContextPlan{}, err
	}
	var eligible []*forkCheckpoint
	for _, cp := range usable {
		if cp.boundaryAt.Before(lastCopiedAt) {
			eligible = append(eligible, cp)
		}
	}

	var countThrough *time.Time
	if n := len(eligible); n > 0 {
		t := eligible[n-1].boundaryAt
		countThrough = &t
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
		after := base.boundaryAt
		windowStart := after.Add(time.Microsecond) // checkpointWindowStartAfter's precision step
		return forkContextPlan{
			source:           models.ForkContextFromCheckpoint,
			copyAfter:        &after,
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
		return forkContextPlan{source: models.ForkContextFullPrefix}, nil
	}
	return forkContextPlan{source: models.ForkContextFromThreadStart, countThrough: countThrough}, nil
}

// forkLastCopiedAt returns the sent_at of the last message the branch copies: the pivot itself
// when it is included, else the newest live message before it. ok is false when there is none.
func forkLastCopiedAt(ctx context.Context, tx *ent.Tx, parentID uuid.UUID, pivot *ent.ChatMessage, includeMessage bool) (time.Time, bool, error) {
	if includeMessage {
		return pivot.SentAt, true, nil
	}
	prev, err := tx.ChatMessage.Query().
		Where(
			chatmessage.HasChatWith(entchat.ID(parentID)),
			chatmessage.SupersededAtIsNil(),
			chatmessage.SentAtLT(pivot.SentAt),
		).
		Order(ent.Desc(chatmessage.FieldSentAt)).
		Select(chatmessage.FieldSentAt).
		First(ctx)
	if ent.IsNotFound(err) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	return prev.SentAt, true, nil
}

// forkUsableCheckpoints returns the parent's checkpoints a branch can start from, sorted by
// boundary. Events are written when a checkpoint starts and get their new summary when it is
// written, so an event without one (failed or still running) is skipped, as is one whose boundary
// message is gone or superseded (its turn was taken back or regenerated). When several events share
// a boundary (a re-run checkpoint) only the newest counts, so it is not mistaken for a segment.
func forkUsableCheckpoints(ctx context.Context, tx *ent.Tx, userID, parentID uuid.UUID) ([]*forkCheckpoint, error) {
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

	ids := make([]uuid.UUID, 0, len(events))
	for _, e := range events {
		ids = append(ids, *e.AssistantMessageID)
	}
	boundaries, err := tx.ChatMessage.Query().
		Where(
			chatmessage.IDIn(ids...),
			chatmessage.HasChatWith(entchat.ID(parentID)),
			chatmessage.SupersededAtIsNil(),
		).
		Select(chatmessage.FieldSentAt).
		All(ctx)
	if err != nil {
		return nil, err
	}
	sentAt := make(map[uuid.UUID]time.Time, len(boundaries))
	for _, m := range boundaries {
		sentAt[m.ID] = m.SentAt
	}

	byBoundary := make(map[uuid.UUID]*forkCheckpoint, len(events))
	for _, e := range events {
		at, live := sentAt[*e.AssistantMessageID]
		if !live {
			continue
		}
		if prev, seen := byBoundary[*e.AssistantMessageID]; seen && !e.CreatedAt.After(prev.createdAt) {
			continue
		}
		byBoundary[*e.AssistantMessageID] = &forkCheckpoint{
			createdAt:    e.CreatedAt,
			boundaryAt:   at,
			newSummaryID: *e.NewSummaryID,
			oldSummaryID: e.OldSummaryID,
		}
	}
	out := make([]*forkCheckpoint, 0, len(byBoundary))
	for _, cp := range byBoundary {
		out = append(out, cp)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].boundaryAt.Equal(out[j].boundaryAt) {
			return out[i].boundaryAt.Before(out[j].boundaryAt)
		}
		return out[i].createdAt.Before(out[j].createdAt)
	})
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
	oldest, err := tx.CompactionEvent.Query().
		Where(entcompaction.UserID(userID), entcompaction.ChatID(parent.ID)).
		Order(ent.Asc(entcompaction.FieldCreatedAt)).
		Select(entcompaction.FieldOldSummaryID).
		First(ctx)
	if err != nil {
		return false, err
	}
	if oldest.OldSummaryID == nil {
		return false, nil
	}
	content, err := forkSnapshotContent(ctx, tx, userID, *oldest.OldSummaryID)
	if err != nil {
		return false, err
	}
	return content != "", nil
}

// forkCheckpointCount is the branch's checkpoint_user_message_count. The agent decides a checkpoint
// from "replies since the last checkpoint" = (the chat's live reply count) - (this counter)
// (decideCheckpoint in internal/agent/postprocessing_policy.go). Setting it to the number of copied
// replies sent at or before the newest eligible checkpoint makes the branch's count equal to the
// parent's at the branch point: the replies after that checkpoint. So the branch's next checkpoint
// comes on the parent's cadence, counted from that checkpoint, rather than on the first turn after
// forking (a zero counter would count every copied reply, the extra segment included, as new).
// A branch with no summary is held to the agent's first-checkpoint threshold, as any such thread is.
func forkCheckpointCount(msgs []*ent.ChatMessage, through *time.Time) int {
	if through == nil {
		return 0
	}
	n := 0
	for _, m := range msgs {
		if m.SentAt.After(*through) {
			break
		}
		if m.Origin == chatmessage.OriginAssistant {
			n++
		}
	}
	return n
}
