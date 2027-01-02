package agent

import (
	"context"
	"errors"
	"io"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/chatmessage"
	entjob "github.com/theimaginaryfoundation/what-iff/ent/job"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/metering"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"
)

// How a chat turn ends: whole turns run through handleUserMessage on a real datastore with the mock
// model, stopped or broken at a chosen point, and read back from the rows (the job, the messages,
// the files) and the meter.

// turnEndings is an account with one chat, a mock model and a server that makes one image a call.
type turnEndings struct {
	a      *Agent
	ds     *datastore.Datastore
	client *ent.Client
	userID uuid.UUID
	chatID uuid.UUID
	meter  *recordingMeter
	files  *recordingFileStore
}

func newTurnEndings(t *testing.T) *turnEndings {
	t.Helper()
	ctx := context.Background()
	a, ds, client, userID, chat := newSkillsAgentFixture(t)
	model, err := client.Model.Create().SetName("gpt-5.1").SetDisplayName("GPT-5.1").SetDescription("").Save(ctx)
	require.NoError(t, err)
	require.NoError(t, client.Chat.UpdateOneID(chat.ID).SetModelID(model.ID).Exec(ctx))
	images := imagesGenerateJSONServer(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(imagesSuccessBody("aGVsbG8=")))
	})
	t.Cleanup(images.Close)

	f := &turnEndings{a: a, ds: ds, client: client, userID: userID, chatID: chat.ID, meter: &recordingMeter{allow: true}, files: newRecordingFileStore()}
	a.mockLLM = true
	a.telemetry = &telemetry.Telemetry{Logger: zap.NewNop()}
	a.lifecycleCtx = ctx
	a.meter = f.meter
	a.tokenCounter = provider.NewTokenCounter()
	a.fileStore = f.files
	a.OpenAIProvider = newHTTPTestOpenAIProvider(images.URL)
	a.runningJobCancels = map[uuid.UUID]runningJobCancel{}
	return f
}

// Lines for a user message that drive the mock model (provider/mock_directives.go).
const (
	mockSay       = "/mock-say Here is the picture.\n"
	mockMakeImage = `/mock-tool load_tools {"tools":["generate_image"]}` + "\n" + `/mock-tool generate_image {"prompt":"a cat"}` + "\n"
	mockWait      = "/mock-wait 1m\n"
)

// send saves a user message and the pending job that answers it.
func (f *turnEndings) send(t *testing.T, text string) (*models.Job, *models.ChatMessage) {
	t.Helper()
	ctx := context.Background()
	msg, err := f.ds.CreateChatMessage(ctx, f.userID, models.ChatMessage{ChatID: f.chatID, Message: text, Origin: models.MessageOriginUser})
	require.NoError(t, err)
	job, err := f.ds.CreateJob(ctx, f.userID, models.Job{JobType: JobTypeChatMessage, Reference: msg.ID.String(), Status: models.JobStatusPending, DraftDeltas: []string{}})
	require.NoError(t, err)
	return job, msg
}

func (f *turnEndings) job(t *testing.T, id uuid.UUID) *models.Job {
	t.Helper()
	job, err := f.ds.GetJob(context.Background(), f.userID, id)
	require.NoError(t, err)
	return job
}

// replies are the chat's assistant messages, with their files.
func (f *turnEndings) replies(t *testing.T) []*ent.ChatMessage {
	t.Helper()
	rows, err := f.client.ChatMessage.Query().Where(chatmessage.OriginEQ(chatmessage.OriginAssistant)).WithFileAttachments().All(context.Background())
	require.NoError(t, err)
	return rows
}

