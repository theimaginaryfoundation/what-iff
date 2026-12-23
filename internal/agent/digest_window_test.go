package agent

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/chatmessage"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	agenttools "github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/modeltypes"
)

// A digest with no time_scope starts where the turn's own thread left off: at the user's previous
// message on a turn that answers one, and at the thread's newest message on a scheduled run, whose
// prompt is carried by a message that is never saved. The memory extraction loop calls find_context
// by a path of its own and must get the same window.
func TestFindContextDigest_DefaultWindowFollowsTheTurn(t *testing.T) {
	a, ds, client, userID, chat := newSkillsAgentFixture(t)
	a.recallTool = agenttools.NewRecallTool(ds, nil, nil, nil, zap.NewNop())
	ctx := context.Background()
	now := time.Now().UTC()

	say := func(chatID uuid.UUID, origin chatmessage.Origin, text string, ago time.Duration, with ...func(*ent.ChatMessageCreate)) uuid.UUID {
		t.Helper()
		c := client.ChatMessage.Create().SetChatID(chatID).SetOrigin(origin).SetMessage(text).SetSentAt(now.Add(-ago))
		for _, w := range with {
			w(c)
		}
		m, err := c.Save(ctx)
		require.NoError(t, err)
		require.NoError(t, client.Chat.UpdateOneID(chatID).SetLastMessageTime(now.Add(-ago)).Exec(ctx))
		return m.ID
	}
	thread := func(name string, ago time.Duration) {
		t.Helper()
		row, err := client.Chat.Create().SetName(name).SetOwnerID(userID).Save(ctx)
		require.NoError(t, err)
		say(row.ID, chatmessage.OriginUser, "about "+name, ago)
	}
	thread("before both", 30*time.Hour)
	thread("after the user's previous message", 10*time.Hour)
	thread("after the job's last run", time.Hour)

	say(chat.ID, chatmessage.OriginUser, "good night", 20*time.Hour)
	say(chat.ID, chatmessage.OriginAssistant, "morning brief", 5*time.Hour, func(c *ent.ChatMessageCreate) {
		c.SetJobRun(&modeltypes.JobRun{AgentJobID: uuid.New()})
	})

	digest := func(trigger uuid.UUID) (names []string, note string) {
		t.Helper()
		chatCtx := offering(&chatContext{chat: chat, triggerMessageID: trigger}, agenttools.RecallToolSpec.Name)
		use := provider.ToolUse{ID: "d", Name: agenttools.RecallToolSpec.Name, Input: []byte(`{"mode":"digest"}`)}
		results, _, _ := a.executeToolUses(ctx, chatCtx, 0, []provider.ToolUse{use})
		require.Len(t, results, 1)
		require.False(t, results[0].IsErr, results[0].Output)
		extraction := a.newExtractionToolbox(chatCtx).execute(ctx, 1, use)
		require.False(t, extraction.IsErr, extraction.Output)
		var res struct {
			Conversations []struct {
				Name string `json:"conversation_name"`
			} `json:"conversations"`
			Note  string `json:"note"`
			Error string `json:"error"`
		}
		require.NoError(t, json.Unmarshal([]byte(results[0].Output), &res))
		require.Empty(t, res.Error)
		require.Contains(t, extraction.Output, res.Note)
		for _, c := range res.Conversations {
			names = append(names, c.Name)
		}
		return names, res.Note
	}

	names, note := digest(uuid.New()) // a scheduled run's unsaved prompt
	require.Equal(t, []string{"after the job's last run"}, names)
	require.Contains(t, note, "since the last message in this conversation")

	names, note = digest(say(chat.ID, chatmessage.OriginUser, "what did I miss?", 0))
	require.Equal(t, []string{"after the job's last run", "after the user's previous message"}, names)
	require.Contains(t, note, "since the user's previous message")
}
