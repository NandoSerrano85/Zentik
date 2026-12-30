#!/bin/bash
# Starts Keycloak for Zentik in production mode, or says why not.
# check-settings.sh refuses what Keycloak would import without a word; the
# rest is what production mode needs and a mistake here would hide.
set -euo pipefail

fail() { echo "zentik keycloak: $1" >&2; exit 1; }

# A deployment is https, always: the setting that allows plain http is for
# trying Keycloak on one machine, and this image is not for that.
# Nothing is passed on to Keycloak: an option given as an argument would be
# a setting this script never saw.
[ "$#" -eq 0 ] || fail "this image takes no arguments; give Keycloak its settings as variables"

[ -z "${ZENTIK_KEYCLOAK_SSL:-}" ] || [ "$ZENTIK_KEYCLOAK_SSL" = all ] || fail "ZENTIK_KEYCLOAK_SSL must be unset or \"all\" in a deployment"
/opt/keycloak/bin/zentik-check-settings.sh

for name in KC_HOSTNAME KC_DB_URL KC_DB_USERNAME KC_DB_PASSWORD; do
  [ -n "${!name:-}" ] || fail "$name is not set"
done
[[ "$KC_HOSTNAME" =~ ^https://[A-Za-z0-9.-]+(:[0-9]+)?$ ]] || fail "KC_HOSTNAME must be this server's own public address: https, a host and nothing after it"

# Keycloak takes any of its settings from the environment, and so do Java and
# the script that starts it: one more variable could turn the check of the
# address off, trust another header or open a debugger. So the settings a
# deployment may give are named here, the image's own must be as the image
# set them, and any other that Keycloak or Java would read is refused.
# What is left, such as what a platform adds for itself, is not passed on.
drop=()
while IFS= read -r -d '' entry; do
  name="${entry%%=*}" value="${entry#*=}" want=""
  case "$name" in
    KC_HOSTNAME|KC_DB_URL|KC_DB_USERNAME|KC_DB_PASSWORD|KC_BOOTSTRAP_ADMIN_USERNAME|KC_BOOTSTRAP_ADMIN_PASSWORD) continue ;;
    ZENTIK_PUBLIC_URL|ZENTIK_OIDC_CLIENT_ID|ZENTIK_OIDC_CLIENT_SECRET|ZENTIK_OIDC_AUDIENCE|ZENTIK_KEYCLOAK_SSL) continue ;;
    PATH|HOME|LANG|HOSTNAME|PWD) continue ;;
    KC_DB) want=postgres ;;
    KC_HTTP_PORT) want=8080 ;;
    KC_PROXY_HEADERS) want=xforwarded ;;
    KC_HEALTH_ENABLED|KC_HTTP_ENABLED|KC_RUN_IN_CONTAINER) want=true ;;
  esac
  if [ -n "$want" ]; then
    [ "$value" = "$want" ] || fail "$name is set by this image to \"$want\" and may not be changed"
    continue
  fi
  case "${name^^}" in
    KC[_.]*|KEYCLOAK*|QUARKUS*|SMALLRYE*|MP[_.]*|*JAVA*|DEBUG*|PRINT_ENV)
      fail "$name is not a setting this image takes" ;;
  esac
  drop+=(-u "$name")
done < <(env -0)
# And the image's own must be there: a setting left out of it is not a
# setting that was refused.
for name in KC_DB KC_HTTP_PORT KC_PROXY_HEADERS KC_HEALTH_ENABLED KC_HTTP_ENABLED KC_RUN_IN_CONTAINER; do
  [ -n "${!name:-}" ] || fail "$name is set by this image and may not be taken away"
done

exec env "${drop[@]}" /opt/keycloak/bin/kc.sh start --optimized --import-realm
