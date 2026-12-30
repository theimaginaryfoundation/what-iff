#!/usr/bin/env bash
# check-web-headers.sh — check that a web image sends its security headers
# (web/app/nginx-headers*.conf) from every kind of address nginx.conf treats
# apart: an add_header in a location there drops the headers set outside it.
#
# Usage: check-web-headers.sh <site url> <text the Content-Security-Policy holds>
#
# Requires: curl.
set -euo pipefail

SITE="${1:?usage: check-web-headers.sh <site url> <text of the policy>}"
POLICY="${2:?usage: check-web-headers.sh <site url> <text of the policy>}"

# One for each location of nginx.conf; add a new location's here. The files need
# not exist: a 404 carries the headers of its location too.
PATHS=(
  /
  /index.html
  /version.json
  /none-00000000.js
  /none.css
  /assets/none.svg
  /assets/esbuild/none
)

failed=0
for path in "${PATHS[@]}"; do
  headers="$(curl -sS -o /dev/null -D - "${SITE}${path}" | tr -d '\r')"
  grep -qix 'x-content-type-options: nosniff' <<<"$headers" || { echo "❌ ${path}: no X-Content-Type-Options"; failed=1; }
  grep -qi '^referrer-policy: ' <<<"$headers" || { echo "❌ ${path}: no Referrer-Policy"; failed=1; }
  grep -i '^content-security-policy: ' <<<"$headers" | grep -qF -- "$POLICY" \
    || { echo "❌ ${path}: no Content-Security-Policy with ${POLICY}"; failed=1; }
done
[ "$failed" -eq 0 ] && echo "✅ security headers on all ${#PATHS[@]} addresses of ${SITE}"
exit "$failed"
