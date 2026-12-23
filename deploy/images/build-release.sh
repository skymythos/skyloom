#!/usr/bin/env sh
# 构建并推送发布用的三个镜像（工具链、控制面、运行时）。
# 工具链按内容摘要打标签，镜像仓库已有同一标签时跳过重建；上层镜像只基于下层的 @sha256 digest。
# 日志写 stderr，结果写 stdout。本脚本不部署，也不访问 Kubernetes。
#
# 用法：
#   build-release.sh toolchain-tag [--platform <p>]
#   build-release.sh build --registry <prefix> [--platform <p>] [--cache none|registry]
#       [--rebuild-toolchain] [--env-file <path>] [--values-file <path>] [--npm-registry <url>]
set -eu

project_root=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)

usage() {
  echo "usage: $0 toolchain-tag [--platform <p>]" >&2
  echo "       $0 build --registry <prefix> [--platform <p>] [--cache none|registry] [--rebuild-toolchain] [--env-file <path>] [--values-file <path>] [--npm-registry <url>]" >&2
  exit 2
}

sha256_stdin() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum | awk '{print $1}'
  else
    shasum -a 256 | awk '{print $1}'
  fi
}

# toolchain_tag 只由摘要协议版本、规范化平台列表和 Dockerfile.toolchain 内容决定。
toolchain_tag() {
  dockerfile="$project_root/deploy/images/Dockerfile.toolchain"
  # 工具链文件不得读取构建上下文，否则标签不能代表完整输入。
  bad=$(grep -En '^(COPY|ADD)[[:space:]]' "$dockerfile" | grep -Ev -- '--from=|--checksum=' || true)
  if [ -n "$bad" ]; then
    echo "Dockerfile.toolchain 不得读取构建上下文：COPY 必须带 --from=，ADD 必须带 --checksum=" >&2
    printf '%s\n' "$bad" >&2
    exit 1
  fi
  platforms=$(printf '%s' "$1" | tr ',' '\n' | sort -u | paste -sd, -)
  file_sha=$(sha256_stdin < "$dockerfile")
  tag_sha=$(printf 'fusion-toolchain/v1\nplatform=%s\nDockerfile.toolchain=%s\n' "$platforms" "$file_sha" | sha256_stdin | cut -c1-20)
  printf 'tc-%s\n' "$tag_sha"
}

[ "$#" -ge 1 ] || usage
command_name=$1
shift

platform=linux/amd64
registry=
cache=none
rebuild_toolchain=0
env_file=
values_file=
npm_registry=${FUSION_NPM_REGISTRY:-https://registry.npmjs.org}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --platform) [ "$#" -ge 2 ] || usage; platform=$2; shift 2 ;;
    --registry) [ "$#" -ge 2 ] || usage; registry=$2; shift 2 ;;
    --cache) [ "$#" -ge 2 ] || usage; cache=$2; shift 2 ;;
    --env-file) [ "$#" -ge 2 ] || usage; env_file=$2; shift 2 ;;
    --values-file) [ "$#" -ge 2 ] || usage; values_file=$2; shift 2 ;;
    --npm-registry) [ "$#" -ge 2 ] || usage; npm_registry=$2; shift 2 ;;
    --rebuild-toolchain) rebuild_toolchain=1; shift ;;
    *) usage ;;
  esac
done

case "$command_name" in
  toolchain-tag)
    toolchain_tag "$platform"
    exit 0
    ;;
  build) ;;
  *) usage ;;
esac

if ! printf '%s' "$registry" | grep -Eq '^[a-z0-9.:-]+(/[a-z0-9._-]+)*$'; then
  echo "--registry 必须是小写的镜像仓库前缀，例如 ghcr.io/skymythos" >&2
  exit 2
fi
case "$cache" in none|registry) ;; *) echo "--cache 只能是 none 或 registry" >&2; exit 2 ;; esac

if [ -n "$(git -C "$project_root" status --porcelain --untracked-files=all)" ]; then
  echo "镜像构建只接受干净的提交快照；请在干净 worktree 或 detached commit 中运行" >&2
  exit 1
