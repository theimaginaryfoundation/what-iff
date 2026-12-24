package agent

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/planlimits"
)

// A webhook's background message is one of the user's job runs (ADR 0x064), also when it fails; the
// welcome message, which goes the same way, is not.
func TestAsyncEphemeralPrompt_LogsWebhookRunsOnly(t *testing.T) {
	a, ds, _, userID, chat := newSkillsAgentFixture(t)
	ctx := context.WithValue(context.Background(), middleware.UserIDKey, userID)
	runs := func() models.AgentJobRunWindow {
		w, err := ds.AgentJobRunsSince(ctx, userID, time.Now().Add(-time.Minute))
		require.NoError(t, err)
		return w
	}
	finished := func(resp *models.ChatMessageResponse, err error) {
		t.Helper()
		require.NoError(t, err)
		require.Eventually(t, func() bool {
			job, err := ds.GetJob(ctx, userID, resp.ID)
			return err == nil && job.Status == models.JobStatusFailed
		}, 10*time.Second, 20*time.Millisecond)
	}

	// The model does not exist, so both turns fail once they have started.
	noModel := uuid.New()
	finished(a.HandleWelcomeMessagePromptAsync(ctx, chat.ID, "welcome", &noModel, nil))
	require.Zero(t, runs().Count())

	finished(a.HandleAgentJobPromptAsync(ctx, chat.ID, "summarise the alerts", &noModel, nil, nil))
	require.Equal(t, map[models.AgentJobRunSource]int{models.AgentJobRunWebhook: 1}, runs().BySource)

	discard := a.logWebhookRun(ctx, userID)
	require.Equal(t, 2, runs().Count())
	discard()
	require.Equal(t, 1, runs().Count(), "a refused run gives its slot back")
}

func TestRefusedByPlan(t *testing.T) {
	require.True(t, RefusedByPlan(&QuotaExceededError{}))
	require.True(t, RefusedByPlan(fmt.Errorf("run: %w", planlimits.ErrModelNotInPlan)))
	require.False(t, RefusedByPlan(ErrTurnStopped))
	require.False(t, RefusedByPlan(nil))
}
