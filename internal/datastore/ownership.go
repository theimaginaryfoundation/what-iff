package datastore

import (
	"context"

	"github.com/theimaginaryfoundation/what-iff/ent"
	entchat "github.com/theimaginaryfoundation/what-iff/ent/chat"
	entfileattachment "github.com/theimaginaryfoundation/what-iff/ent/fileattachment"
	entmcp "github.com/theimaginaryfoundation/what-iff/ent/mcpserver"
	"github.com/theimaginaryfoundation/what-iff/ent/ritual"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
	"github.com/theimaginaryfoundation/what-iff/internal/i18n"
	"github.com/theimaginaryfoundation/what-iff/internal/models"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

// Checks that an id from a request is the user's, to run before a write links a row to it: a
// foreign key accepts any existing row, whoever owns it. A missing row and somebody else's give the
// same error, so an id cannot be probed.

// ensureUserExistsTx returns ErrUnauthorized when the account is gone, as it is for a request that was
// under way while the account was deleted.
func (d *Datastore) ensureUserExistsTx(ctx context.Context, tx *ent.Tx, userID uuid.UUID) error {
	exists, err := tx.User.Query().Where(user.ID(userID)).Exist(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("query.failed", "Entity", "user"), zap.Error(err))
		return err
	}
	if !exists {
		d.logger.Error(i18n.T1("user.not_found", "UserID", userID.String()))
		return ErrUnauthorized
	}
	return nil
}

// ensureUserOwnsChat returns ErrChatNotFound unless the chat is the user's, and logs the refusal so
// that a request for another account's chat leaves a trace. chats is the transaction's client
// (tx.Chat) in a write, or the datastore's for a read.
func (d *Datastore) ensureUserOwnsChat(ctx context.Context, chats *ent.ChatClient, userID, chatID uuid.UUID) error {
	owned, err := chats.Query().
		Where(entchat.ID(chatID), entchat.HasOwnerWith(user.ID(userID))).
		Exist(ctx)
	if err != nil {
		d.logger.Error("failed to query chat", zap.Error(err))
		return err
	}
	if !owned {
		d.logger.Error(i18n.T2("chat.not_found_or_unauthorized", "ChatID", chatID.String(), "UserID", userID.String()))
		return ErrChatNotFound
	}
	return nil
}

// ensureUserOwnsMCPServer returns ErrMCPServerNotFound unless the connector is the user's.
func (d *Datastore) ensureUserOwnsMCPServer(ctx context.Context, tx *ent.Tx, userID, mcpServerID uuid.UUID) error {
	owned, err := tx.MCPServer.Query().
		Where(entmcp.ID(mcpServerID), entmcp.HasOwnerWith(user.ID(userID))).
		Exist(ctx)
	if err != nil {
		d.logger.Error("failed to query mcp server", zap.Error(err))
		return err
	}
	if !owned {
		return ErrMCPServerNotFound
	}
	return nil
}

// ensureUserOwnsImages returns ErrFileAttachmentNotFound unless every id is an image of the user's.
// Repeats are allowed.
func ensureUserOwnsImages(ctx context.Context, tx *ent.Tx, userID uuid.UUID, ids []uuid.UUID) error {
	if len(ids) == 0 {
		return nil
	}
	owned, err := tx.FileAttachment.Query().
		Where(
			entfileattachment.IDIn(ids...),
			entfileattachment.HasOwnerWith(user.ID(userID)),
			entfileattachment.FileTypeHasPrefix(models.ImageMIMEPrefix),
		).
		Count(ctx)
	if err != nil {
		return err
	}
	if owned != len(distinctIDs(ids)) {
		return ErrFileAttachmentNotFound
	}
	return nil
}

// ensureUserOwnsRituals returns ErrRitualNotFound unless every id is one of the user's skills.
// Repeats are allowed.
func ensureUserOwnsRituals(ctx context.Context, tx *ent.Tx, userID uuid.UUID, ids []uuid.UUID) error {
	if len(ids) == 0 {
		return nil
	}
	owned, err := tx.Ritual.Query().
		Where(ritual.IDIn(ids...), ritual.HasOwnerWith(user.ID(userID))).
		Count(ctx)
	if err != nil {
		return err
	}
	if owned != len(distinctIDs(ids)) {
		return ErrRitualNotFound
	}
	return nil
}

// validateUserOwnsRitualIDs returns ErrInvalidRequestBody unless every id is one of the user's
// skills. Repeats are allowed.
func (d *Datastore) validateUserOwnsRitualIDs(ctx context.Context, tx *ent.Tx, userID uuid.UUID, ritualIDs []uuid.UUID) error {
	if len(ritualIDs) == 0 {
		return nil
	}
	unique := distinctIDs(ritualIDs)
	n, err := tx.Ritual.Query().
		Where(ritual.IDIn(unique...), ritual.HasOwnerWith(user.ID(userID))).
		Count(ctx)
	if err != nil {
		return err
	}
	if n != len(unique) {
		return ErrInvalidRequestBody
	}
	return nil
}

// validateUserOwnsMCPServerIDs returns ErrInvalidRequestBody unless every id is one of the user's
// connectors. Repeats are allowed.
func (d *Datastore) validateUserOwnsMCPServerIDs(ctx context.Context, tx *ent.Tx, userID uuid.UUID, mcpServerIDs []uuid.UUID) error {
	if len(mcpServerIDs) == 0 {
		return nil
	}
	unique := distinctIDs(mcpServerIDs)
	n, err := tx.MCPServer.Query().
		Where(entmcp.IDIn(unique...), entmcp.HasOwnerWith(user.ID(userID))).
		Count(ctx)
	if err != nil {
		return err
	}
	if n != len(unique) {
		return ErrInvalidRequestBody
	}
	return nil
}

// distinctIDs returns ids without the repeats, in the order they first appear.
func distinctIDs(ids []uuid.UUID) []uuid.UUID {
	seen := make(map[uuid.UUID]struct{}, len(ids))
	distinct := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		distinct = append(distinct, id)
	}
	return distinct
}
