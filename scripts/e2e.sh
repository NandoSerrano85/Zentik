#!/usr/bin/env bash
# Runs the end-to-end checks: starts the tracker and the web app against a
# PostgreSQL database, drives them with a real browser, and stops them.
#
#   ZENTIK_TEST_DATABASE_URL   the database to use (it is migrated; rows are added, none removed)
#
# The keyboard and accessibility gates of phase 1 are these checks.
set -euo pipefail
cd "$(dirname "$0")/.."

: "${ZENTIK_TEST_DATABASE_URL:?set ZENTIK_TEST_DATABASE_URL to a PostgreSQL address}"
API_PORT="${ZENTIK_E2E_API_PORT:-18080}"
WEB_PORT="${ZENTIK_E2E_WEB_PORT:-13000}"
work="$(mktemp -d)"
pids=()
cleanup() {
  for pid in "${pids[@]}"; do kill "$pid" 2>/dev/null || true; done
  rm -rf "$work"
}
trap cleanup EXIT

export ZENTIK_DATABASE_URL="$ZENTIK_TEST_DATABASE_URL"
export ZENTIK_AUTH=dev
export ZENTIK_DEV_AUTH_SECRET="e2e-only-$(head -c 24 /dev/urandom | od -An -tx1 | tr -d ' \n')"
export ZENTIK_LISTEN_ADDR="127.0.0.1:$API_PORT"
export ZENTIK_TRACKER_URL="http://127.0.0.1:$API_PORT"
export ZENTIK_DEV_SIGNIN=1
export ZENTIK_INSECURE_COOKIE=1
export ZENTIK_WEB_URL="http://127.0.0.1:$WEB_PORT"

(cd tracker && go build -o "$work/tracker" ./cmd/tracker)
for port in "$API_PORT" "$WEB_PORT"; do
  if (exec 3<>"/dev/tcp/127.0.0.1/$port") 2>/dev/null; then
    echo "port $port is in use; set ZENTIK_E2E_API_PORT or ZENTIK_E2E_WEB_PORT" >&2
    exit 1
  fi
done
"$work/tracker" migrate
"$work/tracker" serve >"$work/tracker.log" 2>&1 &
pids+=($!)

cd web
[ -d node_modules ] || npm ci --no-audit --no-fund
npx next build >"$work/build.log" 2>&1 || { cat "$work/build.log"; exit 1; }
# Run next itself, not a wrapper, so that stopping this process stops the server.
node node_modules/next/dist/bin/next start -H 127.0.0.1 -p "$WEB_PORT" >"$work/web.log" 2>&1 &
pids+=($!)

for _ in $(seq 1 50); do
  curl -fs "http://127.0.0.1:$API_PORT/healthz" >/dev/null && curl -fs -o /dev/null "$ZENTIK_WEB_URL/sign-in" && break
  sleep 0.2
done

npm run e2e || { echo "--- tracker log"; tail -20 "$work/tracker.log"; echo "--- web log"; tail -20 "$work/web.log"; exit 1; }
