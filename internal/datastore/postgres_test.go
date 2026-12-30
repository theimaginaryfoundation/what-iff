package datastore

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/google/uuid"
	_ "github.com/lib/pq"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/ent"
	entchat "github.com/theimaginaryfoundation/what-iff/ent/chat"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// The other suites run on SQLite, which has no jsonb functions, vector distance, row locks or
// advisory locks. The tests here cover only behavior that depends on those. `make test-postgres`
// starts a database and runs them; without TEST_POSTGRES_DSN they are skipped.

// newPostgresTestDatastore returns a Datastore on a Postgres schema of the test's own, holding the
// generated tables and dropped when the test ends. TEST_POSTGRES_DSN is a postgres:// URL of a
// database where the vector extension can be created.
func newPostgresTestDatastore(t *testing.T) *Datastore {
	t.Helper()
	dsn := os.Getenv("TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_DSN is not set (make test-postgres sets it)")
	}
	ctx := context.Background()

	admin, err := sql.Open(dialect.Postgres, dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = admin.Close() })
	_, err = admin.ExecContext(ctx, `CREATE EXTENSION IF NOT EXISTS vector`)
	require.NoError(t, err)
	schema := "test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = admin.ExecContext(ctx, `CREATE SCHEMA `+schema)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := admin.ExecContext(ctx, `DROP SCHEMA `+schema+` CASCADE`)
		require.NoError(t, err)
	})

	u, err := url.Parse(dsn)
	require.NoError(t, err)
	q := u.Query()
	q.Set("search_path", schema+",public") // public holds the vector type
	u.RawQuery = q.Encode()
	db, err := sql.Open(dialect.Postgres, u.String())
	require.NoError(t, err)
	db.SetMaxOpenConns(10)
	client := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	t.Cleanup(func() { _ = client.Close() })
	require.NoError(t, client.Schema.Create(ctx))

	ds, err := NewDatastore(client, db, zap.NewNop(), "12345678901234567890123456789012", nil)
	require.NoError(t, err)
	return ds
}

// runTogether calls fn n times at once and returns after the last call has.
func runTogether(n int, fn func(i int)) {
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			fn(i)
		}()
	}
	close(start)
	wg.Wait()
}

// unitVector points along one axis, at the width the embeddings column requires. Two of them on
// different axes are √2 apart, beyond MemoryRelevanceThreshold.
func unitVector(axis int) []float32 {
	v := make([]float32, 1536)
	v[axis] = 1
	return v
}

func TestPostgres_ListChatsMatchesTags(t *testing.T) {
	ds := newPostgresTestDatastore(t)
	ctx := context.Background()
	owner, other := uuid.New(), uuid.New()
	createTestUser(t, ds, owner)
	createTestUser(t, ds, other)

	// tags is written as raw JSON, because older rows hold values the API no longer writes.
	addChat := func(user uuid.UUID, name string, tags any) {
		t.Helper()
		id := uuid.New()
		require.NoError(t, ds.dbClient.Chat.Create().SetID(id).SetName(name).SetOwnerID(user).Exec(ctx))
		_, err := ds.sqlDB.ExecContext(ctx, `UPDATE chats SET tags = $1::jsonb WHERE id = $2`, tags, id)
		require.NoError(t, err)
	}
	addChat(owner, "italy", `["Travel","food"]`)
	addChat(owner, "packing", `["travelling"]`)
	addChat(owner, "travel notes", `[]`)
	addChat(owner, "column is null", nil)
	addChat(owner, "json null", `null`)
	addChat(owner, "scalar", `"travel"`)
	addChat(other, "someone else's", `["travel"]`)

	list := func(filters models.ChatFilters) []string {
		t.Helper()
		page, err := ds.ListChats(ctx, owner, 1, 50, filters)
		require.NoError(t, err)
		names := []string{}
		for _, r := range page.Results {
			names = append(names, r.(*models.Chat).Name)
		}
		require.Len(t, names, page.TotalCount)
		return names
	}
	tag, query, unknown, wildcards := " TRAVEL ", "Travel", "nowhere", "tr%_l"
	require.ElementsMatch(t, []string{"italy"}, list(models.ChatFilters{Tag: &tag}), "a whole tag, in any case")
	require.ElementsMatch(t, []string{"italy", "packing", "travel notes"}, list(models.ChatFilters{Query: &query}), "part of a tag or name")
	require.ElementsMatch(t, []string{"italy"}, list(models.ChatFilters{Tag: &tag, Query: &query}))
	require.Empty(t, list(models.ChatFilters{Tag: &unknown}))
	require.Empty(t, list(models.ChatFilters{Query: &wildcards}), "% and _ are plain characters")
}

