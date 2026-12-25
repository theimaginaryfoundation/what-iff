package agent

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// fakeModeration is a moderation seam for one test user: it blocks any text containing "bad" and
// records every check it is asked for. Checks for other users (another test's background run)
// pass untouched.
type fakeModeration struct {
	userID uuid.UUID
	err    error
	// suspended holds the account back: every turn is blocked, whatever its text.
	suspended bool

	mu     sync.Mutex
	checks []ModerationCheck
}

func (f *fakeModeration) check(_ context.Context, _ *Agent, c ModerationCheck) (ModerationVerdict, error) {
	if c.UserID != f.userID {
		return ModerationVerdict{}, nil
	}
	f.mu.Lock()
	f.checks = append(f.checks, c)
	f.mu.Unlock()
	if f.err != nil {
		return ModerationVerdict{}, f.err
	}
	if f.suspended {
		return ModerationVerdict{Blocked: true, Suspended: true}, nil
	}
	if strings.Contains(c.Text, "bad") {
		return ModerationVerdict{Blocked: true, Categories: []string{"sexual/minors"}, Strikes: 2, StrikeLimit: 3}, nil
	}
	return ModerationVerdict{}, nil
}

func (f *fakeModeration) seen() []ModerationCheck {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]ModerationCheck(nil), f.checks...)
}

// installFakeModeration sets the seam for the test and restores it afterwards.
func installFakeModeration(t *testing.T, userID uuid.UUID) *fakeModeration {
	t.Helper()
	f := &fakeModeration{userID: userID}
	prev := moderateTurnText
	moderateTurnText = f.check
	t.Cleanup(func() { moderateTurnText = prev })
	return f
}

func waitForRun(t *testing.T, a *Agent, jobID string) {
	t.Helper()
	id := uuid.MustParse(jobID)
	require.Eventually(t, func() bool { return !a.hasRunningJob(id) }, 30*time.Second, 20*time.Millisecond)
}

func TestModerate_NoSeamChecksNothing(t *testing.T) {
	prev := moderateTurnText
	moderateTurnText = nil
	t.Cleanup(func() { moderateTurnText = prev })
	a := &Agent{logger: zap.NewNop()}
	require.NoError(t, a.moderate(context.Background(), ModerationCheck{Stage: ModerationStageInput, Text: "bad"}))
	require.NoError(t, a.moderateReply(context.Background(), uuid.New(), nil, nil, "bad"))
	msg := &models.ChatMessage{Message: "bad"}
	require.NoError(t, a.moderateRunInput(context.Background(), nil, msg))
	require.NoError(t, a.moderateSavedUserMessage(context.Background(), uuid.New(), msg, ModerationPathRetry))
	assert.False(t, msg.ModerationChecked)
}

func TestModerate_VerdictsAndErrors(t *testing.T) {
	userID := uuid.New()
	f := installFakeModeration(t, userID)
	a := &Agent{logger: zap.NewNop()}
	ctx := context.Background()

	require.NoError(t, a.moderate(ctx, ModerationCheck{UserID: userID, Text: "fine"}))

	err := a.moderate(ctx, ModerationCheck{Stage: ModerationStageInput, UserID: userID, Text: "bad"})
	require.ErrorIs(t, err, ErrContentBlocked)
	var blocked *models.ContentBlockedError
	require.True(t, errors.As(err, &blocked))
	assert.Equal(t, ModerationStageInput, blocked.Stage)
	assert.Equal(t, []string{"sexual/minors"}, blocked.Categories)
	assert.Equal(t, 2, blocked.Strikes)
	assert.Equal(t, 3, blocked.StrikeLimit)
	assert.Equal(t, models.ErrCodeContentBlocked, failureCode(err))
	assert.True(t, failsWithoutPartial(err))

	f.err = errors.New("moderation service down")
	err = a.moderate(ctx, ModerationCheck{UserID: userID, Text: "fine"})
	require.ErrorIs(t, err, ErrModerationUnavailable)
	assert.Equal(t, models.ErrCodeModerationUnavailable, failureCode(err))
	assert.True(t, failsWithoutPartial(err))
	assert.False(t, failsWithoutPartial(errors.New("provider timeout")))
}

