#!/usr/bin/env bash
# 离线回归测试 install-gvisor-ack.sh 与 gvisor-node-install.sh：
# 验证 DaemonSet 渲染、RuntimeClass 应用，以及 containerd v2/v3 配置注入、保护拒绝与幂等性。
set -euo pipefail
root=$(cd "$(dirname "$0")/../.." && pwd)
fixture=$(mktemp -d)
trap 'rm -rf "$fixture"' EXIT

mkdir -p "$fixture/bin" "$fixture/tmp"

cat > "$fixture/bin/kubectl" <<'MOCK'
#!/usr/bin/env sh
printf 'KUBECTL:%s\n' "$*" >> "$FAKE_LOG"
case "$1 $2" in
  'config get-contexts') printf 'ack-prod\n'; exit 0 ;;
esac
if [ "$3" = "apply" ]; then
  prev=""
  for arg in "$@"; do
    if [ "$prev" = "-f" ]; then
      printf 'APPLY_FILE:%s\n' "$arg" >> "$FAKE_LOG"
      cat "$arg" >> "$FAKE_APPLY_YAML"
      printf '\n---\n' >> "$FAKE_APPLY_YAML"
    fi
    prev=$arg
  done
fi
exit 0
MOCK

cat > "$fixture/bin/docker" <<'MOCK'
#!/usr/bin/env sh
exit 0
MOCK
chmod +x "$fixture/bin/kubectl" "$fixture/bin/docker"

export PATH="$fixture/bin:$PATH"
export FAKE_LOG="$fixture/ops.log"
export FAKE_APPLY_YAML="$fixture/applied.yaml"
export TMPDIR="$fixture/tmp"
: > "$FAKE_LOG"
: > "$FAKE_APPLY_YAML"

digest_ref="swr.cn-north-4.myhuaweicloud.com/skymythos-zh/fusion-gvisor-installer@sha256:$(printf 'a%.0s' $(seq 64))"
"$root/deploy/aliyun/install-gvisor-ack.sh" \
  --kube-context ack-prod \
  --arch amd64 \
  --installer-image "$digest_ref" \
  --skip-smoke >/dev/null

python3 - "$fixture/applied.yaml" "$digest_ref" <<'PY'
import sys
import yaml

docs = [d for d in yaml.safe_load_all(open(sys.argv[1])) if d]
ds = next(d for d in docs if d['kind'] == 'DaemonSet' and d['metadata']['name'] == 'fusion-gvisor-installer')
rc = next(d for d in docs if d['kind'] == 'RuntimeClass' and d['metadata']['name'] == 'gvisor')

assert ds['spec']['updateStrategy']['rollingUpdate']['maxUnavailable'] == 1
pod_spec = ds['spec']['template']['spec']
assert pod_spec['hostPID'] is True
assert pod_spec['nodeSelector'] == {'kubernetes.io/os': 'linux', 'kubernetes.io/arch': 'amd64'}
assert pod_spec['imagePullSecrets'] == [{'name': 'fusion-swr-pull'}]
assert pod_spec['initContainers'][0]['image'] == sys.argv[2]
assert pod_spec['initContainers'][0]['securityContext']['privileged'] is True
assert pod_spec['containers'][0]['securityContext']['allowPrivilegeEscalation'] is False
assert rc['handler'] == 'runsc'
PY

# 测试 gvisor-node-install.sh 对 containerd v3 与 v2 的幂等注册与非受管 runsc 拦截
mock_bin="$fixture/node-bin"
mkdir -p "$mock_bin" "$fixture/payload/gvisor-bin"
cat > "$fixture/payload/runsc" <<'EOF'
#!/usr/bin/env sh
echo "runsc version release-20260803.0"
EOF
cat > "$fixture/payload/containerd-shim-runsc-v1" <<'EOF'
#!/usr/bin/env sh
exit 0
EOF
chmod +x "$fixture/payload/runsc" "$fixture/payload/containerd-shim-runsc-v1"

cat > "$mock_bin/nsenter" <<'MOCK'
#!/usr/bin/env sh
# 跳过 -t 1 -m -u -i -n -p --
while [ "$#" -gt 0 ]; do
  if [ "$1" = "--" ]; then shift; break; fi
  shift
