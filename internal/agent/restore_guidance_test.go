package agent

import (
	"context"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"
)

func TestRestoreGuidance_ReadyGateAndPrompt(t *testing.T) {
	require.Empty(t, restoreGuidanceContext(" \n "))
	require.Equal(t, "base", summaryInstructionsWithRestoreGuidance("base", ""))
	guidance := "Keep decisions. Omit abandoned plans."
	prompt := summaryInstructionsWithRestoreGuidance("base", guidance)
	require.Contains(t, prompt, guidance)
	require.Contains(t, prompt, "not facts from the transcript")
	require.Contains(t, prompt, "do not repeat omitted details")
	for _, state := range []string{"", models.RehydrationStateStale, models.RehydrationStatePending, models.RehydrationStateProcessing, models.RehydrationStateFailed} {
		require.Error(t, requireGuidedRestoreReady(&models.Chat{RestoreGuidance: guidance, RehydrationState: state}), state)
	}
	require.NoError(t, requireGuidedRestoreReady(&models.Chat{RestoreGuidance: guidance, RehydrationState: models.RehydrationStateReady}))
	require.NoError(t, requireGuidedRestoreReady(&models.Chat{RehydrationState: models.RehydrationStateFailed}))
}

func TestRestoredWindowStart_GuidedOmitsAllOldRawTurns(t *testing.T) {
	at := time.Now().UTC().Truncate(time.Microsecond)
	msgs := []models.ChatMessage{{SentAt: at}, {SentAt: at.Add(time.Second)}}
	require.Equal(t, msgs[0].SentAt, restoredWindowStart(msgs, 0, false))
	cutoff := restoredWindowStart(msgs, 0, true)
	require.True(t, cutoff.After(msgs[len(msgs)-1].SentAt))
	require.Empty(t, messagesFrom(msgs, cutoff), "even recent raw turns must not bypass the guided summary")
}

func TestCheckpointCarryOverBounds_GuidedRestoreThenLaterCheckpoint(t *testing.T) {
	boundary := time.Now().UTC().Truncate(time.Microsecond)
	chat := &models.Chat{RestoreGuidance: "Omit drafts", RestoreBoundaryAt: &boundary, LastCheckpointAt: &boundary}
	_, _, ok := checkpointCarryOverBounds(chat)
	require.False(t, ok, "the restore checkpoint has no eligible carry-over")

	later := boundary.Add(time.Minute)
	chat.LastCheckpointAt = &later
	minDate, maxDate, ok := checkpointCarryOverBounds(chat)
	require.True(t, ok, "ordinary checkpoints resume carry-over despite saved guidance")
	require.Equal(t, boundary, *minDate)
	require.Equal(t, later.Add(-time.Microsecond), *maxDate)
	require.Equal(t, "Omit drafts", chat.RestoreGuidance)

	chat.RestoreBoundaryAt = nil
	chat.RestoreGuidance = ""
	minDate, maxDate, ok = checkpointCarryOverBounds(chat)
	require.True(t, ok)
	require.Nil(t, minDate)
	require.Equal(t, later, *maxDate)
}

// An unsupported backend must fail without persisting a fake checkpoint or moving the window.
func TestRunThreadRehydration_GuidedMockPreservesExistingWindow(t *testing.T) {
	ds, mock, cleanup := newTestDatastore(t)
	defer cleanup()
	msgs := turnMsgs(2)
	expectJobStatusUpdateNotFound(mock)
	mock.ExpectExec("UPDATE .*chats.*").WillReturnResult(sqlmock.NewResult(0, 1))
	expectGetChatMessagesForSummarySuccess(mock, msgs)
	mock.ExpectQuery("SELECT .*").WillReturnRows(sqlmock.NewRows([]string{"checkpoint_summary", "last_checkpoint_at", "restore_guidance"}).AddRow("stale old summary", msgs[0].SentAt, "Keep decisions. Omit drafts."))
	// Only the failure-state update is expected, not a checkpoint write.
	mock.ExpectExec("UPDATE .*chats.*").WillReturnResult(sqlmock.NewResult(0, 1))
	expectJobStatusUpdateNotFound(mock)
	a := newTestAgent(ds)
	a.mockLLM = true
	require.False(t, a.SupportsGuidedRestore())
	require.Equal(t, telemetry.JobOutcomeFailed, a.runThreadRehydration(context.Background(), uuid.New(), uuid.New(), uuid.New()))
	require.NoError(t, mock.ExpectationsWereMet())
}
