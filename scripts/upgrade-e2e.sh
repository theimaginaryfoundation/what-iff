#!/usr/bin/env bash
# upgrade-e2e.sh — start this build on a database an earlier build filled.
#
# Every other suite starts from an empty database. An installed copy does not:
# its next start migrates tables that have rows, and stops if that fails, for
# example on a new required column without a default. This script:
#
#   1. builds the API at UPGRADE_BASE, starts it on an empty Postgres and adds an
#      account, a skill, a memory and a thread with one exchange
#   2. starts this tree's build on the same database and reads them all back
#   3. restarts it and reads them again, because the migration and backfills run
#      on every start
#
# UPGRADE_BASE is a commit; the default is where this branch left origin/main.
#
# Requires: docker (compose v2), go, git, curl, jq, openssl.
set -euo pipefail

cd "$(dirname "$0")/.."

for tool in docker go git curl jq openssl tar; do
  command -v "$tool" >/dev/null 2>&1 || { echo "❌ required tool missing: $tool"; exit 1; }
done

BASE_COMMIT="$(git rev-parse --verify --quiet "${UPGRADE_BASE:-$(git merge-base origin/main HEAD)}^{commit}")" \
  || { echo "❌ UPGRADE_BASE (${UPGRADE_BASE:-merge base with origin/main}) is not a commit in this clone"; exit 1; }

RUN_ID="$(date +%s)-$$"
PROJECT="chatapp-upgrade-e2e-${RUN_ID}"
WORKDIR="$(mktemp -d)"
API_PID=""
API_LOG=""

cleanup() {
  status=$?
  set +e
  [ -n "$API_PID" ] && kill "$API_PID" 2>/dev/null && wait "$API_PID" 2>/dev/null
  if [ "$status" -ne 0 ] && [ -f "$API_LOG" ]; then
    echo "--- $(basename "$API_LOG") (last 50 lines) ---"
    tail -n 50 "$API_LOG"
  fi
  docker compose -p "$PROJECT" down -v --remove-orphans >/dev/null 2>&1
  rm -rf "$WORKDIR"
  if [ "$status" -eq 0 ]; then echo "✅ upgrade-e2e passed"; else echo "❌ upgrade-e2e failed (exit $status)"; fi
  exit "$status"
}
trap cleanup EXIT

step() { echo; echo "── $*"; }

step "building the API at ${BASE_COMMIT} and from this tree"
mkdir -p "${WORKDIR}/base" "${WORKDIR}/files"
git archive "$BASE_COMMIT" go.mod go.sum cmd internal ent | tar -x -C "${WORKDIR}/base"
(cd "${WORKDIR}/base" && go generate ./ent && go build -o "${WORKDIR}/api-base" ./cmd/api-server)
go build -o "${WORKDIR}/api-head" ./cmd/api-server

step "starting isolated Postgres (compose project ${PROJECT})"
DB_PASSWORD="$(openssl rand -hex 16)"
CHATAPP_DB_USER=upgrade CHATAPP_DB_PASSWORD="$DB_PASSWORD" CHATAPP_DB_NAME=upgrade \
CHATAPP_DB_EXPOSED_PORT=0 \
  docker compose -p "$PROJECT" up -d --wait db
DB_PORT="$(docker compose -p "$PROJECT" port db 5432 | awk -F: '{print $NF}')"
[ -n "$DB_PORT" ] || { echo "❌ could not resolve mapped db port"; exit 1; }

API_PORT=""
for _ in $(seq 1 20); do
  candidate=$(( (RANDOM % 20000) + 20000 ))
  if ! (exec 3<>"/dev/tcp/127.0.0.1/${candidate}") 2>/dev/null; then API_PORT="$candidate"; break; fi
done
[ -n "$API_PORT" ] || { echo "❌ could not find a free API port"; exit 1; }
BASE_URL="http://127.0.0.1:${API_PORT}/api"