func TestContentBlockedError_TextAndDetails(t *testing.T) {
	e := &models.ContentBlockedError{Stage: models.ModerationStageOutput, Categories: []string{"illicit/violent"}}
	assert.Contains(t, e.Error(), "reply was refused (illicit/violent)")
	d := (&models.ContentBlockedError{Stage: models.ModerationStageInput, Suspended: true}).Details()
	assert.NotNil(t, d.Categories, "categories is a list, never null")
	assert.True(t, d.Suspended)
	assert.Contains(t, (&models.ContentBlockedError{Suspended: true}).Error(), "suspended")
}

// A blocked send stores nothing and starts nothing; a send that passes is checked once, before it
// is stored, and its run does not check it again.
func TestHandleUserMessage_ModerationBeforeStoring(t *testing.T) {
	a, s, chat := newSupersedeTurns(t)
	f := installFakeModeration(t, s.userID)
	ctx := middleware.ContextWithUser(context.Background(), s.userID, "")

	_, err := a.HandleUserMessage(ctx, models.ChatMessage{ChatID: chat.ID, Message: "something bad", Origin: models.MessageOriginUser})
	var blocked *models.ContentBlockedError
	require.True(t, errors.As(err, &blocked), "got %v", err)
	page, err := s.ds.ListChatMessages(ctx, s.userID, chat.ID, 1, 10, models.ChatMessageFilters{})
	require.NoError(t, err)
	assert.Empty(t, page.Results, "a blocked message is not stored")
	checks := f.seen()
	require.Len(t, checks, 1)
	assert.Equal(t, ModerationPathSend, checks[0].Path)
	assert.Equal(t, ModerationStageInput, checks[0].Stage)
	assert.Equal(t, chat.ID, checks[0].ChatID)
	assert.Equal(t, uuid.Nil, checks[0].UserMessageID, "checked before it was stored")

	resp, err := a.HandleUserMessage(ctx, models.ChatMessage{ChatID: chat.ID, Message: "hello", Origin: models.MessageOriginUser})
	require.NoError(t, err)
	waitForRun(t, a, resp.JobID)
	inputs := 0
	for _, c := range f.seen()[1:] {
		if c.Stage == ModerationStageInput {
			inputs++
			assert.Equal(t, ModerationPathSend, c.Path, "the run does not check the message again: %+v", c)
		}
	}
	assert.Equal(t, 1, inputs, "one input check for the second send")
}

// A regenerate of a message the check now blocks takes nothing back and starts no run.
func TestRegenerateTurn_ModerationBeforeTakingBack(t *testing.T) {
	a, s, _ := newSupersedeTurns(t)
	ctx := middleware.ContextWithUser(context.Background(), s.userID, "")
	u1 := s.add(models.MessageOriginUser, "now bad")
	a1 := s.add(models.MessageOriginAssistant, "a1")
	f := installFakeModeration(t, s.userID)

	_, err := a.RegenerateTurn(ctx, u1.ID, nil)
	require.ErrorIs(t, err, ErrContentBlocked)
	got, err := s.ds.GetChatMessage(context.Background(), s.userID, a1.ID)
	require.NoError(t, err)
	assert.Nil(t, got.SupersededAt, "the reply stays live")
	jobID, err := s.ds.LatestChatMessageJobID(context.Background(), s.userID, u1.ID)
	require.NoError(t, err)
	assert.Equal(t, uuid.Nil, jobID, "no run was started")
	checks := f.seen()
	require.Len(t, checks, 1)
	assert.Equal(t, ModerationPathRegenerate, checks[0].Path)
	assert.Equal(t, u1.ID, checks[0].UserMessageID)
}

