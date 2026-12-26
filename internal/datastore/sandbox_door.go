package datastore

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"entgo.io/ent/dialect"
	"entgo.io/ent/dialect/sql"
	"github.com/google/uuid"
	"github.com/pgvector/pgvector-go"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/embedding"
	"github.com/theimaginaryfoundation/what-iff/ent/memory"
	"github.com/theimaginaryfoundation/what-iff/ent/predicate"
	entsandboxdoor "github.com/theimaginaryfoundation/what-iff/ent/sandboxdoor"
	entsandboxdooritem "github.com/theimaginaryfoundation/what-iff/ent/sandboxdooritem"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
	"github.com/theimaginaryfoundation/what-iff/internal/i18n"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// The door of a sandboxed chat (ADR 0x067): the owner's rule for which account memories may come
// in, the memories waiting for the owner, those the rule held, and the owner's rulings. Every write locks the chat row
// and checks that the chat is still sandboxed (lockSandboxedTx).

var (
	// ErrSandboxDoorItemNotFound: the memory is no longer at this chat's door.
	ErrSandboxDoorItemNotFound = errors.New("sandbox door item not found")
	// ErrSandboxDoorStale: the memory was edited, archived or moved since the owner saw it.
	ErrSandboxDoorStale = errors.New("the memory changed since it was shown")
)

// GetSandboxDoor returns the door of userID's chat chatID, or nil when it has none.
func (d *Datastore) GetSandboxDoor(ctx context.Context, userID, chatID uuid.UUID) (*models.SandboxDoor, error) {
	door, err := sandboxDoorOf(ctx, d.dbClient.SandboxDoor, userID, chatID)
	if err != nil {
		d.logger.Error(i18n.T1("query.failed", "Entity", "sandbox door"), zap.Error(err))
	}
	return door, err
}

// sandboxDoorOf reads a door inside or outside a transaction; nil when there is none.
func sandboxDoorOf(ctx context.Context, c *ent.SandboxDoorClient, userID, chatID uuid.UUID) (*models.SandboxDoor, error) {
	row, err := c.Query().
		Where(entsandboxdoor.UserID(userID), entsandboxdoor.ChatID(chatID)).
		Only(ctx)
	if ent.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &models.SandboxDoor{Rule: row.Rule, Audience: row.Audience, Open: row.Open}, nil
}

// SaveSandboxDoor saves the door of userID's sandboxed chat chatID together with rulings the owner
// gave while setting it up, all or nothing: a door must not open without the answers its owner
// thought it had. A ruling on a memory that changed since it was shown fails with
// ErrSandboxDoorStale.
//
// With another rule or audience, what the old rule held is judged again, and what the owner let in
// waits for them again unless models.SandboxDoor.KeepsLetIn. What they kept out stays out.
func (d *Datastore) SaveSandboxDoor(ctx context.Context, userID uuid.UUID, chat *models.Chat, door models.SandboxDoor, rulings []models.SandboxDoorRuling) error {
	return d.inSandboxTx(ctx, userID, chat.ID, func(tx *ent.Tx) error {
		old, err := sandboxDoorOf(ctx, tx.SandboxDoor, userID, chat.ID)
		if err != nil {
			return err
		}
		if old != nil && !old.SameRule(door) {
			if err := reopenSandboxDoorItemsTx(ctx, tx, chat.ID, *old, door); err != nil {
				return err
			}
		}
		err = tx.SandboxDoor.Create().
			SetUserID(userID).
			SetChatID(chat.ID).
			SetRule(door.Rule).
			SetAudience(door.Audience).
			SetOpen(door.Open).
			OnConflictColumns(entsandboxdoor.FieldChatID).
			Update(func(u *ent.SandboxDoorUpsert) {
				u.UpdateRule()
				u.UpdateAudience()
				u.UpdateOpen()
				u.UpdateUpdatedAt()
			}).
			Exec(ctx)
		if err != nil {
			return err
		}
		for _, r := range rulings {
			if err := checkDoorMemoryTx(ctx, tx, userID, chat.PersonalityID, r.MemoryID, r.Content); err != nil {
				return err
			}
			private, err := tx.SandboxDoorItem.Query().
				Where(entsandboxdooritem.ChatID(chat.ID), entsandboxdooritem.MemoryID(r.MemoryID), entsandboxdooritem.Content(r.Content), entsandboxdooritem.Private(true)).
				Exist(ctx)
			if err != nil {
				return err
			}
			it := models.SandboxDoorItem{MemoryID: r.MemoryID, Content: r.Content, Private: r.Private || private, Status: ruled(r.Allow)}
			if err := writeDoorItemTx(ctx, tx, userID, chat.ID, it); err != nil {
				return err
			}
		}
		return nil
	})
}

