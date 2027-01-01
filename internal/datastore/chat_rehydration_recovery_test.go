package datastore

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/ent/job"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

const rehydrationTestStaleAfter = 2 * time.Minute

// rehydratingChat creates an imported chat in state whose summary job (none when jobAge < 0) and
// own last write are jobAge and chatAge old.
func rehydratingChat(t *testing.T, ds *Datastore, userID uuid.UUID, state, summary string, jobAge, chatAge time.Duration) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	chatID := uuid.New()
	createTestChat(t, ds, chatID, userID)
	update := ds.dbClient.Chat.UpdateOneID(chatID).
		SetSource("openai").
		SetRehydrationState(state).
		SetUpdatedAt(time.Now().Add(-chatAge))
	if summary != "" {
		update = update.SetCheckpointSummary(summary)
	}
	require.NoError(t, update.Exec(ctx))
	if jobAge >= 0 {
		j := createActiveTurnJob(t, ds, userID, threadRehydrationJobType, chatID.String(), models.JobStatusProcessing)
		require.NoError(t, ds.dbClient.Job.UpdateOneID(j.ID).SetUpdatedAt(time.Now().Add(-jobAge)).Exec(ctx))
	}
	return chatID
}

func rehydrationJobStatuses(t *testing.T, ds *Datastore, chatID uuid.UUID) []job.Status {
	t.Helper()
	jobs, err := ds.dbClient.Job.Query().Where(job.Reference(chatID.String())).All(context.Background())
	require.NoError(t, err)
	out := make([]job.Status, 0, len(jobs))
	for _, j := range jobs {
		out = append(out, j.Status)
	}
	return out
}

func TestReleaseDeadChatRehydration(t *testing.T) {
	const none = time.Duration(-1)
	cases := []struct {
		name            string
		state, summary  string
		jobAge, chatAge time.Duration
		wantReleased    bool
		wantState       string
		wantJob         []job.Status
	}{
		{"a run whose job stopped being written", models.RehydrationStateProcessing, "", time.Hour, 0, true, models.RehydrationStateFailed, []job.Status{job.StatusFailed}},
		{"a catch-up keeps its summary and is flagged again", models.RehydrationStateProcessing, "so far", time.Hour, 0, true, models.RehydrationStateStale, []job.Status{job.StatusFailed}},
		{"a live run", models.RehydrationStateProcessing, "", 0, time.Hour, false, models.RehydrationStateProcessing, []job.Status{job.StatusProcessing}},
		{"a claim whose job is not created yet", models.RehydrationStatePending, "", none, 0, false, models.RehydrationStatePending, []job.Status{}},
		{"an old claim that never got a job", models.RehydrationStatePending, "", none, time.Hour, true, models.RehydrationStateFailed, []job.Status{}},
		{"a finished chat keeps its state", models.RehydrationStateReady, "done", time.Hour, time.Hour, false, models.RehydrationStateReady, []job.Status{job.StatusFailed}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ds, cleanup := newFinalizeChatJobTestDatastore(t)
			defer cleanup()
			ctx := context.Background()
			userID := createJobTestUser(t, ds)
			chatID := rehydratingChat(t, ds, userID, tc.state, tc.summary, tc.jobAge, tc.chatAge)

			released, err := ds.ReleaseDeadChatRehydration(ctx, createJobTestUser(t, ds), chatID, rehydrationTestStaleAfter)
			require.NoError(t, err)
			require.False(t, released, "another account cannot release it")

			released, err = ds.ReleaseDeadChatRehydration(ctx, userID, chatID, rehydrationTestStaleAfter)
			require.NoError(t, err)
			require.Equal(t, tc.wantReleased, released)
			state, err := ds.GetChatRehydrationState(ctx, userID, chatID)
			require.NoError(t, err)
			require.Equal(t, tc.wantState, state)
			require.Equal(t, tc.wantJob, rehydrationJobStatuses(t, ds, chatID))

			if tc.wantReleased {
				info, err := ds.GetChatRehydrationInfo(ctx, userID, chatID)
				require.NoError(t, err)
				require.True(t, info.NeedsRehydration())
				claimed, err := ds.ClaimChatRehydration(ctx, userID, chatID, true)
				require.NoError(t, err)
				require.True(t, claimed, "a released chat can be claimed again")
				released, err = ds.ReleaseDeadChatRehydration(ctx, userID, chatID, rehydrationTestStaleAfter)
				require.NoError(t, err)
				require.False(t, released, "the new claim is left alone")
			}
		})
	}
}

