package datastore

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/ent"
	entembedding "github.com/theimaginaryfoundation/what-iff/ent/embedding"
	entmemory "github.com/theimaginaryfoundation/what-iff/ent/memory"
	entmerge "github.com/theimaginaryfoundation/what-iff/ent/memorymergeevent"
	entschema "github.com/theimaginaryfoundation/what-iff/ent/schema"
	"github.com/theimaginaryfoundation/what-iff/internal/models"

	"github.com/pgvector/pgvector-go"
)

// Fold rewrite (#249) and exact fold undo (#250) for PersistMemoryMergeGroup / UndoMemoryMergeEvent.

type foldTestMemory struct {
	scope      entmemory.Scope // default User
	content    string
	confidence float64
	chain      *entschema.MemoryChainMetadata
	starred    bool
	embedding  []float32 // nil = no embedding row
}

// foldTestMemoryState is the comparable recall-relevant state of one memory row.
type foldTestMemoryState struct {
	Status     entmemory.Status
	Content    string
	Confidence float64
	Chain      string // JSON, so time values compare by their stored form
	Embedding  []float32
}

func insertFoldTestMemory(t *testing.T, ds *Datastore, userID uuid.UUID, m foldTestMemory) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC()
	scope := m.scope
	if scope == "" {
		scope = entmemory.ScopeUser
	}
	create := ds.dbClient.Memory.Create().
		SetContent(m.content).
		SetScope(scope).
		SetType(entmemory.TypeContext).
		SetStatus(entmemory.StatusActive).
		SetConfidence(m.confidence).
		SetStarred(m.starred).
		SetOwnerID(userID).
		SetCreatedAt(now).
		SetUpdatedAt(now)
	if m.chain != nil {
		create = create.SetChainMetadata(m.chain)
	}
	row, err := create.Save(ctx)
	require.NoError(t, err)
	if m.embedding != nil {
		_, err := ds.dbClient.Embedding.Create().
			SetEmbedding(pgvector.NewVector(m.embedding)).
			SetMemoryID(row.ID).
			Save(ctx)
		require.NoError(t, err)
	}
	return row.ID
}

func foldTestState(t *testing.T, ds *Datastore, id uuid.UUID) foldTestMemoryState {
	t.Helper()
	ctx := context.Background()
	row, err := ds.dbClient.Memory.Get(ctx, id)
	require.NoError(t, err)
	chain, err := json.Marshal(row.ChainMetadata)
	require.NoError(t, err)
	state := foldTestMemoryState{
		Status:     row.Status,
		Content:    row.Content,
		Confidence: row.Confidence,
		Chain:      string(chain),
	}
	embeddings, err := ds.dbClient.Embedding.Query().
		Where(entembedding.HasMemoryWith(entmemory.ID(id))).
		All(ctx)
	require.NoError(t, err)
	require.LessOrEqual(t, len(embeddings), 1, "a memory has at most one embedding row")
	if len(embeddings) == 1 {
		state.Embedding = embeddings[0].Embedding.Slice()
	}
	return state
}

// foldTestStateIgnoringEmbeddings is foldTestState for a memory that may have several embedding rows.
func foldTestStateIgnoringEmbeddings(t *testing.T, ds *Datastore, id uuid.UUID) foldTestMemoryState {
	t.Helper()
	row, err := ds.dbClient.Memory.Get(context.Background(), id)
	require.NoError(t, err)
	return foldTestMemoryState{Status: row.Status, Content: row.Content, Confidence: row.Confidence}
}

func foldTestEvent(t *testing.T, ds *Datastore, userID, survivorID uuid.UUID) *ent.MemoryMergeEvent {
	t.Helper()
	row, err := ds.dbClient.MemoryMergeEvent.Query().
		Where(entmerge.UserIDEQ(userID), entmerge.SurvivorMemoryIDEQ(survivorID)).
		Only(context.Background())
	require.NoError(t, err)
	return row
}

func foldTestVector(seed float32) []float32 {
	vec := make([]float32, 8)
	vec[0] = seed
	vec[1] = seed / 2
	return vec
}

