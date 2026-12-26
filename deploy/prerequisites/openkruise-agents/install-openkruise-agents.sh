#!/usr/bin/env sh
# 幂等安装 OpenKruise Agents（controller + E2B sandbox-manager 网关）。
set -eu

kube_context=${FUSION_KUBE_CONTEXT:-orbstack}
namespace=${OPENKRUISE_AGENTS_NAMESPACE:-sandbox-system}
chart_version=${OPENKRUISE_AGENTS_CHART_VERSION:-0.6.0}
e2b_domain=${OPENKRUISE_AGENTS_E2B_DOMAIN:-e2b.local}
chart_repo_name="openkruise"
chart_repo_url="https://openkruise.github.io/charts/"
dry_run=0
single_node="auto"
values_file=""

cleanup_values_file() {
  if [ -n "${values_file:-}" ]; then
    rm -f "$values_file"
  fi
}
trap cleanup_values_file EXIT INT TERM HUP

usage() {
  cat <<'EOF'
Usage: install-openkruise-agents.sh [options]

Options:
  --kube-context <ctx>   Kubernetes context name (default: orbstack / $FUSION_KUBE_CONTEXT)
  --namespace <ns>       Target namespace (default: sandbox-system)
  --version <ver>        OpenKruise Agents Helm chart version (default: 0.6.0)
  --e2b-domain <domain>  E2B sandbox data domain (default: e2b.local)
  --single-node          Force 1 replica and local-friendly memory requests (auto for orbstack)
  --ha                   Keep upstream HA replicaCount and 4Gi resource defaults even on orbstack
  --dry-run              Render commands/helm diff without applying cluster changes
  -h, --help             Show this help message

Environment:
  E2B_ADMIN_API_KEY      Optional existing E2B admin key (otherwise generated if missing)
EOF
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --kube-context)
      kube_context=${2:?--kube-context requires a value}
      shift 2
      ;;
    --namespace)
      namespace=${2:?--namespace requires a value}
      shift 2
      ;;
    --version)
      chart_version=${2:?--version requires a value}
      shift 2
      ;;
    --e2b-domain)
      e2b_domain=${2:?--e2b-domain requires a value}
      shift 2
      ;;
    --single-node)
      single_node="1"
      shift
      ;;
    --ha)
      single_node="0"
      shift
      ;;
    --dry-run)
      dry_run=1
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "unknown option: $1" >&2
      usage >&2
      exit 2
      ;;
  esac
done

for cmd in helm kubectl awk openssl mktemp chmod sed python3; do
  if ! command -v "$cmd" >/dev/null 2>&1; then
    echo "required command is missing: $cmd" >&2
    exit 1
  fi
done

if ! kubectl config get-contexts -o name | awk -v ctx="$kube_context" '$0 == ctx { found = 1 } END { exit !found }'; then
  echo "Kubernetes context not found: $kube_context" >&2
  exit 1
fi

helm repo add "$chart_repo_name" "$chart_repo_url" --force-update >/dev/null
helm repo update "$chart_repo_name" >/dev/null

if [ "$single_node" = "auto" ]; then
  if [ "$kube_context" = "orbstack" ]; then
    single_node="1"
  else
    single_node="0"
  fi
fi

dry_flag=""
wait_flag="--wait --timeout 5m"
if [ "$dry_run" -eq 1 ]; then
  dry_flag="--dry-run=server"
  wait_flag=""
fi

controller_extra_args=""
if [ "$single_node" = "1" ]; then
  controller_extra_args="--set replicaCount=1 --set resources.requests.cpu=200m --set resources.requests.memory=512Mi --set resources.limits.cpu=1 --set resources.limits.memory=1Gi"
fi

# shellcheck disable=SC2086
helm --kube-context "$kube_context" upgrade --install agents-sandbox-controller \
  "${chart_repo_name}/agents-sandbox-controller" \
  --version "$chart_version" \
  --namespace "$namespace" \
  --create-namespace \
  $controller_extra_args \
  $dry_flag $wait_flag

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

e2b_key=${E2B_ADMIN_API_KEY:-}
if [ -z "$e2b_key" ]; then
  e2b_key=$(resolve_existing_e2b_key)
fi
if [ -z "$e2b_key" ]; then
  e2b_key=$(openssl rand -hex 24)
fi

escape_yaml_sq() {
  printf '%s' "$1" | sed "s/'/''/g"
}

values_file=$(umask 077 && mktemp "${TMPDIR:-/tmp}/e2b-values.XXXXXX")
chmod 600 "$values_file"
cat > "$values_file" <<EOF
e2b:
  enableAuth: true
  domain: '$(escape_yaml_sq "$e2b_domain")'
  adminApiKey: '$(escape_yaml_sq "$e2b_key")'
EOF
if [ "$single_node" = "1" ]; then
  # OpenKruise sandbox-gateway passes gateway.resources.cpu directly to Envoy --concurrency (<uint32>) and GOMAXPROCS.
  cat >> "$values_file" <<'EOF'
replicaCount: 1
controller:
  resources:
    cpu: "1"
    memory: "512Mi"
gateway:
  replicaCount: 1
  resources:
    cpu: "1"
    memory: "512Mi"
EOF
fi

# shellcheck disable=SC2086
helm --kube-context "$kube_context" upgrade --install agents-sandbox-manager \
  "${chart_repo_name}/agents-sandbox-manager" \
  --version "$chart_version" \
  --namespace "$namespace" \
  --create-namespace \
  -f "$values_file" \
  $dry_flag $wait_flag

if [ "$dry_run" -eq 0 ]; then
  if kubectl --context "$kube_context" get configmap sandbox-injection-config -n "$namespace" >/dev/null 2>&1; then
    patch_json=$(
      kubectl --context "$kube_context" get configmap sandbox-injection-config -n "$namespace" -o json | python3 -c '
import json, sys

body = sys.stdin.read().strip()
if not body:
    sys.exit(0)
cm = json.loads(body)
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
  fusion_ns="${FUSION_NAMESPACE:-fusion}"
  kubectl --context "$kube_context" -n "$namespace" apply -f - <<EOF
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: fusion-sandbox-system-ingress
  namespace: ${namespace}
spec:
  podSelector: {}
  policyTypes:
    - Ingress
  ingress:
    - from:
        - namespaceSelector:
            matchLabels:
              kubernetes.io/metadata.name: ${namespace}
    - from:
        - namespaceSelector:
            matchLabels:
              kubernetes.io/metadata.name: ${fusion_ns}
          podSelector:
            matchLabels:
              app.kubernetes.io/name: fusion-control-plane
      ports:
        - protocol: TCP
          port: 8080
        - protocol: TCP
          port: 7788
    - from:
        - namespaceSelector:
            matchLabels:
              kubernetes.io/metadata.name: ${fusion_ns}
          podSelector:
            matchLabels:
              app.kubernetes.io/name: fusion-gateway-ingress
      ports:
        - protocol: TCP
          port: 7788
    - ports:
        - protocol: TCP
          port: 9443
        - protocol: TCP
          port: 9876
EOF
  echo "OpenKruise Agents (${chart_version}) ready in context=${kube_context} namespace=${namespace}"
  echo "Cluster E2B endpoint: http://sandbox-manager.${namespace}.svc.cluster.local:8080"
  echo "Cluster E2B envd proxy: sandbox-gateway.${namespace}.svc.cluster.local:7788"
fi
