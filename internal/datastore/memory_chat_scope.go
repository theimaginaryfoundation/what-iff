package datastore

import (
	"context"

	"github.com/google/uuid"

	entchat "github.com/theimaginaryfoundation/what-iff/ent/chat"
	"github.com/theimaginaryfoundation/what-iff/ent/memory"
	"github.com/theimaginaryfoundation/what-iff/ent/predicate"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// memoryOfChat matches the memories that belong to chatID in the sandbox sense: created in it AND
// scoped to it (Chat, or its checkpoint Summary). The chat edge alone is provenance: a User-scoped
// memory created in the chat is the account's, and a sandbox may neither read nor rewrite it.
func memoryOfChat(chatID uuid.UUID) predicate.Memory {
	return memory.And(
		memory.HasChatWith(entchat.ID(chatID)),
		memory.ScopeIn(memory.ScopeChat, memory.ScopeSummary),
	)
}

// MemoryIDsCreatedInChat returns which of ids are owner-scoped, still active and belong to chatID:
// its Chat-scoped memories and its own checkpoint summary. A User-scoped memory keeps the chat it
// was created in as provenance, but it is the account's, so it does not count. It backs
// re-filtering of memory context persisted on earlier turns of a sandboxed chat: only memories of
// the chat itself may be replayed there, and not once archived (ADR 0x036).
func (d *Datastore) MemoryIDsCreatedInChat(ctx context.Context, userID, chatID uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]struct{}, error) {
	out := map[uuid.UUID]struct{}{}
	if len(ids) == 0 {
		return out, nil
	}
	found, err := d.dbClient.Memory.Query().
		Where(
			memory.IDIn(ids...),
			memory.HasOwnerWith(user.ID(userID)),
			memory.StatusEQ(memory.StatusActive),
			memoryOfChat(chatID),
		).
		IDs(ctx)
	if err != nil {
		return out, err
	}
	for _, id := range found {
		out[id] = struct{}{}
	}
	return out, nil
}

// ActiveMemoryIDs returns which of ids are the user's memories and still active. It backs the
// re-check of memory context replayed from earlier turns of an ordinary chat, so a memory archived
// since (by an agent, a merge or the user) is not shown again (ADR 0x036).
func (d *Datastore) ActiveMemoryIDs(ctx context.Context, userID uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]struct{}, error) {
	out := map[uuid.UUID]struct{}{}
	if len(ids) == 0 {
		return out, nil
	}
	found, err := d.dbClient.Memory.Query().
		Where(
			memory.IDIn(ids...),
			memory.HasOwnerWith(user.ID(userID)),
			memory.StatusEQ(memory.StatusActive),
		).
		IDs(ctx)
	if err != nil {
		return out, err
	}
	for _, id := range found {
		out[id] = struct{}{}
	}
	return out, nil
}

// ActiveMemories returns those of ids that are the user's memories and still active, as they are
// now (no edges). The checkpoint's merge step reads its candidates again with it before folding.
func (d *Datastore) ActiveMemories(ctx context.Context, userID uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]*models.Memory, error) {
	rows, err := d.dbClient.Memory.Query().
		Where(
			memory.IDIn(ids...),
			memory.HasOwnerWith(user.ID(userID)),
			memory.StatusEQ(memory.StatusActive),
		).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]*models.Memory, len(rows))
	for _, row := range rows {
		out[row.ID] = toMemoryModel(row)
	}
	return out, nil
}
