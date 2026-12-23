package database

import (
	"context"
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
	"github.com/theimaginaryfoundation/what-iff/ent/memory"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

func createConfidenceTestMemory(t *testing.T, client *ent.Client, owner uuid.UUID, confidence float64, updated time.Time) uuid.UUID {
	t.Helper()
	m, err := client.Memory.Create().
		SetOwnerID(owner).
		SetContent("a fact").
		SetScope(memory.ScopeUser).
		SetConfidence(confidence).
		SetUpdatedAt(updated).
		Save(context.Background())
	require.NoError(t, err)
	return m.ID
}

func TestBackfillMemoryConfidence(t *testing.T) {
	ctx := context.Background()
	client := newRitualSlugsClient(t)
	owner := createSlugTestUser(t, client)
	updated := time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)

	want := map[uuid.UUID]float64{}
	for stored, after := range map[float64]float64{0: models.DefaultMemoryConfidence, 0.05: 0.05, 0.3: 0.3, 0.9: 0.9} {
		want[createConfidenceTestMemory(t, client, owner, stored, updated)] = after
	}

	n, err := BackfillMemoryConfidence(ctx, client, zap.NewNop())
	require.NoError(t, err)
	require.Equal(t, 1, n, "only the memory stored at 0")
	for id, confidence := range want {
		m, err := client.Memory.Get(ctx, id)
		require.NoError(t, err)
		require.InDelta(t, confidence, m.Confidence, 1e-9)
		require.True(t, m.UpdatedAt.Equal(updated), "the repair is not an edit")
	}

	n, err = BackfillMemoryConfidence(ctx, client, nil)
	require.NoError(t, err)
	require.Zero(t, n, "a second start finds nothing")
}

func TestBackfillMemoryConfidence_ReportsFailure(t *testing.T) {
	client := newRitualSlugsClient(t)
	require.NoError(t, client.Close())
	_, err := BackfillMemoryConfidence(context.Background(), client, nil)
	require.Error(t, err)
}

func TestBackfillMemoryConfidence_ReportsAnUnknownRowCount(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	client := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	t.Cleanup(func() { _ = client.Close() })
	countErr := errors.New("no row count")
	mock.ExpectExec("UPDATE memories").WillReturnResult(sqlmock.NewErrorResult(countErr))

	_, err = BackfillMemoryConfidence(context.Background(), client, nil)
	require.ErrorIs(t, err, countErr)
}
