#!/usr/bin/env bash
# 确认夜间变异测试能在 go.work 下定位单个模块，并把 replace 改成绝对路径。
set -euo pipefail
root=$(git rev-parse --show-toplevel)
script=$root/scripts/quality/mutation.sh
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

fail() { echo "$1" >&2; exit 1; }

cat > "$tmp/gremlins" <<'EOF'
#!/bin/sh
printf '%s\n' "$GOFLAGS" >> "$CALLS"
mod=${GOFLAGS#-modfile=}
cp "$mod" "$SAVE/$(wc -l < "$CALLS" | tr -d ' ').mod"
exit 0
EOF
chmod +x "$tmp/gremlins"
mkdir -p "$tmp/mods"
export PATH="$tmp:$PATH" CALLS="$tmp/calls" SAVE="$tmp/mods"
: > "$CALLS"

"$script" "$tmp/out" components/agent-runner/internal/agentsession
[ "$(wc -l < "$CALLS" | tr -d ' ')" = 1 ] || fail "gremlins 调用次数不对"
mod=$(cat "$tmp/mods/1.mod")
printf '%s\n' "$mod" | grep -q "=> $root/components/agent-runner/../../contracts" || fail "replace 没有改成绝对路径"
if printf '%s\n' "$mod" | grep -qE '^replace .* => \.\./'; then
  fail "仍有相对 replace"
fi
echo "mutation 路径改写通过"
