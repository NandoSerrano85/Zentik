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

exec /opt/keycloak/bin/kc.sh start --optimized --import-realm
