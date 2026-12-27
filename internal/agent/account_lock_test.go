package agent

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"
	_ "unsafe" // for go:linkname

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// The datastore's hook, which a build sets from inside that package.
//
//go:linkname checkAccountAccess github.com/theimaginaryfoundation/what-iff/internal/datastore.checkAccountAccess
var checkAccountAccess func(ctx context.Context, d *datastore.Datastore, userID uuid.UUID) error

// Every way to start a turn, or a plugin's background call, stops for an account the build refuses
// or could not check, before anything is stored.
func TestTurns_AccountAccess(t *testing.T) {
	a, s, chat := newSupersedeTurns(t)
	u1 := s.add(models.MessageOriginUser, "u1")
	s.add(models.MessageOriginAssistant, "a1")
	ctx := middleware.ContextWithUser(context.Background(), s.userID, "")
	msg := models.ChatMessage{ChatID: chat.ID, Message: "hello", Origin: models.MessageOriginUser}

	var result error
	prev := checkAccountAccess
	t.Cleanup(func() { checkAccountAccess = prev })
	hook := func(_ context.Context, _ *datastore.Datastore, id uuid.UUID) error {
		if id != s.userID { // another test's background run
			return nil
		}
		return result
	}

	checkAccountAccess = nil
	require.NoError(t, a.refuseLockedAccount(ctx, s.userID))
	checkAccountAccess = hook
	require.NoError(t, a.refuseLockedAccount(ctx, s.userID))

	starts := map[string]func() error{
		"send":         func() error { _, err := a.HandleUserMessage(ctx, msg); return err },
		"send sync":    func() error { _, err := a.HandleUserMessageSync(ctx, msg); return err },
		"retry":        func() error { _, err := a.RetryUserChatMessage(ctx, chat.ID, u1.ID); return err },
		"regenerate":   func() error { _, err := a.RegenerateTurn(ctx, u1.ID, nil); return err },
		"async prompt": func() error { _, err := a.HandleWelcomeMessagePromptAsync(ctx, chat.ID, "hi", nil, nil); return err },
		"job":          func() error { _, err := a.HandleAgentJobPrompt(ctx, chat.ID, "hi", nil, nil, nil, nil); return err },
		"plugin call": func() error {
			_, err := a.CallSimple(ctx, models.BackgroundCall{UserID: s.userID, Input: "hi"})
			return err
		},
	}
	refusal := &datastore.AccountRefusedError{Code: "account_paused", Message: "This account is paused."}
	for name, start := range starts {
		result = refusal
		err := start()
		var refused *datastore.AccountRefusedError
		require.ErrorAs(t, err, &refused, name)
		require.Equal(t, "account_paused", failureCode(err), name)

		result = errors.New("db down")
		require.ErrorIs(t, start(), datastore.ErrAccountCheckFailed, name)
	}
	page, err := s.ds.ListChatMessages(ctx, s.userID, chat.ID, 1, 10, models.ChatMessageFilters{})
	require.NoError(t, err)
	require.Len(t, page.Results, 2, "nothing was stored or taken back")
}

// A background run asks again as it starts. A check that fails then ends its job without the cause,
// and the run is not counted (stoppedForAccount).
func TestAsyncPrompt_AccountCheckFailsAsTheRunStarts(t *testing.T) {
	a, s, chat := newSupersedeTurns(t)
	ctx := middleware.ContextWithUser(context.Background(), s.userID, "")
	prev := checkAccountAccess
	t.Cleanup(func() { checkAccountAccess = prev })
	var checks atomic.Int32
	checkAccountAccess = func(_ context.Context, _ *datastore.Datastore, id uuid.UUID) error {
		if id != s.userID || checks.Add(1) == 1 {
			return nil
		}
		return errors.New("db down")
	}

	resp, err := a.HandleWelcomeMessagePromptAsync(ctx, chat.ID, "hi", nil, nil)
	require.NoError(t, err)
	var job *models.Job
	require.Eventually(t, func() bool {
		job, err = s.ds.GetJob(ctx, s.userID, resp.ID)
		return err == nil && job.Status == models.JobStatusFailed
	}, 10*time.Second, 20*time.Millisecond)
	require.Equal(t, datastore.ErrAccountCheckFailed.Error(), job.Error)

	require.True(t, stoppedForAccount(fmt.Errorf("%w: db down", datastore.ErrAccountCheckFailed)))
	require.True(t, stoppedForAccount(&datastore.AccountRefusedError{Code: "account_paused"}))
	require.False(t, stoppedForAccount(ErrTurnStopped))
	require.False(t, stoppedForAccount(nil))
}
