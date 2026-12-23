#!/usr/bin/env sh
# 在 OrbStack 上安装 Fusion Agents e2e 环境（预设 environments/agents-e2e.yaml）。
# 阶段 0 推送镜像；阶段 1 安装 Control Plane（含内置 Automation）并在首次安装时创建测试用户；
# 阶段 2 通过平台 API 把 ApiGo 密钥配置为平台与工作区 LLM 凭据，并把 Run Sandbox 的规格调小到本机节点能容纳的大小；
# 阶段 3 做健康检查。
# ApiGo 密钥只经文件和 stdin 进入平台 API，不进入 argv、日志、Kubernetes Secret 或仓库。
set -eu

project_root=$(CDPATH='' cd -- "$(dirname -- "$0")/../../.." && pwd)
kube_context=${FUSION_KUBE_CONTEXT:-orbstack}
namespace=${FUSION_HELM_NAMESPACE:-fusion}
release=${FUSION_HELM_RELEASE:-fusion}
state=${FUSION_AGENTS_E2E_STATE:-$project_root/deploy/.local/agents-e2e}
local_port=${FUSION_AGENTS_E2E_PORT:-18080}
ready_attempts=${FUSION_AGENTS_E2E_READY_ATTEMPTS:-90}
push_images=${FUSION_PUSH_LOCAL_REGISTRY:-$project_root/deploy/images/push-local-registry.sh}
origin="http://localhost:$local_port"
memory_secret=fusion-agents-e2e-memory
e2b_secret=fusion-agents-e2e-e2b
models_file=$project_root/tests/e2e/agents/agents_e2e/models.json
pf_pid=''

fail() {
  echo "deploy-agents-e2e: $*" >&2
  exit 1
}

key_file=${FUSION_LLM_API_KEY_FILE:-$HOME/.config/fusion/llm-api-key}
[ -r "$key_file" ] && [ -s "$key_file" ] || fail "ApiGo 密钥文件 $key_file 不可读或为空"
for tool in helm kubectl jq curl python3; do
  command -v "$tool" >/dev/null 2>&1 || fail "缺少命令 $tool"
done

umask 077
mkdir -p "$state"
chmod 700 "$state"

kctl() {
  kubectl --context "$kube_context" --namespace "$namespace" "$@"
}

# new_secret_file 只在文件不存在时生成随机值，重复安装复用同一值。
new_secret_file() {
  [ -s "$1" ] || python3 -c 'import secrets; print(secrets.token_hex(32), end="")' > "$1"
}

# apply_secret 用 kubectl create 的客户端输出做幂等更新；值只来自 --from-file。
apply_secret() {
  name=$1
  shift
  kctl create secret generic "$name" "$@" --dry-run=client --output yaml | kctl apply --filename - >/dev/null
}

helm_install() {
  helm upgrade --install "$release" "$project_root/deploy/helm/fusion-harness" \
    --kube-context "$kube_context" \
    --namespace "$namespace" \
    --create-namespace \
    --values "$project_root/tests/e2e/agents/agents-e2e.yaml" \
    --values "$state/images.yaml" \
    --values "$state/private-values.json" \
    --set "memory.existingSecret=$memory_secret" \
    --set "managedAgents.e2b.existingSecret=$e2b_secret" \
    "$@" \
    --wait --timeout "${FUSION_HELM_TIMEOUT:-10m}"
}

start_port_forward() {
  kctl port-forward service/fusion-http "$local_port:8080" > "$state/port-forward.log" 2>&1 &
  pf_pid=$!
  attempt=0
  until curl --silent --fail --output /dev/null "$origin/readyz"; do
    attempt=$((attempt + 1))
    [ "$attempt" -lt "$ready_attempts" ] || fail "Control Plane /readyz 未就绪；见 $state/port-forward.log"
    sleep 2
  done
}

stop_port_forward() {
  if [ -n "$pf_pid" ]; then
    kill "$pf_pid" 2>/dev/null || true
    wait "$pf_pid" 2>/dev/null || true
    pf_pid=''
  fi
}
trap stop_port_forward EXIT
trap 'exit 130' INT TERM

