package datastore

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// TestForkChat_CopiesFromTheStartOfThePreviousSegment pins ADR 0x063's rule on a 42-message thread
// (messages 0-41) with checkpoints after messages 5 and 25, so its segments are 0-5, 6-25 and 26-41.
// A branch copies from the start of the segment before the one it branches in, verbatim, and starts
// from the summary of everything before that. So the whole previous segment is in the branch (to read
// and, for tenants, to edit), and nothing older is.
func TestForkChat_CopiesFromTheStartOfThePreviousSegment(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name        string
		pivot       int
		include     bool
		wantSource  models.ForkContextSource
		wantFirst   int
		wantLast    int
		wantSummary string
	}{
		{name: "branch at 30 (segment 3) copies 6-30 on the summary of 0-5", pivot: 30, include: true,
			wantSource: models.ForkContextFromCheckpoint, wantFirst: 6, wantLast: 30, wantSummary: summaryFor(5)},
		{name: "branch at 26, the first message of segment 3, still gets all of segment 2", pivot: 26, include: true,
			wantSource: models.ForkContextFromCheckpoint, wantFirst: 6, wantLast: 26, wantSummary: summaryFor(5)},
		{name: "branch at the end of the thread copies 6-41", pivot: 41, include: true,
			wantSource: models.ForkContextFromCheckpoint, wantFirst: 6, wantLast: 41, wantSummary: summaryFor(5)},
		{name: "re-asking 30 ends the branch at 29, still from 6", pivot: 30, include: false,
			wantSource: models.ForkContextFromCheckpoint, wantFirst: 6, wantLast: 29, wantSummary: summaryFor(5)},
		{name: "branch at 25 (segment 2) copies from the thread start", pivot: 25, include: true,
			wantSource: models.ForkContextFromThreadStart, wantFirst: 0, wantLast: 25},
		{name: "branch at 3 (segment 1) copies from the thread start", pivot: 3, include: true,
			wantSource: models.ForkContextFromThreadStart, wantFirst: 0, wantLast: 3},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ds, cleanup := newChatForkTestDatastore(t)
			defer cleanup()
			f := seedForkThread(t, ds, 21) // messages 0-41
			addForkCheckpoints(t, ds, f, 5, 25)

			res, err := ds.ForkChat(context.Background(), f.userID, models.ForkChatParams{
				ParentChatID:   f.chatID,
				MessageID:      f.messageIDs[tc.pivot],
				IncludeMessage: tc.include,
			})
			require.NoError(t, err)
			require.Equal(t, tc.wantSource, res.ContextFrom)
			require.Equal(t, tc.wantLast-tc.wantFirst+1, res.CopiedMessages)
			require.Equal(t, f.messageIDs[tc.wantFirst], *res.CopiedFromMessageID)

			msgs := branchMessages(t, ds, res.Chat.ID)
			require.Len(t, msgs, res.CopiedMessages)
			require.True(t, msgs[0].SentAt.Equal(f.sentAt(tc.wantFirst)))
			require.True(t, msgs[len(msgs)-1].SentAt.Equal(f.sentAt(tc.wantLast)))
			require.Equal(t, tc.wantSummary, forkRow(t, ds, res.Chat.ID).CheckpointSummary)
		})
	}
}
