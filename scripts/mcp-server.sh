#!/usr/bin/env bash
# Builds the Zentik MCP server and prints the path of the binary.
#
# The server lives in its own repository. Agents reach the tracker only
# through it, and people approve what agents propose through it, so the
# tests here run the real thing: the commit named in scripts/mcp-server.ref.
#
#   ZENTIK_MCP_SRC   build from this checkout instead (for work on both at once)
set -euo pipefail
cd "$(dirname "$0")/.."

repo="https://github.com/NandoSerrano85/permission-aware-MCP-server"
ref="$(tr -d ' \n' < scripts/mcp-server.ref)"
cache="${ZENTIK_MCP_CACHE:-$PWD/.cache/mcp-server}"
src="${ZENTIK_MCP_SRC:-}"

if [ -z "$src" ]; then
  # One checkout per commit, so a new ref never builds an old tree.
  src="$cache/src-$ref"
  if [ "$(git -C "$src" rev-parse HEAD 2>/dev/null || true)" != "$ref" ]; then
    mkdir -p "$src"
    git -C "$src" init -q
    git -C "$src" fetch -q --depth 1 "$repo" "$ref" >&2
    git -C "$src" checkout -q FETCH_HEAD
    # The commit asked for, or nothing: a moved or shortened ref is an error.
    [ "$(git -C "$src" rev-parse HEAD)" = "$ref" ] || { echo "mcp-server.ref must be a full commit id" >&2; exit 1; }
  fi
fi
mkdir -p "$cache"
# The server names the Go release it is built with. Let the Go command fetch
# it even where a CI action has pinned the local one.
(cd "$src" && GOTOOLCHAIN=auto go build -o "$cache/ticket-mcp" ./cmd/ticket-mcp) >&2
echo "$cache/ticket-mcp"
