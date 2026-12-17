package datastore

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/ent"
	entchat "github.com/theimaginaryfoundation/what-iff/ent/chat"
	"github.com/theimaginaryfoundation/what-iff/ent/chatmessage"
	entsnap "github.com/theimaginaryfoundation/what-iff/ent/checkpointsnapshot"
	"github.com/theimaginaryfoundation/what-iff/ent/toolcall"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

func newChatForkTestDatastore(t *testing.T) (*Datastore, func()) {
	t.Helper()
	return newTestDatastore(t, createMemoryImportTestSchema, createAccountBackupTestSchema, createMCPServerTestSchema, alterChatsTableForAgentJobTests, createCompactionEventTestSchema)
}

type forkFixture struct {
	userID, modelID, personalityID, chatID uuid.UUID
	// messageIDs are in conversation order: u0, a0, u1, a1, ... (index 2i is u_i, 2i+1 is a_i).
	messageIDs []uuid.UUID
	base       time.Time
}

// sentAt is when message idx of the fixture thread was sent: one minute apart from base.
func (f forkFixture) sentAt(idx int) time.Time {
	return f.base.Add(time.Duration(idx) * time.Minute)
}

// seedForkThread creates a chat with `turns` user/assistant pairs one minute apart.
func seedForkThread(t *testing.T, ds *Datastore, turns int) forkFixture {
	t.Helper()
	ctx := context.Background()
	f := forkFixture{base: time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)}
	f.userID = createAgentJobTestUser(t, ds)
	f.modelID = createAgentJobTestModel(t, ds)
	f.personalityID = createAgentJobTestPersonality(t, ds, f.userID)

	chat, err := ds.dbClient.Chat.Create().
		SetName("Trip plans").
		SetOwnerID(f.userID).
		SetModelID(f.modelID).
		SetPersonalityID(f.personalityID).
		SetTags([]string{"travel"}).
		SetIsAutoMood(false).
		Save(ctx)
	require.NoError(t, err)
	f.chatID = chat.ID

	for i := 0; i < turns; i++ {
		for j, origin := range []chatmessage.Origin{chatmessage.OriginUser, chatmessage.OriginAssistant} {
			m, err := ds.dbClient.ChatMessage.Create().
				SetChatID(chat.ID).
				SetMessage(string(origin) + " " + string(rune('A'+i))).
				SetOrigin(origin).
				SetSentAt(f.sentAt(i*2 + j)).
				SetGenerationModel("gpt-test").
				SetResponseID("resp-" + uuid.NewString()).
				SetBookmarked(true).
				Save(ctx)
			require.NoError(t, err)
			f.messageIDs = append(f.messageIDs, m.ID)
		}
	}
	return f
}

// addForkCheckpoint records a parent checkpoint whose turn ended with message boundaryIdx, as the
// agent does: a compaction event pointing at the reply, with the cumulative summary it wrote.
// An empty summary leaves new_summary_id unset (a checkpoint that never finished). It returns the
// new summary snapshot's id (uuid.Nil when unset).
func addForkCheckpoint(t *testing.T, ds *Datastore, f forkFixture, boundaryIdx int, oldSummary, summary string, createdAt time.Time) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	snap := func(content string) uuid.UUID {
		row, err := ds.dbClient.CheckpointSnapshot.Create().
			SetUserID(f.userID).
			SetKind(entsnap.KindSummary).
			SetChatID(f.chatID).
			SetContent(content).
			SetContentHash(contentHash(content) + uuid.NewString()).
			Save(ctx)
		require.NoError(t, err)
		return row.ID
	}
	create := ds.dbClient.CompactionEvent.Create().
		SetUserID(f.userID).
		SetChatID(f.chatID).
		SetAssistantMessageID(f.messageIDs[boundaryIdx]).
		SetOldSummaryID(snap(oldSummary)).
		SetCreatedAt(createdAt).
		SetUpdatedAt(createdAt)
	newID := uuid.Nil
	if summary != "" {
		newID = snap(summary)
		create.SetNewSummaryID(newID)
	}
	_, err := create.Save(ctx)
	require.NoError(t, err)
	return newID
}

// addForkCheckpoints records a chain of checkpoints at the given reply indexes, each summary
// cumulative ("S<idx>") and starting from the previous one, created in order.
func addForkCheckpoints(t *testing.T, ds *Datastore, f forkFixture, boundaries ...int) {
	t.Helper()
	prev := ""
	for i, idx := range boundaries {
		summary := summaryFor(idx)
		addForkCheckpoint(t, ds, f, idx, prev, summary, f.base.Add(time.Hour+time.Duration(i)*time.Minute))
		prev = summary
	}
}

