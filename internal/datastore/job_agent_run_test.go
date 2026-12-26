package datastore

import (
	"context"
	"sync"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/ent"
	entjob "github.com/theimaginaryfoundation/what-iff/ent/job"
	enttoolcall "github.com/theimaginaryfoundation/what-iff/ent/toolcall"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/modeltypes"
)

// advancedDraftJob creates a processing chat_message job with an Advanced draft whose one step
// refers to a draft tool call saved on the job.
func advancedDraftJob(t *testing.T, ds *Datastore, userID uuid.UUID) (*models.Job, uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	jobModel := baseJobModel()
	jobModel.JobType = "chat_message"
	jobModel.Status = models.JobStatusProcessing
	created, err := ds.CreateJob(ctx, userID, jobModel)
	require.NoError(t, err)

	callID := uuid.New()
	require.NoError(t, ds.CreateJobDraftToolCall(ctx, userID, created.ID, &models.ToolCall{
		ID: callID, ToolName: "web_search", ToolInput: `{"q":"x"}`, ToolOutput: "results", Step: 1,
	}))
	require.NoError(t, ds.UpdateJobDraftAgentRun(ctx, userID, created.ID, &modeltypes.AgentRunDraft{
		Run: modeltypes.AgentRun{
			Version: modeltypes.AgentRunVersion,
			Steps: []modeltypes.AgentRunStep{{Step: 1, Events: []modeltypes.AgentRunEvent{
				{Kind: modeltypes.AgentRunEventText, Text: "looking"},
				{Kind: modeltypes.AgentRunEventToolCall, ToolCallID: callID.String()},
			}}},
			Plan: []modeltypes.PlanItem{{Content: "research", Status: modeltypes.PlanItemInProgress}},
		},
		GenerationModel: "gpt-test",
	}))
	return created, callID
}

// An Advanced run that fails keeps its saved draft: the partial message carries the run (end
// reason set from the failure), the draft tool calls (moved onto it, ids kept), and the draft's
// generation metadata when the caller has none (a server shutdown).
func TestFinalizeFailedChatJobWithPartial_AdvancedDraftBecomesMessage(t *testing.T) {
	ds, cleanup := newFinalizeChatJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()
	userID := createJobTestUser(t, ds)
	chatID := createJobTestChat(t, ds, userID, createJobTestModel(t, ds))
	created, callID := advancedDraftJob(t, ds, userID)

	gotJob, resultID, err := ds.FinalizeFailedChatJobWithPartial(ctx, userID, created.ID, chatID, "", "", "Interrupted by a server shutdown", "", nil)
	require.NoError(t, err)
	require.Equal(t, models.JobStatusFailed, gotJob.Status)
	require.NotNil(t, resultID)

	msg, err := ds.dbClient.ChatMessage.Get(ctx, *resultID)
	require.NoError(t, err)
	require.Equal(t, PartialAgentRunMessage, msg.Message)
	require.Equal(t, "gpt-test", msg.GenerationModel, "the draft's metadata fills in for a shutdown")
	require.NotNil(t, msg.AgentRun)
	require.Equal(t, modeltypes.AgentRunVersion, msg.AgentRun.Version)
	require.Equal(t, modeltypes.AgentRunEndFailed, msg.AgentRun.EndReason)
	require.Equal(t, callID.String(), msg.AgentRun.Steps[0].Events[1].ToolCallID)

	call, err := ds.dbClient.ToolCall.Query().Where(enttoolcall.ID(callID)).WithChatMessage().Only(ctx)
	require.NoError(t, err)
	require.NotNil(t, call.Edges.ChatMessage)
	require.Equal(t, *resultID, call.Edges.ChatMessage.ID, "the draft tool call moved onto the partial")
	require.Equal(t, 1, call.Step)
	require.False(t, ds.dbClient.ToolCall.Query().Where(enttoolcall.ID(callID), enttoolcall.HasDraftJob()).ExistX(ctx))
}

// A failed Advanced run records the failure's stable code with its text, like any other turn.
func TestFinalizeAdvancedDraft_RecordsFailureCode(t *testing.T) {
	ds, cleanup := newFinalizeChatJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()
	userID := createJobTestUser(t, ds)
	chatID := createJobTestChat(t, ds, userID, createJobTestModel(t, ds))
	created, _ := advancedDraftJob(t, ds, userID)

	handled, err := ds.FinalizeAdvancedDraft(ctx, userID, created.ID, chatID, false, "No OpenAI API key is set.", models.ErrCodeProviderNotConfigured)
	require.NoError(t, err)
	require.True(t, handled)

	got, err := ds.dbClient.Job.Get(ctx, created.ID)
	require.NoError(t, err)
	require.Equal(t, entjob.StatusFailed, got.Status)
	require.Equal(t, models.ErrCodeProviderNotConfigured, got.ErrorCode)
}