# One environment for every start, as on a real install. `env -i` and
# `-env /dev/null` keep the caller's shell and .env out of it.
API_ENV=(
  "PATH=$PATH" "HOME=$WORKDIR" "ENV=test" "LLM_BACKEND=mock" "MOCK_LLM_MODE=echo"
  "SERVER_HOST=127.0.0.1" "SERVER_PORT=${API_PORT}"
  "DB_TYPE=postgres" "DB_HOST=127.0.0.1" "DB_PORT=${DB_PORT}" "DB_SSL_MODE=disable"
  "DB_USER=upgrade" "DB_PASSWORD=${DB_PASSWORD}" "DB_NAME=upgrade"
  "AUTO_MIGRATE=true"
  "JWT_SECRET=$(openssl rand -hex 32)"
  "JWT_REFRESH_SECRET=$(openssl rand -hex 32)"
  "TOKEN_ENCRYPTION_SECRET=$(openssl rand -hex 32)"
  "OPENAI_API_KEY=dummy-mock-key"
  "LOCAL_FILE_STORE_DIR=${WORKDIR}/files"
)

# start_api <binary> <log name>
start_api() {
  API_LOG="${WORKDIR}/$2.log"
  env -i "${API_ENV[@]}" "$1" -env /dev/null >"$API_LOG" 2>&1 &
  API_PID=$!
  for _ in $(seq 1 60); do
    curl -fsS "${BASE_URL}/health" >/dev/null 2>&1 && return 0
    kill -0 "$API_PID" 2>/dev/null || { echo "❌ the API exited during startup"; return 1; }
    sleep 1
  done
  echo "❌ the API did not become healthy in 60s"
  return 1
}

stop_api() {
  kill "$API_PID"
  wait "$API_PID" || true
  API_PID=""
}

# post <path> <json>: prints the response body
post() { curl -fsS -X POST "${BASE_URL}$1" "${AUTH[@]}" -H 'Content-Type: application/json' -d "$2"; }
get() { curl -fsS "${BASE_URL}$1" "${AUTH[@]}"; }

USERNAME="upgrade$$"
USER_PASSWORD="$(openssl rand -hex 12)"
login() {
  AUTH=()
  local token
  token="$(post /user/login "$(jq -n --arg u "$USERNAME" --arg p "$USER_PASSWORD" '{username:$u, password:$p}')" | jq -er '.access_token')"
  AUTH=(-H "Authorization: Bearer ${token}")
}

# read_back: every seeded row, as the API returns it, reduced to what was sent.
# Bash turns `set -e` off inside $(read_back). Without it a failed read would
# only leave its line out, from both sides of the comparison.
read_back() {
  set -e
  login
  get "/chat/${CHAT_ID}" | jq -ec '[.name, .tags]'
  get "/chat/${CHAT_ID}/chat-message?limit=50" | jq -ec '[.results[] | [.origin, .message]] | sort'
  get "/memory/${MEMORY_ID}" | jq -ec '.content'
  get "/ritual/${RITUAL_ID}" | jq -ec '[.name, .content]'
}

step "filling the database with the base build"
start_api "${WORKDIR}/api-base" base
AUTH=()
post /user/register "$(jq -n --arg u "$USERNAME" --arg e "upgrade-${RUN_ID}@example.test" --arg p "$USER_PASSWORD" \
  '{username:$u, email:$e, password:$p, terms_accepted:true}')" >/dev/null
login
RITUAL_ID="$(post /ritual '{"name":"Upgrade skill","description":"Kept across an upgrade.","content":"Keep me."}' | jq -er '.id')"
MEMORY_ID="$(post /memory '{"content":"Kept across an upgrade.","level":"global","type":"Context","starred":false}' | jq -er '.id')"
CHAT_ID="$(post /chat '{"name":"Upgrade thread","tags":["upgrade"]}' | jq -er '.id')"
JOB_ID="$(post "/chat/${CHAT_ID}/chat-message" '{"message":"Hello from the base build","origin":"User"}' | jq -er '.job_id')"
job_status=""
for _ in $(seq 1 60); do
  job_status="$(get "/job/${JOB_ID}" | jq -r '.status')"
  case "$job_status" in complete | failed | cancelled) break ;; esac
  sleep 1
done
[ "$job_status" = complete ] || { echo "❌ the reply job ended as '${job_status}'"; exit 1; }
before="$(read_back)"
echo "$before"
stop_api

for run in upgrade restart; do
  step "starting this tree's build on the same database (${run})"
  start_api "${WORKDIR}/api-head" "$run"
  after="$(read_back)"
  if [ "$after" != "$before" ]; then
    echo "❌ the data reads differently after the ${run}:"
    diff <(echo "$before") <(echo "$after") || true
    exit 1
  fi
  echo "everything reads back the same"
  stop_api
done