func summaryFor(boundaryIdx int) string {
	return "summary through message " + string(rune('0'+boundaryIdx/10)) + string(rune('0'+boundaryIdx%10))
}

func branchMessages(t *testing.T, ds *Datastore, chatID uuid.UUID) []chatmessageRow {
	t.Helper()
	rows, err := ds.dbClient.ChatMessage.Query().
		Where(chatmessage.HasChatWith(entchat.ID(chatID))).
		Order(chatmessage.BySentAt()).
		All(context.Background())
	require.NoError(t, err)
	out := make([]chatmessageRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, chatmessageRow{ID: r.ID, Message: r.Message, Origin: string(r.Origin), SentAt: r.SentAt, ResponseID: r.ResponseID, Bookmarked: r.Bookmarked})
	}
	return out
}

type chatmessageRow struct {
	ID         uuid.UUID
	Message    string
	Origin     string
	SentAt     time.Time
	ResponseID string
	Bookmarked bool
}

func forkRow(t *testing.T, ds *Datastore, chatID uuid.UUID) *ent.Chat {
	t.Helper()
	row, err := ds.dbClient.Chat.Get(context.Background(), chatID)
	require.NoError(t, err)
	return row
}

func TestForkChat_CopiesPrefixThroughAssistantMessage(t *testing.T) {
	t.Parallel()
	ds, cleanup := newChatForkTestDatastore(t)
	defer cleanup()
	f := seedForkThread(t, ds, 3)
	ctx := context.Background()
	_, err := ds.dbClient.Chat.UpdateOneID(f.chatID).
		SetContextDepth(entchat.ContextDepthExtended).
		SetReasoningEffort(entchat.ReasoningEffortHigh).
		SetAgentLoop(entchat.AgentLoopAdvanced).
		SetVoiceAutoplay(true).
		Save(ctx)
	require.NoError(t, err)

	// Branch after the second assistant reply (index 3 = a1). No checkpoints: copy from the start.
	res, err := ds.ForkChat(ctx, f.userID, models.ForkChatParams{
		ParentChatID:   f.chatID,
		MessageID:      f.messageIDs[3],
		IncludeMessage: true,
	})
	require.NoError(t, err)
	require.Equal(t, 4, res.CopiedMessages)
	require.Equal(t, models.ForkContextFromThreadStart, res.ContextFrom)
	require.NotNil(t, res.CopiedFromMessageID)
	require.Equal(t, f.messageIDs[0], *res.CopiedFromMessageID)
	require.False(t, res.NeedsRehydration)

	branch := res.Chat
	require.NotEqual(t, f.chatID, branch.ID)
	require.Equal(t, "What if: Trip plans", branch.Name)
	require.Equal(t, f.modelID, branch.ModelID)
	require.Equal(t, f.personalityID, branch.PersonalityID)
	require.Equal(t, []string{"travel"}, branch.Tags)
	require.False(t, branch.IsAutoMood)
	require.NotNil(t, branch.ForkedFromChatID)
	require.Equal(t, f.chatID, *branch.ForkedFromChatID)
	require.Equal(t, f.messageIDs[3], *branch.ForkedFromMessageID)
	require.NotNil(t, branch.LastMessageTime)
	require.True(t, branch.LastMessageTime.Equal(f.sentAt(3)))

	row := forkRow(t, ds, branch.ID)
	require.NotNil(t, row.ContextDepth)
	require.Equal(t, entchat.ContextDepthExtended, *row.ContextDepth)
	require.NotNil(t, row.ReasoningEffort)
	require.Equal(t, entchat.ReasoningEffortHigh, *row.ReasoningEffort)
	require.NotNil(t, row.AgentLoop)
	require.Equal(t, entchat.AgentLoopAdvanced, *row.AgentLoop)
	require.NotNil(t, row.VoiceAutoplay)
	require.True(t, *row.VoiceAutoplay)
	require.Equal(t, entchat.ContextScopeAccount, row.ContextScope)
	require.Empty(t, row.CheckpointSummary)
	require.Nil(t, row.LastCheckpointAt)
	require.Zero(t, row.CheckpointUserMessageCount)

	msgs := branchMessages(t, ds, branch.ID)
	require.Len(t, msgs, 4)
	for _, m := range msgs {
		require.Empty(t, m.ResponseID, "provider response ids are not copied")
		require.False(t, m.Bookmarked, "bookmarks are not copied")
		require.True(t, m.SentAt.Before(f.sentAt(4)))
	}

	// The parent is untouched.
	require.Len(t, branchMessages(t, ds, f.chatID), 6)
}

