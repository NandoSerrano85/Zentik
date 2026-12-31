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
# Nothing is written into KEYCLOAK_HOME: Keycloak is copied to a folder
# made for this run, and runs there with its database in memory. Every
# password and secret is made here, lives only as long as the run, and is
# given to a program in a file or its environment, never as an argument
# others on this machine could read.
#
# ZENTIK_E2E_SKIP_BUILD=1 uses the web app as scripts/e2e.sh last built it.
set -euo pipefail
cd "$(dirname "$0")/.."

: "${ZENTIK_TEST_DATABASE_URL:?set ZENTIK_TEST_DATABASE_URL to a PostgreSQL database for tests, 16 or newer}"
: "${KEYCLOAK_HOME:?set KEYCLOAK_HOME to an unpacked Keycloak (keycloak.org/downloads)}"
[ -x "$KEYCLOAK_HOME/bin/kc.sh" ] || { echo "KEYCLOAK_HOME has no bin/kc.sh" >&2; exit 1; }
command -v psql >/dev/null || { echo "psql is needed to make the tracker's database login" >&2; exit 1; }
command -v unzip >/dev/null || { echo "unzip is needed to read Keycloak's own messages" >&2; exit 1; }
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
# Plain http, which Keycloak allows the realm only from this machine and
# only when told to.
export ZENTIK_KEYCLOAK_SSL="external"

# Keycloak writes four of these settings into the realm as it imports it,
# and would import a missing or malformed one without a word. The check
# that stops that is tried first: each setting spoiled in turn, with every
# other one right.
refused() { # the setting to spoil, what the refusal must say
  local said
  if said="$(env "$1" deploy/keycloak/check-settings.sh 2>&1)"; then
    echo "check-settings.sh accepted $1"; exit 1
  fi
  [ "${said#"zentik keycloak: $2"}" != "$said" ] || { echo "with ${1%%=*} spoiled, check-settings.sh said: $said"; echo "wanted: zentik keycloak: $2"; exit 1; }
}
refused "ZENTIK_OIDC_CLIENT_SECRET=" "ZENTIK_OIDC_CLIENT_SECRET is not set"
refused "ZENTIK_OIDC_CLIENT_SECRET=0123456789abcdef0123456789abcde" "ZENTIK_OIDC_CLIENT_SECRET must be 32 characters or more"
refused 'ZENTIK_OIDC_CLIENT_SECRET=0123456789abcdef0123456789abcdef"' "ZENTIK_OIDC_CLIENT_SECRET may hold"
refused 'ZENTIK_OIDC_CLIENT_SECRET=${ZENTIK_PUBLIC_URL}0123456789abcdef0123456789abcdef' "ZENTIK_OIDC_CLIENT_SECRET may hold"
refused "ZENTIK_PUBLIC_URL=" "ZENTIK_PUBLIC_URL is not set"
refused "ZENTIK_PUBLIC_URL=http://zentik.example.com" "ZENTIK_KEYCLOAK_SSL=external is for trying Keycloak on this machine"
refused "ZENTIK_PUBLIC_URL=https://zentik.example.com" "ZENTIK_KEYCLOAK_SSL=external is for trying Keycloak on this machine"
refused "ZENTIK_PUBLIC_URL=http://127.0.0.1:3000/" "ZENTIK_KEYCLOAK_SSL=external is for trying Keycloak on this machine"
refused "ZENTIK_PUBLIC_URL=http://127.0.0.1:3000/*" "ZENTIK_KEYCLOAK_SSL=external is for trying Keycloak on this machine"
refused "ZENTIK_PUBLIC_URL=http://127.0.0.1.example.com" "ZENTIK_KEYCLOAK_SSL=external is for trying Keycloak on this machine"
refused "ZENTIK_KEYCLOAK_SSL=none" "ZENTIK_KEYCLOAK_SSL is"
refused "ZENTIK_KEYCLOAK_SSL=all" "ZENTIK_PUBLIC_URL must be https"
refused "ZENTIK_KEYCLOAK_SSL=" "ZENTIK_PUBLIC_URL must be https"
refused "ZENTIK_OIDC_CLIENT_ID=" "ZENTIK_OIDC_CLIENT_ID is not set"
refused 'ZENTIK_OIDC_CLIENT_ID=zentik"web' "ZENTIK_OIDC_CLIENT_ID may hold"
refused "ZENTIK_OIDC_AUDIENCE=" "ZENTIK_OIDC_AUDIENCE is not set"
refused 'ZENTIK_OIDC_AUDIENCE=https://zentik.example.com/api","x":"' "ZENTIK_OIDC_AUDIENCE may hold"
refused "ZENTIK_OIDC_AUDIENCE=$ZENTIK_OIDC_CLIENT_ID" "ZENTIK_OIDC_AUDIENCE names Zentik's API"
# For a deployment, where plain http is refused whatever the address.
for url in "http://zentik.example.com" "https://zentik.example.com/" "https://*.example.com" "https://zentik.example.com/*" "https://zentik.example.com https://elsewhere.example.com" "http://127.0.0.1:3000"; do
  said="$(env ZENTIK_KEYCLOAK_SSL=all "ZENTIK_PUBLIC_URL=$url" deploy/keycloak/check-settings.sh 2>&1)" && { echo "check-settings.sh accepted $url for a deployment"; exit 1; }
  [ "${said#"zentik keycloak: ZENTIK_PUBLIC_URL must be https"}" != "$said" ] || { echo "for $url, check-settings.sh said: $said"; exit 1; }
