#!/usr/bin/env bash
# compose-smoke.sh — build the Docker images and run the stack the README
# starts with: `docker compose up --build` on a clone with no .env.
#
# Checks that both images build, that the API starts on the generated secrets
# and reaches its database, that the web app is served with its settings filled
# in and with its security headers, that someone can register, and that
# recreating the containers keeps the account and the secrets. Uses its own
# compose project and random ports, and removes its containers and volumes
# afterwards.
#
# Requires: docker (compose v2), curl, jq, openssl.
set -euo pipefail

cd "$(dirname "$0")/.."

for tool in docker curl jq openssl; do
  command -v "$tool" >/dev/null 2>&1 || { echo "❌ required tool missing: $tool"; exit 1; }
done

if [ -e .env ]; then
  echo "❌ this checks a clone with no .env; move yours aside first"
  exit 1
fi

PROJECT="chatapp-compose-smoke-$(date +%s)-$$"
export CHATAPP_API_PORT=0 PERSONAL_ASSISTANT_PORT=0 CHATAPP_DB_EXPOSED_PORT=0
compose() { docker compose -p "$PROJECT" "$@"; }

cleanup() {
  status=$?
  set +e
  if [ "$status" -ne 0 ]; then
    compose ps -a
    compose logs --tail 80
  fi
  compose down -v --remove-orphans --rmi local >/dev/null 2>&1
  if [ "$status" -eq 0 ]; then echo "✅ compose-smoke passed"; else echo "❌ compose-smoke failed (exit $status)"; fi
  exit "$status"
}
trap cleanup EXIT

step() { echo; echo "── $*"; }

# wait_for <url>. Not `up --wait`: the stack has setup containers that exit,
# which some compose versions report as a failed wait.
wait_for() {
  for _ in $(seq 1 90); do
    curl -fsS "$1" >/dev/null 2>&1 && return 0
    sleep 1
  done
  echo "❌ no answer from $1 in 90s"
  return 1
}

# up <args>: starts the stack, waits for it and sets API and WEB
up() {
  compose up -d "$@"
  API="http://127.0.0.1:$(compose port api 8080 | awk -F: '{print $NF}')/api"
  WEB="http://127.0.0.1:$(compose port web 80 | awk -F: '{print $NF}')"
  wait_for "${API}/health"
  wait_for "${WEB}/"
}

step "building the images and starting the stack"
up --build

step "checking the web app"
[[ "$(curl -fsS "${WEB}/")" == *'<app-root'* ]] || { echo "❌ ${WEB}/ is not the app"; exit 1; }
[[ "$(curl -fsS "${WEB}/chat")" == *'<app-root'* ]] || { echo "❌ a page address does not load the app"; exit 1; }
# The names come from the file the web Dockerfile fills in, so a new one is covered.
placeholders="$(grep -oE '__[A-Z_]+__' web/app/src/environments/environment.docker.ts | sort -u | paste -sd '|' -)"
if compose exec -T web grep -rlE "$placeholders" /usr/share/nginx/html; then
  echo "❌ the files above still hold a build placeholder"
  exit 1
fi

step "checking the security headers"
scripts/check-web-headers.sh "$WEB" "frame-ancestors 'self'"

step "registering"
password="$(openssl rand -hex 12)"
credentials="$(jq -n --arg p "$password" '{username:"smoke", password:$p}')"
token="$(jq '. + {email:"smoke@example.test", terms_accepted:true}' <<<"$credentials" \
  | curl -fsS -X POST "${API}/user/register" -H 'Content-Type: application/json' -d @- | jq -er '.access_token')"

step "recreating the containers"
up --force-recreate
# The first token is only valid while the signing secret is the same.
curl -fsS "${API}/user/profile" -H "Authorization: Bearer ${token}" >/dev/null \
  || { echo "❌ a token from before was refused: the generated secrets changed"; exit 1; }
curl -fsS -X POST "${API}/user/login" -H 'Content-Type: application/json' -d "$credentials" >/dev/null \
  || { echo "❌ the account is gone"; exit 1; }