// A reply whose files cannot be stored is still the turn's reply: the turn completes, once, without
// them, and leaves no attachment that cannot be opened.
func TestTurnEnding_FilesThatCannotBeSavedDoNotFailTheTurn(t *testing.T) {
	refused := errors.New("refused")
	for name, breakIt := range map[string]func(f *turnEndings){
		"the upload fails": func(f *turnEndings) { f.files.uploadErr = refused },
		"the row cannot be created": func(f *turnEndings) {
			f.client.FileAttachment.Use(func(next ent.Mutator) ent.Mutator {
				return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
					if m.Op().Is(ent.OpCreate) {
						return nil, refused
					}
					return next.Mutate(ctx, m)
				})
			})
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newTurnEndings(t)
			breakIt(f)
			job, msg := f.send(t, mockSay+mockMakeImage+"done")
			_, err := f.a.handleUserMessage(context.Background(), job, msg)
			require.NoError(t, err)

			require.Equal(t, models.JobStatusComplete, f.job(t, job.ID).Status)
			replies := f.replies(t)
			require.Len(t, replies, 1)
			require.Empty(t, replies[0].Edges.FileAttachments)
			require.Zero(t, f.client.FileAttachment.Query().CountX(context.Background()))
		})
	}
}

// hangingFileStore is storage whose uploads only end with their context.
type hangingFileStore struct {
	*recordingFileStore
	onUpload func()
}

func (s *hangingFileStore) UploadFile(ctx context.Context, _ string, _ []byte, _ string) error {
	s.onUpload()
	<-ctx.Done()
	return ctx.Err()
}

// deadlineFileStore notes whether an upload had a time limit.
type deadlineFileStore struct {
	*recordingFileStore
	bounded bool
}

func (s *deadlineFileStore) UploadFile(ctx context.Context, key string, content []byte, fileType string) error {
	_, s.bounded = ctx.Deadline()
	return s.recordingFileStore.UploadFile(ctx, key, content, fileType)
}

// An upload that ends because its time ran out still takes its row back.
func TestSaveGeneratedFile_AnUploadThatRunsOutOfTimeLeavesNoRow(t *testing.T) {
	f := newTurnEndings(t)
	_, msg := f.send(t, "hello")
	ctx, end := context.WithCancel(context.Background())
	defer end()
	f.a.fileStore = &hangingFileStore{recordingFileStore: f.files, onUpload: end}
	err := f.a.saveGeneratedFile(ctx, f.userID, msg, &models.FileAttachment{Name: "a.txt", FileType: "text/plain", FileContent: "aGVsbG8="})
	require.ErrorIs(t, err, context.Canceled)
	require.Zero(t, f.client.FileAttachment.Query().CountX(context.Background()))
}

// Stop does not end the saving of files, so it has a time limit of its own.
func TestSaveTurnFiles_HasATimeLimit(t *testing.T) {
	f := newTurnEndings(t)
	_, msg := f.send(t, "hello")
	store := &deadlineFileStore{recordingFileStore: f.files}
	f.a.fileStore = store
	f.a.saveTurnFiles(context.Background(), f.userID, msg, []*models.FileAttachment{{Name: "a.txt", FileType: "text/plain", FileContent: "aGVsbG8="}})
	require.True(t, store.bounded)
	require.Len(t, f.files.objects, 1)
}

// The partial reply of a turn that ended early says so too when a file of it could not be stored.
func TestSavePartialTurnFiles_NotesAFileThatCannotBeStored(t *testing.T) {
	f := newTurnEndings(t)
	_, msg := f.send(t, "hello")
	f.a.fileStore = refusingFiles{&memFiles{files: map[string][]byte{}}, func(string) bool { return true }}
	chatCtx := &chatContext{turnFiles: []*models.FileAttachment{generatedFile("notes.txt", "text/plain", "notes")}}
	f.a.savePartialTurnFiles(context.Background(), f.userID, msg.ChatID, &msg.ID, chatCtx)
	saved, err := f.a.ds.GetChatMessage(context.Background(), f.userID, msg.ID)
	require.NoError(t, err)
	require.Contains(t, saved.Message, unsavedFilesNote(1))
	require.Zero(t, f.client.FileAttachment.Query().CountX(context.Background()))
}

func TestTurnEnding_ACompletedTurnKeepsItsFiles(t *testing.T) {
	f := newTurnEndings(t)
	job, msg := f.send(t, mockSay+mockMakeImage+"done")
	_, err := f.a.handleUserMessage(metering.WithTurnSource(context.Background(), metering.TurnSourceApp), job, msg)
	require.NoError(t, err)
	require.Equal(t, models.JobStatusComplete, f.job(t, job.ID).Status)
	replies := f.replies(t)
	require.Len(t, replies, 1)
	require.Len(t, replies[0].Edges.FileAttachments, 1)
	require.Contains(t, f.files.objects, replies[0].Edges.FileAttachments[0].S3Key)
}

