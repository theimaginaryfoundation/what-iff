package mcprig

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"entgo.io/ent/dialect/sql/schema"
	"github.com/google/uuid"
	"github.com/gorilla/mux"
	_ "github.com/mattn/go-sqlite3"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/ent"
	entmodel "github.com/theimaginaryfoundation/what-iff/ent/model"
	"github.com/theimaginaryfoundation/what-iff/internal/agent"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/mcpclient"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/mcpclient/mcptest"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/chat"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/job"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/mcpserver"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/ritual"
	"github.com/theimaginaryfoundation/what-iff/internal/mcpoauth"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/netguard"
	"github.com/theimaginaryfoundation/what-iff/internal/providerkeys"
	"github.com/theimaginaryfoundation/what-iff/internal/storage"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"
)

// turnDeadline is how long a scenario waits for something before it fails. Nothing waits this long
// when it works.
const turnDeadline = 30 * time.Second

// requestTimeout is the MCP client's timeout for a request that is not a tool call, as the server
// sets it.
const requestTimeout = 20 * time.Second

// rig is one person with one chat, on the app's own routes, agent and datastore.
type rig struct {
	t      *testing.T
	api    http.Handler
	public http.Handler
	db     *ent.Client
	ds     *datastore.Datastore
	agent  *agent.Agent
	oauth  *mcpoauth.Service
	locks  *advisoryLocks
	files  *memoryFiles
	models map[string]uuid.UUID
	model  *fakeModel
	userID uuid.UUID
	chatID uuid.UUID
}

// newRig starts the app with a chat on one of v's models.
func newRig(t *testing.T, v vendor) *rig {
	t.Helper()
	return newRigWithTimeout(t, v, requestTimeout)
}

// newRigWithTimeout is newRig with another request timeout for the MCP client.
func newRigWithTimeout(t *testing.T, v vendor, mcpTimeout time.Duration) *rig {
	t.Helper()
	ctx := context.Background()
	client, ds := openDB(t)
	r := &rig{t: t, db: client, ds: ds, locks: &advisoryLocks{}, files: &memoryFiles{objects: map[string][]byte{}}, models: map[string]uuid.UUID{}}

	person := client.User.Create().SetUsername("person").SetEmail("person@example.com").SetPasswordHash("x").SaveX(ctx)
	r.userID = person.ID
	for _, v := range vendors {
		r.models[v.name] = client.Model.Create().SetName(v.model).SetDisplayName(v.name).SetDescription("").
			SetProvider(entmodel.Provider(v.provider)).SetToolSupport(true).SaveX(ctx).ID
	}
	client.UserPreference.Create().SetUserID(person.ID).SetDefaultModel(r.models[v.name]).SaveX(ctx)

	r.startApp(mcpTimeout)
	r.chatID = r.newChat()
	return r
}

// anotherInstance starts a second copy of the app on the same database, with a chat and a model
// script of its own.
func (r *rig) anotherInstance() *rig {
	r.t.Helper()
	other := *r
	other.startApp(requestTimeout)
	other.chatID = other.newChat()
	return &other
}

