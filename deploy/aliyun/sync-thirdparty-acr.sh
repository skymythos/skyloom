#!/usr/bin/env sh
# 将 Fusion 阿里云 ACK 部署所需的第三方基础镜像按指定架构同步到私有镜像仓库（默认华为云 SWR 单段仓库名 <registry>/<repo>:<tag>）。
# 输出可选择写入 --values-file（锁定 @sha256 digest）。
set -eu

usage() {
  echo "usage: $0 [--push-registry <prefix>] [--pull-registry <prefix>] [--arch arm64|amd64] [--values-file <path>]" >&2
  exit 2
}

push_registry=swr.cn-north-4.myhuaweicloud.com/skymythos-zh
pull_registry=
arch=${FUSION_ARCH:-amd64}
values_file=

while [ "$#" -gt 0 ]; do
  case "$1" in
    --push-registry) [ "$#" -ge 2 ] || usage; push_registry=$2; shift 2 ;;
    --pull-registry) [ "$#" -ge 2 ] || usage; pull_registry=$2; shift 2 ;;
    --arch) [ "$#" -ge 2 ] || usage; arch=$2; shift 2 ;;
    --values-file) [ "$#" -ge 2 ] || usage; values_file=$2; shift 2 ;;
    -h|--help) usage ;;
    *) usage ;;
  esac
done

case "$arch" in arm64|amd64) ;; *) echo "--arch 只能是 arm64 或 amd64" >&2; exit 2 ;; esac
if [ -z "$pull_registry" ]; then
  pull_registry=$push_registry
fi

for cmd in docker jq; do
  command -v "$cmd" >/dev/null 2>&1 || { echo "缺少命令: $cmd" >&2; exit 1; }
done
docker buildx version >/dev/null 2>&1 || { echo "缺少 docker buildx" >&2; exit 1; }

sync_image() {
  src=$1
  repo=$2
  tag=$3
  push_ref="$push_registry/$repo:$tag"
  pull_src=$src
  plat_digest=$(docker buildx imagetools inspect "$src" --format '{{json .Manifest}}' 2>/dev/null | jq -r --arg arch "$arch" '.manifests[]? | select(.platform.os=="linux" and .platform.architecture==$arch) | .digest' | head -n 1 || true)
  if printf '%s' "$plat_digest" | grep -Eq '^sha256:[a-f0-9]{64}$'; then
    src_no_digest=${src%@*}
    pull_src="${src_no_digest}@${plat_digest}"
  fi
  echo "同步 ($arch) $pull_src -> $push_ref" >&2
  docker pull --platform "linux/$arch" "$pull_src" >/dev/null
  docker tag "$pull_src" "$push_ref"
  docker push "$push_ref" >/dev/null
  digest=$(docker buildx imagetools inspect "$push_ref" --format '{{json .Manifest}}' | jq -r .digest)
  if ! printf '%s' "$digest" | grep -Eq '^sha256:[a-f0-9]{64}$'; then
    echo "无法解析 $push_ref 的 digest: $digest" >&2
    exit 1
  fi
  SYNCED_REF="$pull_registry/$repo@$digest"
}

sync_image "pgvector/pgvector:pg16" "pgvector" "pg16"
pg_ref=$SYNCED_REF
sync_image "greptime/greptimedb:v1.1.4" "greptimedb" "v1.1.4"
greptime_ref=$SYNCED_REF
sync_image "otel/opentelemetry-collector-contrib:0.158.0@sha256:c5918f78992ee73b0d6f0e599423ac5ec52dd5d9726733114d6eca53d5a32ed5" "opentelemetry-collector-contrib" "0.158.0"
otel_ref=$SYNCED_REF
sync_image "curlimages/curl:8.12.1@sha256:94e9e444bcba979c2ea12e27ae39bee4cd10bc7041a472c4727a558e213744e6" "curl" "8.12.1"
curl_ref=$SYNCED_REF
sync_image "docker.io/openkruise/agent-sandbox-controller:v0.6.0" "kruise-agent-sandbox-controller" "v0.6.0"
kruise_ctrl_ref=$SYNCED_REF
if [ "$arch" = "arm64" ]; then
  sync_image "docker.io/openkruise/agent-runtime:v0.6.0-alpha2" "kruise-agent-runtime" "v0.6.0-alpha2"
else
  sync_image "docker.io/openkruise/agent-runtime:v0.3.0" "kruise-agent-runtime" "v0.3.0"
fi
kruise_rt_ref=$SYNCED_REF
sync_image "docker.io/openkruise/commit-job:v0.6.0" "kruise-commit-job" "v0.6.0"
kruise_commit_ref=$SYNCED_REF
sync_image "docker.io/openkruise/sandbox-manager:v0.6.0" "kruise-sandbox-manager" "v0.6.0"
kruise_mgr_ref=$SYNCED_REF
sync_image "docker.io/openkruise/sandbox-gateway:v0.6.0" "kruise-sandbox-gateway" "v0.6.0"
kruise_gw_ref=$SYNCED_REF
sync_image "registry.k8s.io/agent-sandbox/agent-sandbox-controller:v0.5.4" "k8s-agent-sandbox-controller" "v0.5.4"
k8s_ctrl_ref=$SYNCED_REF

if [ -n "$values_file" ]; then
  mkdir -p "$(dirname -- "$values_file")"
  cat > "$values_file" <<VALUES
# 由 deploy/aliyun/sync-thirdparty-acr.sh 生成 (arch=$arch)
postgresql:
  image: $pg_ref
observability:
  greptimeDB:
    image: $greptime_ref
  collector:
    image: $otel_ref
    initImage: $curl_ref
embedding:
  fetcher:
    image: $curl_ref
VALUES
fi

printf '%s\n' \
  "postgresql=$pg_ref" \
  "greptimeDB=$greptime_ref" \
  "otelCollector=$otel_ref" \
  "curl=$curl_ref" \
  "kruiseAgentSandboxController=$kruise_ctrl_ref" \
  "kruiseAgentRuntime=$kruise_rt_ref" \
  "kruiseCommitJob=$kruise_commit_ref" \
  "kruiseSandboxManager=$kruise_mgr_ref" \
  "kruiseSandboxGateway=$kruise_gw_ref" \
  "k8sAgentSandboxController=$k8s_ctrl_ref"
