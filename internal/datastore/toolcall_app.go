package datastore

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/google/uuid"

	"github.com/theimaginaryfoundation/what-iff/ent"
	entchat "github.com/theimaginaryfoundation/what-iff/ent/chat"
	"github.com/theimaginaryfoundation/what-iff/ent/chatmessage"
	"github.com/theimaginaryfoundation/what-iff/ent/toolcall"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/utils"
)

// ErrToolCallNotFound: no tool call with that id on a message of the account's chat.
var ErrToolCallNotFound = errors.New("tool call not found")

// GetChatToolCall returns a saved tool call of a message in the account's chat (an MCP App's
// view is loaded through it, ADR 0x042).
func (d *Datastore) GetChatToolCall(ctx context.Context, userID, chatID, id uuid.UUID) (*models.ToolCall, error) {
	row, err := d.dbClient.ToolCall.Query().
		Where(
			toolcall.ID(id),
			toolcall.HasChatMessageWith(chatmessage.HasChatWith(entchat.ID(chatID), entchat.HasOwnerWith(user.ID(userID)))),
		).
		WithChatMessage().
		Only(ctx)
	if ent.IsNotFound(err) {
		return nil, ErrToolCallNotFound
	}
	if err != nil {
		return nil, err
	}
	return toToolCallModel(row), nil
}

// SetToolCallAppModelContext replaces what a tool call's MCP App view told the model
// (ui/update-model-context, ADR 0x042). The tool call must belong to the account's chat and have an App.
func (d *Datastore) SetToolCallAppModelContext(ctx context.Context, userID, chatID, id uuid.UUID, modelContext json.RawMessage) error {
	return d.updateToolCallApp(ctx, userID, chatID, id, func(app *models.ToolCallApp) {
		app.ModelContext = utils.StorableJSON(modelContext)
	})
}

// SetToolCallAppCall saves the input and result of a successful call an MCP App view made to its
// own tool, which the view is sent from then on in place of the ones it first opened with (ADR
// 0x042, issue #761). A call saved before stays: two submits sent together both pass the agent's
// check before either is saved, and the second must not replace what the first did. The tool call
// must belong to the account's chat and have an App.
func (d *Datastore) SetToolCallAppCall(ctx context.Context, userID, chatID, id uuid.UUID, input, result json.RawMessage) error {
	return d.updateToolCallApp(ctx, userID, chatID, id, func(app *models.ToolCallApp) {
		if len(app.Input) > 0 {
			return
		}
		app.Input = utils.StorableJSON(input)
		app.Result = utils.StorableJSON(result)
	})
}

// updateToolCallApp changes the App of a tool call in the account's chat. It holds the row until
// the change is saved: a view's call and its model context arrive in separate requests and are
// kept in the same column, so neither may write back an App read before the other was saved.
func (d *Datastore) updateToolCallApp(ctx context.Context, userID, chatID, id uuid.UUID, change func(*models.ToolCallApp)) error {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		return err
	}
	row, err := tx.ToolCall.Query().
		Where(
			toolcall.ID(id),
			toolcall.HasChatMessageWith(chatmessage.HasChatWith(entchat.ID(chatID), entchat.HasOwnerWith(user.ID(userID)))),
		).
		Modify(lockRowForUpdate).
		Only(ctx)
	if ent.IsNotFound(err) {
		return rollbackWith(tx, d.logger, ErrToolCallNotFound)
	}
	if err != nil {
		return rollbackWith(tx, d.logger, err)
	}
	if row.App == nil {
		return rollbackWith(tx, d.logger, ErrToolCallNotFound)
	}
	app := *row.App
	change(&app)
	if err := tx.ToolCall.UpdateOneID(id).SetApp(&app).Exec(ctx); err != nil {
		return rollbackWith(tx, d.logger, err)
	}
	return tx.Commit()
}