// stopDuringCall stops the turn while its nth model call runs. The call is logged just before it
// starts, so the stop follows a moment later; the call itself waits much longer (mockWait).
func (f *turnEndings) stopDuringCall(n int, stop context.CancelFunc) {
	var calls atomic.Int32
	f.a.logger = zap.New(zapcore.NewCore(zapcore.NewJSONEncoder(zapcore.EncoderConfig{}), zapcore.AddSync(io.Discard), zap.InfoLevel),
		zap.Hooks(func(e zapcore.Entry) error {
			if e.Message == "making inference call" && int(calls.Add(1)) == n {
				time.AfterFunc(100*time.Millisecond, stop)
			}
			return nil
		}))
}

// Stop while the model is answering keeps what streamed and the files the turn had made, and
// records the call it cut short along with the ones that finished.
func TestTurnEnding_StopDuringTheReply(t *testing.T) {
	for _, tc := range []struct {
		name, text, reply string
		advanced          bool
	}{
		{name: "text had streamed", text: mockSay + mockMakeImage + mockWait, reply: "Here is the picture."},
		{name: "nothing had streamed", text: mockMakeImage + mockWait, reply: partialTurnFilesMessage},
		{name: "an Advanced run", text: mockSay + mockMakeImage + mockWait, reply: datastore.PartialAgentRunMessage, advanced: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newTurnEndings(t)
			if tc.advanced {
				require.NoError(t, f.client.Chat.UpdateOneID(f.chatID).SetAgentLoop("advanced").Exec(context.Background()))
			}
			job, msg := f.send(t, tc.text)
			ctx, stop := context.WithCancel(metering.WithTurnSource(context.Background(), metering.TurnSourceWebhook))
			defer stop()
			f.stopDuringCall(3, stop)
			_, err := f.a.handleUserMessage(ctx, job, msg)
			require.ErrorIs(t, err, context.Canceled)

			ended := f.job(t, job.ID)
			require.Equal(t, models.JobStatusCancelled, ended.Status)
			replies := f.replies(t)
			require.Len(t, replies, 1)
			require.Equal(t, replies[0].ID, *ended.ResultID)
			require.Equal(t, tc.reply, replies[0].Message)
			require.Len(t, replies[0].Edges.FileAttachments, 1, "the picture was made and charged for")
			require.Contains(t, f.files.objects, replies[0].Edges.FileAttachments[0].S3Key)

			var turn []metering.Usage
			var allCalls []metering.CallUsage
			for _, u := range f.meter.recorded() {
				if u.ActionType == models.ActionTypeChatMessage {
					turn = append(turn, u)
					allCalls = append(allCalls, u.Calls...)
					require.Equal(t, metering.TurnSourceWebhook, u.Source)
				}
			}
			require.NotEmpty(t, turn)
			last := turn[len(turn)-1]
			require.Equal(t, true, last.Metadata["cancelled"])
			require.True(t, last.CallsReported)
			require.Len(t, allCalls, 3, "two finished calls, and the one Stop cut short")
			before := allCalls[1]
			cut := last.Calls[len(last.Calls)-1]
			require.Equal(t, last.Tokens, cut.InputTokens)
			require.Positive(t, before.InputTokens)
			require.GreaterOrEqual(t, cut.InputTokens, before.InputTokens, "it sent all the call before it had")
			require.Zero(t, cut.OutputTokens, "it had written nothing yet")
		})
	}
}

