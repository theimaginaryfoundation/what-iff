package datastore

import (
	"context"
	"errors"
	"unicode/utf8"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/ent"
	entchat "github.com/theimaginaryfoundation/what-iff/ent/chat"
	entchatgroup "github.com/theimaginaryfoundation/what-iff/ent/chatgroup"
	entchatgroupscratchpad "github.com/theimaginaryfoundation/what-iff/ent/chatgroupscratchpad"
	"github.com/theimaginaryfoundation/what-iff/ent/personality"
	entsandboxscratchpad "github.com/theimaginaryfoundation/what-iff/ent/sandboxscratchpad"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
	"github.com/theimaginaryfoundation/what-iff/internal/i18n"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// A sandboxed chat keeps its own scratchpad for each personality it runs as (SandboxScratchpad),
// instead of the personality's own, which every chat of the personality shares. The chats of a shared
// sandbox keep one together (ChatGroupScratchpad, ADR 0x069); sandboxPad tells the two apart, and
// everything below goes through it. GetChat fills models.Chat.Scratchpad from it;
// UpdateChatScratchpad routes a write to it.

// ErrChatNotSandboxed is returned for a sandbox-scratchpad write to a chat that is not (or is no
// longer) sandboxed: the write is refused rather than redirected to the personality's scratchpad,
// so nothing written for a sandbox reaches the personality's other chats.
var ErrChatNotSandboxed = errors.New("chat is not sandboxed")

// sandboxPad names the scratchpad a personality keeps in a sandbox: the chat's own, or the one its
// shared sandbox keeps.
type sandboxPad struct {
	userID, chatID, personalityID uuid.UUID
	// sharedID is the shared sandbox the chat is in; uuid.Nil for a chat on its own.
	sharedID uuid.UUID
}

// sandboxPadOf finds the scratchpad personalityID keeps for userID's sandboxed chat chatID. client is
// a transaction's (tx.Client()) or the datastore's.
func sandboxPadOf(ctx context.Context, client *ent.Client, userID, chatID, personalityID uuid.UUID) (sandboxPad, error) {
	pad := sandboxPad{userID: userID, chatID: chatID, personalityID: personalityID}
	sharedID, err := client.ChatGroup.Query().
		Where(
			entchatgroup.UserID(userID),
			entchatgroup.ContextScopeEQ(entchatgroup.ContextScopeSandbox),
			entchatgroup.HasChatsWith(entchat.ID(chatID)),
		).
		OnlyID(ctx)
	if err != nil && !ent.IsNotFound(err) {
		return sandboxPad{}, err
	}
	pad.sharedID = sharedID
	return pad, nil
}

// read returns the scratchpad's content, "" when there is none yet. Rows carry their owner's user_id
// and the query filters on it, so another account's sandbox reads as "" too.
func (p sandboxPad) read(ctx context.Context, client *ent.Client) (string, error) {
	var content string
	var err error
	if p.sharedID != uuid.Nil {
		var row *ent.ChatGroupScratchpad
		row, err = client.ChatGroupScratchpad.Query().
			Where(
				entchatgroupscratchpad.UserID(p.userID),
				entchatgroupscratchpad.GroupID(p.sharedID),
				entchatgroupscratchpad.PersonalityID(p.personalityID),
			).
			Only(ctx)
		if err == nil {
			content = row.Content
		}
	} else {
		var row *ent.SandboxScratchpad
		row, err = client.SandboxScratchpad.Query().
			Where(
				entsandboxscratchpad.UserID(p.userID),
				entsandboxscratchpad.ChatID(p.chatID),
				entsandboxscratchpad.PersonalityID(p.personalityID),
			).
			Only(ctx)
		if err == nil {
			content = row.Content
		}
	}
	if err != nil && !ent.IsNotFound(err) {
		return "", err
	}
	return content, nil
}

// writeTx saves the scratchpad's content. The caller holds off other writes to it: through
// lockSandboxPadTx, or because it locked the shared sandbox it is deleting or just created the chat.
func (p sandboxPad) writeTx(ctx context.Context, tx *ent.Tx, content string) error {
	if p.sharedID != uuid.Nil {
		return tx.ChatGroupScratchpad.Create().
			SetUserID(p.userID).
			SetGroupID(p.sharedID).
			SetPersonalityID(p.personalityID).
			SetContent(content).
			OnConflictColumns(entchatgroupscratchpad.FieldGroupID, entchatgroupscratchpad.FieldPersonalityID).
			Update(func(u *ent.ChatGroupScratchpadUpsert) {
				u.UpdateContent()
				u.UpdateUpdatedAt()
			}).
			Exec(ctx)
	}
	return tx.SandboxScratchpad.Create().
		SetUserID(p.userID).
		SetChatID(p.chatID).
		SetPersonalityID(p.personalityID).
		SetContent(content).
		OnConflictColumns(entsandboxscratchpad.FieldChatID, entsandboxscratchpad.FieldPersonalityID).
		Update(func(u *ent.SandboxScratchpadUpsert) {
			u.UpdateContent()
			u.UpdateUpdatedAt()
		}).
		Exec(ctx)
}

// GetSandboxScratchpad returns the scratchpad personalityID keeps for userID's sandboxed chat chatID
// ("" when there is none yet): the chat's own, or its shared sandbox's.
func (d *Datastore) GetSandboxScratchpad(ctx context.Context, userID, chatID, personalityID uuid.UUID) (string, error) {
	pad, err := sandboxPadOf(ctx, d.dbClient, userID, chatID, personalityID)
	if err != nil {
		return "", err
	}
	return pad.read(ctx, d.dbClient)
}

// UpdateSandboxScratchpad saves the scratchpad personalityID keeps for userID's chat chatID: the chat's
// own, or its shared sandbox's, which every chat in there then reads. The chat must still be sandboxed
// (ErrChatNotSandboxed otherwise, say after it left the sandbox while a checkpoint ran) and both it and
// the personality must be userID's.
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

// EditSandboxScratchpad is UpdateSandboxScratchpad for text edited from base, the scratchpad as the
// editor last read it. Notes appended since are kept after the edit, as a checkpoint rewrite keeps
// them. When the scratchpad was changed in any other way it answers ErrScratchpadChanged and saves
// nothing: another chat of a shared sandbox may have written it, and the editor hasn't seen that.
func (d *Datastore) EditSandboxScratchpad(ctx context.Context, userID, chatID, personalityID uuid.UUID, base, edited string) error {
	_, err := d.inSandboxScratchpadTx(ctx, userID, chatID, personalityID, func(_ sandboxPad, stored string) (string, error) {
		if _, ok := notesAddedSince(stored, base); !ok && stored != edited {
			return "", ErrScratchpadChanged
		}
		if stored == edited {
			return stored, nil
		}
		return rewrittenKeepingLateNotes(stored, base, edited), nil
	})
	return err
}

// upsertSandboxScratchpadTx checks ownership and the sandbox inside tx, then writes the scratchpad.
func upsertSandboxScratchpadTx(ctx context.Context, tx *ent.Tx, userID, chatID, personalityID uuid.UUID, content string) error {
	pad, err := lockSandboxPadTx(ctx, tx, userID, chatID, personalityID)
	if err != nil {
		return err
	}
	return pad.writeTx(ctx, tx, content)
}

// lockSandboxPadTx finds the scratchpad personalityID keeps for userID's chat chatID and holds every
// other write to it off for the rest of tx, after checking that the chat is still sandboxed and that
// personalityID is userID's. The lock is on the chat's row, and for a shared scratchpad on the shared
// sandbox's too, so it works before the scratchpad has a row to lock.
//
// The shared sandbox's row is locked before the chat's, the order DeleteChatGroup uses. The chat may
// lose its shared sandbox while this waits (it was deleted, or the chat left) or gain one (it was made
// from the chat), so which scratchpad it is gets settled only once the chat's row is held.
func lockSandboxPadTx(ctx context.Context, tx *ent.Tx, userID, chatID, personalityID uuid.UUID) (sandboxPad, error) {
	pad, err := sandboxPadOf(ctx, tx.Client(), userID, chatID, personalityID)
	if err != nil {
		return sandboxPad{}, err
	}
	if pad.sharedID != uuid.Nil {
		if _, err := tx.ChatGroup.Query().
			Where(entchatgroup.ID(pad.sharedID)).
			Select(entchatgroup.FieldID).
			Modify(lockRowForUpdate).
			Only(ctx); err != nil && !ent.IsNotFound(err) {
			return sandboxPad{}, err
		}
	}
	chat, err := tx.Chat.Query().
		Where(entchat.ID(chatID), entchat.HasOwnerWith(user.ID(userID))).
		Select(entchat.FieldID, entchat.FieldContextScope, entchat.FieldGroupID).
		Modify(lockRowForUpdate).
		Only(ctx)
	if ent.IsNotFound(err) {
		return sandboxPad{}, ErrChatNotFound
	}
	if err != nil {
		return sandboxPad{}, err
	}
	if models.ContextScope(chat.ContextScope) != models.ContextScopeSandbox {
		return sandboxPad{}, ErrChatNotSandboxed
	}
	if before := pad.sharedID; chat.GroupID == nil || *chat.GroupID != before {
		if pad, err = sandboxPadOf(ctx, tx.Client(), userID, chatID, personalityID); err != nil {
			return sandboxPad{}, err
		}
		// Made from the chat a moment ago. Taken in the other order here, so against someone deleting it
		// in that same moment the database ends one of the two with an error, and nothing is lost.
		if pad.sharedID != uuid.Nil {
			if _, err := lockOwnedChatGroupTx(ctx, tx, userID, pad.sharedID); err != nil {
				return sandboxPad{}, err
			}
		}
	}
	owned, err := tx.Personality.Query().
		Where(personality.ID(personalityID), personality.HasUserWith(user.ID(userID))).
		Exist(ctx)
	if err != nil {
		return sandboxPad{}, err
	}
	if !owned {
		return sandboxPad{}, ErrPersonalityNotFound
	}
	return pad, nil
}

// AppendSandboxScratchpad appends note to the scratchpad personalityID keeps for userID's sandboxed
// chat chatID (the chat's own, or its shared sandbox's) and returns the result, as
// AppendPersonalityScratchpad does for a personality's own: maxChars (characters; <= 0 means no ceiling) bounds the result, and past it nothing is saved and
// the error wraps ErrScratchpadFull. ErrChatNotFound (the chat is not userID's),
// ErrChatNotSandboxed (it has left the sandbox) and ErrPersonalityNotFound (personalityID is not
// userID's) are expected outcomes for callers, not failures.
func (d *Datastore) AppendSandboxScratchpad(ctx context.Context, userID, chatID, personalityID uuid.UUID, note string, maxChars int) (string, error) {
	return d.inSandboxScratchpadTx(ctx, userID, chatID, personalityID, func(_ sandboxPad, stored string) (string, error) {
		updated := JoinScratchpadNote(stored, note)
		if maxChars > 0 && utf8.RuneCountInString(updated) > maxChars {
			return "", ErrScratchpadFull
		}
		return updated, nil
	})
}

// RewriteChatScratchpad saves a checkpoint rewrite of the scratchpad chat reads, generated from
// base (that scratchpad as read before the rewrite began), and returns what is stored now and what
// undoing the checkpoint goes back to. Notes appended while the rewrite was being generated are kept,
// as RewritePersonalityScratchpad keeps them: for a sandboxed chat in its sandbox's scratchpad,
// otherwise in the personality's.
//
// For a sandboxed chat replaced is the text this write found, so an undo keeps what other chats of a
// shared sandbox wrote between the reading of base and this write. For a personality's own scratchpad
// it is base.
//
// Another chat of a shared sandbox may have rewritten the scratchpad meanwhile. That rewrite then
// stays and this one is dropped: what this chat would have added is also in the summary and memories
// its checkpoint goes on to write, while this chat can't read the other's to put back what it wrote.
// replaced then equals saved: this checkpoint changed nothing, so it has nothing to undo.
func (d *Datastore) RewriteChatScratchpad(ctx context.Context, userID uuid.UUID, chat *models.Chat, base, rewritten string) (saved, replaced string, err error) {
	if chat.PersonalityID == uuid.Nil {
		return "", "", ErrPersonalityNotFound
	}
	if !chat.IsSandboxed() {
		p, err := d.RewritePersonalityScratchpad(ctx, userID, chat.PersonalityID, base, rewritten)
		if err != nil {
			return "", "", err
		}
		return p.Scratchpad, base, nil
	}
	saved, err = d.inSandboxScratchpadTx(ctx, userID, chat.ID, chat.PersonalityID, func(pad sandboxPad, stored string) (string, error) {
		replaced = stored
		if _, ok := notesAddedSince(stored, base); !ok && pad.sharedID != uuid.Nil {
			return stored, nil
		}
		return rewrittenKeepingLateNotes(stored, base, rewritten), nil
	})
	return saved, replaced, err
}

// inSandboxScratchpadTx reads the sandbox scratchpad under its lock, saves what next makes of it, and
// returns that. An error from next rolls back without saving.
func (d *Datastore) inSandboxScratchpadTx(ctx context.Context, userID, chatID, personalityID uuid.UUID, next func(pad sandboxPad, stored string) (string, error)) (string, error) {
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
	pad, err := lockSandboxPadTx(ctx, tx, userID, chatID, personalityID)
	if err != nil {
		return "", rollbackWith(tx, d.logger, err)
	}
	stored, err := pad.read(ctx, tx.Client())
	if err != nil {
		return "", rollbackWith(tx, d.logger, err)
	}
	updated, err := next(pad, stored)
	if err != nil {
		return "", rollbackWith(tx, d.logger, err)
	}
	if err := pad.writeTx(ctx, tx, updated); err != nil {
		return "", rollbackWith(tx, d.logger, err)
	}
	if err := tx.Commit(); err != nil {
		d.logger.Error(i18n.T("tx.commit_failed"), zap.Error(err))
		return "", err
	}
	return updated, nil
}

// UpdateChatScratchpad saves the scratchpad chat reads: its sandbox's when chat is sandboxed, otherwise
// its personality's own.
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

// deleteSandboxScratchpadsTx removes every scratchpad chatID keeps on its own; a chat leaving the
// sandbox reads its personality's scratchpad from then on and can never be sandboxed again. A shared
// sandbox's scratchpads stay, for the chats still in it.
func deleteSandboxScratchpadsTx(ctx context.Context, tx *ent.Tx, chatID uuid.UUID) error {
	_, err := tx.SandboxScratchpad.Delete().Where(entsandboxscratchpad.ChatID(chatID)).Exec(ctx)
	return err
}

// shareChatScratchpadsTx makes the scratchpads chatID keeps on its own those of the new shared sandbox
// groupID. The caller has locked the chat's row.
func shareChatScratchpadsTx(ctx context.Context, tx *ent.Tx, userID, chatID, groupID uuid.UUID) error {
	own, err := tx.SandboxScratchpad.Query().Where(entsandboxscratchpad.ChatID(chatID)).All(ctx)
	if err != nil {
		return err
	}
	for _, s := range own {
		shared := sandboxPad{userID: userID, chatID: chatID, personalityID: s.PersonalityID, sharedID: groupID}
		if err := shared.writeTx(ctx, tx, s.Content); err != nil {
			return err
		}
	}
	return deleteSandboxScratchpadsTx(ctx, tx, chatID)
}

// copySharedScratchpadsToChatsTx gives every chat of the shared sandbox groupID its own copy of the
// shared scratchpads, for the chats to go on with on their own. The caller has locked the group's row.
func copySharedScratchpadsToChatsTx(ctx context.Context, tx *ent.Tx, userID, groupID uuid.UUID) error {
	shared, err := tx.ChatGroupScratchpad.Query().
		Where(entchatgroupscratchpad.GroupID(groupID), entchatgroupscratchpad.ContentNEQ("")).
		All(ctx)
	if err != nil || len(shared) == 0 {
		return err
	}
	// Locked, so a chat leaving the sandbox at this moment gets either its copies before it leaves
	// (which deletes them) or none.
	chats, err := tx.Chat.Query().
		Where(entchat.GroupID(groupID), entchat.ContextScopeEQ(entchat.ContextScopeSandbox)).
		Order(ent.Asc(entchat.FieldID)).
		Select(entchat.FieldID).
		Modify(lockRowForUpdate).
		All(ctx)
	if err != nil {
		return err
	}
	for _, chat := range chats {
		for _, s := range shared {
			own := sandboxPad{userID: userID, chatID: chat.ID, personalityID: s.PersonalityID}
			if err := own.writeTx(ctx, tx, s.Content); err != nil {
				return err
			}
		}
	}
	return nil
}
