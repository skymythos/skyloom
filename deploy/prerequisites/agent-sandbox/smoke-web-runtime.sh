#!/usr/bin/env sh
# Runs the deployed Agent Runner image in a real Agent Sandbox Pod and proves
# that its task-scoped code-server and native PTY Broker are reachable
# only through the dedicated web listener with the Sandbox Gateway bearer.
set -eu

context_name=${FUSION_KUBE_CONTEXT:-orbstack}
namespace=fusion
sandbox_name=web-runtime-smoke
relay_name=web-runtime-smoke-relay
relay_policy_name=web-runtime-smoke-relay
workspace_id=smoke-workspace
task_id=task-smoke
task_workspace=/workspace/tasks/task-smoke
gateway_bearer=smoke-gateway-bearer
runtime_class=${FUSION_SANDBOX_RUNTIME_CLASS:-default}

if [ "$runtime_class" != default ] && ! printf '%s\n' "$runtime_class" | grep -Eq '^[a-z0-9]([-a-z0-9]*[a-z0-9])?$'; then
  echo "RuntimeClass must be default or a DNS label: $runtime_class" >&2
  exit 1
fi

port_forward_pid=""
port_forward_log=""
response_file=""
header_file=""
cleanup() {
  if [ -n "$port_forward_pid" ]; then
    kill "$port_forward_pid" >/dev/null 2>&1 || true
    wait "$port_forward_pid" >/dev/null 2>&1 || true
  fi
  kubectl --context "$context_name" -n "$namespace" delete pod "$relay_name" --ignore-not-found --wait=true >/dev/null 2>&1 || true
  kubectl --context "$context_name" -n "$namespace" delete networkpolicy "$relay_policy_name" --ignore-not-found --wait=true >/dev/null 2>&1 || true
  kubectl --context "$context_name" -n "$namespace" delete sandbox "$sandbox_name" --ignore-not-found --wait=true >/dev/null 2>&1 || true
  if [ -n "$port_forward_log" ]; then rm -f "$port_forward_log"; fi
  if [ -n "$response_file" ]; then rm -f "$response_file"; fi
  if [ -n "$header_file" ]; then rm -f "$header_file"; fi
}
trap cleanup EXIT HUP INT TERM

# 任务 Pod 使用运行时镜像；从控制面的 -runner-image 参数读取，不用控制面自己的镜像。
image_ref=$(kubectl --context "$context_name" -n fusion get deployment/fusion-control-plane -o json \
  | python3 -c 'import json,sys; args=json.load(sys.stdin)["spec"]["template"]["spec"]["containers"][0].get("args",[]); print(next((a.split("=",1)[1] for a in args if a.startswith("-runner-image=")),""))')
case "$image_ref" in
  *@sha256:*) ;;
  *) echo "deployed runtime image is not digest-pinned: $image_ref" >&2; exit 1 ;;
esac

kubectl --context "$context_name" get crd sandboxes.agents.x-k8s.io >/dev/null
kubectl --context "$context_name" create namespace "$namespace" --dry-run=client -o yaml | kubectl --context "$context_name" apply -f - >/dev/null
kubectl --context "$context_name" -n "$namespace" delete sandbox "$sandbox_name" --ignore-not-found --wait=true >/dev/null 2>&1 || true

if [ "$runtime_class" = default ]; then
  runtime_class_filter='/RUNTIME_CLASS_FIELD/d'
else
  runtime_class_filter="s/RUNTIME_CLASS_FIELD/runtimeClassName: ${runtime_class}/"
fi
sed -e "$runtime_class_filter" -e "s|RUNNER_IMAGE|${image_ref}|g" <<'EOF' | kubectl --context "$context_name" apply -f - >/dev/null
apiVersion: agents.x-k8s.io/v1beta1
kind: Sandbox
metadata:
  name: web-runtime-smoke
  namespace: fusion
  labels:
    app.kubernetes.io/name: fusion-task-web-runtime-smoke
    app.kubernetes.io/part-of: fusion
    app.kubernetes.io/managed-by: fusion
    fusion.io/task-id: task-smoke
    fusion.io/installation-id: fusion-local
