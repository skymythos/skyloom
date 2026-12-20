#!/usr/bin/env sh
# 在阿里云 ACK 上以单副本 + 轻量 requests + ARM64 调度安装 OpenKruise Agents（controller + E2B sandbox-manager/gateway）。
set -eu

kube_context=${FUSION_KUBE_CONTEXT:-}
namespace=${OPENKRUISE_AGENTS_NAMESPACE:-sandbox-system}
chart_version=${OPENKRUISE_AGENTS_CHART_VERSION:-0.6.0}
e2b_domain=${OPENKRUISE_AGENTS_E2B_DOMAIN:-e2b.local}
arch=${OPENKRUISE_AGENTS_ARCH:-amd64}
registry_prefix=${OPENKRUISE_AGENTS_REGISTRY_PREFIX:-${OPENKRUISE_AGENTS_ACR_PREFIX:-swr.cn-north-4.myhuaweicloud.com/skymythos-zh}}
if [ "${OPENKRUISE_AGENTS_PULL_SECRET+set}" = "set" ]; then
  pull_secret=$OPENKRUISE_AGENTS_PULL_SECRET
else
  pull_secret=fusion-swr-pull
fi
chart_repo_name="openkruise"
chart_repo_url="https://openkruise.github.io/charts/"
dry_run=0
ctrl_values=""
mgr_values=""

cleanup() {
  [ -n "${ctrl_values:-}" ] && rm -f "$ctrl_values"
  [ -n "${mgr_values:-}" ] && rm -f "$mgr_values"
}
trap cleanup EXIT INT TERM HUP

usage() {
  cat <<'EOF'
Usage: install-openkruise-single.sh [options]

Options:
  --kube-context <ctx>       Kubernetes context name (required unless $FUSION_KUBE_CONTEXT is set)
  --namespace <ns>           Target namespace (default: sandbox-system)
  --version <ver>            OpenKruise Agents Helm chart version (default: 0.6.0)
  --e2b-domain <domain>      E2B sandbox data domain (default: e2b.local)
  --arch <arch>              Node architecture selector (default: amd64)
  --registry-prefix <prefix> Private registry prefix for single-segment repos (empty string keeps upstream)
  --acr-prefix <prefix>      Alias for --registry-prefix
  --pull-secret <name>       imagePullSecret name in target namespace (default: fusion-swr-pull; empty disables)
  --dry-run                  Render helm dry-run without applying cluster changes
  -h, --help                 Show this help message

Environment:
  E2B_ADMIN_API_KEY          Optional existing E2B admin key (otherwise reused from Secret or generated)
EOF
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --kube-context) kube_context=${2:?--kube-context requires a value}; shift 2 ;;
    --namespace) namespace=${2:?--namespace requires a value}; shift 2 ;;
    --version) chart_version=${2:?--version requires a value}; shift 2 ;;
    --e2b-domain) e2b_domain=${2:?--e2b-domain requires a value}; shift 2 ;;
    --arch) arch=${2:?--arch requires a value}; shift 2 ;;
    --registry-prefix|--acr-prefix) registry_prefix=${2-}; shift 2 ;;
    --pull-secret) pull_secret=${2-}; shift 2 ;;
    --dry-run) dry_run=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "unknown option: $1" >&2; usage >&2; exit 2 ;;
  esac
done

case "$arch" in
  arm64) runtime_tag="v0.6.0-alpha2" ;;
  amd64) runtime_tag="v0.3.0" ;;
  *) echo "unsupported --arch: $arch (expected arm64 or amd64)" >&2; exit 2 ;;
esac

for cmd in helm kubectl awk openssl mktemp chmod sed python3; do
  command -v "$cmd" >/dev/null 2>&1 || { echo "required command is missing: $cmd" >&2; exit 1; }
done

[ -n "$kube_context" ] || { echo "missing --kube-context or FUSION_KUBE_CONTEXT" >&2; exit 2; }
if ! kubectl config get-contexts -o name | awk -v ctx="$kube_context" '$0 == ctx { found = 1 } END { exit !found }'; then
  echo "Kubernetes context not found: $kube_context" >&2
  exit 1
fi

escape_yaml_sq() {
  printf '%s' "$1" | sed "s/'/''/g"
}

