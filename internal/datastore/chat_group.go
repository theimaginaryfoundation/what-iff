package datastore

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/ent"
	entchat "github.com/theimaginaryfoundation/what-iff/ent/chat"
	entchatgroup "github.com/theimaginaryfoundation/what-iff/ent/chatgroup"
	"github.com/theimaginaryfoundation/what-iff/ent/predicate"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
	"github.com/theimaginaryfoundation/what-iff/internal/i18n"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// Folders and shared sandboxes (ChatGroup, ADR 0x069). A chat's own group is set through CreateChat
// and UpdateChat; this file holds the groups themselves and the rules those two apply.

func toChatGroupModel(g *ent.ChatGroup, counts models.ChatGroupCounts) *models.ChatGroup {
	return &models.ChatGroup{
		ID:              g.ID,
		Name:            g.Name,
		ContextScope:    models.ContextScope(g.ContextScope).OrDefault(),
		Hidden:          g.Hidden,
		ChatGroupCounts: counts,
		CreatedAt:       g.CreatedAt,
		UpdatedAt:       g.UpdatedAt,
	}
}

// normalizeChatGroupName trims name and checks its length.
func normalizeChatGroupName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", fmt.Errorf("%w: a folder needs a name", ErrInvalidRequestBody)
	}
	if utf8.RuneCountInString(name) > models.MaxChatGroupNameRunes {
		return "", fmt.Errorf("%w: a folder name can be at most %d characters", ErrInvalidRequestBody, models.MaxChatGroupNameRunes)
	}
	return name, nil
}

// ListChatGroups returns userID's folders and shared sandboxes by name, each with how many chats it
// holds. There are at most models.MaxChatGroupsPerUser, so the list is not paged.
func (d *Datastore) ListChatGroups(ctx context.Context, userID uuid.UUID) ([]*models.ChatGroup, error) {
	groups, err := d.dbClient.ChatGroup.Query().
		Where(entchatgroup.UserID(userID)).
		Order(ent.Asc(entchatgroup.FieldName), ent.Asc(entchatgroup.FieldCreatedAt), ent.Asc(entchatgroup.FieldID)).
		All(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("list.failed", "Entity", "chat groups"), zap.Error(err))
		return nil, err
	}
	counts, err := d.chatGroupCounts(ctx, userID, entchat.GroupIDNotNil())
	if err != nil {
		return nil, err
	}
	out := make([]*models.ChatGroup, len(groups))
	for i, g := range groups {
		out[i] = toChatGroupModel(g, counts[g.ID])
	}
	return out, nil
}

// chatGroupCounts is how many of userID's chats each of their groups holds, of the chats in the groups
// that which picks.
func (d *Datastore) chatGroupCounts(ctx context.Context, userID uuid.UUID, which predicate.Chat) (map[uuid.UUID]models.ChatGroupCounts, error) {
	var rows []struct {
		GroupID  uuid.UUID `json:"group_id"`
		Archived bool      `json:"archived"`
		Count    int       `json:"count"`
	}
	err := d.dbClient.Chat.Query().
		Where(entchat.HasOwnerWith(user.ID(userID)), which).
		GroupBy(entchat.FieldGroupID, entchat.FieldArchived).
		Aggregate(ent.Count()).
		Scan(ctx, &rows)
	if err != nil {
		d.logger.Error(i18n.T1("count.failed", "Entity", "chats"), zap.Error(err))
		return nil, err
	}
	counts := make(map[uuid.UUID]models.ChatGroupCounts, len(rows))
	for _, r := range rows {
		c := counts[r.GroupID]
		if r.Archived {
			c.ArchivedCount = r.Count
		} else {
			c.ThreadCount = r.Count
		}
		counts[r.GroupID] = c
	}
	return counts, nil
}

// CreateChatGroup makes a folder (ContextScope account, the default) or a shared sandbox (sandbox).
// The scope cannot change later: turning a folder into a sandbox would put chats that have read the
// account into one, and the reverse would open every chat of a sandbox at once.
func (d *Datastore) CreateChatGroup(ctx context.Context, userID uuid.UUID, group models.ChatGroup) (*models.ChatGroup, error) {
	name, err := normalizeChatGroupName(group.Name)
	if err != nil {
		return nil, err
	}
	scope := group.ContextScope.OrDefault()
	if !scope.Valid() {
		return nil, fmt.Errorf("%w: invalid context_scope: %s", ErrInvalidRequestBody, scope)
	}
	if err := d.checkChatGroupLimit(ctx, userID); err != nil {
		return nil, err
	}
	created, err := d.dbClient.ChatGroup.Create().
		SetUserID(userID).
		SetName(name).
		SetContextScope(entchatgroup.ContextScope(scope)).
		Save(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("create.failed", "Entity", "chat group"), zap.Error(err))
		return nil, err
	}
	return toChatGroupModel(created, models.ChatGroupCounts{}), nil
}

