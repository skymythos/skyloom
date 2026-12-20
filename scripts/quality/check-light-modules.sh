#!/usr/bin/env bash
# 在一个任务里顺序检查轻量 Go 模块。
# 先 lint 全部模块，任一失败就不再测试。lint 通过后，tidy 或测试失败仍继续漏洞检查。
# 用法：check-light-modules.sh <基点> <覆盖率目录>
# 环境：LIGHT_MODULES 是 JSON 数组。CI_EVENT=pull_request 时写出 coverage.xml。
set -euo pipefail

base="${1:-}"
cover_root="${2:-}"
[ -n "$cover_root" ] || { echo "用法：check-light-modules.sh <基点> <覆盖率目录>" >&2; exit 2; }
cd "$(git rev-parse --show-toplevel)"
command -v golangci-lint >/dev/null 2>&1 || { echo "未找到 golangci-lint" >&2; exit 1; }

mapfile -t modules < <(python3 -c 'import json,sys; print("\n".join(json.loads(sys.argv[1])))' "${LIGHT_MODULES:?}")
[ "${#modules[@]}" -gt 0 ] || exit 0

lint_args=()
if [ -n "$base" ]; then
  lint_args=(--new-from-merge-base="$base")
fi
for module in "${modules[@]}"; do
  echo "lint $module"
  (cd "$module" && golangci-lint run --allow-parallel-runners ${lint_args[@]+"${lint_args[@]}"})
done

govuln=$(tr -d '[:space:]' < tools/govulncheck.version)
failed=0
for module in "${modules[@]}"; do
  echo "检查 $module"
  slug=$(printf '%s' "$module" | tr '/' '-')
  cover_dir="$cover_root/$slug"
  mkdir -p "$cover_dir"
  (cd "$module" && go mod tidy -diff) || failed=1
  cover="$cover_dir/cover.out"
  (cd "$module" && go test -coverprofile="$cover" ./...) || failed=1
  if [ -f "$cover" ] && [ "${CI_EVENT:-}" = pull_request ]; then
    (cd "$module" && go run github.com/boumenot/gocover-cobertura@v1.5.0 < "$cover" > "$cover_dir/coverage.xml") || failed=1
  fi
  (cd "$module" && go run "golang.org/x/vuln/cmd/govulncheck@${govuln}" ./...) || failed=1
done
exit "$failed"