func TestForkChat_ExcludeMessageEndsBeforeUserTurn(t *testing.T) {
	t.Parallel()
	ds, cleanup := newChatForkTestDatastore(t)
	defer cleanup()
	f := seedForkThread(t, ds, 3)

	// "What if I'd said…" on u1 (index 2): branch holds u0, a0 only.
	res, err := ds.ForkChat(context.Background(), f.userID, models.ForkChatParams{
		ParentChatID: f.chatID,
		MessageID:    f.messageIDs[2],
		Name:         "Plan B",
	})
	require.NoError(t, err)
	require.Equal(t, 2, res.CopiedMessages)
	require.Equal(t, "Plan B", res.Chat.Name)
	require.Len(t, branchMessages(t, ds, res.Chat.ID), 2)
}

func TestForkChat_ExcludingFirstMessageCreatesEmptyBranch(t *testing.T) {
	t.Parallel()
	ds, cleanup := newChatForkTestDatastore(t)
	defer cleanup()
	f := seedForkThread(t, ds, 1)

	res, err := ds.ForkChat(context.Background(), f.userID, models.ForkChatParams{
		ParentChatID: f.chatID,
		MessageID:    f.messageIDs[0],
	})
	require.NoError(t, err)
	require.Zero(t, res.CopiedMessages)
	require.Nil(t, res.CopiedFromMessageID)
	require.Equal(t, models.ForkContextFromThreadStart, res.ContextFrom)
	require.False(t, res.NeedsRehydration)
	require.Empty(t, branchMessages(t, ds, res.Chat.ID))
}

// TestForkChat_BaseCheckpointSelection pins the n-1 rule (ADR 0x063): the branch starts from the
// second-to-last checkpoint whose boundary is strictly before the last copied message, copies only
// the messages after that boundary, and counts its checkpoint cadence from the newest one.
func TestForkChat_BaseCheckpointSelection(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name        string
		checkpoints []int // reply indexes (2i+1) whose turns tripped a checkpoint
		pivot       int
		include     bool
		wantSource  models.ForkContextSource
		wantFirst   int // index of the first copied parent message
		wantLast    int // index of the last copied parent message
		wantSummary string
		wantCount   int
	}{
		{name: "no checkpoints copies from the start", pivot: 9, include: true,
			wantSource: models.ForkContextFromThreadStart, wantFirst: 0, wantLast: 9, wantCount: 0},
		{name: "one checkpoint is not enough for a base", checkpoints: []int{3}, pivot: 9, include: true,
			wantSource: models.ForkContextFromThreadStart, wantFirst: 0, wantLast: 9, wantCount: 2},
		{name: "two checkpoints start from the first", checkpoints: []int{3, 7}, pivot: 9, include: true,
			wantSource: models.ForkContextFromCheckpoint, wantFirst: 4, wantLast: 9, wantSummary: summaryFor(3), wantCount: 2},
		{name: "four checkpoints start from the third", checkpoints: []int{3, 7, 11, 15}, pivot: 17, include: true,
			wantSource: models.ForkContextFromCheckpoint, wantFirst: 12, wantLast: 17, wantSummary: summaryFor(11), wantCount: 2},
		{name: "later checkpoints are not eligible", checkpoints: []int{3, 7, 11, 15}, pivot: 9, include: true,
			wantSource: models.ForkContextFromCheckpoint, wantFirst: 4, wantLast: 9, wantSummary: summaryFor(3), wantCount: 2},
		{name: "a checkpoint at the last copied message is not eligible", checkpoints: []int{3, 7, 11}, pivot: 11, include: true,
			wantSource: models.ForkContextFromCheckpoint, wantFirst: 4, wantLast: 11, wantSummary: summaryFor(3), wantCount: 2},
		{name: "excluding the pivot moves the last copied message back", checkpoints: []int{3, 7}, pivot: 8, include: false,
			wantSource: models.ForkContextFromThreadStart, wantFirst: 0, wantLast: 7, wantCount: 2},
		{name: "including the pivot keeps the checkpoint before it", checkpoints: []int{3, 7}, pivot: 8, include: true,
			wantSource: models.ForkContextFromCheckpoint, wantFirst: 4, wantLast: 8, wantSummary: summaryFor(3), wantCount: 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ds, cleanup := newChatForkTestDatastore(t)
			defer cleanup()
			f := seedForkThread(t, ds, 10)
			addForkCheckpoints(t, ds, f, tc.checkpoints...)

			res, err := ds.ForkChat(context.Background(), f.userID, models.ForkChatParams{
				ParentChatID:   f.chatID,
				MessageID:      f.messageIDs[tc.pivot],
				IncludeMessage: tc.include,
			})
			require.NoError(t, err)
			require.Equal(t, tc.wantSource, res.ContextFrom)
			require.False(t, res.NeedsRehydration)
			require.Equal(t, tc.wantLast-tc.wantFirst+1, res.CopiedMessages)
			require.Equal(t, f.messageIDs[tc.wantFirst], *res.CopiedFromMessageID)

			msgs := branchMessages(t, ds, res.Chat.ID)
			require.Len(t, msgs, res.CopiedMessages)
			require.True(t, msgs[0].SentAt.Equal(f.sentAt(tc.wantFirst)))
			require.True(t, msgs[len(msgs)-1].SentAt.Equal(f.sentAt(tc.wantLast)))

			row := forkRow(t, ds, res.Chat.ID)
			require.Equal(t, tc.wantSummary, row.CheckpointSummary)
			require.Equal(t, tc.wantCount, row.CheckpointUserMessageCount)
			if tc.wantSource == models.ForkContextFromCheckpoint {
				// The window starts one microsecond after the base boundary: exactly the copies.
				require.NotNil(t, row.LastCheckpointAt)
				require.True(t, row.LastCheckpointAt.Equal(f.sentAt(tc.wantFirst-1).Add(time.Microsecond)))
				require.True(t, msgs[0].SentAt.After(*row.LastCheckpointAt) || msgs[0].SentAt.Equal(*row.LastCheckpointAt))
			} else {
				require.Nil(t, row.LastCheckpointAt)
			}
			require.Empty(t, row.RehydrationState)
		})
	}
}

