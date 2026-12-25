#!/usr/bin/env bash
# Runs Zentik on this machine for development: the tracker API and the web
# app, with the development sign-in (a name, no password).
#
#   ZENTIK_DATABASE_URL   a PostgreSQL 16 database you may create tables in
#   ZENTIK_SEED=1         also add the invented "Sample team" workspace
#
# Then open http://127.0.0.1:3000. With the sample data, sign in as "Ana".
# Never run this where anyone else can reach it: the sign-in asks for no proof.
set -euo pipefail
cd "$(dirname "$0")/.."

: "${ZENTIK_DATABASE_URL:?set ZENTIK_DATABASE_URL to a PostgreSQL address, e.g. postgres://postgres:postgres@127.0.0.1:5432/zentik_dev?sslmode=disable}"
pids=()
trap 'for pid in "${pids[@]}"; do kill "$pid" 2>/dev/null || true; done' EXIT

export ZENTIK_AUTH=dev
export ZENTIK_DEV_AUTH_SECRET="${ZENTIK_DEV_AUTH_SECRET:-dev-$(head -c 24 /dev/urandom | od -An -tx1 | tr -d ' \n')}"
export ZENTIK_LISTEN_ADDR="${ZENTIK_LISTEN_ADDR:-127.0.0.1:8080}"
export ZENTIK_TRACKER_URL="http://$ZENTIK_LISTEN_ADDR"
export ZENTIK_DEV_SIGNIN=1
export ZENTIK_INSECURE_COOKIE=1

(cd tracker && go run ./cmd/tracker migrate)
if [ "${ZENTIK_SEED:-}" = 1 ]; then (cd tracker && go run ./cmd/tracker seed-sample); fi
(cd tracker && exec go run ./cmd/tracker serve) &
pids+=($!)

cd web
[ -d node_modules ] || npm ci --no-audit --no-fund
node node_modules/next/dist/bin/next dev -H 127.0.0.1 -p "${ZENTIK_WEB_PORT:-3000}"
