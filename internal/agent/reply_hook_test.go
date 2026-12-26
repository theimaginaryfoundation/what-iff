package agent

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/metering"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/providerkeys"
	"github.com/theimaginaryfoundation/what-iff/internal/replyhook"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"
	"go.uber.org/zap"
)

func captureReplyHook(t *testing.T) <-chan replyhook.Event {
	t.Helper()
	got := make(chan replyhook.Event, 1)
	unregister := replyhook.Register(func(_ context.Context, ev replyhook.Event) { got <- ev })
	t.Cleanup(unregister)
	return got
}

func receiveReplyEvent(t *testing.T, got <-chan replyhook.Event) replyhook.Event {
	t.Helper()
	select {
	case ev := <-got:
		return ev
	case <-time.After(time.Second):
		t.Fatal("reply hook was not called")
		return replyhook.Event{}
	}
}

func TestFireReplyHookCarriesTheReplyTriggerAndJob(t *testing.T) {
	got := captureReplyHook(t)
	a := &Agent{lifecycleCtx: context.Background(), logger: zap.NewNop()}

	userID := uuid.New()
	reply := &models.ChatMessage{ID: uuid.New(), ChatID: uuid.New()}
	trigger := &models.ChatMessage{ID: uuid.New(), ChatID: reply.ChatID}
	job := &models.Job{ID: uuid.New(), JobType: JobTypeChatMessage}

	a.fireReplyHook(userID, reply, trigger, job, userTurnCallPath(job))

	ev := receiveReplyEvent(t, got)
	assert.Equal(t, userID, ev.UserID)
	assert.Equal(t, reply.ChatID, ev.ChatID)
	assert.Equal(t, reply.ID, ev.MessageID)
	require.NotNil(t, ev.TriggerMessageID)
	assert.Equal(t, trigger.ID, *ev.TriggerMessageID)
	require.NotNil(t, ev.JobID)
	assert.Equal(t, job.ID, *ev.JobID)
	assert.Equal(t, telemetry.CallPathUserChat, ev.CallPath)
}

func TestFireReplyHookForAnEphemeralPromptHasNoTrigger(t *testing.T) {
	got := captureReplyHook(t)
	a := &Agent{lifecycleCtx: context.Background(), logger: zap.NewNop()}

	reply := &models.ChatMessage{ID: uuid.New(), ChatID: uuid.New()}
	a.fireReplyHook(uuid.New(), reply, nil, nil, telemetry.CallPathAgentJob)

	ev := receiveReplyEvent(t, got)
	assert.Nil(t, ev.TriggerMessageID)
	assert.Nil(t, ev.JobID)
	assert.Equal(t, telemetry.CallPathAgentJob, ev.CallPath)
}

func TestFireReplyHookSkipsAMissingReply(t *testing.T) {
	got := captureReplyHook(t)
	a := &Agent{lifecycleCtx: context.Background(), logger: zap.NewNop()}

	a.fireReplyHook(uuid.New(), nil, nil, nil, telemetry.CallPathUserChat)

	select {
	case <-got:
		t.Fatal("hook fired without a reply")
	case <-time.After(50 * time.Millisecond):
	}
}

func TestUserTurnCallPathLabelsAgentJobRunsAsJobs(t *testing.T) {
	assert.Equal(t, telemetry.CallPathUserChat, userTurnCallPath(nil))
	assert.Equal(t, telemetry.CallPathUserChat, userTurnCallPath(&models.Job{JobType: JobTypeChatMessage}))
	assert.Equal(t, telemetry.CallPathAgentJob, userTurnCallPath(&models.Job{JobType: JobTypeAgentJobRun}))
}

// recordMeter runs onRecord when a turn's usage is recorded, the first step of the follow-up work
// after a reply (postMessageProcessing).
type recordMeter struct {
	metering.NoopMeter
	onRecord func()
}

func (m recordMeter) Record(context.Context, metering.Decision, metering.Usage) { m.onRecord() }

// newReplyHookTurnAgent returns an agent that answers with the mock model over a real database,
// and holds the follow-up work of every turn until the test's reply hook has been called.
func newReplyHookTurnAgent(t *testing.T) (a *Agent, userID, chatID uuid.UUID, events <-chan replyhook.Event, hookCameFirst *atomic.Bool) {
	t.Helper()
	_, ds, client, userID, chat := newSkillsAgentFixture(t)
	model, err := client.Model.Create().SetName("gpt-5.1").SetDisplayName("GPT-5.1").SetDescription("").SetToolSupport(true).Save(context.Background())
	require.NoError(t, err)
	require.NoError(t, client.Chat.UpdateOneID(chat.ID).SetModelID(model.ID).Exec(context.Background()))
	fired := make(chan struct{})
	got := make(chan replyhook.Event, 1)
	t.Cleanup(replyhook.Register(func(_ context.Context, ev replyhook.Event) {
		if ev.UserID == userID {
			got <- ev
			close(fired)
		}
	}))
	hookCameFirst = &atomic.Bool{}
	a = NewAgent(ds, zap.NewNop(), telemetry.LoggerOnly(zap.NewNop()), nil, AgentConfig{
		HTTPClient:       provider.DenyNetworkHTTPClient(),
		LLMBackend:       "mock",
		LifecycleContext: context.Background(),
		KeyResolver: providerkeys.NewDeploymentResolver(map[models.ModelProvider]string{
			models.ModelProviderOpenAI: "dummy-key",
		}),
	})
	a.meter = recordMeter{onRecord: func() {
		select {
		case <-fired:
			hookCameFirst.Store(true)
		case <-time.After(5 * time.Second):
		}
	}}
	return a, userID, chat.ID, got, hookCameFirst
}

// A checkpoint can take minutes. A relay that heard of the reply only after it would post the
// reply that much later than the app shows it.
func TestReplyHookDoesNotWaitForTheFollowUpWork(t *testing.T) {
	t.Run("a person's message", func(t *testing.T) {
		a, userID, chatID, events, hookCameFirst := newReplyHookTurnAgent(t)
		ctx := context.Background()
		msg, err := a.ds.CreateChatMessage(ctx, userID, models.ChatMessage{ChatID: chatID, Message: "hi", Origin: models.MessageOriginUser})
		require.NoError(t, err)
		reply, err := a.ds.CreateChatMessage(ctx, userID, models.ChatMessage{ChatID: chatID, Message: "hello", Origin: models.MessageOriginAssistant})
		require.NoError(t, err)
		job, err := a.ds.CreateJob(ctx, userID, models.Job{UserID: userID, JobType: JobTypeChatMessage, Reference: msg.ID.String(), Status: models.JobStatusProcessing})
		require.NoError(t, err)

		a.runUserChatPostInferencePhases(ctx, job, msg, reply, &chatContext{chat: &models.Chat{ID: chatID, Name: "c"}}, &provider.ModelContext{}, metering.Decision{Allowed: true})

		assert.True(t, hookCameFirst.Load(), "the reply hook waited for the follow-up work")
		assert.Equal(t, reply.ID, receiveReplyEvent(t, events).MessageID)
	})

	t.Run("a scheduled job", func(t *testing.T) {
		a, userID, chatID, events, hookCameFirst := newReplyHookTurnAgent(t)
		reply, err := a.HandleAgentJobPrompt(context.WithValue(context.Background(), middleware.UserIDKey, userID), chatID, "good morning", nil, nil, nil, nil)
		require.NoError(t, err)

		assert.True(t, hookCameFirst.Load(), "the reply hook waited for the follow-up work")
		assert.Equal(t, reply.ID, receiveReplyEvent(t, events).MessageID)
	})
}