// startApp starts the app on the rig's database.
func (r *rig) startApp(mcpTimeout time.Duration) {
	t, ds := r.t, r.ds
	t.Helper()
	ctx, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	logger := appLogger()
	r.model = newFakeModel(t)
	keys := map[models.ModelProvider]string{}
	for _, v := range vendors {
		keys[models.ModelProvider(v.provider)] = "test"
	}
	// The connector client's guard refuses loopback, where the fakes listen. This is the opt-in the
	// server uses for MCP_ALLOW_LOCALHOST_CONNECTIONS; private addresses stay refused.
	mcpHTTP := netguard.NewHTTPClient(netguard.Control(true), mcpTimeout)
	r.oauth = mcpoauth.New(ds, mcpHTTP, logger, mcpoauth.Config{AllowLocalhost: true, Locks: r.locks, MaxRefreshFailures: maxFailures})
	r.agent = agent.NewAgent(ds, logger, &telemetry.Telemetry{Logger: logger}, r.files, agent.AgentConfig{
		LifecycleContext: ctx,
		HTTPClient:       r.model.client(),
		KeyResolver:      providerkeys.NewDeploymentResolver(keys),
		LLMBackend:       "vendor",
		MCPHTTPClient:    mcpHTTP,
		MCPTokenRenewer:  r.oauth.RenewAccessToken,
	})

	connectors := mcpserver.NewHandler(ds, mcpclient.New(mcpHTTP, logger).WithTokenRenewer(r.oauth.RenewAccessToken), r.oauth, logger, mcpserver.Config{AllowLocalhostConnections: true})
	public := mux.NewRouter()
	connectors.RegisterPublicRoutes(public)
	router := mux.NewRouter()
	connectors.RegisterRoutes(router)
	chat.NewHandler(ds, logger, r.agent, chat.HandlerConfig{}).RegisterRoutes(router)
	job.NewHandlerWithCanceller(ds, r.agent, logger).RegisterRoutes(router)
	ritual.NewHandler(ds, r.files, logger).RegisterRoutes(router)
	r.public = public
	r.api = http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		router.ServeHTTP(w, req.WithContext(middleware.ContextWithUser(req.Context(), r.userID, "UTC")))
	})
	model := r.model
	t.Cleanup(func() {
		for _, refusal := range model.refused() {
			t.Errorf("the model's API refused a request: %s", refusal)
		}
	})
}

// appLogger drops the app's log, unless MCPRIG_LOG is set to follow a failing scenario.
func appLogger() *zap.Logger {
	if os.Getenv("MCPRIG_LOG") == "" {
		return zap.NewNop()
	}
	logger, err := zap.NewDevelopment()
	if err != nil {
		return zap.NewNop()
	}
	return logger
}

// memoryFiles is a storage.FileStore in memory.
type memoryFiles struct {
	mu      sync.Mutex
	objects map[string][]byte
}

var _ storage.FileStore = (*memoryFiles)(nil)

func (f *memoryFiles) UploadFile(_ context.Context, key string, content []byte, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.objects[key] = bytes.Clone(content)
	return nil
}

func (f *memoryFiles) DownloadFile(_ context.Context, key string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return bytes.Clone(f.objects[key]), nil
}

func (f *memoryFiles) DeleteFile(_ context.Context, key string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.objects, key)
	return nil
}

// emptyDB is a database file with the app's tables, made once and copied for each scenario.
var emptyDB = sync.OnceValues(func() ([]byte, error) {
	dir, err := os.MkdirTemp("", "mcprig")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	path := filepath.Join(dir, "empty.db")
	db, err := sql.Open("sqlite3", "file:"+path+"?_fk=1")
	if err != nil {
		return nil, err
	}
	client := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.SQLite, db)))
	// Postgres-only column types (pgvector) have no SQLite spelling; store them as text here.
	err = client.Schema.Create(context.Background(), schema.WithHooks(func(next schema.Creator) schema.Creator {
		return schema.CreateFunc(func(ctx context.Context, tables ...*schema.Table) error {
			for _, tbl := range tables {
				for _, c := range tbl.Columns {
					if c.SchemaType[dialect.Postgres] != "" && c.SchemaType[dialect.SQLite] == "" {
						c.SchemaType[dialect.SQLite] = "text"
					}
				}
			}
			return next.Create(ctx, tables...)
		})
	}))
	if err != nil {
		return nil, err
	}
	if err := client.Close(); err != nil {
		return nil, err
	}
	return os.ReadFile(path)
})

