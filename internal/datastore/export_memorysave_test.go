package datastore

import (
	"database/sql"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// Exported for the external datastore_test package, whose memorysave integration test cannot live
// in package datastore (memorysave imports datastore).

// NewMemorySaveTestDatastore is an in-memory datastore with users, chats, personalities,
// memories, embeddings and agent_entities.
func NewMemorySaveTestDatastore(t *testing.T) (*Datastore, *sql.DB) {
	t.Helper()
	ds, db, cleanup := newAgentEntityTestDatastore(t)
	t.Cleanup(cleanup)
	return ds, db
}

// InsertMemorySaveTestUser adds a user and returns its id.
func InsertMemorySaveTestUser(t *testing.T, db *sql.DB) uuid.UUID {
	return insertEntityTestUser(t, db)
}

// InsertMemorySaveTestPersonality adds a personality of userID and returns its id.
func InsertMemorySaveTestPersonality(t *testing.T, db *sql.DB, userID uuid.UUID, autoPin bool) uuid.UUID {
	return insertEntityTestPersonality(t, db, userID, "P-"+uuid.NewString()[:8], autoPin)
}

// InsertMemorySaveTestChat adds a chat of userID with personalityID and returns its id.
func InsertMemorySaveTestChat(t *testing.T, db *sql.DB, userID, personalityID uuid.UUID) uuid.UUID {
	t.Helper()
	id := uuid.New()
	now := time.Now()
	_, err := db.Exec(`INSERT INTO chats (id, created_at, updated_at, name, user_chats, chat_personality) VALUES (?, ?, ?, 'c', ?, ?)`,
		id, now, now, userID, personalityID)
	require.NoError(t, err)
	return id
}
