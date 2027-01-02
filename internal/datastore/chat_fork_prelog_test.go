package datastore

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// forkAt branches the fixture thread through message idx and returns the result and the new row.
func forkAt(t *testing.T, ds *Datastore, f forkFixture, idx int) (*models.ForkChatResult, *ent.Chat) {
	t.Helper()
	res, err := ds.ForkChat(context.Background(), f.userID, models.ForkChatParams{ParentChatID: f.chatID, MessageID: f.messageIDs[idx], IncludeMessage: true})
	require.NoError(t, err)
	return res, forkRow(t, ds, res.Chat.ID)
}

// A thread whose summary its checkpoint log does not explain (an import, a rehydrated or an older
// thread) is branched from a summary it already has when that covers only history the branch
// shares, and copied from its start otherwise (ADR 0x063 section 6).
func TestForkChat_ThreadsSummarizedBeforeTheCheckpointLog(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	// summarize gives the thread a summary of the messages before index windowStart.
	summarize := func(t *testing.T, ds *Datastore, f forkFixture, windowStart int) {
		t.Helper()
		require.NoError(t, ds.dbClient.Chat.UpdateOneID(f.chatID).
			SetCheckpointSummary("They chose Lisbon.").
			SetCheckpointUserMessageCount(windowStart/2).
			SetLastCheckpointAt(f.sentAt(windowStart)).
			SetRehydrationState(models.RehydrationStateReady).
			SetSource("openai").
			Exec(ctx))
	}
	setup := func(t *testing.T, turns int) (*Datastore, forkFixture) {
		t.Helper()
		ds, cleanup := newChatForkTestDatastore(t)
		t.Cleanup(cleanup)
		return ds, seedForkThread(t, ds, turns)
	}

	t.Run("branch point in the live window starts from the current summary", func(t *testing.T) {
		t.Parallel()
		ds, f := setup(t, 6)
		summarize(t, ds, f, 4)
		res, branch := forkAt(t, ds, f, 7)
		require.Equal(t, models.ForkContextFromCheckpoint, res.ContextFrom)
		require.Equal(t, f.messageIDs[4], *res.CopiedFromMessageID)
		require.Equal(t, 4, res.CopiedMessages)
		require.Equal(t, "They chose Lisbon.", branch.CheckpointSummary)
		require.True(t, f.sentAt(4).Equal(*branch.LastCheckpointAt))
		require.Zero(t, branch.CheckpointUserMessageCount, "both copied replies are new since the summary")
		require.Empty(t, branch.RehydrationState)
		require.Empty(t, branch.Source, "a branch is not an import")
	})

	t.Run("branch point inside the summarized part copies from the start, without the summary", func(t *testing.T) {
		t.Parallel()
		ds, f := setup(t, 6)
		summarize(t, ds, f, 8)
		res, branch := forkAt(t, ds, f, 5)
		require.Equal(t, models.ForkContextFromThreadStart, res.ContextFrom)
		require.Equal(t, 6, res.CopiedMessages)
		require.Empty(t, branch.CheckpointSummary, "the summary covers turns the branch does not share")
		require.Nil(t, branch.LastCheckpointAt)
		require.Empty(t, branch.RehydrationState, "a reply reads this much without a summary")
	})

	t.Run("a long copy is summarized on first use", func(t *testing.T) {
		t.Parallel()
		ds, f := setup(t, 30)
		require.NoError(t, ds.dbClient.Chat.UpdateOneID(f.chatID).SetSource("openai").Exec(ctx))
		for _, tc := range []struct {
			through int
			want    string
		}{{49, models.RehydrationStateNone}, {51, models.RehydrationStateStale}} {
			res, branch := forkAt(t, ds, f, tc.through)
			require.Equal(t, tc.through+1, res.CopiedMessages)
			require.Equal(t, tc.want, branch.RehydrationState)
			claimed, err := ds.ClaimChatRehydration(ctx, f.userID, branch.ID, false)
			require.NoError(t, err)
			require.Equal(t, tc.want == models.RehydrationStateStale, claimed)
		}
	})

	t.Run("one logged checkpoint is enough, and two use the normal rule", func(t *testing.T) {
		t.Parallel()
		ds, f := setup(t, 6)
		summarize(t, ds, f, 2)
		addForkCheckpoint(t, ds, f, 7, "They chose Lisbon.", summaryFor(7), f.base.Add(time.Hour))
		require.NoError(t, ds.dbClient.Chat.UpdateOneID(f.chatID).
			SetCheckpointSummary(summaryFor(7)).
			SetLastCheckpointAt(f.sentAt(7).Add(time.Microsecond)).
			Exec(ctx))

		res, branch := forkAt(t, ds, f, 9)
		require.Equal(t, f.messageIDs[8], *res.CopiedFromMessageID)
		require.Equal(t, summaryFor(7), branch.CheckpointSummary)

		addForkCheckpoint(t, ds, f, 9, summaryFor(7), summaryFor(9), f.base.Add(time.Hour+time.Minute))
		res, branch = forkAt(t, ds, f, 11)
		require.Equal(t, f.messageIDs[8], *res.CopiedFromMessageID)
		require.Equal(t, summaryFor(7), branch.CheckpointSummary)
	})
}

