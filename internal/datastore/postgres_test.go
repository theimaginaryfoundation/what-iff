package datastore

import (
	"context"
	"database/sql"
	"encoding/json"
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
		_, errs[i] = ds.PersistMemoryMergeGroup(ctx, userID, MemoryMergeInput{
			ChatID: chatID,
			Group: models.MemoryMergeGroupProposal{
				CanonicalContent: "Likes tea", Scope: "User", Confidence: models.MemoryConfidenceMedium,
			},
			DuplicatesFolded: 2,
			SurvivorMemoryID: &survivor.ID,
		})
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

// A view's call of its own tool and its model context are saved by separate requests into the same
// column, so they can arrive together; neither may write back an App read before the other was
// saved (issue #761).
func TestPostgres_AViewsCallAndModelContextBothStay(t *testing.T) {
	ds := newPostgresTestDatastore(t)
	ctx := context.Background()
	userID := createJobTestUser(t, ds)
	chat, err := ds.dbClient.Chat.Create().SetName("view").SetOwnerID(userID).Save(ctx)
	require.NoError(t, err)
	msg, err := ds.CreateChatMessage(ctx, userID, models.ChatMessage{ChatID: chat.ID, Message: "", Origin: models.MessageOriginAssistant})
	require.NoError(t, err)

	for round := range 10 {
		app := &models.ToolCallApp{ServerID: uuid.New(), ResourceURI: "ui://github/issue-write", ToolName: "issue_write", Result: json.RawMessage(`{"isError":true}`)}
		tc, err := ds.dbClient.ToolCall.Create().SetChatMessageID(msg.ID).SetToolName("mcp__gh__issue_write").SetApp(app).Save(ctx)
		require.NoError(t, err)

		// Several submits race too: one call stays, its input with its own result.
		const n = 8
		errs := make([]error, n)
		runTogether(n, func(i int) {
			if i%2 == 0 {
				errs[i] = ds.SetToolCallAppCall(ctx, userID, chat.ID, tc.ID, json.RawMessage(fmt.Sprintf(`{"call":%d}`, i)), json.RawMessage(fmt.Sprintf(`{"content":[],"structuredContent":{"call":%d}}`, i)))
			} else {
				errs[i] = ds.SetToolCallAppModelContext(ctx, userID, chat.ID, tc.ID, json.RawMessage(fmt.Sprintf(`{"structuredContent":{"update":%d}}`, i)))
			}
		})
		for _, err := range errs {
			require.NoError(t, err)
		}
		saved, err := ds.GetChatToolCall(ctx, userID, chat.ID, tc.ID)
		require.NoError(t, err)
		require.NotEmpty(t, saved.App.Input, "round %d: a model context undid the call", round)
		var call struct {
			Call int `json:"call"`
		}
		require.NoError(t, json.Unmarshal(saved.App.Input, &call))
		require.JSONEq(t, fmt.Sprintf(`{"content":[],"structuredContent":{"call":%d}}`, call.Call), string(saved.App.Result), "round %d: the input and result are not one call's", round)
		require.NotEmpty(t, saved.App.ModelContext, "round %d: the call undid a model context", round)
	}
}

// The row lock of the update is what makes the others wait, then see a sign-in that was taken.
func TestPostgres_ConsumeMCPOAuthSession_RequestsAtTheSameTime(t *testing.T) {
	ds := newPostgresTestDatastore(t)
	userID, _, start := addMCPOAuthConnector(t, ds)
	start("state", time.Now().Add(time.Minute))
	errs := make([]error, 8)
	runTogether(len(errs), func(i int) {
		_, _, errs[i] = ds.ConsumeMCPOAuthSession(context.Background(), userID, "state")
	})
	taken := 0
	for _, err := range errs {
		if err == nil {
			taken++
			continue
		}
		require.ErrorIs(t, err, ErrMCPOAuthSessionConsumed)
	}
	require.Equal(t, 1, taken)
}
