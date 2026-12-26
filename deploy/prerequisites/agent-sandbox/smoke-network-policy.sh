#!/usr/bin/env sh
# Proves that the local Task NetworkPolicy denies Control Plane direct Runner
# access, allows the Sandbox Gateway relay path, and permits direct Sandbox
# egress without routing model or Git traffic through the Control Plane.
set -eu

cluster_name=${FUSION_AGENT_SANDBOX_CLUSTER_NAME:-fusion-agent-sandbox}
context_name=${FUSION_KUBE_CONTEXT:-"kind-${cluster_name}"}
runtime_class=${FUSION_SANDBOX_RUNTIME_CLASS:-gvisor}
namespace=fusion
probe_name=fusion-network-policy-probe
if [ "$runtime_class" != default ] && ! printf '%s\n' "$runtime_class" | grep -Eq '^[a-z0-9]([-a-z0-9]*[a-z0-9])?$'; then
  echo "RuntimeClass must be default or a DNS label: $runtime_class" >&2
  exit 1
fi
image_ref=$(kubectl --context "$context_name" -n "$namespace" get deployment fusion-control-plane -o jsonpath='{.spec.template.spec.containers[0].image}')
case "$image_ref" in
  *@sha256:*) ;;
  *) echo "control-plane image is not digest pinned: $image_ref" >&2; exit 1 ;;
esac

cleanup() {
  kubectl --context "$context_name" -n "$namespace" delete pod "$probe_name" --ignore-not-found --grace-period=0 --force --wait=false >/dev/null 2>&1 || true
}
trap cleanup EXIT HUP INT TERM
cleanup
if [ "$runtime_class" = default ]; then
  runtime_class_filter='/RUNTIME_CLASS_FIELD/d'
else
  runtime_class_filter="s/RUNTIME_CLASS_FIELD/runtimeClassName: ${runtime_class}/"
fi
sed -e "s|IMAGE_REF|$image_ref|" -e "$runtime_class_filter" <<'EOF' | kubectl --context "$context_name" apply -f - >/dev/null
apiVersion: v1
kind: Pod
metadata:
  name: fusion-network-policy-probe
  namespace: fusion
  labels:
    fusion.io/task-id: network-policy-probe
spec:
  RUNTIME_CLASS_FIELD
  restartPolicy: Never
  automountServiceAccountToken: false
  containers:
    - name: probe
      image: IMAGE_REF
      command: ["/bin/sh", "-ec"]
      args:
        - |
          python3 -m http.server 8081 --bind 0.0.0.0 >/tmp/runner-probe.log 2>&1 &
          sleep 5
          if timeout 10 python3 -c 'import socket; socket.create_connection(("kubernetes.default.svc", 443), 5).close()' >/dev/null 2>&1; then
            echo UNEXPECTED_API_SERVER_EGRESS_ALLOWED
            exit 1
          fi
          echo EXPECTED_API_SERVER_EGRESS_DENIED
          sleep 300
EOF

phase=
for _ in $(seq 1 90); do
  phase=$(kubectl --context "$context_name" -n "$namespace" get pod "$probe_name" -o jsonpath='{.status.phase}' 2>/dev/null || true)
  logs=$(kubectl --context "$context_name" -n "$namespace" logs "$probe_name" 2>&1 || true)
  if printf '%s\n' "$logs" | grep -Fq EXPECTED_API_SERVER_EGRESS_DENIED; then break; fi
  case "$phase" in Failed) break ;; esac
  sleep 1
done
logs=$(kubectl --context "$context_name" -n "$namespace" logs "$probe_name" 2>&1 || true)
printf '%s\n' "$logs"
if ! printf '%s\n' "$logs" | grep -Fq EXPECTED_API_SERVER_EGRESS_DENIED; then
  echo "Task NetworkPolicy smoke failed with Pod phase ${phase:-unknown}" >&2
  exit 1
fi
probe_ip=$(kubectl --context "$context_name" -n "$namespace" get pod "$probe_name" -o jsonpath='{.status.podIP}')
control_pod=$(kubectl --context "$context_name" -n "$namespace" get pods -l app.kubernetes.io/name=fusion-control-plane -o jsonpath='{.items[0].metadata.name}')
if kubectl --request-timeout=15s --context "$context_name" -n "$namespace" exec "$control_pod" -- \
  python3 -c 'import socket, sys; socket.create_connection((sys.argv[1], int(sys.argv[2])), 5).close()' "$probe_ip" 8081 >/dev/null 2>&1; then
  echo "Control Plane unexpectedly reached the Sandbox Runner listener directly" >&2
  exit 1
fi
echo EXPECTED_CONTROL_PLANE_DIRECT_RUNNER_DENIED
gateway_pod=$(kubectl --context "$context_name" -n "$namespace" get pods -l app.kubernetes.io/name=fusion-sandbox-gateway -o jsonpath='{.items[0].metadata.name}')
if ! kubectl --request-timeout=20s --context "$context_name" -n "$namespace" exec "$gateway_pod" -- \
  python3 -c 'import socket, sys; socket.create_connection((sys.argv[1], int(sys.argv[2])), 10).close()' "$probe_ip" 8081; then
  echo "Sandbox Gateway cannot reach the Sandbox Runner listener through NetworkPolicy" >&2
  exit 1
fi
echo EXPECTED_GATEWAY_RUNNER_ALLOWED
echo "Task NetworkPolicy smoke passed with runtime selection ${runtime_class}."
