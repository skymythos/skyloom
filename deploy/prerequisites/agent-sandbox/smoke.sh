#!/usr/bin/env sh
# Runs a real Agent Sandbox CR under gVisor and proves that the backing
# container is handled by runsc. It intentionally keeps the Sandbox for
# inspection; remove it only with the explicit command printed at the end.
set -eu

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
cluster_name=${FUSION_AGENT_SANDBOX_CLUSTER_NAME:-fusion-agent-sandbox}
context_name="kind-${cluster_name}"
namespace=fusion-agent-sandbox-smoke
sandbox_name=gvisor-smoke

if ! kubectl config get-contexts -o name | awk -v context="$context_name" '$0 == context { found = 1 } END { exit !found }'; then
  echo "Kind context is missing: $context_name; run install.sh first" >&2
  exit 1
fi
kubectl --context "$context_name" get runtimeclass gvisor >/dev/null
kubectl --context "$context_name" get crd sandboxes.agents.x-k8s.io >/dev/null
kubectl --context "$context_name" apply -f "$script_dir/smoke-sandbox.yaml"
# Agent Sandbox v0.5.4 exposes reconciliation through conditions; it does not
# define a status.phase field. Waiting for Ready also proves controller status
# rather than merely observing that the CR was accepted by the API server.
kubectl --context "$context_name" wait --for=condition=Ready "sandbox/${sandbox_name}" -n "$namespace" --timeout=3m

pod_name=$(kubectl --context "$context_name" get "sandbox/${sandbox_name}" -n "$namespace" -o jsonpath='{.metadata.annotations.agents\.x-k8s\.io/pod-name}')
if [ -z "$pod_name" ]; then
  # v0.5.4 publishes a selector in status as a fallback to the Pod-name
  # annotation. Use range instead of .items[0], so an empty list is handled.
  selector=$(kubectl --context "$context_name" get "sandbox/${sandbox_name}" -n "$namespace" -o jsonpath='{.status.selector}')
  if [ -n "$selector" ]; then
    pod_name=$(kubectl --context "$context_name" get pods -n "$namespace" -l "$selector" -o jsonpath='{range .items[*]}{.metadata.name}{"\n"}{end}' | awk 'NF { print; exit }')
  fi
fi
if [ -z "$pod_name" ]; then
  echo "Agent Sandbox reached Ready without a backing Pod" >&2
  exit 1
fi
kubectl --context "$context_name" wait --for=condition=Ready "pod/${pod_name}" -n "$namespace" --timeout=3m
runtime_class=$(kubectl --context "$context_name" get "pod/${pod_name}" -n "$namespace" -o jsonpath='{.spec.runtimeClassName}')
if [ "$runtime_class" != gvisor ]; then
  echo "expected RuntimeClass gvisor, got ${runtime_class:-<empty>}" >&2
  exit 1
fi

node_name=$(kubectl --context "$context_name" get "pod/${pod_name}" -n "$namespace" -o jsonpath='{.spec.nodeName}')
container_id=$(kubectl --context "$context_name" get "pod/${pod_name}" -n "$namespace" -o jsonpath='{.status.containerStatuses[?(@.name=="smoke")].containerID}')
case "$container_id" in
  containerd://*) container_id=${container_id#containerd://} ;;
  *) echo "unexpected container runtime ID: $container_id" >&2; exit 1 ;;
esac
if ! docker exec "$node_name" ctr -n k8s.io containers info "$container_id" | grep -Fq '"Name": "io.containerd.runsc.v1"'; then
  echo "containerd Runtime.Name does not prove io.containerd.runsc.v1" >&2
  exit 1
fi
echo "gVisor smoke passed: Sandbox ${namespace}/${sandbox_name}, Pod ${pod_name}, node ${node_name}, RuntimeClass gvisor, shim runsc."
echo "Inspection is retained. Explicit cleanup: kubectl --context ${context_name} delete -f ${script_dir}/smoke-sandbox.yaml"
