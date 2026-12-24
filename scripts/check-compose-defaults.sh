#!/usr/bin/env bash
# check-compose-defaults.sh — insecure-default guardrails for docker-compose.yml
# and the Go config it feeds. Regressing any of these silently reopens a real
# defect: forgeable JWTs on a default deployment, a destructive migration
# running by default against whatever database is configured, or a database
# with a published password open to the network.
#
# The secret-fallback check below uses an explicit variable list rather than
# a generic SECRET|PASSWORD|KEY|TOKEN pattern: a generic pattern also matches
# CHATAPP_DB_PASSWORD (a Postgres password with a shipped default, which is
# acceptable only because the port is published on loopback, see 5/5) and
# STRIPE_PUBLISHABLE_KEY (designed to be public), and a check that cries wolf on
# legitimate defaults gets ignored. Add a new security-sensitive var to the list
# explicitly rather than broadening the pattern.
set -uo pipefail

cd "$(dirname "$0")/.."

fail=0

echo "1/5 no non-empty compose fallback on a security-sensitive secret..."
SECRET_VARS="JWT_SECRET JWT_REFRESH_SECRET TOKEN_ENCRYPTION_SECRET OPENAI_API_KEY ANTHROPIC_API_KEY STRIPE_SECRET_KEY STRIPE_WEBHOOK_SECRET"
bad=""
for v in $SECRET_VARS; do
  # Everything except a plain passthrough fails: `VAR:`, `VAR: ${VAR}` or
  # `VAR: ${VAR:-}`, quoted or not. Listing the safe forms means a new way of
  # writing a value (a literal, `${VAR-value}`) is caught without being named
  # here. A missing or repeated line fails too, so renaming a variable cannot
  # quietly switch its check off.
  lines="$(grep -E "^[[:space:]]*${v}:" docker-compose.yml)"
  if [ "$(grep -c . <<< "$lines")" -ne 1 ]; then
    echo "❌ expected exactly one '${v}:' line in docker-compose.yml"
    fail=1
    continue
  fi
  value="$(sed -E "s/^[[:space:]]*${v}:[[:space:]]*//; s/[[:space:]]*$//" <<< "$lines")"
  case "$value" in
    \"*\") value="${value#\"}"; value="${value%\"}" ;;
    \'*\') value="${value#\'}"; value="${value%\'}" ;;
  esac
  case "$value" in
    '' | "\${$v}" | "\${$v:-}" | "\${$v-}") ;;
    *) bad="$bad $v" ;;
  esac
done
if [ -n "$bad" ]; then
  echo "❌ compose ships a value for:$bad — a shipped value is public the moment this repo is public; pass the variable through instead"
  fail=1
else
  echo "✅ no compose value for a listed secret"
fi

echo "2/5 DESTRUCTIVE_MIGRATION defaults to false..."
if grep -qE '^\s*DESTRUCTIVE_MIGRATION: \$\{DESTRUCTIVE_MIGRATION:-false\}' docker-compose.yml; then
  echo "✅ DESTRUCTIVE_MIGRATION defaults false"
else
  echo "❌ DESTRUCTIVE_MIGRATION does not default to false in docker-compose.yml"
  fail=1
fi

echo "3/5 ENV has no compose-level default..."
if grep -qE '^\s*ENV: \$\{ENV:-' docker-compose.yml; then
  echo "❌ ENV has a compose fallback — this silently satisfies the explicit-local-env gate (IsExplicitLocalEnv); use a bare 'ENV:' passthrough instead"
  fail=1
elif grep -qE '^\s*ENV:\s*$' docker-compose.yml; then
  echo "✅ ENV is a bare passthrough, no default"
else
  echo "❌ no bare 'ENV:' line found in docker-compose.yml"
  fail=1
fi

echo "4/5 DB_SSL_MODE defaults to require in Go..."
if grep -qE 'sslMode = "require"' internal/database/db.go; then
  echo "✅ DB_SSL_MODE defaults to require"
else
  echo "❌ internal/database/db.go's DB_SSL_MODE default is not \"require\""
  fail=1
fi

echo "5/5 the database port is published on loopback by default..."
if grep -qF -- '- "${CHATAPP_DB_BIND_ADDR:-127.0.0.1}:${CHATAPP_DB_EXPOSED_PORT:-5432}:5432"' docker-compose.yml; then
  echo "✅ database port defaults to 127.0.0.1"
else
  echo "❌ docker-compose.yml does not publish the database port on 127.0.0.1 by default — its default password is public, so the port must stay off the network"
  fail=1
fi

if (( fail )); then
  echo
  echo "❌ check-compose-defaults FAILED"
  exit 1
fi

echo
echo "✅ compose defaults: clean"