// Stop before the reply begins ends the turn as stopped: no error, no quota refusal, no message.
func TestTurnEnding_StopWhileTheContextIsPrepared(t *testing.T) {
	for name, stopAt := range map[string]func(f *turnEndings, stop context.CancelFunc){
		"loading the model": func(f *turnEndings, stop context.CancelFunc) {
			f.client.Model.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
				return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
					stop()
					return next.Query(ctx, q)
				})
			}))
		},
		"loading memories": func(f *turnEndings, stop context.CancelFunc) {
			f.a.testHooks.GetMemoriesOverride = func(ctx context.Context, _, _, _ uuid.UUID, _ string) ([]string, error) {
				stop()
				return nil, ctx.Err()
			}
		},
		"checking the quota": func(f *turnEndings, stop context.CancelFunc) {
			f.meter.allow = false
			f.meter.onCheck = stop
		},
		"loading the history": func(f *turnEndings, stop context.CancelFunc) {
			f.a.testHooks.LoadHistoryOverride = func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, int, *time.Time, string) []*models.ChatMessage {
				stop()
				return nil
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newTurnEndings(t)
			ctx, stop := context.WithCancel(context.Background())
			defer stop()
			stopAt(f, stop)
			job, msg := f.send(t, "hello")
			_, err := f.a.handleUserMessage(ctx, job, msg)
			require.ErrorIs(t, err, context.Canceled)

			ended := f.job(t, job.ID)
			require.Equal(t, models.JobStatusCancelled, ended.Status)
			require.Empty(t, ended.Error)
			require.Empty(t, f.replies(t))
			saved, err := f.ds.GetChatMessage(context.Background(), f.userID, msg.ID)
			require.NoError(t, err)
			require.Nil(t, saved.LastErrorMessage, "a stop is not a failure to retry")
		})
	}
}

// A turn that fails after its tools made files keeps them with what it had written.
func TestTurnEnding_AFailedTurnKeepsItsFiles(t *testing.T) {
	f := newTurnEndings(t)
	refused := false
	f.client.ChatMessage.Use(func(next ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
			if origin, ok := m.Field(chatmessage.FieldOrigin); ok && origin == chatmessage.OriginAssistant && !refused {
				refused = true // the reply itself is refused, its partial is not
				return nil, errors.New("refused")
			}
			return next.Mutate(ctx, m)
		})
	})
	job, msg := f.send(t, mockSay+mockMakeImage+"done")
	_, err := f.a.handleUserMessage(context.Background(), job, msg)
	require.ErrorContains(t, err, "refused")
	require.Equal(t, models.JobStatusFailed, f.job(t, job.ID).Status)
	replies := f.replies(t)
	require.Len(t, replies, 1)
	require.Len(t, replies[0].Edges.FileAttachments, 1)
}

// A panic never reaches people as Go text. After the reply was saved the turn is still complete;
// before that it fails like any other, keeping what it streamed and offering a retry.
func TestTurnEnding_Panic(t *testing.T) {
	run := func(t *testing.T, f *turnEndings, text string) (*models.Job, *models.ChatMessage) {
		t.Helper()
		job, msg := f.send(t, text)
		ctx, cancel := context.WithCancel(context.Background())
		f.a.runAsyncChatMessageJob(ctx, cancel, job, msg.ID, "processing", func() error {
			_, err := f.a.handleUserMessage(ctx, job, msg)
			return err
		})
		saved, err := f.ds.GetChatMessage(context.Background(), f.userID, msg.ID)
		require.NoError(t, err)
		return f.job(t, job.ID), saved
	}

	t.Run("after the reply was saved", func(t *testing.T) {
		f := newTurnEndings(t)
		f.meter.onRecord = func(u metering.Usage) {
			if u.ActionType == models.ActionTypeChatMessage {
				panic("boom")
			}
		}
		job, msg := run(t, f, "hello")
		require.Equal(t, models.JobStatusComplete, job.Status)
		require.Empty(t, job.Error)
		require.Nil(t, msg.LastErrorMessage)
		require.Len(t, f.replies(t), 1)
	})

	t.Run("during the reply", func(t *testing.T) {
		f := newTurnEndings(t)
		previous := onToolUseGeneratedAttachmentsForChat
		t.Cleanup(func() { onToolUseGeneratedAttachmentsForChat = previous })
		onToolUseGeneratedAttachmentsForChat = func(*Agent, *models.Chat, provider.ToolUse, []*models.FileAttachment) { panic("boom") }
		job, msg := run(t, f, mockSay+mockMakeImage+"done")
		require.Equal(t, models.JobStatusFailed, job.Status)
		require.Equal(t, turnBrokeOffMessage, job.Error)
		require.NotNil(t, msg.LastErrorMessage, "the thread offers a retry")
		require.Equal(t, turnBrokeOffMessage, *msg.LastErrorMessage)
		replies := f.replies(t)
		require.Len(t, replies, 1)
		require.Equal(t, "Here is the picture.", replies[0].Message)
		require.Equal(t, replies[0].ID, *job.ResultID)
	})
}

