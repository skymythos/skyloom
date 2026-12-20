#!/usr/bin/env sh
# 构建并推送阿里云 ACK 所需的全量应用镜像（含 toolchain/control-plane/runtime、mcp-gateway，可选 lightrag 与 embedding-runtime）。
# 默认面向 linux/amd64，并支持 --arch arm64|amd64；日志写 stderr，结果写 stdout，可选输出 Helm values 文件。
set -eu

project_root=${FUSION_PROJECT_ROOT:-$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)}

usage() {
  echo "usage: $0 [--arch amd64|arm64] [--registry <prefix>] [--pull-registry <prefix>] [--cache none|registry] [--rebuild-toolchain] [--with-lightrag] [--with-embedding] [--embedding-asset <path>] [--npm-registry <url>] [--debian-mirror <url>] [--env-file <path>] [--values-file <path>]" >&2
  exit 2
}

sha256_file() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{print $1}'
  else
    shasum -a 256 "$1" | awk '{print $1}'
  fi
}

arch=${FUSION_ARCH:-amd64}
default_push_registry=swr.cn-north-4.myhuaweicloud.com/skymythos-zh
default_pull_registry=swr.cn-north-4.myhuaweicloud.com/skymythos-zh
registry=$default_push_registry
pull_registry=
cache=none
rebuild_toolchain=0
with_lightrag=0
with_embedding=0
embedding_asset=
npm_registry=${FUSION_NPM_REGISTRY:-https://registry.npmjs.org}
debian_mirror=${LIGHTRAG_DEBIAN_MIRROR:-https://deb.debian.org/debian}
env_file=
values_file=

while [ "$#" -gt 0 ]; do
  case "$1" in
    --arch) [ "$#" -ge 2 ] || usage; arch=$2; shift 2 ;;
    --registry) [ "$#" -ge 2 ] || usage; registry=$2; shift 2 ;;
    --pull-registry) [ "$#" -ge 2 ] || usage; pull_registry=$2; shift 2 ;;
    --cache) [ "$#" -ge 2 ] || usage; cache=$2; shift 2 ;;
    --rebuild-toolchain) rebuild_toolchain=1; shift ;;
    --with-lightrag) with_lightrag=1; shift ;;
    --with-embedding) with_embedding=1; shift ;;
    --embedding-asset) [ "$#" -ge 2 ] || usage; embedding_asset=$2; shift 2 ;;
    --npm-registry) [ "$#" -ge 2 ] || usage; npm_registry=$2; shift 2 ;;
    --debian-mirror) [ "$#" -ge 2 ] || usage; debian_mirror=$2; shift 2 ;;
    --env-file) [ "$#" -ge 2 ] || usage; env_file=$2; shift 2 ;;
    --values-file) [ "$#" -ge 2 ] || usage; values_file=$2; shift 2 ;;
    -h|--help) usage ;;
    *) usage ;;
  esac
done

case "$arch" in
  amd64|arm64) ;;
  *) echo "--arch 只能是 amd64 或 arm64" >&2; exit 2 ;;
esac
platform="linux/$arch"

if [ -z "$pull_registry" ]; then
  if [ "$registry" = "$default_push_registry" ]; then
    pull_registry=$default_pull_registry
  else
    pull_registry=$registry
  fi
fi

if ! printf '%s' "$registry" | grep -Eq '^[a-z0-9.:-]+(/[a-z0-9._-]+)*$'; then
  echo "--registry 必须是小写的镜像仓库前缀，例如 swr.cn-north-4.myhuaweicloud.com/skymythos-zh" >&2
  exit 2
fi
if ! printf '%s' "$pull_registry" | grep -Eq '^[a-z0-9.:-]+(/[a-z0-9._-]+)*$'; then
  echo "--pull-registry 必须是小写的镜像仓库前缀，例如 swr.cn-north-4.myhuaweicloud.com/skymythos-zh" >&2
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

read_digest() {
  image_digest=$(jq -r '."containerimage.digest"' "$tmp/$1.json")
  if ! printf '%s' "$image_digest" | grep -Eq '^sha256:[a-f0-9]{64}$'; then
    echo "$1 构建没有返回合法的 digest：$image_digest" >&2
    exit 1
  fi
}

rebuild_flag=
if [ "$rebuild_toolchain" = 1 ]; then
  rebuild_flag=--rebuild-toolchain
fi

