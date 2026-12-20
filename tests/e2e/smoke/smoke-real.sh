#!/usr/bin/env sh
set -eu

# Reproducible Agent Sandbox + gVisor proof for the real Task boundary. The operator
# supplies an already configured Gateway profile; this script never reads or
# prints its administrator credential.
: "${FUSION_SMOKE_GATEWAY_ID:?set an existing Gateway ID}"
: "${FUSION_SMOKE_MODEL_PROFILE:?set an existing Model Profile}"
: "${FUSION_SMOKE_SESSION_COOKIE:?set the authenticated fusion_session cookie}"

cluster_name=${FUSION_AGENT_SANDBOX_CLUSTER_NAME:-fusion-agent-sandbox}
kube_context="kind-${cluster_name}"
project_root=$(CDPATH= cd -- "$(dirname -- "$0")/../../.." && pwd)
base_url=${FUSION_SMOKE_BASE_URL:-http://127.0.0.1:8080}
workspace=${FUSION_SMOKE_WORKSPACE:-platform-engineering}
repository=${FUSION_SMOKE_REPOSITORY:-SkyMythos-ai/fusion-harness}
branch=${FUSION_SMOKE_BRANCH:-main}

rpc() {
  curl --fail --silent --show-error -H 'Content-Type: application/json' -H "Cookie: fusion_session=${FUSION_SMOKE_SESSION_COOKIE}" -d "$1" "$base_url/rpc/v1"
}

wait_health() {
  curl --retry 30 --retry-delay 1 --retry-all-errors --fail --silent --show-error "$base_url/healthz" >/dev/null
}

create_payload=$(jq -nc \
  --arg workspace "$workspace" --arg repository "$repository" --arg branch "$branch" \
  --arg gateway "$FUSION_SMOKE_GATEWAY_ID" --arg model "$FUSION_SMOKE_MODEL_PROFILE" \
  '{jsonrpc:"2.0",id:1,method:"task.create",params:{workspaceId:$workspace,title:"OrbStack real Sandbox smoke",flowId:"feature-delivery",flowVersion:"1.4.2",repository:$repository,baseBranch:$branch,modelRef:{gatewayId:$gateway,model:$model},documents:[],workItems:[]}}')
create_response=$(rpc "$create_payload")
task_id=$(printf '%s' "$create_response" | jq -er '.result.taskId')

sandbox_name=$(kubectl --context "$kube_context" -n fusion get sandboxes.agents.x-k8s.io -o json | jq -er --arg task "$task_id" '.items[] | select(.metadata.annotations["fusion.io/task-id"] == $task) | .metadata.name')
cleanup() {
  kubectl --context "$kube_context" -n fusion delete sandbox "$sandbox_name" --ignore-not-found >/dev/null 2>&1 || true
  kubectl --context "$kube_context" -n fusion delete secret "$sandbox_name" --ignore-not-found >/dev/null 2>&1 || true
}
trap cleanup EXIT

kubectl --context "$kube_context" -n fusion wait --for=condition=Ready "sandbox/$sandbox_name" --timeout=180s
pod_name=$(kubectl --context "$kube_context" -n fusion get "sandbox/$sandbox_name" -o jsonpath='{.metadata.annotations.agents\.x-k8s\.io/pod-name}')
if [ -z "$pod_name" ]; then
  selector=$(kubectl --context "$kube_context" -n fusion get "sandbox/$sandbox_name" -o jsonpath='{.status.selector}')
  pod_name=$(kubectl --context "$kube_context" -n fusion get pods -l "$selector" -o jsonpath='{range .items[*]}{.metadata.name}{"\n"}{end}' | awk 'NF { print; exit }')
fi
if [ -z "$pod_name" ]; then
  echo "Agent Sandbox reached Ready without a backing Pod" >&2
  exit 1
fi
kubectl --context "$kube_context" -n fusion wait --for=condition=Ready "pod/$pod_name" --timeout=180s
test "$(kubectl --context "$kube_context" -n fusion get "pod/$pod_name" -o jsonpath='{.spec.runtimeClassName}')" = gvisor
node_name=$(kubectl --context "$kube_context" -n fusion get "pod/$pod_name" -o jsonpath='{.spec.nodeName}')
container_id=$(kubectl --context "$kube_context" -n fusion get "pod/$pod_name" -o jsonpath='{.status.containerStatuses[?(@.name=="runner")].containerID}')
container_id=${container_id#containerd://}
docker exec "$node_name" ctr -n k8s.io containers info "$container_id" | grep -q '"Name": "io.containerd.runsc.v1"'
kubectl --context "$kube_context" -n fusion exec "$pod_name" -- codex-acp --version | grep -Fx '@agentclientprotocol/codex-acp 2.12.1'
kubectl --context "$kube_context" -n fusion exec "$pod_name" -- claude-agent-acp --version | grep -Fx '0.113.0'
kubectl --context "$kube_context" -n fusion exec "$pod_name" -- node -p "require('/usr/local/lib/node_modules/@agentclientprotocol/codex-acp/node_modules/@openai/codex/package.json').version" | grep -Fx '0.172.0'
kubectl --context "$kube_context" -n fusion exec "$pod_name" -- node -p "require('/usr/local/lib/node_modules/@agentclientprotocol/claude-agent-acp/node_modules/@anthropic-ai/claude-agent-sdk/package.json').version" | grep -Fx '0.3.332'
kubectl --context "$kube_context" -n fusion exec "$pod_name" -- rg -q '"fusion/usage"' /usr/local/lib/node_modules/@agentclientprotocol/codex-acp/dist/index.js
kubectl --context "$kube_context" -n fusion exec "$pod_name" -- rg -q '"fusion/usage"' /usr/local/lib/node_modules/@agentclientprotocol/claude-agent-acp/dist/v1/acp-agent.js
kubectl --context "$kube_context" -n fusion exec "$pod_name" -- rg -q '"fusion/context"' /usr/local/lib/node_modules/@agentclientprotocol/claude-agent-acp/dist/v1/acp-agent.js
kubectl --context "$kube_context" -n fusion exec "$pod_name" -- rg -q 'server\.name === "skymythos-user-question".*server\.name === "skymythos-platform-interaction".*tool_timeout_sec.*3605([^0-9]|$)' /usr/local/lib/node_modules/@agentclientprotocol/codex-acp/dist/index.js
kubectl --context "$kube_context" -n fusion exec "$pod_name" -- rg -q 'server\.name === "skymythos-user-question".*server\.name === "skymythos-platform-interaction".*timeout: 3605000([^0-9]|$)' /usr/local/lib/node_modules/@agentclientprotocol/claude-agent-acp/dist/mcp-servers.js
kubectl --context "$kube_context" -n fusion exec "$pod_name" -- git -C /workspace/repository remote get-url origin | grep -F "$repository"
if [ "${FUSION_SMOKE_TOOLCHAINS:-1}" = "1" ]; then
  kubectl --context "$kube_context" -n fusion exec "$pod_name" -- sh -ec '
    jq -e ".javaVersions | has(\"17\") and has(\"21\") and has(\"25\")" /etc/fusion/toolchains.json >/dev/null
    test "$(command -v java)" = /opt/java/jdk-21/bin/java
    java17 -version 2>&1 | grep -q "version \"17"
    java21 -version 2>&1 | grep -q "version \"21"
    java25 -version 2>&1 | grep -q "version \"25"
    mvn --version | grep -q "Apache Maven 3.9.11"
    gradle --version | grep -q "Gradle 9.0"
    go version | grep -q "go1.26"
    rustc --version | grep -q "rustc 1.89"
    cargo --version | grep -q "cargo 1.89"
    python3 --version | grep -q "Python 3.13"
    node --version | grep -q "v24\."
    pnpm --version | grep -q "9.15.9"
    test "$(which codegraph)" = /usr/local/bin/codegraph
    codegraph --version | grep -qx "1.5.0"

    mkdir -p /tmp/fusion-toolchain-smoke/go /tmp/fusion-toolchain-smoke/python /tmp/fusion-toolchain-smoke/node /tmp/fusion-toolchain-smoke/rust /tmp/fusion-toolchain-smoke/maven /tmp/fusion-toolchain-smoke/gradle
    cd /tmp/fusion-toolchain-smoke/go
    GOMODCACHE="$PWD/cache" go mod init smoke.invalid/go >/dev/null
    GOMODCACHE="$PWD/cache" go mod download github.com/google/uuid@v1.6.0
    python3 -m pip download --no-deps --dest /tmp/fusion-toolchain-smoke/python idna==3.10 >/dev/null
    npm --prefix /tmp/fusion-toolchain-smoke/node install --ignore-scripts --no-audit --no-fund is-number@7.0.0 >/dev/null
    CARGO_HOME=/tmp/fusion-toolchain-smoke/rust cargo search serde --limit 1 >/dev/null
    cd /tmp/fusion-toolchain-smoke/maven
    mvn -q -Dmaven.repo.local="$PWD/repository" dependency:get -Dartifact=org.apache.commons:commons-lang3:3.18.0
    printf "%s\n" "rootProject.name = \"smoke\"" > /tmp/fusion-toolchain-smoke/gradle/settings.gradle
    printf "%s\n" "repositories { mavenCentral() }" "configurations { smoke }" "dependencies { smoke \"org.apache.commons:commons-lang3:3.18.0\" }" "tasks.register(\"resolveSmoke\") { doLast { configurations.smoke.files.each { println(it.name) } } }" > /tmp/fusion-toolchain-smoke/gradle/build.gradle
    gradle --no-daemon -q -p /tmp/fusion-toolchain-smoke/gradle resolveSmoke | grep -q "commons-lang3-3.18.0.jar"
  '
fi

FUSION_SMOKE_WS_URL=$(printf '%s' "$base_url" | sed 's#^http#ws#')/rpc/v1/ws \
FUSION_SMOKE_TASK_ID=$task_id \
FUSION_SMOKE_WORKSPACE=$workspace \
FUSION_SMOKE_SESSION_COOKIE=$FUSION_SMOKE_SESSION_COOKIE \
  sh -c 'cd "$1" && go run ./components/helpers/deployment-smoke/cmd/ws-smoke' sh "$project_root"

kubectl --context "$kube_context" -n fusion rollout restart deployment/fusion-control-plane >/dev/null
kubectl --context "$kube_context" -n fusion rollout status deployment/fusion-control-plane --timeout=120s >/dev/null
wait_health
snapshot_payload=$(jq -nc --arg workspace "$workspace" --arg task "$task_id" '{jsonrpc:"2.0",id:2,method:"task.getSnapshot",params:{workspaceId:$workspace,taskId:$task}}')
rpc "$snapshot_payload" | jq -e --arg task "$task_id" '.result.taskId == $task' >/dev/null

kubectl --context "$kube_context" -n fusion delete sandbox "$sandbox_name" --wait=true >/dev/null
rpc "$snapshot_payload" | jq -e '.result.status == "failed"' >/dev/null
kubectl --context "$kube_context" -n fusion rollout restart deployment/fusion-control-plane >/dev/null
kubectl --context "$kube_context" -n fusion rollout status deployment/fusion-control-plane --timeout=120s >/dev/null
wait_health
rpc "$snapshot_payload" | jq -e '.result.status == "failed"' >/dev/null

printf 'Agent Sandbox + gVisor real Task smoke passed: %s\n' "$task_id"
