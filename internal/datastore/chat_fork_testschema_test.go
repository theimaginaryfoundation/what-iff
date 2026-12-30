package datastore

import (
	"database/sql"
	"testing"

	"github.com/stretchr/testify/require"
)

// ensureChatForkTestColumns adds the branch-lineage and group columns (ent/migrate/schema.go's
// ChatsColumns forked_from_*, group_id) and the group tables to any hand-written test chats table that
// predates them. ent selects every column explicitly, so without this every chat query in those
// suites would fail.
func ensureChatForkTestColumns(t *testing.T, db *sql.DB) {
	t.Helper()

	var tableName string
	err := db.QueryRow(`SELECT name FROM sqlite_master WHERE type = 'table' AND name = 'chats'`).Scan(&tableName)
	if err == sql.ErrNoRows {
		return
	}
	require.NoError(t, err)

	rows, err := db.Query(`PRAGMA table_info(chats)`)
	require.NoError(t, err)
	have := map[string]bool{}
	for rows.Next() {
		var cid int
		var name, columnType string
		var notNull, pk int
		var defaultValue any
		require.NoError(t, rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &pk))
		have[name] = true
	}
	require.NoError(t, rows.Err())
	require.NoError(t, rows.Close())

	for _, col := range []string{"forked_from_chat_id", "forked_from_message_id"} {
		if have[col] {
			continue
		}
		_, err := db.Exec(`ALTER TABLE chats ADD COLUMN ` + col + ` uuid`)
		require.NoError(t, err)
	}
	if !have["group_id"] {
		_, err := db.Exec(`ALTER TABLE chats ADD COLUMN group_id uuid REFERENCES chat_groups(id) ON DELETE SET NULL`)
		require.NoError(t, err)
	}
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS chat_groups (
		id uuid PRIMARY KEY,
		created_at datetime NOT NULL,
		updated_at datetime NOT NULL,
		user_id uuid NOT NULL,
		name text NOT NULL,
		context_scope text NOT NULL DEFAULT 'account',
		import_hash text,
		UNIQUE (user_id, import_hash)
	)`)
	require.NoError(t, err)
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS chat_group_scratchpads (
		id uuid PRIMARY KEY,
		created_at datetime NOT NULL,
		updated_at datetime NOT NULL,
		user_id uuid NOT NULL,
		group_id uuid NOT NULL REFERENCES chat_groups(id) ON DELETE CASCADE,
		personality_id uuid NOT NULL,
		content text NOT NULL DEFAULT '',
		UNIQUE (group_id, personality_id)
	)`)
	require.NoError(t, err)
}
