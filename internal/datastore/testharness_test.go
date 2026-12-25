package datastore

import (
	"database/sql"
	"testing"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/ent"
	"go.uber.org/zap"

	_ "github.com/mattn/go-sqlite3"
)

func ensureChatMessageTestColumns(t *testing.T, db *sql.DB) {
	t.Helper()

	var tableName string
	err := db.QueryRow(`SELECT name FROM sqlite_master WHERE type = 'table' AND name = 'chat_messages'`).Scan(&tableName)
	if err == sql.ErrNoRows {
		return
	}
	require.NoError(t, err)

	rows, err := db.Query(`PRAGMA table_info(chat_messages)`)
	require.NoError(t, err)
	defer rows.Close()

	// Columns added after the hand-written test schemas were, and the DDL that adds each.
	missing := map[string]string{
		"bookmarked":          `ALTER TABLE chat_messages ADD COLUMN bookmarked bool NOT NULL DEFAULT false`,
		"exclude_from_memory": `ALTER TABLE chat_messages ADD COLUMN exclude_from_memory bool`,
		"superseded_at":       `ALTER TABLE chat_messages ADD COLUMN superseded_at datetime`,
		"superseded_by":       `ALTER TABLE chat_messages ADD COLUMN superseded_by uuid`,
	}
	for rows.Next() {
		var cid int
		var name, columnType string
		var notNull, pk int
		var defaultValue any
		require.NoError(t, rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &pk))
		delete(missing, name)
	}
	require.NoError(t, rows.Err())
	require.NoError(t, rows.Close())

	for _, ddl := range missing {
		_, err = db.Exec(ddl)
		require.NoError(t, err)
	}
}

// newTestDatastore opens an in-memory sqlite DB, applies the given schema-creation funcs in
// order, and wraps it in a Datastore. Schema funcs like createMemoryImportTestSchema take
// dependencies as ordering (parent tables before child FKs) — see each func's doc comment.
func newTestDatastore(t *testing.T, schemas ...func(*testing.T, *sql.DB)) (*Datastore, func()) {
	t.Helper()

	db, err := sql.Open("sqlite3", "file:"+uuid.NewString()+"?mode=memory&cache=shared&_fk=1")
	require.NoError(t, err)

	for _, schema := range schemas {
		schema(t, db)
	}
	ensureChatMessageTestColumns(t, db)
	ensureSandboxTestTables(t, db)
	ensureChatForkTestColumns(t, db)

	drv := entsql.OpenDB(dialect.SQLite, db)
	client := ent.NewClient(ent.Driver(drv))
	ds, err := NewDatastore(client, db, zap.NewNop(), "12345678901234567890123456789012", nil)
	require.NoError(t, err)

	cleanup := func() {
		_ = client.Close()
		_ = db.Close()
	}
	return ds, cleanup
}

// ensureSandboxTestTables adds sandbox_scratchpads and the sandbox door's tables to a hand-written
// schema that has chats: GetChat reads them for every sandboxed chat, and they postdate most test
// schemas.
func ensureSandboxTestTables(t *testing.T, db *sql.DB) {
	t.Helper()
	var name string
	err := db.QueryRow(`SELECT name FROM sqlite_master WHERE type = 'table' AND name = 'chats'`).Scan(&name)
	if err == sql.ErrNoRows {
		return
	}
	require.NoError(t, err)
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS sandbox_scratchpads (
		id uuid PRIMARY KEY,
		created_at datetime NOT NULL,
		updated_at datetime NOT NULL,
		user_id uuid NOT NULL,
		chat_id uuid NOT NULL REFERENCES chats(id) ON DELETE CASCADE,
		personality_id uuid NOT NULL,
		content text NOT NULL DEFAULT '',
		UNIQUE (chat_id, personality_id)
	)`)
	require.NoError(t, err)
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS sandbox_doors (
		id uuid PRIMARY KEY,
		created_at datetime NOT NULL,
		updated_at datetime NOT NULL,
		user_id uuid NOT NULL,
		chat_id uuid NOT NULL UNIQUE REFERENCES chats(id) ON DELETE CASCADE,
		rule text NOT NULL DEFAULT '',
		audience text NOT NULL DEFAULT '',
		open bool NOT NULL DEFAULT false
	)`)
	require.NoError(t, err)
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS sandbox_door_items (
		id uuid PRIMARY KEY,
		created_at datetime NOT NULL,
		updated_at datetime NOT NULL,
		user_id uuid NOT NULL,
		chat_id uuid NOT NULL REFERENCES chats(id) ON DELETE CASCADE,
		memory_id uuid NOT NULL,
		content text NOT NULL,
		reason text NOT NULL DEFAULT '',
		private bool NOT NULL DEFAULT false,
		status text NOT NULL DEFAULT 'waiting',
		decided_at datetime,
		UNIQUE (chat_id, memory_id)
	)`)
	require.NoError(t, err)
}
