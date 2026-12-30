package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/job"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/metering"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"
)

// These tests run whole turns on the mock model and look at what the meter was asked. The
// open-source meter is a no-op, so nothing else here notices a turn that is charged twice, or not
// at all.

// turnMeter is a recordingMeter that also notes the state of the context each Record came with.
type turnMeter struct {
	recordingMeter
	recordCtxErrs []error
}

func (m *turnMeter) Record(ctx context.Context, d metering.Decision, u metering.Usage) {
	m.recordingMeter.Record(ctx, d, u)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.recordCtxErrs = append(m.recordCtxErrs, ctx.Err())
}

type turnMeteringFixture struct {
	a      *Agent
	meter  *turnMeter
	client *ent.Client
	chat   *models.Chat
	ctx    context.Context // carries the account
}

func newTurnMeteringFixture(t *testing.T, allow bool) *turnMeteringFixture {
	t.Helper()
	_, ds, client, userID, chat := newSkillsAgentFixture(t)
	model := client.Model.Create().SetName("gpt-metered").SetDisplayName("Metered").SetDescription("test").SetProvider("openai").SaveX(context.Background())
	client.Chat.UpdateOneID(chat.ID).SetModelID(model.ID).ExecX(context.Background())
	meter := &turnMeter{recordingMeter: recordingMeter{allow: allow}}
	a := NewAgent(ds, zap.NewNop(), telemetry.LoggerOnly(zap.NewNop()), nil, AgentConfig{LLMBackend: "mock", Meter: meter})
	return &turnMeteringFixture{a: a, meter: meter, client: client, chat: chat,
		ctx: middleware.ContextWithUser(context.Background(), userID, "")}
}

// finish waits for the run of jobID to be completely over, its post-processing included, and
// returns the job. Counting before that could miss a second record.
func (f *turnMeteringFixture) finish(t *testing.T, jobID string) *ent.Job {
	t.Helper()
	id := uuid.MustParse(jobID)
	require.Eventually(t, func() bool { return !f.a.hasRunningJob(id) }, 20*time.Second, 5*time.Millisecond)
	return f.client.Job.GetX(context.Background(), id)
}

// stopWhenReplyIsRecorded ends the run of the next turn, as Stop does, at the moment its job is
// being marked inference_complete: the reply is saved, nothing after it is.
func (f *turnMeteringFixture) stopWhenReplyIsRecorded() {
	f.client.Job.Use(func(next ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
			if jm, ok := m.(*ent.JobMutation); ok {
				if status, set := jm.Status(); set && status == job.StatusInferenceComplete {
					f.a.runningJobCancelsMu.Lock()
					for _, running := range f.a.runningJobCancels {
						running.cancel()
					}
					f.a.runningJobCancelsMu.Unlock()
				}
			}
			return next.Mutate(ctx, m)
		})
	})
}

func TestChatTurn_IsCheckedOnceAndChargedOnce(t *testing.T) {
	f := newTurnMeteringFixture(t, true)
	res, err := f.a.HandleUserMessage(f.ctx, models.ChatMessage{ChatID: f.chat.ID, Message: "hello", Origin: models.MessageOriginUser})
	require.NoError(t, err)
	j := f.finish(t, res.JobID)

	require.Equal(t, job.StatusComplete, j.Status)
	require.NotNil(t, j.ResultID)
	require.Equal(t, []string{models.ActionTypeChatMessage}, f.meter.checks)
	require.Len(t, f.meter.records, 1)
	got := f.meter.records[0]
	require.Equal(t, models.ActionTypeChatMessage, got.ActionType)
	require.Equal(t, res.JobID, got.TurnID)
	require.Equal(t, j.ResultID.String(), got.MessageID, "the charge names the saved reply")
	require.Equal(t, f.chat.ID.String(), got.ChatID)
	require.True(t, got.CallsReported)
}

func TestChatTurn_RefusedQuotaFailsTheJobWithoutAReply(t *testing.T) {
	f := newTurnMeteringFixture(t, false)
	res, err := f.a.HandleUserMessage(f.ctx, models.ChatMessage{ChatID: f.chat.ID, Message: "hello", Origin: models.MessageOriginUser})
	require.NoError(t, err)
	j := f.finish(t, res.JobID)

	require.Equal(t, job.StatusFailed, j.Status)
	require.Equal(t, "quota_exceeded", j.ErrorCode)
	require.Nil(t, j.ResultID)
	require.Equal(t, 1, f.client.ChatMessage.Query().CountX(context.Background()), "only the user's message")
	require.Len(t, f.meter.checks, 1)
	require.Empty(t, f.meter.records)
}

// A Stop that lands once the reply is saved ends the turn's follow-up work, not its record: the
// reply stays, its job completes, and it is charged once on a context the meter can still write on.
func TestChatTurn_StoppedAfterItsReplyIsSavedIsStillCharged(t *testing.T) {
	f := newTurnMeteringFixture(t, true)
	f.stopWhenReplyIsRecorded()
	res, err := f.a.HandleUserMessage(f.ctx, models.ChatMessage{ChatID: f.chat.ID, Message: "hello", Origin: models.MessageOriginUser})
	require.NoError(t, err)
	j := f.finish(t, res.JobID)

	require.Equal(t, job.StatusComplete, j.Status)
	require.NotNil(t, j.ResultID)
	require.Len(t, f.meter.records, 1)
	require.Equal(t, j.ResultID.String(), f.meter.records[0].MessageID)
	require.Equal(t, []error{nil}, f.meter.recordCtxErrs)
}