// A run whose reply is saved needs no partial one, though its draft is still there for a moment.
func TestFinalizeAdvancedDraft_LeavesASavedReplyAlone(t *testing.T) {
	ds, cleanup := newFinalizeChatJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()
	userID := createJobTestUser(t, ds)
	chatID := createJobTestChat(t, ds, userID, createJobTestModel(t, ds))
	created, _ := advancedDraftJob(t, ds, userID)
	require.NoError(t, ds.dbClient.Job.UpdateOneID(created.ID).SetResultID(uuid.New()).Exec(ctx))

	handled, err := ds.FinalizeAdvancedDraft(ctx, userID, created.ID, chatID, false, "Interrupted by a server shutdown", "")
	require.NoError(t, err)
	require.False(t, handled)
	require.Zero(t, ds.dbClient.ChatMessage.Query().CountX(ctx))
	require.Equal(t, entjob.StatusProcessing, ds.dbClient.Job.GetX(ctx, created.ID).Status)
}

// The worker is still running while a shutdown ends its job, so it may save its reply, or a Stop may
// end the job, after FinalizeAdvancedDraft first looked at the row.
func TestFinalizeAdvancedDraft_TheRowDecidesWhenItIsWritten(t *testing.T) {
	replyID := uuid.New()
	for name, tc := range map[string]struct {
		meanwhile   func(*ent.JobUpdateOne) *ent.JobUpdateOne
		wantHandled bool
		wantStatus  entjob.Status
	}{
		"reply saved": {
			meanwhile:  func(u *ent.JobUpdateOne) *ent.JobUpdateOne { return u.SetResultID(replyID) },
			wantStatus: entjob.StatusProcessing,
		},
		"draft gone": {
			meanwhile:  func(u *ent.JobUpdateOne) *ent.JobUpdateOne { return u.ClearDraftAgentRun() },
			wantStatus: entjob.StatusProcessing,
		},
		"completed": {
			meanwhile:  func(u *ent.JobUpdateOne) *ent.JobUpdateOne { return u.SetStatus(entjob.StatusComplete) },
			wantStatus: entjob.StatusComplete,
		},
		"stopped": {
			meanwhile:   func(u *ent.JobUpdateOne) *ent.JobUpdateOne { return u.SetStatus(entjob.StatusCancelled) },
			wantHandled: true,
			wantStatus:  entjob.StatusCancelled,
		},
	} {
		t.Run(name, func(t *testing.T) {
			ds, cleanup := newFinalizeChatJobTestDatastore(t)
			defer cleanup()
			ctx := context.Background()
			userID := createJobTestUser(t, ds)
			chatID := createJobTestChat(t, ds, userID, createJobTestModel(t, ds))
			created, _ := advancedDraftJob(t, ds, userID)
			var once sync.Once
			ds.dbClient.Job.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
				return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
					v, err := next.Query(ctx, q)
					once.Do(func() { tc.meanwhile(ds.dbClient.Job.UpdateOneID(created.ID)).ExecX(ctx) })
					return v, err
				})
			}))

			handled, err := ds.FinalizeAdvancedDraft(ctx, userID, created.ID, chatID, false, "Interrupted by a server shutdown", "")
			require.NoError(t, err)
			require.Equal(t, tc.wantHandled, handled)

			got := ds.dbClient.Job.GetX(ctx, created.ID)
			require.Equal(t, tc.wantStatus, got.Status)
			require.Empty(t, got.Error)
			partials := ds.dbClient.ChatMessage.Query().AllX(ctx)
			if !tc.wantHandled {
				require.Empty(t, partials)
				if name == "reply saved" {
					require.Equal(t, replyID, *got.ResultID)
				}
				return
			}
			require.Len(t, partials, 1)
			require.Equal(t, partials[0].ID, *got.ResultID)
			require.Equal(t, modeltypes.AgentRunEndCancelled, partials[0].AgentRun.EndReason)
		})
	}
}