func newFoldTestDatastore(t *testing.T) (*Datastore, uuid.UUID, uuid.UUID) {
	t.Helper()
	ds, cleanup := newMemoryMergeTestDatastore(t)
	t.Cleanup(cleanup)
	userID := uuid.New()
	chatID := uuid.New()
	require.NoError(t, insertMemoryMergeTestUser(t, ds, userID))
	require.NoError(t, insertMemoryMergeTestChat(t, ds, userID, chatID))
	return ds, userID, chatID
}

func foldTestGroup(canonical string) models.MemoryMergeGroupProposal {
	return models.MemoryMergeGroupProposal{
		CanonicalContent: canonical,
		Scope:            "User",
		Confidence:       models.MemoryConfidenceHigh,
	}
}

// canonical == survivor (after normalization): the fold keeps the survivor's wording and embedding,
// even when the caller supplied an embedding.
func TestPersistMemoryMergeGroup_FoldSameCanonicalKeepsSurvivor(t *testing.T) {
	ds, userID, chatID := newFoldTestDatastore(t)
	ctx := context.Background()

	survivorID := insertFoldTestMemory(t, ds, userID, foldTestMemory{content: "Prefers dark mode", confidence: 0.6, embedding: foldTestVector(1)})
	absorbedID := insertFoldTestMemory(t, ds, userID, foldTestMemory{content: "prefers DARK mode", confidence: 0.6, embedding: foldTestVector(2)})

	_, err := ds.PersistMemoryMergeGroup(ctx, userID, MemoryMergeInput{
		ChatID:           chatID,
		Group:            foldTestGroup("  prefers   dark MODE "),
		DuplicatesFolded: 2,
		SurvivorMemoryID: &survivorID,
		AbsorbMemoryIDs:  []uuid.UUID{absorbedID},
		Embedding:        foldTestVector(9),
	})
	require.NoError(t, err)

	got := foldTestState(t, ds, survivorID)
	require.Equal(t, "Prefers dark mode", got.Content)
	require.Equal(t, foldTestVector(1), got.Embedding, "no rewrite, so no re-embed")

	event := foldTestEvent(t, ds, userID, survivorID)
	require.Equal(t, "Prefers dark mode", event.Content)
	require.False(t, event.Snapshot.ContentRewritten)
	require.Empty(t, event.Snapshot.PriorContent)
	require.Equal(t, "prefers   dark MODE", event.Snapshot.CanonicalContent)
}

// canonical != survivor: the fold adopts the canonical phrasing, re-embeds the survivor, records
// the canonical content on the event, and undo restores the prior content and embedding.
func TestPersistMemoryMergeGroup_FoldRewritesSurvivorAndUndoRestores(t *testing.T) {
	cases := []struct {
		name              string
		survivorEmbedding []float32
	}{
		{name: "survivor had an embedding", survivorEmbedding: foldTestVector(1)},
		{name: "survivor had no embedding", survivorEmbedding: nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ds, userID, chatID := newFoldTestDatastore(t)
			ctx := context.Background()

			survivorID := insertFoldTestMemory(t, ds, userID, foldTestMemory{content: "Likes tea", confidence: 0.6, embedding: tc.survivorEmbedding})
			absorbedID := insertFoldTestMemory(t, ds, userID, foldTestMemory{content: "Drinks oolong most mornings", confidence: 0.6, embedding: foldTestVector(2)})
			before := foldTestState(t, ds, survivorID)

			canonical := "Likes tea, especially oolong in the morning"
			mem, err := ds.PersistMemoryMergeGroup(ctx, userID, MemoryMergeInput{
				ChatID:           chatID,
				Group:            foldTestGroup(canonical),
				DuplicatesFolded: 2,
				SurvivorMemoryID: &survivorID,
				AbsorbMemoryIDs:  []uuid.UUID{absorbedID},
				Embedding:        foldTestVector(9),
			})
			require.NoError(t, err)
			require.Equal(t, canonical, mem.Content)

			got := foldTestState(t, ds, survivorID)
			require.Equal(t, canonical, got.Content)
			require.Equal(t, foldTestVector(9), got.Embedding, "survivor re-embedded with the canonical vector")
			if tc.survivorEmbedding == nil {
				// A newly created row is keyed by the memory ID so concurrent writers upsert one row.
				row, err := ds.dbClient.Embedding.Query().
					Where(entembedding.HasMemoryWith(entmemory.ID(survivorID))).
					Only(ctx)
				require.NoError(t, err)
				require.Equal(t, survivorID, row.ID)
			}

			event := foldTestEvent(t, ds, userID, survivorID)
			require.Equal(t, canonical, event.Content, "event records the canonical content")
			require.True(t, event.Snapshot.ContentRewritten)
			require.Equal(t, "Likes tea", event.Snapshot.PriorContent)
			require.Equal(t, tc.survivorEmbedding, event.Snapshot.PriorEmbedding)
			require.Equal(t, tc.survivorEmbedding == nil, event.Snapshot.PriorEmbeddingMissing)

			_, err = ds.UndoMemoryMergeEvent(ctx, userID, event.ID)
			require.NoError(t, err)
			require.Equal(t, before, foldTestState(t, ds, survivorID))
		})
	}
}