spec:
  shutdownPolicy: Delete
  podTemplate:
    metadata:
      labels:
        app.kubernetes.io/name: fusion-task-web-runtime-smoke
        app.kubernetes.io/part-of: fusion
        app.kubernetes.io/managed-by: fusion
        fusion.io/task-id: task-smoke
        fusion.io/installation-id: fusion-local
    spec:
      RUNTIME_CLASS_FIELD
      restartPolicy: Never
      serviceAccountName: fusion-runner
      automountServiceAccountToken: false
      securityContext:
        runAsNonRoot: true
        runAsUser: 10001
        runAsGroup: 10001
        fsGroup: 10001
        seccompProfile: { type: RuntimeDefault }
      containers:
        - name: runner
          image: RUNNER_IMAGE
          imagePullPolicy: IfNotPresent
          command: ["/bin/sh", "-ec"]
          args: ["mkdir -p /workspace/repository && git -C /workspace/repository init -b main && git -C /workspace/repository config user.name smoke && git -C /workspace/repository config user.email smoke@example.invalid && printf 'smoke\n' > /workspace/repository/README.md && git -C /workspace/repository add README.md && git -C /workspace/repository commit -m smoke && exec /app/fusion-harness workflow"]
          env:
            - { name: FUSION_WORKSPACE_ID, value: smoke-workspace }
            - { name: FUSION_TASK_ID, value: task-smoke }
            - { name: FUSION_TASK_RUNTIME_GENERATION, value: "1" }
            - { name: FUSION_RUNNER_TOKEN, value: smoke-runner-token }
            - { name: FUSION_SANDBOX_GATEWAY_TOKEN, value: smoke-gateway-bearer }
            - { name: FUSION_TASK_GATEWAY_ID, value: smoke-gateway }
            - { name: FUSION_TASK_GATEWAY_REVISION, value: "1" }
            - { name: FUSION_TASK_CREDENTIAL_REVISION, value: "1" }
            - { name: FUSION_TASK_MODEL_PROFILE, value: smoke-model }
            - { name: FUSION_TASK_PROVIDER_ID, value: openai-compatible }
            - { name: FUSION_TASK_MODEL_ID, value: smoke-model }
            - { name: FUSION_TASK_BASE_URL, value: "http://127.0.0.1:65534/v1" }
            - { name: FUSION_LLM_GATEWAY_API_KEY, value: smoke-model-key }
            - { name: FUSION_GIT_TOKEN, value: smoke-git-token }
            - { name: FUSION_TASK_EGRESS_PROXY_ADDRESS, value: "127.0.0.1:65534" }
            - { name: FUSION_TASK_EGRESS_PROXY_TASK, value: task-smoke }
            - { name: FUSION_LLM_EGRESS_PROXY_TOKEN, value: smoke-egress-token }
          ports:
            - { name: control, containerPort: 8081 }
            - { name: web, containerPort: 8082 }
          readinessProbe:
            httpGet: { path: /healthz, port: control }
            periodSeconds: 2
            failureThreshold: 60
          securityContext:
            allowPrivilegeEscalation: false
            readOnlyRootFilesystem: true
            capabilities: { drop: ["ALL"] }
          resources:
            requests: { cpu: 100m, memory: 256Mi }
            limits: { cpu: "1", memory: 1Gi }
          volumeMounts:
            - { name: workspace, mountPath: /workspace }
            - { name: runtime, mountPath: /var/lib/fusion }
            - { name: home, mountPath: /home/fusion }
            - { name: tmp, mountPath: /tmp }
            - { name: agent-session, mountPath: /var/run/fusion-agent }
            - { name: agent-owner, mountPath: /var/run/fusion-owner }
      volumes:
        - { name: workspace, emptyDir: {} }
        - { name: runtime, emptyDir: {} }
        - { name: home, emptyDir: {} }
        - { name: tmp, emptyDir: {} }
        - { name: agent-session, emptyDir: {} }
        - { name: agent-owner, emptyDir: {} }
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

# Kubernetes port-forward terminates gVisor HTTP/2 prior-knowledge streams before
# the Runner receives the client preface. Production traffic reaches the Runner
# from the in-cluster Sandbox Gateway, so use a short-lived, narrowly authorized
# in-cluster TCP relay for both listeners when this smoke runs under gVisor.
port_forward_pod=$pod_name
control_target_port=8081
web_target_port=8082
if [ "$runtime_class" != default ]; then
  pod_ip=$(kubectl --context "$context_name" -n "$namespace" get "pod/${pod_name}" -o jsonpath='{.status.podIP}')
  if [ -z "$pod_ip" ]; then
    echo "Agent Sandbox Pod has no IP" >&2
    exit 1
  fi
  kubectl --context "$context_name" -n "$namespace" delete pod "$relay_name" --ignore-not-found --wait=true >/dev/null 2>&1 || true
  kubectl --context "$context_name" -n "$namespace" delete networkpolicy "$relay_policy_name" --ignore-not-found --wait=true >/dev/null 2>&1 || true
  sed -e "s|RUNNER_IMAGE|${image_ref}|g" -e "s|RUNNER_IP|${pod_ip}|g" <<'EOF' | kubectl --context "$context_name" apply -f - >/dev/null
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: web-runtime-smoke-relay
  namespace: fusion