func openDB(t *testing.T) (*ent.Client, *datastore.Datastore) {
	t.Helper()
	empty, err := emptyDB()
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "rig.db")
	require.NoError(t, os.WriteFile(path, empty, 0o600))
	// WAL and a busy timeout let the turn's background writes wait for each other instead of failing.
	db, err := sql.Open("sqlite3", "file:"+path+"?_fk=1&_journal_mode=WAL&_busy_timeout=10000&_txlock=immediate")
	require.NoError(t, err)
	client := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.SQLite, db)))
	t.Cleanup(func() { _ = client.Close() })
	ds, err := datastore.NewDatastore(client, db, appLogger(), "12345678901234567890123456789012", nil)
	require.NoError(t, err)
	return client, ds
}

// request calls one of the app's routes as the person and decodes the answer into out.
func (r *rig) request(method, path string, body, out any) int {
	r.t.Helper()
	raw, err := json.Marshal(body)
	require.NoError(r.t, err)
	req := httptest.NewRequest(method, path, bytes.NewReader(raw))
	rec := httptest.NewRecorder()
	r.api.ServeHTTP(rec, req)
	if out != nil && rec.Code < 300 {
		require.NoError(r.t, json.Unmarshal(rec.Body.Bytes(), out), rec.Body.String())
	}
	if rec.Code >= 300 {
		r.t.Logf("%s %s answered %d: %s", method, path, rec.Code, rec.Body.String())
	}
	return rec.Code
}

func (r *rig) must(method, path string, body, out any) {
	r.t.Helper()
	require.Less(r.t, r.request(method, path, body, out), 300, "%s %s", method, path)
}

func (r *rig) newChat() uuid.UUID {
	r.t.Helper()
	var created models.Chat
	r.must("POST", "/chat", map[string]any{"name": "Rig"}, &created)
	return created.ID
}

// server starts a fake MCP server and fails the scenario if the app broke the protocol with it.
func (r *rig) server(opts mcptest.Options, tools ...mcptest.Tool) *mcptest.Server {
	r.t.Helper()
	srv := mcptest.NewServer(r.t, opts, tools...)
	r.t.Cleanup(func() {
		for _, v := range srv.Violations() {
			r.t.Errorf("the app broke the MCP protocol: %s", v)
		}
	})
	return srv
}

func (r *rig) signInServer(opts mcptest.AuthOptions) *mcptest.AuthServer {
	r.t.Helper()
	auth := mcptest.NewAuthServer(r.t, opts)
	r.t.Cleanup(func() {
		for _, v := range auth.Violations() {
			r.t.Errorf("the app broke the OAuth protocol: %s", v)
		}
	})
	return auth
}

// connector is a saved connector.
type connector struct {
	r  *rig
	id uuid.UUID
}

type settings map[string]any

// add saves srv as a connector, the way the connectors screen does, without attaching it.
func (r *rig) add(srv *mcptest.Server, extra settings) connector {
	r.t.Helper()
	body := map[string]any{"name": "Tracker", "description": "The issue tracker", "server_url": srv.URL}
	for k, v := range extra {
		body[k] = v
	}
	var saved models.MCPServer
	r.must("POST", "/mcp-servers", body, &saved)
	return connector{r, saved.ID}
}

// connect saves srv as a connector and turns it on in the chat.
func (r *rig) connect(srv *mcptest.Server, extra settings) connector {
	r.t.Helper()
	c := r.add(srv, extra)
	c.attach()
	return c
}

func (c connector) attach() {
	c.r.t.Helper()
	c.r.must("POST", fmt.Sprintf("/chat/%s/mcp-servers/%s", c.r.chatID, c.id), nil, nil)
}

func (c connector) detach() {
	c.r.t.Helper()
	c.r.must("DELETE", fmt.Sprintf("/chat/%s/mcp-servers/%s", c.r.chatID, c.id), nil, nil)
}

func (c connector) path() string { return "/mcp-servers/" + c.id.String() }

func (c connector) saved() models.MCPServer {
	c.r.t.Helper()
	var out models.MCPServer
	c.r.must("GET", c.path(), nil, &out)
	return out
}

// test runs the form's connection test with some of its fields changed, and reports whether it passed.
func (c connector) test(form map[string]any) bool {
	c.r.t.Helper()
	pass, _ := c.testSays(form)
	return pass
}

