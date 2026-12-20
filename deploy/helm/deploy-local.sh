#!/usr/bin/env bash
# 本地安装/升级复用同一 Chart 和密钥；--check 只预检，不输出含凭据的渲染清单。
set -eu

project_root=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)
private_values=${FUSION_HELM_VALUES:-}
kube_context=${FUSION_KUBE_CONTEXT:-minikube-ubuntu}
namespace=${FUSION_HELM_NAMESPACE:-fusion}
release=${FUSION_HELM_RELEASE:-fusion}
check_only=false
with_lyra=${FUSION_WITH_LYRA:-false}
lyra_chart=${FUSION_LYRA_CHART:-}
maas_secrets=${FUSION_MAAS_SECRETS:-}
extra_values=()
extra_files=()
positional_seen=false

usage() {
  cat <<'EOF'
用法：deploy/helm/deploy-local.sh [private-values.yaml] [-f site.yaml] [-f images.yaml] [--with-lyra] [--lyra-chart path] [--maas-secrets file] [--check]

在已有本地 Kubernetes 上一键安装或升级；默认 context=minikube-ubuntu、namespace/release=fusion。
minikube-ubuntu 使用 minikube.yaml；其他 context 保持 local.yaml，可用安装点 -f 覆盖。
私密文件也可通过 FUSION_HELM_VALUES 指定。-f/--values 可重复，按顺序覆盖配置；
最终始终强制 lightrag.required=true，不允许把缺少 LightRAG 的 bootstrap 当成完整部署。
--with-lyra 会自动桥接独立部署开源 lyra-gateway（ai-gateway Chart），共享 OIDC 与 integration Secret。
--check 仅检查集群前置和服务端 Helm 渲染，不安装或升级，不输出清单或凭据。

前置：已安装 Agent Sandbox Controller/CRD 和 NetworkPolicy 执行器，镜像已发布且固定 digest，
已准备 memory Secret、真实组织 ID 和模型配置。首次组织初始化见 deploy/helm/README.md。
EOF
}

fail() {
  echo "deploy-local: $*" >&2
  exit 2
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    -f|--values)
      [ "$#" -ge 2 ] || fail "$1 缺少文件路径"
      [ -f "$2" ] && [ -r "$2" ] || fail "附加 values 文件不可读：$2"
      extra_values+=(--values "$2")
      extra_files+=(-f "$2")
      shift 2
      ;;
    --with-lyra) with_lyra=true; shift ;;
    --lyra-chart) [ "$#" -ge 2 ] || fail "$1 缺少目录路径"; lyra_chart=$2; shift 2 ;;
    --maas-secrets) [ "$#" -ge 2 ] || fail "$1 缺少文件路径"; maas_secrets=$2; shift 2 ;;
    --check) check_only=true; shift ;;
    -h|--help) usage; exit 0 ;;
    -*) fail "未知参数 $1；使用 --help 查看用法" ;;
    *)
      [ "$positional_seen" = false ] || fail "只接受一个私密文件；附加配置请使用 -f"
      private_values=$1
      positional_seen=true
      shift
      ;;
  esac
done

[ -n "$private_values" ] && [ -f "$private_values" ] && [ -r "$private_values" ] \
  || fail "请通过首个位置参数或 FUSION_HELM_VALUES 提供可读的私密 values 文件"
for tool in helm kubectl jq; do
  command -v "$tool" >/dev/null 2>&1 || fail "缺少命令 $tool"
done

echo "预检：context=$kube_context namespace=$namespace release=$release"
kubectl --context "$kube_context" --request-timeout=10s get --raw=/readyz >/dev/null
kubectl --context "$kube_context" --request-timeout=10s get crd sandboxes.agents.x-k8s.io >/dev/null \
  || fail "Agent Sandbox CRD 不可用；请检查集群权限，首次安装见 deploy/prerequisites/agent-sandbox/README.md"

environment_values="$project_root/deploy/helm/environments/local.yaml"
if [ "$kube_context" = minikube-ubuntu ]; then
  environment_values="$project_root/deploy/helm/environments/minikube.yaml"
fi
helm_args=(upgrade --install "$release" "$project_root/deploy/helm/fusion-harness"
  --kube-context "$kube_context" \
  --namespace "$namespace" \
  --create-namespace \
  --values "$environment_values" \
  --values "$private_values")
# macOS 自带 Bash 3.2 在 nounset 下不能展开空数组，单文件调用也须保持兼容。
if [ "${#extra_values[@]}" -gt 0 ]; then
  helm_args+=("${extra_values[@]}")
fi
helm_args+=(--set lightrag.required=true
  --wait --wait-for-jobs --timeout "${FUSION_HELM_TIMEOUT:-10m}")

bridge_args=(--context "$kube_context" --namespace "$namespace" --private-values "$private_values" -f "$environment_values")
if [ "${#extra_files[@]}" -gt 0 ]; then
  bridge_args+=("${extra_files[@]}")
fi
if [ -n "$lyra_chart" ]; then bridge_args+=(--lyra-chart "$lyra_chart"); fi
if [ -n "$maas_secrets" ]; then bridge_args+=(--maas-secrets "$maas_secrets"); fi

if [ "$check_only" = true ]; then
  # 服务端渲染执行 PVC/凭据 lookup；抑制 stdout，避免 ConfigMap/Notes 等间接泄露凭据。
  helm "${helm_args[@]}" --dry-run=server --hide-secret >/dev/null
  if [ "$with_lyra" = true ]; then
    "$project_root/deploy/tools/deploy-lyra-bridge.sh" --phase check "${bridge_args[@]}"
  fi
  echo "预检通过；未执行安装/升级，未验证镜像拉取、Sandbox 隔离或模型业务。"
  exit 0
fi

if [ "$with_lyra" = true ]; then
  "$project_root/deploy/tools/deploy-lyra-bridge.sh" --phase pre-secrets "${bridge_args[@]}"
fi

helm "${helm_args[@]}"

if [ "$with_lyra" = true ]; then
  "$project_root/deploy/tools/deploy-lyra-bridge.sh" --phase install "${bridge_args[@]}"
fi

"$project_root/deploy/tools/check-capability-materializer-deployment.sh" \
  --context "$kube_context" --namespace "$namespace" --release "$release"
echo "安装/升级及部署配置检查通过；真实模型、Knowledge 和 Sandbox 业务仍需按部署说明验收。"
