package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"
)

// A mode that no longer exists is taken off the chat; one that could not be read right now is not.
func TestResolveActiveMood_OnlyAMissingModeIsCleared(t *testing.T) {
	for _, missing := range []bool{true, false} {
		t.Run(fmt.Sprintf("missing=%v", missing), func(t *testing.T) {
			ctx := context.Background()
			a, ds, client, userID, chat := newSkillsAgentFixture(t)
			p, err := client.Personality.Create().SetName("Vix").SetSystemPrompt("p").SetUserID(userID).Save(ctx)
			require.NoError(t, err)
			mood, err := ds.CreateMood(ctx, userID, models.CreateMoodRequest{Name: "Writing", Description: "d"})
			require.NoError(t, err)
			require.NoError(t, client.Mood.UpdateOneID(mood.ID).AddPersonalityIDs(p.ID).Exec(ctx))
			require.NoError(t, client.Chat.UpdateOneID(chat.ID).SetPersonalityID(p.ID).Exec(ctx))
			require.NoError(t, ds.SetChatActiveMood(ctx, userID, chat.ID, &mood.ID, nil, nil))
			chat.PersonalityID, chat.ActiveMoodID = p.ID, &mood.ID

			failReads := true
			if missing {
				gone := uuid.New()
				chat.ActiveMoodID = &gone
			} else {
				client.Mood.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
					return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
						if failReads {
							return nil, errCoverageTestSentinel
						}
						return next.Query(ctx, q)
					})
				}))
			}
			require.Nil(t, a.resolveActiveMood(ctx, userID, &chatContext{chat: chat}, "hi", uuid.New()))
			failReads = false
			row, err := client.Chat.Query().WithActiveMood().Only(ctx)
			require.NoError(t, err)
			if missing {
				require.Nil(t, row.Edges.ActiveMood)
				require.Nil(t, chat.ActiveMoodID)
			} else {
				require.NotNil(t, row.Edges.ActiveMood, "the chosen mode survives a failed read")
				require.NotNil(t, chat.ActiveMoodID)
			}
		})
	}
}

// A change_mode that is refused changes nothing about the turn, its model included.
func TestChangeMoodTool_ARefusedChangeKeepsTheModel(t *testing.T) {
	ctx := context.Background()
	a, ds, client, userID, chat := newSkillsAgentFixture(t)
	p, err := client.Personality.Create().SetName("Vix").SetSystemPrompt("p").SetUserID(userID).Save(ctx)
	require.NoError(t, err)
	require.NoError(t, client.Chat.UpdateOneID(chat.ID).SetPersonalityID(p.ID).Exec(ctx))
	current, err := client.Model.Create().SetName("gpt-current").SetDisplayName("Current").SetDescription("d").Save(ctx)
	require.NoError(t, err)
	_, err = client.Model.Create().SetName("gpt-other").SetDisplayName("Other").SetDescription("d").Save(ctx)
	require.NoError(t, err)
	chat.PersonalityID, chat.ModelID, chat.ModelName = p.ID, current.ID, current.Name

	// The mode belongs to the user but not to this chat's personality, so setting it is refused.
	mood, err := ds.CreateMood(ctx, userID, models.CreateMoodRequest{Name: "Elsewhere", Description: "d", RecommendedModel: "gpt-other"})
	require.NoError(t, err)
	chatCtx := &chatContext{chat: chat, userID: userID, model: current.Name}
	args, err := json.Marshal(changeMoodArgs{ModeID: mood.ID.String()})
	require.NoError(t, err)
	out, err := a.changeMoodTool(ctx, chatCtx, args)
	require.NoError(t, err)
	require.Contains(t, out, "failed to set mode")
	require.Equal(t, "gpt-current", chatCtx.model)
	require.Equal(t, "gpt-current", chat.ModelName)
	require.Equal(t, current.ID, chat.ModelID)
	require.Nil(t, chat.ActiveMoodID)
}

// A failed read of which connector tools are loaded says nothing about them, so the turn keeps the
// ones it has.
func TestRefreshMCPScope_AFailedReadKeepsTheLoadedTools(t *testing.T) {
	ctx := context.Background()
	a, _, client, userID, chat := newSkillsAgentFixture(t)
	server := uuid.New()
	chatCtx := &chatContext{chat: chat, userID: userID}
	chatCtx.setMCPServerCache(nil, map[uuid.UUID][]string{server: {"mcp__docs__search"}})

	client.ChatMCPToolState.Intercept(ent.InterceptFunc(func(ent.Querier) ent.Querier {
		return ent.QuerierFunc(func(context.Context, ent.Query) (ent.Value, error) {
			return nil, errCoverageTestSentinel
		})
	}))
	a.refreshMCPScope(ctx, chatCtx)
	require.Contains(t, chatCtx.loadedMCPTools[server], "mcp__docs__search")
}

// The model is told to look a document up by its exact name, parentheses and all.
func TestWriteExtractedAttachment_NamesTheFileExactly(t *testing.T) {
	t.Parallel()
	desc := "from (HR)"
	for _, att := range []*models.FileAttachment{
		{Name: "report (1).pdf", FileType: "application/pdf"},
		{Name: "report (1).pdf", Description: &desc},
	} {
		b := &messageContextBuilder{telemetry: &telemetry.Telemetry{Logger: zap.NewNop()}}
		d := b.resolveDocumentAttachmentContext(context.Background(), uuid.New(), uuid.New(), att, attachmentLabel(att))
		d.kind, d.inline, d.cut = "PDF", "text", true
		var out strings.Builder
		writeExtractedAttachment(&out, d)
		require.Contains(t, out.String(), "End of the first part of report (1).pdf.")
	}
}