func TestForkChat_SkipsCheckpointsWithoutSummary(t *testing.T) {
	t.Parallel()
	ds, cleanup := newChatForkTestDatastore(t)
	defer cleanup()
	f := seedForkThread(t, ds, 8)
	addForkCheckpoint(t, ds, f, 3, "", summaryFor(3), f.base.Add(time.Hour))
	addForkCheckpoint(t, ds, f, 7, summaryFor(3), "", f.base.Add(time.Hour+time.Minute)) // never finished
	addForkCheckpoint(t, ds, f, 11, summaryFor(3), summaryFor(11), f.base.Add(time.Hour+2*time.Minute))

	res, err := ds.ForkChat(context.Background(), f.userID, models.ForkChatParams{
		ParentChatID: f.chatID, MessageID: f.messageIDs[13], IncludeMessage: true,
	})
	require.NoError(t, err)
	require.Equal(t, models.ForkContextFromCheckpoint, res.ContextFrom)
	require.Equal(t, f.messageIDs[4], *res.CopiedFromMessageID, "the unfinished checkpoint is not the base")
	row := forkRow(t, ds, res.Chat.ID)
	require.Equal(t, summaryFor(3), row.CheckpointSummary)
	require.Equal(t, 4, row.CheckpointUserMessageCount, "replies a2..a5, through the newest usable checkpoint")
}

func TestForkChat_SkipsSupersededBoundaryAndMessages(t *testing.T) {
	t.Parallel()
	ds, cleanup := newChatForkTestDatastore(t)
	defer cleanup()
	f := seedForkThread(t, ds, 8)
	ctx := context.Background()
	addForkCheckpoints(t, ds, f, 3, 7, 11)
	// a5 (index 11) was regenerated: its checkpoint's boundary is gone from the conversation.
	_, err := ds.dbClient.ChatMessage.UpdateOneID(f.messageIDs[11]).SetSupersededAt(f.sentAt(11).Add(time.Second)).Save(ctx)
	require.NoError(t, err)

	res, err := ds.ForkChat(ctx, f.userID, models.ForkChatParams{
		ParentChatID: f.chatID, MessageID: f.messageIDs[13], IncludeMessage: true,
	})
	require.NoError(t, err)
	require.Equal(t, models.ForkContextFromCheckpoint, res.ContextFrom)
	require.Equal(t, f.messageIDs[4], *res.CopiedFromMessageID, "base is a1: a3 is the newest usable checkpoint")
	require.Equal(t, 9, res.CopiedMessages, "u2..a6 without the superseded a5")
	for _, m := range branchMessages(t, ds, res.Chat.ID) {
		require.False(t, m.SentAt.Equal(f.sentAt(11)), "superseded messages are never copied")
	}
	require.Equal(t, summaryFor(3), forkRow(t, ds, res.Chat.ID).CheckpointSummary)

	// A superseded message is not a branch point.
	_, err = ds.ForkChat(ctx, f.userID, models.ForkChatParams{ParentChatID: f.chatID, MessageID: f.messageIDs[11], IncludeMessage: true})
	require.ErrorIs(t, err, ErrForkMessageNotFound)
}

