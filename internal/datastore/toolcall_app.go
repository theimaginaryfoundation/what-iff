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
	tc, err := d.GetChatToolCall(ctx, userID, chatID, id)
	if err != nil {
		return err
	}
	if tc.App == nil {
		return ErrToolCallNotFound
	}
	app := *tc.App
	app.ModelContext = utils.StorableJSON(modelContext)
	return d.dbClient.ToolCall.UpdateOneID(id).SetApp(&app).Exec(ctx)
}
