#!/usr/bin/env sh
# Creates/reconciles an Agent Sandbox + gVisor Kind cluster inside OrbStack
# Docker. It deliberately never modifies the host Docker daemon or deletes the
# shared fusion-local-registry container.
set -eu

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
cluster_name=${FUSION_AGENT_SANDBOX_CLUSTER_NAME:-fusion-agent-sandbox}
context_name="kind-${cluster_name}"
registry_name="fusion-local-registry"
agent_sandbox_version="v0.5.4"
agent_sandbox_url="https://github.com/kubernetes-sigs/agent-sandbox/releases/download/${agent_sandbox_version}/sandbox.yaml"
agent_sandbox_sha256="51e3610f235b58abd465280682d366d3d0fed8972489bf6a800d707988d24c3e"
# gVisor release is pinned by both an immutable release path and SHA-512.
gvisor_release="20260803.0"
kind_node_image="kindest/node:v1.34.0@sha256:7416a61b42b1662ca6ca89f02028ac133a309a2a30ba309614e8ec94d976dc5a"
cache_base=${XDG_CACHE_HOME:-"${HOME}/.cache"}/fusion-agent-sandbox

require_command() {
  if ! command -v "$1" >/dev/null 2>&1; then
    echo "required command is missing: $1" >&2
    exit 1
  fi
}

sha256_file() {
  if command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$1" | awk '{print $1}'
  else
    sha256sum "$1" | awk '{print $1}'
  fi
}

sha512_file() {
  if command -v shasum >/dev/null 2>&1; then
    shasum -a 512 "$1" | awk '{print $1}'
  else
    sha512sum "$1" | awk '{print $1}'
  fi
}

download_checked() {
  download_url=$1
  destination=$2
  expected_digest=$3
  algorithm=$4
  temporary="${destination}.partial"
  umask 077
  curl --fail --location --retry 3 --proto '=https' --tlsv1.2 --output "$temporary" "$download_url"
  case "$algorithm" in
    sha256) actual_digest=$(sha256_file "$temporary") ;;
    sha512) actual_digest=$(sha512_file "$temporary") ;;
    *) echo "unsupported checksum algorithm: $algorithm" >&2; exit 1 ;;
  esac
  if [ "$actual_digest" != "$expected_digest" ]; then
    echo "checksum mismatch for $download_url" >&2
    exit 1
  fi
  mv "$temporary" "$destination"
}

require_command curl
require_command docker
require_command kind
require_command kubectl
require_command tar
require_command awk
if ! docker info --format '{{.OSType}}' 2>/dev/null | grep -qx linux; then
  echo "a Linux Docker engine is required (OrbStack Docker is supported)" >&2
  exit 1
fi

docker_arch=$(docker info --format '{{.Architecture}}')
case "$docker_arch" in
  arm64|aarch64) gvisor_arch=aarch64; gvisor_sha512=6548e3222a31b9f4029fd8ad4c78076ab336db9789f8fa0c68f3dbe410278b043e7dd18f283a44df248ac63b577082937777b727118af3388bec8c9cc9c931b8 ;;
  amd64|x86_64) gvisor_arch=x86_64; gvisor_sha512=266ff0c74ba4faf137837c051e1d3c0a331bb1d3c152d791f349ef6680542d089b81f68e3c9f196a6fb82263909cfc583c39e98a0e058bb29c5ab752d9432805 ;;
  *) echo "unsupported OrbStack Docker architecture: $docker_arch" >&2; exit 1 ;;
esac

gvisor_dir="${cache_base}/gvisor/${gvisor_release}/${gvisor_arch}"
gvisor_archive="${gvisor_dir}/gvisor.tar.bz2"
agent_manifest="${cache_base}/agent-sandbox/${agent_sandbox_version}/sandbox.yaml"
mkdir -p "$gvisor_dir" "$(dirname -- "$agent_manifest")"
if [ ! -f "$gvisor_archive" ] || [ "$(sha512_file "$gvisor_archive")" != "$gvisor_sha512" ]; then
  download_checked "https://storage.googleapis.com/gvisor/releases/release/${gvisor_release}/${gvisor_arch}/gvisor.tar.bz2" "$gvisor_archive" "$gvisor_sha512" sha512
fi
if [ ! -x "${gvisor_dir}/runsc" ] || [ ! -x "${gvisor_dir}/containerd-shim-runsc-v1" ] || [ ! -d "${gvisor_dir}/gvisor-bin" ]; then
  tar -xjf "$gvisor_archive" -C "$gvisor_dir"