resolve_existing_e2b_key() {
  existing_key=""
  if secret_json=$(kubectl --context "$kube_context" get secret e2b-key-store -n "$namespace" -o json 2>/dev/null); then
    existing_key=$(
      printf '%s' "$secret_json" | python3 -c '
import base64, json, sys

raw = sys.stdin.read().strip()
if not raw:
    sys.exit(0)
data = json.loads(raw).get("data") or {}
legacy = data.get("admin-api-key")
if legacy:
    val = base64.b64decode(legacy).decode("utf-8", errors="ignore").strip()
    if val:
        print(val, end="")
        sys.exit(0)

entries = []
for k, v in sorted(data.items()):
    if not v:
        continue
    try:
        obj = json.loads(base64.b64decode(v).decode("utf-8", errors="ignore"))
    except Exception:
        continue
    if not isinstance(obj, dict):
        continue
    key_val = obj.get("key")
    if isinstance(key_val, str) and key_val.strip():
        entries.append((k, obj, key_val.strip()))

for k, obj, key_val in entries:
    if k == "550e8400-e29b-41d4-a716-446655440000":
        print(key_val, end="")
        sys.exit(0)

for _, obj, key_val in entries:
    team = obj.get("team")
    team_name = team.get("name") if isinstance(team, dict) else None
    if obj.get("name") == "admin" or team_name == "admin":
        print(key_val, end="")
        sys.exit(0)

if entries:
    print(entries[0][2], end="")
' 2>/dev/null || true
    )
  fi
  if [ -z "$existing_key" ] && runtime_json=$(kubectl --context "$kube_context" get secret agents-sandbox-manager-runtime-config -n "$namespace" -o json 2>/dev/null); then
    existing_key=$(
      printf '%s' "$runtime_json" | python3 -c '
import base64, json, sys

raw = sys.stdin.read().strip()
if not raw:
    sys.exit(0)
data = json.loads(raw).get("data") or {}
encoded = data.get("E2B_ADMIN_KEY")
if encoded:
    val = base64.b64decode(encoded).decode("utf-8", errors="ignore").strip()
    if val:
        print(val, end="")
' 2>/dev/null || true
    )
  fi
  printf '%s' "$existing_key"
}

helm repo add "$chart_repo_name" "$chart_repo_url" --force-update >/dev/null
helm repo update "$chart_repo_name" >/dev/null

dry_flag=""
wait_flag="--wait --timeout 5m"
if [ "$dry_run" -eq 1 ]; then
  dry_flag="--dry-run=server"
  wait_flag=""
fi
apply_flag=""
if helm upgrade --help 2>&1 | grep -q -- '--server-side'; then
  apply_flag="--server-side=false"
fi

reg_clean=${registry_prefix%/}
ctrl_values=$(umask 077 && mktemp "${TMPDIR:-/tmp}/ok-ctrl-values.XXXXXX")
chmod 600 "$ctrl_values"
cat > "$ctrl_values" <<EOF
replicaCount: 1
controllerManager:
  replicas: 1
  manager:
    resources:
      requests:
        cpu: 100m
        memory: 256Mi
      limits:
        cpu: "2"
        memory: 4Gi
resources:
  requests:
    cpu: 100m
    memory: 256Mi
  limits:
    cpu: "2"
    memory: 4Gi
nodeSelector:
  kubernetes.io/arch: '$(escape_yaml_sq "$arch")'
agentRuntime:
  image:
    tag: '$(escape_yaml_sq "$runtime_tag")'
EOF
if [ -n "$reg_clean" ]; then
  cat >> "$ctrl_values" <<EOF
    repository: '$(escape_yaml_sq "$reg_clean/kruise-agent-runtime")'
image:
  registry: ""
  repository: '$(escape_yaml_sq "$reg_clean/kruise-agent-sandbox-controller")'
commitJob:
  image:
    repository: '$(escape_yaml_sq "$reg_clean/kruise-commit-job")'
EOF
fi
if [ -n "$pull_secret" ]; then
  cat >> "$ctrl_values" <<EOF
imagePullSecrets:
  - name: '$(escape_yaml_sq "$pull_secret")'
EOF
fi

# shellcheck disable=SC2086
helm --kube-context "$kube_context" upgrade --install agents-sandbox-controller \
  "${chart_repo_name}/agents-sandbox-controller" \
  --version "$chart_version" \
  --namespace "$namespace" \
  --create-namespace \
  -f "$ctrl_values" \
  $dry_flag $wait_flag $apply_flag

e2b_key=${E2B_ADMIN_API_KEY:-}
if [ -z "$e2b_key" ]; then
  e2b_key=$(resolve_existing_e2b_key)
