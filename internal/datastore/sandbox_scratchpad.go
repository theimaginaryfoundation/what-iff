package datastore

import (
	"context"
	"errors"
	"unicode/utf8"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/ent"
	entchat "github.com/theimaginaryfoundation/what-iff/ent/chat"
	"github.com/theimaginaryfoundation/what-iff/ent/personality"
	entsandboxscratchpad "github.com/theimaginaryfoundation/what-iff/ent/sandboxscratchpad"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
	"github.com/theimaginaryfoundation/what-iff/internal/i18n"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// A sandboxed chat keeps its own scratchpad for each personality it runs as (SandboxScratchpad),
// instead of the personality's own, which every chat of the personality shares. GetChat fills
// models.Chat.Scratchpad from it; UpdateChatScratchpad routes a write to it.

// ErrChatNotSandboxed is returned for a sandbox-scratchpad write to a chat that is not (or is no
// longer) sandboxed: the write is refused rather than redirected to the personality's scratchpad,
// so nothing written for a sandbox reaches the personality's other chats.
var ErrChatNotSandboxed = errors.New("chat is not sandboxed")

// sandboxScratchpadTx is the scratchpad personalityID keeps in sandboxed chat chatID ("" when it
// has none yet).
func sandboxScratchpadTx(ctx context.Context, tx *ent.Tx, chatID, personalityID uuid.UUID) (string, error) {
	row, err := tx.SandboxScratchpad.Query().
		Where(entsandboxscratchpad.ChatID(chatID), entsandboxscratchpad.PersonalityID(personalityID)).
		Only(ctx)
	if ent.IsNotFound(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return row.Content, nil
}

// GetSandboxScratchpad returns the scratchpad personalityID keeps in userID's sandboxed chat chatID
// ("" when it has none yet). Rows carry the chat owner's user_id and the query filters on it, so
// another account's sandbox reads as "" too.
func (d *Datastore) GetSandboxScratchpad(ctx context.Context, userID, chatID, personalityID uuid.UUID) (string, error) {
	row, err := d.dbClient.SandboxScratchpad.Query().
		Where(
			entsandboxscratchpad.UserID(userID),
			entsandboxscratchpad.ChatID(chatID),
			entsandboxscratchpad.PersonalityID(personalityID),
		).
		Only(ctx)
	if ent.IsNotFound(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return row.Content, nil
}

// UpdateSandboxScratchpad saves the scratchpad personalityID keeps in userID's chat chatID. The
// chat must still be sandboxed (ErrChatNotSandboxed otherwise, say after it left the sandbox while
// a checkpoint ran) and both it and the personality must be userID's.
func (d *Datastore) UpdateSandboxScratchpad(ctx context.Context, userID, chatID, personalityID uuid.UUID, content string) error {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return err
	}
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()
	if err := upsertSandboxScratchpadTx(ctx, tx, userID, chatID, personalityID, content); err != nil {
		return rollbackWith(tx, d.logger, err)
	}
	if err := tx.Commit(); err != nil {
		d.logger.Error(i18n.T("tx.commit_failed"), zap.Error(err))
		return err
	}
	return nil
}

// upsertSandboxScratchpadTx checks ownership and the sandbox inside tx, then writes the row.
func upsertSandboxScratchpadTx(ctx context.Context, tx *ent.Tx, userID, chatID, personalityID uuid.UUID, content string) error {
	if err := lockSandboxChatTx(ctx, tx, userID, chatID, personalityID); err != nil {
		return err
	}
	return writeSandboxScratchpadTx(ctx, tx, userID, chatID, personalityID, content)
}

// lockSandboxChatTx locks userID's chat chatID for the rest of tx and checks that it is still
// sandboxed and that personalityID is userID's. Locking the chat row serializes every write to
// its sandbox scratchpads, the first one included, before any row exists to lock.
func lockSandboxChatTx(ctx context.Context, tx *ent.Tx, userID, chatID, personalityID uuid.UUID) error {
	if err := lockSandboxedTx(ctx, tx, userID, chatID); err != nil {
		return err
	}
	owned, err := tx.Personality.Query().
		Where(personality.ID(personalityID), personality.HasUserWith(user.ID(userID))).
		Exist(ctx)
	if err != nil {
		return err
	}
	if !owned {
		return ErrPersonalityNotFound
	}
	return nil
}

// lockSandboxedTx is lockSandboxChatTx for data of the sandbox itself, whoever it speaks as.
func lockSandboxedTx(ctx context.Context, tx *ent.Tx, userID, chatID uuid.UUID) error {
	chat, err := tx.Chat.Query().
		Where(entchat.ID(chatID), entchat.HasOwnerWith(user.ID(userID))).
		Select(entchat.FieldID, entchat.FieldContextScope).
		Modify(lockRowForNoKeyUpdate).
		Only(ctx)
	if ent.IsNotFound(err) {
		return ErrChatNotFound
	}
	if err != nil {
		return err
	}
	if models.ContextScope(chat.ContextScope) != models.ContextScopeSandbox {
		return ErrChatNotSandboxed
	}
	return nil
}

// writeSandboxScratchpadTx writes the row; the caller has run lockSandboxChatTx in tx.
func writeSandboxScratchpadTx(ctx context.Context, tx *ent.Tx, userID, chatID, personalityID uuid.UUID, content string) error {
	return tx.SandboxScratchpad.Create().
		SetUserID(userID).
		SetChatID(chatID).
		SetPersonalityID(personalityID).
		SetContent(content).
		OnConflictColumns(entsandboxscratchpad.FieldChatID, entsandboxscratchpad.FieldPersonalityID).
		Update(func(u *ent.SandboxScratchpadUpsert) {
			u.UpdateContent()
			u.UpdateUpdatedAt()
		}).
		Exec(ctx)
}

// AppendSandboxScratchpad appends note to the scratchpad personalityID keeps in userID's sandboxed
// chat chatID and returns the result, as AppendPersonalityScratchpad does for a personality's own:
// maxChars (characters; <= 0 means no ceiling) bounds the result, and past it nothing is saved and
// the error wraps ErrScratchpadFull. ErrChatNotFound (the chat is not userID's),
// ErrChatNotSandboxed (it has left the sandbox) and ErrPersonalityNotFound (personalityID is not
// userID's) are expected outcomes for callers, not failures.
func (d *Datastore) AppendSandboxScratchpad(ctx context.Context, userID, chatID, personalityID uuid.UUID, note string, maxChars int) (string, error) {
	return d.inSandboxScratchpadTx(ctx, userID, chatID, personalityID, func(stored string) (string, error) {
		updated := JoinScratchpadNote(stored, note)
		if maxChars > 0 && utf8.RuneCountInString(updated) > maxChars {
			return "", ErrScratchpadFull
		}
		return updated, nil
	})
}

// RewriteChatScratchpad saves a checkpoint rewrite of the scratchpad chat reads, generated from
// base (that scratchpad as read before the rewrite began), and returns what was saved. Notes
// appended while the rewrite was being generated are kept, as RewritePersonalityScratchpad keeps
// them: for a sandboxed chat in its own scratchpad, otherwise in the personality's.
func (d *Datastore) RewriteChatScratchpad(ctx context.Context, userID uuid.UUID, chat *models.Chat, base, rewritten string) (string, error) {
	if chat.PersonalityID == uuid.Nil {
		return "", ErrPersonalityNotFound
	}
	if !chat.IsSandboxed() {
		saved, err := d.RewritePersonalityScratchpad(ctx, userID, chat.PersonalityID, base, rewritten)
		if err != nil {
			return "", err
		}
		return saved.Scratchpad, nil
	}
	return d.inSandboxScratchpadTx(ctx, userID, chat.ID, chat.PersonalityID, func(stored string) (string, error) {
		return rewrittenKeepingLateNotes(stored, base, rewritten), nil
	})
}

// inSandboxScratchpadTx reads the sandbox scratchpad under the chat lock, saves next(stored), and
// returns it. An error from next rolls back without saving.
func (d *Datastore) inSandboxScratchpadTx(ctx context.Context, userID, chatID, personalityID uuid.UUID, next func(stored string) (string, error)) (string, error) {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return "", err
	}
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()
	if err := lockSandboxChatTx(ctx, tx, userID, chatID, personalityID); err != nil {
		return "", rollbackWith(tx, d.logger, err)
	}
	stored, err := sandboxScratchpadTx(ctx, tx, chatID, personalityID)
	if err != nil {
		return "", rollbackWith(tx, d.logger, err)
	}
	updated, err := next(stored)
	if err != nil {
		return "", rollbackWith(tx, d.logger, err)
	}
	if err := writeSandboxScratchpadTx(ctx, tx, userID, chatID, personalityID, updated); err != nil {
		return "", rollbackWith(tx, d.logger, err)
	}
	if err := tx.Commit(); err != nil {
		d.logger.Error(i18n.T("tx.commit_failed"), zap.Error(err))
		return "", err
	}
	return updated, nil
}

// UpdateChatScratchpad saves the scratchpad chat reads: its sandbox scratchpad when chat is
// sandboxed, otherwise its personality's own.
func (d *Datastore) UpdateChatScratchpad(ctx context.Context, userID uuid.UUID, chat *models.Chat, content string) error {
	if chat.PersonalityID == uuid.Nil {
		return ErrPersonalityNotFound
	}
	if chat.IsSandboxed() {
		return d.UpdateSandboxScratchpad(ctx, userID, chat.ID, chat.PersonalityID, content)
	}
	_, err := d.UpdatePersonalityScratchpad(ctx, userID, models.Personality{ID: chat.PersonalityID, Scratchpad: content})
	return err
}

// deleteSandboxScratchpadsTx removes every sandbox scratchpad of chatID; a chat leaving the sandbox
// reads its personality's scratchpad from then on and can never be sandboxed again.
func deleteSandboxScratchpadsTx(ctx context.Context, tx *ent.Tx, chatID uuid.UUID) error {
	_, err := tx.SandboxScratchpad.Delete().Where(entsandboxscratchpad.ChatID(chatID)).Exec(ctx)
	return err
}
