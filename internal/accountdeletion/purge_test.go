package accountdeletion

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"entgo.io/ent/dialect/sql/schema"
	"github.com/google/uuid"
	"github.com/pgvector/pgvector-go"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/agentjobrun"
	"github.com/theimaginaryfoundation/what-iff/ent/chatgroup"
	"github.com/theimaginaryfoundation/what-iff/ent/chatmessage"
	"github.com/theimaginaryfoundation/what-iff/ent/checkpointsnapshot"
	entmemory "github.com/theimaginaryfoundation/what-iff/ent/memory"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/storage"
	"go.uber.org/zap"
)

// newPurgeTestDB opens SQLite with the real schema (ent auto-migrate), so foreign keys and their
// ON DELETE actions are the ones Postgres gets.
func newPurgeTestDB(t *testing.T) (*ent.Client, *datastore.Datastore) {
	t.Helper()
	db, err := sql.Open(testSQLiteDriver, testSQLiteDSN())
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	client := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.SQLite, db)))
	t.Cleanup(func() { _ = client.Close() })

	// Postgres-only column types (pgvector) have no SQLite spelling; store them as text here.
	err = client.Schema.Create(context.Background(), schema.WithHooks(func(next schema.Creator) schema.Creator {
		return schema.CreateFunc(func(ctx context.Context, tables ...*schema.Table) error {
			for _, tbl := range tables {
				for _, c := range tbl.Columns {
					if c.SchemaType != nil && c.SchemaType[dialect.Postgres] != "" && c.SchemaType[dialect.SQLite] == "" {
						c.SchemaType[dialect.SQLite] = "text"
					}
				}
			}
			return next.Create(ctx, tables...)
		})
	}))
	require.NoError(t, err)

	ds, err := datastore.NewDatastore(client, db, zap.NewNop(), "12345678901234567890123456789012", nil)
	require.NoError(t, err)
	return client, ds
}

// seedAccount gives a user one of each row the purge must find by a path other than the user
// row's own cascades, and returns the user id.
func seedAccount(t *testing.T, c *ent.Client, name string) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	u := c.User.Create().SetUsername(name).SetEmail(name + "@example.com").SetPasswordHash("x").SaveX(ctx)
	folder := c.ChatGroup.Create().SetUserID(u.ID).SetName("folder").SaveX(ctx)
	ch := c.Chat.Create().SetName("thread").SetOwner(u).SetGroup(folder).SaveX(ctx)
	for i := 0; i < 5; i++ {
		msg := c.ChatMessage.Create().SetChat(ch).SetMessage("hello").SetOrigin(chatmessage.OriginUser).SetSentAt(time.Now()).SaveX(ctx)
		c.ToolCall.Create().SetToolName("search").SetChatMessage(msg).SaveX(ctx)
	}
	for i := 0; i < 3; i++ {
		m := c.Memory.Create().SetOwner(u).SetContent("likes tea").
			SetScope(entmemory.ScopeUser).SetType(entmemory.TypeContext).SaveX(ctx)
		c.Embedding.Create().SetMemory(m).SetEmbedding(pgvector.NewVector([]float32{1, 2, 3})).SaveX(ctx)
	}
	att := c.FileAttachment.Create().SetOwner(u).SetName("notes.txt").SetFileType("text/plain").SaveX(ctx)
	c.FileChunk.Create().SetFileAttachment(att).SetContent("chunk").SetSequence(0).
		SetEmbedding(pgvector.NewVector([]float32{1, 2, 3})).SaveX(ctx)
	c.CheckpointSnapshot.Create().SetUserID(u.ID).SetKind(checkpointsnapshot.KindSummary).
		SetContent("summary").SetContentHash("h").SaveX(ctx)
	c.ChatSkillState.Create().SetChatID(ch.ID).SetRitualID(uuid.New()).SaveX(ctx)
	c.AuditLog.Create().SetCategory("account_backup").SetAction("export").SetMessage("exported").
		SetSubjectUserID(u.ID).SaveX(ctx)
	c.AgentJobRun.Create().SetUserID(u.ID).SetSource(agentjobrun.SourceScheduled).SaveX(ctx)
	return u.ID
}

type rowCounts struct {
	users, folders, chats, messages, toolCalls, memories, embeddings, attachments, chunks, snapshots, skillStates, audit, jobRuns int
}