# api 发送同源请求；请求体从 stdin 读取，响应写到 stdout。POST 带新的 Idempotency-Key。
api() {
  idempotency=$(python3 -c 'import uuid; print(uuid.uuid4())')
  curl --silent --show-error --fail --request "$1" "$origin$2" \
    --header "Origin: $origin" --header 'Content-Type: application/json' \
    --header "Idempotency-Key: $idempotency" \
    --cookie "$state/admin.cookies" --cookie-jar "$state/admin.cookies" \
    --data-binary @-
}

# api_lookup 把 GET 的响应写到文件 $2，并输出 HTTP 状态码。4xx 不使脚本退出。
api_lookup() {
  curl --silent --show-error --request GET "$origin$1" --header "Origin: $origin" \
    --cookie "$state/admin.cookies" --cookie-jar "$state/admin.cookies" \
    --output "$2" --write-out '%{http_code}'
}

stage_images() {
  echo "阶段 0：推送镜像到本地 registry" >&2
  "$push_images" "$state/images.yaml" >/dev/null
}

prepare_cluster() {
  [ -f "$state/private-values.json" ] || python3 "$project_root/deploy/helm/prepare-values.py" "$state/private-values.json" >/dev/null
  new_secret_file "$state/memory-master"
  new_secret_file "$state/e2b-api-key"
  kubectl --context "$kube_context" create namespace "$namespace" --dry-run=client --output yaml \
    | kubectl --context "$kube_context" apply --filename - >/dev/null
  apply_secret "$memory_secret" \
    "--from-file=project-memory-master=$state/memory-master"
  apply_secret "$e2b_secret" \
    "--from-file=api-key=$state/e2b-api-key"
  if ! kubectl --context "$kube_context" get crd sandboxes.agents.x-k8s.io >/dev/null 2>&1; then
    echo "集群缺少 agent-sandbox CRD；安装控制器" >&2
    FUSION_KUBE_CONTEXT=$kube_context "$project_root/deploy/prerequisites/agent-sandbox/install-controller.sh" >&2
  fi
  if ! kubectl --context "$kube_context" get crd sandboxsets.agents.kruise.io >/dev/null 2>&1; then
    echo "集群缺少 OpenKruise Agents CRD；安装 OpenKruise Agents" >&2
    E2B_ADMIN_API_KEY="$(cat "$state/e2b-api-key")" "$project_root/deploy/prerequisites/openkruise-agents/install-openkruise-agents.sh" --kube-context "$kube_context" >&2
  fi
}

create_users() {
  admin_email=admin@fusion-e2e.test
  member_email=member@fusion-e2e.test
  admin_password=$(python3 -c 'import secrets; print(secrets.token_urlsafe(24))')
  setup_token=$(jq -r '.secrets.setupToken' "$state/private-values.json")
  export admin_email admin_password setup_token
  jq -n '{token: env.setup_token, email: env.admin_email, displayName: "E2E Admin", password: env.admin_password,
    organizationName: "Fusion E2E", organizationSlug: "fusion-e2e"}' | api POST /auth/setup >/dev/null
  jq -n '{email: env.admin_email, password: env.admin_password}' | api POST /auth/login >/dev/null
  workspace_id=$(api GET /api/v1/auth/me < /dev/null \
    | jq -r '[.data.workspaceMemberships[] | select(.workspacePublic) | .workspaceId][0] // empty')
  [ -n "$workspace_id" ] || fail "没有找到 Public Workspace"
  export workspace_id member_email
  member_password=$(jq -n '{workspaceId: env.workspace_id, email: env.member_email, displayName: "E2E Member", role: "workspace_member"}' \
    | api POST /api/v1/workspace-access/member-create | jq -r '.data.initialPassword // empty')
  [ -n "$member_password" ] || fail "创建成员用户失败"
  rm -f "$state/admin.cookies"
  printf "FUSION_E2E_BASE_URL='%s'\nFUSION_E2E_WORKSPACE_ID='%s'\n" "$origin" "$workspace_id" > "$state/credentials.env.tmp"
  printf "FUSION_E2E_ADMIN_EMAIL='%s'\nFUSION_E2E_ADMIN_PASSWORD='%s'\n" "$admin_email" "$admin_password" >> "$state/credentials.env.tmp"
  printf "FUSION_E2E_MEMBER_EMAIL='%s'\nFUSION_E2E_MEMBER_PASSWORD='%s'\n" "$member_email" "$member_password" >> "$state/credentials.env.tmp"
  chmod 600 "$state/credentials.env.tmp"
  mv "$state/credentials.env.tmp" "$state/credentials.env"
}

