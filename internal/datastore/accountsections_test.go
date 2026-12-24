package datastore

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestMappedIDs(t *testing.T) {
	a, b, twin, unknown := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	destA, destB := uuid.New(), uuid.New()
	refs := map[uuid.UUID]uuid.UUID{a: destA, b: destB, twin: destA}

	require.Equal(t, []uuid.UUID{destB, destA}, mappedIDs([]uuid.UUID{unknown, b, a, unknown, a, twin}, refs), "in order, once each, without the unknown")
	require.Empty(t, mappedIDs([]uuid.UUID{unknown}, refs))
	require.Empty(t, mappedIDs(nil, refs))
}
