#!/usr/bin/env sh
# 安装阿里云 ACK 所需的 Agent Sandbox v0.5.4 Controller，将镜像替换到私有仓库两级单段路径（默认华为云 SWR），
# 配置 arm64 调度与 imagePullSecrets，并跳过仅面向 Kind/OrbStack 的 kube-network-policies。
set -eu

kube_context=${FUSION_KUBE_CONTEXT:-}
runtime_class=${FUSION_SANDBOX_RUNTIME_CLASS:-gvisor}
registry_prefix=${FUSION_REGISTRY_PREFIX:-${FUSION_ACR_PREFIX:-swr.cn-north-4.myhuaweicloud.com/skymythos-zh}}
if [ "${FUSION_PULL_SECRET+set}" = "set" ]; then
  pull_secret=$FUSION_PULL_SECRET
else
  pull_secret=fusion-swr-pull
fi
arch=${FUSION_ARCH:-amd64}

agent_sandbox_version="v0.5.4"
agent_sandbox_url="https://github.com/kubernetes-sigs/agent-sandbox/releases/download/${agent_sandbox_version}/sandbox.yaml"
agent_sandbox_sha256="51e3610f235b58abd465280682d366d3d0fed8972489bf6a800d707988d24c3e"
cache_base=${XDG_CACHE_HOME:-"${HOME}/.cache"}/fusion-agent-sandbox
agent_manifest="${cache_base}/agent-sandbox/${agent_sandbox_version}/sandbox.yaml"
patched_manifest=""

cleanup() {
  [ -n "${patched_manifest:-}" ] && rm -f "$patched_manifest"
}
trap cleanup EXIT INT TERM HUP

usage() {
  cat <<'EOF'
Usage: install-agent-sandbox-acr.sh [options]

Options:
  --kube-context <ctx>       Kubernetes context name (required unless $FUSION_KUBE_CONTEXT is set)
  --runtime-class <name>     Expected RuntimeClass (default: gvisor; use default to skip check)
  --registry-prefix <prefix> Registry prefix (default: swr.cn-north-4.myhuaweicloud.com/skymythos-zh)
  --acr-prefix <prefix>      Alias for --registry-prefix
  --pull-secret <name>       imagePullSecret name in agent-sandbox-system (default: fusion-swr-pull; empty disables)
  --arch <arch>              Node architecture selector for controller (default: amd64)
  -h, --help                 Show this help message
EOF
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --kube-context) kube_context=${2:?--kube-context requires a value}; shift 2 ;;
    --runtime-class) runtime_class=${2:?--runtime-class requires a value}; shift 2 ;;
    --registry-prefix|--acr-prefix) registry_prefix=${2:?--registry-prefix requires a value}; shift 2 ;;
    --pull-secret) pull_secret=${2-}; shift 2 ;;
    --arch) arch=${2:?--arch requires a value}; shift 2 ;;
    -h|--help) usage; exit 0 ;;
    *) echo "unknown option: $1" >&2; usage >&2; exit 2 ;;
  esac
done

sha256_file() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{print $1}'
  else
    shasum -a 256 "$1" | awk '{print $1}'
  fi
}

for cmd in curl kubectl awk grep sed mktemp; do
  command -v "$cmd" >/dev/null 2>&1 || { echo "required command is missing: $cmd" >&2; exit 1; }
done

[ -n "$kube_context" ] || { echo "missing --kube-context or FUSION_KUBE_CONTEXT" >&2; exit 2; }
if ! kubectl config get-contexts -o name | awk -v ctx="$kube_context" '$0 == ctx { found = 1 } END { exit !found }'; then
  echo "Kubernetes context not found: $kube_context" >&2
  exit 1
fi
if [ "$runtime_class" != default ] && ! kubectl --context "$kube_context" get "runtimeclass/${runtime_class}" >/dev/null 2>&1; then
  echo "RuntimeClass is unavailable in ${kube_context}: ${runtime_class}" >&2
  exit 1
fi

mkdir -p "$(dirname -- "$agent_manifest")"
if [ ! -f "$agent_manifest" ] || [ "$(sha256_file "$agent_manifest")" != "$agent_sandbox_sha256" ]; then
  temporary="${agent_manifest}.partial"
  umask 077
  curl --fail --location --retry 3 --proto '=https' --tlsv1.2 --output "$temporary" "$agent_sandbox_url"
  if [ "$(sha256_file "$temporary")" != "$agent_sandbox_sha256" ]; then
    echo "checksum mismatch for $agent_sandbox_url" >&2
    exit 1
  fi
  mv "$temporary" "$agent_manifest"
fi

reg_clean=${registry_prefix%/}
patched_manifest=$(umask 077 && mktemp "${TMPDIR:-/tmp}/agent-sandbox-reg.XXXXXX.yaml")
sed "s#registry.k8s.io/agent-sandbox/agent-sandbox-controller:${agent_sandbox_version}#${reg_clean}/k8s-agent-sandbox-controller:${agent_sandbox_version}#g" \
  "$agent_manifest" > "$patched_manifest"

kubectl --context "$kube_context" apply -f "$patched_manifest"
if [ -n "$pull_secret" ]; then
  patch_json="{\"spec\":{\"template\":{\"spec\":{\"nodeSelector\":{\"kubernetes.io/arch\":\"${arch}\"},\"imagePullSecrets\":[{\"name\":\"${pull_secret}\"}]}}}}"
else
  patch_json="{\"spec\":{\"template\":{\"spec\":{\"nodeSelector\":{\"kubernetes.io/arch\":\"${arch}\"}}}}}"
fi
kubectl --context "$kube_context" -n agent-sandbox-system patch deployment/agent-sandbox-controller \
  --type merge -p "$patch_json"
kubectl --context "$kube_context" rollout status deployment/agent-sandbox-controller -n agent-sandbox-system --timeout=5m
kubectl --context "$kube_context" get crd sandboxes.agents.x-k8s.io >/dev/null
echo "Agent Sandbox ${agent_sandbox_version} (${reg_clean}/k8s-agent-sandbox-controller:${agent_sandbox_version}, arch=${arch}) ready in ${kube_context}."
