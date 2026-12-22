package datastore

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/ent"
	entchat "github.com/theimaginaryfoundation/what-iff/ent/chat"
	"github.com/theimaginaryfoundation/what-iff/ent/chatmessage"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

func TestForkChat_MessageIDMapNamesEachCopy(t *testing.T) {
	t.Parallel()
	ds, cleanup := newChatForkTestDatastore(t)
	defer cleanup()
	f := seedForkThread(t, ds, 3)

	res, err := ds.ForkChat(context.Background(), f.userID, models.ForkChatParams{
		ParentChatID: f.chatID, MessageID: f.messageIDs[3], IncludeMessage: true,
	})
	require.NoError(t, err)

	copied := branchMessages(t, ds, res.Chat.ID)
	require.Len(t, copied, 4)
	require.Len(t, res.MessageIDMap, 4)
	for i, m := range copied {
		require.Equal(t, m.ID, res.MessageIDMap[f.messageIDs[i]], "parent message %d maps to its copy", i)
	}
	_, mapped := res.MessageIDMap[f.messageIDs[4]]
	require.False(t, mapped, "a message after the branch point is not copied, so not mapped")
}

func TestForkChat_EmptyBranchHasAnEmptyMap(t *testing.T) {
	t.Parallel()
	ds, cleanup := newChatForkTestDatastore(t)
	defer cleanup()
	f := seedForkThread(t, ds, 2)

	res, err := ds.ForkChat(context.Background(), f.userID, models.ForkChatParams{
		ParentChatID: f.chatID, MessageID: f.messageIDs[0],
	})
	require.NoError(t, err)
	require.Empty(t, res.MessageIDMap)
}

func TestForkChatHook_RunsInTheForkTransaction(t *testing.T) {
	t.Parallel()
	ds, cleanup := newChatForkTestDatastore(t)
	defer cleanup()
	f := seedForkThread(t, ds, 2)
	ctx := context.Background()

	var seen forkChatCopy
	res, err := ds.forkChat(ctx, f.userID, models.ForkChatParams{
		ParentChatID: f.chatID, MessageID: f.messageIDs[3], IncludeMessage: true,
	}, func(ctx context.Context, tx *ent.Tx, fork forkChatCopy) error {
		seen = fork
		// The branch and its copies are visible inside the transaction.
		n, err := tx.ChatMessage.Query().Where(chatmessage.HasChatWith(entchat.ID(fork.BranchID))).Count(ctx)
		require.NoError(t, err)
		require.Equal(t, 4, n)
		// What the hook does to its map is its own.
		delete(fork.MessageIDs, f.messageIDs[0])
		return tx.Chat.UpdateOneID(fork.BranchID).SetName("renamed in the hook").Exec(ctx)
	})
	require.NoError(t, err)
	require.Equal(t, f.chatID, seen.ParentID)
	require.Equal(t, res.Chat.ID, seen.BranchID)
	require.Len(t, res.MessageIDMap, 4, "the result's map is not the hook's")
	require.Equal(t, "renamed in the hook", forkRow(t, ds, res.Chat.ID).Name, "the hook's write commits with the fork")
}

func TestForkChatHook_ErrorRollsTheForkBack(t *testing.T) {
	t.Parallel()
	ds, cleanup := newChatForkTestDatastore(t)
	defer cleanup()
	f := seedForkThread(t, ds, 2)
	ctx := context.Background()

	boom := errors.New("boom")
	var branchID uuid.UUID
	_, err := ds.forkChat(ctx, f.userID, models.ForkChatParams{
		ParentChatID: f.chatID, MessageID: f.messageIDs[3], IncludeMessage: true,
	}, func(_ context.Context, _ *ent.Tx, fork forkChatCopy) error {
		branchID = fork.BranchID
		return boom
	})
	require.ErrorIs(t, err, boom)
	require.NotEqual(t, uuid.Nil, branchID)

	exists, err := ds.dbClient.Chat.Query().Where(entchat.ID(branchID)).Exist(ctx)
	require.NoError(t, err)
	require.False(t, exists, "no branch is left behind")
	require.Empty(t, branchMessages(t, ds, branchID))
	require.Len(t, branchMessages(t, ds, f.chatID), 4, "the parent is untouched")
}
