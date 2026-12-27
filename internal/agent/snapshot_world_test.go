package agent

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"maps"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/chat"
	"github.com/theimaginaryfoundation/what-iff/ent/chatmessage"
	"github.com/theimaginaryfoundation/what-iff/ent/fileattachment"
	"github.com/theimaginaryfoundation/what-iff/ent/hook"
	entmodel "github.com/theimaginaryfoundation/what-iff/ent/model"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider/modeltest"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore/sqlitetest"
	"github.com/theimaginaryfoundation/what-iff/internal/metering"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/providerkeys"
	"github.com/theimaginaryfoundation/what-iff/internal/storage"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"
)

// snapWorld is one account in a conversation, stored in a real datastore, whose turns run through
// the real agent up to a fake vendor API. Everything that reaches a context (ids, times, contents)
// is fixed, so a turn sends the same bytes on every run.
type snapWorld struct {
	t     testing.TB
	ctx   context.Context
	db    *ent.Client
	ds    *datastore.Datastore
	agent *Agent
	model *modeltest.Model
	api   modeltest.Vendor
	files *snapFiles
	// recall is what memory search finds.
	recall *snapRecall
	meter  *snapMeter

	userID, chatID, personalityID, modelID uuid.UUID
	// clock is when the next message is sent. Each message moves it on.
	clock time.Time
	last  uuid.UUID
	// timezone is the one the person's browser reports.
	timezone string
	// sending is set while a turn runs, rather than the case storing messages itself.
	sending bool

	// names are what the case called the things it stored, by id.
	names map[string]string
	// sent is every request the model received, and turns how many turns sent them.
	sent  []snapRequest
	turns int
	// said is the newest message the case or a turn stored.
	said string
	// story is what the turns did, for the turn snapshots; told is what it has covered.
	story []string
	told  []uuid.UUID
	// startsOver is why a request, by number, cannot reuse the one before it in the prompt cache.
	startsOver map[int]string
}

// snapRequest is one request the model received.
type snapRequest struct {
	api        modeltest.Vendor
	turn, call int
	body       string
	// said is the newest message in the history when the turn began, "" for the first turn.
	said       string
	startsOver string
}

// snapStart is a Monday morning. The account is in UTC unless a case says otherwise.
var snapStart = time.Date(2026, time.March, 2, 9, 0, 0, 0, time.UTC)

// id is the id of the thing called name, the same in every world.
func (w *snapWorld) id(name string) uuid.UUID {
	id := uuid.NewSHA1(uuid.NameSpaceOID, []byte("context snapshot: "+name))
	w.names[id.String()] = name
	return id
}

const snapPersonality = "You are Wren, a dry-witted field naturalist. You keep answers short and you like birds more than people."

func newSnapWorld(t testing.TB, v modeltest.Vendor) *snapWorld {
	t.Helper()
	ctx, stop := context.WithCancel(context.Background())
	logger := zap.NewNop()
	db, ds := sqlitetest.Open(t, logger)
	t.Cleanup(stop)
	w := &snapWorld{
		t: t, ctx: ctx, db: db, ds: ds, model: modeltest.NewModel(t), clock: snapStart,
		files:  &snapFiles{objects: map[string][]byte{}},
		recall: &snapRecall{Datastore: ds},
		api:    v, timezone: "UTC",
		names: map[string]string{}, startsOver: map[int]string{},
	}
	w.userID, w.chatID, w.personalityID, w.modelID = w.id("user"), w.id("chat"), w.id("personality"), w.id("model")
	keys := map[models.ModelProvider]string{}
	for _, v := range modeltest.Vendors {
		keys[models.ModelProvider(v.Provider)] = "test"
	}
	w.meter = &snapMeter{Meter: metering.NoopMeter{}}
	if metering.New != nil {
		w.meter.Meter = metering.New(ds, logger)
	}
	w.agent = NewAgent(ds, logger, &telemetry.Telemetry{Logger: logger}, w.files, AgentConfig{
		LifecycleContext: ctx,
		HTTPClient:       w.model.Client(),
		KeyResolver:      providerkeys.NewDeploymentResolver(keys),
		LLMBackend:       "vendor",
		Meter:            w.meter,
	})
	w.agent.testHooks.RetrievalStore = w.recall

	// The app stamps a reply with the real time; here it comes a minute after its message.
	db.ChatMessage.Use(func(next ent.Mutator) ent.Mutator {
		return hook.ChatMessageFunc(func(ctx context.Context, m *ent.ChatMessageMutation) (ent.Value, error) {
			if origin, _ := m.Origin(); m.Op().Is(ent.OpCreate) && origin == chatmessage.OriginAssistant && w.sending {
				m.SetSentAt(w.clock.Add(time.Minute))
			}
			return next.Mutate(ctx, m)
		})
	})

	db.User.Create().SetID(w.userID).SetUsername("robin").SetEmail("robin@example.com").SetPasswordHash("x").
		SetFirstName("Robin").SaveX(ctx)
	db.Model.Create().SetID(w.modelID).SetName(v.Model).SetDisplayName(v.Name).SetDescription("").
		SetProvider(entmodel.Provider(v.Provider)).SetToolSupport(true).SetVisionSupport(true).SaveX(ctx)
	db.Personality.Create().SetID(w.personalityID).SetName("Wren").SetSystemPrompt(snapPersonality).
		SetUserID(w.userID).SaveX(ctx)
	db.UserPreference.Create().SetUserID(w.userID).SetDefaultModel(w.modelID).SetDefaultPersonality(w.personalityID).SaveX(ctx)
	db.Chat.Create().SetID(w.chatID).SetName("Field notes").SetOwnerID(w.userID).
		SetPersonalityID(w.personalityID).SetModelID(w.modelID).SaveX(ctx)
	if prepareSnapWorld != nil {
		prepareSnapWorld(w)
	}
	return w
}

