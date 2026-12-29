#!/usr/bin/env bash
# Runs Zentik on this machine for development: the tracker API, the MCP
# server's approval service and the web app, with the development sign-in
# (a name, no password).
#
#   ZENTIK_DATABASE_URL   a PostgreSQL database, 16 or newer, you may create tables in
#   ZENTIK_SEED=1         also add the invented "Sample team" workspace
#
# Then open http://127.0.0.1:3000. With the sample data, sign in as "Ana".
# It prints how to run an MCP server for one of the sample agents.
# Never run this where anyone else can reach it: the sign-in asks for no proof.
set -euo pipefail
cd "$(dirname "$0")/.."

: "${ZENTIK_DATABASE_URL:?set ZENTIK_DATABASE_URL to a PostgreSQL address, e.g. postgres://postgres:postgres@127.0.0.1:5432/zentik_dev?sslmode=disable}"
pids=()
trap 'for pid in "${pids[@]}"; do kill "$pid" 2>/dev/null || true; done' EXIT

# The MCP server, and the secret it shows the tracker. The secret is made
# on first run and kept in .cache (which git ignores); the tracker is given
# only its hash.
mcp="$(./scripts/mcp-server.sh)"
state="$PWD/.cache/dev-mcp"
mkdir -p "$state" && chmod 700 "$state"
[ -s "$state/secret" ] || (umask 077 && head -c 32 /dev/urandom | od -An -tx1 | tr -d ' \n' > "$state/secret")
cat > "$state/scopes.toml" <<'SCOPES'
# The two invented agents of the sample workspace, named as the MCP server
# knows them. `subject` is the agent's sign-in subject in the tracker.
[users.builder-1]
subject = "dev:builder-1"
service = true
tools = ["find_ready_issues", "search_issues", "get_issue", "claim_issue", "release_issue", "add_comment", "submit_for_review", "ask_person", "propose_change", "check_change"]
assignment_groups = []
may_add_work_notes = false
may_set_states = []

[users.planner]
subject = "dev:planner"
service = true
tools = ["find_ready_issues", "search_issues", "get_issue", "propose_change", "check_change"]
assignment_groups = []
may_add_work_notes = false
may_set_states = []

[limits]
calls_per_minute = 60
all_users_calls_per_minute = 600
pending_change_minutes = 10
approval_token_minutes = 5
search_cursor_minutes = 10
SCOPES

export ZENTIK_AUTH=dev
export ZENTIK_DEV_AUTH_SECRET="${ZENTIK_DEV_AUTH_SECRET:-dev-$(head -c 24 /dev/urandom | od -An -tx1 | tr -d ' \n')}"
export ZENTIK_LISTEN_ADDR="${ZENTIK_LISTEN_ADDR:-127.0.0.1:8080}"
export ZENTIK_TRACKER_URL="http://$ZENTIK_LISTEN_ADDR"
export ZENTIK_DEV_SIGNIN=1
export ZENTIK_INSECURE_COOKIE=1
APPROVALS_PORT="${ZENTIK_APPROVALS_PORT:-8001}"
export ZENTIK_APPROVALS_URL="http://127.0.0.1:$APPROVALS_PORT"
export TICKET_MCP_BACKEND=tracker TICKET_MCP_TRACKER_URL="$ZENTIK_TRACKER_URL" TICKET_MCP_TRACKER_SECRET_FILE="$state/secret"
export TICKET_MCP_SCOPES="$state/scopes.toml" TICKET_MCP_STATE="$state/state.sqlite"

(cd tracker && go run ./cmd/tracker migrate)
if [ "${ZENTIK_SEED:-}" = 1 ]; then (cd tracker && go run ./cmd/tracker seed-sample); fi
ZENTIK_MCP_TOKEN_SHA256="$(cd tracker && go run ./cmd/tracker hash-secret < "$state/secret")"
export ZENTIK_MCP_TOKEN_SHA256
(cd tracker && exec go run ./cmd/tracker serve) &
pids+=($!)
"$mcp" approvals --port "$APPROVALS_PORT" &
pids+=($!)
cat <<NOTE

To run an MCP server for a sample agent (needs ZENTIK_SEED=1), give your MCP
client this command and environment:

  $mcp serve
  TICKET_MCP_USER=builder-1   (or planner)
  TICKET_MCP_BACKEND=tracker
  TICKET_MCP_TRACKER_URL=$ZENTIK_TRACKER_URL
  TICKET_MCP_TRACKER_SECRET_FILE=$state/secret
  TICKET_MCP_SCOPES=$state/scopes.toml
  TICKET_MCP_STATE=$state/state.sqlite

NOTE

cd web
[ -d node_modules ] || npm ci --no-audit --no-fund
node node_modules/next/dist/bin/next dev -H 127.0.0.1 -p "${ZENTIK_WEB_PORT:-3000}"
