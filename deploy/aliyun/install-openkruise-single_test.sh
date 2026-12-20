#!/usr/bin/env bash
# 离线回归测试 deploy/aliyun/install-openkruise-single.sh：验证单副本、ClusterIP、ARM64、无重复 YAML 键与凭据隔离。
set -euo pipefail
root=$(cd "$(dirname "$0")/../.." && pwd)
fixture=$(mktemp -d)
trap 'rm -rf "$fixture"' EXIT

mkdir -p "$fixture/bin" "$fixture/tmp" "$fixture/captured"

cat > "$fixture/bin/kubectl" <<'MOCK'
#!/usr/bin/env sh
printf 'KUBECTL:%s\n' "$*" >> "$FAKE_KUBECTL_LOG"
case "$1 $2" in
  'config get-contexts') printf 'ack-prod\n'; exit 0 ;;
esac
case "$3 $4" in
  'get secret')
    case "$5" in
      e2b-key-store)
        if [ -n "${MOCK_E2B_KEY_STORE_JSON:-}" ]; then
          printf '%s\n' "$MOCK_E2B_KEY_STORE_JSON"
          exit 0
        fi
        ;;
      agents-sandbox-manager-runtime-config)
        if [ -n "${MOCK_RUNTIME_CONFIG_JSON:-}" ]; then
          printf '%s\n' "$MOCK_RUNTIME_CONFIG_JSON"
          exit 0
        fi
        ;;
    esac
    exit 1
    ;;
  'get configmap')
    printf '%s\n' '{"data":{"agent-runtime":"{\"csiSidecar\":[{\"name\":\"agent-runtime\"}]}"}}'
    exit 0
    ;;
  'patch configmap')
    prev=""
    for arg in "$@"; do
      [ "$prev" = "-p" ] && printf '%s\n' "$arg" > "$CAPTURED_PATCH_FILE"
      prev="$arg"
    done
    exit 0
    ;;
  'rollout restart') exit 0 ;;
  'rollout status') exit 0 ;;
esac
exit 0
MOCK

cat > "$fixture/bin/helm" <<'MOCK'
#!/usr/bin/env sh
if [ "$1 $2" = "upgrade --help" ]; then
  printf '      --server-side string\n'
  exit 0
fi
printf 'ARGS:%s\n' "$*" >> "$FAKE_HELM_LOG"
release=""
if [ "$3" = "upgrade" ]; then
  release="$5"
fi
prev=""
for arg in "$@"; do
  if [ "$prev" = "-f" ]; then
    mode=$(stat -c '%a' "$arg" 2>/dev/null || stat -f '%Lp' "$arg")
    printf 'VALUES_FILE:%s\n' "$arg" >> "$FAKE_HELM_LOG"
    printf 'VALUES_MODE:%s\n' "$mode" >> "$FAKE_HELM_LOG"
    cat "$arg" >> "$FAKE_HELM_LOG"
    [ -n "$release" ] && cp "$arg" "$CAPTURED_VALUES_DIR/$release.yaml"
  fi
  prev="$arg"
done
exit 0
MOCK

cat > "$fixture/bin/openssl" <<'MOCK'
#!/usr/bin/env sh
printf 'deadbeef1234\n'
MOCK

chmod +x "$fixture/bin/kubectl" "$fixture/bin/helm" "$fixture/bin/openssl"

export FAKE_HELM_LOG="$fixture/helm.log"
export FAKE_KUBECTL_LOG="$fixture/kubectl.log"
export CAPTURED_PATCH_FILE="$fixture/patch.json"
export CAPTURED_VALUES_DIR="$fixture/captured"
export TMPDIR="$fixture/tmp"
export E2B_ADMIN_API_KEY="super-secret-e2b-key"
export PATH="$fixture/bin:$PATH"

"$root/deploy/aliyun/install-openkruise-single.sh" --kube-context ack-prod --e2b-domain e2b.example.test

python3 - "$CAPTURED_PATCH_FILE" "$FAKE_KUBECTL_LOG" <<'PY'
import json, sys

patch = json.load(open(sys.argv[1]))
sidecar = json.loads(patch['data']['agent-runtime'])['csiSidecar'][0]
assert sidecar['securityContext']['runAsNonRoot'] is True
assert sidecar['securityContext']['runAsUser'] == 10001
assert sidecar['securityContext']['runAsGroup'] == 10001
assert sidecar['securityContext']['allowPrivilegeEscalation'] is False
assert sidecar['securityContext']['capabilities'] == {'drop': ['ALL']}
klog = open(sys.argv[2]).read()
assert 'rollout restart deployment/agents-sandbox-controller' in klog
PY

if grep -q -- "ARGS:.*super-secret-e2b-key" "$fixture/helm.log"; then
  echo "adminApiKey leaked in helm CLI arguments" >&2
  exit 1
fi
[ "$(grep -c -- 'upgrade --install agents-sandbox-.*--server-side=false' "$fixture/helm.log")" = 2 ] || {
  echo "expected --server-side=false on both helm upgrade invocations" >&2
  exit 1
}
[ "$(grep -c 'VALUES_MODE:600' "$fixture/helm.log")" = 2 ] || { echo "expected two 0600 values files" >&2; exit 1; }

python3 - "$fixture/captured/agents-sandbox-controller.yaml" "$fixture/captured/agents-sandbox-manager.yaml" <<'PY'
import sys
import yaml

ctrl = yaml.safe_load(open(sys.argv[1]))
mgr = yaml.safe_load(open(sys.argv[2]))

