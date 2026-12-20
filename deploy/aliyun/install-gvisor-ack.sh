#!/usr/bin/env sh
# 在阿里云 ACK 集群安装 gVisor (20260803.0) + containerd runsc handler + RuntimeClass/gvisor，
# 并在每个目标架构节点运行真实 runtimeClassName=gvisor Pod 验证 containerd runtime=io.containerd.runsc.v1。
set -eu

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
repo_root=$(CDPATH= cd -- "${script_dir}/../.." && pwd)

kube_context=${FUSION_KUBE_CONTEXT:-}
arch=${FUSION_ARCH:-amd64}
registry_prefix=${FUSION_REGISTRY_PREFIX:-swr.cn-north-4.myhuaweicloud.com/skymythos-zh}
if [ "${FUSION_PULL_SECRET+set}" = "set" ]; then
  pull_secret=$FUSION_PULL_SECRET
else
  pull_secret=fusion-swr-pull
fi
installer_image=
skip_smoke=0

gvisor_release="20260803.0"
cache_base=${XDG_CACHE_HOME:-"${HOME}/.cache"}/fusion-agent-sandbox
runtimeclass_manifest="${repo_root}/deploy/prerequisites/agent-sandbox/runtimeclass-gvisor.yaml"
work_dir=""

cleanup() {
  if [ -n "${kube_context:-}" ] && [ "${created_smoke:-0}" = 1 ]; then
    kubectl --context "$kube_context" -n kube-system delete pod -l app.kubernetes.io/part-of=fusion-gvisor-smoke --ignore-not-found --wait=false >/dev/null 2>&1 || true
  fi
  [ -n "${work_dir:-}" ] && rm -rf "$work_dir"
}
created_smoke=0
trap cleanup EXIT INT TERM HUP

usage() {
  cat <<'EOF'
Usage: install-gvisor-ack.sh [options]

Options:
  --kube-context <ctx>       Kubernetes context name (required unless $FUSION_KUBE_CONTEXT is set)
  --arch <amd64|arm64>       Target node architecture (default: amd64)
  --registry-prefix <prefix> Registry prefix (default: swr.cn-north-4.myhuaweicloud.com/skymythos-zh)
  --pull-secret <name>       imagePullSecret in kube-system (default: fusion-swr-pull; empty disables)
  --installer-image <ref>    Override pre-built fusion-gvisor-installer digest image
  --skip-smoke               Skip multi-node gVisor Pod & ctr runtime verification
  -h, --help                 Show this help message
EOF
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --kube-context) kube_context=${2:?--kube-context requires a value}; shift 2 ;;
    --arch) arch=${2:?--arch requires a value}; shift 2 ;;
    --registry-prefix) registry_prefix=${2:?--registry-prefix requires a value}; shift 2 ;;
    --pull-secret) pull_secret=${2-}; shift 2 ;;
    --installer-image) installer_image=${2:?--installer-image requires a value}; shift 2 ;;
    --skip-smoke) skip_smoke=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "unknown option: $1" >&2; usage >&2; exit 2 ;;
  esac
done

case "$arch" in
  amd64)
    gvisor_arch=x86_64
    gvisor_sha512=266ff0c74ba4faf137837c051e1d3c0a331bb1d3c152d791f349ef6680542d089b81f68e3c9f196a6fb82263909cfc583c39e98a0e058bb29c5ab752d9432805
    ;;
  arm64)
    gvisor_arch=aarch64
    gvisor_sha512=6548e3222a31b9f4029fd8ad4c78076ab336db9789f8fa0c68f3dbe410278b043e7dd18f283a44df248ac63b577082937777b727118af3388bec8c9cc9c931b8
    ;;
  *) echo "unsupported --arch: $arch (expected amd64 or arm64)" >&2; exit 2 ;;
esac

for cmd in kubectl awk mktemp grep tar jq curl docker; do
  command -v "$cmd" >/dev/null 2>&1 || { echo "required command is missing: $cmd" >&2; exit 1; }