// A background message (a webhook's, or an agent job's) whose reply was saved is complete too.
func TestTurnEnding_PanicInABackgroundMessage(t *testing.T) {
	f := newTurnEndings(t)
	f.meter.onRecord = func(metering.Usage) { panic("boom") }
	ctx := context.WithValue(context.Background(), middleware.UserIDKey, f.userID)
	started, err := f.a.HandleAgentJobPromptAsync(ctx, f.chatID, "hello", nil, nil, nil)
	require.NoError(t, err)
	require.Eventually(t, func() bool { return isTerminalJobStatus(f.job(t, started.ID).Status) }, 10*time.Second, 20*time.Millisecond)
	job := f.job(t, started.ID)
	require.Equal(t, models.JobStatusComplete, job.Status, "its reply was already saved")
	require.Empty(t, job.Error)
	require.Len(t, f.replies(t), 1)
}

// A Stop that lands before a background run has begun ends its job without a reply, whichever API
// instance handles it: left pending, the job would hold up the thread's next turns.
func TestTurnEnding_ABackgroundMessageStoppedBeforeItBegins(t *testing.T) {
	stops := map[string]func(ctx context.Context, f *turnEndings, m *ent.JobMutation, next ent.Mutator) (ent.Value, error){
		"on this instance": func(ctx context.Context, f *turnEndings, m *ent.JobMutation, next ent.Mutator) (ent.Value, error) {
			if status, _ := m.Status(); status == entjob.StatusProcessing {
				ids, err := m.IDs(ctx)
				if err != nil {
					return nil, err
				}
				_ = f.a.cancelRunningJob(f.userID, ids[0])
			}
			return next.Mutate(ctx, m)
		},
		"on another instance": func(ctx context.Context, _ *turnEndings, m *ent.JobMutation, next ent.Mutator) (ent.Value, error) {
			created, err := next.Mutate(ctx, m)
			if err == nil && m.Op().Is(ent.OpCreate) {
				err = m.Client().Job.UpdateOneID(created.(*ent.Job).ID).SetStatus(entjob.StatusCancelled).Exec(ctx)
			}
			return created, err
		},
	}
	for name, stop := range stops {
		t.Run(name, func(t *testing.T) {
			f := newTurnEndings(t)
			f.client.Job.Use(func(next ent.Mutator) ent.Mutator {
				return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
					return stop(ctx, f, m.(*ent.JobMutation), next)
				})
			})
			ctx := context.WithValue(context.Background(), middleware.UserIDKey, f.userID)
			started, err := f.a.HandleAgentJobPromptAsync(ctx, f.chatID, "hello", nil, nil, nil)
			require.NoError(t, err)
			require.Eventually(t, func() bool { return !f.a.hasRunningJob(started.ID) }, 5*time.Second, 20*time.Millisecond)
			require.Equal(t, models.JobStatusCancelled, f.job(t, started.ID).Status)
			require.Empty(t, f.replies(t))
		})
	}
}

// A background run that works in steps and panics part-way keeps the steps it finished as a partial
// reply.
func TestTurnEnding_PanicInABackgroundAdvancedRun(t *testing.T) {
	f := newTurnEndings(t)
	require.NoError(t, f.client.Chat.UpdateOneID(f.chatID).SetAgentLoop("advanced").Exec(context.Background()))
	f.meter.onRecord = func(u metering.Usage) {
		if u.Step == 2 {
			panic("boom")
		}
	}
	ctx := context.WithValue(context.Background(), middleware.UserIDKey, f.userID)
	openPlan := `/mock-tool update_plan {"items":[{"content":"look","status":"in_progress"}]}` + "\n"
	started, err := f.a.HandleAgentJobPromptAsync(ctx, f.chatID, openPlan+"done", nil, nil, nil)
	require.NoError(t, err)
	require.Eventually(t, func() bool { return f.job(t, started.ID).ResultID != nil }, 10*time.Second, 20*time.Millisecond)
	job := f.job(t, started.ID)
	require.Equal(t, models.JobStatusFailed, job.Status)
	require.Equal(t, turnBrokeOffMessage, job.Error)
	replies := f.replies(t)
	require.Len(t, replies, 1)
	require.Equal(t, replies[0].ID, *job.ResultID)
	require.Equal(t, datastore.PartialAgentRunMessage, replies[0].Message)
}

