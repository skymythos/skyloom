#!/usr/bin/env bash
# 回归测试 build-release.sh：工具链标签的确定性，以及上层镜像只基于下层 digest 的构建顺序。
set -euo pipefail
root=$(cd "$(dirname "$0")" && pwd)
fixture=$(mktemp -d)
trap 'rm -rf "$fixture"' EXIT

mkdir -p "$fixture/repo/deploy/images" "$fixture/bin"
cp "$root/build-release.sh" "$fixture/repo/deploy/images/"
printf 'FROM node:24-bookworm AS toolchain\n' > "$fixture/repo/deploy/images/Dockerfile.toolchain"
script="$fixture/repo/deploy/images/build-release.sh"

fail() { echo "$1" >&2; exit 1; }

tag() { "$script" toolchain-tag "$@"; }
t1=$(tag)
[[ "$t1" =~ ^tc-[0-9a-f]{20}$ ]] || fail "工具链标签格式不对：$t1"
[ "$t1" = "$(tag)" ] || fail "同一输入的标签不稳定"
[ "$(tag --platform linux/arm64,linux/amd64)" = "$(tag --platform linux/amd64,linux/arm64)" ] || fail "平台顺序影响了标签"
[ "$(tag --platform linux/amd64)" != "$(tag --platform linux/arm64)" ] || fail "不同平台得到相同标签"
printf '# 变更\n' >> "$fixture/repo/deploy/images/Dockerfile.toolchain"
[ "$t1" != "$(tag)" ] || fail "文件变化后标签没有变化"
printf 'COPY a /a\n' >> "$fixture/repo/deploy/images/Dockerfile.toolchain"
if tag >/dev/null 2>&1; then fail "不带 --from 的 COPY 被错误接受"; fi
printf 'FROM node:24-bookworm AS toolchain\n' > "$fixture/repo/deploy/images/Dockerfile.toolchain"

cat > "$fixture/bin/docker" <<'MOCK'
#!/usr/bin/env sh
printf '%s\n' "$*" >> "$FAKE_DOCKER_LOG"
case "$*" in
  'buildx version'*) exit 0 ;;
  'buildx imagetools inspect'*)
    [ "${FAKE_TOOLCHAIN_EXISTS:-1}" = 1 ] || exit 1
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
chmod +x "$fixture/bin/docker"
export PATH="$fixture/bin:$PATH" FAKE_DOCKER_LOG="$fixture/docker.log"
git -C "$fixture/repo" init -q
git -C "$fixture/repo" -c user.name=t -c user.email=t@example.com add -A
git -C "$fixture/repo" -c user.name=t -c user.email=t@example.com commit -q -m init

run_build() { (cd "$fixture/repo" && "$script" build --registry ghcr.io/example "$@"); }

: > "$FAKE_DOCKER_LOG"
out=$(run_build --values-file "$fixture/values.yaml" 2>/dev/null)
[ "$(printf '%s\n' "$out" | wc -l | tr -d ' ')" = 3 ] || fail "stdout 不是三行"
[ "$(printf '%s\n' "$out" | grep -c '@sha256:')" = 3 ] || fail "stdout 的 ref 缺少 digest"
[ "$(printf '%s\n' "$out" | cut -d= -f1 | paste -sd, -)" = toolchain,controlPlane,runtime ] || fail "key 顺序不对"
if grep -q -- '-f .*deploy/images/Dockerfile.toolchain' "$FAKE_DOCKER_LOG"; then fail "工具链已存在时仍然重建"; fi
grep -q -- '--build-arg FUSION_TOOLCHAIN_IMAGE=ghcr.io/example/skyloom-toolchain@sha256:' "$FAKE_DOCKER_LOG" || fail "运行时镜像没有使用工具链 digest"
[ "$(grep -c '^  [A-Za-z]*: ' "$fixture/values.yaml")" = 2 ] || fail "values 文件的 images 键不是两个"
grep -q '^  runtime: ' "$fixture/values.yaml" || fail "values 文件缺少 runtime"

: > "$FAKE_DOCKER_LOG"
FAKE_TOOLCHAIN_EXISTS=0 run_build >/dev/null 2>&1
grep -q -- '-f .*deploy/images/Dockerfile.toolchain' "$FAKE_DOCKER_LOG" || fail "工具链不存在时没有构建"

: > "$FAKE_DOCKER_LOG"
run_build --rebuild-toolchain >/dev/null 2>&1
grep -q -- '-f .*deploy/images/Dockerfile.toolchain' "$FAKE_DOCKER_LOG" || fail "--rebuild-toolchain 没有生效"

run_build --cache registry >/dev/null 2>&1
grep -q -- 'type=registry,ref=ghcr.io/example/skyloom-build-cache:runtime' "$FAKE_DOCKER_LOG" || fail "缺少 registry 缓存参数"

set +e
(cd "$fixture/repo" && "$script" build --registry GHCR.io/Example >/dev/null 2>&1)
[ "$?" = 2 ] || fail "含大写的 registry 没有 exit 2"
set -e

echo dirty > "$fixture/repo/dirty.txt"
if run_build >/dev/null 2>&1; then fail "工作区不干净时被错误接受"; fi

echo "build-release 回归通过"
