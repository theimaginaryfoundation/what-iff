package agent

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/metering"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// A turn ends with a checkpoint that is due by its own numbers. It must not run when the turn's view
// of the chat is wrong: another checkpoint finished since the turn loaded it, or its history could
// not be read.
func TestPostMessageProcessing_CheckpointsOnlyFromACurrentAndCompleteView(t *testing.T) {
	cases := []struct {
		name        string
		storedCount int
		unread      bool
		want        string
	}{
		{"due", 0, false, "CHECKPOINT-TEXT"},
		{"another checkpoint finished meanwhile", 1, false, ""},
		{"the history could not be read", 0, true, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newPagesFixture(t, `{"memories":[]}`, nil)
			ctx := withTestUtilityModels(context.Background())
			require.NoError(t, f.client.Chat.UpdateOneID(f.chat.ID).SetCheckpointUserMessageCount(tc.storedCount).Exec(ctx))
			var reply *models.ChatMessage
			for range checkpointMaxAssistantMessagesSinceStart {
				var err error
				reply, err = f.ds.CreateChatMessage(ctx, f.userID, models.ChatMessage{ChatID: f.chat.ID, Message: "noted", Origin: models.MessageOriginAssistant})
				require.NoError(t, err)
			}
			user := &models.ChatMessage{ChatID: f.chat.ID, Message: "news", Origin: models.MessageOriginUser}

			// The history came from the database, so the checkpoint rebuilds rather than chains.
			chatCtx := &chatContext{chat: f.chat, historyUnread: tc.unread, connection: &ConnectionEndpoint{}}
			f.a.postMessageProcessing(ctx, f.userID, user, reply, chatCtx, &provider.ModelContext{}, models.ActionTypeChatMessage, metering.Decision{}, true)

			require.Equal(t, tc.want, f.client.Chat.GetX(ctx, f.chat.ID).CheckpointSummary)
		})
	}
}