func TestPostgres_RelatedMemoriesAreNearestFirstAndTheOwners(t *testing.T) {
	ds := newPostgresTestDatastore(t)
	ctx := context.Background()
	owner, other := uuid.New(), uuid.New()
	createTestUser(t, ds, owner)
	createTestUser(t, ds, other)
	chatID := uuid.New()
	createTestChat(t, ds, chatID, owner)

	add := func(user uuid.UUID, content string, vector []float32) {
		t.Helper()
		_, err := ds.CreateMemory(ctx, user, models.Memory{
			Content: content, Scope: "User", Confidence: 0.7, Status: models.MemoryStatusActive,
		}, vector, uuid.Nil)
		require.NoError(t, err)
	}
	near := unitVector(0)
	near[1] = 0.5
	// Added out of order, so insertion order cannot pass for distance order.
	add(owner, "unrelated", unitVector(2))
	add(owner, "near", near)
	add(owner, "exact", unitVector(0))
	add(other, "someone else's", unitVector(0))

	got, err := ds.GetRelatedMemories(ctx, owner, chatID, unitVector(0), uuid.Nil, false, models.RelatedMemoryFilter{})
	require.NoError(t, err)
	contents := []string{}
	for _, m := range got {
		contents = append(contents, m.Content)
	}
	require.Equal(t, []string{"exact", "near"}, contents)
}

func TestPostgres_ParallelAgentJobRunsCannotShareTheLastSlot(t *testing.T) {
	ds := newPostgresTestDatastore(t)
	ctx := context.Background()
	userID := uuid.New()
	createTestUser(t, ds, userID)

	const callers, limit = 8, 3
	ids, errs := make([]uuid.UUID, callers), make([]error, callers)
	runTogether(callers, func(i int) {
		ids[i], _, errs[i] = ds.ReserveAgentJobRun(ctx, models.AgentJobRunStart{
			UserID: userID, Source: models.AgentJobRunScheduled, StartedAt: time.Now(),
		}, limit, 30*time.Minute)
	})

	reserved := 0
	for i := range callers {
		require.NoError(t, errs[i])
		if ids[i] != uuid.Nil {
			reserved++
		}
	}
	require.Equal(t, limit, reserved)
	require.Equal(t, limit, ds.dbClient.AgentJobRun.Query().CountX(ctx))
}

func TestPostgres_ParallelMemoryFoldsAllCount(t *testing.T) {
	ds := newPostgresTestDatastore(t)
	ctx := context.Background()
	userID, chatID := uuid.New(), uuid.New()
	createTestUser(t, ds, userID)
	createTestChat(t, ds, chatID, userID)
	survivor, err := ds.CreateMemory(ctx, userID, models.Memory{
		Content: "Likes tea", Scope: "User", Confidence: 0.7, Status: models.MemoryStatusActive,
	}, unitVector(0), uuid.Nil)
	require.NoError(t, err)

	// Each fold reads the survivor's count and writes it back one higher, so without the row lock
	// folds that overlap overwrite each other's.
	const folds = 8
	errs := make([]error, folds)
	runTogether(folds, func(i int) {
		_, errs[i] = ds.PersistMemoryMergeGroup(ctx, userID, chatID, models.MemoryMergeGroupProposal{
			CanonicalContent: "Likes tea", Scope: "User", Confidence: models.MemoryConfidenceMedium,
		}, 2, &survivor.ID, nil, nil, uuid.Nil, nil, nil)
	})
	for _, err := range errs {
		require.NoError(t, err)
	}
	row, err := ds.dbClient.Memory.Get(ctx, survivor.ID)
	require.NoError(t, err)
	require.NotNil(t, row.ChainMetadata)
	require.Equal(t, 1+folds, row.ChainMetadata.DuplicateCount)
}

func TestPostgres_ParallelAppendsToAMessageAllStay(t *testing.T) {
	ds := newPostgresTestDatastore(t)
	ctx := context.Background()
	userID := createJobTestUser(t, ds)
	chat, err := ds.dbClient.Chat.Create().SetName("appends").SetOwnerID(userID).Save(ctx)
	require.NoError(t, err)
	msg, err := ds.CreateChatMessage(ctx, userID, models.ChatMessage{ChatID: chat.ID, Message: "Here.", Origin: models.MessageOriginAssistant})
	require.NoError(t, err)

	const n = 8
	errs := make([]error, n)
	runTogether(n, func(i int) { errs[i] = ds.AppendToChatMessage(ctx, userID, msg.ID, fmt.Sprintf("note %d", i)) })
	for _, err := range errs {
		require.NoError(t, err)
	}
	saved, err := ds.GetChatMessage(ctx, userID, msg.ID)
	require.NoError(t, err)
	require.Len(t, strings.Split(saved.Message, "\n\n"), n+1, saved.Message)
}

