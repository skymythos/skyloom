#!/usr/bin/env sh
# Build the independent OpenAI-compatible AI Gateway Embedding backend.
set -eu

project_root=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)
runtime_image=${FUSION_EMBEDDING_RUNTIME_IMAGE:-fusion-private/ai-gateway-embedding-runtime:llama-b10621}
target_arch=${FUSION_EMBEDDING_RUNTIME_ARCH:-$(uname -m)}
runtime_asset_path=${FUSION_EMBEDDING_RUNTIME_ASSET_PATH:-}
build_context=$(mktemp -d "${TMPDIR:-/tmp}/fusion-ai-gateway-embedding-runtime.XXXXXX")

cleanup() {
  rm -f "$build_context/llama.tar.gz"
  rmdir "$build_context"
}
trap cleanup EXIT

case "$target_arch" in
  arm64|aarch64)
    docker_platform=linux/arm64
    llama_asset=llama-b10621-bin-ubuntu-arm64.tar.gz
    llama_asset_sha256=95940151be63492f70f659da420b268244cc83a6ee70e310d2600ccdb7ea4deb
    ;;
  amd64|x86_64)
    docker_platform=linux/amd64
    llama_asset=llama-b10621-bin-ubuntu-x64.tar.gz
    llama_asset_sha256=91d7b03ddae498a39f28fdb85d84d2b4a0fd3838d10b4f897e0ef8975bb9b583
    ;;
  *)
    echo "Unsupported Embedding Runtime architecture: $target_arch" >&2
    exit 1
    ;;
esac

if [ "${FUSION_EMBEDDING_RUNTIME_REBUILD:-0}" != "1" ]; then
  current_release=$(docker image inspect "$runtime_image" --format '{{index .Config.Labels "ai.fusion.llama.release"}}' 2>/dev/null || true)
  current_asset_sha256=$(docker image inspect "$runtime_image" --format '{{index .Config.Labels "ai.fusion.llama.asset-sha256"}}' 2>/dev/null || true)
  current_model=$(docker image inspect "$runtime_image" --format '{{index .Config.Labels "ai.fusion.embedding-backend"}}' 2>/dev/null || true)
  if [ "$current_release" = b10621 ] && [ "$current_asset_sha256" = "$llama_asset_sha256" ] && [ "$current_model" = bge-m3 ]; then
    docker image inspect "$runtime_image" --format 'AI Gateway Embedding backend image ready: {{.Id}}'
    exit 0
  fi
fi

if [ -n "$runtime_asset_path" ]; then
  test -f "$runtime_asset_path"
  cp "$runtime_asset_path" "$build_context/llama.tar.gz"
else
  curl --fail --location --retry 5 --retry-all-errors \
    --output "$build_context/llama.tar.gz" \
    "https://github.com/ggml-org/llama.cpp/releases/download/b10621/$llama_asset"
fi
printf '%s  %s\n' "$llama_asset_sha256" "$build_context/llama.tar.gz" | sha256sum -c -

BUILDKIT_PROGRESS=plain docker build \
  --platform "$docker_platform" \
  --build-arg LLAMA_RELEASE=b10621 \
  --build-arg LLAMA_ASSET_SHA256="$llama_asset_sha256" \
  --file "$project_root/deploy/images/embedding-runtime.Dockerfile" \
  --tag "$runtime_image" \
  "$build_context"

docker image inspect "$runtime_image" --format 'AI Gateway Embedding backend image ready: {{.Id}}'