install_core() {
  echo "阶段 1：安装 Control Plane" >&2
  prepare_cluster
  helm_install
  # 旧版本安装的 Worker 资源不属于这个 Chart 了，删除它们。
  kctl delete deployment,service,networkpolicy fusion-worker --ignore-not-found >/dev/null
  kctl delete secret fusion-worker-secrets --ignore-not-found >/dev/null
  kctl delete pvc fusion-worker-data --ignore-not-found --wait=false >/dev/null
  if [ -f "$state/credentials.env" ]; then
    echo "已有 $state/credentials.env；跳过用户创建" >&2
    return
  fi
  start_port_forward
  create_users
  stop_port_forward
}

# gateway_save_body 输出 llm-gateway/save 的请求体；网关已含清单中的全部模型时不输出。
# 模型清单来自 models_file。Control Plane 自己为 OpenAI 协议加 /v1，所以不设模型级 baseUrl。
gateway_save_body() {
  jq --slurpfile current "$1" '. as $catalog | ($current[0].data) as $gateway
    | [.models[] | {logicalName: .name, providerId: $catalog.gatewayId, pricing: .prices}
        + with_entries(select(.key == "modelId" or .key == "protocol" or .key == "contextWindowTokens" or .key == "maxOutputTokens"))]
    | . as $models
    | if $gateway != null and ([$gateway.models[]?.logicalName] | sort) == ([$models[].logicalName] | sort) then empty
      else ($gateway.revision // 0) as $revision
        | {gateway: {id: $catalog.gatewayId, name: $catalog.name, baseUrl: $catalog.baseUrl,
            protocols: ([$models[].protocol] | unique), models: $models, revision: $revision},
           expectedRevision: $revision}
      end' "$models_file"
}

# ensure_gateway 确保平台 LLM 网关含清单中的全部模型。清单没有变化时不改动网关。
ensure_gateway() {
  status=$(api_lookup "/api/v1/llm-gateway/get?id=$gateway_id" "$state/gateway.json")
  case $status in
    200) ;;
    404) printf '{"data": null}' > "$state/gateway.json" ;;
    *) fail "读取 LLM 网关 $gateway_id 失败：HTTP $status" ;;
  esac
  gateway_save_body "$state/gateway.json" > "$state/gateway-save.json"
  if [ -s "$state/gateway-save.json" ]; then
    api POST /api/v1/llm-gateway/save < "$state/gateway-save.json" >/dev/null
  fi
  rm -f "$state/gateway.json" "$state/gateway-save.json"
}

# set_platform_credential 把 ApiGo 密钥写为平台 LLM 凭据。jq 从文件读取密钥，经 stdin 交给 curl。
# 每次安装都写入一个新版本，所以密钥文件是唯一来源；已准入的 Run 继续使用它们冻结的版本。
set_platform_credential() {
  credential_revision=$(api GET "/api/v1/platform-llm-credential/status?gatewayId=$gateway_id" < /dev/null \
    | jq -r --arg id "$gateway_id" '[.data[]? | select(.gatewayId == $id) | .revision][0] // 0')
  jq -n --rawfile secret "$key_file" --arg id "$gateway_id" --argjson revision "$credential_revision" \
    '{gatewayId: $id, apiKey: ($secret | sub("\\s+$"; "")), expectedRevision: $revision}' \
    | api POST /api/v1/platform-llm-credential/set >/dev/null
}

