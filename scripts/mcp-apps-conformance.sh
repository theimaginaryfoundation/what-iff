#!/usr/bin/env bash
# mcp-apps-conformance.sh — check cmd/mcp-demo-server against MCPJam's MCP Apps
# conformance suite, so the fixture our MCP Apps client work is tried against
# is held to an outside reading of the spec (ADR 0x042), not just our own.
#
# Builds the demo server, starts it on a free loopback port, runs
# `mcpjam apps conformance` (pinned by MCPJAM_CLI_VERSION, telemetry off),
# and stops the server. MCPJAM_REPORTER=junit-xml|json-summary switches to
# structured output on stdout. The workflow uses the default human output.
#
# Requires: go, curl, npx.
set -euo pipefail

cd "$(dirname "$0")/.."

for tool in go curl npx; do
  command -v "$tool" >/dev/null 2>&1 || { echo "❌ required tool missing: $tool" >&2; exit 1; }
done

: "${MCPJAM_CLI_VERSION:?set MCPJAM_CLI_VERSION (the Makefile pins it; run make mcp-apps-conformance)}"

WORKDIR="$(mktemp -d)"
SERVER_PID=""
cleanup() {
  if [ -n "$SERVER_PID" ]; then
    kill "$SERVER_PID" 2>/dev/null || true
    wait "$SERVER_PID" 2>/dev/null || true
  fi
  rm -rf "$WORKDIR"
}
trap cleanup EXIT

go build -o "${WORKDIR}/mcp-demo-server" ./cmd/mcp-demo-server

PORT=""
for _ in $(seq 1 20); do
  candidate=$(( (RANDOM % 20000) + 20000 ))
  if ! (exec 3<>"/dev/tcp/127.0.0.1/${candidate}") 2>/dev/null; then
    PORT="$candidate"
    break
  fi
done
[ -n "$PORT" ] || { echo "❌ could not find a free port" >&2; exit 1; }
URL="http://127.0.0.1:${PORT}/mcp"

"${WORKDIR}/mcp-demo-server" -addr "127.0.0.1:${PORT}" >"${WORKDIR}/server.log" 2>&1 &
SERVER_PID=$!

# The server only answers POST; a GET returning 405 means it is listening.
ready=""
for _ in $(seq 1 50); do
  if [ "$(curl -s --max-time 1 -o /dev/null -w '%{http_code}' "$URL")" = "405" ]; then
    ready=1
    break
  fi
  kill -0 "$SERVER_PID" 2>/dev/null || { cat "${WORKDIR}/server.log" >&2; exit 1; }
  sleep 0.1
done
[ -n "$ready" ] || { echo "❌ demo server not ready at $URL after 5s" >&2; cat "${WORKDIR}/server.log" >&2; exit 1; }

# Run npx from the scratch dir so it never resolves a package from this repo.
cd "$WORKDIR"
if [ -n "${MCPJAM_REPORTER:-}" ]; then
  npx -y "@mcpjam/cli@${MCPJAM_CLI_VERSION}" --no-telemetry --quiet \
    apps conformance --url "$URL" --reporter "$MCPJAM_REPORTER"
else
  npx -y "@mcpjam/cli@${MCPJAM_CLI_VERSION}" --no-telemetry \
    apps conformance --url "$URL" --format human
fi
