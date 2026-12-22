package datastore

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/ent"
	entchat "github.com/theimaginaryfoundation/what-iff/ent/chat"
	entembedding "github.com/theimaginaryfoundation/what-iff/ent/embedding"
	entmemory "github.com/theimaginaryfoundation/what-iff/ent/memory"
	"github.com/theimaginaryfoundation/what-iff/ent/schema"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// addForkMemory saves a memory for the fixture's user at createdAt; chatID uuid.Nil leaves it
// without a thread.
func addForkMemory(t *testing.T, ds *Datastore, f forkFixture, chatID uuid.UUID, content string, scope entmemory.Scope, createdAt time.Time, opts ...func(*ent.MemoryCreate)) uuid.UUID {
	t.Helper()
	c := ds.dbClient.Memory.Create().
		SetOwnerID(f.userID).
		SetContent(content).
		SetScope(scope).
		SetCreatedAt(createdAt).
		SetUpdatedAt(createdAt)
	if chatID != uuid.Nil {
		c.SetChatID(chatID)
	}
	for _, o := range opts {
		o(c)
	}
	m, err := c.Save(context.Background())
	require.NoError(t, err)
	return m.ID
}

// addForkExtraction records a checkpoint at boundaryIdx that created the given memories.
func addForkExtraction(t *testing.T, ds *Datastore, f forkFixture, boundaryIdx int, at time.Time, memoryIDs ...uuid.UUID) {
	t.Helper()
	created := make([]schema.CompactionLoadedMemory, 0, len(memoryIDs))
	for _, id := range memoryIDs {
		created = append(created, schema.CompactionLoadedMemory{MemoryID: &id, Content: "x", Scope: "Chat"})
	}
	_, err := ds.dbClient.CompactionEvent.Create().
		SetUserID(f.userID).
		SetChatID(f.chatID).
		SetAssistantMessageID(f.messageIDs[boundaryIdx]).
		SetCreatedMemories(created).
		SetCreatedAt(at).
		SetUpdatedAt(at).
		Save(context.Background())
	require.NoError(t, err)
}

func branchMemoryContents(t *testing.T, ds *Datastore, branchID uuid.UUID) []string {
	t.Helper()
	rows, err := ds.dbClient.Memory.Query().
		Where(entmemory.HasChatWith(entchat.ID(branchID))).
		Order(ent.Asc(entmemory.FieldCreatedAt)).
		All(context.Background())
	require.NoError(t, err)
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.Content)
	}
	return out
}

func TestForkChat_CopiesThreadMemoriesUpToBranchPoint(t *testing.T) {
	ds, cleanup := newChatForkTestDatastore(t)
	defer cleanup()
	ctx := context.Background()
	f := seedForkThread(t, ds, 4) // u0 a0 u1 a1 u2 a2 u3 a3, one minute apart

	// Saved by an agent during turn 1 (before a1 was sent) and during turn 2.
	addForkMemory(t, ds, f, f.chatID, "turn-1 memory", entmemory.ScopeChat, f.sentAt(2).Add(30*time.Second))
	addForkMemory(t, ds, f, f.chatID, "turn-2 memory", entmemory.ScopeChat, f.sentAt(4).Add(30*time.Second))
	// Not thread memories, or not live: never copied.
	addForkMemory(t, ds, f, uuid.Nil, "user memory", entmemory.ScopeUser, f.sentAt(0))
	addForkMemory(t, ds, f, f.chatID, "summary", entmemory.ScopeSummary, f.sentAt(0))
	addForkMemory(t, ds, f, f.chatID, "archived", entmemory.ScopeChat, f.sentAt(0), func(c *ent.MemoryCreate) {
		c.SetStatus(entmemory.StatusInactive)
	})

	res, err := ds.ForkChat(ctx, f.userID, models.ForkChatParams{ParentChatID: f.chatID, MessageID: f.messageIDs[3], IncludeMessage: true})
	require.NoError(t, err)
	require.Equal(t, 1, res.CopiedMemories)
	require.Equal(t, []string{"turn-1 memory"}, branchMemoryContents(t, ds, res.Chat.ID))

	// The parent keeps its own rows.
	parentCount, err := ds.dbClient.Memory.Query().Where(entmemory.HasChatWith(entchat.ID(f.chatID))).Count(ctx)
	require.NoError(t, err)
	require.Equal(t, 4, parentCount)
}

