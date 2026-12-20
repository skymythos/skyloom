#!/usr/bin/env bash
# 在没有 Docker 和 Kubernetes 的云端 VM 上启动 Console 与控制面，供验证使用。
# 用法：stack.sh up | down | status | reset | env
#   up      启动 PostgreSQL、两个替身服务和控制面，并等到 /healthz 返回 200（幂等）
#   down    停止全部进程（保留数据）
#   status  逐项检查进程和 HTTP 健康；任一项不健康时退出码为 1
#   reset   停止、删除数据库、重新启动（镜像等设置会持久化进数据库，换参数时用它）
#   env     输出控制面使用的环境变量，可用 `source <(stack.sh env)` 复用
# 不使用任何线上凭据；全部密钥都是本地固定的假值。
set -euo pipefail

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
HERE=$REPO/scripts/local-verify
STATE=${FUSION_LOCAL_VERIFY_DIR:-$REPO/.fusion/local-verify}
BASE_PORT=${FUSION_LOCAL_VERIFY_PORT:-8080}
WEBHOOK_PORT=${FUSION_LOCAL_VERIFY_WEBHOOK_PORT:-8081}
PG_PORT=${FUSION_LOCAL_VERIFY_PG_PORT:-55432}
S3_PORT=19000
E2B_PORT=${FUSION_LOCAL_VERIFY_E2B_PORT:-19001}
K8S_PORT=16443
SA_DIR=/var/run/secrets/kubernetes.io/serviceaccount
# 镜像必须带 sha256 摘要，值本身不会被拉取。
RUNNER_IMAGE=fusion-runtime@sha256:$(printf 'a%.0s' $(seq 64))
PRODUCER_IMAGE=fusion-control-plane@sha256:$(printf 'b%.0s' $(seq 64))

die() { echo "stack.sh: $*" >&2; exit 1; }

require_tools() {
  local tool
  for tool in go pnpm node python3 openssl curl sudo; do
    command -v "$tool" > /dev/null || die "缺少命令 $tool，请先安装后重试"
  done
}

pg_installed() { ls -d /usr/lib/postgresql/*/bin > /dev/null 2>&1; }

pg_bin() {
  local dir
  dir=$(ls -d /usr/lib/postgresql/*/bin 2>/dev/null | sort -V | tail -1 || true)
  if [ -z "$dir" ]; then
    echo "安装 PostgreSQL（apt）" >&2
    { sudo apt-get update && sudo apt-get install -y postgresql postgresql-client; } >&2 \
      || die "安装 PostgreSQL 失败。请手动执行：sudo apt-get update && sudo apt-get install -y postgresql postgresql-client"
    dir=$(ls -d /usr/lib/postgresql/*/bin 2>/dev/null | sort -V | tail -1 || true)
    [ -n "$dir" ] || die "未找到 /usr/lib/postgresql/*/bin，请确认 PostgreSQL 已安装"
  fi
  echo "$dir"
}

psql_admin() { "$(pg_bin)/psql" -h 127.0.0.1 -p "$PG_PORT" -U postgres -v ON_ERROR_STOP=1 -qAt "$@"; }

write_secret() { [ -f "$STATE/$1" ] || printf '%s' "$2" > "$STATE/$1"; chmod 600 "$STATE/$1"; }

