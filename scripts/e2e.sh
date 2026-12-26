#!/usr/bin/env bash
# Runs the end-to-end checks: starts the tracker and the web app against a
# PostgreSQL database, drives them with a real browser, and stops them.
#
#   ZENTIK_TEST_DATABASE_URL   the database to use (it is migrated; rows are added, none removed)
#
# Arguments replace the list of checks to run, e.g.
#   scripts/e2e.sh --test-name-pattern="inbox, phone" e2e/a11y.spec.mjs
#
# The keyboard and accessibility gates of phase 1 are these checks. They
# cover the approval inbox too, so the MCP server (scripts/mcp-server.sh)
# runs beside the tracker, with a secret made for this run.
set -euo pipefail
cd "$(dirname "$0")/.."

: "${ZENTIK_TEST_DATABASE_URL:?set ZENTIK_TEST_DATABASE_URL to a PostgreSQL address}"
API_PORT="${ZENTIK_E2E_API_PORT:-18080}"
WEB_PORT="${ZENTIK_E2E_WEB_PORT:-13000}"
APPROVALS_PORT="${ZENTIK_E2E_APPROVALS_PORT:-18001}"
work="$(mktemp -d)"
pids=()
cleanup() {
  for pid in "${pids[@]}"; do kill "$pid" 2>/dev/null || true; done
  if [ -f "$work/mcp/approvals.pid" ]; then kill "$(cat "$work/mcp/approvals.pid")" 2>/dev/null || true; fi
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
mcp="$(./scripts/mcp-server.sh)"

# The MCP server's secret, made here and never written anywhere else. The
# tracker is given only its hash.
mkdir -m 700 "$work/mcp"
(umask 077 && head -c 32 /dev/urandom | od -An -tx1 | tr -d ' \n' > "$work/mcp/secret")
ZENTIK_MCP_TOKEN_SHA256="$("$work/tracker" hash-secret < "$work/mcp/secret")"
export ZENTIK_MCP_TOKEN_SHA256
printf '[limits]\ncalls_per_minute = 600\nall_users_calls_per_minute = 6000\npending_change_minutes = 10\napproval_token_minutes = 5\nsearch_cursor_minutes = 10\n' > "$work/mcp/limits.toml"
# The secret GitHub would sign its deliveries with, made here the same way.
# The checks sign their own deliveries with it.
(umask 077 && head -c 32 /dev/urandom | od -An -tx1 | tr -d ' \n' > "$work/mcp/github-secret")
export ZENTIK_GITHUB_WEBHOOK_SECRET_FILE="$work/mcp/github-secret"
export ZENTIK_APPROVALS_URL="http://127.0.0.1:$APPROVALS_PORT"
# For the checks, which run agents of their own through the same server.
export ZENTIK_E2E_MCP_BIN="$mcp" ZENTIK_E2E_MCP_DIR="$work/mcp" ZENTIK_E2E_TRACKER_BIN="$work/tracker"

for port in "$API_PORT" "$WEB_PORT" "$APPROVALS_PORT"; do
  if (exec 3<>"/dev/tcp/127.0.0.1/$port") 2>/dev/null; then
    echo "port $port is in use; set ZENTIK_E2E_API_PORT, ZENTIK_E2E_WEB_PORT or ZENTIK_E2E_APPROVALS_PORT" >&2
    exit 1
  fi
done
"$work/tracker" migrate
"$work/tracker" serve >"$work/tracker.log" 2>&1 &
pids+=($!)
TICKET_MCP_BACKEND=tracker TICKET_MCP_TRACKER_URL="$ZENTIK_TRACKER_URL" TICKET_MCP_TRACKER_SECRET_FILE="$work/mcp/secret" \
  TICKET_MCP_SCOPES="$work/mcp/limits.toml" TICKET_MCP_STATE="$work/mcp/state.sqlite" \
  "$mcp" approvals --port "$APPROVALS_PORT" >"$work/approvals.log" 2>&1 &
pids+=($!)
# The outage check stops this service and starts it again; it keeps the
# process id here, and whichever is running at the end is stopped.
echo $! >"$work/mcp/approvals.pid"
export ZENTIK_E2E_APPROVALS_PORT="$APPROVALS_PORT"

cd web
[ -d node_modules ] || npm ci --no-audit --no-fund
npx next build >"$work/build.log" 2>&1 || { cat "$work/build.log"; exit 1; }
# Run next itself, not a wrapper, so that stopping this process stops the server.
node node_modules/next/dist/bin/next start -H 127.0.0.1 -p "$WEB_PORT" >"$work/web.log" 2>&1 &
pids+=($!)

for _ in $(seq 1 50); do
  curl -fs "http://127.0.0.1:$API_PORT/healthz" >/dev/null && curl -fs "$ZENTIK_APPROVALS_URL/healthz" >/dev/null && curl -fs -o /dev/null "$ZENTIK_WEB_URL/sign-in" && break
  sleep 0.2
done

run=(npm run e2e)
# With arguments, the runner is called with them alone.
if [ "$#" -gt 0 ]; then run=(node --test --test-concurrency=1 "$@"); fi
"${run[@]}" || { echo "--- tracker log"; tail -20 "$work/tracker.log"; echo "--- approvals log"; tail -20 "$work/approvals.log"; echo "--- web log"; tail -20 "$work/web.log"; exit 1; }