// person and wren add a message to the conversation so far, a minute after the one before.
func (w *snapWorld) person(text string, with ...func(*ent.ChatMessageCreate)) uuid.UUID {
	return w.message(chatmessage.OriginUser, text, with...)
}

func (w *snapWorld) wren(text string, with ...func(*ent.ChatMessageCreate)) uuid.UUID {
	return w.message(chatmessage.OriginAssistant, text, with...)
}

func (w *snapWorld) message(origin chatmessage.Origin, text string, with ...func(*ent.ChatMessageCreate)) uuid.UUID {
	id := w.id("message sent " + w.clock.Format("Mon 15:04"))
	c := w.db.ChatMessage.Create().SetID(id).SetChatID(w.chatID).SetOrigin(origin).SetMessage(text).
		SetTokens(int64(len(text) / 4)).SetReadStatus(chatmessage.ReadStatusRead).SetSentAt(w.clock)
	for _, f := range with {
		f(c)
	}
	c.SaveX(w.ctx)
	w.last, w.said = id, text
	w.later(time.Minute)
	return id
}

// later moves the clock on before the next message.
func (w *snapWorld) later(d time.Duration) { w.clock = w.clock.Add(d) }

// file stores an attachment's row and bytes, and returns a message option that attaches it.
func (w *snapWorld) file(name, mediaType string, content []byte, with ...func(*ent.FileAttachmentCreate)) uuid.UUID {
	id := w.id(name)
	key := storage.FileKeyForImage(w.userID, id, name)
	c := w.db.FileAttachment.Create().SetID(id).SetName(name).SetFileType(mediaType).SetS3Key(key).
		SetOwnerID(w.userID).SetOrigin(fileattachment.OriginUser).SetCreatedAt(w.clock).SetUpdatedAt(w.clock)
	for _, f := range with {
		f(c)
	}
	c.SaveX(w.ctx)
	w.files.objects[key] = content
	return id
}

// picture stores a small image of one colour, with a thumbnail of its own.
func (w *snapWorld) picture(name string, c color.Color) uuid.UUID {
	id := w.file(name, "image/png", snapPNG(w.t, 8, c))
	w.files.objects[storage.FileKeyForImageThumbnail(w.userID, id)] = snapPNG(w.t, 2, c)
	return id
}

func snapPNG(t testing.TB, size int, c color.Color) []byte {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	for i := range size * size {
		img.Set(i%size, i/size, c)
	}
	var b bytes.Buffer
	require.NoError(t, png.Encode(&b, img))
	return b.Bytes()
}

func attached(ids ...uuid.UUID) func(*ent.ChatMessageCreate) {
	return func(c *ent.ChatMessageCreate) { c.AddFileAttachmentIDs(ids...) }
}

// says sends a plain message, which the model answers in one round.
func (w *snapWorld) says(text string) { w.send(models.ChatMessage{Message: text}) }

// send runs one turn against the script, which is a one-word reply when there is none.
func (w *snapWorld) send(msg models.ChatMessage, script ...modeltest.Step) *models.Job {
	w.t.Helper()
	msg.ChatID, msg.Origin, msg.SentAt = w.chatID, models.MessageOriginUser, w.clock
	return w.turn(msg.Message, script, func(ctx context.Context) (*models.ChatMessageResponse, error) {
		return w.agent.HandleUserMessage(ctx, msg)
	})
}

