package agent

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	entgo "entgo.io/ent"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/hook"
	entjob "github.com/theimaginaryfoundation/what-iff/ent/job"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"
)

// jobTurnFixture runs whole job turns on the mock LLM over a real datastore: a thread with its own
// personality, and a second personality for the job to speak as.
type jobTurnFixture struct {
	a      *Agent
	ds     *datastore.Datastore
	client *ent.Client
	ctx    context.Context
	userID uuid.UUID
	chatID uuid.UUID
	model  *ent.Model
	thread *ent.Personality
	job    *ent.Personality
	meter  *recordingMeter

	mu         sync.Mutex
	recalledAs []uuid.UUID // the personality of each memory recall
}

func newJobTurnFixture(t *testing.T) *jobTurnFixture {
	t.Helper()
	a, ds, client, userID, chat := newSkillsAgentFixture(t)
	ctx := context.WithValue(context.Background(), middleware.UserIDKey, userID)
	f := &jobTurnFixture{a: a, ds: ds, client: client, ctx: ctx, userID: userID, chatID: chat.ID, meter: &recordingMeter{allow: true}}
	f.model = client.Model.Create().SetName("gpt-5.1").SetDisplayName("GPT-5.1").SetDescription("").SetToolSupport(true).SaveX(ctx)
	f.thread = client.Personality.Create().SetName("Thread").SetSystemPrompt("You are the thread's.").SetUserID(userID).SaveX(ctx)
	f.job = client.Personality.Create().SetName("Job").SetSystemPrompt("You are the job's.").SetUserID(userID).SaveX(ctx)
	client.Chat.UpdateOneID(chat.ID).SetModelID(f.model.ID).SetPersonalityID(f.thread.ID).ExecX(ctx)
	a.mockLLM, a.meter, a.telemetry = true, f.meter, &telemetry.Telemetry{Logger: zap.NewNop()}
	a.testHooks.GetMemoriesOverride = func(_ context.Context, _, _, personalityID uuid.UUID, _ string) ([]string, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.recalledAs = append(f.recalledAs, personalityID)
		return nil, nil
	}
	return f
}

// ticket is the queue job of the thread's only scheduled run.
func (f *jobTurnFixture) ticket(t *testing.T) *ent.Job {
	t.Helper()
	ticket, err := f.client.Job.Query().Where(entjob.Reference(f.chatID.String())).Only(f.ctx)
	require.NoError(t, err)
	return ticket
}

// A job with its own personality recalls that personality's memories and answers as it, and leaves
// the thread as it was.
func TestAgentJobRunSpeaksAsItsPersonality(t *testing.T) {
	f := newJobTurnFixture(t)

	reply, err := f.a.HandleAgentJobPrompt(f.ctx, f.chatID, "good morning", nil, &f.job.ID, nil, nil)
	require.NoError(t, err)

	require.Equal(t, []uuid.UUID{f.job.ID}, f.recalledAs)
	require.Equal(t, "Job", reply.GenerationPersonality)

	chat, err := f.ds.GetChat(f.ctx, f.userID, f.chatID)
	require.NoError(t, err)
	require.Equal(t, f.thread.ID, chat.PersonalityID)
	require.NotNil(t, chat.ResponseID, "the thread carries on from the reply")

	ticket := f.ticket(t)
	require.Equal(t, entjob.StatusComplete, ticket.Status)
	require.NotNil(t, ticket.ResultID)
	require.Equal(t, reply.ID, *ticket.ResultID)

	require.Len(t, f.meter.records, 1)
	require.Equal(t, models.ActionTypeJobRun, f.meter.records[0].ActionType)
	require.Equal(t, reply.ID.String(), f.meter.records[0].MessageID)
}

// A job whose personality was deleted speaks as the thread's.
func TestAgentJobRunWithoutItsPersonalityUsesTheThreads(t *testing.T) {
	f := newJobTurnFixture(t)
	gone := uuid.New()
	reply, err := f.a.HandleAgentJobPrompt(f.ctx, f.chatID, "good morning", nil, &gone, nil, nil)
	require.NoError(t, err)
	require.Equal(t, []uuid.UUID{f.thread.ID}, f.recalledAs)
	require.Equal(t, "Thread", reply.GenerationPersonality)
}

// A personality that can't be read fails the run: it must not answer as somebody else.
func TestAgentJobRunFailsWhenItsPersonalityCannotBeRead(t *testing.T) {
	f := newJobTurnFixture(t)
	failure := errors.New("datastore unavailable")
	f.client.Personality.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
		return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
			if entgo.QueryFromContext(ctx).Type == ent.TypePersonality { // a read of one, not a thread's edge
				return nil, failure
			}
			return next.Query(ctx, q)
		})
	}))
	_, err := f.a.HandleAgentJobPrompt(f.ctx, f.chatID, "good morning", nil, &f.job.ID, nil, nil)
	require.ErrorIs(t, err, failure)
	require.ErrorContains(t, err, "personality")
	require.Empty(t, f.recalledAs)
	require.Empty(t, f.meter.records)
}