done
[ -n "$kube_context" ] || { echo "missing --kube-context or FUSION_KUBE_CONTEXT" >&2; exit 2; }
if ! kubectl config get-contexts -o name | awk -v ctx="$kube_context" '$0 == ctx { found = 1 } END { exit !found }'; then
  echo "Kubernetes context not found: $kube_context" >&2
  exit 1
fi
[ -f "$runtimeclass_manifest" ] || { echo "missing runtimeclass manifest: $runtimeclass_manifest" >&2; exit 1; }

sha256_file() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{print $1}'
  else
    shasum -a 256 "$1" | awk '{print $1}'
  fi
}

sha512_file() {
  if command -v sha512sum >/dev/null 2>&1; then
    sha512sum "$1" | awk '{print $1}'
  else
    shasum -a 512 "$1" | awk '{print $1}'
  fi
}

reg_clean=${registry_prefix%/}
work_dir=$(umask 077 && mktemp -d "${TMPDIR:-/tmp}/fusion-gvisor-ack.XXXXXX")

resolve_or_build_installer_image() {
  if [ -n "$installer_image" ]; then
    return 0
  fi
  script_sha=$(sha256_file "${script_dir}/gvisor-node-install.sh")
  tag_ref="${reg_clean}/fusion-gvisor-installer:${gvisor_release}-${arch}"
  existing_meta=$(docker buildx imagetools inspect "$tag_ref" --format '{{json .}}' 2>/dev/null || true)
  existing_digest=$(printf '%s' "$existing_meta" | jq -r '.manifest.digest // ""' 2>/dev/null || true)
  existing_arch=$(printf '%s' "$existing_meta" | jq -r '.image.architecture // ""' 2>/dev/null || true)
  existing_script_sha=$(printf '%s' "$existing_meta" | jq -r '.image.config.Labels["io.fusion.gvisor-installer.script-sha256"] // ""' 2>/dev/null || true)
  if printf '%s' "$existing_digest" | grep -Eq '^sha256:[a-f0-9]{64}$' && [ "$existing_arch" = "$arch" ] && [ "$existing_script_sha" = "$script_sha" ]; then
    installer_image="${reg_clean}/fusion-gvisor-installer@${existing_digest}"
    echo "Reusing gVisor installer image: ${installer_image}" >&2
    return 0
  fi

  gvisor_dir="${cache_base}/gvisor/${gvisor_release}/${gvisor_arch}"
  gvisor_archive="${gvisor_dir}/gvisor.tar.bz2"
  mkdir -p "$gvisor_dir"
  if [ ! -f "$gvisor_archive" ] || [ "$(sha512_file "$gvisor_archive")" != "$gvisor_sha512" ]; then
    tmp_dl="${gvisor_archive}.partial"
    umask 077
    curl --fail --location --retry 3 --proto '=https' --tlsv1.2 --output "$tmp_dl" \
      "https://storage.googleapis.com/gvisor/releases/release/${gvisor_release}/${gvisor_arch}/gvisor.tar.bz2"
    actual_sha512=$(sha512_file "$tmp_dl")
    [ "$actual_sha512" = "$gvisor_sha512" ] || { echo "checksum mismatch for gVisor ${gvisor_release}" >&2; exit 1; }
    mv "$tmp_dl" "$gvisor_archive"
  fi

  ctx_dir="$work_dir/build-ctx"
  mkdir -p "$ctx_dir/gvisor"
  tar -xjf "$gvisor_archive" -C "$ctx_dir/gvisor"
  cp "${script_dir}/gvisor-node-install.sh" "$ctx_dir/gvisor-node-install.sh"

  echo "Building and pushing ${tag_ref} (linux/${arch})..." >&2
  docker buildx build \
    --platform "linux/${arch}" \
    --provenance=false --sbom=false --push \
    --label "io.fusion.gvisor-installer.script-sha256=${script_sha}" \
    --metadata-file "$work_dir/installer-meta.json" \
    -f "${script_dir}/gvisor-installer.Dockerfile" \
    --tag "$tag_ref" \
    "$ctx_dir"
  built_digest=$(jq -r '."containerimage.digest" // ""' "$work_dir/installer-meta.json")
  printf '%s' "$built_digest" | grep -Eq '^sha256:[a-f0-9]{64}$' || {
    echo "invalid installer digest: ${built_digest}" >&2
    exit 1
  }
  reg_host=${reg_clean%%/*}
  reg_org=${reg_clean#*/}
  if [ -n "$reg_host" ] && [ "$reg_org" != "$reg_clean" ]; then
    unauth_code=$(curl -sS -o /dev/null -w "%{http_code}" "https://${reg_host}/v2/${reg_org}/fusion-gvisor-installer/manifests/${gvisor_release}-${arch}" || true)
    if [ "$unauth_code" != "401" ]; then
      echo "privacy check failed for ${tag_ref}: unauthenticated GET returned HTTP ${unauth_code} (expected 401)" >&2
      exit 1
    fi
  fi
  installer_image="${reg_clean}/fusion-gvisor-installer@${built_digest}"
}