func TestForkChat_RerunCheckpointCountsOnce(t *testing.T) {
	t.Parallel()
	ds, cleanup := newChatForkTestDatastore(t)
	defer cleanup()
	f := seedForkThread(t, ds, 6)
	addForkCheckpoint(t, ds, f, 3, "", summaryFor(3), f.base.Add(time.Hour))
	addForkCheckpoint(t, ds, f, 7, summaryFor(3), "first try", f.base.Add(time.Hour+time.Minute))
	addForkCheckpoint(t, ds, f, 7, summaryFor(3), summaryFor(7), f.base.Add(time.Hour+2*time.Minute))

	res, err := ds.ForkChat(context.Background(), f.userID, models.ForkChatParams{
		ParentChatID: f.chatID, MessageID: f.messageIDs[9], IncludeMessage: true,
	})
	require.NoError(t, err)
	require.Equal(t, models.ForkContextFromCheckpoint, res.ContextFrom)
	require.Equal(t, summaryFor(3), forkRow(t, ds, res.Chat.ID).CheckpointSummary, "two events at one boundary are one checkpoint")
}

func TestForkChat_MissingBaseSnapshotFallsBackToOlderBase(t *testing.T) {
	t.Parallel()
	ds, cleanup := newChatForkTestDatastore(t)
	defer cleanup()
	f := seedForkThread(t, ds, 8)
	addForkCheckpoint(t, ds, f, 3, "", summaryFor(3), f.base.Add(time.Hour))
	gone := addForkCheckpoint(t, ds, f, 7, summaryFor(3), summaryFor(7), f.base.Add(time.Hour+time.Minute))
	addForkCheckpoint(t, ds, f, 11, summaryFor(7), summaryFor(11), f.base.Add(time.Hour+2*time.Minute))
	require.NoError(t, ds.dbClient.CheckpointSnapshot.DeleteOneID(gone).Exec(context.Background()))

	res, err := ds.ForkChat(context.Background(), f.userID, models.ForkChatParams{
		ParentChatID: f.chatID, MessageID: f.messageIDs[13], IncludeMessage: true,
	})
	require.NoError(t, err)
	require.Equal(t, models.ForkContextFromCheckpoint, res.ContextFrom)
	require.Equal(t, f.messageIDs[4], *res.CopiedFromMessageID)
	require.Equal(t, summaryFor(3), forkRow(t, ds, res.Chat.ID).CheckpointSummary)
}

func TestForkChat_CopiesToolCalls(t *testing.T) {
	t.Parallel()
	ds, cleanup := newChatForkTestDatastore(t)
	defer cleanup()
	f := seedForkThread(t, ds, 2)
	ctx := context.Background()
	calledAt := f.sentAt(1).Add(-time.Second)
	parentCall, err := ds.dbClient.ToolCall.Create().
		SetChatMessageID(f.messageIDs[1]).
		SetToolName("web_search").
		SetToolInput(`{"q":"lisbon"}`).
		SetToolOutput("results").
		SetStep(2).
		SetCreatedAt(calledAt).
		SetUpdatedAt(calledAt).
		Save(ctx)
	require.NoError(t, err)

	res, err := ds.ForkChat(ctx, f.userID, models.ForkChatParams{ParentChatID: f.chatID, MessageID: f.messageIDs[3], IncludeMessage: true})
	require.NoError(t, err)

	copied := branchMessages(t, ds, res.Chat.ID)
	require.Len(t, copied, 4)
	calls, err := ds.dbClient.ToolCall.Query().
		Where(toolcall.HasChatMessageWith(chatmessage.HasChatWith(entchat.ID(res.Chat.ID)))).
		WithChatMessage().
		All(ctx)
	require.NoError(t, err)
	require.Len(t, calls, 1)
	require.NotEqual(t, parentCall.ID, calls[0].ID)
	require.Equal(t, copied[1].ID, calls[0].Edges.ChatMessage.ID, "re-pointed at the copy of a0")
	require.Equal(t, "web_search", calls[0].ToolName)
	require.Equal(t, `{"q":"lisbon"}`, calls[0].ToolInput)
	require.Equal(t, "results", calls[0].ToolOutput)
	require.Equal(t, 2, calls[0].Step)
	require.True(t, calls[0].CreatedAt.Equal(calledAt))

	// The parent keeps its own call.
	n, err := ds.dbClient.ToolCall.Query().Where(toolcall.HasChatMessageWith(chatmessage.ID(f.messageIDs[1]))).Count(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, n)
}

