package connectorrig

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"entgo.io/ent/dialect/sql/schema"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/chat"
	"github.com/theimaginaryfoundation/what-iff/ent/chatmessage"
	"github.com/theimaginaryfoundation/what-iff/ent/job"
	"github.com/theimaginaryfoundation/what-iff/internal/agent"
	"github.com/theimaginaryfoundation/what-iff/internal/database"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/replyhook"
	"github.com/theimaginaryfoundation/what-iff/internal/server"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	// The rig's database is SQLite, as in the datastore tests.
	_ "github.com/mattn/go-sqlite3"
)

// World is one deployment as a scenario sees it: a database that outlives any one server, the
// model every server asks, and the API server running now. Redeploy replaces the server the way a
// deployment does.
type World struct {
	T     testing.TB
	Model *Model
	// DB reads what the servers saved. It is its own connection, so it outlives them.
	DB *ent.Client
	// Lock is the leader lock the servers' gateways share, when the scenario has one: a server that
	// led has stopped once it gave the lock up.
	Lock *LeaderLock

	dbPath string
	log    *logBuffer
	// answered are the turns whose reply was handed to the reply hooks (chat job ids).
	answered Taken
	owner    models.LoginResponse
	server   *instance
}

// instance is one API server process: its own database connections and its own lifecycle.
type instance struct {
	api    *server.Server
	client *ent.Client
	http   *httptest.Server
	// stopped is set once by stop.
	stopped bool
}

// NewWorld starts a server over an empty database, with one signed-up owner. Set the environment a
// connector reads (its on switch, say) and swap its outside addresses before calling it.
func NewWorld(t testing.TB) *World {
	t.Helper()
	for name, value := range map[string]string{
		"JWT_SECRET":           "connector-rig-access-secret-0123456789",
		"JWT_REFRESH_SECRET":   "connector-rig-refresh-secret-0123456789",
		"LOCAL_FILE_STORE_DIR": t.TempDir(),
		"DEFAULT_MODEL_NAME":   "",
	} {
		t.Setenv(name, value)
	}
	w := &World{T: t, log: &logBuffer{}, dbPath: filepath.Join(t.TempDir(), "rig.db")}
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("server log:\n%s", w.log.String())
		}
	})
	require.NoError(t, os.WriteFile(w.dbPath, emptyDatabase(t), 0o600))
	client, _ := openDatabase(t, w.dbPath)
	w.DB = client
	t.Cleanup(func() { _ = client.Close() })
	w.Model = newModel(t)
	t.Cleanup(replyhook.Register(func(_ context.Context, ev replyhook.Event) {
		if ev.JobID != nil {
			w.answered.Add(ev.JobID.String())
		}
	}))
	w.start()
	t.Cleanup(func() { w.stop(true) })

	w.call(http.MethodPost, "/user/register", map[string]any{
		"username": "rig-owner", "email": "owner@example.com", "password": "Rig-Owner-Pass-1!",
	}, &w.owner)
	return w
}

// Redeploy stops the server as a deployment does and starts the next one on the same database.
// The old process is dead afterwards: whatever it still had in hand is gone.
func (w *World) Redeploy() {
	w.T.Helper()
	w.Stop()
	w.start()
}

// RedeployWithin is Redeploy with less time to shut down in than a server normally has, so that it
// must leave what takes longer.
func (w *World) RedeployWithin(limit time.Duration) {
	w.T.Helper()
	w.stopWithin(limit, false)
	w.start()
}

// Kill ends the server without a chance to shut down: from here on it can save nothing.
func (w *World) Kill() {
	w.T.Helper()
	require.NoError(w.T, w.server.client.Close())
	// The rest only closes its connections, as the end of its process would.
	w.stopWithin(0, true)
	if w.Lock != nil {
		Eventually(w.T, "the killed server's connections to close", func() bool { return w.Lock.holder() == nil })
	}
}

