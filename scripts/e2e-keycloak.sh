#!/usr/bin/env bash
# Proves sign-in against a real provider that nobody here wrote: Keycloak,
# set up from deploy/keycloak/zentik-realm.json exactly as a deployment sets
# it up. The tracker is started as a deployment starts it (ZENTIK_AUTH=oidc,
# a database login that owns nothing), with the built web app and a browser.
#
#   export ZENTIK_TEST_DATABASE_URL='postgres://postgres:postgres@127.0.0.1:5432/zentik_test?sslmode=disable'
#   export KEYCLOAK_HOME=/path/to/keycloak-26.x     # unpacked; needs Java 21
#   ./scripts/e2e-keycloak.sh
#
# Nothing is written into KEYCLOAK_HOME: Keycloak runs from a folder made
# for this run, with its database in memory. Every password and secret is
# made here and lives only as long as the run.
#
# ZENTIK_E2E_SKIP_BUILD=1 uses the web app as scripts/e2e.sh last built it.
set -euo pipefail
cd "$(dirname "$0")/.."

: "${ZENTIK_TEST_DATABASE_URL:?set ZENTIK_TEST_DATABASE_URL to a PostgreSQL 16 database for tests}"
: "${KEYCLOAK_HOME:?set KEYCLOAK_HOME to an unpacked Keycloak (keycloak.org/downloads)}"
[ -x "$KEYCLOAK_HOME/bin/kc.sh" ] || { echo "KEYCLOAK_HOME has no bin/kc.sh" >&2; exit 1; }
command -v psql >/dev/null || { echo "psql is needed to make the tracker's database login" >&2; exit 1; }
command -v java >/dev/null || { echo "Keycloak needs Java" >&2; exit 1; }
API_PORT="${ZENTIK_E2E_KC_API_PORT:-18380}"
WEB_PORT="${ZENTIK_E2E_KC_WEB_PORT:-13300}"
PROVIDER_PORT="${ZENTIK_E2E_KC_PROVIDER_PORT:-18390}"

work="$(mktemp -d)"
pids=()
login="zentik_e2e_kc_login"
cleanup() {
  for pid in "${pids[@]}"; do kill "$pid" 2>/dev/null || true; done
  for pid in "${pids[@]}"; do wait "$pid" 2>/dev/null || true; done
  psql "$ZENTIK_TEST_DATABASE_URL" -q -c "DROP ROLE IF EXISTS $login" >/dev/null 2>&1 || echo "could not remove the database login $login" >&2
  rm -rf "$work"
}
trap cleanup EXIT

for port in "$API_PORT" "$WEB_PORT" "$PROVIDER_PORT"; do
  if (exec 3<>"/dev/tcp/127.0.0.1/$port") 2>/dev/null; then
    echo "port $port is in use; set ZENTIK_E2E_KC_API_PORT, ZENTIK_E2E_KC_WEB_PORT or ZENTIK_E2E_KC_PROVIDER_PORT" >&2
    exit 1
  fi
done

random() { head -c "$1" /dev/urandom | od -An -tx1 | tr -d ' \n'; }

export ZENTIK_OIDC_ISSUER="http://127.0.0.1:$PROVIDER_PORT/realms/zentik"
export ZENTIK_OIDC_AUDIENCE="https://zentik.example.com/api"
export ZENTIK_OIDC_CLIENT_ID="zentik-web"
ZENTIK_OIDC_CLIENT_SECRET="$(random 32)"
export ZENTIK_OIDC_CLIENT_SECRET
export ZENTIK_PUBLIC_URL="http://127.0.0.1:$WEB_PORT"
export ZENTIK_TRACKER_URL="http://127.0.0.1:$API_PORT"
unset ZENTIK_DEV_SIGNIN ZENTIK_DEV_AUTH_SECRET ZENTIK_INSECURE_COOKIE ZENTIK_APPROVALS_URL

