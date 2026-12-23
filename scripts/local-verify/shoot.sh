#!/usr/bin/env bash
# shoot.mjs 的入口：首次运行时把 playwright-core 装进状态目录（不进仓库依赖），并确保已登录。
# 用法与 shoot.mjs 相同，例：
#   shoot.sh --name flow-config --out /tmp/shots /w/<workspaceId>/agents/flows/local-verify-brief
# 环境变量：FUSION_CHROME 指定 Chrome。未设置时由 browser.sh 查找，不写死单一路径。
set -euo pipefail

HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
REPO=$(cd "$HERE/../.." && pwd)
STATE=${FUSION_LOCAL_VERIFY_DIR:-$REPO/.fusion/local-verify}

# shellcheck disable=SC1091
source "$HERE/browser.sh"
ensure_playwright "$STATE"
FUSION_CHROME=$(resolve_chrome)
export FUSION_CHROME
"$HERE/api.sh" GET /api/v1/auth/me -o /dev/null
exec node "$HERE/shoot.mjs" "$@"
