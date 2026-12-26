// Package sqlitetest gives a test the app's whole schema and its datastore on SQLite, without
// Docker or a server. Queries that need Postgres itself (pgvector distances, advisory locks) fail
// on it; test those with `make test-postgres`.
package sqlitetest

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"entgo.io/ent/dialect/sql/schema"
	_ "github.com/mattn/go-sqlite3" // the driver the databases are opened with
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
)

// empty is a database file with the app's tables, made once and copied for each test.
var empty = sync.OnceValues(func() ([]byte, error) {
	dir, err := os.MkdirTemp("", "sqlitetest")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	path := filepath.Join(dir, "empty.db")
	db, err := sql.Open("sqlite3", "file:"+path+"?_fk=1")
	if err != nil {
		return nil, err
	}
	client := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.SQLite, db)))
	// Postgres-only column types (pgvector) have no SQLite spelling; store them as text here.
	err = client.Schema.Create(context.Background(), schema.WithHooks(func(next schema.Creator) schema.Creator {
		return schema.CreateFunc(func(ctx context.Context, tables ...*schema.Table) error {
			for _, tbl := range tables {
				for _, c := range tbl.Columns {
					if c.SchemaType[dialect.Postgres] != "" && c.SchemaType[dialect.SQLite] == "" {
						c.SchemaType[dialect.SQLite] = "text"
					}
				}
			}
			return next.Create(ctx, tables...)
		})
	}))
	if err != nil {
		return nil, err
	}
	if err := client.Close(); err != nil {
		return nil, err
	}
	return os.ReadFile(path)
})

// Open makes a new, empty database, closed with the test.
func Open(t testing.TB, logger *zap.Logger) (*ent.Client, *datastore.Datastore) {
	t.Helper()
	tables, err := empty()
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "test.db")
	require.NoError(t, os.WriteFile(path, tables, 0o600))
	// WAL and a busy timeout let a turn's background writes wait for each other instead of failing.
	db, err := sql.Open("sqlite3", "file:"+path+"?_fk=1&_journal_mode=WAL&_busy_timeout=10000&_txlock=immediate")
	require.NoError(t, err)
	client := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.SQLite, db)))
	t.Cleanup(func() { _ = client.Close() })
	ds, err := datastore.NewDatastore(client, db, logger, "12345678901234567890123456789012", nil)
	require.NoError(t, err)
	return client, ds
}
