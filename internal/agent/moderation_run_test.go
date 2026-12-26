package agent

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/ent"
	entchat "github.com/theimaginaryfoundation/what-iff/ent/chat"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/metering"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"
	"go.uber.org/zap"
)

// Moderation of runs that store no user message: scheduled runs, a webhook's background messages,
// synchronous prompts and the welcome message.

// refusingMeter counts its checks and refuses every turn, so a run that gets that far ends there.
type refusingMeter struct {
	metering.NoopMeter
	checks atomic.Int32
}

func (m *refusingMeter) Check(context.Context, uuid.UUID, string, string) metering.Decision {
	m.checks.Add(1)
	return metering.Decision{}
}

// promptRuns is an agent whose runs can be followed to the first work that costs anything: the
// memory recall, which calls a model, and the meter.
type promptRuns struct {
	t       *testing.T
	a       *Agent
	client  *ent.Client
	userID  uuid.UUID
	chatID  uuid.UUID
	modelID uuid.UUID
	meter   *refusingMeter
	recalls atomic.Int32
}

func newPromptRuns(t *testing.T) *promptRuns {
	t.Helper()
	a, _, client, userID, chat := newSkillsAgentFixture(t)
	model, err := client.Model.Create().SetName("gpt-5.1").SetDisplayName("GPT-5.1").SetDescription("").SetToolSupport(true).Save(context.Background())
	require.NoError(t, err)
	r := &promptRuns{t: t, a: a, client: client, userID: userID, chatID: chat.ID, modelID: model.ID, meter: &refusingMeter{}}
	a.meter = r.meter
	a.testHooks.GetMemoriesOverride = func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, string) ([]string, error) {
		r.recalls.Add(1)
		return nil, nil
	}
	return r
}

func (r *promptRuns) ctx() context.Context {
	return middleware.ContextWithUser(context.Background(), r.userID, "")
}

func (r *promptRuns) scheduled(prompt string) error {
	_, err := r.a.HandleAgentJobPrompt(r.ctx(), r.chatID, prompt, &r.modelID, nil, nil, nil)
	return err
}

func (r *promptRuns) sync(prompt string) error {
	_, err := r.a.HandleEphemeralPromptSync(r.ctx(), r.chatID, prompt, &r.modelID, nil)
	return err
}

func (r *promptRuns) webhookBackground(prompt string) error {
	return r.finish(r.a.HandleAgentJobPromptAsync(r.ctx(), r.chatID, prompt, &r.modelID, nil, nil))
}

func (r *promptRuns) welcome(prompt string) error {
	return r.finish(r.a.HandleWelcomeMessagePromptAsync(r.ctx(), r.chatID, prompt, &r.modelID, nil))
}

// finish waits for an asynchronous run; how it ended is on its job.
func (r *promptRuns) finish(resp *models.ChatMessageResponse, err error) error {
	r.t.Helper()
	require.NoError(r.t, err)
	waitForRun(r.t, r.a, resp.JobID)
	return nil
}

func (r *promptRuns) requireNothingDone() {
	r.t.Helper()
	require.Zero(r.t, r.recalls.Load(), "no memory recall")
	require.Zero(r.t, r.meter.checks.Load(), "no metered work")
	page, err := r.a.ds.ListChatMessages(r.ctx(), r.userID, r.chatID, 1, 10, models.ChatMessageFilters{})
	require.NoError(r.t, err)
	require.Empty(r.t, page.Results)
}

func (r *promptRuns) requireRefused(check ModerationCheck, code string) {
	r.t.Helper()
	require.Equal(r.t, ModerationPathRun, check.Path)
	require.Equal(r.t, ModerationStageInput, check.Stage)
	require.Equal(r.t, r.chatID, check.ChatID)
	require.Equal(r.t, uuid.Nil, check.UserMessageID, "the prompt is not a stored message")
	job, err := r.a.ds.GetJob(r.ctx(), r.userID, check.JobID)
	require.NoError(r.t, err)
	require.Equal(r.t, models.JobStatusFailed, job.Status, "the run gave up its place in the thread")
	require.Equal(r.t, code, job.ErrorCode)
	require.Nil(r.t, job.ResultID)
	require.False(r.t, r.a.hasRunningJob(check.JobID))
	r.requireNothingDone()
}