// reopenSandboxDoorItemsTx undoes what stood at the door only because of the old rule or audience.
func reopenSandboxDoorItemsTx(ctx context.Context, tx *ent.Tx, chatID uuid.UUID, old, next models.SandboxDoor) error {
	_, err := tx.SandboxDoorItem.Delete().
		Where(entsandboxdooritem.ChatID(chatID), entsandboxdooritem.StatusEQ(entsandboxdooritem.StatusHeld)).
		Exec(ctx)
	if err != nil {
		return err
	}
	for _, private := range []bool{true, false} {
		if old.KeepsLetIn(next, private) {
			continue
		}
		err := tx.SandboxDoorItem.Update().
			Where(entsandboxdooritem.ChatID(chatID), entsandboxdooritem.StatusEQ(entsandboxdooritem.StatusLetIn), entsandboxdooritem.Private(private)).
			SetStatus(entsandboxdooritem.StatusWaiting).
			SetReason(models.SandboxDoorLapsedReason).
			ClearDecidedAt().
			Exec(ctx)
		if err != nil {
			return err
		}
	}
	return nil
}

// ListSandboxDoorItems returns what stands at the door of userID's chat chatID: what waits, then the
// owner's rulings, then what the rule held, newest first in each. A memory that was archived, or folded
// into another by a merge, is left out: the other one has its place by then (carrySandboxDoorAnswersTx).
func (d *Datastore) ListSandboxDoorItems(ctx context.Context, userID, chatID uuid.UUID) ([]models.SandboxDoorItem, error) {
	rows, err := d.dbClient.SandboxDoorItem.Query().
		Where(entsandboxdooritem.UserID(userID), entsandboxdooritem.ChatID(chatID), ofLiveMemory()).
		Order(ent.Desc(entsandboxdooritem.FieldUpdatedAt), ent.Asc(entsandboxdooritem.FieldID)).
		All(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("query.failed", "Entity", "sandbox door items"), zap.Error(err))
		return nil, err
	}
	waiting, decided, held := []models.SandboxDoorItem{}, []models.SandboxDoorItem{}, []models.SandboxDoorItem{}
	for _, r := range rows {
		switch it := toSandboxDoorItem(r); {
		case it.Status.Ruled():
			decided = append(decided, it)
		case it.Status == models.SandboxDoorHeld:
			held = append(held, it)
		default:
			waiting = append(waiting, it)
		}
	}
	return slices.Concat(waiting, decided, held), nil
}

// ofLiveMemory matches the items whose memory is still active.
func ofLiveMemory() predicate.SandboxDoorItem {
	return entsandboxdooritem.HasMemoryWith(memory.StatusEQ(memory.StatusActive))
}