resolve_or_build_installer_image

ds_manifest="$work_dir/gvisor-daemonset.yaml"
cat > "$ds_manifest" <<EOF
apiVersion: apps/v1
kind: DaemonSet
metadata:
  name: fusion-gvisor-installer
  namespace: kube-system
  labels:
    app.kubernetes.io/name: fusion-gvisor-installer
    app.kubernetes.io/part-of: fusion
spec:
  updateStrategy:
    type: RollingUpdate
    rollingUpdate:
      maxUnavailable: 1
  selector:
    matchLabels:
      app.kubernetes.io/name: fusion-gvisor-installer
  template:
    metadata:
      labels:
        app.kubernetes.io/name: fusion-gvisor-installer
        app.kubernetes.io/part-of: fusion
    spec:
      hostPID: true
      automountServiceAccountToken: false
      nodeSelector:
        kubernetes.io/os: linux
        kubernetes.io/arch: ${arch}
      tolerations:
        - operator: Exists
EOF
if [ -n "$pull_secret" ]; then
  cat >> "$ds_manifest" <<EOF
      imagePullSecrets:
        - name: ${pull_secret}
EOF
fi
cat >> "$ds_manifest" <<EOF
      initContainers:
        - name: install-gvisor
          image: ${installer_image}
          imagePullPolicy: IfNotPresent
          command: ["/usr/local/bin/gvisor-node-install.sh", "install"]
          env:
            - name: FUSION_GVISOR_VERSION
              value: "${gvisor_release}"
          securityContext:
            privileged: true
          volumeMounts:
            - name: host-root
              mountPath: /host
      containers:
        - name: pause
          image: ${installer_image}
          imagePullPolicy: IfNotPresent
          command: ["/usr/local/bin/gvisor-node-install.sh", "pause"]
          resources:
            requests:
              cpu: 5m
              memory: 16Mi
            limits:
              cpu: 50m
              memory: 64Mi
          securityContext:
            allowPrivilegeEscalation: false
            readOnlyRootFilesystem: true
      volumes:
        - name: host-root
          hostPath:
            path: /
            type: Directory
EOF

kubectl --context "$kube_context" apply -f "$ds_manifest"
kubectl --context "$kube_context" -n kube-system rollout status daemonset/fusion-gvisor-installer --timeout=5m
kubectl --context "$kube_context" apply -f "$runtimeclass_manifest"
kubectl --context "$kube_context" get runtimeclass/gvisor >/dev/null

if [ "$skip_smoke" = 0 ]; then
  nodes=$(kubectl --context "$kube_context" get nodes -l "kubernetes.io/arch=${arch}" -o json |
    jq -r '.items[] | select(any(.status.conditions[]?; .type=="Ready" and .status=="True")) | .metadata.name')
  [ -n "$nodes" ] || { echo "no Ready ${arch} nodes found in ${kube_context}" >&2; exit 1; }

  smoke_image="${reg_clean}/curl:8.12.1"
  created_smoke=1
  idx=0
  for node in $nodes; do
    idx=$((idx + 1))
    pod_name="fusion-gvisor-smoke-${idx}"
    inspect_pod="fusion-gvisor-inspect-${idx}"
    kubectl --context "$kube_context" -n kube-system delete pod "$pod_name" "$inspect_pod" --ignore-not-found --wait=true >/dev/null 2>&1 || true
    smoke_manifest="$work_dir/${pod_name}.yaml"
    cat > "$smoke_manifest" <<EOF
