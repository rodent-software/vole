#!/usr/bin/env bash
# Build and seed a throwaway Vole instance, then serve it for the browser tests.
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
repo="$(cd "$here/.." && pwd)"
tmp="${VOLE_E2E_TMP:-$here/.tmp}"
tmp="$(cd "$(dirname "$tmp")" && pwd)/$(basename "$tmp")"
port="${VOLE_E2E_PORT:-18080}"
fixture_json="${VOLE_E2E_FIXTURE:-$tmp/fixture.json}"

rm -rf "$tmp"
mkdir -p "$tmp"

(
  cd "$repo"
  go build -o "$tmp/vole" ./cmd/vole
  go build -o "$tmp/fixture" ./e2e/fixture
)

"$tmp/fixture" \
  --dir "$tmp/instance" \
  --port "$port" \
  --vole-bin "$tmp/vole" \
  --fixture "$fixture_json"

"$tmp/vole" serve --config "$tmp/instance/vole.toml" --log-file "$tmp/vole.log" &
server_pid=$!

cleanup() {
  trap - EXIT INT TERM
  kill "$server_pid" 2>/dev/null || true
  wait "$server_pid" 2>/dev/null || true
  rm -rf "$tmp"
}
trap cleanup EXIT INT TERM

wait "$server_pid"