// checkChatGroupLimit answers ErrChatGroupLimitExceeded when userID has as many groups as allowed. A
// guard on volume, not a strict invariant: two requests at the limit could both pass it.
func (d *Datastore) checkChatGroupLimit(ctx context.Context, userID uuid.UUID) error {
	existing, err := d.dbClient.ChatGroup.Query().Where(entchatgroup.UserID(userID)).Count(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("count.failed", "Entity", "chat groups"), zap.Error(err))
		return err
	}
	if existing >= models.MaxChatGroupsPerUser {
		return ErrChatGroupLimitExceeded
	}
	return nil
}

// CreateSharedSandboxFromChat makes a shared sandbox called name around userID's sandboxed chat chatID,
// which becomes the first chat in it and leaves the folder it was in. The chat's own scratchpads become
// the shared ones. That is the one way an existing chat gets into a shared sandbox: there are no other
// notes to merge with and no other chats for it to bring anything to.
//
// ErrChatNotFound, ErrChatNotSandboxed and ErrChatInSharedSandbox say why not.
func (d *Datastore) CreateSharedSandboxFromChat(ctx context.Context, userID uuid.UUID, name string, chatID uuid.UUID) (*models.ChatGroup, error) {
	name, err := normalizeChatGroupName(name)
	if err != nil {
		return nil, err
	}
	if err := d.checkChatGroupLimit(ctx, userID); err != nil {
		return nil, err
	}
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return nil, err
	}
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()
	created, counts, err := sharedSandboxFromChatTx(ctx, tx, userID, name, chatID)
	if err != nil {
		if !errors.Is(err, ErrChatNotFound) && !errors.Is(err, ErrChatNotSandboxed) && !errors.Is(err, ErrChatInSharedSandbox) {
			d.logger.Error(i18n.T1("create.failed", "Entity", "chat group"), zap.Error(err))
		}
		return nil, rollbackWith(tx, d.logger, err)
	}
	if err := tx.Commit(); err != nil {
		d.logger.Error(i18n.T("tx.commit_failed"), zap.Error(err))
		return nil, err
	}
	return toChatGroupModel(created, counts), nil
}

func sharedSandboxFromChatTx(ctx context.Context, tx *ent.Tx, userID uuid.UUID, name string, chatID uuid.UUID) (*ent.ChatGroup, models.ChatGroupCounts, error) {
	var counts models.ChatGroupCounts
	// Held until tx ends, so a scratchpad write to the chat comes either before the notes move or after.
	chat, err := tx.Chat.Query().
		Where(entchat.ID(chatID), entchat.HasOwnerWith(user.ID(userID))).
		WithGroup().
		Modify(lockRowForUpdate).
		Only(ctx)
	if ent.IsNotFound(err) {
		return nil, counts, ErrChatNotFound
	}
	if err != nil {
		return nil, counts, err
	}
	if chat.ContextScope != entchat.ContextScopeSandbox {
		return nil, counts, ErrChatNotSandboxed
	}
	if g := chat.Edges.Group; g != nil && g.ContextScope == entchatgroup.ContextScopeSandbox {
		return nil, counts, ErrChatInSharedSandbox
	}
	created, err := tx.ChatGroup.Create().
		SetUserID(userID).
		SetName(name).
		SetContextScope(entchatgroup.ContextScopeSandbox).
		Save(ctx)
	if err != nil {
		return nil, counts, err
	}
	if err := shareChatScratchpadsTx(ctx, tx, userID, chatID, created.ID); err != nil {
		return nil, counts, err
	}
	// A channel tied to a sandboxed chat reached that chat alone. The owner is asked before it reaches
	// notes that other chats go by.
	if err := withdrawRelayAcknowledgementsTx(ctx, tx, chatID); err != nil {
		return nil, counts, err
	}
	if err := tx.Chat.UpdateOneID(chatID).SetGroupID(created.ID).SetUpdatedAt(chat.UpdatedAt).Exec(ctx); err != nil {
		return nil, counts, err
	}
	if chat.Archived {
		counts.ArchivedCount = 1
	} else {
		counts.ThreadCount = 1
	}
	return created, counts, nil
}

// UpdateChatGroup renames userID's folder or shared sandbox id, or hides it from the sidebar or shows
// it there again.
func (d *Datastore) UpdateChatGroup(ctx context.Context, userID, id uuid.UUID, patch models.ChatGroupPatch) (*models.ChatGroup, error) {
	update := d.dbClient.ChatGroup.UpdateOneID(id).Where(entchatgroup.UserID(userID)).SetNillableHidden(patch.Hidden)
	if patch.Name != nil {
		name, err := normalizeChatGroupName(*patch.Name)
		if err != nil {
			return nil, err
		}
		update.SetName(name)
	}
	updated, err := update.Save(ctx)
	if ent.IsNotFound(err) {
		return nil, ErrChatGroupNotFound
	}
	if err != nil {
		d.logger.Error(i18n.T1("update.failed", "Entity", "chat group"), zap.Error(err))
		return nil, err
	}
	counts, err := d.chatGroupCounts(ctx, userID, entchat.GroupID(id))
	if err != nil {
		return nil, err
	}
	return toChatGroupModel(updated, counts[id]), nil
}

