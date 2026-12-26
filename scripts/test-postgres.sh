#!/usr/bin/env bash
# test-postgres.sh — run the Go tests that need a real Postgres.
#
# Most datastore tests use SQLite. The ones named TestPostgres_* cover what
# SQLite cannot run: jsonb filters, vector ranking, row and advisory locks. They
# are skipped unless TEST_POSTGRES_DSN is set. This script starts an isolated
# Postgres with pgvector (own compose project, random port), sets the variable
# and removes the database afterwards. Set TEST_POSTGRES_DSN yourself, as a
# postgres:// URL, to use a server that is already running; each test makes and
# drops a schema of its own there.
#
# Requires: go, and docker (compose v2) unless TEST_POSTGRES_DSN is set.
set -euo pipefail

cd "$(dirname "$0")/.."

if [ -z "${TEST_POSTGRES_DSN:-}" ]; then
  PROJECT="chatapp-test-postgres-$(date +%s)-$$"
  trap 'docker compose -p "$PROJECT" down -v --remove-orphans >/dev/null 2>&1' EXIT
  CHATAPP_DB_USER=chatapp CHATAPP_DB_PASSWORD=chatapp CHATAPP_DB_NAME=chatapp \
  CHATAPP_DB_EXPOSED_PORT=0 \
    docker compose -p "$PROJECT" up -d --wait db
  port="$(docker compose -p "$PROJECT" port db 5432 | awk -F: '{print $NF}')"
  [ -n "$port" ] || { echo "❌ could not resolve mapped db port"; exit 1; }
  export TEST_POSTGRES_DSN="postgres://chatapp:chatapp@127.0.0.1:${port}/chatapp?sslmode=disable"
fi

go test -count=1 -run '^TestPostgres_' ./internal/datastore/
echo "✅ Postgres tests passed"
