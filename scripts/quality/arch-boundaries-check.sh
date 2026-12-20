#!/usr/bin/env bash
# 本地 pre-push 使用的只读架构边界与契约一致性校验入口。
set -euo pipefail

project_root=$(git rev-parse --show-toplevel)
cd "$project_root"
unset GIT_DIR GIT_WORK_TREE
case "${GIT_INDEX_FILE:-}" in "" | /*) ;; *) export GIT_INDEX_FILE="$project_root/$GIT_INDEX_FILE" ;; esac

git_dir=$(git rev-parse --absolute-git-dir)
go_bin=""
go_path=""
if command -v go >/dev/null 2>&1; then
  go_bin=$(go env GOBIN 2>/dev/null || true)
  go_path=$(go env GOPATH 2>/dev/null || true)
  go_path=${go_path%%:*}
fi
export PATH="$git_dir/tools/bin${go_bin:+:$go_bin}${go_path:+:$go_path/bin}:$HOME/go/bin:$PATH"

base="${1:-HEAD}"
git rev-parse --verify "$base^{commit}" >/dev/null

changed=$({ git diff --name-only "$base"; git ls-files --others --exclude-standard; } | sort -u)

./scripts/check-component-boundaries.sh
python3 scripts/check-provider-boundaries.py
python3 scripts/check-fusion-naming.py

if echo "$changed" | grep -qE '^ai-artifacts/'; then
  tmp_zips=$(mktemp -d "${TMPDIR:-/tmp}/fusion-zips-check-XXXXXX")
  trap 'rm -rf "$tmp_zips"' EXIT
  python3 ai-artifacts/scripts/build-zips.py --output-dir "$tmp_zips" >/dev/null
fi

if echo "$changed" | grep -qE '^(contracts/proto/|contracts/gen/|buf\.yaml$|buf\.gen\.yaml$)'; then
  ./scripts/check-contract-generation.sh
fi

if echo "$changed" | grep -qE '^api/openapi/'; then
  pnpm run api:lint
  tmp_bundle=$(mktemp "${TMPDIR:-/tmp}/fusion-openapi-bundle-XXXXXX.yaml")
  trap 'rm -f "$tmp_bundle"' EXIT
  npx --no-install redocly bundle --config api/openapi/redocly.yaml api/openapi/openapi.yaml --remove-unused-components --output "$tmp_bundle"
  if ! diff -u api/openapi/bundle/openapi.yaml "$tmp_bundle"; then
    echo "api/openapi/bundle/openapi.yaml is stale; run 'make openapi-generate'" >&2
    exit 1
  fi
fi
