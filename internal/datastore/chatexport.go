package datastore

import (
	"archive/zip"
	"context"
	"encoding/json"
	"io"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/ent"
	entchat "github.com/theimaginaryfoundation/what-iff/ent/chat"
	"github.com/theimaginaryfoundation/what-iff/ent/chatmessage"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
	"github.com/theimaginaryfoundation/what-iff/internal/i18n"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// ExportChat streams a chat and all its messages as a ZIP file to the provided writer.
// The ZIP contains two files:
//   - chat.json: Chat metadata as models.ChatExport
//   - messages.jsonl: All chat messages as models.ChatMessageExport (one JSON object per line)
//
// This method is designed to be memory and bandwidth efficient by streaming messages
// directly to the ZIP file without loading everything into memory.
func (d *Datastore) ExportChat(ctx context.Context, userID, chatID uuid.UUID, w io.Writer) error {
	return d.inTx(ctx, func(tx *ent.Tx) error {
		chat, err := tx.Chat.Query().
			Where(entchat.ID(chatID), entchat.HasOwnerWith(user.ID(userID))).
			WithOwner().
			WithModel().
			WithPersonality().
			Only(ctx)
		if ent.IsNotFound(err) {
			d.logger.Error(i18n.T2("chatexport.chat_not_found_or_unauthorized", "ChatID", chatID.String(), "UserID", userID.String()))
			return ErrChatNotFound
		}
		if err != nil {
			d.logger.Error(i18n.T1("query.failed", "Entity", "chat"), zap.Error(err))
			return err
		}
		return d.writeChatZipTx(ctx, tx, chat, w)
	})
}

func (d *Datastore) writeChatZipTx(ctx context.Context, tx *ent.Tx, chat *ent.Chat, w io.Writer) (err error) {
	// Closed even on an error: the user then gets a valid, if incomplete, ZIP rather than corrupted data.
	zipWriter := zip.NewWriter(w)
	defer func() {
		if closeErr := zipWriter.Close(); closeErr != nil {
			d.logger.Error(i18n.T("chatexport.zip_close_failed"), zap.Error(closeErr))
			// Close writes the ZIP's directory, so the archive is unreadable without it.
			if err == nil {
				err = closeErr
			}
		}
	}()

	chatExport := models.ChatExport{
		ID:              chat.ID,
		Name:            chat.Name,
		LastMessageTime: chat.LastMessageTime,
		CreatedAt:       chat.CreatedAt,
		UpdatedAt:       chat.UpdatedAt,
	}
	if chat.Edges.Model != nil {
		chatExport.ModelName = chat.Edges.Model.Name
	}
	if chat.Edges.Personality != nil {
		chatExport.PersonalityName = chat.Edges.Personality.Name
	}
	chatFile, err := zipWriter.Create("chat.json")
	if err != nil {
		d.logger.Error(i18n.T("chatexport.chat_json_create_failed"), zap.Error(err))
		return err
	}
	if err := json.NewEncoder(chatFile).Encode(chatExport); err != nil {
		d.logger.Error(i18n.T("chatexport.chat_json_encode_failed"), zap.Error(err))
		return err
	}

	messagesFile, err := zipWriter.Create("messages.jsonl")
	if err != nil {
		d.logger.Error(i18n.T("chatexport.messages_jsonl_create_failed"), zap.Error(err))
		return err
	}
	return d.writeChatMessagesTx(ctx, tx, chat.ID, json.NewEncoder(messagesFile))
}

// writeChatMessagesTx writes the transcript, oldest first, a batch at a time so a long chat is never
// held in memory.
func (d *Datastore) writeChatMessagesTx(ctx context.Context, tx *ent.Tx, chatID uuid.UUID, out *json.Encoder) error {
	const batchSize = 100
	var last *ent.ChatMessage
	for {
		// Past versions (superseded messages) are not part of the transcript.
		query := tx.ChatMessage.Query().
			Where(chatmessage.HasChatWith(entchat.ID(chatID)), chatmessage.SupersededAtIsNil())
		if last != nil {
			query = query.Where(afterInTranscript(last))
		}
		messages, err := query.
			WithFileAttachments().
			WithRituals().
			WithToolCalls().
			Order(transcriptOrder()...).
			Limit(batchSize).
			All(ctx)
		if err != nil {
			d.logger.Error(i18n.T1("query.failed", "Entity", "chat messages"), zap.Error(err))
			return err
		}
		for _, message := range messages {
			if err := out.Encode(toChatMessageExport(message)); err != nil {
				d.logger.Error(i18n.T("chatexport.message_encode_failed"), zap.Error(err))
				return err
			}
		}
		if len(messages) < batchSize {
			return nil
		}
		last = messages[len(messages)-1]
	}
}

func toChatMessageExport(message *ent.ChatMessage) models.ChatMessageExport {
	export := models.ChatMessageExport{
		Message: message.Message,
		Origin:  models.MessageOrigin(message.Origin),
		SentAt:  message.SentAt,
	}
	for _, attachment := range message.Edges.FileAttachments {
		export.Attachments = append(export.Attachments, attachment.Name)
	}
	for _, skill := range message.Edges.Rituals {
		export.Rituals = append(export.Rituals, skill.Name)
	}
	for _, call := range message.Edges.ToolCalls {
		export.ToolCalls = append(export.ToolCalls, call.ToolName)
	}
	return export
}