// LoseTurn has the turn a killed server was running look as it does once the server has been gone
// for a while: nothing has been heard of it.
func (w *World) LoseTurn() {
	w.T.Helper()
	n, err := w.DB.Job.Update().Where(job.StatusIn(job.StatusPending, job.StatusProcessing)).
		SetUpdatedAt(time.Now().Add(-2 * datastore.TurnJobStaleAfter)).Save(context.Background())
	require.NoError(w.T, err)
	require.Equal(w.T, 1, n)
}

// StopTurn presses Stop on the running turn, as the owner does in the app.
func (w *World) StopTurn() {
	w.T.Helper()
	turn, err := w.DB.Job.Query().Where(job.StatusIn(job.StatusPending, job.StatusProcessing)).OnlyID(context.Background())
	require.NoError(w.T, err)
	w.call(http.MethodPost, "/job/"+turn.String()+"/cancel", nil, nil)
}

// SaveReply saves text as the reply of the turn a killed server was running, as if the server had
// got that far. That server never hands it to the reply hooks, so WaitForReplies does not wait for it.
func (w *World) SaveReply(thread uuid.UUID, text string) {
	w.T.Helper()
	ctx := context.Background()
	reply, err := w.DB.ChatMessage.Create().SetChatID(thread).SetMessage(text).
		SetOrigin(chatmessage.OriginAssistant).SetSentAt(time.Now()).Save(ctx)
	require.NoError(w.T, err)
	turn, err := w.DB.Job.Query().Where(job.StatusIn(job.StatusPending, job.StatusProcessing)).OnlyID(ctx)
	require.NoError(w.T, err)
	w.answered.Add(turn.String())
	require.NoError(w.T, w.DB.Job.UpdateOneID(turn).SetStatus(job.StatusInferenceComplete).SetResultID(reply.ID).Exec(ctx))
}

// RollingRedeploy starts the next server beside the running one, then stops the old one: for a
// moment both are up.
func (w *World) RollingRedeploy(overlap func()) {
	w.T.Helper()
	old := w.server
	w.start()
	overlap()
	next := w.server
	w.server = old
	w.stop(false)
	w.server = next
}

// Stop shuts the server down gracefully and ends its process.
func (w *World) Stop() { w.stop(false) }

// Up reports whether a server is running.
func (w *World) Up() bool { return !w.server.stopped }

// Start starts the next server on the same database.
func (w *World) Start() { w.start() }

func (w *World) start() {
	client, db := openDatabase(w.T, w.dbPath)
	logger := w.log.logger()
	tel, err := telemetry.Init(context.Background(), logger)
	require.NoError(w.T, err)
	api := server.NewServer(&server.Config{
		Environment: "test", EnvironmentExplicit: true,
		// The local backend takes the turn through a real provider client, over HTTP, to the
		// scenario's model. Every other model call is denied the network, as in mock mode.
		LLMBackend: "local", LocalLLMBaseURL: w.Model.url(), LocalLLMModel: "rig-model",
		OpenAIKey:                    "dummy-ci-key",
		TokenEncryptionSecret:        "connector-rig-token-secret-0123456789",
		MCPOAuthSweepInterval:        time.Hour,
		AccountDeletionPurgeInterval: time.Hour,
		OnboardingCatalogue:          "off",
	}, logger, tel, client, db)
	w.server = &instance{api: api, client: client, http: httptest.NewServer(api.Handler())}
}

// stop is safe to call twice. cleanup leaves the failure of a shutdown unreported.
func (w *World) stop(cleanup bool) { w.stopWithin(15*time.Second, cleanup) }