func TestForkChat_SandboxStaysSandboxed(t *testing.T) {
	t.Parallel()
	ds, cleanup := newChatForkTestDatastore(t)
	defer cleanup()
	f := seedForkThread(t, ds, 2)
	ctx := context.Background()
	_, err := ds.dbClient.Chat.UpdateOneID(f.chatID).SetContextScope(entchat.ContextScopeSandbox).Save(ctx)
	require.NoError(t, err)
	require.NoError(t, ds.UpdateSandboxScratchpad(ctx, f.userID, f.chatID, f.personalityID, "sandbox notes"))

	res, err := ds.ForkChat(ctx, f.userID, models.ForkChatParams{ParentChatID: f.chatID, MessageID: f.messageIDs[3], IncludeMessage: true})
	require.NoError(t, err)
	require.Equal(t, entchat.ContextScopeSandbox, forkRow(t, ds, res.Chat.ID).ContextScope)
	pad, err := ds.GetSandboxScratchpad(ctx, f.userID, res.Chat.ID, f.personalityID)
	require.NoError(t, err)
	require.Equal(t, "sandbox notes", pad)
}

// Threads with no usable checkpoint events keep the full-prefix behaviour: reuse the parent's
// summary when it ends at or before the branch point, otherwise summarize the branch afresh.
func TestForkChat_FullPrefixReusesCheckpointWhenBranchIsAfterIt(t *testing.T) {
	t.Parallel()
	ds, cleanup := newChatForkTestDatastore(t)
	defer cleanup()
	f := seedForkThread(t, ds, 4)
	checkpointAt := f.sentAt(2) // window starts at u1
	_, err := ds.dbClient.Chat.UpdateOneID(f.chatID).
		SetCheckpointSummary("They chose Lisbon.").
		SetCheckpointUserMessageCount(1).
		SetLastCheckpointAt(checkpointAt).
		Save(context.Background())
	require.NoError(t, err)

	res, err := ds.ForkChat(context.Background(), f.userID, models.ForkChatParams{
		ParentChatID:   f.chatID,
		MessageID:      f.messageIDs[5], // a2, after the checkpoint
		IncludeMessage: true,
	})
	require.NoError(t, err)
	require.Equal(t, models.ForkContextFullPrefix, res.ContextFrom)
	require.False(t, res.NeedsRehydration)
	require.Equal(t, 6, res.CopiedMessages)

	row := forkRow(t, ds, res.Chat.ID)
	require.Equal(t, "They chose Lisbon.", row.CheckpointSummary)
	require.Equal(t, 1, row.CheckpointUserMessageCount)
	require.NotNil(t, row.LastCheckpointAt)
	require.True(t, row.LastCheckpointAt.Equal(checkpointAt))
	require.Empty(t, row.RehydrationState)
}

func TestForkChat_FullPrefixRehydratesWhenCheckpointIsAfterBranchPoint(t *testing.T) {
	t.Parallel()
	ds, cleanup := newChatForkTestDatastore(t)
	defer cleanup()
	f := seedForkThread(t, ds, 4)
	_, err := ds.dbClient.Chat.UpdateOneID(f.chatID).
		SetCheckpointSummary("Summary that mentions the future.").
		SetCheckpointUserMessageCount(3).
		SetLastCheckpointAt(f.sentAt(6)).
		Save(context.Background())
	require.NoError(t, err)

	res, err := ds.ForkChat(context.Background(), f.userID, models.ForkChatParams{
		ParentChatID:   f.chatID,
		MessageID:      f.messageIDs[1], // a0, before the checkpoint
		IncludeMessage: true,
	})
	require.NoError(t, err)
	require.Equal(t, models.ForkContextFullPrefix, res.ContextFrom)
	require.True(t, res.NeedsRehydration)

	row := forkRow(t, ds, res.Chat.ID)
	require.Empty(t, row.CheckpointSummary, "the parent's summary covers turns the branch never had")
	require.Nil(t, row.LastCheckpointAt)
	require.Equal(t, models.RehydrationStatePending, row.RehydrationState)
}