func TestForkChat_ThreadMemoryCutBeforeUserTurn(t *testing.T) {
	ds, cleanup := newChatForkTestDatastore(t)
	defer cleanup()
	f := seedForkThread(t, ds, 3)

	addForkMemory(t, ds, f, f.chatID, "turn-1 memory", entmemory.ScopeChat, f.sentAt(2).Add(30*time.Second))
	addForkMemory(t, ds, f, f.chatID, "turn-2 memory", entmemory.ScopeChat, f.sentAt(4).Add(30*time.Second))

	// Re-asking u2: the branch ends at a1, so what turn 2 saved stays with the parent.
	res, err := ds.ForkChat(context.Background(), f.userID, models.ForkChatParams{ParentChatID: f.chatID, MessageID: f.messageIDs[4], IncludeMessage: false})
	require.NoError(t, err)
	require.Equal(t, []string{"turn-1 memory"}, branchMemoryContents(t, ds, res.Chat.ID))
}

func TestForkChat_CheckpointMemoriesFollowTheirBoundary(t *testing.T) {
	ds, cleanup := newChatForkTestDatastore(t)
	defer cleanup()
	f := seedForkThread(t, ds, 4)

	// A checkpoint at a1 ran late (after a2 was sent); its memory still covers only turns up to a1.
	early := addForkMemory(t, ds, f, f.chatID, "from checkpoint at a1", entmemory.ScopeChat, f.sentAt(6))
	addForkExtraction(t, ds, f, 3, f.sentAt(6), early)
	// A checkpoint at a3 whose memory is stamped (oddly) early: the boundary decides, not the stamp.
	late := addForkMemory(t, ds, f, f.chatID, "from checkpoint at a3", entmemory.ScopeChat, f.sentAt(1))
	addForkExtraction(t, ds, f, 7, f.sentAt(7).Add(time.Minute), late)

	res, err := ds.ForkChat(context.Background(), f.userID, models.ForkChatParams{ParentChatID: f.chatID, MessageID: f.messageIDs[5], IncludeMessage: true})
	require.NoError(t, err)
	require.Equal(t, 1, res.CopiedMemories)
	require.Equal(t, []string{"from checkpoint at a1"}, branchMemoryContents(t, ds, res.Chat.ID))
}

func TestForkChat_ThreadMemoryCopiesGetEmbeddingsAndOwnLinkGroup(t *testing.T) {
	ds, cleanup := newChatForkTestDatastore(t)
	defer cleanup()
	ctx := context.Background()
	f := seedForkThread(t, ds, 2)

	group := uuid.New()
	inGroup := func(c *ent.MemoryCreate) { c.SetLinkGroupID(group).SetStarred(true).SetConfidence(0.9) }
	a := addForkMemory(t, ds, f, f.chatID, "linked a", entmemory.ScopeChat, f.sentAt(0).Add(10*time.Second), inGroup)
	b := addForkMemory(t, ds, f, f.chatID, "linked b", entmemory.ScopeChat, f.sentAt(0).Add(20*time.Second), inGroup)
	seedEmbedding(t, ds, a, []float32{1, 2, 3})
	seedEmbedding(t, ds, b, []float32{4, 5, 6})

	res, err := ds.ForkChat(ctx, f.userID, models.ForkChatParams{ParentChatID: f.chatID, MessageID: f.messageIDs[3], IncludeMessage: true})
	require.NoError(t, err)
	require.Equal(t, 2, res.CopiedMemories)

	copies, err := ds.dbClient.Memory.Query().
		Where(entmemory.HasChatWith(entchat.ID(res.Chat.ID))).
		Order(ent.Asc(entmemory.FieldCreatedAt)).
		All(ctx)
	require.NoError(t, err)
	require.Len(t, copies, 2)
	require.NotNil(t, copies[0].LinkGroupID)
	require.NotEqual(t, group, *copies[0].LinkGroupID, "copies must not join the parent's link group")
	require.Equal(t, *copies[0].LinkGroupID, *copies[1].LinkGroupID, "copies stay linked to each other")
	require.True(t, copies[0].Starred)
	require.InDelta(t, 0.9, copies[0].Confidence, 1e-9)
	require.True(t, copies[0].CreatedAt.Equal(f.sentAt(0).Add(10*time.Second)))
	require.NotContains(t, []uuid.UUID{a, b}, copies[0].ID)

	require.Equal(t, [][]float32{{1, 2, 3}}, embeddingRowsFor(t, ds, copies[0].ID))
	require.Equal(t, [][]float32{{4, 5, 6}}, embeddingRowsFor(t, ds, copies[1].ID))
	// The parent's embeddings are untouched.
	require.Equal(t, [][]float32{{1, 2, 3}}, embeddingRowsFor(t, ds, a))
	total, err := ds.dbClient.Embedding.Query().Where(entembedding.HasMemoryWith(entmemory.IDIn(a, b))).Count(ctx)
	require.NoError(t, err)
	require.Equal(t, 2, total)
}