apiVersion: v1
kind: Pod
metadata:
  name: ${pod_name}
  namespace: kube-system
  labels:
    app.kubernetes.io/name: fusion-gvisor-smoke
    app.kubernetes.io/part-of: fusion-gvisor-smoke
spec:
  nodeName: ${node}
  runtimeClassName: gvisor
  restartPolicy: Never
  automountServiceAccountToken: false
  tolerations:
    - operator: Exists
  securityContext:
    runAsNonRoot: true
    runAsUser: 65532
    runAsGroup: 65532
    seccompProfile:
      type: RuntimeDefault
EOF
    if [ -n "$pull_secret" ]; then
      cat >> "$smoke_manifest" <<EOF
  imagePullSecrets:
    - name: ${pull_secret}
EOF
    fi
    cat >> "$smoke_manifest" <<EOF
  containers:
    - name: smoke
      image: ${smoke_image}
      imagePullPolicy: IfNotPresent
      command: ["sh", "-c", "uname -sr && sleep 30"]
      resources:
        requests:
          cpu: 10m
          memory: 16Mi
        limits:
          cpu: 100m
          memory: 64Mi
      securityContext:
        allowPrivilegeEscalation: false
        readOnlyRootFilesystem: true
        capabilities:
          drop: ["ALL"]
---
apiVersion: v1
kind: Pod
metadata:
  name: ${inspect_pod}
  namespace: kube-system
  labels:
    app.kubernetes.io/name: fusion-gvisor-inspect
    app.kubernetes.io/part-of: fusion-gvisor-smoke
spec:
  nodeName: ${node}
  hostPID: true
  restartPolicy: Never
  automountServiceAccountToken: false
  tolerations:
    - operator: Exists
EOF
    if [ -n "$pull_secret" ]; then
      cat >> "$smoke_manifest" <<EOF
  imagePullSecrets:
    - name: ${pull_secret}
EOF
    fi
    cat >> "$smoke_manifest" <<EOF
  containers:
    - name: inspect
      image: ${installer_image}
      imagePullPolicy: IfNotPresent
      command: ["sh", "-c", "sleep 60"]
      securityContext:
        privileged: true
EOF
    kubectl --context "$kube_context" apply -f "$smoke_manifest" >/dev/null
    kubectl --context "$kube_context" -n kube-system wait --for=condition=Ready "pod/${pod_name}" --timeout=3m
    kubectl --context "$kube_context" -n kube-system wait --for=condition=Ready "pod/${inspect_pod}" --timeout=3m
    cid=$(kubectl --context "$kube_context" -n kube-system get pod "$pod_name" -o jsonpath='{.status.containerStatuses[0].containerID}')
    cid=${cid#containerd://}
    [ -n "$cid" ] || { echo "smoke pod ${pod_name} has empty containerID" >&2; exit 1; }
    runtime_name=$(kubectl --context "$kube_context" -n kube-system exec "$inspect_pod" -c inspect -- \
      nsenter -t 1 -m -u -i -n -p -- ctr -n k8s.io containers info "$cid" | jq -r '.Runtime.Name // ""')
    [ "$runtime_name" = "io.containerd.runsc.v1" ] || {
      echo "expected io.containerd.runsc.v1 on node ${node}, got: ${runtime_name}" >&2
      exit 1
    }
    kubectl --context "$kube_context" -n kube-system delete pod "$pod_name" "$inspect_pod" --wait=true >/dev/null
    echo "Verified gVisor pod on node ${node}: Runtime.Name=${runtime_name} (installer=${installer_image})."
  done
  created_smoke=0
fi

echo "gVisor ${gvisor_release} (${arch}) and RuntimeClass/gvisor ready in ${kube_context}; installer=${installer_image}"
