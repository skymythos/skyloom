#!/usr/bin/env sh
# Creates a real Agent Sandbox CR in an existing cluster and proves that its
# controller-created Pod is Ready with the requested RuntimeClass.
set -eu

context_name=${FUSION_KUBE_CONTEXT:-orbstack}
runtime_class=${FUSION_SANDBOX_RUNTIME_CLASS:-default}
namespace=${FUSION_SANDBOX_SMOKE_NAMESPACE:-fusion-agent-sandbox-smoke}
sandbox_name="${runtime_class}-smoke"

if [ "$runtime_class" != default ] && ! printf '%s\n' "$runtime_class" | grep -Eq '^[a-z0-9]([-a-z0-9]*[a-z0-9])?$'; then
  echo "RuntimeClass must be default or a DNS label: $runtime_class" >&2
  exit 1
fi
if ! printf '%s\n' "$namespace" | grep -Eq '^[a-z0-9]([-a-z0-9]*[a-z0-9])?$'; then
  echo "smoke namespace must be a DNS label: $namespace" >&2
  exit 1
fi

cleanup() {
  kubectl --context "$context_name" -n "$namespace" delete sandbox "$sandbox_name" --ignore-not-found --wait=true >/dev/null 2>&1 || true
}
trap cleanup EXIT HUP INT TERM

kubectl --context "$context_name" get crd sandboxes.agents.x-k8s.io >/dev/null
if [ "$runtime_class" != default ]; then
  kubectl --context "$context_name" get "runtimeclass/${runtime_class}" >/dev/null
fi
kubectl --context "$context_name" create namespace "$namespace" --dry-run=client -o yaml | kubectl --context "$context_name" apply -f - >/dev/null
cleanup

if [ "$runtime_class" = default ]; then
  runtime_class_filter='/RUNTIME_CLASS_FIELD/d'
else
  runtime_class_filter="s/RUNTIME_CLASS_FIELD/runtimeClassName: ${runtime_class}/"
fi
sed -e "$runtime_class_filter" -e "s/RUNTIME_CLASS/${runtime_class}/g" -e "s/SMOKE_NAMESPACE/${namespace}/g" <<'EOF' | kubectl --context "$context_name" apply -f - >/dev/null
apiVersion: agents.x-k8s.io/v1beta1
kind: Sandbox
metadata:
  name: RUNTIME_CLASS-smoke
  namespace: SMOKE_NAMESPACE
  labels:
    app.kubernetes.io/part-of: fusion-agent-sandbox
spec:
  shutdownPolicy: Delete
  podTemplate:
    metadata:
      labels:
        app.kubernetes.io/name: RUNTIME_CLASS-smoke
    spec:
      RUNTIME_CLASS_FIELD
      restartPolicy: Never
      automountServiceAccountToken: false
      securityContext:
        runAsNonRoot: true
        runAsUser: 65532
        runAsGroup: 65532
        seccompProfile:
          type: RuntimeDefault
      containers:
        - name: smoke
          image: registry.k8s.io/pause:3.10@sha256:ee6521f290b2168b6e0935a181d4cff9be1ac3f505666ef0e3c98fae8199917a
          imagePullPolicy: IfNotPresent
          securityContext:
            allowPrivilegeEscalation: false
            readOnlyRootFilesystem: true
            capabilities:
              drop: ["ALL"]
          resources:
            requests:
              cpu: 25m
              memory: 32Mi
            limits:
              cpu: 100m
              memory: 128Mi
EOF

kubectl --context "$context_name" -n "$namespace" wait --for=condition=Ready "sandbox/${sandbox_name}" --timeout=3m
pod_name=$(kubectl --context "$context_name" -n "$namespace" get "sandbox/${sandbox_name}" -o jsonpath='{.metadata.annotations.agents\.x-k8s\.io/pod-name}')
if [ -z "$pod_name" ]; then
  selector=$(kubectl --context "$context_name" -n "$namespace" get "sandbox/${sandbox_name}" -o jsonpath='{.status.selector}')
  pod_name=$(kubectl --context "$context_name" -n "$namespace" get pods -l "$selector" -o jsonpath='{range .items[*]}{.metadata.name}{"\n"}{end}' | awk 'NF { print; exit }')
fi
if [ -z "$pod_name" ]; then
  echo "Agent Sandbox reached Ready without a backing Pod" >&2
  exit 1
fi
kubectl --context "$context_name" -n "$namespace" wait --for=condition=Ready "pod/${pod_name}" --timeout=3m
actual_runtime=$(kubectl --context "$context_name" -n "$namespace" get "pod/${pod_name}" -o jsonpath='{.spec.runtimeClassName}')
expected_runtime=$runtime_class
if [ "$runtime_class" = default ]; then
  expected_runtime=""
fi
if [ "$actual_runtime" != "$expected_runtime" ]; then
  echo "expected RuntimeClass ${runtime_class}, got ${actual_runtime:-<empty>}" >&2
  exit 1
fi
echo "Agent Sandbox runtime smoke passed: ${namespace}/${sandbox_name}, Pod ${pod_name}, RuntimeClass ${runtime_class}."
