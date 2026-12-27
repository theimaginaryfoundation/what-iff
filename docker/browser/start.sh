#!/bin/sh
# Starts Chromium for the shared browser and exposes its DevTools port to the API.
set -eu

# Chromium keeps each site's pages in a sandbox made of user namespaces. Docker's default
# seccomp filter forbids those, so docker-compose.yml turns that filter off for this container
# and Chromium's own, stricter one applies to every page. Never fall back to --no-sandbox:
# strangers' web pages run in here.
if ! unshare --user true 2>/dev/null; then
  echo "start-browser: this system doesn't allow user namespaces in containers, so Chromium's sandbox can't work." >&2
  echo "start-browser: run the container with 'security_opt: [seccomp=unconfined]' (docker-compose.yml does)." >&2
  echo "start-browser: on Ubuntu 23.10 and later, also run: sudo sysctl kernel.apparmor_restrict_unprivileged_userns=0" >&2
  exit 1
fi

# Chromium answers DevTools on 127.0.0.1 only, whatever it is told; socat passes the API through.
socat TCP-LISTEN:9222,fork,reuseaddr TCP:127.0.0.1:9221 &

# WebRTC could otherwise open direct connections around the proxy that keeps pages out of
# private networks. The profile is in memory and gone with the container.
# WebMCP, the tools a site offers to agents, is still behind a flag (WebMCPTesting).
exec chromium \
  --headless=new \
  --remote-debugging-port=9221 \
  --user-data-dir=/tmp/profile \
  --force-webrtc-ip-handling-policy=disable_non_proxied_udp \
  --disable-background-networking \
  --disable-breakpad \
  --disable-component-update \
  --disable-dev-shm-usage \
  --disable-gpu \
  --disable-sync \
  --enable-features=WebMCPTesting \
  --no-default-browser-check \
  --no-first-run \
  about:blank
