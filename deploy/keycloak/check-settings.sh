#!/usr/bin/env bash
# Says what is wrong with the settings Keycloak writes into the realm as it
# imports zentik-realm.json. Run it before Keycloak starts.
#
# Keycloak itself does not: given no client secret it imports the realm
# with the text "${ZENTIK_OIDC_CLIENT_SECRET}" as the secret, which anyone
# can read in this file, and starts without a word. And a realm, once
# imported, is never imported again: one made wrongly has to be deleted,
# not restarted.
set -euo pipefail

fail() { echo "zentik keycloak: $1" >&2; exit 1; }

for name in ZENTIK_PUBLIC_URL ZENTIK_OIDC_CLIENT_ID ZENTIK_OIDC_CLIENT_SECRET ZENTIK_OIDC_AUDIENCE; do
  [ -n "${!name:-}" ] || fail "$name is not set"
done

# The one address people are sent back to: https, a host, no path, and
# nothing Keycloak would read as a pattern. Plain http is for trying it on
# this machine, and only together with ZENTIK_KEYCLOAK_SSL=external, which
# lets Keycloak itself be reached over plain http from this machine.
case "${ZENTIK_KEYCLOAK_SSL:-all}" in
  all)
    [[ "$ZENTIK_PUBLIC_URL" =~ ^https://[A-Za-z0-9.-]+(:[0-9]+)?$ ]] \
      || fail "ZENTIK_PUBLIC_URL must be https, a host and nothing after it, as in https://zentik.example.com" ;;
  external)
    [[ "$ZENTIK_PUBLIC_URL" =~ ^http://(127\.0\.0\.1|localhost)(:[0-9]+)?$ ]] \
      || fail "ZENTIK_KEYCLOAK_SSL=external is for trying Keycloak on this machine: ZENTIK_PUBLIC_URL must then be http://127.0.0.1 or http://localhost, with a port" ;;
  *) fail "ZENTIK_KEYCLOAK_SSL is \"all\", or \"external\" on this machine only" ;;
esac
[[ "$ZENTIK_OIDC_CLIENT_ID" =~ ^[A-Za-z0-9._-]+$ ]] || fail "ZENTIK_OIDC_CLIENT_ID may hold letters, digits, dots, dashes and underscores only"
[[ "$ZENTIK_OIDC_CLIENT_SECRET" =~ ^[A-Za-z0-9._~-]+$ ]] || fail "ZENTIK_OIDC_CLIENT_SECRET may hold letters, digits, dots, dashes, underscores and tildes only"
[ "${#ZENTIK_OIDC_CLIENT_SECRET}" -ge 32 ] || fail "ZENTIK_OIDC_CLIENT_SECRET must be 32 characters or more"
[[ "$ZENTIK_OIDC_AUDIENCE" =~ ^[A-Za-z0-9._~:/-]+$ ]] || fail "ZENTIK_OIDC_AUDIENCE may hold only the characters of a plain address"
[ "$ZENTIK_OIDC_AUDIENCE" != "$ZENTIK_OIDC_CLIENT_ID" ] || fail "ZENTIK_OIDC_AUDIENCE names Zentik's API and must differ from ZENTIK_OIDC_CLIENT_ID"
