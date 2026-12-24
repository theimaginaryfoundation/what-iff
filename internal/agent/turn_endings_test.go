package agent

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/chatmessage"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/metering"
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