// A parent whose checkpoint log starts from an existing summary (an import or an older thread)
// cannot copy "from the start" without a base: that would replay already-summarized history.
func TestForkChat_PreLogSummaryWithoutBaseUsesFullPrefix(t *testing.T) {
	t.Parallel()
	ds, cleanup := newChatForkTestDatastore(t)
	defer cleanup()
	f := seedForkThread(t, ds, 6)
	_, err := ds.dbClient.Chat.UpdateOneID(f.chatID).
		SetCheckpointSummary(summaryFor(7)).
		SetCheckpointUserMessageCount(4).
		SetLastCheckpointAt(f.sentAt(7).Add(time.Microsecond)).
		Save(context.Background())
	require.NoError(t, err)
	addForkCheckpoint(t, ds, f, 7, "summary from before the log", summaryFor(7), f.base.Add(time.Hour))

	res, err := ds.ForkChat(context.Background(), f.userID, models.ForkChatParams{
		ParentChatID: f.chatID, MessageID: f.messageIDs[9], IncludeMessage: true,
	})
	require.NoError(t, err)
	require.Equal(t, models.ForkContextFullPrefix, res.ContextFrom)
	require.Equal(t, 10, res.CopiedMessages)
	require.False(t, res.NeedsRehydration, "the parent's summary ends before the branch point")
	require.Equal(t, summaryFor(7), forkRow(t, ds, res.Chat.ID).CheckpointSummary)

	// With two eligible checkpoints the log is enough, even for an imported thread.
	_, err = ds.dbClient.Chat.UpdateOneID(f.chatID).SetSource("openai").Save(context.Background())
	require.NoError(t, err)
	addForkCheckpoint(t, ds, f, 9, summaryFor(7), summaryFor(9), f.base.Add(time.Hour+time.Minute))
	res, err = ds.ForkChat(context.Background(), f.userID, models.ForkChatParams{
		ParentChatID: f.chatID, MessageID: f.messageIDs[11], IncludeMessage: true,
	})
	require.NoError(t, err)
	require.Equal(t, models.ForkContextFromCheckpoint, res.ContextFrom)
	require.Equal(t, f.messageIDs[8], *res.CopiedFromMessageID)
	require.Equal(t, summaryFor(7), forkRow(t, ds, res.Chat.ID).CheckpointSummary)
}

func TestForkChat_NotFoundCases(t *testing.T) {
	t.Parallel()
	ds, cleanup := newChatForkTestDatastore(t)
	defer cleanup()
	f := seedForkThread(t, ds, 1)
	other := seedForkThread(t, ds, 1)

	_, err := ds.ForkChat(context.Background(), f.userID, models.ForkChatParams{ParentChatID: uuid.New(), MessageID: f.messageIDs[0]})
	require.ErrorIs(t, err, ErrChatNotFound)

	// Another user's chat is invisible.
	_, err = ds.ForkChat(context.Background(), f.userID, models.ForkChatParams{ParentChatID: other.chatID, MessageID: other.messageIDs[0]})
	require.ErrorIs(t, err, ErrChatNotFound)

	// A message from a different thread can't be the branch point.
	_, err = ds.ForkChat(context.Background(), f.userID, models.ForkChatParams{ParentChatID: f.chatID, MessageID: other.messageIDs[0]})
	require.ErrorIs(t, err, ErrForkMessageNotFound)
}

// Checkpoint events of another account never shape a branch, even if they name the chat.
func TestForkChat_IgnoresOtherUsersCheckpoints(t *testing.T) {
	t.Parallel()
	ds, cleanup := newChatForkTestDatastore(t)
	defer cleanup()
	f := seedForkThread(t, ds, 6)
	intruder := f
	intruder.userID = createAgentJobTestUser(t, ds)
	addForkCheckpoints(t, ds, intruder, 3, 7)

	res, err := ds.ForkChat(context.Background(), f.userID, models.ForkChatParams{ParentChatID: f.chatID, MessageID: f.messageIDs[9], IncludeMessage: true})
	require.NoError(t, err)
	require.Equal(t, models.ForkContextFromThreadStart, res.ContextFrom)
	require.Empty(t, forkRow(t, ds, res.Chat.ID).CheckpointSummary)
}

func TestBranchOmitsParentHistory(t *testing.T) {
	t.Parallel()
	ds, cleanup := newChatForkTestDatastore(t)
	defer cleanup()
	f := seedForkThread(t, ds, 6)
	ctx := context.Background()
	addForkCheckpoints(t, ds, f, 3, 7)

	fromStart, err := ds.ForkChat(ctx, f.userID, models.ForkChatParams{ParentChatID: f.chatID, MessageID: f.messageIDs[5], IncludeMessage: true})
	require.NoError(t, err)
	fromCheckpoint, err := ds.ForkChat(ctx, f.userID, models.ForkChatParams{ParentChatID: f.chatID, MessageID: f.messageIDs[9], IncludeMessage: true})
	require.NoError(t, err)
	require.Equal(t, models.ForkContextFromCheckpoint, fromCheckpoint.ContextFrom)
	empty, err := ds.ForkChat(ctx, f.userID, models.ForkChatParams{ParentChatID: f.chatID, MessageID: f.messageIDs[0]})
	require.NoError(t, err)

	omits, err := ds.BranchOmitsParentHistory(ctx, f.userID, fromStart.Chat.ID, f.chatID)
	require.NoError(t, err)
	require.False(t, omits)
	omits, err = ds.BranchOmitsParentHistory(ctx, f.userID, fromCheckpoint.Chat.ID, f.chatID)
	require.NoError(t, err)
	require.True(t, omits)
	omits, err = ds.BranchOmitsParentHistory(ctx, f.userID, empty.Chat.ID, f.chatID)
	require.NoError(t, err)
	require.False(t, omits)

	other := createAgentJobTestUser(t, ds)
	omits, err = ds.BranchOmitsParentHistory(ctx, other, fromCheckpoint.Chat.ID, f.chatID)
	require.NoError(t, err)
	require.False(t, omits, "another account learns nothing")
}