// Starred memories are never reworded by an automatic fold; the fold still consolidates.
func TestPersistMemoryMergeGroup_FoldDoesNotRewriteStarredSurvivor(t *testing.T) {
	ds, userID, chatID := newFoldTestDatastore(t)
	ctx := context.Background()

	survivorID := insertFoldTestMemory(t, ds, userID, foldTestMemory{content: "My cat is called Biscuit", confidence: 0.6, starred: true, embedding: foldTestVector(1)})
	absorbedID := insertFoldTestMemory(t, ds, userID, foldTestMemory{content: "Has a cat", confidence: 0.6, embedding: foldTestVector(2)})

	canonical := "The user has a cat named Biscuit"
	_, err := ds.PersistMemoryMergeGroup(ctx, userID, MemoryMergeInput{
		ChatID:           chatID,
		Group:            foldTestGroup(canonical),
		DuplicatesFolded: 2,
		SurvivorMemoryID: &survivorID,
		AbsorbMemoryIDs:  []uuid.UUID{absorbedID},
		Embedding:        foldTestVector(9),
	})
	require.NoError(t, err)

	got := foldTestState(t, ds, survivorID)
	require.Equal(t, "My cat is called Biscuit", got.Content)
	require.Equal(t, foldTestVector(1), got.Embedding)
	require.Equal(t, entmemory.StatusInactive, foldTestState(t, ds, absorbedID).Status, "the fold still retires the duplicate")

	event := foldTestEvent(t, ds, userID, survivorID)
	require.Equal(t, "My cat is called Biscuit", event.Content)
	require.False(t, event.Snapshot.ContentRewritten)
	require.Equal(t, canonical, event.Snapshot.CanonicalContent, "the declined proposal is kept for audit")
}

// A fold with two absorbed memories, then undo, leaves every row in its pre-fold state: status,
// content, confidence, chain metadata and embedding (recall visibility).
func TestUndoFoldLive_RestoresSurvivorAndAllAbsorbedMemories(t *testing.T) {
	ds, userID, chatID := newFoldTestDatastore(t)
	ctx := context.Background()

	verified := time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)
	survivorID := insertFoldTestMemory(t, ds, userID, foldTestMemory{
		content:    "Runs on weekends",
		confidence: 0.75,
		chain: &entschema.MemoryChainMetadata{
			DuplicateCount:          2,
			VerifiedTimestampsFirst: []time.Time{verified},
			VerifiedTimestampsLast:  []time.Time{verified},
		},
		embedding: foldTestVector(1),
	})
	absorbedA := insertFoldTestMemory(t, ds, userID, foldTestMemory{content: "Goes running on Saturdays", confidence: 0.6, embedding: foldTestVector(2)})
	absorbedB := insertFoldTestMemory(t, ds, userID, foldTestMemory{content: "Training for a 10k", confidence: 0.3, embedding: foldTestVector(3)})
	ids := []uuid.UUID{survivorID, absorbedA, absorbedB}

	before := map[uuid.UUID]foldTestMemoryState{}
	for _, id := range ids {
		before[id] = foldTestState(t, ds, id)
	}

	_, err := ds.PersistMemoryMergeGroup(ctx, userID, MemoryMergeInput{
		ChatID:           chatID,
		Group:            foldTestGroup("Runs on weekends (Saturdays) and is training for a 10k"),
		DuplicatesFolded: 3,
		SurvivorMemoryID: &survivorID,
		AbsorbMemoryIDs:  []uuid.UUID{absorbedA, absorbedB},
		Embedding:        foldTestVector(9),
	})
	require.NoError(t, err)

	for _, id := range []uuid.UUID{absorbedA, absorbedB} {
		folded := foldTestState(t, ds, id)
		require.Equal(t, entmemory.StatusInactive, folded.Status)
		require.Equal(t, before[id].Embedding, folded.Embedding, "absorbed embeddings are kept, not hard-deleted")
	}
	event := foldTestEvent(t, ds, userID, survivorID)
	require.Equal(t, entschema.MemoryMergeUndoSnapshotVersion, event.Snapshot.Version)
	require.Equal(t, []entschema.MemoryMergeAbsorbedMember{
		{MemoryID: absorbedA, PriorStatus: "active"},
		{MemoryID: absorbedB, PriorStatus: "active"},
	}, event.Snapshot.AbsorbedMembers)

	_, err = ds.UndoMemoryMergeEvent(ctx, userID, event.ID)
	require.NoError(t, err)

	for _, id := range ids {
		require.Equal(t, before[id], foldTestState(t, ds, id), "memory %s restored", id)
	}
}