func TestPostgres_ParallelAcceptsKeepOnePersonality(t *testing.T) {
	ds := newPostgresTestDatastore(t)
	ctx := context.Background()
	userID := createJobTestUser(t, ds)
	flow, err := ds.GetOrCreateActiveFlow(ctx, userID)
	require.NoError(t, err)

	const n = 4
	ids, errs := make([]uuid.UUID, n), make([]error, n)
	for i := range ids {
		p, err := ds.CreatePersonality(ctx, userID, models.Personality{Name: "Bo", SystemPrompt: "hi"})
		require.NoError(t, err)
		ids[i] = p.ID
	}
	runTogether(n, func(i int) { _, errs[i] = ds.AcceptFlow(ctx, userID, flow.ID, ids[i]) })
	accepted, err := ds.GetFlow(ctx, userID, flow.ID)
	require.NoError(t, err)
	for i, err := range errs {
		if ids[i] == *accepted.PersonalityID {
			require.NoError(t, err)
		} else {
			require.ErrorIs(t, err, ErrFlowAlreadyAccepted)
		}
	}
}

// Threads of a shared sandbox write one scratchpad (ADR 0x069), so the lock is on the sandbox's
// row, not on each thread's: with that, notes added at the same time overwrite each other.
func TestPostgres_ParallelNotesInASharedSandboxAllStay(t *testing.T) {
	ds := newPostgresTestDatastore(t)
	ctx := context.Background()
	userID := createJobTestUser(t, ds)
	personality := ds.dbClient.Personality.Create().SetName("Wren").SetSystemPrompt("p").SetUserID(userID).SaveX(ctx)
	group, err := ds.CreateChatGroup(ctx, userID, models.ChatGroup{Name: "Table", ContextScope: models.ContextScopeSandbox})
	require.NoError(t, err)

	const n = 8
	chats := make([]uuid.UUID, n)
	for i := range chats {
		chats[i] = ds.dbClient.Chat.Create().SetName("thread").SetOwnerID(userID).SetGroupID(group.ID).
			SetContextScope(entchat.ContextScopeSandbox).SetPersonalityID(personality.ID).SaveX(ctx).ID
	}
	errs := make([]error, n)
	add := func(i int, note string) {
		_, errs[i] = ds.AppendSandboxScratchpad(ctx, userID, chats[i], personality.ID, note, 10_000)
	}
	runTogether(n, func(i int) { add(i, fmt.Sprintf("first %d.", i)) })
	for _, err := range errs {
		require.NoError(t, err)
	}
	shared, err := ds.GetSandboxScratchpad(ctx, userID, chats[0], personality.ID)
	require.NoError(t, err)
	for i := range n {
		require.Contains(t, shared, fmt.Sprintf("first %d.", i))
	}

	ds.dbClient.Chat.UpdateOneID(chats[0]).SetArchived(true).ExecX(ctx)
	groups, err := ds.ListChatGroups(ctx, userID)
	require.NoError(t, err)
	require.Len(t, groups, 1)
	require.Equal(t, models.ChatGroupCounts{ThreadCount: n - 1, ArchivedCount: 1}, groups[0].ChatGroupCounts)

	// Deleting the sandbox gives each thread the notes to keep. One written meanwhile goes to the
	// shared notes before they are copied, or to the thread's own after: never to neither.
	var deleteErr error
	runTogether(n+1, func(i int) {
		if i == n {
			deleteErr = ds.DeleteChatGroup(ctx, userID, group.ID)
			return
		}
		add(i, fmt.Sprintf("second %d.", i))
	})
	require.NoError(t, deleteErr)
	for i, err := range errs {
		require.NoError(t, err)
		own, err := ds.GetSandboxScratchpad(ctx, userID, chats[i], personality.ID)
		require.NoError(t, err)
		require.Contains(t, own, shared)
		require.Contains(t, own, fmt.Sprintf("second %d.", i))
	}
}

// A thread asked for in a shared sandbox while that is being deleted is refused or sandboxed, never
// an ordinary thread that reads the whole account.
func TestPostgres_AThreadCreatedWhileItsSharedSandboxGoesIsNeverOpen(t *testing.T) {
	ds := newPostgresTestDatastore(t)
	ctx := context.Background()
	userID := createJobTestUser(t, ds)
	model := ds.dbClient.Model.Create().SetName("m").SetDisplayName("M").SetDescription("").SaveX(ctx)
	ds.dbClient.UserPreference.Create().SetUserID(userID).SetModel(model).SaveX(ctx)

	for range 5 {
		group, err := ds.CreateChatGroup(ctx, userID, models.ChatGroup{Name: "Table", ContextScope: models.ContextScopeSandbox})
		require.NoError(t, err)
		const n = 4
		var deleteErr error
		errs := make([]error, n)
		runTogether(n+1, func(i int) {
			if i == n {
				deleteErr = ds.DeleteChatGroup(ctx, userID, group.ID)
				return
			}
			_, errs[i] = ds.CreateChat(ctx, userID, models.Chat{Name: "thread", GroupID: &group.ID})
		})
		require.NoError(t, deleteErr)
		for _, err := range errs {
			if err != nil {
				require.ErrorIs(t, err, ErrChatGroupNotFound)
			}
		}
	}
	require.Zero(t, ds.dbClient.Chat.Query().Where(entchat.Or(entchat.ContextScopeNEQ(entchat.ContextScopeSandbox), entchat.GroupIDNotNil())).CountX(ctx))
}