func TestModerateRunPrompt_RefusedRuns(t *testing.T) {
	entries := map[string]struct {
		run   func(*promptRuns, string) error
		async bool // the outcome is on the job, not returned
	}{
		"scheduled":          {run: (*promptRuns).scheduled},
		"sync":               {run: (*promptRuns).sync},
		"webhook background": {run: (*promptRuns).webhookBackground, async: true},
	}
	cases := map[string]struct {
		prompt string
		set    func(*fakeModeration)
		want   error
		code   string
		// slots is how many webhook runs stay in the agent-job run log.
		slots int
	}{
		"blocked":           {"something bad", func(*fakeModeration) {}, ErrContentBlocked, models.ErrCodeContentBlocked, 1},
		"account held back": {"fine", func(f *fakeModeration) { f.suspended = true }, ErrContentBlocked, models.ErrCodeContentBlocked, 1},
		"check unavailable": {"fine", func(f *fakeModeration) { f.err = errors.New("down") }, ErrPromptNotChecked, models.ErrCodeModerationUnavailable, 0},
	}
	for entryName, entry := range entries {
		for caseName, tc := range cases {
			t.Run(entryName+"/"+caseName, func(t *testing.T) {
				r := newPromptRuns(t)
				f := installFakeModeration(t, r.userID)
				tc.set(f)

				err := entry.run(r, tc.prompt)

				checks := f.seen()
				require.Len(t, checks, 1)
				require.Equal(t, tc.prompt, checks[0].Text)
				r.requireRefused(checks[0], tc.code)
				if entry.async {
					log, err := r.a.ds.AgentJobRunsSince(r.ctx(), r.userID, time.Now().Add(-time.Minute))
					require.NoError(t, err)
					require.Equal(t, tc.slots, log.Count())
					return
				}
				require.ErrorIs(t, err, tc.want)
				require.Equal(t, tc.code, failureCode(err))
			})
		}
	}
}

// A prompt that passes, or that nothing checks, goes on to the turn.
func TestModerateRunPrompt_AllowedRunGoesOn(t *testing.T) {
	r := newPromptRuns(t)
	f := installFakeModeration(t, r.userID)
	require.ErrorIs(t, r.scheduled("fine"), ErrQuotaExceeded)
	require.Len(t, f.seen(), 1)
	require.EqualValues(t, 1, r.meter.checks.Load())
	require.EqualValues(t, 1, r.recalls.Load())

	moderateTurnText = nil // restored by installFakeModeration
	require.ErrorIs(t, r.scheduled("something bad"), ErrQuotaExceeded)
	require.Len(t, f.seen(), 1)
	require.EqualValues(t, 2, r.meter.checks.Load())
}

// The welcome message's prompt is the app's: its text is not put to the person, but an account that
// is held back gets no welcome either.
func TestModerateRunPrompt_AppWrittenPrompt(t *testing.T) {
	r := newPromptRuns(t)
	f := installFakeModeration(t, r.userID)
	require.NoError(t, r.welcome("a bad word in the app's own prompt"))
	require.NotEmpty(t, f.seen())
	require.Empty(t, f.seen()[0].Text)
	require.NotZero(t, r.recalls.Load(), "the welcome turn went on")

	r = newPromptRuns(t)
	f = installFakeModeration(t, r.userID)
	f.suspended = true
	require.NoError(t, r.welcome("hello"))
	require.Len(t, f.seen(), 1)
	require.Empty(t, f.seen()[0].Text)
	r.requireRefused(f.seen()[0], models.ErrCodeContentBlocked)
}