fi
command -v jq >/dev/null 2>&1 || { echo "缺少 jq" >&2; exit 1; }
docker buildx version >/dev/null 2>&1 || { echo "缺少 docker buildx" >&2; exit 1; }

commit=$(git -C "$project_root" rev-parse HEAD)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT HUP INT TERM

# build_image <名称> <镜像名> <标签> [docker buildx build 的额外参数...]；digest 写入 $image_digest。
build_image() {
  name=$1
  image=$2
  image_tag=$3
  shift 3
  cache_args=
  if [ "$cache" = registry ]; then
    cache_args="--cache-from type=registry,ref=$registry/skyloom-build-cache:$name --cache-to type=registry,ref=$registry/skyloom-build-cache:$name,mode=max,image-manifest=true,oci-mediatypes=true"
  fi
  browser_arg=
  if [ -n "${FUSION_BROWSER_DOWNLOAD_BASE_URL:-}" ]; then
    browser_arg=$FUSION_BROWSER_DOWNLOAD_BASE_URL
  fi
  echo "构建 $registry/$image:$image_tag" >&2
  # cache_args 由固定片段组成，不含空白路径，故意不加引号以按词拆分。
  # shellcheck disable=SC2086
  docker buildx build \
    --platform "$platform" --provenance=false --sbom=false --push \
    --build-arg "FUSION_SOURCE_COMMIT=$commit" \
    --build-arg "npm_config_registry=$npm_registry" \
    ${browser_arg:+--build-arg "FUSION_BROWSER_DOWNLOAD_BASE_URL=$browser_arg"} \
    --metadata-file "$tmp/$name.json" \
    $cache_args \
    --tag "$registry/$image:$image_tag" \
    "$@"
  read_digest "$name"
}

read_digest() {
  image_digest=$(jq -r '."containerimage.digest"' "$tmp/$1.json")
  if ! printf '%s' "$image_digest" | grep -Eq '^sha256:[a-f0-9]{64}$'; then
    echo "$1 构建没有返回合法的 digest：$image_digest" >&2
    exit 1
  fi
}

tag=$(toolchain_tag "$platform")
toolchain_ref=
if [ "$rebuild_toolchain" = 0 ]; then
  existing=$(docker buildx imagetools inspect "$registry/skyloom-toolchain:$tag" --format '{{json .Manifest}}' 2>/dev/null | jq -r .digest 2>/dev/null || true)
  if printf '%s' "$existing" | grep -Eq '^sha256:[a-f0-9]{64}$'; then
    toolchain_ref="$registry/skyloom-toolchain@$existing"
    echo "工具链未变，复用 $toolchain_ref" >&2
  fi
fi
if [ -z "$toolchain_ref" ]; then
  build_image toolchain skyloom-toolchain "$tag" \
    -f "$project_root/deploy/images/Dockerfile.toolchain" \
    --build-arg "FUSION_TOOLCHAIN_TAG=$tag" \
    "$project_root"
  toolchain_ref="$registry/skyloom-toolchain@$image_digest"
fi

build_image control-plane skyloom-control-plane "sha-$commit" --target control-plane "$project_root"
control_plane_ref="$registry/skyloom-control-plane@$image_digest"

build_image runtime skyloom-runtime "sha-$commit" --target runtime \
  --build-arg "FUSION_TOOLCHAIN_IMAGE=$toolchain_ref" "$project_root"
runtime_ref="$registry/skyloom-runtime@$image_digest"

result=$(printf '%s\n' "toolchain=$toolchain_ref" "controlPlane=$control_plane_ref" "runtime=$runtime_ref")
if [ -n "$env_file" ]; then
  mkdir -p "$(dirname -- "$env_file")"
  printf '%s\n' "$result" > "$env_file"
fi
if [ -n "$values_file" ]; then
  mkdir -p "$(dirname -- "$values_file")"
  cat > "$values_file" <<VALUES
# 由 deploy/images/build-release.sh 生成；source commit $commit
images:
  controlPlane: $control_plane_ref
  runtime: $runtime_ref
VALUES
fi
printf '%s\n' "$result"
