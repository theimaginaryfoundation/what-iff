package agent

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"entgo.io/ent/dialect/sql/schema"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/migrate"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	agenttools "github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// jobLimitFixture runs the job tools through dispatch over in-memory SQLite, with a server that
// reads every schedule as a one-off, runIn from when the fixture was made.
type jobLimitFixture struct {
	a    *Agent
	ctx  context.Context
	chat *models.Chat
}

func newJobLimitFixture(t *testing.T, maxActive int, runIn time.Duration) *jobLimitFixture {
	t.Helper()
	ctx := context.Background()
	db, err := sql.Open("sqlite3", "file:"+filepath.Join(t.TempDir(), "agent.db")+"?_fk=1&_journal_mode=WAL&_busy_timeout=10000&_txlock=immediate")
	require.NoError(t, err)
	migrator, err := schema.NewMigrate(entsql.OpenDB(dialect.SQLite, db))
	require.NoError(t, err)
	schemaMu.Lock()
	err = migrator.Create(ctx, schemaTables(migrate.UsersTable, migrate.ChatsTable, migrate.RitualsTable, migrate.AgentJobsTable, migrate.AgentJobRitualsTable, migrate.AccountDeletionsTable)...)
	schemaMu.Unlock()
	require.NoError(t, err)
	client := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.SQLite, db)))
	t.Cleanup(func() { _ = client.Close(); _ = db.Close() })
	ds, err := datastore.NewDatastore(client, db, zap.NewNop(), "12345678901234567890123456789012", nil)
	require.NoError(t, err)
	u, err := client.User.Create().SetUsername("jobs").SetEmail("jobs@example.com").SetPasswordHash("hash").Save(ctx)
	require.NoError(t, err)

	runAt := time.Now().UTC().Add(runIn).Format(time.RFC3339)
	parsed := fmt.Sprintf(`{"schedule_type":"at","schedule":"","run_at":%q,"interval_minutes":0,"max_runs":0,"timezone":"UTC","human_summary":"Tomorrow","error_message":""}`, runAt)
	srv, _, _ := recordingServer(t, `{"id":"c","object":"chat.completion","created":1,"model":"m","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":`+strconv.Quote(parsed)+`}}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)
	a := newTestAgent(ds)
	a.maxActiveAgentJobs = maxActive
	a.MistralProvider = provider.NewMistralProvider("k", srv.URL, nil, nil)
	return &jobLimitFixture{
		a:    a,
		ctx:  withUtilityTarget(ctx, provider.UtilityRoleSimple, utilityTarget{name: "mistral-small-latest", provider: string(models.ModelProviderMistral)}),
		chat: &models.Chat{ID: uuid.New(), UserID: u.ID},
	}
}

// turn starts a turn, a run of job when it is not uuid.Nil, and returns how it calls a job tool.
func (f *jobLimitFixture) turn(t *testing.T, job uuid.UUID) func(tool, args string) (errText, jobID string) {
	t.Helper()
	ctx := f.ctx
	if job != uuid.Nil {
		ctx = models.WithJobRun(ctx, models.JobRun{AgentJobID: job})
	}
	chatCtx := offering(&chatContext{chat: f.chat}, agenttools.CreateAgentJobToolSpec.Name, agenttools.UpdateAgentJobToolSpec.Name)
	return func(tool, args string) (string, string) {
		t.Helper()
		out, _, err := f.a.dispatchToolUse(ctx, chatCtx, toolUse(tool, []byte(args)))
		require.NoError(t, err)
		var res struct {
			Success bool   `json:"success"`
			Error   string `json:"error"`
			JobID   string `json:"agent_job_id"`
		}
		require.NoError(t, json.Unmarshal([]byte(out), &res))
		require.Equal(t, res.Error == "", res.Success, out)
		return res.Error, res.JobID
	}
}

const createJobArgs = `{"schedule_input":"tomorrow","prompt":"check in"}`

func TestAgentJobTools_ActiveLimitTellsTheModelWhatToDo(t *testing.T) {
	t.Parallel()
	f := newJobLimitFixture(t, 1, 24*time.Hour)

	call := f.turn(t, uuid.Nil)
	errText, jobID := call("create_agent_job", createJobArgs)
	require.Empty(t, errText)
	errText, _ = call("create_agent_job", createJobArgs)
	require.Contains(t, errText, "change an existing one with update_agent_job")

	// update_agent_job is held to the same limit, and says what it did change.
	paused, err := f.a.ds.CreateAgentJob(f.ctx, f.chat.UserID, models.AgentJob{Prompt: "p", ScheduleInput: "daily",
		ScheduleType: models.AgentJobScheduleTypeCron, Timezone: "UTC", Status: models.AgentJobStatusPaused})
	require.NoError(t, err)
	errText, _ = call("update_agent_job", fmt.Sprintf(`{"job_id":%q,"title":"Again","status":"active"}`, paused.ID))
	require.Contains(t, errText, "updated title, but this account already has as many active jobs")

	errText, _ = call("update_agent_job", fmt.Sprintf(`{"job_id":%q,"prompt":"check in twice"}`, jobID))
	require.Empty(t, errText, "existing jobs can still be changed")
}

func TestAgentJobTools_AScheduledRunStartsOneJob(t *testing.T) {
	t.Parallel()
	f := newJobLimitFixture(t, 0, 24*time.Hour)

	// A chat turn may schedule several.
	chat := f.turn(t, uuid.Nil)
	_, first := chat("create_agent_job", createJobArgs)
	errText, _ := chat("create_agent_job", createJobArgs)
	require.Empty(t, errText)

	run := f.turn(t, uuid.MustParse(first))
	errText, next := run("create_agent_job", createJobArgs)
	require.Empty(t, errText)
	errText, _ = run("create_agent_job", createJobArgs)
	require.Contains(t, errText, "a scheduled run can start only one job")

	// The job it started may do the same when it runs.
	errText, _ = f.turn(t, uuid.MustParse(next))("create_agent_job", createJobArgs)
	require.Empty(t, errText)
}

func TestAgentJobTools_AScheduledRunCannotStartAJobRightAway(t *testing.T) {
	t.Parallel()
	f := newJobLimitFixture(t, 0, 2*time.Minute)

	errText, first := f.turn(t, uuid.Nil)("create_agent_job", createJobArgs)
	require.Empty(t, errText, "a chat turn may")
	errText, _ = f.turn(t, uuid.MustParse(first))("create_agent_job", createJobArgs)
	require.Contains(t, errText, "minimum recurring interval is 5 minutes")

	// Nor resume a paused recurring job whose next time is that close.
	paused := func(next time.Time) string {
		cron := fmt.Sprintf("0 %d %d * * ?", next.Minute(), next.Hour())
		job, err := f.a.ds.CreateAgentJob(f.ctx, f.chat.UserID, models.AgentJob{Prompt: "p", ScheduleInput: "daily", Schedule: &cron,
			ScheduleType: models.AgentJobScheduleTypeCron, Timezone: "UTC", Status: models.AgentJobStatusPaused})
		require.NoError(t, err)
		return fmt.Sprintf(`{"job_id":%q,"status":"active"}`, job.ID)
	}
	now := time.Now().UTC()
	errText, _ = f.turn(t, uuid.MustParse(first))("update_agent_job", paused(now.Add(2*time.Minute)))
	require.Contains(t, errText, "minimum recurring interval is 5 minutes")
	errText, _ = f.turn(t, uuid.MustParse(first))("update_agent_job", paused(now.Add(2*time.Hour)))
	require.Empty(t, errText)
}