// testSays is test that also returns what the person is told.
func (c connector) testSays(form map[string]any) (pass bool, message string) {
	c.r.t.Helper()
	body := map[string]any{"connector_id": c.id, "server_url": c.saved().ServerURL}
	maps.Copy(body, form)
	var result struct {
		Pass    bool   `json:"pass"`
		Message string `json:"message"`
	}
	c.r.must("POST", "/mcp-servers/test-connection", body, &result)
	return result.Pass, result.Message
}

// tool is the name the model knows one of the connector's tools by.
func (c connector) tool(name string) string {
	return "mcp__" + strings.ReplaceAll(c.id.String(), "-", "")[:8] + "__" + name
}

// signIn goes through the connector's sign-in as a person who grants everything. It returns where
// the app sent them afterwards.
func (c connector) signIn() string {
	c.r.t.Helper()
	var done struct {
		RedirectURL string `json:"redirect_url"`
	}
	c.r.must("POST", "/mcp-servers/oauth/finish", c.approve(), &done)
	return done.RedirectURL
}

// approve starts a sign-in and grants everything at the provider. It returns the provider's answer as
// the app's sign-in page gets it.
func (c connector) approve() json.RawMessage {
	c.r.t.Helper()
	var started struct {
		URL string `json:"authorization_url"`
	}
	c.r.must("POST", c.path()+"/oauth/start", map[string]any{}, &started)
	browser := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	page, err := browser.Get(started.URL)
	require.NoError(c.r.t, err)
	_ = page.Body.Close()
	require.Equal(c.r.t, http.StatusFound, page.StatusCode, "the sign-in server refused the app's request")
	back, err := url.Parse(page.Header.Get("Location"))
	require.NoError(c.r.t, err)
	rec := httptest.NewRecorder()
	c.r.public.ServeHTTP(rec, httptest.NewRequest("GET", strings.TrimPrefix(back.RequestURI(), "/api"), nil))
	require.Contains(c.r.t, []int{http.StatusFound, http.StatusSeeOther}, rec.Code, rec.Body.String())
	_, fragment, _ := strings.Cut(rec.Header().Get("Location"), "/connector-sign-in#")
	answer, err := base64.RawURLEncoding.DecodeString(fragment)
	require.NoError(c.r.t, err)
	require.True(c.r.t, json.Valid(answer), rec.Header().Get("Location"))
	return answer
}

// Scripted model rounds.

// says ends the turn with text.
func says(text string) step {
	return func(round) answer { return answer{text: text} }
}

// calls makes one tool call.
func calls(name string, args map[string]any) step { return callsEach(newCall(name, args)) }

// callsEach makes several tool calls in one answer.
func callsEach(made ...modelCall) step {
	return func(round) answer { return answer{calls: slices.Clone(made)} }
}

func newCall(name string, args map[string]any) modelCall {
	if args == nil {
		args = map[string]any{}
	}
	raw, _ := json.Marshal(args)
	return modelCall{name: name, args: string(raw)}
}

// loads calls load_tools for some of the connector's tools.
func (c connector) loads(names ...string) step {
	return calls("load_tools", map[string]any{"mcp_server_id": c.id.String(), "tools": names})
}

// turn is a finished turn: what the model was sent, and what was saved.
type turn struct {
	t      *testing.T
	job    models.Job
	rounds []round
	reply  models.ChatMessage
}

// say sends a message and plays script as the model. It fails unless the turn completes and the
// script is used up.
func (r *rig) say(text string, script ...step) turn {
	r.t.Helper()
	tn := r.finish(r.send(text, script...))
	require.Equal(r.t, models.JobStatusComplete, tn.job.Status, "the turn failed: %s", tn.job.Error)
	return tn
}

// send starts a turn and returns its job.
func (r *rig) send(text string, script ...step) string {
	r.t.Helper()
	return r.sendMessage(map[string]any{"message": text, "origin": models.MessageOriginUser}, script...)
}

