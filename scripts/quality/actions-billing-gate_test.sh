#!/usr/bin/env bash
# 用假 curl 检查额度门：缺 token、低额度、接口失败都不让流水线失败，且不打印 token。
set -euo pipefail
root=$(git rev-parse --show-toplevel)
script=$root/scripts/quality/actions-billing-gate.sh
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
token='super-secret-token-value'

fail() { echo "$1" >&2; exit 1; }

cat > "$tmp/curl" <<'EOF'
#!/bin/sh
out=
url=
while [ "$#" -gt 0 ]; do
  case "$1" in
    -o) out=$2; shift 2 ;;
    -H)
      case "$2" in
        Authorization:*) printf '%s\n' "$2" > "$AUTH_FILE" ;;
      esac
      shift 2
      ;;
    -w) shift 2 ;;
    -sS|-s|-S) shift ;;
    http*|https*) url=$1; shift ;;
    *) shift ;;
  esac
done
printf '%s\n' "$url" > "$URL_FILE"
if [ "${CURL_FAIL:-}" = 1 ]; then exit 1; fi
printf '%s\n' "$FIXTURE_BODY" > "$out"
printf '%s' "$FIXTURE_CODE"
EOF
chmod +x "$tmp/curl"

run_gate() {
  out=$1
  shift
  : > "$tmp/auth"
  : > "$tmp/url"
  set +e
  env -u ACTIONS_BILLING_TOKEN -u ACTIONS_BILLING_THRESHOLD -u ACTIONS_BILLING_INCLUDED_MINUTES -u ACTIONS_BILLING_API_URL \
    PATH="$tmp:$PATH" \
    AUTH_FILE="$tmp/auth" \
    URL_FILE="$tmp/url" \
    GITHUB_OUTPUT="$out" \
    GITHUB_REPOSITORY_OWNER=acme \
    "$@" \
    "$script" > "$tmp/stdout"
  printf '%s' "$?" > "$tmp/status"
  set -e
}

assert_secret_hidden() {
  if grep -q "$token" "$tmp/stdout" "$1"; then fail "输出包含 token"; fi
}

assert_ok() {
  [ "$(cat "$tmp/status")" -eq 0 ] || fail "$1 退出码是 $(cat "$tmp/status")"
  if grep -q '::error::' "$tmp/stdout" "$1"; then fail "$1 把步骤标成失败"; fi
}

run_gate "$tmp/out1"
assert_ok "$tmp/out1"
grep -q '未配置 ACTIONS_BILLING_TOKEN' "$tmp/stdout" || fail "缺 token 时没有提示"
grep -qx 'proceed=true' "$tmp/out1" || fail "缺 token 时应继续"

run_gate "$tmp/out-empty" ACTIONS_BILLING_TOKEN=
assert_ok "$tmp/out-empty"
grep -q '未配置 ACTIONS_BILLING_TOKEN' "$tmp/stdout" || fail "空 secret 时没有提示"
grep -qx 'proceed=true' "$tmp/out-empty" || fail "空 secret 时应继续"
[ ! -s "$tmp/url" ] || fail "空 secret 仍请求了接口"

# 新版 usage/summary 接口：仅累加 Actions 的 minutes，忽略 storage 的 gigabyte-hours。
run_gate "$tmp/out-summary-ok" \
  ACTIONS_BILLING_TOKEN="$token" FIXTURE_CODE=200 \
  FIXTURE_BODY='{"usageItems":[{"product":"Actions","sku":"actions_linux","grossQuantity":120.0,"unitType":"minutes"},{"product":"Actions","sku":"actions_storage","grossQuantity":999.0,"unitType":"gigabyte-hours"}]}' \
  ACTIONS_BILLING_INCLUDED_MINUTES=2000 \
  ACTIONS_BILLING_THRESHOLD=200
