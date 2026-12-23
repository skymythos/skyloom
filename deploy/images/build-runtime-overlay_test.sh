#!/usr/bin/env bash
set -euo pipefail

root=$(cd "$(dirname "$0")" && pwd)
fixture=$(mktemp -d)
trap 'rm -rf "$fixture"' EXIT

mkdir -p "$fixture/repo/deploy/images" "$fixture/bin"
cp "$root/build-runtime-overlay.sh" "$fixture/repo/deploy/images/"
cp "$root/Dockerfile.runtime-overlay" "$fixture/repo/deploy/images/"
chmod +x "$fixture/repo/deploy/images/build-runtime-overlay.sh"

cat > "$fixture/repo/deploy/images/smoke-runtime-image.sh" <<'SMOKE'
#!/usr/bin/env sh
printf 'SMOKE %s\n' "$*" >> "$FAKE_DOCKER_LOG"
SMOKE
chmod +x "$fixture/repo/deploy/images/smoke-runtime-image.sh"

cat > "$fixture/bin/docker" <<'MOCK'
#!/usr/bin/env sh
printf 'DOCKER %s\n' "$*" >> "$FAKE_DOCKER_LOG"
exit 0
MOCK
chmod +x "$fixture/bin/docker"

export PATH="$fixture/bin:$PATH" FAKE_DOCKER_LOG="$fixture/docker.log"
script="$fixture/repo/deploy/images/build-runtime-overlay.sh"

fail() { echo "$1" >&2; exit 1; }

: > "$FAKE_DOCKER_LOG"
out=$("$script" --base-image ghcr.io/skymythos-ai/fusion-runtime:base --harnesses qwen,claude --npm-registry https://npm.internal.example/repository/npm --tag private.example/fusion-runtime:overlay)
printf '%s\n' "$out" | grep -qx 'runtimeOverlay=private.example/fusion-runtime:overlay' || fail "缺少 runtimeOverlay 输出"
printf '%s\n' "$out" | grep -qx 'optionalHarnesses=claude,qwen' || fail "optionalHarnesses 未按规范顺序输出：$out"
grep -q -- '--build-arg FUSION_ENABLE_CLAUDE=1' "$FAKE_DOCKER_LOG" || fail "未启用 claude"
grep -q -- '--build-arg FUSION_ENABLE_QWEN=1' "$FAKE_DOCKER_LOG" || fail "未启用 qwen"
grep -q -- '--build-arg FUSION_OPTIONAL_HARNESSES=claude,qwen' "$FAKE_DOCKER_LOG" || fail "未写入 optionalHarnesses 标签参数"
grep -q -- '--build-arg npm_config_registry=https://npm.internal.example/repository/npm' "$FAKE_DOCKER_LOG" || fail "未透传自定义 npm registry"
grep -q -- 'SMOKE private.example/fusion-runtime:overlay' "$FAKE_DOCKER_LOG" || fail "本地构建后未运行 smoke"

: > "$FAKE_DOCKER_LOG"
"$script" --base-image fusion-runtime:local --harnesses claude --tag private.example/fusion-runtime:claude --push >/dev/null
grep -q -- '--push' "$FAKE_DOCKER_LOG" || fail "--push 未透传"
if grep -q -- '^SMOKE ' "$FAKE_DOCKER_LOG"; then fail "--push 模式不应在未加载本地镜像时执行本地 smoke"; fi

set +e
"$script" --base-image fusion-runtime:local --harnesses unknown --tag x >/dev/null 2>&1
[ "$?" = 2 ] || fail "未知 harness 未返回 exit 2"

"$script" --base-image fusion-runtime:local --harnesses claude --npm-registry 'https://user:secret@npm.example.com' --tag x >/dev/null 2>&1
[ "$?" = 2 ] || fail "带凭据的 npm registry URL 未被拒绝"
set -e

echo "build-runtime-overlay 回归通过"