func TestScheduledRun_IsCheckedAndChargedAsOneJobRun(t *testing.T) {
	f := newTurnMeteringFixture(t, true)
	reply, err := f.a.HandleAgentJobPrompt(f.ctx, f.chat.ID, "daily note", nil, nil, nil, nil)
	require.NoError(t, err)

	require.Equal(t, []string{models.ActionTypeJobRun}, f.meter.checks)
	require.Len(t, f.meter.records, 1)
	require.Equal(t, models.ActionTypeJobRun, f.meter.records[0].ActionType)
	require.Equal(t, reply.ID.String(), f.meter.records[0].MessageID)
}

func TestScheduledRun_RefusedQuotaSavesNoReply(t *testing.T) {
	f := newTurnMeteringFixture(t, false)
	_, err := f.a.HandleAgentJobPrompt(f.ctx, f.chat.ID, "daily note", nil, nil, nil, nil)
	require.ErrorIs(t, err, ErrQuotaExceeded)

	require.Zero(t, f.client.ChatMessage.Query().CountX(context.Background()))
	require.Empty(t, f.meter.records)
}

func TestBackgroundWebhookRun_StoppedAfterItsReplyIsSavedIsStillCharged(t *testing.T) {
	f := newTurnMeteringFixture(t, true)
	f.stopWhenReplyIsRecorded()
	res, err := f.a.HandleAgentJobPromptAsync(f.ctx, f.chat.ID, "ping", nil, nil, nil)
	require.NoError(t, err)
	j := f.finish(t, res.JobID)

	require.NotNil(t, j.ResultID, "the job points at the saved reply")
	require.Len(t, f.meter.records, 1)
	require.Equal(t, models.ActionTypeJobRun, f.meter.records[0].ActionType)
	require.Equal(t, []error{nil}, f.meter.recordCtxErrs)
}

func TestWelcomeMessage_IsNeverCharged(t *testing.T) {
	f := newTurnMeteringFixture(t, false) // a meter that would refuse is not asked either
	res, err := f.a.HandleWelcomeMessagePromptAsync(f.ctx, f.chat.ID, "say hello", nil, nil)
	require.NoError(t, err)
	j := f.finish(t, res.JobID)

	require.Equal(t, job.StatusComplete, j.Status)
	require.Empty(t, f.meter.checks)
	require.Empty(t, f.meter.records)
}

// newMeteredSubagentTurn is a turn that can call run_subagent on a Qwen model served by a test
// provider answering with status and body.
func newMeteredSubagentTurn(t *testing.T, allow bool, status int, body string) (*Agent, *turnMeter, *chatCompletionsRecorder, *chatContext) {
	t.Helper()
	_, ds, client, _, chat := newSkillsAgentFixture(t)
	model := client.Model.Create().SetName("qwen3.7-plus").SetDisplayName("Qwen").SetDescription("test").SetProvider("qwen").SetToolSupport(true).SaveX(context.Background())
	chat.ModelID = model.ID
	rec := newChatCompletionsRecorder(t, status, body)
	meter := &turnMeter{recordingMeter: recordingMeter{allow: allow}}
	a := newSubagentChatCompletionsAgent(rec.srv.URL)
	a.ds, a.meter = ds, meter
	return a, meter, rec, &chatContext{userID: chat.UserID, chat: chat, model: model.Name, turnID: "turn-1"}
}

func TestRunSubagent_RefusedQuotaMakesNoCall(t *testing.T) {
	a, meter, rec, chatCtx := newMeteredSubagentTurn(t, false, http.StatusOK, chatCompletionTextBody("hi"))
	out, err := a.runSubagentTool(context.Background(), chatCtx, []byte(`{"message":"say hi"}`))
	require.NoError(t, err)

	var res runSubagentToolResult
	require.NoError(t, json.Unmarshal([]byte(out), &res))
	require.False(t, res.Success)
	require.Equal(t, []string{models.ActionTypeJobRun}, meter.checks)
	require.Zero(t, rec.requests())
	require.Empty(t, meter.records)
}

func TestRunSubagent_IsChargedOnceToItsTurn(t *testing.T) {
	a, meter, _, chatCtx := newMeteredSubagentTurn(t, true, http.StatusOK, chatCompletionTextBody("hi"))
	_, err := a.runSubagentTool(context.Background(), chatCtx, []byte(`{"message":"say hi"}`))
	require.NoError(t, err)

	require.Len(t, meter.records, 1)
	require.True(t, meter.records[0].SubagentRun)
	require.Equal(t, "turn-1", meter.records[0].TurnID)
	require.Len(t, meter.records[0].Calls, 1)
}

// Images and speech are charged as they are made, on the context of the turn or request that asked
// for them. The work is done by then, so the record must not depend on that context still running.
func TestImageAndSpeechCharges_AreWrittenAfterTheCallerIsGone(t *testing.T) {
	meter := &turnMeter{recordingMeter: recordingMeter{allow: true}}
	a := &Agent{logger: zap.NewNop(), meter: meter}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	a.billExpressionGrid(ctx, metering.Decision{}, uuid.New(), uuid.New(), uuid.New(), "")
	a.recordSpeech(ctx, metering.Decision{}, uuid.New(), uuid.New(), voice{}, provider.SpeechUsage{Characters: 5}, 5)

	require.Equal(t, []error{nil, nil}, meter.recordCtxErrs)
}
