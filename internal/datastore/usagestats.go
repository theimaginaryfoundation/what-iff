package datastore

import (
	"context"
	"time"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/chat"
	"github.com/theimaginaryfoundation/what-iff/ent/chatmessage"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
	"github.com/theimaginaryfoundation/what-iff/internal/i18n"
	"github.com/theimaginaryfoundation/what-iff/internal/models"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

// GetUsageStats counts the user's chats and messages, and the tokens of those messages, between two
// times. Archived chats are left out.
func (d *Datastore) GetUsageStats(ctx context.Context, startDate, endDate time.Time, userID uuid.UUID) (*models.UsageStats, error) {
	return inTxResult(ctx, d, func(tx *ent.Tx) (*models.UsageStats, error) {
		chatCount, err := tx.Chat.Query().
			Where(
				chat.HasOwnerWith(user.ID(userID)),
				chat.Archived(false),
				chat.HasMessagesWith(
					chatmessage.SentAtGTE(startDate),
					chatmessage.SentAtLTE(endDate),
				),
			).
			Count(ctx)
		if err != nil {
			d.logger.Error(i18n.T1("count.failed", "Entity", "chats"), zap.Error(err))
			return nil, err
		}

		messages := tx.ChatMessage.Query().
			Where(
				chatmessage.HasChatWith(
					chat.HasOwnerWith(user.ID(userID)),
					chat.Archived(false),
				),
				chatmessage.SentAtGTE(startDate),
				chatmessage.SentAtLTE(endDate),
			)
		messageCount, err := messages.Clone().Count(ctx)
		if err != nil {
			d.logger.Error(i18n.T1("count.failed", "Entity", "messages"), zap.Error(err))
			return nil, err
		}

		// What the user wrote went into the model; what the assistant wrote came out of it.
		inputTokens, err := sumMessageTokens(ctx, messages.Clone(), chatmessage.OriginUser)
		if err != nil {
			d.logger.Error(i18n.T("usagestats.input_tokens_failed"), zap.Error(err))
			return nil, err
		}
		outputTokens, err := sumMessageTokens(ctx, messages.Clone(), chatmessage.OriginAssistant)
		if err != nil {
			d.logger.Error(i18n.T("usagestats.output_tokens_failed"), zap.Error(err))
			return nil, err
		}

		return &models.UsageStats{
			Chats:        int64(chatCount),
			Messages:     int64(messageCount),
			InputTokens:  inputTokens,
			OutputTokens: outputTokens,
		}, nil
	})
}

// sumMessageTokens adds up the stored token counts of the messages from one origin.
func sumMessageTokens(ctx context.Context, messages *ent.ChatMessageQuery, origin chatmessage.Origin) (int64, error) {
	var result []struct {
		Sum int64
	}
	err := messages.
		Where(chatmessage.OriginEQ(origin), chatmessage.TokensNotNil()).
		Aggregate(ent.Sum(chatmessage.FieldTokens)).
		Scan(ctx, &result)
	if err != nil || len(result) == 0 {
		return 0, err
	}
	return result[0].Sum, nil
}