func TestListChatBranchesAndGetChatName(t *testing.T) {
	t.Parallel()
	ds, cleanup := newChatForkTestDatastore(t)
	defer cleanup()
	f := seedForkThread(t, ds, 2)
	ctx := context.Background()

	first, err := ds.ForkChat(ctx, f.userID, models.ForkChatParams{ParentChatID: f.chatID, MessageID: f.messageIDs[1], IncludeMessage: true, Name: "one"})
	require.NoError(t, err)
	second, err := ds.ForkChat(ctx, f.userID, models.ForkChatParams{ParentChatID: f.chatID, MessageID: f.messageIDs[2], Name: "two"})
	require.NoError(t, err)
	// A branch of a branch is listed under its own parent, not the root.
	_, err = ds.ForkChat(ctx, f.userID, models.ForkChatParams{ParentChatID: first.Chat.ID, MessageID: firstMessageID(t, ds, first.Chat.ID), IncludeMessage: true})
	require.NoError(t, err)

	branches, err := ds.ListChatBranches(ctx, f.userID, f.chatID)
	require.NoError(t, err)
	require.Len(t, branches, 2)
	ids := map[uuid.UUID]string{}
	for _, b := range branches {
		ids[b.ID] = b.Name
		require.NotNil(t, b.ForkedFromMessageID)
	}
	require.Equal(t, "one", ids[first.Chat.ID])
	require.Equal(t, "two", ids[second.Chat.ID])

	// Another user sees none of them.
	other := seedForkThread(t, ds, 1)
	none, err := ds.ListChatBranches(ctx, other.userID, f.chatID)
	require.NoError(t, err)
	require.Empty(t, none)

	name, err := ds.GetChatName(ctx, f.userID, f.chatID)
	require.NoError(t, err)
	require.Equal(t, "Trip plans", name)
	_, err = ds.GetChatName(ctx, other.userID, f.chatID)
	require.ErrorIs(t, err, ErrChatNotFound)
}

func firstMessageID(t *testing.T, ds *Datastore, chatID uuid.UUID) uuid.UUID {
	t.Helper()
	id, err := ds.dbClient.ChatMessage.Query().
		Where(chatmessage.HasChatWith(entchat.ID(chatID))).
		Order(chatmessage.BySentAt()).
		FirstID(context.Background())
	require.NoError(t, err)
	return id
}

func TestForkNeedsRehydration(t *testing.T) {
	t.Parallel()
	branchPoint := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	before, after := branchPoint.Add(-time.Hour), branchPoint.Add(time.Hour)
	imported := "openai"

	cases := []struct {
		name   string
		parent models.Chat
		copied int
		want   bool
	}{
		{"empty branch never rehydrates", models.Chat{LastCheckpointAt: &after}, 0, false},
		{"native thread without checkpoint", models.Chat{}, 10, false},
		{"unsummarized import", models.Chat{Source: &imported}, 10, true},
		{"checkpoint before branch point is reusable", models.Chat{LastCheckpointAt: &before}, 10, false},
		{"checkpoint at branch point is reusable", models.Chat{LastCheckpointAt: &branchPoint}, 10, false},
		{"checkpoint after branch point leaks the future", models.Chat{LastCheckpointAt: &after}, 10, true},
		{"parent still rehydrating", models.Chat{LastCheckpointAt: &before, RehydrationState: models.RehydrationStateProcessing}, 10, true},
		{"parent rehydration failed", models.Chat{Source: &imported, RehydrationState: models.RehydrationStateFailed}, 10, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			parent := tc.parent
			require.Equal(t, tc.want, forkNeedsRehydration(&parent, branchPoint, tc.copied))
		})
	}
}

func TestForkChatName(t *testing.T) {
	t.Parallel()
	require.Equal(t, "What if: Trip plans", forkChatName("", "Trip plans"))
	require.Equal(t, "What if: Untitled thread", forkChatName("  ", " "))
	require.Equal(t, "Custom", forkChatName("  Custom ", "Trip plans"))
	long := forkChatName("", string(make([]rune, 300)))
	require.LessOrEqual(t, len([]rune(long)), maxForkNameLength)
}