// If the survivor's content changed after the fold (a user edit, or a later fold), undo keeps that
// newer text and its embedding but still undoes the rest: absorbed memories come back and the
// survivor's confidence and chain metadata are restored.
func TestUndoFoldLive_KeepsSurvivorEditMadeAfterTheFold(t *testing.T) {
	ds, userID, chatID := newFoldTestDatastore(t)
	ctx := context.Background()

	survivorID := insertFoldTestMemory(t, ds, userID, foldTestMemory{content: "Likes tea", confidence: 0.75, embedding: foldTestVector(1)})
	absorbedA := insertFoldTestMemory(t, ds, userID, foldTestMemory{content: "Drinks oolong most mornings", confidence: 0.6, embedding: foldTestVector(2)})
	absorbedB := insertFoldTestMemory(t, ds, userID, foldTestMemory{content: "Prefers green tea", confidence: 0.6, embedding: foldTestVector(3)})
	beforeSurvivor := foldTestState(t, ds, survivorID)
	beforeA := foldTestState(t, ds, absorbedA)
	beforeB := foldTestState(t, ds, absorbedB)

	_, err := ds.PersistMemoryMergeGroup(ctx, userID, MemoryMergeInput{
		ChatID:           chatID,
		Group:            foldTestGroup("Likes tea, especially oolong and green tea"),
		DuplicatesFolded: 3,
		SurvivorMemoryID: &survivorID,
		AbsorbMemoryIDs:  []uuid.UUID{absorbedA, absorbedB},
		Embedding:        foldTestVector(9),
	})
	require.NoError(t, err)
	event := foldTestEvent(t, ds, userID, survivorID)
	require.True(t, event.Snapshot.ContentRewritten)

	// The user rewords the survivor after the fold (and it is re-embedded for the new text).
	edited := "Loves tea of every kind"
	_, err = ds.dbClient.Memory.UpdateOneID(survivorID).SetContent(edited).Save(ctx)
	require.NoError(t, err)
	_, err = ds.dbClient.Embedding.Update().
		Where(entembedding.HasMemoryWith(entmemory.ID(survivorID))).
		SetEmbedding(pgvector.NewVector(foldTestVector(7))).
		Save(ctx)
	require.NoError(t, err)

	_, err = ds.UndoMemoryMergeEvent(ctx, userID, event.ID)
	require.NoError(t, err)

	survivor := foldTestState(t, ds, survivorID)
	require.Equal(t, edited, survivor.Content, "the user's newer text survives undo")
	require.Equal(t, foldTestVector(7), survivor.Embedding, "and so does its embedding")
	require.Equal(t, beforeSurvivor.Confidence, survivor.Confidence)
	require.Equal(t, beforeSurvivor.Chain, survivor.Chain)
	require.Equal(t, beforeA, foldTestState(t, ds, absorbedA))
	require.Equal(t, beforeB, foldTestState(t, ds, absorbedB))
}