func countRows(t *testing.T, c *ent.Client, userID uuid.UUID) rowCounts {
	t.Helper()
	ctx := context.Background()
	var n rowCounts
	n.users = c.User.Query().Where(func(s *entsql.Selector) { s.Where(entsql.EQ("id", userID)) }).CountX(ctx)
	n.folders = c.ChatGroup.Query().Where(chatgroup.UserID(userID)).CountX(ctx)
	chatIDs := c.Chat.Query().Where(func(s *entsql.Selector) { s.Where(entsql.EQ("user_chats", userID)) }).IDsX(ctx)
	n.chats = len(chatIDs)
	msgIDs := c.ChatMessage.Query().Where(func(s *entsql.Selector) { s.Where(entsql.In("chat_messages", anys(chatIDs)...)) }).IDsX(ctx)
	n.messages = len(msgIDs)
	n.toolCalls = c.ToolCall.Query().Where(func(s *entsql.Selector) { s.Where(entsql.In("chat_message_tool_calls", anys(msgIDs)...)) }).CountX(ctx)
	memIDs := c.Memory.Query().Where(func(s *entsql.Selector) { s.Where(entsql.EQ("user_memories", userID)) }).IDsX(ctx)
	n.memories = len(memIDs)
	n.embeddings = c.Embedding.Query().Where(func(s *entsql.Selector) { s.Where(entsql.In("embedding_memory", anys(memIDs)...)) }).CountX(ctx)
	attIDs := c.FileAttachment.Query().Where(func(s *entsql.Selector) { s.Where(entsql.EQ("user_file_attachments", userID)) }).IDsX(ctx)
	n.attachments = len(attIDs)
	n.chunks = c.FileChunk.Query().Where(func(s *entsql.Selector) { s.Where(entsql.In("file_chunk_file_attachment", anys(attIDs)...)) }).CountX(ctx)
	n.snapshots = c.CheckpointSnapshot.Query().Where(func(s *entsql.Selector) { s.Where(entsql.EQ("user_id", userID)) }).CountX(ctx)
	n.skillStates = c.ChatSkillState.Query().Where(func(s *entsql.Selector) { s.Where(entsql.In("chat_id", anys(chatIDs)...)) }).CountX(ctx)
	n.audit = c.AuditLog.Query().Where(func(s *entsql.Selector) { s.Where(entsql.EQ("subject_user_id", userID)) }).CountX(ctx)
	n.jobRuns = c.AgentJobRun.Query().Where(agentjobrun.UserID(userID)).CountX(ctx)
	return n
}

func anys(ids []uuid.UUID) []any {
	out := make([]any, len(ids))
	for i, id := range ids {
		out[i] = id
	}
	if len(out) == 0 {
		out = append(out, uuid.Nil)
	}
	return out
}