// Once the reply is in the thread the run has succeeded and is paid for, whatever happens to the
// bookkeeping that follows.
func TestAgentJobRunSurvivesAFailedContinuityWrite(t *testing.T) {
	f := newJobTurnFixture(t)
	f.client.Chat.Use(func(next ent.Mutator) ent.Mutator {
		return hook.ChatFunc(func(ctx context.Context, m *ent.ChatMutation) (ent.Value, error) {
			if _, ok := m.ResponseID(); ok {
				return nil, errors.New("datastore unavailable")
			}
			return next.Mutate(ctx, m)
		})
	})

	reply, err := f.a.HandleAgentJobPrompt(f.ctx, f.chatID, "good morning", nil, nil, nil, nil)
	require.NoError(t, err)
	require.Equal(t, entjob.StatusComplete, f.ticket(t).Status)
	require.Len(t, f.meter.records, 1)
	require.Equal(t, reply.ID.String(), f.meter.records[0].MessageID)
}

// A tracked job whose status can't be written after the reply fails, with the reply's usage recorded.
func TestTrackedAgentJobRunRecordsUsageWhenItsStatusCannotBeWritten(t *testing.T) {
	f := newJobTurnFixture(t)
	job, err := f.ds.CreateJob(f.ctx, f.userID, models.Job{JobType: JobTypeAgentJobRun, Reference: f.chatID.String(), Status: models.JobStatusProcessing, DraftDeltas: []string{}})
	require.NoError(t, err)
	f.client.Job.Use(func(next ent.Mutator) ent.Mutator {
		return hook.JobFunc(func(ctx context.Context, m *ent.JobMutation) (ent.Value, error) {
			if status, ok := m.Status(); ok && status == entjob.StatusInferenceComplete {
				return nil, errors.New("datastore unavailable")
			}
			return next.Mutate(ctx, m)
		})
	})

	_, err = f.a.HandleAgentJobPrompt(f.ctx, f.chatID, "good morning", nil, nil, nil, job)
	require.ErrorContains(t, err, "after inference")
	require.Len(t, f.meter.records, 1)
}

// Cancelling the job as its reply is saved is too late to undo the reply, so the run finishes.
func TestAgentJobRunFinishesWhenCancelledAfterItsReply(t *testing.T) {
	f := newJobTurnFixture(t)
	ctx, cancel := context.WithCancel(f.ctx)
	defer cancel()
	f.client.ChatMessage.Use(func(next ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
			v, err := next.Mutate(ctx, m)
			if tx, terr := m.(*ent.ChatMessageMutation).Tx(); terr == nil {
				tx.OnCommit(func(next ent.Committer) ent.Committer {
					return ent.CommitFunc(func(ctx context.Context, tx *ent.Tx) error {
						defer cancel()
						return next.Commit(ctx, tx)
					})
				})
			}
			return v, err
		})
	})

	_, err := f.a.handleEphemeralPrompt(ctx, f.chatID, "good morning", nil, nil, nil, nil, models.ActionTypeJobRun, telemetry.CallPathAgentJob, ephemeralPromptOptions{})
	require.Error(t, ctx.Err())
	require.NoError(t, err)
	require.Len(t, f.meter.records, 1)
	chat, err := f.ds.GetChat(f.ctx, f.userID, f.chatID)
	require.NoError(t, err)
	require.NotNil(t, chat.ResponseID)
}

// A background message to a chat the user doesn't have is refused before a job is made for it.
func TestHandleAgentJobPromptAsync_ChatNotFound(t *testing.T) {
	f := newJobTurnFixture(t)
	someoneElse := f.client.User.Create().SetUsername("other").SetEmail("other@example.com").SetPasswordHash("hash").SaveX(f.ctx)
	theirs := f.client.Chat.Create().SetName("theirs").SetOwnerID(someoneElse.ID).SaveX(f.ctx)
	for name, chatID := range map[string]uuid.UUID{"missing": uuid.New(), "someone else's": theirs.ID} {
		_, err := f.a.HandleAgentJobPromptAsync(f.ctx, chatID, "summarise the alerts", nil, nil, nil)
		require.ErrorIs(t, err, datastore.ErrChatNotFound, name)
	}
	require.Zero(t, f.client.Job.Query().CountX(f.ctx))
}

// The skills sent with a background message are applied to its reply.
func TestHandleAgentJobPromptAsync_AppliesItsSkills(t *testing.T) {
	f := newJobTurnFixture(t)
	skill := createTestSkill(t, f.ds, f.userID, models.Ritual{Name: "Alert digest", Content: "Group the alerts by service."})

	resp, err := f.a.HandleAgentJobPromptAsync(f.ctx, f.chatID, "summarise the alerts", nil, nil, []uuid.UUID{skill.ID})
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		job, err := f.ds.GetJob(f.ctx, f.userID, resp.ID)
		return err == nil && job.Status == models.JobStatusComplete
	}, 10*time.Second, 20*time.Millisecond)

	var kinds []string
	for _, segment := range f.client.ChatMessage.Query().OnlyX(f.ctx).ContextBreakdown.Segments {
		kinds = append(kinds, segment.Kind)
	}
	require.Contains(t, kinds, string(provider.SegmentKindSkills))
}