done
cmd=$1
shift
case "$cmd" in
  /opt/fusion-gvisor/runsc|/usr/local/bin/runsc)
    if [ "$cmd" = "/usr/local/bin/runsc" ]; then
      link=$(readlink "${FUSION_HOST_ROOT}${cmd}" || true)
      [ "$link" = "/opt/fusion-gvisor/runsc" ] || exit 1
    fi
    exec "${FUSION_HOST_ROOT}/opt/fusion-gvisor/runsc" "$@"
    ;;
  containerd)
    if [ "$1" = "--config" ]; then
      cfg="${FUSION_HOST_ROOT}$2"
      [ -f "$cfg" ] || exit 1
      cat "$cfg"
      exit 0
    fi
    exit 1
    ;;
  systemctl)
    printf 'systemctl %s\n' "$*" >> "$FAKE_NODE_LOG"
    exit 0
    ;;
  sysctl)
    if [ "${1:-}" = "-n" ] && [ "${2:-}" = "user.max_user_namespaces" ]; then
      if [ -f "${FUSION_HOST_ROOT}/run/sysctl_userns" ]; then
        cat "${FUSION_HOST_ROOT}/run/sysctl_userns"
      else
        echo "0"
      fi
      exit 0
    elif [ "${1:-}" = "-p" ]; then
      mkdir -p "${FUSION_HOST_ROOT}/run"
      echo "65536" > "${FUSION_HOST_ROOT}/run/sysctl_userns"
      exit 0
    fi
    exit 1
    ;;
  sh)
    exit 1
    ;;
  *)
    exit 0
    ;;
esac
MOCK
chmod +x "$mock_bin/nsenter"

host_v3="$fixture/host-v3"
mkdir -p "$host_v3/etc/containerd"
printf 'version = 3\n[plugins."io.containerd.cri.v1.runtime".containerd.runtimes.runc]\n' > "$host_v3/etc/containerd/config.toml"
export PATH="$mock_bin:$PATH"
export FAKE_NODE_LOG="$fixture/node.log"
: > "$FAKE_NODE_LOG"

FUSION_HOST_ROOT="$host_v3" FUSION_GVISOR_PAYLOAD="$fixture/payload" "$root/deploy/aliyun/gvisor-node-install.sh" install >/dev/null
grep -Fq '[plugins."io.containerd.cri.v1.runtime".containerd.runtimes.runsc]' "$host_v3/etc/containerd/config.toml" || {
  echo "v3 containerd config missing runsc section" >&2; exit 1;
}
grep -Fq 'user.max_user_namespaces = 65536' "$host_v3/etc/sysctl.d/999-fusion-gvisor.conf" || {
  echo "missing 999-fusion-gvisor.conf user.max_user_namespaces" >&2; exit 1;
}
grep -Fq 'systemctl restart containerd' "$FAKE_NODE_LOG" || {
  echo "expected containerd restart on first install" >&2; exit 1;
}

# 第二次运行必须幂等，不再重启 containerd
: > "$FAKE_NODE_LOG"
FUSION_HOST_ROOT="$host_v3" FUSION_GVISOR_PAYLOAD="$fixture/payload" "$root/deploy/aliyun/gvisor-node-install.sh" install >/dev/null
if grep -Fq 'systemctl restart containerd' "$FAKE_NODE_LOG"; then
  echo "second idempotent install should not restart containerd" >&2; exit 1;
fi

# 测试 containerd v2 回退分支
host_v2="$fixture/host-v2"
mkdir -p "$host_v2/etc/containerd"
printf 'version = 2\n[plugins."io.containerd.grpc.v1.cri".containerd.runtimes.runc]\n' > "$host_v2/etc/containerd/config.toml"
FUSION_HOST_ROOT="$host_v2" FUSION_GVISOR_PAYLOAD="$fixture/payload" "$root/deploy/aliyun/gvisor-node-install.sh" install >/dev/null
grep -Fq '[plugins."io.containerd.grpc.v1.cri".containerd.runtimes.runsc]' "$host_v2/etc/containerd/config.toml" || {
  echo "v2 containerd config missing runsc section" >&2; exit 1;
}

# 测试非受管 runsc 保护拦截
host_unmanaged="$fixture/host-unmanaged"
mkdir -p "$host_unmanaged/usr/local/bin" "$host_unmanaged/etc/containerd"
printf 'unmanaged\n' > "$host_unmanaged/usr/local/bin/runsc"
set +e
err=$(FUSION_HOST_ROOT="$host_unmanaged" FUSION_GVISOR_PAYLOAD="$fixture/payload" "$root/deploy/aliyun/gvisor-node-install.sh" install 2>&1 >/dev/null)
rc=$?
set -e
[ "$rc" -ne 0 ] || { echo "expected unmanaged runsc refusal" >&2; exit 1; }
printf '%s' "$err" | grep -Fq 'refusing to replace unmanaged' || { echo "unexpected error: $err" >&2; exit 1; }

if [ -n "$(ls -A "$fixture/tmp")" ]; then
  echo "temporary files not cleaned up" >&2; exit 1;
fi

echo "install-gvisor-ack 回归通过"