// DeleteChatGroup deletes userID's folder or shared sandbox id and keeps its chats. Those of a shared
// sandbox stay sandboxed, each on its own from then on with a copy of the shared scratchpads: nothing
// the chats could read is lost, and nothing they could not read opens up.
func (d *Datastore) DeleteChatGroup(ctx context.Context, userID, id uuid.UUID) error {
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

	// A scratchpad write, or a chat being created here, takes the same lock, so this waits for it or
	// it for this.
	group, err := lockOwnedChatGroupTx(ctx, tx, userID, id)
	if err != nil {
		if !errors.Is(err, ErrChatGroupNotFound) {
			d.logger.Error(i18n.T1("query.failed", "Entity", "chat group"), zap.Error(err))
		}
		return rollbackWith(tx, d.logger, err)
	}
	if group.ContextScope == entchatgroup.ContextScopeSandbox {
		if err := copySharedScratchpadsToChatsTx(ctx, tx, userID, id); err != nil {
			d.logger.Error("failed to hand a shared sandbox's scratchpads to its chats", zap.Error(err))
			return rollbackWith(tx, d.logger, err)
		}
	}
	// The foreign keys do the rest: the chats' group_id becomes NULL, the shared scratchpads go.
	if err := tx.ChatGroup.DeleteOneID(id).Exec(ctx); err != nil {
		d.logger.Error(i18n.T1("delete.failed", "Entity", "chat group"), zap.Error(err))
		return rollbackWith(tx, d.logger, err)
	}
	if err := tx.Commit(); err != nil {
		d.logger.Error(i18n.T("tx.commit_failed"), zap.Error(err))
		return err
	}
	return nil
}

// lockOwnedChatGroupTx loads userID's group id inside tx and keeps it from being changed or deleted
// until tx ends (ErrChatGroupNotFound when it isn't theirs). The group's row lock comes before any
// chat's, here as in lockSandboxPadTx, so that no two of these wait for each other.
func lockOwnedChatGroupTx(ctx context.Context, tx *ent.Tx, userID, id uuid.UUID) (*ent.ChatGroup, error) {
	group, err := tx.ChatGroup.Query().
		Where(entchatgroup.ID(id), entchatgroup.UserID(userID)).
		Modify(lockRowForUpdate).
		Only(ctx)
	if ent.IsNotFound(err) {
		return nil, ErrChatGroupNotFound
	}
	return group, err
}

// newChatScopeTx is the context scope a chat being created gets, given the one asked for (""
// for none) and the group it is created in (nil for none). A shared sandbox makes the chat sandboxed;
// asking for the account's context there is refused (ErrChatGroupScope). A folder decides nothing, so
// a sandboxed chat in one is still on its own.
func newChatScopeTx(ctx context.Context, tx *ent.Tx, userID uuid.UUID, asked models.ContextScope, groupID *uuid.UUID) (models.ContextScope, error) {
	scope := asked.OrDefault()
	if !scope.Valid() {
		return "", fmt.Errorf("%w: invalid context_scope: %s", ErrInvalidRequestBody, scope)
	}
	if groupID == nil {
		return scope, nil
	}
	group, err := lockOwnedChatGroupTx(ctx, tx, userID, *groupID)
	if err != nil {
		return "", err
	}
	if group.ContextScope != entchatgroup.ContextScopeSandbox {
		return scope, nil
	}
	if asked == models.ContextScopeAccount {
		return "", ErrChatGroupScope
	}
	return models.ContextScopeSandbox, nil
}

// checkChatGroupMove checks that an existing chat, now in group from (nil for none), may go to group
// to (nil for none). leavingSandbox says the same update takes the chat out of the sandbox, the only
// way out of a shared one. Nothing moves into a shared sandbox: a chat that has read the account would
// bring what it read, and one that has had other people in it would bring them to the shared notes.
func checkChatGroupMove(from, to *ent.ChatGroup, leavingSandbox bool) error {
	shared := func(g *ent.ChatGroup) bool { return g != nil && g.ContextScope == entchatgroup.ContextScopeSandbox }
	if shared(from) && !leavingSandbox {
		if to != nil && to.ID == from.ID {
			return nil
		}
		return ErrChatGroupSandboxLeave
	}
	if shared(to) {
		return ErrChatGroupSandboxJoin
	}
	return nil
}
