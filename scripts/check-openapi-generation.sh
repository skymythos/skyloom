#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
targets=(
  api/openapi/bundle
  components/control-plane/internal/transport/httpapi/generated
  components/control-plane/internal/transport/httpapi/operation/operation_ids.gen.go
  components/control-plane/internal/transport/httpapi/operation/catalog.gen.json
  components/console/web/src/api/generated
  components/console/web/src/api/operation-map.ts
)
before="$(mktemp)"
after="$(mktemp)"
trap 'rm -f "$before" "$after"' EXIT

tree_digest() {
  local output="$1"
  (
    cd "$repo_root"
    for target in "${targets[@]}"; do
      if [[ -d "$target" ]]; then
        find "$target" -type f -print0
      elif [[ -f "$target" ]]; then
        printf '%s\0' "$target"
      fi
    done | LC_ALL=C sort -z | xargs -0 -r shasum -a 256
  ) >"$output"
}

tree_digest "$before"
make -C "$repo_root" openapi-generate
tree_digest "$after"

if ! diff -u "$before" "$after"; then
  echo "generated OpenAPI artifacts were stale; review and retain the regenerated files" >&2
  exit 1
fi