// A stopped agent-job run that works in steps keeps its files on the partial reply, like a chat turn.
func TestTurnEnding_AStoppedAdvancedJobRunKeepsItsFiles(t *testing.T) {
	f := newTurnEndings(t)
	require.NoError(t, f.client.Chat.UpdateOneID(f.chatID).SetAgentLoop("advanced").Exec(context.Background()))
	ctx, stop := context.WithCancel(context.WithValue(context.Background(), middleware.UserIDKey, f.userID))
	defer stop()
	f.stopDuringCall(3, stop)
	_, err := f.a.handleEphemeralPrompt(ctx, f.chatID, mockSay+mockMakeImage+mockWait, nil, nil, nil, nil,
		models.ActionTypeJobRun, telemetry.CallPathAgentJob, ephemeralPromptOptions{})
	require.ErrorIs(t, err, context.Canceled)
	replies := f.replies(t)
	require.Len(t, replies, 1)
	require.Equal(t, datastore.PartialAgentRunMessage, replies[0].Message)
	require.Len(t, replies[0].Edges.FileAttachments, 1)
}

// The call Stop cut short is never recorded with less input than it must have had: a provider that
// did not get to report its usage leaves only an estimate that misses the turn's tool results.
func TestRecordCancelledChatUsage_TheCutCallsInput(t *testing.T) {
	stopped := provider.WrapCanceledWithUsage(context.Canceled, provider.CancelUsage{})
	reported := provider.WrapCanceledWithUsage(context.Canceled, provider.CancelUsage{InputTokens: 95_000, OutputTokens: 7, Available: true, Source: "claude_stream_usage"})
	finished := []provider.CallUsage{{InputTokens: 20_000}, {InputTokens: 90_000}}
	for name, tc := range map[string]struct {
		provider, model string
		cause           error
		betweenCalls    bool
		compactedAt     int
		want            int64
	}{
		"Claude, nothing reported":               {provider: "anthropic", model: "claude-sonnet-4-5", cause: stopped, want: 90_000},
		"OpenAI, nothing reported":               {provider: "openai", model: "gpt-5.1", cause: stopped, want: 90_000},
		"Claude, reported":                       {provider: "anthropic", model: "claude-sonnet-4-5", cause: reported, want: 95_000},
		"Stop landed between calls":              {provider: "openai", model: "gpt-5.1", cause: context.Canceled, betweenCalls: true, want: 90_000},
		"the run had just compacted its context": {provider: "openai", model: "gpt-5.1", cause: stopped, compactedAt: 2, want: 20_000},
	} {
		t.Run(name, func(t *testing.T) {
			meter := &recordingMeter{}
			a := &Agent{logger: zap.NewNop(), meter: meter, tokenCounter: provider.NewTokenCounter()}
			chatCtx := &chatContext{modelProvider: tc.provider, model: tc.model, callsReported: true, callInFlight: !tc.betweenCalls, compactedAt: tc.compactedAt}
			chatCtx.setCalls(append([]provider.CallUsage(nil), finished...))
			modelContext := &provider.ModelContext{}
			modelContext.Append(provider.SegmentKindUserMessage, provider.RoleUser, "hello", false)

			a.recordCancelledChatUsage(context.Background(), &models.Job{}, &models.ChatMessage{}, chatCtx, modelContext, metering.Decision{Allowed: true}, tc.cause, nil)
			records := meter.recorded()
			require.Len(t, records, 1)
			require.Equal(t, tc.want, records[0].Tokens)
			if tc.betweenCalls {
				require.Len(t, records[0].Calls, 2)
				return
			}
			require.Len(t, records[0].Calls, 3)
			require.Equal(t, tc.want, records[0].Calls[2].InputTokens)
			require.Equal(t, tc.want, records[0].Metadata["input_tokens"])
		})
	}
}

