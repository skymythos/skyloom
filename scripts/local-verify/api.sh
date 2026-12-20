#!/usr/bin/env bash
# 带登录 cookie 的 curl 封装，打本地验证栈的 API。
# 用法：
#   api.sh login                          登录（必要时先 setup），cookie 写入 $STATE/session.cookies
#   api.sh GET  <path> [curl 参数...]
#   api.sh POST <path> '<json>' [curl 参数...]   自动带 Origin 与 Idempotency-Key
# 例：api.sh POST /api/v1/cowork/definition-list '{"workspaceId":"..."}'
# cookie 缺失或失效（/api/v1/auth/me 非 200）时自动重新登录。
set -euo pipefail

HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
REPO=$(cd "$HERE/../.." && pwd)
STATE=${FUSION_LOCAL_VERIFY_DIR:-$REPO/.fusion/local-verify}
BASE=http://127.0.0.1:${FUSION_LOCAL_VERIFY_PORT:-8080}
JAR=$STATE/session.cookies

login() { python3 -c "import sys; sys.path.insert(0, '$HERE'); import lib; lib.Client().login()"; }

ensure_session() {
  local status
  status=$(curl -s -o /dev/null -w '%{http_code}' -b "$JAR" "$BASE/api/v1/auth/me" 2>/dev/null || true)
  [ "$status" = 200 ] || login
}

method=${1:?用法：api.sh login | GET <path> | POST <path> <json>}
if [ "$method" = login ]; then login; echo "已登录，cookie：$JAR"; exit 0; fi
path=${2:?缺少 path}
ensure_session
shift 2

case "$method" in
  GET) exec curl -sS -b "$JAR" "$BASE$path" "$@" ;;
  POST)
    body=${1:?POST 需要 JSON 请求体}; shift
    exec curl -sS -b "$JAR" -X POST "$BASE$path" \
      -H "Origin: $BASE" -H 'Content-Type: application/json' \
      -H "Idempotency-Key: $(python3 -c 'import uuid; print(uuid.uuid4())')" \
      -d "$body" "$@" ;;
  *) echo "api.sh: 不支持的方法 $method" >&2; exit 2 ;;
esac
