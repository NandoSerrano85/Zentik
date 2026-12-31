#!/usr/bin/env bash
# Proves the images a deployment runs, together, behind https: the tracker,
# the web app and Keycloak in production mode, built from deploy/, with two
# databases and a proxy standing where a hosting platform's edge stands
# (deploy/local/compose.yaml). Then the same browser checks that
# scripts/e2e-keycloak.sh runs.
#
#   ./scripts/e2e-deploy.sh
#
# Needs Docker with compose, openssl, curl and Node with the web app's packages.
# Every password, secret and certificate is made here and lives as long as
# the run. Nothing is published beyond this machine.
#
# ZENTIK_DOCKER_BUILD_FLAGS is passed to each "docker build", for a machine
# that reaches the network through a proxy.
set -euo pipefail
cd "$(dirname "$0")/.."

for tool in docker openssl node curl; do
  command -v "$tool" >/dev/null || { echo "$tool is needed" >&2; exit 1; }
done
docker compose version >/dev/null 2>&1 || { echo "docker compose is needed" >&2; exit 1; }
export PORT="${ZENTIK_E2E_DEPLOY_PORT:-18443}"
if (exec 3<>"/dev/tcp/127.0.0.1/$PORT") 2>/dev/null; then
  echo "port $PORT is in use; set ZENTIK_E2E_DEPLOY_PORT" >&2
  exit 1
fi

work="$(mktemp -d)"
compose=(docker compose -f "$PWD/deploy/local/compose.yaml")
pids=()
cleanup() {
  for pid in "${pids[@]}"; do kill "$pid" 2>/dev/null || true; done
  docker rm -f zentik-e2e-deploy-dev zentik-e2e-deploy-early >/dev/null 2>&1 || true
  "${compose[@]}" down --volumes --remove-orphans >/dev/null 2>&1 || echo "could not stop the containers; see: docker compose -p zentik-e2e-deploy ps" >&2
  rm -rf "$work"
}
trap cleanup EXIT

random() { head -c "$1" /dev/urandom | od -An -tx1 | tr -d ' \n'; }
export DB_OWNER_PASSWORD="$(random 16)" ID_DB_PASSWORD="$(random 16)" DB_LOGIN_PASSWORD="$(random 16)"
export ID_ADMIN_PASSWORD="$(random 16)" OIDC_CLIENT_SECRET="$(random 32)"

# A certificate authority for this run, and one certificate for the three
# names. The tracker and the web app are told to trust the authority, as
# they trust the public ones on a deployment; nothing is told to skip the
# check.
export CERTS="$work/certs"
mkdir "$CERTS"
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 1 -subj "/CN=zentik e2e" \
  -addext "basicConstraints=critical,CA:TRUE" -addext "keyUsage=critical,keyCertSign" \
  -keyout "$work/ca.key" -out "$CERTS/ca.pem" 2>/dev/null
openssl req -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -subj "/CN=zentik.test" \
  -keyout "$CERTS/leaf.key" -out "$work/leaf.csr" 2>/dev/null
printf 'subjectAltName=DNS:zentik.test,DNS:api.zentik.test,DNS:id.zentik.test\nextendedKeyUsage=serverAuth\n' >"$work/leaf.ext"
openssl x509 -req -in "$work/leaf.csr" -CA "$CERTS/ca.pem" -CAkey "$work/ca.key" -CAcreateserial -days 1 \
  -extfile "$work/leaf.ext" -out "$CERTS/leaf.pem" 2>/dev/null
