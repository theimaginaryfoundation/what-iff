package datastore

import (
	"context"
	"strings"

	"github.com/google/uuid"

	"github.com/theimaginaryfoundation/what-iff/ent"
	entchatgroup "github.com/theimaginaryfoundation/what-iff/ent/chatgroup"
	entchatgroupscratchpad "github.com/theimaginaryfoundation/what-iff/ent/chatgroupscratchpad"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// importedChatGroupTx is userID's group for a folder or shared sandbox from an account export: the one
// it was exported from, when that is still in this account, else the one an earlier import made of
// it, else a new one. chatScope is the context scope of the chat being imported into it.
//
// It returns nil, leaving the chat in no group, when the archive contradicts itself (a chat that reads
// the account in a shared sandbox) and when the account has no room for another group.
func importedChatGroupTx(ctx context.Context, tx *ent.Tx, userID uuid.UUID, folder models.ImportFolder, chatScope models.ContextScope) (*ent.ChatGroup, error) {
	if !folder.ContextScope.Valid() || folder.ContextScope == models.ContextScopeSandbox && chatScope != models.ContextScopeSandbox {
		return nil, nil
	}
	hash := models.ConversationImportHash("folder:" + folder.ID.String())
	group, err := tx.ChatGroup.Query().
		Where(
			entchatgroup.UserID(userID),
			entchatgroup.Or(entchatgroup.ID(folder.ID), entchatgroup.ImportHash(hash)),
			entchatgroup.ContextScopeEQ(entchatgroup.ContextScope(folder.ContextScope)),
		).
		First(ctx)
	if !ent.IsNotFound(err) {
		return group, err
	}
	existing, err := tx.ChatGroup.Query().Where(entchatgroup.UserID(userID)).Count(ctx)
	if err != nil || existing >= models.MaxChatGroupsPerUser {
		return nil, err
	}
	name := []rune(strings.TrimSpace(folder.Name))
	if len(name) == 0 {
		name = []rune("Imported folder")
	}
	return tx.ChatGroup.Create().
		SetUserID(userID).
		SetName(string(name[:min(len(name), models.MaxChatGroupNameRunes)])).
		SetContextScope(entchatgroup.ContextScope(folder.ContextScope)).
		SetHidden(folder.Hidden).
		SetImportHash(hash).
		Save(ctx)
}

// importSandboxScratchpadsTx saves the scratchpads an imported sandboxed chat came with, by
// personality: for a chat in a shared sandbox (group) as that sandbox's, unless it has one already,
// which the first of its chats to be imported gave it or which is newer than the archive.
func importSandboxScratchpadsTx(ctx context.Context, tx *ent.Tx, userID, chatID uuid.UUID, group *ent.ChatGroup, scratchpads map[uuid.UUID]string) error {
	pad := sandboxPad{userID: userID, chatID: chatID}
	if group != nil && group.ContextScope == entchatgroup.ContextScopeSandbox {
		pad.sharedID = group.ID
	}
	for personalityID, content := range scratchpads {
		if content == "" {
			continue
		}
		pad.personalityID = personalityID
		if pad.sharedID != uuid.Nil {
			kept, err := tx.ChatGroupScratchpad.Query().
				Where(entchatgroupscratchpad.GroupID(pad.sharedID), entchatgroupscratchpad.PersonalityID(personalityID)).
				Exist(ctx)
			if err != nil {
				return err
			}
			if kept {
				continue
			}
		}
		if err := pad.writeTx(ctx, tx, content); err != nil {
			return err
		}
	}
	return nil
}