// What decides is read under the locks, the turn's user message before the job. SQLite, which the
// other tests run on, has no row locks.
func TestFinalizeAdvancedDraft_ReadsTheJobAgainUnderItsLock(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	client := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	t.Cleanup(func() { _ = client.Close() })
	ds, err := NewDatastore(client, db, zap.NewNop(), "12345678901234567890123456789012", nil)
	require.NoError(t, err)
	jobID, turnID := uuid.New(), uuid.New()
	row := func(resultID any) *sqlmock.Rows {
		return sqlmock.NewRows([]string{"id", "job_type", "reference", "status", "draft_agent_run", "result_id"}).
			AddRow(jobID.String(), "chat_message", turnID.String(), "processing", []byte(`{}`), resultID)
	}

	mock.ExpectQuery(`SELECT .* FROM "jobs"`).
		WillReturnRows(sqlmock.NewRows([]string{"id", "reference"}).AddRow(jobID.String(), turnID.String()))
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT .* FROM "chats"`).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(uuid.NewString()))
	mock.ExpectQuery(`SELECT .* FROM "jobs"`).WillReturnRows(row(nil))
	mock.ExpectQuery(`SELECT .* FROM "chat_messages" .* FOR UPDATE`).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(turnID.String()))
	mock.ExpectQuery(`SELECT .* FROM "jobs" .* FOR UPDATE`).WillReturnRows(row(uuid.NewString()))
	mock.ExpectRollback()

	handled, err := ds.FinalizeAdvancedDraft(context.Background(), uuid.New(), jobID, uuid.New(), false, "Interrupted by a server shutdown", "")
	require.NoError(t, err)
	require.False(t, handled)
	require.NoError(t, mock.ExpectationsWereMet())
}

// A cancelled run's draft ends as cancelled; an empty draft makes no message.
func TestConsumeDraftAgentRun_CancelledAndEmpty(t *testing.T) {
	ds, cleanup := newFinalizeChatJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()
	userID := createJobTestUser(t, ds)
	chatID := createJobTestChat(t, ds, userID, createJobTestModel(t, ds))
	created, _ := advancedDraftJob(t, ds, userID)

	_, resultID, err := ds.FinalizeCancelledChatJobWithPartial(ctx, userID, created.ID, chatID, "gpt-test", "Vix", nil)
	require.NoError(t, err)
	require.NotNil(t, resultID)
	msg, err := ds.dbClient.ChatMessage.Get(ctx, *resultID)
	require.NoError(t, err)
	require.Equal(t, modeltypes.AgentRunEndCancelled, msg.AgentRun.EndReason)
	require.Equal(t, "Vix", msg.GenerationPersonality)

	jobModel := baseJobModel()
	jobModel.JobType = "chat_message"
	jobModel.Status = models.JobStatusProcessing
	empty, err := ds.CreateJob(ctx, userID, jobModel)
	require.NoError(t, err)
	require.NoError(t, ds.UpdateJobDraftAgentRun(ctx, userID, empty.ID, &modeltypes.AgentRunDraft{}))
	_, resultID, err = ds.FinalizeFailedChatJobWithPartial(ctx, userID, empty.ID, chatID, "", "", "boom", "", nil)
	require.NoError(t, err)
	require.Nil(t, resultID, "a draft with nothing in it makes no message")
}

// N4: Stop handled by another instance (MarkChatJobCancelled) leaves the Advanced draft, and the
// worker's own finalize, reaching the idempotent terminal path, still saves the partial.
func TestMarkChatJobCancelled_KeepsAdvancedDraftForTheWorker(t *testing.T) {
	ds, cleanup := newFinalizeChatJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()
	userID := createJobTestUser(t, ds)
	chatID := createJobTestChat(t, ds, userID, createJobTestModel(t, ds))
	created, callID := advancedDraftJob(t, ds, userID)

	cancelled, err := ds.MarkChatJobCancelled(ctx, userID, created.ID)
	require.NoError(t, err)
	require.True(t, cancelled)

	gotJob, resultID, err := ds.FinalizeCancelledChatJobWithPartial(ctx, userID, created.ID, chatID, "gpt-test", "", nil)
	require.NoError(t, err)
	require.Equal(t, models.JobStatusCancelled, gotJob.Status)
	require.NotNil(t, resultID, "the idempotent path saved the partial")
	require.Equal(t, *resultID, *gotJob.ResultID)
	require.True(t, ds.dbClient.ToolCall.Query().Where(enttoolcall.ID(callID), enttoolcall.HasChatMessage()).ExistX(ctx))
}

// N4: the startup reaper finalizes an interrupted Advanced run into a partial before failing the
// rest; ClearJobDraftDeltas drops draft tool calls no message took.
func TestFailInterruptedAdvancedJobs_SavesPartialAndClearDropsOrphans(t *testing.T) {
	ds, cleanup := newFinalizeChatJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()
	userID := createJobTestUser(t, ds)
	chatID := createJobTestChat(t, ds, userID, createJobTestModel(t, ds))
	userMsg, err := ds.dbClient.ChatMessage.Create().SetMessage("go").SetOrigin("User").SetChatID(chatID).Save(ctx)
	require.NoError(t, err)
	created, _ := advancedDraftJob(t, ds, userID)
	require.NoError(t, ds.dbClient.Job.UpdateOneID(created.ID).SetReference(userMsg.ID.String()).Exec(ctx))

	n, err := ds.FailInterruptedAdvancedJobs(ctx, []string{"chat_message"}, time.Now().Add(time.Minute), "Interrupted by a server restart")
	require.NoError(t, err)
	require.Equal(t, 1, n)
	reaped, err := ds.dbClient.Job.Get(ctx, created.ID)
	require.NoError(t, err)
	require.Equal(t, entjob.StatusFailed, reaped.Status)
	require.NotNil(t, reaped.ResultID)

	// A job whose reply was saved without taking a draft row: clearing drops that row.
	other, _ := advancedDraftJob(t, ds, userID)
	require.NoError(t, ds.ClearJobDraftDeltas(ctx, userID, other.ID))
	require.False(t, ds.dbClient.ToolCall.Query().Where(enttoolcall.HasDraftJobWith(entjob.ID(other.ID))).ExistX(ctx))
}

// GetJob, which the client polls, does not read the internal draft.
func TestGetJob_OmitsAdvancedDraft(t *testing.T) {
	ds, cleanup := newFinalizeChatJobTestDatastore(t)
	defer cleanup()
	userID := createJobTestUser(t, ds)
	created, _ := advancedDraftJob(t, ds, userID)

	got, err := ds.GetJob(context.Background(), userID, created.ID)
	require.NoError(t, err)
	require.Equal(t, created.ID, got.ID)
	require.Equal(t, models.JobStatusProcessing, got.Status)
	require.NotContains(t, jobReadColumns, entjob.FieldDraftAgentRun)
}

// A scheduled run's partial reply, made from its ticket's Advanced draft, records the job the
// ticket ran for (ADR 0x040).
func TestFinalizeFailedChatJobWithPartial_AdvancedDraftKeepsTheJobRun(t *testing.T) {
	ds, cleanup := newFinalizeChatJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()
	userID := createJobTestUser(t, ds)
	chatID := createJobTestChat(t, ds, userID, createJobTestModel(t, ds))
	created, _ := advancedDraftJob(t, ds, userID)
	run := modeltypes.JobRun{AgentJobID: uuid.New(), Title: "Weekly meal planning", Prompt: "Plan."}
	ds.dbClient.Job.UpdateOneID(created.ID).SetJobRun(&run).ExecX(ctx)

	_, resultID, err := ds.FinalizeFailedChatJobWithPartial(ctx, userID, created.ID, chatID, "", "", "Stopped", "", nil)
	require.NoError(t, err)
	require.NotNil(t, resultID)
	msg, err := ds.dbClient.ChatMessage.Get(ctx, *resultID)
	require.NoError(t, err)
	require.NotNil(t, msg.JobRun)
	require.Equal(t, run, *msg.JobRun)
}

// A scheduled run's ticket keeps its job_run (ADR 0x040).
func TestCreateJob_JobRunRoundTrips(t *testing.T) {
	ds, cleanup := newFinalizeChatJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()
	userID := createJobTestUser(t, ds)
	run := modeltypes.JobRun{AgentJobID: uuid.New(), Title: "Weekly meal planning", Prompt: "Plan."}

	jobModel := baseJobModel()
	jobModel.JobType = "agent_job_run"
	jobModel.JobRun = &run
	created, err := ds.CreateJob(ctx, userID, jobModel)
	require.NoError(t, err)
	got, err := ds.GetJob(ctx, userID, created.ID)
	require.NoError(t, err)
	require.NotNil(t, got.JobRun)
	require.Equal(t, run, *got.JobRun)

}
