package datastore

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

func newRunLogTestDatastore(t *testing.T) *Datastore {
	t.Helper()
	ds, cleanup := newTestDatastore(t, createMemoryImportTestSchema, createAccountBackupTestSchema, alterChatsTableForAgentJobTests, func(t *testing.T, db *sql.DB) {
		_, err := db.Exec(`CREATE TABLE agent_job_runs (
			id uuid PRIMARY KEY,
			user_id uuid NOT NULL,
			agent_job_id uuid NULL,
			source text NOT NULL,
			started_at datetime NOT NULL
		)`)
		require.NoError(t, err)
	})
	t.Cleanup(cleanup)
	ds.dialectName.Store(dialect.SQLite) // read from a table this schema does not have
	return ds
}

func TestReserveAgentJobRun(t *testing.T) {
	ds := newRunLogTestDatastore(t)
	ctx := context.Background()
	userID, jobID := uuid.New(), uuid.New()
	base := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	const window = 30 * time.Minute
	reserve := func(user uuid.UUID, at time.Time) (uuid.UUID, models.AgentJobRunWindow) {
		t.Helper()
		id, used, err := ds.ReserveAgentJobRun(ctx, models.AgentJobRunStart{UserID: user, AgentJobID: &jobID, Source: models.AgentJobRunScheduled, StartedAt: at}, 2, window)
		require.NoError(t, err)
		return id, used
	}

	first, used := reserve(userID, base)
	require.NotEqual(t, uuid.Nil, first)
	require.Zero(t, used.Count(), "the run does not count itself")
	second, used := reserve(userID, base.Add(10*time.Minute))
	require.NotEqual(t, uuid.Nil, second)
	require.Equal(t, 1, used.Count())

	refused, used := reserve(userID, base.Add(20*time.Minute))
	require.Equal(t, uuid.Nil, refused)
	require.Equal(t, 2, used.Count())
	require.True(t, used.StartedAt[0].Equal(base), "oldest first")
	require.True(t, used.Since.Equal(base.Add(-10*time.Minute)))
	refused, used = reserve(userID, base.Add(window-time.Millisecond))
	require.Equal(t, uuid.Nil, refused)
	require.Equal(t, 2, used.Count(), "the refused run was not logged")

	other, _ := reserve(uuid.New(), base.Add(20*time.Minute))
	require.NotEqual(t, uuid.Nil, other, "the limit is per user")

	// The window rolls: the first run is out of it exactly one window after it started.
	third, used := reserve(userID, base.Add(window))
	require.NotEqual(t, uuid.Nil, third)
	require.Equal(t, 1, used.Count())

	// Discarding gives the slot back, only to the run's own user, and may be repeated.
	require.NoError(t, ds.DiscardAgentJobRun(ctx, uuid.New(), third))
	refused, _ = reserve(userID, base.Add(window))
	require.Equal(t, uuid.Nil, refused)
	require.NoError(t, ds.DiscardAgentJobRun(ctx, userID, third))
	require.NoError(t, ds.DiscardAgentJobRun(ctx, userID, third))
	again, _ := reserve(userID, base.Add(window))
	require.NotEqual(t, uuid.Nil, again)
}

// Before the run log, a run counted from its first billing row inside the window, so a long run that
// started before the window still took a slot. Now only its start counts.
func TestAgentJobRunsSince_CountsStartsNotActivity(t *testing.T) {
	ds := newRunLogTestDatastore(t)
	ctx := context.Background()
	userID := uuid.New()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	for _, run := range []models.AgentJobRunStart{
		{Source: models.AgentJobRunScheduled, StartedAt: now.Add(-40 * time.Minute)}, // still running
		{Source: models.AgentJobRunWebhook, StartedAt: now.Add(-10 * time.Minute)},
		{Source: models.AgentJobRunManual, StartedAt: now.Add(-20 * time.Minute)},
		{Source: models.AgentJobRunManual, StartedAt: now.Add(time.Second)}, // another instance's clock is ahead
	} {
		run.UserID = userID
		_, err := ds.LogAgentJobRun(ctx, run)
		require.NoError(t, err)
	}
	got, err := ds.AgentJobRunsSince(ctx, userID, now.Add(-30*time.Minute))
	require.NoError(t, err)
	require.Equal(t, 3, got.Count())
	require.Equal(t, map[models.AgentJobRunSource]int{models.AgentJobRunManual: 2, models.AgentJobRunWebhook: 1}, got.BySource)
	require.True(t, got.StartedAt[0].Equal(now.Add(-20*time.Minute)))
}

func TestAgentJobRunsArePrunedAfterADay(t *testing.T) {
	ds := newRunLogTestDatastore(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	log := func(at time.Time) {
		_, err := ds.LogAgentJobRun(ctx, models.AgentJobRunStart{UserID: uuid.New(), Source: models.AgentJobRunWebhook, StartedAt: at})
		require.NoError(t, err)
	}
	rows := func() int { return ds.dbClient.AgentJobRun.Query().CountX(ctx) }

	log(now.Add(-26 * time.Hour)) // the first run logged claims a prune turn
	log(now.Add(-25 * time.Hour))
	log(now.Add(-23 * time.Hour))
	require.Equal(t, 3, rows())
	log(now)
	require.Equal(t, 2, rows(), "every user's runs older than a day are deleted")
}

// On Postgres the check and the insert are one step under a per-user lock, taken before the count.
// (SQLite, which the other tests run on, lets only one writer in at a time anyway.)
func TestReserveAgentJobRun_LocksTheUserOnPostgres(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	client := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	t.Cleanup(func() { _ = client.Close() })
	ds, err := NewDatastore(client, db, zap.NewNop(), "12345678901234567890123456789012", nil)
	require.NoError(t, err)
	ds.dialectName.Store(dialect.Postgres)
	userID := uuid.New()
	run := models.AgentJobRunStart{UserID: userID, Source: models.AgentJobRunManual, StartedAt: time.Now()}

	mock.ExpectBegin()
	mock.ExpectExec(`SELECT pg_advisory_xact_lock\(hashtextextended\(\$1, 0\)\)`).
		WithArgs("agent_job_runs:" + userID.String()).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(`SELECT .* FROM "agent_job_runs"`).
		WillReturnRows(sqlmock.NewRows([]string{"source", "started_at"}).AddRow("manual", time.Now()))
	mock.ExpectRollback()
	id, used, err := ds.ReserveAgentJobRun(context.Background(), run, 1, 30*time.Minute)
	require.NoError(t, err)
	require.Equal(t, uuid.Nil, id)
	require.Equal(t, 1, used.Count())

	mock.ExpectBegin()
	mock.ExpectExec("pg_advisory_xact_lock").WillReturnError(errors.New("db down"))
	mock.ExpectRollback()
	_, _, err = ds.ReserveAgentJobRun(context.Background(), run, 1, 30*time.Minute)
	require.ErrorContains(t, err, "db down", "no lock, no run")
	require.NoError(t, mock.ExpectationsWereMet())
}