// A branch of a long thread starts from a summary, and can itself be branched at any message: from
// that same summary until it has checkpoints of its own to start from.
func TestForkChat_BranchOfABranch(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	ds, cleanup := newChatForkTestDatastore(t)
	defer cleanup()
	f := seedForkThread(t, ds, 10)
	addForkCheckpoints(t, ds, f, 3, 11)
	first, firstRow := forkAt(t, ds, f, 19)
	require.Equal(t, summaryFor(3), firstRow.CheckpointSummary)
	require.Equal(t, 16, first.CopiedMessages, "messages 4-19")

	// The branch as its own fixture: its message i is the original's message i+4.
	b := forkFixture{userID: f.userID, chatID: first.Chat.ID, base: f.sentAt(4)}
	for _, id := range f.messageIDs[4:] {
		b.messageIDs = append(b.messageIDs, first.MessageIDMap[id])
	}
	check := func(idx int, wantFrom uuid.UUID, wantSummary string) {
		t.Helper()
		res, row := forkAt(t, ds, b, idx)
		require.Equal(t, models.ForkContextFromCheckpoint, res.ContextFrom)
		require.Equal(t, wantFrom, *res.CopiedFromMessageID)
		require.Equal(t, wantSummary, row.CheckpointSummary)
		require.Len(t, res.MessageIDMap, res.CopiedMessages)
	}
	check(0, b.messageIDs[0], summaryFor(3))
	check(15, b.messageIDs[0], summaryFor(3))

	// The branch's own first checkpoint replaces its summary with one that covers its own messages.
	// Branching on either side of it still starts from what the branch started from.
	addForkCheckpoint(t, ds, b, 9, summaryFor(3), "own checkpoint 1", f.base.Add(2*time.Hour))
	require.NoError(t, ds.dbClient.Chat.UpdateOneID(b.chatID).
		SetCheckpointSummary("own checkpoint 1").
		SetLastCheckpointAt(b.sentAt(9).Add(time.Microsecond)).
		Exec(ctx))
	check(5, b.messageIDs[0], summaryFor(3))
	check(15, b.messageIDs[0], summaryFor(3))

	// With two of its own the normal rule applies.
	addForkCheckpoint(t, ds, b, 13, "own checkpoint 1", "own checkpoint 2", f.base.Add(3*time.Hour))
	check(15, b.messageIDs[10], "own checkpoint 1")
}

// A branch that was summarized on its first use has a summary of its own messages, which must not
// be taken for the one it started from.
func TestForkChat_BranchOfASummarizedBranch(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	ds, cleanup := newChatForkTestDatastore(t)
	defer cleanup()
	f := seedForkThread(t, ds, 6)
	require.NoError(t, ds.dbClient.Chat.UpdateOneID(f.chatID).
		SetForkedFromChatID(uuid.New()).
		SetCheckpointSummary("through message 5").
		SetLastCheckpointAt(f.sentAt(6)).
		SetRehydrationState(models.RehydrationStateReady).
		Exec(ctx))

	res, branch := forkAt(t, ds, f, 3)
	require.Equal(t, models.ForkContextFromThreadStart, res.ContextFrom)
	require.Empty(t, branch.CheckpointSummary)

	res, branch = forkAt(t, ds, f, 9)
	require.Equal(t, f.messageIDs[6], *res.CopiedFromMessageID)
	require.Equal(t, "through message 5", branch.CheckpointSummary)
}