// Events written before the snapshot carried absorbed members / prior content (Version 0) still
// undo: the survivor's confidence and chain metadata come back, and the absorbed rows listed in
// source_members are reactivated even though their embeddings were hard-deleted by the old fold.
func TestUndoFoldLive_LegacyEventWithoutNewSnapshotFields(t *testing.T) {
	ds, userID, _ := newFoldTestDatastore(t)
	ctx := context.Background()

	survivorID := insertFoldTestMemory(t, ds, userID, foldTestMemory{content: "Prefers dark mode", confidence: 0.3, embedding: foldTestVector(1)})
	// What the old fold left behind: absorbed row inactive, embedding deleted.
	absorbedID := insertFoldTestMemory(t, ds, userID, foldTestMemory{content: "Likes dark themes", confidence: 0.6})
	_, err := ds.dbClient.Memory.UpdateOneID(absorbedID).SetStatus(entmemory.StatusInactive).Save(ctx)
	require.NoError(t, err)
	// An unrelated memory the user deactivated themselves is not in the event and stays untouched.
	otherID := insertFoldTestMemory(t, ds, userID, foldTestMemory{content: "Unrelated", confidence: 0.6})
	_, err = ds.dbClient.Memory.UpdateOneID(otherID).SetStatus(entmemory.StatusInactive).Save(ctx)
	require.NoError(t, err)

	// A stored member in another scope was listed in source_members but never absorbed by the old
	// fold (survivorMemoryIDForGroup skips cross-scope members); the user deactivated it separately.
	crossScopeID := insertFoldTestMemory(t, ds, userID, foldTestMemory{scope: entmemory.ScopeChat, content: "Dark mode in this project", confidence: 0.6})
	_, err = ds.dbClient.Memory.UpdateOneID(crossScopeID).SetStatus(entmemory.StatusInactive).Save(ctx)
	require.NoError(t, err)

	now := time.Now().UTC()
	legacy, err := ds.dbClient.MemoryMergeEvent.Create().
		SetUserID(userID).
		SetSurvivorMemoryID(survivorID).
		SetMergeType(entmerge.MergeTypeFoldLive).
		SetContent("Prefers dark mode").
		SetDuplicatesFolded(1).
		SetSourceMembers([]entschema.MemoryMergeSourceMember{
			{Content: "Prefers dark mode", Scope: "User", MemoryID: &survivorID},
			{Content: "Likes dark themes", Scope: "User", MemoryID: &absorbedID},
			{Content: "Dark mode in this project", Scope: "Chat", MemoryID: &crossScopeID},
			{Content: "dark mode", Scope: "User", IsNew: true},
		}).
		SetSnapshot(&entschema.MemoryMergeUndoSnapshot{PriorConfidence: 0.6, PriorChainMetadataWasNil: true}).
		SetCreatedAt(now).
		SetUpdatedAt(now).
		Save(ctx)
	require.NoError(t, err)

	reverted, err := ds.UndoMemoryMergeEvent(ctx, userID, legacy.ID)
	require.NoError(t, err)
	require.NotNil(t, reverted.RevertedAt)

	survivor := foldTestState(t, ds, survivorID)
	require.Equal(t, 0.6, survivor.Confidence)
	require.Equal(t, "Prefers dark mode", survivor.Content, "legacy events never rewrote content")
	require.Equal(t, foldTestVector(1), survivor.Embedding, "legacy undo leaves the survivor embedding alone")

	absorbed := foldTestState(t, ds, absorbedID)
	require.Equal(t, entmemory.StatusActive, absorbed.Status, "absorbed row is reactivated")
	require.Nil(t, absorbed.Embedding, "the deleted embedding needs a backfill re-embed (logged)")

	require.Equal(t, entmemory.StatusInactive, foldTestState(t, ds, otherID).Status)
	require.Equal(t, entmemory.StatusInactive, foldTestState(t, ds, crossScopeID).Status,
		"a cross-scope source member was never absorbed, so undo leaves it inactive")
}

// The survivor lock is Postgres-only: SQLite rejects FOR UPDATE.
func TestLockRowsForUpdate_PostgresOnly(t *testing.T) {
	for _, tc := range []struct {
		dialect string
		want    bool
	}{
		{dialect: dialect.Postgres, want: true},
		{dialect: dialect.SQLite, want: false},
	} {
		sel := entsql.Dialect(tc.dialect).Select("*").From(entsql.Table(entmemory.Table))
		lockRowsForUpdate(sel)
		query, _ := sel.Query()
		require.Equal(t, tc.want, strings.Contains(query, "FOR UPDATE"), "%s: %s", tc.dialect, query)
	}
}