// A retry is checked before a new run is created.
func TestRetryUserChatMessage_ModerationBeforeRunning(t *testing.T) {
	a, s, _ := newSupersedeTurns(t)
	ctx := middleware.ContextWithUser(context.Background(), s.userID, "")
	u1 := s.add(models.MessageOriginUser, "bad again")
	f := installFakeModeration(t, s.userID)

	_, err := a.RetryUserChatMessage(ctx, u1.ChatID, u1.ID)
	require.ErrorIs(t, err, ErrContentBlocked)
	jobID, err := s.ds.LatestChatMessageJobID(context.Background(), s.userID, u1.ID)
	require.NoError(t, err)
	assert.Equal(t, uuid.Nil, jobID)
	require.Len(t, f.seen(), 1)
	assert.Equal(t, ModerationPathRetry, f.seen()[0].Path)
}

// A run nothing checked before it started (a scheduled or synchronous run) checks its message as
// it starts and fails with content_blocked, keeping no reply.
func TestHandleUserMessageSync_RunChecksItsMessage(t *testing.T) {
	a, s, chat := newSupersedeTurns(t)
	ctx := middleware.ContextWithUser(context.Background(), s.userID, "")
	f := installFakeModeration(t, s.userID)

	reply, err := a.HandleUserMessageSync(ctx, models.ChatMessage{ChatID: chat.ID, Message: "bad job prompt", Origin: models.MessageOriginUser})
	require.ErrorIs(t, err, ErrContentBlocked)
	assert.Nil(t, reply)
	checks := f.seen()
	require.Len(t, checks, 1)
	assert.Equal(t, ModerationPathRun, checks[0].Path)
	assert.NotEqual(t, uuid.Nil, checks[0].JobID)
	assert.NotEqual(t, uuid.Nil, checks[0].UserMessageID)
	job, err := s.ds.GetJob(context.Background(), s.userID, checks[0].JobID)
	require.NoError(t, err)
	assert.Equal(t, models.JobStatusFailed, job.Status)
	assert.Equal(t, models.ErrCodeContentBlocked, job.ErrorCode)
	assert.Nil(t, job.ResultID, "no reply")
}

// Only a person's message is checked as a run starts, and a message already checked is not.
func TestModerateRunInput_Skips(t *testing.T) {
	userID := uuid.New()
	f := installFakeModeration(t, userID)
	a := &Agent{logger: zap.NewNop()}
	job := &models.Job{ID: uuid.New(), UserID: userID}
	require.NoError(t, a.moderateRunInput(context.Background(), job, &models.ChatMessage{Message: "bad", Origin: models.MessageOriginAssistant}))
	require.NoError(t, a.moderateRunInput(context.Background(), job, &models.ChatMessage{Message: "bad", ModerationChecked: true}))
	assert.Empty(t, f.seen())
	msg := &models.ChatMessage{Message: "fine", Origin: models.MessageOriginUser}
	require.NoError(t, a.moderateRunInput(context.Background(), job, msg))
	assert.True(t, msg.ModerationChecked)
}

// The reply check carries the turn's run and the message it answers.
func TestModerateReply_Check(t *testing.T) {
	userID := uuid.New()
	f := installFakeModeration(t, userID)
	a := &Agent{logger: zap.NewNop()}
	runID := uuid.New()
	msg := &models.ChatMessage{ID: uuid.New(), ChatID: uuid.New()}

	err := a.moderateReply(context.Background(), userID, msg, &chatContext{turnID: runID.String()}, "a bad reply")
	var blocked *models.ContentBlockedError
	require.True(t, errors.As(err, &blocked))
	assert.Equal(t, ModerationStageOutput, blocked.Stage)
	c := f.seen()[0]
	assert.Equal(t, ModerationStageOutput, c.Stage)
	assert.Equal(t, ModerationPathReply, c.Path)
	assert.Equal(t, runID, c.JobID)
	assert.Equal(t, msg.ID, c.UserMessageID)
	assert.Equal(t, msg.ChatID, c.ChatID)
}
