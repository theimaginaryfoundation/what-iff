package agent

import (
	"context"
	"database/sql"
	"testing"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"entgo.io/ent/dialect/sql/schema"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/migrate"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// A finished turn's job must not get its reply draft back. The phase write that marks the reply
// saved reads the row back (drafts included) just before clearing the draft; the later phase
// writes (expression, compaction, complete) are whole-row UpdateJobs of that copy, and UpdateJob
// writes a non-empty DraftDeltas, so the full draft used to reappear on the finished job.
func TestJobPhases_ClearedReplyDraftStaysCleared(t *testing.T) {
	ctx := context.Background()
	ds, userID := newJobPhaseDatastore(t)
	created, err := ds.CreateJob(ctx, userID, models.Job{JobType: JobTypeChatMessage, Reference: uuid.NewString(), Status: models.JobStatusProcessing})
	require.NoError(t, err)
	require.NoError(t, ds.AppendJobDraftDeltas(ctx, userID, created.ID, []string{"Let me check.", "\n\nFound it."}))
	require.NoError(t, ds.AppendJobDraftReasoning(ctx, userID, created.ID, []string{"thinking"}))

	a := newTestAgent(ds)
	chatJob := created
	require.NoError(t, a.advanceJobInferenceComplete(ctx, chatJob, uuid.New()))
	require.Empty(t, chatJob.DraftDeltas, "the in-memory job reflects the clear")

	for _, status := range []models.JobStatus{models.JobStatusExpressionComplete, models.JobStatusCompactionComplete, models.JobStatusComplete} {
		require.NoError(t, a.advanceChatJobStatus(ctx, chatJob, status))
		stored, err := ds.GetJob(ctx, userID, created.ID)
		require.NoError(t, err)
		require.Equal(t, status, stored.Status)
		require.Empty(t, stored.DraftDeltas, "draft written back at %s", status)
		require.Empty(t, stored.DraftReasoning, "reasoning written back at %s", status)
	}
}

// A status change writes no draft even from a copy that still carries one: the copy is older than
// the draft column, which only the streaming appends and the clears own.
func TestAdvanceChatJobStatus_NeverWritesTheDraft(t *testing.T) {
	ctx := context.Background()
	ds, userID := newJobPhaseDatastore(t)
	created, err := ds.CreateJob(ctx, userID, models.Job{JobType: JobTypeChatMessage, Reference: uuid.NewString(), Status: models.JobStatusProcessing})
	require.NoError(t, err)
	require.NoError(t, ds.AppendJobDraftDeltas(ctx, userID, created.ID, []string{"one", " two"}))

	stale := *created
	stale.DraftDeltas = []string{"one"} // read before " two" was appended
	require.NoError(t, newTestAgent(ds).advanceChatJobStatus(ctx, &stale, models.JobStatusProcessing))

	stored, err := ds.GetJob(ctx, userID, created.ID)
	require.NoError(t, err)
	require.Equal(t, []string{"one", " two"}, stored.DraftDeltas, "the stale copy must not rewind the live draft")
}

// newJobPhaseDatastore is a Datastore over in-memory SQLite with the users, jobs and tool_calls tables and one
// account.
func newJobPhaseDatastore(t *testing.T) (*datastore.Datastore, uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	db, err := sql.Open("sqlite3", "file:"+uuid.NewString()+"?mode=memory&_fk=1")
	require.NoError(t, err)
	// Each connection to a private in-memory database is a database of its own.
	db.SetMaxOpenConns(1)
	migrator, err := schema.NewMigrate(entsql.OpenDB(dialect.SQLite, db))
	require.NoError(t, err)
	schemaMu.Lock()
	err = migrator.Create(ctx, schemaTables(migrate.UsersTable, migrate.RolesTable, migrate.UserRolesTable, migrate.JobsTable, migrate.ToolCallsTable)...)
	schemaMu.Unlock()
	require.NoError(t, err)
	client := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.SQLite, db)))
	t.Cleanup(func() { _ = client.Close(); _ = db.Close() })
	ds, err := datastore.NewDatastore(client, db, zap.NewNop(), "12345678901234567890123456789012", nil)
	require.NoError(t, err)
	u, err := client.User.Create().SetUsername("jobs").SetEmail("jobs@example.com").SetPasswordHash("hash").Save(ctx)
	require.NoError(t, err)
	return ds, u.ID
}
