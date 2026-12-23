#!/usr/bin/env sh
# Installs the pinned Agent Sandbox controller into an existing Kubernetes
# cluster and, when one is selected, verifies that RuntimeClass is already
# provided by the nodes. It never mutates node runtime configuration.
set -eu

context_name=${FUSION_KUBE_CONTEXT:-orbstack}
runtime_class=${FUSION_SANDBOX_RUNTIME_CLASS:-default}
script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
agent_sandbox_version="v0.5.4"
agent_sandbox_url="https://github.com/kubernetes-sigs/agent-sandbox/releases/download/${agent_sandbox_version}/sandbox.yaml"
agent_sandbox_sha256="51e3610f235b58abd465280682d366d3d0fed8972489bf6a800d707988d24c3e"
cache_base=${XDG_CACHE_HOME:-"${HOME}/.cache"}/fusion-agent-sandbox
agent_manifest="${cache_base}/agent-sandbox/${agent_sandbox_version}/sandbox.yaml"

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

require_command curl
require_command kubectl
require_command awk
require_command grep

if [ "$runtime_class" != default ] && ! printf '%s\n' "$runtime_class" | grep -Eq '^[a-z0-9]([-a-z0-9]*[a-z0-9])?$'; then
  echo "RuntimeClass must be default or a DNS label: $runtime_class" >&2
  exit 1
fi

if ! kubectl config get-contexts -o name | awk -v context="$context_name" '$0 == context { found = 1 } END { exit !found }'; then
  echo "Kubernetes context is missing: $context_name" >&2
  exit 1
fi
if [ "$runtime_class" != default ] && ! kubectl --context "$context_name" get "runtimeclass/${runtime_class}" >/dev/null 2>&1; then
  echo "RuntimeClass is unavailable in ${context_name}: ${runtime_class}" >&2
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

kubectl --context "$context_name" apply -f "$agent_manifest"
kubectl --context "$context_name" rollout status deployment/agent-sandbox-controller -n agent-sandbox-system --timeout=5m
# OrbStack accepts NetworkPolicy objects but does not enforce them by default.
# Install the pinned SIG Network reference implementation so local Task egress
# has the same fail-closed behavior as the controlled Kind environment.
kubectl --context "$context_name" apply -f "$script_dir/network-policy-controller.yaml"
kubectl --context "$context_name" rollout status daemonset/kube-network-policies -n kube-system --timeout=5m
kubectl --context "$context_name" get crd sandboxes.agents.x-k8s.io >/dev/null
if [ "$runtime_class" != default ]; then
  kubectl --context "$context_name" get "runtimeclass/${runtime_class}" >/dev/null
fi
echo "Agent Sandbox ${agent_sandbox_version} is ready in ${context_name} with RuntimeClass ${runtime_class}."
