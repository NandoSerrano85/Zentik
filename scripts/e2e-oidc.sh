#!/usr/bin/env bash
# Proves sign-in through a provider from end to end: a stand-in provider
# (web/e2e/oidc/provider.mjs), the tracker started the way a real deployment
# starts it (ZENTIK_AUTH=oidc, with a database login that owns nothing), the
# built web app with no development sign-in, and a real browser.
#
#   export ZENTIK_TEST_DATABASE_URL='postgres://postgres:postgres@127.0.0.1:5432/zentik_test?sslmode=disable'
#   ./scripts/e2e-oidc.sh
#
# ZENTIK_E2E_SKIP_BUILD=1 uses the web app as scripts/e2e.sh last built it.
set -euo pipefail
cd "$(dirname "$0")/.."

: "${ZENTIK_TEST_DATABASE_URL:?set ZENTIK_TEST_DATABASE_URL to a PostgreSQL database for tests, 16 or newer}"
command -v psql >/dev/null || { echo "psql is needed to make the tracker's database login" >&2; exit 1; }
API_PORT="${ZENTIK_E2E_OIDC_API_PORT:-18180}"
WEB_PORT="${ZENTIK_E2E_OIDC_WEB_PORT:-13100}"
PROVIDER_PORT="${ZENTIK_E2E_OIDC_PROVIDER_PORT:-18190}"

work="$(mktemp -d)"
pids=()
login="zentik_e2e_login"
cleanup() {
  for pid in "${pids[@]}"; do kill "$pid" 2>/dev/null || true; done
  # The login made below is removed once the tracker that used it has gone.
  for pid in "${pids[@]}"; do wait "$pid" 2>/dev/null || true; done
  psql "$ZENTIK_TEST_DATABASE_URL" -q -c "DROP ROLE IF EXISTS $login" >/dev/null 2>&1 || echo "could not remove the database login $login" >&2
  rm -rf "$work"
}
trap cleanup EXIT

for port in "$API_PORT" "$WEB_PORT" "$PROVIDER_PORT"; do
  if (exec 3<>"/dev/tcp/127.0.0.1/$port") 2>/dev/null; then
    echo "port $port is in use; set ZENTIK_E2E_OIDC_API_PORT, ZENTIK_E2E_OIDC_WEB_PORT or ZENTIK_E2E_OIDC_PROVIDER_PORT" >&2
    exit 1
  fi
done

random() { head -c "$1" /dev/urandom | od -An -tx1 | tr -d ' \n'; }

# What the provider, the tracker and the web app agree on. The client secret
# is made here and lives only as long as this run.
export ZENTIK_OIDC_ISSUER="http://127.0.0.1:$PROVIDER_PORT/"
export ZENTIK_OIDC_AUDIENCE="https://zentik.example.com/api"
export ZENTIK_OIDC_CLIENT_ID="e2e-$(random 8)"
ZENTIK_OIDC_CLIENT_SECRET="$(random 32)"
export ZENTIK_OIDC_CLIENT_SECRET
export ZENTIK_PUBLIC_URL="http://127.0.0.1:$WEB_PORT"
export ZENTIK_TRACKER_URL="http://127.0.0.1:$API_PORT"
export PROVIDER_PORT
# Nothing of the development sign-in reaches these servers.
unset ZENTIK_DEV_SIGNIN ZENTIK_DEV_AUTH_SECRET ZENTIK_INSECURE_COOKIE ZENTIK_APPROVALS_URL

node web/e2e/oidc/provider.mjs >"$work/provider.log" 2>&1 &
pids+=($!)

(cd tracker && go build -o "$work/tracker" ./cmd/tracker)
ZENTIK_DATABASE_URL="$ZENTIK_TEST_DATABASE_URL" "$work/tracker" migrate

# The login a deployment gives the tracker: it can become zentik_app and
# nothing more. With ZENTIK_AUTH=oidc the tracker refuses to start on any
# stronger one. Its password is made here.
password="$(random 24)"
psql "$ZENTIK_TEST_DATABASE_URL" -q -v ON_ERROR_STOP=1 >/dev/null <<SQL
DROP ROLE IF EXISTS $login;
CREATE ROLE $login LOGIN NOINHERIT PASSWORD '$password' IN ROLE zentik_app;
SQL
rest="${ZENTIK_TEST_DATABASE_URL#*@}"
[ "$rest" != "$ZENTIK_TEST_DATABASE_URL" ] || { echo "ZENTIK_TEST_DATABASE_URL must name a login, as in postgres://user:password@host/db" >&2; exit 1; }

for _ in $(seq 1 50); do
  curl -fs "${ZENTIK_OIDC_ISSUER}.well-known/openid-configuration" >/dev/null && break
  sleep 0.1
done
ZENTIK_DATABASE_URL="postgres://$login:$password@$rest" ZENTIK_AUTH=oidc ZENTIK_LISTEN_ADDR="127.0.0.1:$API_PORT" \
  "$work/tracker" serve >"$work/tracker.log" 2>&1 &
pids+=($!)

cd web
[ -d node_modules ] || npm ci --no-audit --no-fund
if [ "${ZENTIK_E2E_SKIP_BUILD:-}" != "1" ] || [ ! -d .next ]; then
  npx next build >"$work/build.log" 2>&1 || { cat "$work/build.log"; exit 1; }
fi
node node_modules/next/dist/bin/next start -H 127.0.0.1 -p "$WEB_PORT" >"$work/web.log" 2>&1 &
pids+=($!)

up=""
for _ in $(seq 1 50); do
  if curl -fs "$ZENTIK_TRACKER_URL/healthz" >/dev/null && curl -fs -o /dev/null "$ZENTIK_PUBLIC_URL/sign-in"; then up=1; break; fi
  sleep 0.2
done
[ -n "$up" ] || { echo "the servers did not start"; echo "--- tracker log"; tail -20 "$work/tracker.log"; echo "--- web log"; tail -20 "$work/web.log"; exit 1; }

node --test --test-concurrency=1 "e2e/oidc/signin.spec.mjs" || { echo "--- provider log"; tail -20 "$work/provider.log"; echo "--- tracker log"; tail -20 "$work/tracker.log"; echo "--- web log"; tail -20 "$work/web.log"; exit 1; }