func (r *rig) sendMessage(body map[string]any, script ...step) string {
	r.t.Helper()
	r.model.play(script)
	return r.post(body)
}

// post starts a turn that goes on with the model's current script.
func (r *rig) post(body map[string]any) string {
	r.t.Helper()
	var started models.ChatMessageResponse
	r.must("POST", fmt.Sprintf("/chat/%s/chat-message", r.chatID), body, &started)
	require.NotEmpty(r.t, started.JobID)
	return started.JobID
}

func (r *rig) job(id string) models.Job {
	r.t.Helper()
	var j models.Job
	r.must("GET", "/job/"+id, nil, &j)
	return j
}

// ended reports whether a turn is over, however it ended.
func (r *rig) ended(jobID string) bool {
	r.t.Helper()
	switch r.job(jobID).Status {
	case models.JobStatusComplete, models.JobStatusFailed, models.JobStatusCancelled:
		return true
	}
	return false
}

// finish waits for a turn to end, however it ends.
func (r *rig) finish(jobID string) turn {
	r.t.Helper()
	r.eventually("the turn to end", func() bool { return r.ended(jobID) })
	j := r.job(jobID)
	rounds, left := r.model.received()
	tn := turn{t: r.t, job: j, rounds: rounds}
	if j.Status == models.JobStatusComplete {
		require.Zero(r.t, left, "the turn ended before the model's script did")
	}
	if j.ResultID != nil {
		r.must("GET", "/chat/chat-message/"+j.ResultID.String(), nil, &tn.reply)
	}
	return tn
}

// eventually polls until done. The wait is on the condition; the deadline only ends a broken run.
func (r *rig) eventually(what string, done func() bool) {
	r.t.Helper()
	deadline := time.Now().Add(turnDeadline)
	for !done() {
		if time.Now().After(deadline) {
			require.FailNow(r.t, "gave up waiting for "+what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// shown returns what the model was shown for its only call of round i (counting from 0).
func (tn turn) shown(i int) shownResult {
	tn.t.Helper()
	require.Greater(tn.t, len(tn.rounds), i+1, "the model had no round after round %d", i)
	require.Len(tn.t, tn.rounds[i+1].Results, 1)
	return tn.rounds[i+1].Results[0]
}

// saved returns the reply's saved calls of a tool, by the name the model used.
func (tn turn) saved(name string) []*models.ToolCall {
	var out []*models.ToolCall
	for _, c := range tn.reply.ToolCalls {
		if c.ToolName == name {
			out = append(out, c)
		}
	}
	return out
}

// savedOne is the reply's only saved call of a tool.
func (tn turn) savedOne(name string) *models.ToolCall {
	tn.t.Helper()
	found := tn.saved(name)
	require.Len(tn.t, found, 1, "saved calls of %s", name)
	return found[0]
}

func text(schemaDescription string) map[string]any {
	return map[string]any{"type": "string", "description": schemaDescription}
}

// args is a tool's input schema: its properties, and which of them are required. Anything else is
// refused, as most servers have it.
func args(properties map[string]any, required ...string) map[string]any {
	return map[string]any{"type": "object", "properties": properties, "required": required, "additionalProperties": false}
}

// question waits until the turn asks the person something, and returns it.
func (r *rig) question(jobID string) models.AgentPromptView {
	r.t.Helper()
	var asked models.AgentPromptView
	r.eventually("the turn to ask the person", func() bool {
		var progress models.ChatTurnProgress
		if p := r.job(jobID).Progress; p == "" || json.Unmarshal([]byte(p), &progress) != nil || progress.Prompt == nil {
			return false
		}
		asked = *progress.Prompt
		return true
	})
	return asked
}

// respond answers a question the way its card does.
func (r *rig) respond(asked models.AgentPromptView, action string, content map[string]any) {
	r.t.Helper()
	r.must("POST", fmt.Sprintf("/chat/%s/prompts/%s/answer", r.chatID, asked.ID), map[string]any{"action": action, "content": content}, nil)
}