done
env ZENTIK_KEYCLOAK_SSL=all ZENTIK_PUBLIC_URL=https://zentik.example.com deploy/keycloak/check-settings.sh
env -u ZENTIK_KEYCLOAK_SSL ZENTIK_PUBLIC_URL=https://zentik.example.com:8443 deploy/keycloak/check-settings.sh
deploy/keycloak/check-settings.sh

# Keycloak, copied whole to a folder of its own: it rewrites files under
# its lib folder as it starts, and the one given must stay as it was.
kc="$work/keycloak"
mkdir -p "$kc/data/import"
for part in bin lib conf providers themes; do cp -R "$KEYCLOAK_HOME/$part" "$kc/$part"; done
cp deploy/keycloak/zentik-realm.json "$kc/data/import/"
cp -R deploy/keycloak/theme/zentik "$kc/themes/zentik"
# Keycloak gives some reasons for a refusal the same words as a wrong password
# or a wrong code, so that nobody learns which accounts exist or are locked.
# Zentik's wording must keep every one of those the same, one that a later
# Keycloak adds included, and must not reword a message that is not there.
unzip -p "$kc"/lib/lib/main/org.keycloak.keycloak-themes-[0-9]*.jar theme/base/login/messages/messages_en.properties >"$work/keycloak-words"
node - "$work/keycloak-words" deploy/keycloak/theme/zentik/login/messages/messages_en.properties <<'JS'
const { readFileSync } = require("node:fs");
const [theirs, ours] = process.argv.slice(2).map((path) => new Map(readFileSync(path, "utf8").split("\n").filter((l) => /^[^#\s][^=]*=/.test(l)).map((l) => [l.slice(0, l.indexOf("=")).trim(), l.slice(l.indexOf("=") + 1).trim()])));
const wrong = [...ours.keys()].filter((key) => !theirs.has(key)).map((key) => `${key} is not one of Keycloak's messages`);
for (const refusal of ["invalidUserMessage", "invalidTotpMessage"]) {
  const same = [...theirs.keys()].filter((key) => theirs.get(key) === theirs.get(refusal));
  if (same.length < 3) wrong.push(`only ${same.length} messages were found that read as ${refusal}`);
  for (const key of same) if (ours.get(key) !== ours.get(refusal)) wrong.push(`${key} no longer reads as ${refusal}`);
}
if (wrong.length) { console.error(wrong.join("\n")); process.exit(1); }
JS
admin_password="$(random 16)"
# Keycloak is given what it needs and not the test database's address.
env -u ZENTIK_TEST_DATABASE_URL KC_BOOTSTRAP_ADMIN_USERNAME=admin KC_BOOTSTRAP_ADMIN_PASSWORD="$admin_password" \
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
kcadm() { "$kc/bin/kcadm.sh" "$@" --config "$work/kcadm.config"; }
admin() { kcadm "$@" >>"$work/kcadm.log" 2>&1 || { tail -5 "$work/kcadm.log"; return 1; }; }
KC_CLI_PASSWORD="$admin_password" admin config credentials --server "http://127.0.0.1:$PROVIDER_PORT" --realm master --user admin
ZENTIK_E2E_KC_PASSWORD="$(random 12)"
export ZENTIK_E2E_KC_PASSWORD
admin create users -r zentik -s username=ana -s enabled=true -s firstName=Ana -s lastName=Reyes -s email=ana@example.com -s emailVerified=true
ana="$(kcadm get users -r zentik -q exact=true -q username=ana --fields id --format csv --noquotes 2>>"$work/kcadm.log")"
# The realm's rule for passwords holds: one of 11 characters is refused.
printf '{"type":"password","temporary":false,"value":"%s"}' "$(random 5)a" >"$work/short.json"
if kcadm update "users/$ana/reset-password" -r zentik -n -f "$work/short.json" >>"$work/kcadm.log" 2>&1; then
  echo "Keycloak took a password of 11 characters"; exit 1
fi
printf '{"type":"password","temporary":false,"value":"%s"}' "$ZENTIK_E2E_KC_PASSWORD" >"$work/password.json"
admin update "users/$ana/reset-password" -r zentik -n -f "$work/password.json"
# And one who has just been added: a password somebody else chose, which
# they must change, and a second factor to set up.
ZENTIK_E2E_KC_NEW_PASSWORD="$(random 12)"
export ZENTIK_E2E_KC_NEW_PASSWORD
admin create users -r zentik -s username=ben -s enabled=true -s firstName=Ben -s lastName=Ito -s email=ben@example.com -s emailVerified=true -s 'requiredActions=["CONFIGURE_TOTP"]'
ben="$(kcadm get users -r zentik -q exact=true -q username=ben --fields id --format csv --noquotes 2>>"$work/kcadm.log")"
printf '{"type":"password","temporary":true,"value":"%s"}' "$ZENTIK_E2E_KC_NEW_PASSWORD" >"$work/new.json"
admin update "users/$ben/reset-password" -r zentik -n -f "$work/new.json"
# And one of whom only a username was given.
admin create users -r zentik -s username=cal -s enabled=true
cal="$(kcadm get users -r zentik -q exact=true -q username=cal --fields id --format csv --noquotes 2>>"$work/kcadm.log")"
admin update "users/$cal/reset-password" -r zentik -n -f "$work/new.json"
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

# The tracker has no use for the client secret, and is not given it.
env -u ZENTIK_OIDC_CLIENT_SECRET -u ZENTIK_E2E_KC_PASSWORD -u ZENTIK_E2E_KC_NEW_PASSWORD -u ZENTIK_E2E_KC_OTHER_SECRET -u ZENTIK_TEST_DATABASE_URL \
  ZENTIK_DATABASE_URL="postgres://$login:$password@$rest" ZENTIK_AUTH=oidc ZENTIK_LISTEN_ADDR="127.0.0.1:$API_PORT" \
  "$work/tracker" serve >"$work/tracker.log" 2>&1 &
pids+=($!)

cd web
[ -d node_modules ] || npm ci --no-audit --no-fund
if [ "${ZENTIK_E2E_SKIP_BUILD:-}" != "1" ] || [ ! -d .next ]; then
  npx next build >"$work/build.log" 2>&1 || { cat "$work/build.log"; exit 1; }
fi
env -u ZENTIK_TEST_DATABASE_URL -u ZENTIK_E2E_KC_PASSWORD -u ZENTIK_E2E_KC_NEW_PASSWORD -u ZENTIK_E2E_KC_OTHER_SECRET \
  node node_modules/next/dist/bin/next start -H 127.0.0.1 -p "$WEB_PORT" >"$work/web.log" 2>&1 &
pids+=($!)

up=""
for _ in $(seq 1 50); do
  if curl -fs "$ZENTIK_TRACKER_URL/healthz" >/dev/null && curl -fs -o /dev/null "$ZENTIK_PUBLIC_URL/sign-in"; then up=1; break; fi
  sleep 0.2
done
[ -n "$up" ] || { echo "the servers did not start"; echo "--- tracker log"; tail -20 "$work/tracker.log"; echo "--- web log"; tail -20 "$work/web.log"; exit 1; }

ZENTIK_E2E_TRACKER_LOG="$work/tracker.log" node --test --test-concurrency=1 "e2e/keycloak/signin.spec.mjs" || { echo "--- keycloak log"; grep -v " INFO " "$work/keycloak.log" | tail -20; echo "--- tracker log"; tail -20 "$work/tracker.log"; echo "--- web log"; tail -20 "$work/web.log"; exit 1; }
