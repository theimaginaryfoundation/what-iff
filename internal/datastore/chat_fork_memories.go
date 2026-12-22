package datastore

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/ent"
	entchat "github.com/theimaginaryfoundation/what-iff/ent/chat"
	"github.com/theimaginaryfoundation/what-iff/ent/chatmessage"
	entcompaction "github.com/theimaginaryfoundation/what-iff/ent/compactionevent"
	entembedding "github.com/theimaginaryfoundation/what-iff/ent/embedding"
	entmemory "github.com/theimaginaryfoundation/what-iff/ent/memory"
)

// copyForkThreadMemories gives the branch its own copies of the parent's thread memories that
// existed by the branch point (ADR 0x063). They are copies, not shared rows: a memory changes after
// it is written (merges, edits, archiving, re-confirmation, deletes), and a branch is a "what if",
// so neither thread may change the other's. Deleting the branch deletes its copies with it.
//
// Only live thread-scoped (Chat) memories are copied. User-scoped and personality-pinned memories
// already reach the branch, the thread's summary memory belongs to the parent's checkpoint log (the
// branch has its own context, see planForkContext), and inactive memories (merged away or archived)
// stay with the parent.
//
// Memories do not record the message they came from, so the cut is by time, against lastShared, the
// sent_at of the last message the branch shares:
//   - a memory a checkpoint created (listed in its compaction event's created_memories) is copied when
//     that checkpoint's boundary message was sent by lastShared, since checkpoints run after their
//     boundary turn and their memories are stamped later than it;
//   - any other memory (saved by an agent during a turn, or by the user) is copied when it was created
//     by lastShared.
//
// So a branch never remembers turns it does not have. Known limits: a memory created before the
// branch point but merged or edited later carries its later wording, and a memory an agent saved in
// the branch-point turn itself can land either side of the cut.
//
// Copies keep created_at and updated_at (recall ordering and later cuts behave as in the parent),
// get a fresh link group per parent group (so they do not cross-link with the parent's memories),
// and get the parent rows' stored embeddings, so nothing is re-embedded. It returns how many
// memories it copied.
func copyForkThreadMemories(ctx context.Context, tx *ent.Tx, userID, parentID, branchID uuid.UUID, lastShared time.Time) (int, error) {
	mems, err := tx.Memory.Query().
		Where(
			entmemory.OwnerID(userID),
			entmemory.HasChatWith(entchat.ID(parentID)),
			entmemory.ScopeEQ(entmemory.ScopeChat),
			entmemory.StatusEQ(entmemory.StatusActive),
		).
		Order(ent.Asc(entmemory.FieldCreatedAt), ent.Asc(entmemory.FieldID)).
		All(ctx)
	if err != nil || len(mems) == 0 {
		return 0, err
	}

	extractedAt, err := forkCheckpointMemoryBoundaries(ctx, tx, userID, parentID)
	if err != nil {
		return 0, err
	}
	keep := mems[:0]
	for _, m := range mems {
		at, fromCheckpoint := extractedAt[m.ID]
		if !fromCheckpoint {
			at = m.CreatedAt
		}
		if !at.After(lastShared) {
			keep = append(keep, m)
		}
	}
	mems = keep
	if len(mems) == 0 {
		return 0, nil
	}

	groups := map[uuid.UUID]uuid.UUID{}
	idMap := make(map[uuid.UUID]uuid.UUID, len(mems))
	for start := 0; start < len(mems); start += forkMessageBatchSize {
		batch := mems[start:min(start+forkMessageBatchSize, len(mems))]
		if err := tx.Memory.MapCreateBulk(batch, func(c *ent.MemoryCreate, i int) {
			m := batch[i]
			id := uuid.New()
			idMap[m.ID] = id
			c.SetID(id).
				SetOwnerID(userID).
				SetChatID(branchID).
				SetContent(m.Content).
				SetScope(m.Scope).
				SetType(m.Type).
				SetStatus(m.Status).
				SetConfidence(m.Confidence).
				SetProvenance(m.Provenance).
				SetNillableSourceSpeaker(m.SourceSpeaker).
				SetNillableSourcePlatform(m.SourcePlatform).
				SetStarred(m.Starred).
				SetNillablePinnedPersonalityID(m.PinnedPersonalityID).
				SetCreatedAt(m.CreatedAt).
				SetUpdatedAt(m.UpdatedAt)
			if m.ChainMetadata != nil {
				c.SetChainMetadata(m.ChainMetadata)
			}
			if m.LinkGroupID != nil {
				g, ok := groups[*m.LinkGroupID]
				if !ok {
					g = uuid.New()
					groups[*m.LinkGroupID] = g
				}
				c.SetLinkGroupID(g)
			}
		}).Exec(ctx); err != nil {
			return 0, err
		}
	}

	if err := copyForkMemoryEmbeddings(ctx, tx, idMap); err != nil {
		return 0, err
	}
	return len(mems), nil
}

