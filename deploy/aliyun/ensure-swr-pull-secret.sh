#!/usr/bin/env sh
# 从环境变量或本机 Docker credential store 读取单个目标仓库凭据，
# 在指定 Kubernetes 命名空间幂等创建或更新最小权限的 dockerconfigjson Pull Secret。
# 严禁回显或通过 CLI 参数传递任何口令。
set -eu

kube_context=${FUSION_KUBE_CONTEXT:-}
registry=${FUSION_PULL_REGISTRY_HOST:-swr.cn-north-4.myhuaweicloud.com}
secret_name=${FUSION_PULL_SECRET:-fusion-swr-pull}
namespaces=${FUSION_PULL_SECRET_NAMESPACES:-kube-system,fusion,sandbox-system,agent-sandbox-system}

usage() {
  cat <<'EOF'
Usage: ensure-swr-pull-secret.sh [options]

Options:
  --kube-context <ctx>   Kubernetes context name (required unless $FUSION_KUBE_CONTEXT is set)
  --registry <host>      Registry hostname (default: swr.cn-north-4.myhuaweicloud.com)
  --secret-name <name>   Secret name (default: fusion-swr-pull)
  --namespaces <csv>     Comma-separated namespaces (default: kube-system,fusion,sandbox-system,agent-sandbox-system)
  -h, --help             Show this help message
EOF
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --kube-context) kube_context=${2:?--kube-context requires a value}; shift 2 ;;
    --registry) registry=${2:?--registry requires a value}; shift 2 ;;
    --secret-name) secret_name=${2:?--secret-name requires a value}; shift 2 ;;
    --namespaces) namespaces=${2:?--namespaces requires a value}; shift 2 ;;
    -h|--help) usage; exit 0 ;;
    *) echo "unknown option: $1" >&2; usage >&2; exit 2 ;;
  esac
done

for cmd in kubectl jq base64 awk tr mktemp chmod; do
  command -v "$cmd" >/dev/null 2>&1 || { echo "required command is missing: $cmd" >&2; exit 1; }
done

[ -n "$kube_context" ] || { echo "missing --kube-context or FUSION_KUBE_CONTEXT" >&2; exit 2; }
if ! kubectl config get-contexts -o name | awk -v ctx="$kube_context" '$0 == ctx { found = 1 } END { exit !found }'; then
  echo "Kubernetes context not found: $kube_context" >&2
  exit 1
fi

tmp_dir=$(umask 077 && mktemp -d "${TMPDIR:-/tmp}/fusion-pull-secret.XXXXXX")
cleanup() {
  rm -rf "$tmp_dir"
}
trap cleanup EXIT INT TERM HUP

auth_b64=""
if [ -n "${SWR_USERNAME:-}" ] && [ -n "${SWR_PASSWORD:-}" ]; then
  auth_b64=$(printf '%s:%s' "$SWR_USERNAME" "$SWR_PASSWORD" | base64 | tr -d '\n')
else
  docker_cfg=${DOCKER_CONFIG:-"${HOME}/.docker"}/config.json
  [ -f "$docker_cfg" ] || { echo "Docker config not found: $docker_cfg" >&2; exit 1; }
  helper=$(jq -r --arg reg "$registry" '(.credHelpers[$reg] // .credsStore // "")' "$docker_cfg")
  if [ -n "$helper" ]; then
    helper_bin="docker-credential-${helper}"
    command -v "$helper_bin" >/dev/null 2>&1 || { echo "credential helper missing: $helper_bin" >&2; exit 1; }
    cred_file="$tmp_dir/cred.json"
    (umask 077 && printf '%s\n' "$registry" | "$helper_bin" get > "$cred_file")
    user=$(jq -r '.Username // ""' "$cred_file")
    pass=$(jq -r '.Secret // ""' "$cred_file")
    rm -f "$cred_file"
    [ -n "$user" ] && [ -n "$pass" ] || { echo "empty credentials for $registry from $helper_bin" >&2; exit 1; }
    auth_b64=$(printf '%s:%s' "$user" "$pass" | base64 | tr -d '\n')
    unset user pass
  else
    auth_b64=$(jq -r --arg reg "$registry" '.auths[$reg].auth // ""' "$docker_cfg")
    [ -n "$auth_b64" ] || { echo "no credentials found for $registry in $docker_cfg" >&2; exit 1; }
  fi
fi

cfg_file="$tmp_dir/dockerconfig.json"
(umask 077 && jq -nc --arg reg "$registry" --arg auth "$auth_b64" '{auths: {($reg): {auth: $auth}}}' > "$cfg_file")
unset auth_b64
chmod 0600 "$cfg_file"

ns_list=$(printf '%s' "$namespaces" | tr ',' ' ')
for ns in $ns_list; do
  [ -n "$ns" ] || continue
  kubectl --context "$kube_context" create namespace "$ns" --dry-run=client -o yaml |
    kubectl --context "$kube_context" apply -f - >/dev/null
  kubectl --context "$kube_context" -n "$ns" create secret generic "$secret_name" \
    --type=kubernetes.io/dockerconfigjson \
    --from-file=".dockerconfigjson=${cfg_file}" \
    --dry-run=client -o yaml |
    kubectl --context "$kube_context" apply -f - >/dev/null
  echo "Synchronized secret ${ns}/${secret_name} for ${registry} in ${kube_context}."
done