print_env() {
  cat <<EOF
export FUSION_DATABASE_URL='postgres://postgres@127.0.0.1:$PG_PORT/fusion?sslmode=disable'
export FUSION_DIAGNOSTIC_ROOT='$STATE/diagnostics'
export FUSION_PROJECT_MEMORY_URL='http://127.0.0.1:8085'
export FUSION_PROJECT_MEMORY_LISTEN='127.0.0.1:8085'
export FUSION_PROJECT_MEMORY_MASTER_TOKEN_FILE='$STATE/memory.token'
export FUSION_ALLOW_ANONYMOUS_PUBLIC_GIT=1
export FUSION_ENCRYPTION_KEY_FILE='$STATE/platform.key'
export FUSION_MEMORY_ENABLED='${FUSION_LOCAL_VERIFY_MEMORY_ENABLED:-true}'
export FUSION_LIGHTRAG_NAMESPACE_ASSERTION_KEY=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
export FUSION_KNOWLEDGE_S3_ENDPOINT='http://127.0.0.1:$S3_PORT'
export FUSION_KNOWLEDGE_S3_BUCKET=knowledge
export FUSION_KNOWLEDGE_S3_ACCESS_KEY=access
export FUSION_KNOWLEDGE_S3_SECRET_KEY=secret
export FUSION_CAPABILITY_S3_ENDPOINT='127.0.0.1:$S3_PORT'
export FUSION_CAPABILITY_S3_ACCESS_KEY=access
export FUSION_CAPABILITY_S3_SECRET_KEY=secret
export FUSION_CAPABILITY_S3_BUCKET=capabilities
export FUSION_CAPABILITY_S3_REGION=us-east-1
export FUSION_CAPABILITY_S3_SECURE=0
export FUSION_SANDBOX_TOKEN_KEY=0123456789abcdef0123456789abcdef
export FUSION_SANDBOX_ACCESS_KEY=MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY
export FUSION_SANDBOX_GATEWAY_RESOLVER_TOKEN=resolver-token
export FUSION_PUBLIC_BASE_URL='http://127.0.0.1:$BASE_PORT'
export FUSION_WEBHOOK_ADDRESS='127.0.0.1:$WEBHOOK_PORT'
export FUSION_SETUP_TOKEN=local-verify-setup-token
export FUSION_AUTOMATION_ROUTINE_PRODUCER_IMAGE='$PRODUCER_IMAGE'
export FUSION_MANAGED_E2B_ENABLED=true
export FUSION_MANAGED_E2B_API_URL='http://127.0.0.1:$E2B_PORT'
export FUSION_MANAGED_E2B_API_KEY=local-verify-e2b-key
export FUSION_MANAGED_E2B_DATA_PROXY_ADDR='127.0.0.1:$E2B_PORT'
export FUSION_MANAGED_TRANSCRIPT_S3_MEMORY=true
export FUSION_POD_NAMESPACE=fusion
export KUBERNETES_SERVICE_HOST=127.0.0.1
export KUBERNETES_SERVICE_PORT_HTTPS=$K8S_PORT
export OTEL_SDK_DISABLED=true
EOF
}

# alive 判断 pid 文件记录的进程是否还在运行。
alive() { [ -f "$STATE/$1.pid" ] && kill -0 "$(cat "$STATE/$1.pid")" 2>/dev/null; }

# spawn name command...：后台启动，日志写入 STATE/name.log。
spawn() {
  local name=$1; shift
  alive "$name" && return 0
  nohup setsid "$@" > "$STATE/$name.log" 2>&1 &
  echo $! > "$STATE/$name.pid"
}

stop_one() {
  alive "$1" && kill "$(cat "$STATE/$1.pid")" 2>/dev/null || true
  rm -f "$STATE/$1.pid"
}

start_postgres() {
  local bin; bin=$(pg_bin)
  [ -d "$STATE/pg" ] || "$bin/initdb" -D "$STATE/pg" -A trust -U postgres > "$STATE/initdb.log"
  if ! "$bin/pg_isready" -q -h 127.0.0.1 -p "$PG_PORT"; then
    "$bin/pg_ctl" -D "$STATE/pg" -o "-p $PG_PORT -k $STATE -c listen_addresses=127.0.0.1" -l "$STATE/pg.log" -w start > /dev/null
  fi
  [ "$(psql_admin -d postgres -c "select 1 from pg_database where datname='fusion'")" = 1 ] \
    || psql_admin -d postgres -c 'create database fusion' > /dev/null
}

# install_service_account 写入控制面在集群内读取的 service account 文件。
install_service_account() {
  if [ ! -f "$STATE/k8s.crt" ]; then
    openssl req -x509 -newkey rsa:2048 -nodes -keyout "$STATE/k8s.key" -out "$STATE/k8s.crt" -days 3650 \
      -subj /CN=127.0.0.1 -addext subjectAltName=IP:127.0.0.1 2> /dev/null
  fi
  if ! cmp -s "$STATE/k8s.crt" "$SA_DIR/ca.crt" 2> /dev/null; then
    sudo mkdir -p "$SA_DIR"
    sudo cp "$STATE/k8s.crt" "$SA_DIR/ca.crt"
    echo fake-token | sudo tee "$SA_DIR/token" > /dev/null
    echo fusion | sudo tee "$SA_DIR/namespace" > /dev/null
    sudo chmod -R a+rX /var/run/secrets
  fi
}

prepare_state() {
  mkdir -p "$STATE/diagnostics" "$STATE/runtime"
  write_secret memory.token 'memory-token-0123456789abcdef0123456789'
  write_secret platform.key '0123456789abcdef0123456789abcdef'
}