# 1. 构建核心三镜像
# shellcheck disable=SC2086
"$project_root/deploy/images/build-release.sh" build \
  --platform "$platform" \
  --registry "$registry" \
  --cache "$cache" \
  --npm-registry "$npm_registry" \
  --env-file "$tmp/core.env" \
  $rebuild_flag >/dev/null

rewrite_ref() {
  printf '%s' "$1" | sed "s#^$registry/#$pull_registry/#"
}

toolchain_ref=$(rewrite_ref "$(awk -F= '$1 == "toolchain" {print $2}' "$tmp/core.env")")
control_plane_ref=$(rewrite_ref "$(awk -F= '$1 == "controlPlane" {print $2}' "$tmp/core.env")")
runtime_ref=$(rewrite_ref "$(awk -F= '$1 == "runtime" {print $2}' "$tmp/core.env")")

# 2. 构建并推送 MCP Gateway
cache_args=
if [ "$cache" = registry ]; then
  cache_args="--cache-from type=registry,ref=$registry/fusion-build-cache:mcp-gateway --cache-to type=registry,ref=$registry/fusion-build-cache:mcp-gateway,mode=max,image-manifest=true,oci-mediatypes=true"
fi
echo "构建 $registry/fusion-mcp-gateway:sha-$commit ($platform)" >&2
# shellcheck disable=SC2086
docker buildx build \
  --platform "$platform" --provenance=false --sbom=false --push \
  --metadata-file "$tmp/mcp-gateway.json" \
  $cache_args \
  -f "$project_root/components/mcp-gateway/Dockerfile" \
  --tag "$registry/fusion-mcp-gateway:sha-$commit" \
  "$project_root"
read_digest mcp-gateway
mcp_gateway_ref="$pull_registry/fusion-mcp-gateway@$image_digest"

# 3. 按需构建并推送 Fusion LightRAG Fork（锁定 upstream v1.5.6）
lightrag_ref=
if [ "$with_lightrag" = 1 ]; then
  command -v patch >/dev/null 2>&1 || { echo "缺少 patch" >&2; exit 1; }
  fork_dir="$project_root/components/control-plane/deploy/local/lightrag/fork"
  upstream_ref=v1.5.6
  upstream_commit=b33c6b0812cddf39206e48a9810112e51f025274
  lr_src="$tmp/lightrag-src"
  if [ -n "${LIGHTRAG_UPSTREAM_SOURCE_DIR:-}" ]; then
    test -d "$LIGHTRAG_UPSTREAM_SOURCE_DIR/.git"
    mkdir -p "$lr_src"
    cp -R "$LIGHTRAG_UPSTREAM_SOURCE_DIR/." "$lr_src/"
  else
    git clone --quiet --depth 1 --branch "$upstream_ref" https://github.com/HKUDS/LightRAG.git "$lr_src"
  fi
  actual_lr_commit=$(git -C "$lr_src" rev-parse HEAD)
  if [ "$actual_lr_commit" != "$upstream_commit" ]; then
    echo "LightRAG 上游 commit 不匹配：got=$actual_lr_commit want=$upstream_commit" >&2
    exit 1
  fi
  cp "$fork_dir/overlay/lightrag/api/fusion_internal.py" "$lr_src/lightrag/api/fusion_internal.py"
  cp "$fork_dir/overlay/lightrag/api/fusion_embedding.py" "$lr_src/lightrag/api/fusion_embedding.py"
  patch -s -d "$lr_src" -p1 < "$fork_dir/lightrag-server.patch"
  patch -s -d "$lr_src" -p1 < "$fork_dir/Dockerfile.base-images.patch"
  patch -s -d "$lr_src" -p1 < "$fork_dir/fusion-document-identity.patch"
  printf '\nRUN chmod 0755 /usr/local/bin/docker-entrypoint.sh\n' >> "$lr_src/Dockerfile"
  mkdir -p "$lr_src/offline-resources/spacy_models"
  if [ -n "${LIGHTRAG_OFFLINE_RESOURCES_DIR:-}" ]; then
    test -d "$LIGHTRAG_OFFLINE_RESOURCES_DIR/spacy_models"
    cp -R "$LIGHTRAG_OFFLINE_RESOURCES_DIR/spacy_models/." "$lr_src/offline-resources/spacy_models/"
  fi
  echo "构建 $registry/fusion-lightrag:v1.5.6-namespace.3 ($platform)" >&2
  docker buildx build \
    --platform "$platform" --provenance=false --sbom=false --push \
    --metadata-file "$tmp/lightrag.json" \
    --build-arg "BUN_CONFIG_REGISTRY=${npm_registry%/}/" \
    --build-arg "DEBIAN_MIRROR=$debian_mirror" \
    --label "org.opencontainers.image.revision=$upstream_commit" \
    --label "org.opencontainers.image.version=$upstream_ref" \
    --label "org.opencontainers.image.source=https://github.com/HKUDS/LightRAG" \
    --label "io.fusion.source-commit=$commit" \
    --label "io.fusion.lightrag.overlay=namespace.3" \
    --tag "$registry/fusion-lightrag:v1.5.6-namespace.3" \
    "$lr_src"
  read_digest lightrag
  lightrag_ref="$pull_registry/fusion-lightrag:v1.5.6-namespace.3@$image_digest"