assert_ok "$tmp/out-summary-ok"
grep -qx 'proceed=true' "$tmp/out-summary-ok" || fail "新版接口额度充足时应继续"
grep -q '剩余分钟：1880' "$tmp/stdout" || fail "新版接口没有正确计算剩余分钟"
grep -q '/orgs/acme/settings/billing/usage/summary' "$tmp/url" || fail "没有请求新版组织用量汇总接口"
grep -q "Bearer $token" "$tmp/auth" || fail "没有把 token 放进请求头"
assert_secret_hidden "$tmp/out-summary-ok"

run_gate "$tmp/out-summary-low" \
  ACTIONS_BILLING_TOKEN="$token" FIXTURE_CODE=200 \
  FIXTURE_BODY='{"usageItems":[{"product":"Actions","sku":"actions_linux","grossQuantity":1850.0,"unitType":"minutes"}]}' \
  ACTIONS_BILLING_INCLUDED_MINUTES=2000 \
  ACTIONS_BILLING_THRESHOLD=200
assert_ok "$tmp/out-summary-low"
grep -qx 'proceed=false' "$tmp/out-summary-low" || fail "新版接口低于阈值时应跳过重任务"
grep -q '剩余分钟：150' "$tmp/stdout" || fail "新版接口低额度没有打印剩余分钟"
grep -q '剩余分钟低于阈值' "$tmp/stdout" || fail "新版接口低额度没有提示"
assert_secret_hidden "$tmp/out-summary-low"

# 兼容旧格式 JSON 响应
run_gate "$tmp/out2" \
  ACTIONS_BILLING_TOKEN="$token" FIXTURE_CODE=200 \
  FIXTURE_BODY='{"included_minutes":3000,"total_minutes_used":100}' \
  ACTIONS_BILLING_THRESHOLD=200
grep -qx 'proceed=true' "$tmp/out2" || fail "旧格式额度充足时应继续"
grep -q '剩余分钟：2900' "$tmp/stdout" || fail "旧格式没有打印剩余分钟"
assert_secret_hidden "$tmp/out2"

run_gate "$tmp/out3" \
  ACTIONS_BILLING_TOKEN="$token" FIXTURE_CODE=200 \
  FIXTURE_BODY='{"included_minutes":3000,"total_minutes_used":2900}' \
  ACTIONS_BILLING_THRESHOLD=200
grep -qx 'proceed=false' "$tmp/out3" || fail "旧格式低于阈值时应跳过重任务"
grep -q '剩余分钟低于阈值' "$tmp/stdout" || fail "低额度没有提示"
assert_secret_hidden "$tmp/out3"

run_gate "$tmp/out4" \
  ACTIONS_BILLING_TOKEN="$token" FIXTURE_CODE=403 \
  FIXTURE_BODY="{\"message\":\"Resource not accessible by integration ${token}\"}"
assert_ok "$tmp/out4"
grep -qx 'proceed=true' "$tmp/out4" || fail "403 时应继续"
grep -q '需要 admin:org' "$tmp/stdout" || fail "403 没有提示需要 admin:org"
assert_secret_hidden "$tmp/out4"

run_gate "$tmp/out-perm" \
  ACTIONS_BILLING_TOKEN="$token" FIXTURE_CODE=401 \
  FIXTURE_BODY="{\"message\":\"Must have admin rights to Repository. ${token}\"}"
assert_ok "$tmp/out-perm"
grep -qx 'proceed=true' "$tmp/out-perm" || fail "权限不足时应继续"
grep -q '需要 admin:org' "$tmp/stdout" || fail "权限不足没有提示需要 admin:org"
assert_secret_hidden "$tmp/out-perm"

run_gate "$tmp/out5" \
  ACTIONS_BILLING_TOKEN="$token" FIXTURE_CODE=200 FIXTURE_BODY='{"other":1}'
grep -qx 'proceed=true' "$tmp/out5" || fail "无法识别的响应时应继续"
assert_secret_hidden "$tmp/out5"

run_gate "$tmp/out6" ACTIONS_BILLING_TOKEN="$token" CURL_FAIL=1
grep -qx 'proceed=true' "$tmp/out6" || fail "连接失败时应继续"
grep -q '无法连接' "$tmp/stdout" || fail "连接失败没有提示"
assert_secret_hidden "$tmp/out6"

echo "actions-billing-gate 通过"