chmod 755 "$CERTS" && chmod 644 "$CERTS"/*

# shellcheck disable=SC2086
for image in tracker web keycloak; do
  docker build -q ${ZENTIK_DOCKER_BUILD_FLAGS:-} -f "deploy/$image/Dockerfile" -t "zentik-$image:e2e" . >"$work/build-$image.log" 2>&1 \
    || { echo "the $image image did not build"; tail -30 "$work/build-$image.log"; exit 1; }
done

# Keycloak's start script refuses settings that would make a realm that
# sends people to the wrong place. Each refusal is tried, with every other
# setting right, and must stop before Keycloak itself starts.
good=(-e ZENTIK_PUBLIC_URL=https://zentik.test -e ZENTIK_OIDC_CLIENT_ID=zentik-web -e "ZENTIK_OIDC_CLIENT_SECRET=$(random 32)"
  -e ZENTIK_OIDC_AUDIENCE=https://api.zentik.test/ -e KC_HOSTNAME=https://id.zentik.test -e KC_DB_URL=jdbc:postgresql://nowhere/none
  -e KC_DB_USERNAME=nobody -e "KC_DB_PASSWORD=$(random 16)") # made for these tries alone, and used nowhere
refused() { # the setting to spoil, what the refusal must say
  local said
  if said="$(docker run --rm --network none "${good[@]}" -e "$1" zentik-keycloak:e2e 2>&1)"; then
    echo "Keycloak started with $1"; exit 1
  fi
  case "$said" in
    "zentik keycloak: $2"*) ;;
    *) echo "with ${1%%=*} spoiled, Keycloak's start script said: $(echo "$said" | head -3)"; echo "wanted: zentik keycloak: $2"; exit 1 ;;
  esac
}
refused "ZENTIK_PUBLIC_URL=" "ZENTIK_PUBLIC_URL is not set"
refused "ZENTIK_PUBLIC_URL=http://zentik.test" "ZENTIK_PUBLIC_URL must be https"
refused "ZENTIK_PUBLIC_URL=https://zentik.test/" "ZENTIK_PUBLIC_URL must be https"
refused "ZENTIK_PUBLIC_URL=https://*.zentik.test" "ZENTIK_PUBLIC_URL must be https"
refused "ZENTIK_PUBLIC_URL=https://zentik.test/*" "ZENTIK_PUBLIC_URL must be https"
refused "ZENTIK_PUBLIC_URL=https://zentik.test https://elsewhere.test" "ZENTIK_PUBLIC_URL must be https"
refused "KC_HOSTNAME=" "KC_HOSTNAME is not set"
refused "KC_HOSTNAME=id.zentik.test" "KC_HOSTNAME must be this server's own public address"
refused "KC_HOSTNAME=http://id.zentik.test" "KC_HOSTNAME must be this server's own public address"
refused "KC_HOSTNAME=https://id.zentik.test/auth" "KC_HOSTNAME must be this server's own public address"
refused "ZENTIK_OIDC_CLIENT_ID=" "ZENTIK_OIDC_CLIENT_ID is not set"
refused 'ZENTIK_OIDC_CLIENT_ID=zentik"web' "ZENTIK_OIDC_CLIENT_ID may hold"
refused "ZENTIK_OIDC_CLIENT_SECRET=" "ZENTIK_OIDC_CLIENT_SECRET is not set"
refused "ZENTIK_OIDC_CLIENT_SECRET=0123456789abcdef0123456789abcde" "ZENTIK_OIDC_CLIENT_SECRET must be 32 characters or more"
refused 'ZENTIK_OIDC_CLIENT_SECRET=0123456789abcdef0123456789abcdef"' "ZENTIK_OIDC_CLIENT_SECRET may hold"
refused 'ZENTIK_OIDC_CLIENT_SECRET=${ZENTIK_PUBLIC_URL}0123456789abcdef0123456789abcdef' "ZENTIK_OIDC_CLIENT_SECRET may hold"
refused "ZENTIK_OIDC_AUDIENCE=" "ZENTIK_OIDC_AUDIENCE is not set"
refused 'ZENTIK_OIDC_AUDIENCE=https://api.zentik.test/","x":"' "ZENTIK_OIDC_AUDIENCE may hold"
refused "ZENTIK_OIDC_AUDIENCE=zentik-web" "ZENTIK_OIDC_AUDIENCE names Zentik's API"
refused "ZENTIK_KEYCLOAK_SSL=external" "ZENTIK_KEYCLOAK_SSL must be unset or"
refused "ZENTIK_PUBLIC_URL=http://127.0.0.1:3000" "ZENTIK_PUBLIC_URL must be https"
refused "KC_DB_URL=" "KC_DB_URL is not set"
refused "KC_DB_USERNAME=" "KC_DB_USERNAME is not set"
refused "KC_DB_PASSWORD=" "KC_DB_PASSWORD is not set"
# What Keycloak, Java or Keycloak's own script would read from a variable,
# beyond the settings named above, is refused by its name.
for setting in KC_HOSTNAME_STRICT=false KC_HOSTNAME_ADMIN=https://elsewhere.test KC_FEATURES=preview KC_LOG_LEVEL=debug \
  KC_PROXY_TRUSTED_ADDRESSES=0.0.0.0/0 KC_BOOTSTRAP_ADMIN_CLIENT_ID=another KC_DB_URL_PROPERTIES=?sslmode=disable KC_CONFIG_FILE=/tmp/other.conf \
  kc_hostname_strict=false kc.hostname-strict=false QUARKUS_HTTP_PORT=9999 KEYCLOAK_ADMIN=another \
  JAVA_OPTS=-Dkc.hostname-strict=false JAVA_OPTS_APPEND=-Dkc.hostname-strict=false JAVA_TOOL_OPTIONS=-Dkc.hostname-strict=false JAVA=/bin/true DEBUG=true; do
  refused "$setting" "${setting%%=*} is not a setting this image takes"
done
# And the image's own settings can be neither changed nor taken away.
for setting in KC_PROXY_HEADERS=forwarded KC_HTTP_ENABLED=false KC_HTTP_PORT=9999 KC_DB=dev-file KC_HEALTH_ENABLED=false KC_PROXY_HEADERS=; do
  refused "$setting" "${setting%%=*} is set by this image to"
done
# And with nothing spoiled it gets as far as Keycloak, which then fails for
# want of a database: the refusals above were the script's, not chance.
said="$(docker run --rm --network none "${good[@]}" zentik-keycloak:e2e 2>&1 || true)"
case "$said" in
  "zentik keycloak:"*) echo "Keycloak's start script refused good settings: $(echo "$said" | head -2)"; exit 1 ;;
esac

# An argument is refused too: it would be a setting the script never saw.
if said="$(docker run --rm --network none "${good[@]}" zentik-keycloak:e2e --hostname-strict=false 2>&1)"; then
  echo "Keycloak started with an argument"; exit 1
fi
case "$said" in
  "zentik keycloak: this image takes no arguments"*) ;;
  *) echo "given an argument, Keycloak's start script said: $(echo "$said" | head -3)"; exit 1 ;;
esac

# None of the images runs as root: each names a user, and not root. The
# image is asked what it is set to run as, so this needs nothing inside it.
for image in tracker web keycloak; do
  user="$(docker image inspect --format '{{.Config.User}}' "zentik-$image:e2e")" || { echo "could not read who the $image image runs as"; exit 1; }
  case "$user" in
    ""|0|0:*|root|root:*) echo "the $image image runs as root (its user is \"$user\")"; exit 1 ;;
  esac
done

logs() { for s in prepare keycloak tracker web proxy; do echo "--- $s"; "${compose[@]}" logs --no-log-prefix --tail 25 "$s" 2>&1 | grep -v " INFO " | cut -c1-400; done; }
"${compose[@]}" up -d --wait --quiet-pull >"$work/up.log" 2>&1 || { echo "the stack did not come up"; tail -15 "$work/up.log"; logs; exit 1; }

# Development sign-in, which believes whoever holds one shared secret, is
# not in the tracker's image: there is no setting that turns it on, not even
# listening to its own machine only, which is what the tracker asks of a
# development build. A database it can reach is given, so that nothing else
# stops it. A tracker that did start would serve until stopped, so it is
# given 30 seconds and a name to be stopped by.
for listen in 0.0.0.0:8080 127.0.0.1:8080; do
  said="$(timeout 30 "${compose[@]}" run --rm --no-deps -T --name zentik-e2e-deploy-dev -e ZENTIK_AUTH=dev -e "ZENTIK_LISTEN_ADDR=$listen" -e "ZENTIK_DEV_AUTH_SECRET=$(random 32)" tracker 2>&1)" && started=1 || started=$?
  case "$started:$said" in
    1:*"this build has no development sign-in"*) ;;
    *) docker rm -f zentik-e2e-deploy-dev >/dev/null 2>&1 || true
       echo "the tracker's image, given development sign-in on $listen, did not refuse to start. It said: $(echo "$said" | tail -3)"; exit 1 ;;
  esac
done
# Given the owner's address, or the password prepare gives the login, the
# tracker's image refuses to serve: those are for prepare alone.
for held in "ZENTIK_MIGRATE_DATABASE_URL=postgres://nobody@nowhere/none" "ZENTIK_LOGIN_PASSWORD=$(random 32)"; do
  said="$(timeout 30 "${compose[@]}" run --rm --no-deps -T --name zentik-e2e-deploy-dev -e "$held" tracker 2>&1)" && started=1 || started=$?
  case "$started:$said" in
    1:*"${held%%=*} is set, and it is for prepare alone"*) ;;
    *) docker rm -f zentik-e2e-deploy-dev >/dev/null 2>&1 || true
       echo "the tracker's image, given ${held%%=*}, did not refuse to serve. It said: $(echo "$said" | tail -3)"; exit 1 ;;
  esac
done
# And neither is among what the tracker that serves was given here. What
# it holds is read first, and must be read: an empty answer proves nothing.
held="$("${compose[@]}" exec -T tracker env)" || { echo "could not read what the serving tracker holds"; exit 1; }
case "$held" in *ZENTIK_DATABASE_URL=*) ;; *) echo "what the serving tracker holds was not read"; exit 1 ;; esac
case "$held" in
  *ZENTIK_MIGRATE_DATABASE_URL*|*ZENTIK_LOGIN_PASSWORD*|*"$DB_OWNER_PASSWORD"*) echo "the serving tracker holds what is the database owner's"; exit 1 ;;
esac

# A tracker that starts before prepare has applied a migration it needs
# serves nothing, and starts by itself once prepare has. The database is
# made to look one migration behind; prepare then puts that right.
"${compose[@]}" exec -T db psql -qU postgres -c "COMMENT ON TABLE schema_migrations IS 'migrations/0001_init.sql'" || { echo "could not make the database look older"; exit 1; }
"${compose[@]}" run -d --no-deps --name zentik-e2e-deploy-early tracker >/dev/null 2>&1 || { echo "could not start a tracker early"; exit 1; }
early() { # what its log must come to say
  for _ in $(seq 40); do
    case "$(docker logs zentik-e2e-deploy-early 2>&1)" in *"$1"*) return 0 ;; esac
    sleep 0.5
  done
  echo "the tracker that started early never said \"$1\". It said:"; docker logs --tail 5 zentik-e2e-deploy-early 2>&1; return 1
}
early "prepare has not applied a migration this tracker needs" || exit 1
sleep 2
case "$(docker logs zentik-e2e-deploy-early 2>&1)" in *'"listening"'*) echo "the tracker served before its migration was there"; exit 1 ;; esac
"${compose[@]}" run --rm --no-deps -T prepare >/dev/null 2>&1 || { echo "prepare did not run a second time"; exit 1; }
early '"listening"' || exit 1
docker rm -f zentik-e2e-deploy-early >/dev/null

# Keycloak runs with the settings start.sh let through and nothing else.
# (Its first process is Keycloak's own script, after start.sh.)
runs_with="$("${compose[@]}" exec -T keycloak bash -c 'tr "\0" "\n" </proc/1/environ | cut -d= -f1 | sort | tr "\n" " "')" || { echo "could not read what Keycloak runs with"; exit 1; }
[ "$runs_with" = "HOME HOSTNAME KC_BOOTSTRAP_ADMIN_PASSWORD KC_BOOTSTRAP_ADMIN_USERNAME KC_DB KC_DB_PASSWORD KC_DB_URL KC_DB_USERNAME KC_HEALTH_ENABLED KC_HOSTNAME KC_HTTP_ENABLED KC_HTTP_PORT KC_PROXY_HEADERS KC_RUN_IN_CONTAINER LANG PATH PWD ZENTIK_OIDC_AUDIENCE ZENTIK_OIDC_CLIENT_ID ZENTIK_OIDC_CLIENT_SECRET ZENTIK_PUBLIC_URL " ] \
  || { echo "Keycloak runs with other settings than the ones it may have: $runs_with"; exit 1; }

# One person, and a second application let ask for tokens for the same
# API: the same two that scripts/e2e-keycloak.sh makes. No password the
# stack runs on is an argument of a command: each goes in by the
# environment. (The secrets in the tries above are made up for one try.)
kc() { "${compose[@]}" exec -T "$@"; }
KC_CLI_PASSWORD="$ID_ADMIN_PASSWORD" kc -e KC_CLI_PASSWORD keycloak /opt/keycloak/bin/kcadm.sh config credentials \
  --server http://127.0.0.1:8080 --realm master --user admin --config /tmp/kcadm.config >>"$work/kcadm.log" 2>&1 \
  || { echo "could not sign in to Keycloak as its administrator"; tail -5 "$work/kcadm.log"; exit 1; }

# Keycloak believes the proxy about who is calling, and nobody else. The
# administrator signs in through the proxy, claiming an address in the
# header the proxy writes. Keycloak must record neither the claim nor the
# proxy's own address, which is what it records when it does not read the
# header. (127.0.0.1 is the sign-in just above, made inside.)
printf 'grant_type=password&client_id=admin-cli&username=admin&password=%s' "$ID_ADMIN_PASSWORD" \
  | curl -sSf --noproxy '*' --cacert "$CERTS/ca.pem" --resolve "id.zentik.test:$PORT:127.0.0.1" -H "X-Forwarded-For: 203.0.113.9" \
      --data @- -o /dev/null "https://id.zentik.test:$PORT/realms/master/protocol/openid-connect/token" \
  || { echo "the administrator could not sign in through the proxy"; exit 1; }
recorded="$(kc keycloak bash -c '
  kcadm() { /opt/keycloak/bin/kcadm.sh "$@" --config /tmp/kcadm.config; }
  admin="$(kcadm get users -r master -q exact=true -q username=admin --fields id --format csv --noquotes)"
  kcadm get "users/$admin/sessions" -r master --fields ipAddress --format csv --noquotes' | tr -d '\r' | grep -vx 127.0.0.1 | sort -u)" || true
proxy_is="$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$("${compose[@]}" ps -q proxy)")"
case "$proxy_is:$recorded" in
  :*|*:) echo "could not read who Keycloak says signed in, or the proxy's address"; exit 1 ;;
  *:203.0.113.9|*:*[!0-9.a-f:]*) echo "Keycloak recorded an address the caller made up, or more than one: $recorded"; exit 1 ;;
esac
[ "$recorded" != "$proxy_is" ] || { echo "Keycloak recorded the proxy's address as the caller's: it does not read the header the proxy writes"; exit 1; }
export ZENTIK_E2E_KC_PASSWORD="$(random 12)" ZENTIK_E2E_KC_NEW_PASSWORD="$(random 12)"
export ZENTIK_E2E_KC_OTHER_ID="another-application" ZENTIK_E2E_KC_OTHER_SECRET="$(random 32)"
export ZENTIK_OIDC_AUDIENCE="https://api.zentik.test/"
SHORT="$(random 5)a" kc -e SHORT -e ZENTIK_E2E_KC_PASSWORD -e ZENTIK_E2E_KC_NEW_PASSWORD -e ZENTIK_E2E_KC_OTHER_ID -e ZENTIK_E2E_KC_OTHER_SECRET -e ZENTIK_OIDC_AUDIENCE keycloak bash -c '
  set -e
  kcadm() { /opt/keycloak/bin/kcadm.sh "$@" --config /tmp/kcadm.config; }
  kcadm create users -r zentik -s username=ana -s enabled=true -s firstName=Ana -s lastName=Reyes -s email=ana@example.com -s emailVerified=true
  ana="$(kcadm get users -r zentik -q exact=true -q username=ana --fields id --format csv --noquotes)"
  printf "{\"type\":\"password\",\"temporary\":false,\"value\":\"%s\"}" "$SHORT" >/tmp/short.json
  if kcadm update "users/$ana/reset-password" -r zentik -n -f /tmp/short.json; then echo "Keycloak took a password of 11 characters"; exit 1; fi
  printf "{\"type\":\"password\",\"temporary\":false,\"value\":\"%s\"}" "$ZENTIK_E2E_KC_PASSWORD" >/tmp/password.json
  kcadm update "users/$ana/reset-password" -r zentik -n -f /tmp/password.json
  kcadm create users -r zentik -s username=ben -s enabled=true -s firstName=Ben -s lastName=Ito -s email=ben@example.com -s emailVerified=true -s "requiredActions=[\"CONFIGURE_TOTP\"]"
  ben="$(kcadm get users -r zentik -q exact=true -q username=ben --fields id --format csv --noquotes)"
  printf "{\"type\":\"password\",\"temporary\":true,\"value\":\"%s\"}" "$ZENTIK_E2E_KC_NEW_PASSWORD" >/tmp/new.json
  kcadm update "users/$ben/reset-password" -r zentik -n -f /tmp/new.json
  kcadm create users -r zentik -s username=cal -s enabled=true
  cal="$(kcadm get users -r zentik -q exact=true -q username=cal --fields id --format csv --noquotes)"
  kcadm update "users/$cal/reset-password" -r zentik -n -f /tmp/new.json
  printf "{\"clientId\":\"%s\",\"protocol\":\"openid-connect\",\"enabled\":true,\"publicClient\":false,\"secret\":\"%s\",\"standardFlowEnabled\":false,\"serviceAccountsEnabled\":true,\"protocolMappers\":[{\"name\":\"api\",\"protocol\":\"openid-connect\",\"protocolMapper\":\"oidc-audience-mapper\",\"config\":{\"included.custom.audience\":\"%s\",\"access.token.claim\":\"true\"}}]}" \
    "$ZENTIK_E2E_KC_OTHER_ID" "$ZENTIK_E2E_KC_OTHER_SECRET" "$ZENTIK_OIDC_AUDIENCE" >/tmp/other.json
  kcadm create clients -r zentik -f /tmp/other.json
  rm -f /tmp/short.json /tmp/password.json /tmp/new.json /tmp/other.json' >>"$work/kcadm.log" 2>&1 \
  || { echo "could not set up the person and the second application"; tail -8 "$work/kcadm.log"; exit 1; }

"${compose[@]}" logs --no-log-prefix -f tracker >"$work/tracker.log" 2>&1 &
pids+=($!)

export ZENTIK_PUBLIC_URL="https://zentik.test:$PORT" ZENTIK_TRACKER_URL="https://api.zentik.test:$PORT"
export ZENTIK_OIDC_ISSUER="https://id.zentik.test:$PORT/realms/zentik" ZENTIK_OIDC_CLIENT_ID="zentik-web" ZENTIK_OIDC_CLIENT_SECRET="$OIDC_CLIENT_SECRET"
# The three names are this machine, for the browser and for the checks'
# own requests, and both are told which authority signed the certificate.
export ZENTIK_E2E_ALL_NAMES_ARE="127.0.0.1" NODE_EXTRA_CA_CERTS="$CERTS/ca.pem"
cd web
[ -d node_modules ] || npm ci --no-audit --no-fund
ZENTIK_E2E_TRACKER_LOG="$work/tracker.log" node --test --test-concurrency=1 "e2e/keycloak/signin.spec.mjs" || { cd ..; logs; exit 1; }