prefix = 'swr.cn-north-4.myhuaweicloud.com/skymythos-zh'
assert ctrl['replicaCount'] == 1
assert ctrl['controllerManager']['replicas'] == 1
assert ctrl['nodeSelector'] == {'kubernetes.io/arch': 'amd64'}
assert ctrl['image']['repository'] == f'{prefix}/kruise-agent-sandbox-controller'
assert ctrl['agentRuntime']['image']['repository'] == f'{prefix}/kruise-agent-runtime'
assert ctrl['agentRuntime']['image']['tag'] == 'v0.3.0'
assert ctrl['commitJob']['image']['repository'] == f'{prefix}/kruise-commit-job'
assert ctrl['imagePullSecrets'] == [{'name': 'fusion-swr-pull'}]

assert mgr['replicaCount'] == 1
assert mgr['service']['type'] == 'ClusterIP'
assert mgr['controller']['repository'] == f'{prefix}/kruise-sandbox-manager'
assert mgr['controller']['resources'] == {'cpu': '500m', 'memory': '512Mi'}
assert mgr['gateway']['replicaCount'] == 1
assert mgr['gateway']['service']['type'] == 'ClusterIP'
assert mgr['gateway']['resources'] == {'cpu': '1', 'memory': '512Mi'}
assert mgr['gateway']['nodeSelector'] == {'kubernetes.io/arch': 'amd64'}
assert mgr['gateway']['image']['repository'] == f'{prefix}/kruise-sandbox-gateway'
assert mgr['gateway']['imagePullSecrets'] == [{'name': 'fusion-swr-pull'}]
assert mgr['imagePullSecrets'] == [{'name': 'fusion-swr-pull'}]
assert mgr['e2b']['adminApiKey'] == 'super-secret-e2b-key'
PY

"$root/deploy/aliyun/install-openkruise-single.sh" --kube-context ack-prod --arch arm64 --e2b-domain e2b.example.test
python3 - "$fixture/captured/agents-sandbox-controller.yaml" "$fixture/captured/agents-sandbox-manager.yaml" <<'PY'
import sys
import yaml

ctrl = yaml.safe_load(open(sys.argv[1]))
mgr = yaml.safe_load(open(sys.argv[2]))
assert ctrl['nodeSelector'] == {'kubernetes.io/arch': 'arm64'}
assert ctrl['agentRuntime']['image']['tag'] == 'v0.6.0-alpha2'
assert mgr['gateway']['nodeSelector'] == {'kubernetes.io/arch': 'arm64'}
PY

# 校验无重复顶层 YAML 键
for yaml_file in "$fixture/captured/agents-sandbox-controller.yaml" "$fixture/captured/agents-sandbox-manager.yaml"; do
  dups=$(awk '/^[a-zA-Z0-9_-]+:/ {print $1}' "$yaml_file" | sort | uniq -d)
  [ -z "$dups" ] || { echo "duplicate top-level YAML keys in $yaml_file: $dups" >&2; exit 1; }
done

if [ -n "$(ls -A "$fixture/tmp")" ]; then
  echo "temporary values files were not cleaned up" >&2
  exit 1
fi

# 校验不传 E2B_ADMIN_API_KEY 时的已有密钥复用逻辑
store_payload=$(python3 - <<'PY'
import base64, json
entry = json.dumps({
    "id": "550e8400-e29b-41d4-a716-446655440000",
    "name": "admin",
    "key": "reused-store-admin-key",
    "team": {"id": "550e8400-e29b-41d4-a716-446655449999", "name": "admin"},
})
print(json.dumps({"data": {"550e8400-e29b-41d4-a716-446655440000": base64.b64encode(entry.encode()).decode()}}))
PY
)
env -u E2B_ADMIN_API_KEY MOCK_E2B_KEY_STORE_JSON="$store_payload" \
  "$root/deploy/aliyun/install-openkruise-single.sh" --kube-context ack-prod --e2b-domain e2b.example.test
python3 - "$fixture/captured/agents-sandbox-manager.yaml" <<'PY'
import sys, yaml
mgr = yaml.safe_load(open(sys.argv[1]))
assert mgr['e2b']['adminApiKey'] == 'reused-store-admin-key', mgr['e2b']
PY
if grep -q -- "ARGS:.*reused-store-admin-key" "$fixture/helm.log"; then
  echo "reused-store-admin-key leaked in helm CLI arguments" >&2
  exit 1
fi

runtime_payload=$(python3 - <<'PY'
import base64, json
print(json.dumps({"data": {"E2B_ADMIN_KEY": base64.b64encode(b"reused-runtime-admin-key").decode()}}))
PY
)
env -u E2B_ADMIN_API_KEY MOCK_RUNTIME_CONFIG_JSON="$runtime_payload" \
  "$root/deploy/aliyun/install-openkruise-single.sh" --kube-context ack-prod --e2b-domain e2b.example.test
python3 - "$fixture/captured/agents-sandbox-manager.yaml" <<'PY'
import sys, yaml
mgr = yaml.safe_load(open(sys.argv[1]))
assert mgr['e2b']['adminApiKey'] == 'reused-runtime-admin-key', mgr['e2b']
PY

env -u E2B_ADMIN_API_KEY \
  "$root/deploy/aliyun/install-openkruise-single.sh" --kube-context ack-prod --e2b-domain e2b.example.test
python3 - "$fixture/captured/agents-sandbox-manager.yaml" <<'PY'
import sys, yaml
mgr = yaml.safe_load(open(sys.argv[1]))
assert mgr['e2b']['adminApiKey'] == 'deadbeef1234', mgr['e2b']
PY

echo "install-openkruise-single 回归通过"
