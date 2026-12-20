#!/usr/bin/env bash
# 离线回归测试 deploy/aliyun/build-arm64-images.sh：验证默认 linux/amd64 与 --arch arm64 双架构透传、mcp-gateway、lightrag 与可选 embedding 校验。
set -euo pipefail
root=$(cd "$(dirname "$0")/../.." && pwd)
fixture=$(mktemp -d)
trap 'rm -rf "$fixture"' EXIT

mkdir -p "$fixture/repo/deploy/aliyun" "$fixture/repo/deploy/images" "$fixture/repo/components/mcp-gateway" "$fixture/bin"
cp "$root/deploy/aliyun/build-arm64-images.sh" "$fixture/repo/deploy/aliyun/"
cp "$root/deploy/images/build-release.sh" "$fixture/repo/deploy/images/"
cp "$root/deploy/images/embedding-runtime.Dockerfile" "$fixture/repo/deploy/images/"
cp "$root/components/mcp-gateway/Dockerfile" "$fixture/repo/components/mcp-gateway/"
printf 'FROM node:24-bookworm AS toolchain\n' > "$fixture/repo/deploy/images/Dockerfile.toolchain"
script="$fixture/repo/deploy/aliyun/build-arm64-images.sh"

fail() { echo "$1" >&2; exit 1; }

cat > "$fixture/bin/docker" <<'MOCK'
#!/usr/bin/env sh
printf '%s\n' "$*" >> "$FAKE_DOCKER_LOG"
case "$*" in
  'buildx version'*) exit 0 ;;
  'buildx imagetools inspect'*)
    printf '{"digest":"sha256:%s"}\n' "$(printf '1%.0s' $(seq 64))"
    ;;
  'buildx build'*)
    prev=
    for arg in "$@"; do
      [ "$prev" = --metadata-file ] && printf '{"containerimage.digest":"sha256:%s"}\n' "$(printf '2%.0s' $(seq 64))" > "$arg"
      prev=$arg
    done
    ;;
  *) exit 3 ;;
esac
MOCK

real_sha256sum=$(command -v sha256sum || true)
real_shasum=$(command -v shasum || true)

cat > "$fixture/bin/sha256sum" <<MOCK
#!/usr/bin/env sh
if [ "\$#" -eq 1 ] && [ "\$(basename -- "\$1")" = "llama.tar.gz" ]; then
  if [ "\${FAKE_EMBEDDING_BAD_SHA:-0}" = 1 ]; then
    printf '0000000000000000000000000000000000000000000000000000000000000000  %s\n' "\$1"
  elif [ "\${FAKE_EMBEDDING_ARCH:-amd64}" = "arm64" ]; then
    printf '95940151be63492f70f659da420b268244cc83a6ee70e310d2600ccdb7ea4deb  %s\n' "\$1"
  else
    printf '91d7b03ddae498a39f28fdb85d84d2b4a0fd3838d10b4f897e0ef8975bb9b583  %s\n' "\$1"
  fi
  exit 0
fi
if [ -n "$real_sha256sum" ]; then
  exec "$real_sha256sum" "\$@"
fi
exec "$real_shasum" -a 256 "\$@"
MOCK

cp "$fixture/bin/sha256sum" "$fixture/bin/shasum"
chmod +x "$fixture/bin/docker" "$fixture/bin/sha256sum" "$fixture/bin/shasum"

export PATH="$fixture/bin:$PATH" FAKE_DOCKER_LOG="$fixture/docker.log"
git -C "$fixture/repo" init -q
git -C "$fixture/repo" -c user.name=t -c user.email=t@example.com add -A
git -C "$fixture/repo" -c user.name=t -c user.email=t@example.com commit -q -m init

: > "$FAKE_DOCKER_LOG"
out=$(cd "$fixture/repo" && "$script" --registry registry.cn-hangzhou.aliyuncs.com/fusion --values-file "$fixture/values.yaml" --env-file "$fixture/images.env" 2>/dev/null)
[ "$(printf '%s\n' "$out" | wc -l | tr -d ' ')" = 4 ] || fail "默认构建应输出 4 个镜像：$out"
grep -q '^mcpGateway=registry.cn-hangzhou.aliyuncs.com/fusion/fusion-mcp-gateway@sha256:' "$fixture/images.env" || fail "缺少 mcpGateway env"
grep -q -- '--platform linux/amd64' "$FAKE_DOCKER_LOG" || fail "默认未传递 --platform linux/amd64"
! grep -q -- '--platform linux/arm64' "$FAKE_DOCKER_LOG" || fail "默认不应出现 linux/arm64"
grep -q -- '-f .*components/mcp-gateway/Dockerfile' "$FAKE_DOCKER_LOG" || fail "未构建 mcp-gateway"
grep -q '^  controlPlane: .*@sha256:' "$fixture/values.yaml" || fail "values 缺少 controlPlane"
grep -q '^  runtime: .*@sha256:' "$fixture/values.yaml" || fail "values 缺少 runtime"
grep -q '^  image: .*fusion-mcp-gateway@sha256:' "$fixture/values.yaml" || fail "values 缺少 mcpGateway.image"
! grep -q '^embedding:' "$fixture/values.yaml" || fail "未开启 --with-embedding 时不应输出 embedding"