func TestRunnerPurgesADueAccountAndLeavesOthersAlone(t *testing.T) {
	resetHooksForTest()
	t.Cleanup(resetHooksForTest)
	ctx := context.Background()
	client, ds := newPurgeTestDB(t)

	t.Setenv("LOCAL_FILE_STORE_DIR", t.TempDir())
	files, err := storage.NewFileStore(ctx, "", "", zap.NewNop())
	require.NoError(t, err)

	gone := seedAccount(t, client, "leaving")
	kept := seedAccount(t, client, "staying")
	before := countRows(t, client, kept)

	goneKeys := []string{
		storage.FileKeyForImage(gone, uuid.New(), "a.png"),
		storage.UserExportPrefix(gone) + "account-export.zip",
	}
	keptKey := storage.FileKeyForImage(kept, uuid.New(), "b.png")
	for _, k := range append(goneKeys, keptKey) {
		require.NoError(t, files.UploadFile(ctx, k, []byte("x"), "application/octet-stream"))
	}

	var purgeEvents []Event
	RegisterHook(Hook{
		Name: "billing",
		OnSchedule: func(_ context.Context, ev Event) (map[string]string, error) {
			return map[string]string{"stripe_customer_id": "cus_123"}, nil
		},
		OnPurge: func(_ context.Context, ev Event) (map[string]string, error) {
			purgeEvents = append(purgeEvents, ev)
			return nil, nil
		},
	})

	// Request, confirm, and let the grace period run out.
	svc := NewService(ds, nil, zap.NewNop(), time.Hour)
	svc.newCode = func() (string, error) { return "123456", nil }
	_, err = svc.SendCode(ctx, gone)
	require.NoError(t, err)
	st, err := svc.Confirm(ctx, gone, "123456")
	require.NoError(t, err)
	require.Equal(t, models.AccountDeletionScheduled, st.Status)

	purger := NewPurger(ds, files, zap.NewNop())
	purger.batchSize = 2 // several batches per table
	runner := NewRunner(ds, purger, zap.NewNop(), time.Minute)

	require.Equal(t, 0, runner.RunOnce(ctx), "nothing is due during the grace period")
	runner.now = func() time.Time { return time.Now().Add(2 * time.Hour) }
	require.Equal(t, 1, runner.RunOnce(ctx))

	require.Equal(t, rowCounts{}, countRows(t, client, gone), "every row of the purged account is gone")
	require.Equal(t, before, countRows(t, client, kept), "the other account is untouched")
	for _, k := range goneKeys {
		b, err := files.DownloadFile(ctx, k)
		require.NoError(t, err)
		require.Nil(t, b, k)
	}
	b, err := files.DownloadFile(ctx, keptKey)
	require.NoError(t, err)
	require.NotNil(t, b)

	tomb, err := ds.GetAccountDeletion(ctx, gone)
	require.NoError(t, err)
	require.Equal(t, models.AccountDeletionPurged, tomb.Status)
	require.NotNil(t, tomb.PurgedAt)
	require.Equal(t, "cus_123", tomb.Refs["stripe_customer_id"])
	require.NotEmpty(t, tomb.Refs[purgeHookDoneRef("billing")])
	require.Equal(t, EmailHash(nil, "leaving@example.com"), tomb.EmailHash)
	require.Empty(t, tomb.CodeHash)

	require.Len(t, purgeEvents, 1)
	require.Equal(t, "leaving@example.com", purgeEvents[0].Email, "purge hooks run while the account still exists")
	require.Equal(t, "cus_123", purgeEvents[0].Refs["stripe_customer_id"])

	require.Equal(t, 0, runner.RunOnce(ctx), "a purged account is not purged again")
}

func TestRestoreUnlocksAndCancels(t *testing.T) {
	resetHooksForTest()
	t.Cleanup(resetHooksForTest)
	ctx := context.Background()
	client, ds := newPurgeTestDB(t)
	id := seedAccount(t, client, "undecided")

	var restored []Event
	RegisterHook(Hook{
		Name: "billing",
		OnSchedule: func(context.Context, Event) (map[string]string, error) {
			return map[string]string{"renewal_stopped": "true"}, nil
		},
		OnRestore: func(_ context.Context, ev Event) error { restored = append(restored, ev); return nil },
	})

	svc := NewService(ds, nil, zap.NewNop(), time.Hour)
	svc.newCode = func() (string, error) { return "654321", nil }
	_, err := svc.SendCode(ctx, id)
	require.NoError(t, err)
	_, err = svc.Confirm(ctx, id, "654321")
	require.NoError(t, err)
	require.ErrorIs(t, ds.RefuseIfAccountPendingDeletion(ctx, id), datastore.ErrAccountPendingDeletion)

	require.NoError(t, svc.Restore(ctx, id))
	require.NoError(t, ds.RefuseIfAccountPendingDeletion(ctx, id))
	_, err = ds.GetAccountDeletion(ctx, id)
	require.ErrorIs(t, err, datastore.ErrAccountDeletionNotFound, "restore clears the request entirely")
	require.Len(t, restored, 1)
	require.Equal(t, "true", restored[0].Refs["renewal_stopped"])
	require.ErrorIs(t, svc.Restore(ctx, id), ErrNothingToRestore)
}

