#!/usr/bin/env bash
# 查询组织的 Actions 剩余分钟。低于阈值时输出 proceed=false，调用方跳过重任务。
# 默认使用 GitHub 新版 /orgs/{org}/settings/billing/usage/summary 接口（旧 /settings/billing/actions 已下线返回 410），
# 同时兼容旧格式 JSON 响应。
# 没配 ACTIONS_BILLING_TOKEN、接口 403、权限不足、接口失败或响应无法识别时 proceed=true，并打印提示。
# 这些情况都成功退出，不把步骤标成失败。不打印 token。
# 阈值来自 ACTIONS_BILLING_THRESHOLD，缺省 200；月包含额度来自 ACTIONS_BILLING_INCLUDED_MINUTES，缺省 2000（Free 套餐）。
# 测试可设置 ACTIONS_BILLING_API_URL。结果写入 GITHUB_OUTPUT。
set -euo pipefail

proceed=true
threshold=${ACTIONS_BILLING_THRESHOLD:-200}
included_default=${ACTIONS_BILLING_INCLUDED_MINUTES:-2000}

emit() {
  if [ -n "${GITHUB_OUTPUT:-}" ]; then
    printf 'proceed=%s\n' "$proceed" >> "$GITHUB_OUTPUT"
  fi
}

if [ "${GITHUB_REPOSITORY_PRIVATE:-}" = "false" ]; then
  echo "公开仓库标准 Runner 不消耗组织分钟额度，跳过额度检查。"
  emit
  exit 0
fi

if [ -z "${ACTIONS_BILLING_TOKEN:-}" ]; then
  echo "未配置 ACTIONS_BILLING_TOKEN，跳过额度检查，继续运行重任务。"
  emit
  exit 0
fi

case "$threshold" in
  ''|*[!0-9]*)
    echo "ACTIONS_BILLING_THRESHOLD 不是非负整数，跳过额度检查，继续运行重任务。"
    emit
    exit 0
    ;;
esac

case "$included_default" in
  ''|*[!0-9]*)
    echo "ACTIONS_BILLING_INCLUDED_MINUTES 不是非负整数，跳过额度检查，继续运行重任务。"
    emit
    exit 0
    ;;
esac

owner=${GITHUB_REPOSITORY_OWNER:-}
if [ -z "$owner" ]; then
  echo "缺少 GITHUB_REPOSITORY_OWNER，跳过额度检查，继续运行重任务。"
  emit
  exit 0
fi

url=${ACTIONS_BILLING_API_URL:-https://api.github.com/orgs/${owner}/settings/billing/usage/summary}
body=$(mktemp)
trap 'rm -f "$body"' EXIT
if ! code=$(curl -sS -o "$body" -w '%{http_code}' \
  -H "Authorization: Bearer ${ACTIONS_BILLING_TOKEN}" \
  -H "Accept: application/vnd.github+json" \
  -H "X-GitHub-Api-Version: 2022-11-28" \
  "$url"); then
  echo "额度接口无法连接，跳过额度检查，继续运行重任务。"
  emit
  exit 0
fi

needs_admin_org() {
  [ "$1" = "403" ] && return 0
  grep -qiE 'admin:org|must have admin|resource not accessible' "$2"
}

if [ "$code" != "200" ]; then
  if needs_admin_org "$code" "$body"; then
    echo "额度接口权限不足，需要 admin:org。跳过额度检查，继续运行重任务。"
  else
    echo "额度接口返回 ${code}，跳过额度检查，继续运行重任务。"
  fi
  emit
  exit 0
fi

parsed=$(python3 -c '
import json, math, sys
try:
    data = json.load(open(sys.argv[1]))
    default_included = int(sys.argv[2])
    if isinstance(data, dict) and "usageItems" in data and isinstance(data["usageItems"], list):
        used = 0.0
        for item in data["usageItems"]:
            if not isinstance(item, dict):
                continue
            if item.get("product") == "Actions" and item.get("unitType") == "minutes":
                used += float(item.get("grossQuantity", 0.0))
        print(default_included, int(math.ceil(used)))
    elif isinstance(data, dict) and "included_minutes" in data and "total_minutes_used" in data:
        print(int(data["included_minutes"]), int(data["total_minutes_used"]))
    else:
        print("bad")
except Exception:
    print("bad")
' "$body" "$included_default")
if [ "$parsed" = "bad" ]; then
  echo "额度接口响应无法识别，跳过额度检查，继续运行重任务。"
  emit
  exit 0
fi

included=${parsed%% *}
used=${parsed##* }
remaining=$((included - used))
if [ "$remaining" -lt 0 ]; then
  remaining=0
fi
echo "Actions 剩余分钟：${remaining}，阈值：${threshold}。"
if [ "$remaining" -lt "$threshold" ]; then
  proceed=false
  echo "剩余分钟低于阈值，跳过重任务。"
fi
emit
exit 0