fi
if [ -z "$e2b_key" ]; then
  e2b_key=$(openssl rand -hex 24)
fi

mgr_values=$(umask 077 && mktemp "${TMPDIR:-/tmp}/ok-mgr-values.XXXXXX")
chmod 600 "$mgr_values"
cat > "$mgr_values" <<EOF
replicaCount: 1
service:
  type: ClusterIP
controller:
  resources:
    cpu: 500m
    memory: 512Mi
EOF
if [ -n "$reg_clean" ]; then
  cat >> "$mgr_values" <<EOF
  repository: '$(escape_yaml_sq "$reg_clean/kruise-sandbox-manager")'
EOF
fi
cat >> "$mgr_values" <<EOF
nodeSelector:
  kubernetes.io/arch: '$(escape_yaml_sq "$arch")'
gateway:
  replicaCount: 1
  service:
    type: ClusterIP
  resources:
    cpu: "1"
    memory: 512Mi
  nodeSelector:
    kubernetes.io/arch: '$(escape_yaml_sq "$arch")'
EOF
if [ -n "$reg_clean" ]; then
  cat >> "$mgr_values" <<EOF
  image:
    repository: '$(escape_yaml_sq "$reg_clean/kruise-sandbox-gateway")'
EOF
fi
if [ -n "$pull_secret" ]; then
  cat >> "$mgr_values" <<EOF
  imagePullSecrets:
    - name: '$(escape_yaml_sq "$pull_secret")'
imagePullSecrets:
  - name: '$(escape_yaml_sq "$pull_secret")'
EOF
fi
if [ -n "$reg_clean" ]; then
  cat >> "$mgr_values" <<EOF
image:
  registry: ""
EOF
fi
cat >> "$mgr_values" <<EOF
e2b:
  enableAuth: true
  domain: '$(escape_yaml_sq "$e2b_domain")'
  adminApiKey: '$(escape_yaml_sq "$e2b_key")'
EOF

# shellcheck disable=SC2086
helm --kube-context "$kube_context" upgrade --install agents-sandbox-manager \
  "${chart_repo_name}/agents-sandbox-manager" \
  --version "$chart_version" \
  --namespace "$namespace" \
  --create-namespace \
  -f "$mgr_values" \
  $dry_flag $wait_flag $apply_flag

if [ "$dry_run" -eq 0 ]; then
  if kubectl --context "$kube_context" get configmap sandbox-injection-config -n "$namespace" >/dev/null 2>&1; then
    patch_json=$(
      kubectl --context "$kube_context" get configmap sandbox-injection-config -n "$namespace" -o json | python3 -c '
import json, sys

cm = json.load(sys.stdin)
raw = cm.get("data", {}).get("agent-runtime")
if not raw:
    sys.exit(0)
cfg = json.loads(raw)
desired = {
    "runAsNonRoot": True,
    "runAsUser": 10001,
    "runAsGroup": 10001,
    "allowPrivilegeEscalation": False,
    "capabilities": {"drop": ["ALL"]},
}
changed = False
for c in cfg.get("csiSidecar", []):
    if c.get("securityContext") != desired:
        c["securityContext"] = desired
        changed = True
if changed:
    sys.stdout.write(json.dumps({"data": {"agent-runtime": json.dumps(cfg, indent=2)}}))
'
    )
    if [ -n "$patch_json" ]; then
      kubectl --context "$kube_context" patch configmap sandbox-injection-config -n "$namespace" --type=merge -p "$patch_json" >/dev/null
      kubectl --context "$kube_context" rollout restart deployment/agents-sandbox-controller -n "$namespace" >/dev/null
    fi
  fi
  kubectl --context "$kube_context" rollout status deployment/agents-sandbox-controller -n "$namespace" --timeout=5m
  kubectl --context "$kube_context" rollout status deployment/agents-sandbox-manager -n "$namespace" --timeout=5m
  kubectl --context "$kube_context" rollout status deployment/sandbox-gateway -n "$namespace" --timeout=5m
  echo "OpenKruise Agents (${chart_version}, single-replica ${arch}) ready in context=${kube_context} namespace=${namespace}"
  echo "Cluster E2B endpoint: http://sandbox-manager.${namespace}.svc.cluster.local:8080"
  echo "Cluster E2B envd proxy: sandbox-gateway.${namespace}.svc.cluster.local:7788"
fi