: > "$FAKE_DOCKER_LOG"
(cd "$fixture/repo" && "$script" --arch arm64 --values-file "$fixture/values-swr.yaml" --env-file "$fixture/images-swr.env" >/dev/null 2>&1)
grep -q -- '--platform linux/arm64' "$FAKE_DOCKER_LOG" || fail "--arch arm64 未传递 --platform linux/arm64"
grep -q -- '--tag swr.cn-north-4.myhuaweicloud.com/skymythos-zh/fusion-mcp-gateway:sha-' "$FAKE_DOCKER_LOG" || fail "未推送到默认华为云 SWR 域名"
grep -q '^controlPlane=swr.cn-north-4.myhuaweicloud.com/skymythos-zh/fusion-control-plane@sha256:' "$fixture/images-swr.env" || fail "env 未使用默认华为云 SWR 拉取域名"
grep -q '^  controlPlane: swr.cn-north-4.myhuaweicloud.com/skymythos-zh/fusion-control-plane@sha256:' "$fixture/values-swr.yaml" || fail "values 未使用默认华为云 SWR 拉取域名"
grep -q '^  image: swr.cn-north-4.myhuaweicloud.com/skymythos-zh/fusion-mcp-gateway@sha256:' "$fixture/values-swr.yaml" || fail "mcpGateway.image 未使用默认华为云 SWR"

# 测试 --with-lightrag 上游 commit 校验拦截
mkdir -p "$fixture/bad-lr"
git -C "$fixture/bad-lr" init -q
printf 'upstream\n' > "$fixture/bad-lr/Dockerfile"
git -C "$fixture/bad-lr" -c user.name=t -c user.email=t@example.com add -A
git -C "$fixture/bad-lr" -c user.name=t -c user.email=t@example.com commit -q -m lr
set +e
bad_lr_err=$(cd "$fixture/repo" && LIGHTRAG_UPSTREAM_SOURCE_DIR="$fixture/bad-lr" "$script" --with-lightrag 2>&1 >/dev/null)
bad_lr_rc=$?
set -e
[ "$bad_lr_rc" -ne 0 ] || fail "LightRAG 上游 commit 不匹配未被拦截"
printf '%s' "$bad_lr_err" | grep -q 'LightRAG 上游 commit 不匹配' || fail "未输出预期 LightRAG commit 错误：$bad_lr_err"

printf 'fake-llama-tarball\n' > "$fixture/llama.tar.gz"
: > "$FAKE_DOCKER_LOG"
out_emb=$(cd "$fixture/repo" && "$script" --registry registry.cn-hangzhou.aliyuncs.com/fusion --with-embedding --embedding-asset "$fixture/llama.tar.gz" --values-file "$fixture/values-emb.yaml" 2>/dev/null)
[ "$(printf '%s\n' "$out_emb" | wc -l | tr -d ' ')" = 5 ] || fail "--with-embedding 应输出 5 个镜像：$out_emb"
grep -q -- '-f .*deploy/images/embedding-runtime.Dockerfile' "$FAKE_DOCKER_LOG" || fail "未构建 embedding-runtime"
grep -q '^  image: .*fusion-embedding-runtime@sha256:' "$fixture/values-emb.yaml" || fail "values 缺少 embedding.image"

: > "$FAKE_DOCKER_LOG"
out_emb_arm=$(cd "$fixture/repo" && FAKE_EMBEDDING_ARCH=arm64 "$script" --arch arm64 --with-embedding --embedding-asset "$fixture/llama.tar.gz" 2>/dev/null)
[ "$(printf '%s\n' "$out_emb_arm" | wc -l | tr -d ' ')" = 5 ] || fail "--arch arm64 --with-embedding 应输出 5 个镜像"

set +e
bad_sha_err=$(cd "$fixture/repo" && FAKE_EMBEDDING_BAD_SHA=1 "$script" --registry registry.cn-hangzhou.aliyuncs.com/fusion --with-embedding --embedding-asset "$fixture/llama.tar.gz" 2>&1 >/dev/null)
bad_sha_rc=$?
set -e
[ "$bad_sha_rc" -ne 0 ] || fail "Embedding SHA256 校验失败未被拦截"
printf '%s' "$bad_sha_err" | grep -q 'SHA256 不匹配' || fail "未输出预期 SHA256 错误：$bad_sha_err"

set +e
(cd "$fixture/repo" && "$script" --registry Registry.Example/Fusion >/dev/null 2>&1)
[ "$?" = 2 ] || fail "大写 registry 应返回 exit 2"
set -e

echo "build-arm64-images 回归通过"