// Two merges over the same memories must take their row locks in the same order, whichever memory
// each one keeps. So a fold and its undo lock the whole group by ID before they read any of it.
func TestFoldAndUndo_LockTheGroupInIDOrderFirst(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	client := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	t.Cleanup(func() { _ = client.Close() })
	ds := &Datastore{dbClient: client}
	ctx := context.Background()
	userID, survivorID, absorbedID := uuid.New(), uuid.New(), uuid.New()
	stop := errors.New("stop after the lock")
	expectLock := func() {
		mock.ExpectBegin()
		mock.ExpectQuery(`^SELECT "memories"\."id" FROM "memories" WHERE .* ORDER BY "memories"\."id" FOR UPDATE$`).
			WithArgs(survivorID, absorbedID, userID).
			WillReturnError(stop)
		mock.ExpectRollback()
	}

	expectLock()
	_, err = ds.PersistMemoryMergeGroup(ctx, userID, MemoryMergeInput{ChatID: uuid.New(), Group: foldTestGroup("canonical"), DuplicatesFolded: 2, SurvivorMemoryID: &survivorID, AbsorbMemoryIDs: []uuid.UUID{absorbedID}})
	require.ErrorIs(t, err, stop)

	for name, event := range map[string]*ent.MemoryMergeEvent{
		"current": {SurvivorMemoryID: survivorID, Snapshot: &entschema.MemoryMergeUndoSnapshot{
			AbsorbedMembers: []entschema.MemoryMergeAbsorbedMember{{MemoryID: absorbedID}}}},
		"legacy": {SurvivorMemoryID: survivorID, Snapshot: &entschema.MemoryMergeUndoSnapshot{},
			SourceMembers: []entschema.MemoryMergeSourceMember{{MemoryID: &absorbedID}, {IsNew: true}}},
	} {
		expectLock()
		tx, err := client.Tx(ctx)
		require.NoError(t, err, name)
		require.ErrorIs(t, ds.undoFoldLiveMerge(ctx, tx, userID, event), stop, name)
		require.NoError(t, tx.Rollback(), name)
	}
	require.NoError(t, mock.ExpectationsWereMet())
}

// insertDuplicateFoldTestEmbedding gives a memory a second embedding row, a data bug the schema
// does not forbid.
func insertDuplicateFoldTestEmbedding(t *testing.T, ds *Datastore, memoryID uuid.UUID) {
	t.Helper()
	_, err := ds.dbClient.Embedding.Create().
		SetEmbedding(pgvector.NewVector(foldTestVector(5))).
		SetMemoryID(memoryID).
		Save(context.Background())
	require.NoError(t, err)
}

// A survivor with more than one embedding row makes the fold fail rather than snapshot one row and
// overwrite all of them; the transaction rolls back, so nothing is folded.
func TestPersistMemoryMergeGroup_FoldRefusesASurvivorWithDuplicateEmbeddings(t *testing.T) {
	ds, userID, chatID := newFoldTestDatastore(t)
	ctx := context.Background()

	survivorID := insertFoldTestMemory(t, ds, userID, foldTestMemory{content: "Likes tea", confidence: 0.6, embedding: foldTestVector(1)})
	absorbedID := insertFoldTestMemory(t, ds, userID, foldTestMemory{content: "Drinks oolong most mornings", confidence: 0.6, embedding: foldTestVector(2)})
	insertDuplicateFoldTestEmbedding(t, ds, survivorID)

	_, err := ds.PersistMemoryMergeGroup(ctx, userID, MemoryMergeInput{
		ChatID:           chatID,
		Group:            foldTestGroup("Likes tea, especially oolong in the morning"),
		DuplicatesFolded: 2,
		SurvivorMemoryID: &survivorID,
		AbsorbMemoryIDs:  []uuid.UUID{absorbedID},
		Embedding:        foldTestVector(9),
	})

	require.ErrorIs(t, err, errDuplicateMemoryEmbedding)
	require.Equal(t, "Likes tea", foldTestStateIgnoringEmbeddings(t, ds, survivorID).Content)
	require.Equal(t, entmemory.StatusActive, foldTestState(t, ds, absorbedID).Status, "the absorbed memory is not retired")
	count, err := ds.dbClient.MemoryMergeEvent.Query().Where(entmerge.UserIDEQ(userID)).Count(ctx)
	require.NoError(t, err)
	require.Zero(t, count, "no undo event for a fold that did not happen")
	embeddings, err := ds.dbClient.Embedding.Query().Where(entembedding.HasMemoryWith(entmemory.ID(survivorID))).All(ctx)
	require.NoError(t, err)
	for _, e := range embeddings {
		require.NotEqual(t, foldTestVector(9), e.Embedding.Slice(), "no embedding row was overwritten")
	}
}