// A Stop that lands during the check is a stop, not a failed check.
func TestModerateRunPrompt_StoppedDuringTheCheck(t *testing.T) {
	r := newPromptRuns(t)
	prev := moderateTurnText
	t.Cleanup(func() { moderateTurnText = prev })
	var ticket uuid.UUID
	moderateTurnText = func(ctx context.Context, a *Agent, c ModerationCheck) (ModerationVerdict, error) {
		ticket = c.JobID
		if err := a.cancelRunningJob(r.userID, c.JobID); err != nil {
			return ModerationVerdict{}, err
		}
		return ModerationVerdict{}, ctx.Err()
	}
	require.ErrorIs(t, r.scheduled("fine"), ErrTurnStopped)
	job, err := r.a.ds.GetJob(r.ctx(), r.userID, ticket)
	require.NoError(t, err)
	require.Equal(t, models.JobStatusCancelled, job.Status)
	require.Empty(t, job.ErrorCode)
	r.requireNothingDone()
}

// A reply moderation refuses leaves nothing in the thread, not even the working notes an Advanced run
// saves as it goes, and those are not left on the job either.
func TestModerateRun_RefusedReplyKeepsNoNotes(t *testing.T) {
	for name, start := range map[string]func(*promptRuns, string) error{
		"scheduled":          (*promptRuns).scheduled,
		"webhook background": (*promptRuns).webhookBackground,
	} {
		for code, answer := range map[string]func() (ModerationVerdict, error){
			models.ErrCodeContentBlocked:        func() (ModerationVerdict, error) { return ModerationVerdict{Blocked: true}, nil },
			models.ErrCodeModerationUnavailable: func() (ModerationVerdict, error) { return ModerationVerdict{}, errors.New("down") },
		} {
			t.Run(name+"/"+code, func(t *testing.T) {
				r := newPromptRuns(t)
				r.a.meter, r.a.lifecycleCtx = metering.NoopMeter{}, context.Background()
				r.a.telemetry = &telemetry.Telemetry{Logger: zap.NewNop()}
				r.a.mockLLM, r.a.mockLLMMode = true, provider.MockModeEcho
				r.client.Chat.UpdateOneID(r.chatID).SetAgentLoop(entchat.AgentLoopAdvanced).ExecX(context.Background())

				prev := moderateTurnText
				t.Cleanup(func() { moderateTurnText = prev })
				var run uuid.UUID
				var notes *models.AgentRunDraft
				var draftCalls int
				moderateTurnText = func(ctx context.Context, a *Agent, c ModerationCheck) (ModerationVerdict, error) {
					if c.Stage != ModerationStageOutput {
						return ModerationVerdict{}, nil
					}
					run = c.JobID
					if saved, err := r.client.Job.Get(ctx, run); err == nil {
						notes = saved.DraftAgentRun
						draftCalls = r.client.ToolCall.Query().CountX(ctx)
					}
					return answer()
				}

				// The plan stays open, so the mock model answers more than once.
				_ = start(r, "/mock-say a working note\n/mock-tool update_plan {\"items\":[{\"content\":\"x\",\"status\":\"in_progress\"}]}\nanswer")

				require.NotNil(t, notes, "the run had saved its notes")
				require.NotEmpty(t, notes.Run.Steps)
				require.NotZero(t, draftCalls, "and its tool calls")
				page, err := r.a.ds.ListChatMessages(r.ctx(), r.userID, r.chatID, 1, 10, models.ChatMessageFilters{})
				require.NoError(t, err)
				require.Empty(t, page.Results)
				job, err := r.a.ds.GetJob(r.ctx(), r.userID, run)
				require.NoError(t, err)
				require.Equal(t, models.JobStatusFailed, job.Status)
				require.Equal(t, code, job.ErrorCode)

				saved := r.client.Job.GetX(context.Background(), run)
				require.Nil(t, saved.DraftAgentRun)
				require.Empty(t, saved.DraftDeltas)
				require.Empty(t, saved.DraftReasoning)
				require.Zero(t, r.client.ToolCall.Query().CountX(context.Background()))
			})
		}
	}
}
