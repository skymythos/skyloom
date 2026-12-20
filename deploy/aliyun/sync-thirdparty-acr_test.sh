#!/usr/bin/env bash
# 离线回归测试 deploy/aliyun/sync-thirdparty-acr.sh：验证两级 SWR 路径、arm64 平台与 values 导出。
set -euo pipefail
root=$(cd "$(dirname "$0")/../.." && pwd)
fixture=$(mktemp -d)
trap 'rm -rf "$fixture"' EXIT

mkdir -p "$fixture/bin"

cat > "$fixture/bin/docker" <<'MOCK'
#!/usr/bin/env sh
printf '%s\n' "$*" >> "$FAKE_DOCKER_LOG"
case "$*" in
  'buildx version'*) exit 0 ;;
  'buildx imagetools inspect'*)
    printf '{"digest":"sha256:%s"}\n' "$(printf '3%.0s' $(seq 64))"
    ;;
  pull*|tag*|push*) exit 0 ;;
  *) exit 3 ;;
esac
MOCK
chmod +x "$fixture/bin/docker"

export PATH="$fixture/bin:$PATH" FAKE_DOCKER_LOG="$fixture/docker.log"
fail() { echo "$1" >&2; exit 1; }

out=$("$root/deploy/aliyun/sync-thirdparty-acr.sh" --values-file "$fixture/thirdparty.yaml" 2>/dev/null)
[ "$(printf '%s\n' "$out" | wc -l | tr -d ' ')" = 10 ] || fail "应同步 10 个第三方镜像：$out"

# 校验所有推往 SWR 的目标镜像均严格为 <domain>/skymythos-zh/<single-repo>:<tag>（仅 2 个斜杠）
pushed=$(grep '^push ' "$FAKE_DOCKER_LOG" | awk '{print $2}')
[ "$(printf '%s\n' "$pushed" | wc -l | tr -d ' ')" = 10 ] || fail "push 次数不为 10"
for ref in $pushed; do
  slashes=$(printf '%s' "$ref" | tr -cd '/' | wc -c | tr -d ' ')
  [ "$slashes" = 2 ] || fail "镜像路径超过两级（不允许嵌套目录）：$ref"
  printf '%s' "$ref" | grep -q '^swr\.cn-north-4\.myhuaweicloud\.com/skymythos-zh/' || fail "push 前缀错误：$ref"
done

[ "$(grep -c '^pull --platform linux/amd64 ' "$FAKE_DOCKER_LOG")" = 10 ] || fail "默认未全部使用 linux/amd64 拉取"
grep -q 'docker.io/openkruise/agent-runtime:v0.3.0' "$FAKE_DOCKER_LOG" || fail "amd64 应同步 agent-runtime:v0.3.0"
grep -q 'swr\.cn-north-4\.myhuaweicloud\.com/skymythos-zh/pgvector@sha256:' "$fixture/thirdparty.yaml" || fail "values 未使用 SWR digest"
grep -q 'swr\.cn-north-4\.myhuaweicloud\.com/skymythos-zh/greptimedb@sha256:' "$fixture/thirdparty.yaml" || fail "greptimeDB 未使用 SWR digest"
grep -q 'swr\.cn-north-4\.myhuaweicloud\.com/skymythos-zh/opentelemetry-collector-contrib@sha256:' "$fixture/thirdparty.yaml" || fail "collector 未使用 SWR digest"
grep -q 'swr\.cn-north-4\.myhuaweicloud\.com/skymythos-zh/curl@sha256:' "$fixture/thirdparty.yaml" || fail "curl 未使用 SWR digest"

# 测试 --arch arm64 分支
: > "$FAKE_DOCKER_LOG"
"$root/deploy/aliyun/sync-thirdparty-acr.sh" --arch arm64 >/dev/null 2>&1
[ "$(grep -c '^pull --platform linux/arm64 ' "$FAKE_DOCKER_LOG")" = 10 ] || fail "--arch arm64 未全部使用 linux/arm64 拉取"
grep -q 'docker.io/openkruise/agent-runtime:v0.6.0-alpha2' "$FAKE_DOCKER_LOG" || fail "arm64 应同步支持 arm64 的 agent-runtime:v0.6.0-alpha2"

echo "sync-thirdparty-acr 回归通过"
