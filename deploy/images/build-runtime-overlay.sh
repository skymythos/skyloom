#!/usr/bin/env sh
# 在已有 fusion-runtime 基础镜像上由用户自行从指定 npm 源叠加可选 Harness（claude / qwen）。
# 用法：
#   deploy/images/build-runtime-overlay.sh --base-image <runtime-image> --harnesses <claude|qwen|claude,qwen> --tag <target-image> [--npm-registry <url>] [--platform <p>] [--push] [--skip-smoke]
set -eu

project_root=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)

usage() {
  echo "usage: $0 --base-image <runtime-image> --harnesses <claude|qwen|claude,qwen> --tag <target-image> [--npm-registry <url>] [--platform <p>] [--push] [--skip-smoke]" >&2
  exit 2
}

base_image=
harnesses=
target_tag=
npm_registry=${FUSION_NPM_REGISTRY:-https://registry.npmjs.org}
platform=
push_image=0
skip_smoke=${FUSION_IMAGES_SKIP_SMOKE:-0}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --base-image) [ "$#" -ge 2 ] || usage; base_image=$2; shift 2 ;;
    --harnesses) [ "$#" -ge 2 ] || usage; harnesses=$2; shift 2 ;;
    --tag) [ "$#" -ge 2 ] || usage; target_tag=$2; shift 2 ;;
    --npm-registry) [ "$#" -ge 2 ] || usage; npm_registry=$2; shift 2 ;;
    --platform) [ "$#" -ge 2 ] || usage; platform=$2; shift 2 ;;
    --push) push_image=1; shift ;;
    --skip-smoke) skip_smoke=1; shift ;;
    *) usage ;;
  esac
done

[ -n "$base_image" ] && [ -n "$harnesses" ] && [ -n "$target_tag" ] || usage

if ! printf '%s' "$npm_registry" | grep -Eq '^https?://[^/@:?#]+(:[0-9]+)?(/[^?#]*)?$'; then
  echo "--npm-registry 必须是不含凭据、query 或 fragment 的 HTTP(S) 地址：$npm_registry" >&2
  exit 2
fi

enable_claude=0
enable_qwen=0
old_ifs=$IFS
IFS=,
for item in $harnesses; do
  trimmed=$(printf '%s' "$item" | tr -d '[:space:]')
  case "$trimmed" in
    claude) enable_claude=1 ;;
    qwen) enable_qwen=1 ;;
    "") ;;
    *)
      IFS=$old_ifs
      echo "不支持的可选 Harness：${trimmed}（仅支持 claude、qwen）" >&2
      exit 2
      ;;
  esac
done
IFS=$old_ifs

normalized=""
if [ "$enable_claude" = 1 ]; then normalized="claude"; fi
if [ "$enable_qwen" = 1 ]; then
  if [ -n "$normalized" ]; then normalized="$normalized,qwen"; else normalized="qwen"; fi
fi
if [ -z "$normalized" ]; then
  echo "--harnesses 至少需要指定 claude 或 qwen" >&2
  exit 2
fi

output_flag="--load"
if [ "$push_image" = 1 ]; then
  output_flag="--push"
fi

docker buildx build \
  ${platform:+--platform "$platform"} \
  --provenance=false --sbom=false \
  "$output_flag" \
  -f "$project_root/deploy/images/Dockerfile.runtime-overlay" \
  --build-arg "FUSION_BASE_RUNTIME_IMAGE=$base_image" \
  --build-arg "npm_config_registry=$npm_registry" \
  --build-arg "FUSION_ENABLE_CLAUDE=$enable_claude" \
  --build-arg "FUSION_ENABLE_QWEN=$enable_qwen" \
  --build-arg "FUSION_OPTIONAL_HARNESSES=$normalized" \
  --tag "$target_tag" \
  "$project_root"

if [ "$push_image" = 0 ] && [ "$skip_smoke" != 1 ]; then
  "$project_root/deploy/images/smoke-runtime-image.sh" "$target_tag"
fi

printf 'runtimeOverlay=%s\noptionalHarnesses=%s\n' "$target_tag" "$normalized"