fi
if [ ! -f "$agent_manifest" ] || [ "$(sha256_file "$agent_manifest")" != "$agent_sandbox_sha256" ]; then
  download_checked "$agent_sandbox_url" "$agent_manifest" "$agent_sandbox_sha256" sha256
fi

if ! docker container inspect "$registry_name" >/dev/null 2>&1; then
  docker run -d --restart unless-stopped -p 5000:5000 --name "$registry_name" registry:3 >/dev/null
elif [ "$(docker inspect --format '{{.State.Running}}' "$registry_name")" != true ]; then
  docker start "$registry_name" >/dev/null
fi

if ! kind get clusters | awk -v cluster="$cluster_name" '$0 == cluster { found = 1 } END { exit !found }'; then
  KIND_EXPERIMENTAL_PROVIDER=docker kind create cluster --name "$cluster_name" --image "$kind_node_image" --config "$script_dir/kind-config.yaml" --wait 5m
fi

if ! docker network inspect kind --format '{{.Name}}' >/dev/null 2>&1; then
  echo "Kind Docker network was not created" >&2
  exit 1
fi
if [ "$(docker inspect --format '{{with index .NetworkSettings.Networks "kind"}}{{.NetworkID}}{{end}}' "$registry_name")" = "" ]; then
  docker network connect kind "$registry_name"
fi

for node_name in $(kind get nodes --name "$cluster_name"); do
  if ! docker exec "$node_name" sh -ec '
    test -x /opt/fusion-gvisor/runsc
    test -x /opt/fusion-gvisor/containerd-shim-runsc-v1
    test -d /opt/fusion-gvisor/gvisor-bin
    test "$(readlink /usr/local/bin/runsc)" = /opt/fusion-gvisor/runsc
    test "$(readlink /usr/local/bin/containerd-shim-runsc-v1)" = /opt/fusion-gvisor/containerd-shim-runsc-v1
    /opt/fusion-gvisor/runsc --version | grep -q "release-'"$gvisor_release"'"
  '; then
    docker exec "$node_name" sh -ec '
    mkdir -p /opt/fusion-gvisor /etc/containerd/certs.d/localhost:5000
    if [ -e /usr/local/bin/runsc ] && [ "$(readlink /usr/local/bin/runsc || true)" != /opt/fusion-gvisor/runsc ]; then
      echo "refusing to replace an unmanaged runsc in Kind node" >&2
      exit 1
    fi
    if [ -e /usr/local/bin/containerd-shim-runsc-v1 ] && [ "$(readlink /usr/local/bin/containerd-shim-runsc-v1 || true)" != /opt/fusion-gvisor/containerd-shim-runsc-v1 ]; then
      echo "refusing to replace an unmanaged containerd gVisor shim in Kind node" >&2
      exit 1
    fi
  '
    docker cp "$gvisor_dir/." "$node_name:/opt/fusion-gvisor"
    docker exec "$node_name" sh -ec '
    ln -sfn /opt/fusion-gvisor/runsc /usr/local/bin/runsc
    ln -sfn /opt/fusion-gvisor/containerd-shim-runsc-v1 /usr/local/bin/containerd-shim-runsc-v1
    systemctl restart containerd
    systemctl is-active --quiet containerd
  '
  fi
  docker exec "$node_name" mkdir -p /etc/containerd/certs.d/localhost:5000
  docker cp "$script_dir/registry-hosts.toml" "$node_name:/etc/containerd/certs.d/localhost:5000/hosts.toml"
  docker exec "$node_name" /usr/local/bin/runsc --version
done

kubectl --context "$context_name" apply -f "$script_dir/runtimeclass-gvisor.yaml"
kubectl --context "$context_name" apply -f "$script_dir/network-policy-controller.yaml"
kubectl --context "$context_name" rollout status daemonset/kube-network-policies -n kube-system --timeout=5m
kubectl --context "$context_name" apply -f "$agent_manifest"
kubectl --context "$context_name" rollout status deployment/agent-sandbox-controller -n agent-sandbox-system --timeout=5m
kubectl --context "$context_name" get runtimeclass gvisor
kubectl --context "$context_name" get crd sandboxes.agents.x-k8s.io >/dev/null
echo "Agent Sandbox ${agent_sandbox_version} and gVisor ${gvisor_release} are ready in ${context_name}."
