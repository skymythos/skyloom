#!/usr/bin/env bash
# 输出受改动影响的 Go 模块，格式是 JSON 数组，供 CI 的 matrix 使用。
# 用法：changed-go-modules.sh [基点]。没有基点或基点不存在时，输出全部模块。
# 以下改动输出全部模块：共享模块（contracts、libraries）和 go.work，因为其他模块依赖它们；
# CI 实际使用的检查配置（lint 规则、工具版本、本脚本和 workflow），因为新规则要在全部代码上验证。
# 只有本地使用的脚本（git hook、Claude Code hook、夜间检查）改动时不输出模块。
set -euo pipefail

cd "$(git rev-parse --show-toplevel)"
base="${1:-}"
all=$(go list -m -f '{{.Dir}}' | sed "s|^$PWD/||" | sort)

to_json() {
  python3 -c 'import json, sys; print(json.dumps([line.strip() for line in sys.stdin if line.strip()]))'
}

if [ -z "$base" ] || ! git cat-file -e "$base^{commit}" 2>/dev/null; then
  echo "$all" | to_json
  exit 0
fi

changed=$(git diff --name-only "$base" HEAD | grep -vE '(^|/)AGENTS\.md$' || true)
if grep -qE '^(contracts/|libraries/|go\.work|\.golangci\.yml$|codecov\.yml$|tools/(golangci-lint|govulncheck)\.version$|scripts/quality/changed-go-modules\.sh$|\.github/workflows/quality\.yml$)' <<<"$changed"; then
  echo "$all" | to_json
  exit 0
fi

{
  # 本地 SDK 的生成器与协议改动也必须经过实际消费者 Agent Runner 的测试。
  if grep -q '^third_party/acp-go-sdk/' <<<"$changed"; then
    printf '%s\n' components/agent-runner third_party/acp-go-sdk third_party/acp-go-sdk/cmd/generate
  fi
  for module in $all; do
    if grep -q "^$module/" <<<"$changed"; then
      echo "$module"
    fi
  done
} | sort -u | to_json