func TestReleaseDeadRehydrations_ReleasesOnlyDeadRuns(t *testing.T) {
	ds, cleanup := newFinalizeChatJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()
	userA, userB := createJobTestUser(t, ds), createJobTestUser(t, ds)
	deadA := rehydratingChat(t, ds, userA, models.RehydrationStateProcessing, "", time.Hour, 0)
	deadB := rehydratingChat(t, ds, userB, models.RehydrationStatePending, "", time.Hour, 0)
	live := rehydratingChat(t, ds, userA, models.RehydrationStateProcessing, "", 0, time.Hour)
	jobless := rehydratingChat(t, ds, userB, models.RehydrationStatePending, "", -1, time.Hour)
	justClaimed := rehydratingChat(t, ds, userB, models.RehydrationStatePending, "", -1, 0)

	n, err := ds.ReleaseDeadRehydrations(ctx, rehydrationTestStaleAfter)
	require.NoError(t, err)
	require.Equal(t, 3, n)
	for chatID, want := range map[uuid.UUID]string{
		deadA: models.RehydrationStateFailed, deadB: models.RehydrationStateFailed, live: models.RehydrationStateProcessing,
		jobless: models.RehydrationStateFailed, justClaimed: models.RehydrationStatePending,
	} {
		require.Equal(t, want, ds.dbClient.Chat.GetX(ctx, chatID).RehydrationState)
	}
}

// Whatever it was doing, a thread whose summary failed is claimed again by its next use.
func TestFailChatRehydration(t *testing.T) {
	ds, cleanup := newFinalizeChatJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()
	userID := createJobTestUser(t, ds)

	for _, summary := range []string{"", "earlier summary"} {
		chatID := rehydratingChat(t, ds, userID, models.RehydrationStateProcessing, summary, 0, 0)
		require.NoError(t, ds.FailChatRehydration(ctx, userID, chatID))
		info, err := ds.GetChatRehydrationInfo(ctx, userID, chatID)
		require.NoError(t, err)
		require.True(t, info.NeedsRehydration(), "summary %q", summary)
		claimed, err := ds.ClaimChatRehydration(ctx, userID, chatID, false)
		require.NoError(t, err)
		require.True(t, claimed, "summary %q", summary)
	}

	done := rehydratingChat(t, ds, userID, models.RehydrationStateReady, "done", 0, 0)
	require.NoError(t, ds.FailChatRehydration(ctx, userID, done))
	require.Equal(t, models.RehydrationStateReady, ds.dbClient.Chat.GetX(ctx, done).RehydrationState)
}

func TestInterruptChatRehydration(t *testing.T) {
	ds, cleanup := newFinalizeChatJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()
	userID := createJobTestUser(t, ds)

	running := rehydratingChat(t, ds, userID, models.RehydrationStateProcessing, "", 0, 0)
	jobID := ds.dbClient.Job.Query().Where(job.Reference(running.String())).OnlyIDX(ctx)
	require.NoError(t, ds.InterruptChatRehydration(ctx, userID, running, jobID, "stopping"))
	require.Equal(t, models.RehydrationStateFailed, ds.dbClient.Chat.GetX(ctx, running).RehydrationState)
	require.Equal(t, []job.Status{job.StatusFailed}, rehydrationJobStatuses(t, ds, running))

	// The summary is saved and only the memories were still being seeded: the chat stays ready.
	seeding := rehydratingChat(t, ds, userID, models.RehydrationStateReady, "done", 0, 0)
	jobID = ds.dbClient.Job.Query().Where(job.Reference(seeding.String())).OnlyIDX(ctx)
	require.NoError(t, ds.InterruptChatRehydration(ctx, userID, seeding, jobID, "stopping"))
	require.Equal(t, models.RehydrationStateReady, ds.dbClient.Chat.GetX(ctx, seeding).RehydrationState)
}