// Two instances racing for the same due row: exactly one claims it.
func TestClaimIsExclusive(t *testing.T) {
	ctx := context.Background()
	client, ds := newPurgeTestDB(t)
	id := seedAccount(t, client, "contended")
	svc := NewService(ds, nil, zap.NewNop(), time.Minute)
	svc.newCode = func() (string, error) { return "111111", nil }
	_, err := svc.SendCode(ctx, id)
	require.NoError(t, err)
	_, err = svc.Confirm(ctx, id, "111111")
	require.NoError(t, err)

	later := time.Now().Add(time.Hour)
	first, err := ds.ClaimDueAccountDeletion(ctx, later, "pod-a", later.Add(claimLease))
	require.NoError(t, err)
	require.Equal(t, id, first.UserID)
	_, err = ds.ClaimDueAccountDeletion(ctx, later, "pod-b", later.Add(claimLease))
	require.ErrorIs(t, err, datastore.ErrAccountDeletionNotFound)

	// Restore is refused once the purge is due or claimed.
	_, err = ds.RestoreAccountDeletion(ctx, id, later)
	require.ErrorIs(t, err, datastore.ErrAccountDeletionClaimLost)

	// A lapsed claim can be taken over.
	_, err = ds.ClaimDueAccountDeletion(ctx, later.Add(2*claimLease), "pod-b", later.Add(3*claimLease))
	require.NoError(t, err)
	require.ErrorIs(t, ds.ExtendAccountDeletionClaim(ctx, first.ID, "pod-a", later.Add(4*claimLease)), datastore.ErrAccountDeletionClaimLost)
	require.ErrorIs(t, ds.FailAccountDeletionPurge(ctx, first.ID, "pod-a", "boom", later.Add(4*claimLease)), datastore.ErrAccountDeletionClaimLost,
		"a lost claim records nothing and says so")
	// The stored reason is cut to length without leaving half a character, which Postgres refuses.
	require.NoError(t, ds.FailAccountDeletionPurge(ctx, first.ID, "pod-b", "b"+strings.Repeat("é", 600), later.Add(4*claimLease)))
	require.Equal(t, "b"+strings.Repeat("é", 499), client.AccountDeletion.GetX(ctx, first.ID).LastError)
}

// Postgres refuses text that is not valid UTF-8, and SQLite does not, so this checks what is stored:
// a long reason must not end in half a character.
func TestFailPurge_StoresALongReasonAsValidText(t *testing.T) {
	ctx := context.Background()
	client, ds := newPurgeTestDB(t)
	id := seedAccount(t, client, "long-reason")
	svc := NewService(ds, nil, zap.NewNop(), time.Minute)
	svc.newCode = func() (string, error) { return "111111", nil }
	_, err := svc.SendCode(ctx, id)
	require.NoError(t, err)
	_, err = svc.Confirm(ctx, id, "111111")
	require.NoError(t, err)
	later := time.Now().Add(time.Hour)
	claimed, err := ds.ClaimDueAccountDeletion(ctx, later, "pod-a", later.Add(claimLease))
	require.NoError(t, err)

	reason := strings.Repeat("a", 999) + "é and more"
	require.NoError(t, ds.FailAccountDeletionPurge(ctx, claimed.ID, "pod-a", reason, later.Add(claimLease)))

	stored, err := client.AccountDeletion.Get(ctx, claimed.ID)
	require.NoError(t, err)
	require.Equal(t, strings.Repeat("a", 999), stored.LastError)
}

func TestPurgeRenewsTheClaimBeforeEachHook(t *testing.T) {
	resetHooksForTest()
	t.Cleanup(resetHooksForTest)
	ctx := context.Background()
	client, ds := newPurgeTestDB(t)
	id := seedAccount(t, client, "hooked")

	var calls []string
	for _, name := range []string{"billing", "identity"} {
		RegisterHook(Hook{Name: name, OnPurge: func(context.Context, Event) (map[string]string, error) {
			calls = append(calls, name)
			return nil, nil
		}})
	}
	keepAlive := func(context.Context) error {
		calls = append(calls, "keepAlive")
		return nil
	}
	_, err := NewPurger(ds, nil, zap.NewNop()).Purge(ctx, id, nil, keepAlive)
	require.NoError(t, err)
	require.Equal(t, []string{"keepAlive", "billing", "keepAlive", "identity"}, calls[:4], "the claim is renewed before every hook")

	// A claim lost before a hook stops the purge before that hook runs.
	calls = nil
	other := seedAccount(t, client, "lost")
	_, err = NewPurger(ds, nil, zap.NewNop()).Purge(ctx, other, nil, func(context.Context) error {
		return datastore.ErrAccountDeletionClaimLost
	})
	require.ErrorIs(t, err, datastore.ErrAccountDeletionClaimLost)
	require.Empty(t, calls)
}