# build_web 把 corepack 缓存放到状态目录。缓存不可写时打印日志后退出，不再把 pnpm 的输出丢掉。
build_web() {
  export COREPACK_HOME="${COREPACK_HOME:-$STATE/corepack}"
  export COREPACK_ENABLE_DOWNLOAD_PROMPT=0
  mkdir -p "$COREPACK_HOME" || die "无法创建 COREPACK_HOME=$COREPACK_HOME。corepack 需要可写缓存，可改设 COREPACK_HOME。"
  local log="$STATE/web-build.log"
  if ! (cd "$REPO" && pnpm install --frozen-lockfile && pnpm build:web) >"$log" 2>&1; then
    echo "stack.sh: 构建 Console 失败（COREPACK_HOME=$COREPACK_HOME）" >&2
    tail -n 40 "$log" >&2 || true
    die "完整日志：$log"
  fi
}

build_artifacts() {
  mkdir -p "$STATE/bin"
  (cd "$REPO/components/control-plane" && GOWORK=off go build -o "$STATE/bin/control-plane" ./cmd/control-plane)
  if [ ! -f "$REPO/components/console/web/dist/index.html" ] || [ -n "${FUSION_LOCAL_VERIFY_REBUILD_WEB:-}" ]; then
    build_web
  fi
}

start_control_plane() {
  alive control-plane && return 0
  # shellcheck disable=SC1090
  source <(print_env)
  spawn control-plane "$STATE/bin/control-plane" \
    --address "127.0.0.1:$BASE_PORT" --git-proxy-address 127.0.0.1:8082 \
    --runtime-dir "$STATE/runtime" --web-dir "$REPO/components/console/web/dist" \
    --sandbox-gateway-url "http://127.0.0.1:$BASE_PORT" \
    --runner-image "$RUNNER_IMAGE" --development-environment-image "$RUNNER_IMAGE" --sandbox-runtime-class default
}

wait_healthy() {
  local i
  for i in $(seq 1 60); do
    if curl -fsS -o /dev/null "http://127.0.0.1:$BASE_PORT/healthz" 2> /dev/null; then return 0; fi
    alive control-plane || { tail -n 20 "$STATE/control-plane.log" >&2; die "控制面已退出"; }
    sleep 1
  done
  tail -n 20 "$STATE/control-plane.log" >&2
  die "控制面 60 秒内没有就绪"
}

cmd_up() {
  require_tools
  prepare_state
  start_postgres
  install_service_account
  spawn fake-s3 python3 "$HERE/fake_s3.py" "$S3_PORT"
  spawn fake-e2b python3 "$HERE/fake_e2b.py" "$E2B_PORT"
  spawn fake-k8s python3 "$HERE/fake_k8s.py" "$K8S_PORT" "$STATE/k8s.crt" "$STATE/k8s.key"
  build_artifacts
  start_control_plane
  wait_healthy
  echo "控制面就绪：http://127.0.0.1:$BASE_PORT（状态目录 $STATE）"
}

cmd_down() {
  stop_one control-plane
  stop_one fake-k8s
  stop_one fake-e2b
  stop_one fake-s3
  if [ -d "$STATE/pg" ] && pg_installed; then "$(pg_bin)/pg_ctl" -D "$STATE/pg" -m fast stop > /dev/null 2>&1 || true; fi
}

cmd_status() {
  local bad=0 name
  for name in control-plane fake-k8s fake-e2b fake-s3; do
    if alive "$name"; then echo "ok   $name"; else echo "DOWN $name"; bad=1; fi
  done
  if pg_installed && "$(pg_bin)/pg_isready" -q -h 127.0.0.1 -p "$PG_PORT"; then echo "ok   postgres:$PG_PORT"; else echo "DOWN postgres:$PG_PORT"; bad=1; fi
  if curl -fsS -o /dev/null "http://127.0.0.1:$BASE_PORT/healthz" 2> /dev/null; then echo "ok   GET /healthz"; else echo "DOWN GET /healthz"; bad=1; fi
  if curl -fsS "http://127.0.0.1:$BASE_PORT/" 2> /dev/null | grep -q '<div id="root">'; then echo "ok   GET / (Console)"; else echo "DOWN GET / (Console)"; bad=1; fi
  return $bad
}

cmd_reset() {
  stop_one control-plane
  start_postgres
  psql_admin -d postgres -c 'drop database if exists fusion with (force)' -c 'create database fusion' > /dev/null
  rm -f "$STATE/session.cookies" "$STATE/seed.json"
  cmd_up
}

case "${1:-}" in
  up) cmd_up ;;
  down) cmd_down ;;
  status) cmd_status ;;
  reset) cmd_reset ;;
  env) print_env ;;
  *) die "用法：stack.sh up|down|status|reset|env" ;;
esac