# Keycloak, from a folder of its own that points at the one given. Its
# start script finds its home from where the script itself really is, so
# that part is copied and the rest is linked.
kc="$work/keycloak"
mkdir -p "$kc/data/import"
cp -R "$KEYCLOAK_HOME/bin" "$kc/bin"
for part in lib conf providers themes; do ln -s "$(cd "$KEYCLOAK_HOME" && pwd)/$part" "$kc/$part"; done
cp deploy/keycloak/zentik-realm.json "$kc/data/import/"
admin_password="$(random 16)"
KC_BOOTSTRAP_ADMIN_USERNAME=admin KC_BOOTSTRAP_ADMIN_PASSWORD="$admin_password" \
  "$kc/bin/kc.sh" start-dev --db dev-mem --import-realm --http-host 127.0.0.1 --http-port "$PROVIDER_PORT" >"$work/keycloak.log" 2>&1 &
pids+=($!)

(cd tracker && go build -o "$work/tracker" ./cmd/tracker)
ZENTIK_DATABASE_URL="$ZENTIK_TEST_DATABASE_URL" "$work/tracker" migrate
password="$(random 24)"
psql "$ZENTIK_TEST_DATABASE_URL" -q -v ON_ERROR_STOP=1 >/dev/null <<SQL
DROP ROLE IF EXISTS $login;
CREATE ROLE $login LOGIN NOINHERIT PASSWORD '$password' IN ROLE zentik_app;
SQL
rest="${ZENTIK_TEST_DATABASE_URL#*@}"
[ "$rest" != "$ZENTIK_TEST_DATABASE_URL" ] || { echo "ZENTIK_TEST_DATABASE_URL must name a login, as in postgres://user:password@host/db" >&2; exit 1; }

up=""
for _ in $(seq 1 120); do
  if curl -fs "$ZENTIK_OIDC_ISSUER/.well-known/openid-configuration" >/dev/null; then up=1; break; fi
  sleep 1
done
[ -n "$up" ] || { echo "Keycloak did not start, or did not import the realm"; tail -30 "$work/keycloak.log"; exit 1; }
# The realm must be the one in this repository, read from this run's own
# folder, and not one some other Keycloak folder happened to hold.
grep -q "Importing from directory $kc/" "$work/keycloak.log" || { echo "Keycloak did not import from $kc"; grep -i "import" "$work/keycloak.log"; exit 1; }

# One person, and a second application with a login of its own that is let
# ask for tokens for the same API. The second is the test of the tracker's
# rule that only the web app's tokens are taken.
admin() { "$kc/bin/kcadm.sh" "$@" --config "$work/kcadm.config" >>"$work/kcadm.log" 2>&1 || { tail -5 "$work/kcadm.log"; return 1; }; }
admin config credentials --server "http://127.0.0.1:$PROVIDER_PORT" --realm master --user admin --password "$admin_password"
ZENTIK_E2E_KC_PASSWORD="$(random 12)"
export ZENTIK_E2E_KC_PASSWORD
admin create users -r zentik -s username=ana -s enabled=true -s firstName=Ana -s lastName=Reyes -s email=ana@example.com -s emailVerified=true
admin set-password -r zentik --username ana --new-password "$ZENTIK_E2E_KC_PASSWORD"
export ZENTIK_E2E_KC_OTHER_ID="another-application"
ZENTIK_E2E_KC_OTHER_SECRET="$(random 32)"
export ZENTIK_E2E_KC_OTHER_SECRET
cat >"$work/other.json" <<JSON
{ "clientId": "$ZENTIK_E2E_KC_OTHER_ID", "protocol": "openid-connect", "enabled": true, "publicClient": false,
  "secret": "$ZENTIK_E2E_KC_OTHER_SECRET", "standardFlowEnabled": false, "serviceAccountsEnabled": true,
  "protocolMappers": [{ "name": "api", "protocol": "openid-connect", "protocolMapper": "oidc-audience-mapper",
    "config": { "included.custom.audience": "$ZENTIK_OIDC_AUDIENCE", "access.token.claim": "true" } }] }
JSON
admin create clients -r zentik -f "$work/other.json"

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

ZENTIK_E2E_TRACKER_LOG="$work/tracker.log" node --test --test-concurrency=1 "e2e/keycloak/signin.spec.mjs" || { echo "--- keycloak log"; grep -v " INFO " "$work/keycloak.log" | tail -20; echo "--- tracker log"; tail -20 "$work/tracker.log"; echo "--- web log"; tail -20 "$work/web.log"; exit 1; }