spec:
  podSelector:
    matchLabels:
      fusion.io/task-id: task-smoke
  policyTypes: ["Ingress"]
  ingress:
    - from:
        - podSelector:
            matchLabels:
              fusion.io/deployment-smoke-relay: web-runtime
      ports:
        - { protocol: TCP, port: 8081 }
        - { protocol: TCP, port: 8082 }
---
apiVersion: v1
kind: Pod
metadata:
  name: web-runtime-smoke-relay
  namespace: fusion
  labels:
    fusion.io/deployment-smoke-relay: web-runtime
spec:
  restartPolicy: Never
  automountServiceAccountToken: false
  securityContext:
    runAsNonRoot: true
    runAsUser: 10001
    runAsGroup: 10001
    seccompProfile: { type: RuntimeDefault }
  containers:
    - name: relay
      image: RUNNER_IMAGE
      imagePullPolicy: IfNotPresent
      command: ["python3", "-u", "-c"]
      args:
        - |
          import os, socket, threading
          target = os.environ["TARGET_IP"]
          def pump(source, destination):
              try:
                  while True:
                      data = source.recv(65536)
                      if not data:
                          break
                      destination.sendall(data)
              finally:
                  try:
                      destination.shutdown(socket.SHUT_WR)
                  except OSError:
                      pass
          def serve(local_port, remote_port):
              listener = socket.socket()
              listener.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
              listener.bind(("0.0.0.0", local_port))
              listener.listen()
              while True:
                  client, _ = listener.accept()
                  upstream = socket.create_connection((target, remote_port), 10)
                  threading.Thread(target=pump, args=(client, upstream), daemon=True).start()
                  threading.Thread(target=pump, args=(upstream, client), daemon=True).start()
          threading.Thread(target=serve, args=(18081, 8081), daemon=True).start()
          serve(18082, 8082)
      env:
        - { name: TARGET_IP, value: "RUNNER_IP" }
      ports:
        - { name: control, containerPort: 18081 }
        - { name: web, containerPort: 18082 }
      readinessProbe:
        tcpSocket: { port: control }
        periodSeconds: 1
        failureThreshold: 30
      securityContext:
        allowPrivilegeEscalation: false
        readOnlyRootFilesystem: true
        capabilities: { drop: ["ALL"] }
      resources:
        requests: { cpu: 10m, memory: 16Mi }
        limits: { cpu: 100m, memory: 64Mi }
EOF
  kubectl --context "$context_name" -n "$namespace" wait --for=condition=Ready "pod/${relay_name}" --timeout=1m
  port_forward_pod=$relay_name
  control_target_port=18081
  web_target_port=18082
fi

port_forward_log=$(mktemp)
response_file=$(mktemp)
header_file=$(mktemp)
kubectl --context "$context_name" -n "$namespace" port-forward "pod/${port_forward_pod}" ":${control_target_port}" ":${web_target_port}" >"$port_forward_log" 2>&1 &
port_forward_pid=$!
local_control_port=""
local_port=""
attempt=0
while [ "$attempt" -lt 60 ]; do
  local_control_port=$(sed -n "s/^Forwarding from 127\\.0\\.0\\.1:\\([0-9][0-9]*\\) -> ${control_target_port}$/\\1/p" "$port_forward_log" | head -1)
  local_port=$(sed -n "s/^Forwarding from 127\\.0\\.0\\.1:\\([0-9][0-9]*\\) -> ${web_target_port}$/\\1/p" "$port_forward_log" | head -1)
  if [ -n "$local_control_port" ] && [ -n "$local_port" ]; then break; fi
  if ! kill -0 "$port_forward_pid" >/dev/null 2>&1; then
    cat "$port_forward_log" >&2
    exit 1
  fi
  attempt=$((attempt + 1))
  sleep 1
done
if [ -z "$local_control_port" ] || [ -z "$local_port" ]; then
  echo "timed out waiting for Runner control/web port-forward" >&2
  exit 1
fi

