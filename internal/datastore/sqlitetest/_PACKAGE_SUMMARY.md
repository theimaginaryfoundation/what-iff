# Package: `internal/datastore/sqlitetest`

## Role

The app's whole schema and its datastore on SQLite, for tests that need real rows without Docker.
Only tests import it.

## How it works

- `Open(t, logger)` returns an Ent client and a `Datastore` on a new, empty database file, closed with the test.
  The tables are made once per test binary and copied.
- Postgres-only column types (pgvector) are stored as text.
  Queries that need Postgres itself, such as vector distances and advisory locks, fail; test those with `make test-postgres`.
