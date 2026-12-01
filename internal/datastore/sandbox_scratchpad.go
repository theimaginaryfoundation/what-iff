package datastore

import (
	"context"
	"errors"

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
// ("" when it has none yet, or the chat is not userID's).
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
	chat, err := tx.Chat.Query().
		Where(entchat.ID(chatID), entchat.HasOwnerWith(user.ID(userID))).
		Select(entchat.FieldID, entchat.FieldContextScope).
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
	owned, err := tx.Personality.Query().
		Where(personality.ID(personalityID), personality.HasUserWith(user.ID(userID))).
		Exist(ctx)
	if err != nil {
		return err
	}
	if !owned {
		return ErrPersonalityNotFound
	}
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