// forkCheckpointMemoryBoundaries maps each memory a parent checkpoint created to the sent_at of that
// checkpoint's boundary message (the earliest, when several list it). A checkpoint whose boundary
// message is gone is left out, so its memories fall back to their creation time.
func forkCheckpointMemoryBoundaries(ctx context.Context, tx *ent.Tx, userID, parentID uuid.UUID) (map[uuid.UUID]time.Time, error) {
	events, err := tx.CompactionEvent.Query().
		Where(
			entcompaction.UserID(userID),
			entcompaction.ChatID(parentID),
			entcompaction.AssistantMessageIDNotNil(),
			entcompaction.CreatedMemoriesNotNil(),
		).
		Select(entcompaction.FieldAssistantMessageID, entcompaction.FieldCreatedMemories).
		All(ctx)
	if err != nil || len(events) == 0 {
		return nil, err
	}
	ids := make([]uuid.UUID, 0, len(events))
	for _, e := range events {
		ids = append(ids, *e.AssistantMessageID)
	}
	// Superseded boundaries count too: the memories were still drawn from turns up to that point.
	boundaries, err := tx.ChatMessage.Query().
		Where(chatmessage.IDIn(ids...), chatmessage.HasChatWith(entchat.ID(parentID))).
		Select(chatmessage.FieldSentAt).
		All(ctx)
	if err != nil {
		return nil, err
	}
	sentAt := make(map[uuid.UUID]time.Time, len(boundaries))
	for _, m := range boundaries {
		sentAt[m.ID] = m.SentAt
	}
	out := map[uuid.UUID]time.Time{}
	for _, e := range events {
		at, ok := sentAt[*e.AssistantMessageID]
		if !ok {
			continue
		}
		for _, cm := range e.CreatedMemories {
			if cm.MemoryID == nil {
				continue
			}
			if prev, seen := out[*cm.MemoryID]; !seen || at.Before(prev) {
				out[*cm.MemoryID] = at
			}
		}
	}
	return out, nil
}

// copyForkMemoryEmbeddings copies each parent memory's stored embedding rows onto its copy.
func copyForkMemoryEmbeddings(ctx context.Context, tx *ent.Tx, idMap map[uuid.UUID]uuid.UUID) error {
	parents := make([]uuid.UUID, 0, len(idMap))
	for id := range idMap {
		parents = append(parents, id)
	}
	for start := 0; start < len(parents); start += forkMessageBatchSize {
		batch := parents[start:min(start+forkMessageBatchSize, len(parents))]
		rows, err := tx.Embedding.Query().
			Where(entembedding.HasMemoryWith(entmemory.IDIn(batch...))).
			WithMemory(func(q *ent.MemoryQuery) { q.Select(entmemory.FieldID) }).
			All(ctx)
		if err != nil {
			return err
		}
		creates := make([]*ent.EmbeddingCreate, 0, len(rows))
		for _, r := range rows {
			if r.Edges.Memory == nil {
				continue
			}
			copyID, ok := idMap[r.Edges.Memory.ID]
			if !ok {
				continue
			}
			creates = append(creates, tx.Embedding.Create().SetEmbedding(r.Embedding).SetMemoryID(copyID))
		}
		if len(creates) > 0 {
			if err := tx.Embedding.CreateBulk(creates...).Exec(ctx); err != nil {
				return err
			}
		}
	}
	return nil
}
