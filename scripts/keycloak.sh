#!/usr/bin/env bash
# Fetches the Keycloak that scripts/e2e-keycloak.sh signs in against, once,
# and prints the folder it is in. The download is checked against the digest
# kept here, so the provider under test is the one this file names.
#
#   KEYCLOAK_HOME="$(./scripts/keycloak.sh)" ./scripts/e2e-keycloak.sh
set -euo pipefail

VERSION="26.8.4"
SHA256="2668ac3b86df262d3ee1356ab90610606d2648ef7f0cce7b718d62be52e9f9cd"
URL="${ZENTIK_KEYCLOAK_URL:-https://repo1.maven.org/maven2/org/keycloak/keycloak-quarkus-dist/$VERSION/keycloak-quarkus-dist-$VERSION.tar.gz}"

cache="${XDG_CACHE_HOME:-$HOME/.cache}/zentik"
home="$cache/keycloak-$VERSION"
if [ ! -x "$home/bin/kc.sh" ]; then
  [ ! -e "$home" ] || { echo "$home is there but is not a whole Keycloak; remove it and run this again" >&2; exit 1; }
  mkdir -p "$cache"
  tmp="$(mktemp -d "$cache/fetch.XXXXXX")"
  trap 'rm -rf "$tmp"' EXIT
  curl -fsSL --retry 3 -o "$tmp/keycloak.tar.gz" "$URL" >&2
  echo "$SHA256  $tmp/keycloak.tar.gz" | sha256sum -c - >&2
  mkdir "$tmp/out"
  tar xzf "$tmp/keycloak.tar.gz" -C "$tmp/out" --strip-components=1
  mv "$tmp/out" "$home"
fi
echo "$home"