// Undo has the same guard: with duplicate embedding rows it fails and leaves the fold in place.
func TestUndoFoldLive_RefusesASurvivorWithDuplicateEmbeddings(t *testing.T) {
	ds, userID, chatID := newFoldTestDatastore(t)
	ctx := context.Background()

	survivorID := insertFoldTestMemory(t, ds, userID, foldTestMemory{content: "Likes tea", confidence: 0.6, embedding: foldTestVector(1)})
	absorbedID := insertFoldTestMemory(t, ds, userID, foldTestMemory{content: "Drinks oolong most mornings", confidence: 0.6, embedding: foldTestVector(2)})
	canonical := "Likes tea, especially oolong in the morning"
	_, err := ds.PersistMemoryMergeGroup(ctx, userID, MemoryMergeInput{
		ChatID:           chatID,
		Group:            foldTestGroup(canonical),
		DuplicatesFolded: 2,
		SurvivorMemoryID: &survivorID,
		AbsorbMemoryIDs:  []uuid.UUID{absorbedID},
		Embedding:        foldTestVector(9),
	})
	require.NoError(t, err)
	event := foldTestEvent(t, ds, userID, survivorID)
	insertDuplicateFoldTestEmbedding(t, ds, survivorID)

	_, err = ds.UndoMemoryMergeEvent(ctx, userID, event.ID)

	require.ErrorIs(t, err, errDuplicateMemoryEmbedding)
	require.Equal(t, canonical, foldTestStateIgnoringEmbeddings(t, ds, survivorID).Content, "the fold is still in place")
	require.Equal(t, entmemory.StatusInactive, foldTestState(t, ds, absorbedID).Status)
}

// A fold keeps the highest confidence in its group, unless the merge pass lowered it because the
// members disagree, and undo puts the survivor's own value back either way.
func TestPersistMemoryMergeGroup_FoldConfidence(t *testing.T) {
	cases := []struct {
		name               string
		survivor, absorbed float64
		group              models.MemoryConfidence
		lowered            bool
		want               float64
	}{
		{name: "a surer repeat raises it", survivor: 0.6, absorbed: 0.6, group: models.MemoryConfidenceHigh, want: 0.9},
		{name: "a less sure repeat does not lower it", survivor: 0.9, absorbed: 0.3, group: models.MemoryConfidenceLow, want: 0.9},
		{name: "an absorbed memory's higher value is kept", survivor: 0.3, absorbed: 0.9, group: models.MemoryConfidenceMedium, want: 0.9},
		{name: "a finer value is not rounded up", survivor: 0.8, absorbed: 0.6, group: models.MemoryConfidenceHigh, want: 0.8},
		{name: "an unknown group confidence changes nothing", survivor: 0.3, absorbed: 0.3, group: "", want: 0.3},
		{name: "a deliberate downgrade stands", survivor: 0.9, absorbed: 0.6, group: models.MemoryConfidenceLow, lowered: true, want: 0.3},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ds, userID, chatID := newFoldTestDatastore(t)
			ctx := context.Background()
			survivorID := insertFoldTestMemory(t, ds, userID, foldTestMemory{content: "Likes tea", confidence: tc.survivor})
			absorbedID := insertFoldTestMemory(t, ds, userID, foldTestMemory{content: "Drinks tea", confidence: tc.absorbed})
			group := foldTestGroup("Likes tea")
			group.Confidence, group.ConfidenceLowered = tc.group, tc.lowered

			_, err := ds.PersistMemoryMergeGroup(ctx, userID, MemoryMergeInput{ChatID: chatID, Group: group, DuplicatesFolded: 2, SurvivorMemoryID: &survivorID, AbsorbMemoryIDs: []uuid.UUID{absorbedID}})
			require.NoError(t, err)
			require.InDelta(t, tc.want, foldTestState(t, ds, survivorID).Confidence, 1e-9)

			_, err = ds.UndoMemoryMergeEvent(ctx, userID, foldTestEvent(t, ds, userID, survivorID).ID)
			require.NoError(t, err)
			require.InDelta(t, tc.survivor, foldTestState(t, ds, survivorID).Confidence, 1e-9)
			require.InDelta(t, tc.absorbed, foldTestState(t, ds, absorbedID).Confidence, 1e-9)
		})
	}
}

