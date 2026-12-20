#!/usr/bin/env bash
# 用假命令检查轻模块脚本：lint 失败时不测试，成功时写出覆盖率。
set -euo pipefail
root=$(git rev-parse --show-toplevel)
script=$root/scripts/quality/check-light-modules.sh
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

fail() { echo "$1" >&2; exit 1; }

cat > "$tmp/golangci-lint" <<'EOF'
#!/bin/sh
echo "lint $*" >> "$CALLS"
if [ "${FAIL_LINT:-}" = 1 ]; then exit 1; fi
exit 0
EOF
cat > "$tmp/go" <<'EOF'
#!/bin/sh
echo "go $*" >> "$CALLS"
if [ "$1" = test ]; then
  for arg in "$@"; do
    case "$arg" in
      -coverprofile=*) printf 'mode: set\n' > "${arg#-coverprofile=}" ;;
    esac
  done
fi
exit 0
EOF
chmod +x "$tmp/golangci-lint" "$tmp/go"

export PATH="$tmp:$PATH" CALLS="$tmp/calls" LIGHT_MODULES='["components/helpers","contracts"]'
: > "$CALLS"
CI_EVENT=pull_request "$script" abc123 "$tmp/cover"
grep -q 'lint config verify' "$CALLS" || fail "没有校验 lint 配置"
grep -q 'lint run --allow-parallel-runners --new-from-merge-base=abc123' "$CALLS" || fail "lint 没有带基点"
[ "$(grep -c 'go test' "$CALLS")" = 2 ] || fail "没有按模块测试"
[ -f "$tmp/cover/components-helpers/cover.out" ] || fail "缺少 helpers 覆盖率"
[ -f "$tmp/cover/contracts/cover.out" ] || fail "缺少 contracts 覆盖率"

: > "$CALLS"
if CI_EVENT=push "$script" "" "$tmp/cover-push"; then
  [ -f "$tmp/cover-push/contracts/cover.out" ] || fail "push 应写出 cover.out"
else
  fail "push 检查失败"
fi

: > "$CALLS"
if FAIL_LINT=1 CI_EVENT=pull_request "$script" abc123 "$tmp/cover-fail"; then
  fail "lint 失败仍返回成功"
fi
if grep -q 'go test' "$CALLS"; then fail "lint 失败后仍测试"; fi
echo "check-light-modules 通过"