# set_workspace_credential 写入工作区密钥。发布 Flow 现在要求工作区密钥，平台密钥不能代替。
set_workspace_credential() {
  credential_revision=$(api GET "/api/v1/workspace-llmcredential/status?workspaceId=$FUSION_E2E_WORKSPACE_ID&gatewayId=$gateway_id" < /dev/null \
    | jq -r --arg id "$gateway_id" '[.data[]? | select(.gatewayId == $id) | .revision][0] // 0')
  jq -n --rawfile secret "$key_file" --arg id "$gateway_id" --arg ws "$FUSION_E2E_WORKSPACE_ID" --argjson revision "$credential_revision" \
    '{workspaceId: $ws, gatewayId: $id, apiKey: ($secret | sub("\\s+$"; "")), expectedRevision: $revision}' \
    | api POST /api/v1/workspace-llmcredential/set >/dev/null
}

# configure_run_sandbox 把平台的 Agents 规格设为 e2e 规格，并把任务和开发机镜像设为本次部署的运行时镜像。
# 默认规格（2 CPU / 4 GiB 请求）在本机节点上只能同时运行很少的 Run。镜像目录只在首次启动时写入，
# 重装后不会跟随 -runner-image，所以这里显式更新。规格和镜像都已相同时不改动。
configure_run_sandbox() {
  runtime_image=$(sed -n 's/^  runtime: //p' "$state/images.yaml" | tr -d '\n')
  [ -n "$runtime_image" ] || fail "$state/images.yaml 中没有 runtime 镜像"
  api GET /api/v1/sandbox-runtime/get < /dev/null > "$state/sandbox-runtime.json"
  jq --arg image "$runtime_image" '.data as $c | ($c.agents.resources + {cpuRequestMillis: 250, memoryRequestMiB: 768, cpuLimitMillis: 2000, memoryLimitMiB: 4096}) as $size
    | ($c | .agents.resources = $size
      | reduce ("workflow", "agents", "serverless") as $k (.; if .[$k] then .[$k].image = $image else . end)
      | if .development.images then .development.images |= map(.image = $image) else . end) as $next
    | if $next == $c then empty else {catalog: $next, expectedRevision: $c.revision} end' \
    "$state/sandbox-runtime.json" > "$state/sandbox-runtime-save.json"
  if [ -s "$state/sandbox-runtime-save.json" ]; then
    api POST /api/v1/sandbox-runtime/save < "$state/sandbox-runtime-save.json" >/dev/null
  fi
  rm -f "$state/sandbox-runtime.json" "$state/sandbox-runtime-save.json"
}

configure_platform_llm() {
  echo "阶段 2：把 ApiGo 密钥配置为平台 LLM 凭据" >&2
  # credentials.env 由本脚本写入，值都在单引号内。
  # shellcheck disable=SC1091
  . "$state/credentials.env"
  export FUSION_E2E_ADMIN_EMAIL FUSION_E2E_ADMIN_PASSWORD
  gateway_id=$(jq -r '.gatewayId' "$models_file")
  start_port_forward
  jq -n '{email: env.FUSION_E2E_ADMIN_EMAIL, password: env.FUSION_E2E_ADMIN_PASSWORD}' | api POST /auth/login >/dev/null
  ensure_gateway
  set_platform_credential
  set_workspace_credential
  configure_run_sandbox
  rm -f "$state/admin.cookies"
  stop_port_forward
}

check_health() {
  echo "阶段 3：健康检查" >&2
  for workload in deployment/fusion-control-plane deployment/fusion-ministack statefulset/fusion-postgresql; do
    kctl rollout status "$workload" --timeout "${FUSION_HELM_TIMEOUT:-10m}" >/dev/null
  done
  start_port_forward
  stop_port_forward
  echo "Fusion Agents e2e 环境已就绪。凭据文件：$state/credentials.env"
  echo "访问 Console：kubectl --context $kube_context --namespace $namespace port-forward service/fusion-http $local_port:8080"
}

stage_images
install_core
configure_platform_llm
check_health