func (w *World) stopWithin(limit time.Duration, cleanup bool) {
	in := w.server
	if in == nil || in.stopped {
		return
	}
	in.stopped = true
	var led *heldLock
	if w.Lock != nil {
		led = w.Lock.holder()
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	in.http.Close()
	err := in.api.Shutdown(ctx)
	// Closing its database is what ends the process here: a goroutine still running can save
	// nothing more.
	_ = in.client.Close()
	if led != nil && !cleanup {
		// A gateway gives the lock up once its connections are closed. Until then the platform would
		// still hand messages to a process that is ending.
		Eventually(w.T, "the old server to close its connections", func() bool { return w.Lock.holder() != led })
	}
	if !cleanup {
		require.NoError(w.T, err)
	}
}

// Call sends an API request as the owner and decodes a 2xx answer into out (nil to ignore it).
func (w *World) Call(method, path string, body, out any) {
	w.T.Helper()
	w.call(method, path, body, out)
}

func (w *World) call(method, path string, body, out any) {
	w.T.Helper()
	status, raw := w.Try(method, path, body)
	require.Truef(w.T, status >= 200 && status < 300, "%s %s: %d %s", method, path, status, raw)
	if out != nil {
		require.NoError(w.T, json.Unmarshal(raw, out))
	}
}

// Try sends an API request as the owner and returns the answer whatever it is.
func (w *World) Try(method, path string, body any) (int, []byte) {
	w.T.Helper()
	var payload io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		require.NoError(w.T, err)
		payload = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, w.server.http.URL+"/api"+path, payload)
	require.NoError(w.T, err)
	req.Header.Set("Content-Type", "application/json")
	if w.owner.AccessToken != "" {
		req.Header.Set("Authorization", "Bearer "+w.owner.AccessToken)
	}
	resp, err := w.server.http.Client().Do(req)
	require.NoError(w.T, err)
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	require.NoError(w.T, err)
	return resp.StatusCode, raw
}

// CreatePersona adds a persona to the owner's account.
func (w *World) CreatePersona(name string) uuid.UUID {
	w.T.Helper()
	var out struct {
		ID uuid.UUID `json:"id"`
	}
	w.call(http.MethodPost, "/personality", map[string]any{
		"name": name, "system_prompt": "You are " + name + ".",
	}, &out)
	return out.ID
}

// CreateThread adds one of the owner's own (not sandboxed) threads with a persona.
func (w *World) CreateThread(persona uuid.UUID) uuid.UUID {
	w.T.Helper()
	var out struct {
		ID uuid.UUID `json:"id"`
	}
	w.call(http.MethodPost, "/chat", map[string]any{"name": "Own thread", "personality_id": persona, "tools_enabled": true}, &out)
	return out.ID
}

// Type sends a message in a thread as the owner does in the app.
func (w *World) Type(thread uuid.UUID, text string) {
	w.T.Helper()
	w.call(http.MethodPost, "/chat/"+thread.String()+"/chat-message", map[string]any{"chat_id": thread, "message": text, "origin": "User"}, nil)
}

// Replies are the persona's saved replies in a thread, oldest first.
func (w *World) Replies(thread uuid.UUID) []string {
	w.T.Helper()
	rows, err := w.DB.ChatMessage.Query().
		Where(chatmessage.HasChatWith(chat.ID(thread)), chatmessage.OriginEQ(chatmessage.OriginAssistant)).
		Order(ent.Asc(chatmessage.FieldSentAt)).
		All(context.Background())
	require.NoError(w.T, err)
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.Message)
	}
	return out
}

// WaitForTurns returns once no turn is running and every reply has been dealt with. A reply is saved
// a moment before its turn ends, so one seen in the thread may not have reached its hooks yet.
func (w *World) WaitForTurns() {
	w.T.Helper()
	Eventually(w.T, "the running turns to end", func() bool {
		running, err := w.DB.Job.Query().
			Where(job.StatusNotIn(job.StatusComplete, job.StatusCancelled, job.StatusFailed), job.JobType(agent.JobTypeChatMessage)).
			Exist(context.Background())
		require.NoError(w.T, err)
		return !running
	})
	w.WaitForReplies()
}

// WaitForReplies returns once every reply saved so far has been dealt with: the reply hooks, which
// post it to a platform, have returned. A turn counts as over before its reply is posted, so what a
// scenario says about posts needs this first.
func (w *World) WaitForReplies() {
	w.T.Helper()
	Eventually(w.T, "the saved replies to be posted", func() bool {
		ids, err := w.DB.Job.Query().
			Where(job.StatusEQ(job.StatusComplete), job.JobType(agent.JobTypeChatMessage), job.ResultIDNotNil()).
			IDs(context.Background())
		require.NoError(w.T, err)
		for _, id := range ids {
			if w.answered.count(id.String()) == 0 {
				return false
			}
		}
		return replyhook.Running() == 0
	})
}