fi

# 4. 按需构建并推送内置 Embedding Runtime（llama.cpp b10621）
embedding_ref=
if [ "$with_embedding" = 1 ]; then
  llama_release=b10621
  if [ "$arch" = "arm64" ]; then
    llama_asset=llama-b10621-bin-ubuntu-arm64.tar.gz
    llama_sha256=95940151be63492f70f659da420b268244cc83a6ee70e310d2600ccdb7ea4deb
  else
    llama_asset=llama-b10621-bin-ubuntu-x64.tar.gz
    llama_sha256=91d7b03ddae498a39f28fdb85d84d2b4a0fd3838d10b4f897e0ef8975bb9b583
  fi
  emb_ctx="$tmp/embedding-ctx"
  mkdir -p "$emb_ctx"
  if [ -n "$embedding_asset" ]; then
    test -f "$embedding_asset"
    cp "$embedding_asset" "$emb_ctx/llama.tar.gz"
  else
    command -v curl >/dev/null 2>&1 || { echo "缺少 curl" >&2; exit 1; }
    curl --fail --location --retry 5 --retry-all-errors \
      --output "$emb_ctx/llama.tar.gz" \
      "https://github.com/ggml-org/llama.cpp/releases/download/$llama_release/$llama_asset"
  fi
  actual_sha=$(sha256_file "$emb_ctx/llama.tar.gz")
  if [ "$actual_sha" != "$llama_sha256" ]; then
    echo "Embedding $arch 资产 SHA256 不匹配：got=$actual_sha want=$llama_sha256" >&2
    exit 1
  fi
  echo "构建 $registry/fusion-embedding-runtime:llama-$llama_release ($platform)" >&2
  docker buildx build \
    --platform "$platform" --provenance=false --sbom=false --push \
    --build-arg "LLAMA_RELEASE=$llama_release" \
    --build-arg "LLAMA_ASSET_SHA256=$llama_sha256" \
    --metadata-file "$tmp/embedding.json" \
    -f "$project_root/deploy/images/embedding-runtime.Dockerfile" \
    --tag "$registry/fusion-embedding-runtime:llama-$llama_release" \
    "$emb_ctx"
  read_digest embedding
  embedding_ref="$pull_registry/fusion-embedding-runtime@$image_digest"
fi

result=$(printf '%s\n' "toolchain=$toolchain_ref" "controlPlane=$control_plane_ref" "runtime=$runtime_ref" "mcpGateway=$mcp_gateway_ref")
if [ -n "$lightrag_ref" ]; then
  result=$(printf '%s\n%s\n' "$result" "lightrag=$lightrag_ref")
fi
if [ -n "$embedding_ref" ]; then
  result=$(printf '%s\n%s\n' "$result" "embedding=$embedding_ref")
fi

if [ -n "$env_file" ]; then
  mkdir -p "$(dirname -- "$env_file")"
  printf '%s\n' "$result" > "$env_file"
fi

if [ -n "$values_file" ]; then
  mkdir -p "$(dirname -- "$values_file")"
  cat > "$values_file" <<VALUES
# 由 deploy/aliyun/build-arm64-images.sh 生成；source commit $commit ($platform)
images:
  controlPlane: $control_plane_ref
  runtime: $runtime_ref
mcpGateway:
  image: $mcp_gateway_ref
VALUES
  if [ -n "$lightrag_ref" ]; then
    cat >> "$values_file" <<VALUES
lightrag:
  image: $lightrag_ref
VALUES
  fi
  if [ -n "$embedding_ref" ]; then
    cat >> "$values_file" <<VALUES
embedding:
  enabled: true
  image: $embedding_ref
VALUES
  fi
fi

printf '%s\n' "$result"