// The provider ran a stopped turn's web searches, so they are recorded with it.
func TestTurnEnding_AStoppedTurnRecordsItsWebSearches(t *testing.T) {
	f := newTurnEndings(t)
	job, msg := f.send(t, "hello")
	ctx, stop := context.WithCancel(metering.WithTurnSource(context.Background(), metering.TurnSourceApp))
	chatCtx, err := f.a.prepareUserTurnContext(ctx, f.userID, msg, nil)
	require.NoError(t, err)
	stop()
	adapter := provider.NewMockAdapter(provider.MockAdapterConfig{Mode: provider.MockModeEcho, EchoText: "hello"})
	_, _, err = f.a.runGeneration(ctx, f.userID, job, msg, chatCtx, adapter, generationOptions{provider: "mock", vendorWebSearches: func() int { return 2 }})
	require.ErrorIs(t, err, context.Canceled)

	f.a.recordCancelledChatUsage(context.WithoutCancel(ctx), job, msg, chatCtx, &provider.ModelContext{}, metering.Decision{Allowed: true}, err, nil)
	records := f.meter.recorded()
	require.Len(t, records, 2)
	require.Equal(t, models.ActionTypeChatMessage, records[0].ActionType)
	require.Len(t, records[0].Calls, 1, "the first call, cut short")
	require.Equal(t, models.ActionTypeWebSearch, records[1].ActionType)
	require.Equal(t, 2, records[1].WebSearchCount)
}

// A second retry of a message, sent while the first is still being checked, joins the first one's
// run instead of starting another.
func TestRetryUserChatMessage_TwoAtOnceStartOneRun(t *testing.T) {
	f := newTurnEndings(t)
	ctx := middleware.ContextWithUser(context.Background(), f.userID, "")
	msg, err := f.ds.CreateChatMessage(ctx, f.userID, models.ChatMessage{ChatID: f.chatID, Message: mockWait + "hello", Origin: models.MessageOriginUser})
	require.NoError(t, err)

	var other *models.ChatMessageResponse
	previous := moderateTurnText
	t.Cleanup(func() { moderateTurnText = previous })
	moderateTurnText = func(context.Context, *Agent, ModerationCheck) (ModerationVerdict, error) {
		moderateTurnText = nil
		var err error
		other, err = f.a.RetryUserChatMessage(ctx, f.chatID, msg.ID)
		require.NoError(t, err)
		return ModerationVerdict{}, nil
	}
	resp, err := f.a.RetryUserChatMessage(ctx, f.chatID, msg.ID)
	require.NoError(t, err)
	require.Equal(t, other.JobID, resp.JobID)
	require.Equal(t, 1, f.client.Job.Query().CountX(ctx))

	require.NoError(t, f.a.CancelJob(ctx, f.userID, uuid.MustParse(resp.JobID)))
	waitForRun(t, f.a, resp.JobID)
}

// What a provider stores after the reply is saved (OpenAI's own images) is not cut short by a Stop
// that comes this late, but has a time limit.
func TestFinishGeneration_ALateStopDoesNotReachAfterSave(t *testing.T) {
	f := newTurnEndings(t)
	_, msg := f.send(t, "hello")
	chat, err := f.ds.GetChat(context.Background(), f.userID, f.chatID)
	require.NoError(t, err)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	called := false
	_, _, err = f.a.finishGeneration(ctx, f.userID, msg, &chatContext{chat: chat, model: "gpt-5.1"}, provider.NewMockAdapter(provider.MockAdapterConfig{}), generationOptions{
		provider: "mock",
		afterSave: func(ctx context.Context, _ *models.ChatMessage) {
			called = true
			stop()
			require.NoError(t, ctx.Err())
			_, limited := ctx.Deadline()
			require.True(t, limited)
		},
	}, &provider.GenerateResponse{ID: "resp_1", Text: "Hi."}, nil, nil)
	require.NoError(t, err)
	require.True(t, called)
}