if ! go run ./components/helpers/deployment-smoke/cmd/runner-start-smoke \
  -address "127.0.0.1:${local_control_port}" -token smoke-runner-token \
  -workspace-id "$workspace_id" -task-id "$task_id" -task-workspace "$task_workspace"; then
  kubectl --context "$context_name" -n "$namespace" logs "$pod_name" --tail=100 >&2 || true
  exit 1
fi

base_url="http://127.0.0.1:${local_port}/sandboxes/${workspace_id}/${task_id}"
agent_url="${base_url}/agent/g/1/worknodes/smoke/attempts/1/"
status=$(curl --silent --show-error --output "$response_file" --write-out '%{http_code}' "$agent_url")
if [ "$status" != 401 ]; then
  echo "Runner web listener accepted an unauthenticated request: HTTP $status" >&2
  exit 1
fi

attempt=0
while [ "$attempt" -lt 60 ]; do
  status=$(curl --location --silent --show-error --dump-header "$header_file" --output "$response_file" --write-out '%{http_code}' -H "Authorization: Bearer ${gateway_bearer}" -H "X-Forwarded-User: deployment-smoke" "$agent_url")
  if [ "$status" = 200 ] && grep -Eiq 'code-server|visual studio code|workbench' "$response_file"; then break; fi
  attempt=$((attempt + 1))
  sleep 1
done
if [ "$status" != 200 ] || ! grep -Eiq 'code-server|visual studio code|workbench' "$response_file"; then
  echo "code-server task route did not become ready: HTTP $status" >&2
  cat "$header_file" >&2
  head -c 500 "$response_file" >&2
  printf '\n' >&2
  kubectl --context "$context_name" -n "$namespace" logs "$pod_name" --tail=100 >&2 || true
  exit 1
fi

if ! kubectl --context "$context_name" -n "$namespace" exec "$pod_name" -- sh -ec '
  for command_line in /proc/[0-9]*/cmdline; do
    command=$(tr "\000" " " < "$command_line" 2>/dev/null || true)
    case "$command" in
      *" /usr/lib/code-server --socket "*)
        settings=$(find /var/lib/fusion/developer-services/attempt-ide -path "*/data/User/settings.json" -print -quit)
        test -n "$settings"
        grep -F "\"extensions.autoUpdate\": false" "$settings" >/dev/null
        grep -F "\"telemetry.telemetryLevel\": \"off\"" "$settings" >/dev/null
        if grep -Eq "chatgpt\.cliExecutable|claudeCode\.claudeProcessWrapper|acpOfficialUi\.|fusion\.sessionBootstrap|extensions\.supportNodeGlobalNavigator" "$settings"; then
          echo "plain code-server settings contain a retired extension bridge" >&2
          exit 1
        fi
        extensions="${settings%/data/User/settings.json}/extensions"
        test -d "$extensions"
        case "$command" in
          *"--extensions-dir $extensions "*) ;;
          *) echo "code-server is not using writable instance extensions" >&2; exit 1 ;;
        esac
        test -r "$extensions/skymythos.fusion-workspace-0.1.0/package.json"
        test -r "$extensions/skymythos.fusion-workspace-0.1.0/extension.js"
        test -w "$extensions"
        test ! -e /opt/fusion/code-server/extensions/extensions.json
        test ! -e /opt/fusion/code-server/extensions/.obsolete
        exit 0
        ;;
    esac
  done
  echo "attempt-scoped code-server process was not found" >&2
  exit 1
'; then
  echo "plain code-server runtime contract is not satisfied" >&2
  kubectl --context "$context_name" -n "$namespace" logs "$pod_name" --tail=100 >&2 || true
  exit 1
fi

if ! FUSION_SMOKE_TERMINAL_URL="ws://127.0.0.1:${local_port}/sandboxes/${workspace_id}/${task_id}/terminal/ws" \
  FUSION_SMOKE_GATEWAY_BEARER="$gateway_bearer" \
  go run ./components/helpers/deployment-smoke/cmd/terminal-smoke; then
  echo "native PTY task route is unavailable" >&2
  kubectl --context "$context_name" -n "$namespace" logs "$pod_name" --tail=100 >&2 || true
  exit 1
fi

service_count=$(kubectl --context "$context_name" -n "$namespace" get service -l fusion.io/task-id="$task_id" -o json | jq '.items | length')
if [ "$service_count" -ne 0 ]; then
  echo "Agent Sandbox web smoke unexpectedly created a per-task Service" >&2
  exit 1
fi
echo "Agent Runner web smoke passed: ${namespace}/${sandbox_name}, Pod ${pod_name}, code-server + native PTY Broker, no per-task Service."