// Eventually waits until ok reports true, and fails the scenario with what (and why, when ok says)
// after a generous deadline. Scenarios wait on conditions, never for a time.
func Eventually(t testing.TB, what string, ok func() bool) {
	t.Helper()
	within(t, waitFor, what, ok)
}

func within(t testing.TB, limit time.Duration, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(limit)
	for !ok() {
		if time.Now().After(deadline) {
			require.FailNow(t, "gave up waiting for "+what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// waitFor is how long Eventually waits: far longer than any scenario needs, since a slow machine
// under the race detector is no failure.
const waitFor = 30 * time.Second

// openDatabase opens the rig's database file. Writers wait for each other instead of failing, and
// a transaction takes the write lock when it begins, so two of them never deadlock upgrading. The
// _pragma spellings are for a pure-Go driver, which reads those instead.
func openDatabase(t testing.TB, path string) (*ent.Client, *sql.DB) {
	t.Helper()
	dsn := "file:" + filepath.ToSlash(path) + "?_fk=1&_journal_mode=WAL&_busy_timeout=20000&_synchronous=OFF&_txlock=immediate" +
		"&_pragma=busy_timeout(20000)&_pragma=journal_mode(WAL)&_pragma=synchronous(OFF)"
	db, err := sql.Open("sqlite3", dsn)
	require.NoError(t, err)
	return ent.NewClient(ent.Driver(entsql.OpenDB(dialect.SQLite, db))), db
}

var (
	emptyOnce sync.Once
	emptyDB   []byte
	emptyErr  error
)

// emptyDatabase is a migrated, seeded database file. Building it takes far longer than copying it,
// so a test binary builds it once.
func emptyDatabase(t testing.TB) []byte {
	t.Helper()
	emptyOnce.Do(func() {
		dir, err := os.MkdirTemp("", "connector-rig-")
		if err != nil {
			emptyErr = err
			return
		}
		defer os.RemoveAll(dir)
		emptyDB, emptyErr = buildEmptyDatabase(t, filepath.Join(dir, "empty.db"))
	})
	require.NoError(t, emptyErr)
	return emptyDB
}

func buildEmptyDatabase(t testing.TB, path string) ([]byte, error) {
	ctx := context.Background()
	client, db := openDatabase(t, path)
	err := client.Schema.Create(ctx, schema.WithHooks(func(next schema.Creator) schema.Creator {
		return schema.CreateFunc(func(ctx context.Context, tables ...*schema.Table) error {
			for _, tbl := range tables {
				for _, c := range tbl.Columns {
					// Postgres-only types (pgvector) have no SQLite spelling; store them as text.
					if c.SchemaType[dialect.Postgres] != "" && c.SchemaType[dialect.SQLite] == "" {
						c.SchemaType[dialect.SQLite] = "text"
					}
				}
			}
			return next.Create(ctx, tables...)
		})
	}))
	if err == nil {
		err = database.EnsureSeedData(ctx, client, zap.NewNop())
	}
	if err == nil {
		err = database.SeedCatalog(ctx, client, zap.NewNop())
	}
	if err == nil {
		// Fold the write-ahead log into the file, so the file alone is the database.
		_, err = db.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)")
	}
	if cerr := client.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, fmt.Errorf("build the rig's database: %w", err)
	}
	return os.ReadFile(path)
}

// logBuffer keeps the servers' logs, shown only when a scenario fails. A goroutine that outlives
// the test may still write to it, which t.Log would not allow.
type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func (b *logBuffer) logger() *zap.Logger {
	cfg := zap.NewDevelopmentEncoderConfig()
	return zap.New(zapcore.NewCore(zapcore.NewConsoleEncoder(cfg), zapcore.AddSync(b), zapcore.InfoLevel))
}
