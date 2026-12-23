#!/usr/bin/env bash
# 检查小模块合并后的分组。
set -euo pipefail
script=$(cd "$(dirname "$0")" && pwd)/group-go-modules.sh

fail() { echo "$1" >&2; exit 1; }

assert() {
  got=$("$script" "$1")
  [ "$got" = "$2" ] || fail "输入 $1
期望：
$2
实际：
$got"
}

assert '[]' "$(printf '%s\n' 'heavy=[]' 'light=[]')"
assert '["libraries","components/helpers","contracts"]' \
  "$(printf '%s\n' 'heavy=["libraries"]' 'light=["components/helpers","contracts"]')"
assert '["components/agent-runner","components/control-plane","libraries"]' \
  "$(printf '%s\n' 'heavy=["components/control-plane","components/agent-runner","libraries"]' 'light=[]')"
assert '["components/sandbox/agent-sandbox","components/helpers"]' \
  "$(printf '%s\n' 'heavy=[]' 'light=["components/helpers","components/sandbox/agent-sandbox"]')"

if "$script" '{"a":1}' >/dev/null 2>&1; then fail "非数组被接受"; fi
echo "group-go-modules 通过"