// AddSandboxDoorItems remembers what door did not let in: items that wait for the owner, and items the
// rule held. It returns those that began to wait now. One that stands at the door with the same text is
// left as it is; one the owner ruled on before it was edited waits again. At most
// models.MaxSandboxDoorWaiting wait at once; past it they are held. What the owner withheld never
// becomes held: that ends with the rule, and their no does not. When door is no longer the chat's,
// nothing is remembered: the items were judged by a rule that is gone. Nor is a memory that says
// something else by now, or was deleted.
func (d *Datastore) AddSandboxDoorItems(ctx context.Context, userID, chatID uuid.UUID, door models.SandboxDoor, items []models.SandboxDoorItem) ([]models.SandboxDoorItem, error) {
	var out []models.SandboxDoorItem
	err := d.inSandboxTx(ctx, userID, chatID, func(tx *ent.Tx) error {
		now, err := sandboxDoorOf(ctx, tx.SandboxDoor, userID, chatID)
		if err != nil || !now.Usable() || !now.SameRule(door) {
			return err
		}
		waiting, err := tx.SandboxDoorItem.Query().
			Where(entsandboxdooritem.ChatID(chatID), entsandboxdooritem.StatusEQ(entsandboxdooritem.StatusWaiting), ofLiveMemory()).
			Count(ctx)
		if err != nil {
			return err
		}
		texts, err := lockMemoryTextsTx(ctx, tx, userID, items)
		if err != nil {
			return err
		}
		for _, it := range items {
			if text, live := texts[it.MemoryID]; !live || text != it.Content {
				continue
			}
			at := []predicate.SandboxDoorItem{entsandboxdooritem.ChatID(chatID), entsandboxdooritem.MemoryID(it.MemoryID)}
			had, err := tx.SandboxDoorItem.Query().Where(at...).Only(ctx)
			if err != nil && !ent.IsNotFound(err) {
				return err
			}
			if had != nil && had.Content == it.Content {
				continue
			}
			waited := had != nil && had.Status == entsandboxdooritem.StatusWaiting
			keptOut := had != nil && had.Status == entsandboxdooritem.StatusKeptOut
			ask := it.Status != models.SandboxDoorHeld
			switch full := waiting >= models.MaxSandboxDoorWaiting; {
			case waited: // for the owner's word about the new text now, whatever the rule says of it
				it.Status = models.SandboxDoorWaiting
			case keptOut && (!ask || full):
				continue
			case ask && !full:
				it.Status = models.SandboxDoorWaiting
				waiting++
			default:
				it.Status = models.SandboxDoorHeld
			}
			if err := writeDoorItemTx(ctx, tx, userID, chatID, it); err != nil {
				return err
			}
			if !ask || it.Status != models.SandboxDoorWaiting {
				continue
			}
			row, err := tx.SandboxDoorItem.Query().Where(at...).Only(ctx)
			if err != nil {
				return err
			}
			out = append(out, toSandboxDoorItem(row))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// lockRowsForShare keeps the selected rows as they are until the transaction ends. Whoever writes at a
// door reads the memories with it first: then a merge, which locks them too before it writes at the
// door, has either finished or not begun.
func lockRowsForShare(s *sql.Selector) {
	if s.Dialect() == dialect.Postgres {
		s.ForShare()
	}
}

// lockMemoryTextsTx returns what the active memories of userID that items are about say, and keeps them
// that way.
func lockMemoryTextsTx(ctx context.Context, tx *ent.Tx, userID uuid.UUID, items []models.SandboxDoorItem) (map[uuid.UUID]string, error) {
	ids := make([]uuid.UUID, len(items))
	for i, it := range items {
		ids[i] = it.MemoryID
	}
	query := tx.Memory.Query().
		Where(memory.IDIn(ids...), memory.HasOwnerWith(user.ID(userID)), memory.StatusEQ(memory.StatusActive)).
		Order(ent.Asc(memory.FieldID))
	query.Modify(lockRowsForShare)
	rows, err := query.All(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]string, len(rows))
	for _, m := range rows {
		out[m.ID] = m.Content
	}
	return out, nil
}

// RuleSandboxDoorItem records the owner's answer about one memory at chat's door. seen is the text they
// were shown. When the memory says something else by now, the answer is refused with
// ErrSandboxDoorStale, and the memory waits with its new text, or leaves the door if it is gone.
func (d *Datastore) RuleSandboxDoorItem(ctx context.Context, userID uuid.UUID, chat *models.Chat, itemID uuid.UUID, seen string, allow bool) (*models.SandboxDoorItem, error) {
	var out models.SandboxDoorItem
	stale := false
	err := d.inSandboxTx(ctx, userID, chat.ID, func(tx *ent.Tx) error {
		row, err := tx.SandboxDoorItem.Query().
			Where(entsandboxdooritem.ID(itemID), entsandboxdooritem.UserID(userID), entsandboxdooritem.ChatID(chat.ID)).
			Only(ctx)
		if ent.IsNotFound(err) {
			return ErrSandboxDoorItemNotFound
		}
		if err != nil {
			return err
		}
		query := tx.Memory.Query().Where(memory.ID(row.MemoryID), doorMemory(userID, chat.PersonalityID))
		query.Modify(lockRowsForShare)
		now, err := query.Only(ctx)
		if ent.IsNotFound(err) {
			stale = true
			return tx.SandboxDoorItem.DeleteOne(row).Exec(ctx)
		}
		if err != nil {
			return err
		}
		if now.Content != seen {
			stale = true
			// Nobody judged the new text, and no answer counts as private.
			return row.Update().
				SetContent(now.Content).
				SetReason(models.SandboxDoorRewordedReason).
				SetPrivate(true).
				SetStatus(entsandboxdooritem.StatusWaiting).
				ClearDecidedAt().
				Exec(ctx)
		}
		row, err = row.Update().
			SetContent(now.Content).
			SetStatus(entsandboxdooritem.Status(ruled(allow))).
			SetDecidedAt(time.Now()).
			Save(ctx)
		if err != nil {
			return err
		}
		out = toSandboxDoorItem(row)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if stale {
		return nil, ErrSandboxDoorStale
	}
	return &out, nil
}

// DeleteSandboxDoorItem forgets a memory at the door, or a ruling: the rule decides about it again.
func (d *Datastore) DeleteSandboxDoorItem(ctx context.Context, userID, chatID, itemID uuid.UUID) error {
	n, err := d.dbClient.SandboxDoorItem.Delete().
		Where(entsandboxdooritem.ID(itemID), entsandboxdooritem.UserID(userID), entsandboxdooritem.ChatID(chatID)).
		Exec(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("delete.failed", "Entity", "sandbox door item"), zap.Error(err))
		return err
	}
	if n == 0 {
		return ErrSandboxDoorItemNotFound
	}
	return nil
}

// doorMemory is what a door of userID's chat with personalityID may ever look at: the account's active
// memories an ordinary chat of that personality can read, without any chat's own.
func doorMemory(userID, personalityID uuid.UUID) predicate.Memory {
	return memory.And(memory.HasOwnerWith(user.ID(userID)), memory.StatusEQ(memory.StatusActive), accountMemoryReadable(personalityID))
}

// SearchAccountMemories returns the active account memories nearest queryEmbedding, as an ordinary
// chat of personalityID would find them, without any chat's own. It reads past the sandbox wall:
// only the door may call it, and nothing it returns may reach a chat unjudged.
func (d *Datastore) SearchAccountMemories(ctx context.Context, userID, personalityID uuid.UUID, queryEmbedding []float32, limit int) ([]*models.Memory, error) {
	vec := pgvector.NewVector(queryEmbedding).String()
	rows, err := d.dbClient.Embedding.Query().
		Where(embedding.HasMemoryWith(doorMemory(userID, personalityID))).
		Where(func(s *sql.Selector) {
			s.Where(sql.ExprP(fmt.Sprintf("embedding <-> '%s' <= %f", vec, MemoryRelevanceThreshold)))
		}).
		Order(func(s *sql.Selector) { s.OrderExpr(sql.Expr(fmt.Sprintf("embedding <-> '%s'", vec))) }).
		Limit(limit).
		WithMemory().
		All(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("query.failed", "Entity", "embeddings"), zap.Error(err))
		return nil, err
	}
	out := make([]*models.Memory, 0, len(rows))
	for _, r := range rows {
		out = append(out, toMemoryModel(r.Edges.Memory))
	}
	return out, nil
}

// ListAccountMemoriesForDoor returns up to limit of the memories a door may look at, most recently
// updated first: what the owner tries a rule on. With ids, only those.
func (d *Datastore) ListAccountMemoriesForDoor(ctx context.Context, userID, personalityID uuid.UUID, limit int, ids ...uuid.UUID) ([]*models.Memory, error) {
	query := d.dbClient.Memory.Query().
		Where(doorMemory(userID, personalityID)).
		Order(ent.Desc(memory.FieldUpdatedAt), ent.Asc(memory.FieldID)).
		Limit(limit)
	if len(ids) > 0 {
		query = query.Where(memory.IDIn(ids...))
	}
	rows, err := query.All(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("query.failed", "Entity", "memories"), zap.Error(err))
		return nil, err
	}
	out := make([]*models.Memory, 0, len(rows))
	for _, r := range rows {
		out = append(out, toMemoryModel(r))
	}
	return out, nil
}

// inSandboxTx runs fn in a transaction that holds the lock on userID's sandboxed chat chatID.
func (d *Datastore) inSandboxTx(ctx context.Context, userID, chatID uuid.UUID, fn func(tx *ent.Tx) error) error {
	return d.inTx(ctx, func(tx *ent.Tx) error {
		if err := lockSandboxedTx(ctx, tx, userID, chatID); err != nil {
			return err
		}
		return fn(tx)
	})
}

// checkDoorMemoryTx checks that memoryID is a memory the door may look at, still saying what the owner
// was shown.
func checkDoorMemoryTx(ctx context.Context, tx *ent.Tx, userID, personalityID, memoryID uuid.UUID, seen string) error {
	query := tx.Memory.Query().Where(memory.ID(memoryID), doorMemory(userID, personalityID))
	query.Modify(lockRowsForShare)
	row, err := query.Only(ctx)
	if ent.IsNotFound(err) {
		return ErrSandboxDoorStale
	}
	if err != nil {
		return err
	}
	if row.Content != seen {
		return ErrSandboxDoorStale
	}
	return nil
}

func writeDoorItemTx(ctx context.Context, tx *ent.Tx, userID, chatID uuid.UUID, it models.SandboxDoorItem) error {
	create := tx.SandboxDoorItem.Create().
		SetUserID(userID).
		SetChatID(chatID).
		SetMemoryID(it.MemoryID).
		SetContent(it.Content).
		SetReason(it.Reason).
		SetPrivate(it.Private).
		SetStatus(entsandboxdooritem.Status(it.Status))
	if it.Status.Ruled() {
		create.SetDecidedAt(time.Now())
	}
	return create.
		OnConflictColumns(entsandboxdooritem.FieldChatID, entsandboxdooritem.FieldMemoryID).
		Update(func(u *ent.SandboxDoorItemUpsert) {
			u.UpdateContent()
			u.UpdateReason()
			u.UpdatePrivate()
			u.UpdateStatus()
			u.UpdateDecidedAt()
			u.UpdateUpdatedAt()
		}).
		Exec(ctx)
}

// withheld matches the items the owner has not said yes to.
func withheld() predicate.SandboxDoorItem {
	return entsandboxdooritem.StatusIn(entsandboxdooritem.StatusWaiting, entsandboxdooritem.StatusKeptOut)
}

// carrySandboxDoorAnswersTx keeps what the owner withheld withheld when a merge folds it into another
// memory. The survivor gets the absorbed memory's place at the door, with the old text: it is judged
// again as it reads now, and does not come in without the owner's yes.
func carrySandboxDoorAnswersTx(ctx context.Context, tx *ent.Tx, survivorID uuid.UUID, absorbedIDs []uuid.UUID) error {
	if len(absorbedIDs) == 0 {
		return nil
	}
	rows, err := tx.SandboxDoorItem.Query().
		Where(entsandboxdooritem.MemoryIDIn(absorbedIDs...), withheld()).
		Order(ent.Desc(entsandboxdooritem.FieldStatus)). // waiting first, so that a "keep out" is written last
		All(ctx)
	if err != nil {
		return err
	}
	for _, row := range rows {
		kept, err := tx.SandboxDoorItem.Query().
			Where(entsandboxdooritem.ChatID(row.ChatID), entsandboxdooritem.MemoryID(survivorID), entsandboxdooritem.StatusEQ(entsandboxdooritem.StatusKeptOut)).
			Exist(ctx)
		if err != nil {
			return err
		}
		if kept {
			continue
		}
		it := toSandboxDoorItem(row)
		it.MemoryID = survivorID
		if err := writeDoorItemTx(ctx, tx, row.UserID, row.ChatID, it); err != nil {
			return err
		}
	}
	return nil
}

// deleteSandboxDoorTx removes chatID's door and everything at it.
func deleteSandboxDoorTx(ctx context.Context, tx *ent.Tx, chatID uuid.UUID) error {
	if _, err := tx.SandboxDoorItem.Delete().Where(entsandboxdooritem.ChatID(chatID)).Exec(ctx); err != nil {
		return err
	}
	_, err := tx.SandboxDoor.Delete().Where(entsandboxdoor.ChatID(chatID)).Exec(ctx)
	return err
}

func ruled(allow bool) models.SandboxDoorStatus {
	if allow {
		return models.SandboxDoorLetIn
	}
	return models.SandboxDoorKeptOut
}

func toSandboxDoorItem(r *ent.SandboxDoorItem) models.SandboxDoorItem {
	return models.SandboxDoorItem{
		ID: r.ID, MemoryID: r.MemoryID, Content: r.Content, Reason: r.Reason, Private: r.Private,
		Status: models.SandboxDoorStatus(r.Status), DecidedAt: r.DecidedAt, CreatedAt: r.CreatedAt,
	}
}
