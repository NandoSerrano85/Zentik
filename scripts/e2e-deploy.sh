#!/usr/bin/env bash
# Proves the images a deployment runs, together, behind https: the tracker
# and the web app, built from deploy/, with a database and a proxy standing
# where a hosting platform's edge stands (deploy/local/compose.yaml). Then
# the same browser checks that scripts/e2e-passkey.sh runs.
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
export DB_OWNER_PASSWORD="$(random 16)" DB_LOGIN_PASSWORD="$(random 16)"

# A certificate authority for this run, and one certificate for the two
# names. The web app is told to trust the authority, as it trusts the public
# ones on a deployment; it is not told to skip the check.
export CERTS="$work/certs"
mkdir "$CERTS"
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 1 -subj "/CN=zentik e2e" \
  -addext "basicConstraints=critical,CA:TRUE" -addext "keyUsage=critical,keyCertSign" \
  -keyout "$work/ca.key" -out "$CERTS/ca.pem" 2>/dev/null
openssl req -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -subj "/CN=zentik.test" \
  -keyout "$CERTS/leaf.key" -out "$work/leaf.csr" 2>/dev/null
printf 'subjectAltName=DNS:zentik.test,DNS:api.zentik.test\nextendedKeyUsage=serverAuth\n' >"$work/leaf.ext"
openssl x509 -req -in "$work/leaf.csr" -CA "$CERTS/ca.pem" -CAkey "$work/ca.key" -CAcreateserial -days 1 \
  -extfile "$work/leaf.ext" -out "$CERTS/leaf.pem" 2>/dev/null
chmod 755 "$CERTS" && chmod 644 "$CERTS"/*

# shellcheck disable=SC2086
for image in tracker web; do
  docker build -q ${ZENTIK_DOCKER_BUILD_FLAGS:-} -f "deploy/$image/Dockerfile" -t "zentik-$image:e2e" . >"$work/build-$image.log" 2>&1 \
    || { echo "the $image image did not build"; tail -30 "$work/build-$image.log"; exit 1; }
done

# None of the images runs as root: each names a user, and not root. The
# image is asked what it is set to run as, so this needs nothing inside it.
for image in tracker web; do
  user="$(docker image inspect --format '{{.Config.User}}' "zentik-$image:e2e")" || { echo "could not read who the $image image runs as"; exit 1; }
  case "$user" in
    ""|0|0:*|root|root:*) echo "the $image image runs as root (its user is \"$user\")"; exit 1 ;;
  esac
done

logs() { for s in prepare tracker web proxy; do echo "--- $s"; "${compose[@]}" logs --no-log-prefix --tail 25 "$s" 2>&1 | grep -v " INFO " | cut -c1-400; done; }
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

# The operator's commands, run where the operator of a deployment runs them:
# in the tracker that serves, with what it holds and nothing more. The
# browser checks make workspaces and links with them.
cat >"$work/operator" <<SH
#!/bin/sh
exec docker compose -f "$PWD/deploy/local/compose.yaml" exec -T tracker tracker "\$@"
SH
chmod +x "$work/operator"

"${compose[@]}" logs --no-log-prefix -f tracker >"$work/tracker.log" 2>&1 &
pids+=($!)

export ZENTIK_PUBLIC_URL="https://zentik.test:$PORT" ZENTIK_TRACKER_URL="https://api.zentik.test:$PORT"
# Both names are this machine, for the browser and for the checks' own
# requests. Those are told which authority signed the certificate; the
# browser is told the certificate's own key.
export ZENTIK_E2E_ALL_NAMES_ARE="127.0.0.1" NODE_EXTRA_CA_CERTS="$CERTS/ca.pem"
ZENTIK_E2E_TLS_KEY="$(openssl x509 -in "$CERTS/leaf.pem" -noout -pubkey | openssl pkey -pubin -outform der | openssl dgst -sha256 -binary | openssl base64)"
export ZENTIK_E2E_TLS_KEY ZENTIK_E2E_TRACKER_BIN="$work/operator" ZENTIK_E2E_TRACKER_LOG="$work/tracker.log"
cd web
[ -d node_modules ] || npm ci --no-audit --no-fund
node --test --test-concurrency=1 "e2e/passkey/signin.spec.mjs" || { cd ..; logs; exit 1; }