// turn runs what start starts, keeps the requests it sends, and waits for its reply.
func (w *snapWorld) turn(title string, script []modeltest.Step, start func(context.Context) (*models.ChatMessageResponse, error)) *models.Job {
	w.t.Helper()
	if script == nil {
		script = []modeltest.Step{modeltest.Says("Noted.")}
	}
	var mu sync.Mutex
	var answered []modeltest.Answer
	script = slices.Clone(script)
	for i, step := range script {
		script[i] = func(r modeltest.Round) modeltest.Answer {
			a := step(r)
			mu.Lock()
			defer mu.Unlock()
			answered = append(answered, a)
			return a
		}
	}
	w.model.Play(script)
	w.tellFromHere()
	w.sending = true
	defer func() { w.sending = false }()
	res, err := start(w.requestContext())
	require.NoError(w.t, err)
	job := w.finish(uuid.MustParse(res.JobID))
	require.Empty(w.t, w.model.Refused(), "the model's API refused a request")
	w.later(2 * time.Minute)
	rounds, left := w.model.Received()
	require.Zero(w.t, left, "the turn ended before its script did: %s", job.Error)
	w.turns++
	for i, r := range rounds {
		w.sent = append(w.sent, snapRequest{api: w.api, turn: w.turns, call: i + 1, body: r.Body, said: w.said, startsOver: w.startsOver[len(w.sent)+1]})
	}
	if reply, err := w.db.ChatMessage.Query().Where(chatmessage.HasChatWith(chat.ID(w.chatID))).
		Order(ent.Desc(chatmessage.FieldSentAt)).First(w.ctx); err == nil {
		w.last, w.said = reply.ID, reply.Message
	}
	mu.Lock()
	defer mu.Unlock()
	w.tell(title, answered, rounds, job)
	return job
}

// requestContext is the context of a request from the person.
func (w *snapWorld) requestContext() context.Context {
	return middleware.ContextWithUser(w.ctx, w.userID, w.timezone)
}

// running reports whether any turn's goroutine is still at work.
func (w *snapWorld) running() bool {
	w.agent.runningJobCancelsMu.Lock()
	defer w.agent.runningJobCancelsMu.Unlock()
	return len(w.agent.runningJobCancels) > 0
}

// finish waits for the job to end.
func (w *snapWorld) finish(jobID uuid.UUID) *models.Job {
	w.t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		job, err := w.ds.GetJob(w.ctx, w.userID, jobID)
		require.NoError(w.t, err)
		ended := job.Status == models.JobStatusComplete || job.Status == models.JobStatusFailed || job.Status == models.JobStatusCancelled
		// A stopped or failed turn still saves and records after its job says so.
		if ended && !w.running() {
			return job
		}
		require.True(w.t, time.Now().Before(deadline), "the turn did not end (job %s)", job.Status)
		time.Sleep(2 * time.Millisecond)
	}
}

// snapRecall is the datastore with memory search, which needs pgvector, answered from a list.
type snapRecall struct {
	*datastore.Datastore
	memories, summaries []*models.Memory
}

// GetRelatedMemories finds the account's memories, which a sandboxed conversation may not read (the
// real search leaves them out in SQL).
func (r *snapRecall) GetRelatedMemories(_ context.Context, _, _ uuid.UUID, _ []float32, _ uuid.UUID, sandboxed bool, _ models.RelatedMemoryFilter) ([]*models.Memory, error) {
	if sandboxed {
		return nil, nil
	}
	return r.memories, nil
}

func (r *snapRecall) GetRelatedPersonalitySummaries(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, []float32, int) ([]*models.Memory, error) {
	return r.summaries, nil
}

// snapFiles is object storage in memory.
type snapFiles struct {
	mu      sync.Mutex
	objects map[string][]byte
}

var _ storage.FileStore = (*snapFiles)(nil)

func (f *snapFiles) UploadFile(_ context.Context, key string, content []byte, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.objects[key] = bytes.Clone(content)
	return nil
}

func (f *snapFiles) DownloadFile(_ context.Context, key string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return bytes.Clone(f.objects[key]), nil
}

func (f *snapFiles) DeleteFile(_ context.Context, key string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.objects, key)
	return nil
}

// keyOf is the key an object with this content is stored under, "" when there is none.
func (f *snapFiles) keyOf(content []byte) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, key := range slices.Sorted(maps.Keys(f.objects)) {
		if bytes.Equal(f.objects[key], content) {
			return key
		}
	}
	return ""
}