// Undoing a fold recorded while saves stored 0 must not bring the 0 back.
func TestUndoFoldLive_DoesNotRestoreAnUnsetConfidence(t *testing.T) {
	ds, userID, chatID := newFoldTestDatastore(t)
	ctx := context.Background()
	survivorID := insertFoldTestMemory(t, ds, userID, foldTestMemory{content: "Likes tea", confidence: 0})

	_, err := ds.PersistMemoryMergeGroup(ctx, userID, MemoryMergeInput{ChatID: chatID, Group: foldTestGroup("Likes tea"), DuplicatesFolded: 2, SurvivorMemoryID: &survivorID})
	require.NoError(t, err)
	event := foldTestEvent(t, ds, userID, survivorID)
	require.Zero(t, event.Snapshot.PriorConfidence)
	_, err = ds.UndoMemoryMergeEvent(ctx, userID, event.ID)
	require.NoError(t, err)
	require.InDelta(t, models.DefaultMemoryConfidence, foldTestState(t, ds, survivorID).Confidence, 1e-9)
}

func TestCreateMemory_UnsetConfidenceIsTheDefault(t *testing.T) {
	ds, userID, _ := newFoldTestDatastore(t)
	for given, want := range map[float64]float64{0: models.DefaultMemoryConfidence, 0.3: 0.3, 0.9: 0.9} {
		mem, err := ds.CreateMemory(context.Background(), userID, models.Memory{Content: "Likes tea", Scope: "User", Confidence: given}, nil, uuid.Nil)
		require.NoError(t, err)
		require.InDelta(t, want, mem.Confidence, 1e-9)
	}
}

// A patch that does not name a confidence leaves the stored value alone, not rounded to a bucket.
func TestUpdateMemory_ConfidenceChangesOnlyWhenPatched(t *testing.T) {
	ds, userID, _ := newFoldTestDatastore(t)
	ctx := context.Background()
	id := insertFoldTestMemory(t, ds, userID, foldTestMemory{content: "Likes tea", confidence: 0.75})

	starred := true
	mem, err := ds.UpdateMemory(ctx, userID, id, models.MemoryPatch{Starred: &starred})
	require.NoError(t, err)
	require.InDelta(t, 0.75, mem.Confidence, 1e-9)

	low := models.MemoryConfidenceLow
	mem, err = ds.UpdateMemory(ctx, userID, id, models.MemoryPatch{Confidence: &low})
	require.NoError(t, err)
	require.InDelta(t, 0.3, mem.Confidence, 1e-9)
}

// A survivor still at 0 (written by an instance older than the repair) is lowered from the default,
// not kept at 0.
func TestPersistMemoryMergeGroup_DowngradeOfAnUnrepairedZero(t *testing.T) {
	ds, userID, chatID := newFoldTestDatastore(t)
	survivorID := insertFoldTestMemory(t, ds, userID, foldTestMemory{content: "Likes tea", confidence: 0})
	absorbedID := insertFoldTestMemory(t, ds, userID, foldTestMemory{content: "Drinks tea", confidence: 0})
	group := foldTestGroup("Likes tea")
	group.Confidence, group.ConfidenceLowered = models.MemoryConfidenceLow, true

	_, err := ds.PersistMemoryMergeGroup(context.Background(), userID, MemoryMergeInput{ChatID: chatID, Group: group, DuplicatesFolded: 2, SurvivorMemoryID: &survivorID, AbsorbMemoryIDs: []uuid.UUID{absorbedID}})
	require.NoError(t, err)
	require.InDelta(t, models.MemoryConfidenceLow.Float(), foldTestState(t, ds, survivorID).Confidence, 1e-9)
}
