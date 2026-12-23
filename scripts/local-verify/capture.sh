#!/usr/bin/env bash
# 抓取种子 Flow 配置页与种子 Run 详情页（1024/1440/1920），用于改动前后对比。
# 用法：capture.sh <输出目录> [文件名前缀]
# 输出：<前缀>flow-config-<宽>.png、<前缀>run-detail-<宽>.png、<前缀>run-detail-expanded-<宽>.png（展开“运行过程”）及同名 .json。
# 需要先运行 stack.sh up 与 seed.py。
set -euo pipefail

HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
REPO=$(cd "$HERE/../.." && pwd)
STATE=${FUSION_LOCAL_VERIFY_DIR:-$REPO/.fusion/local-verify}
out=${1:?用法：capture.sh <输出目录> [文件名前缀]}
prefix=${2:-}
seed() { python3 -c "import json,sys; print(json.load(open('$STATE/seed.json'))['$1'])"; }
workspace=$(seed workspaceId); flow=$(seed flowId); run=$(seed runId)

"$HERE/shoot.sh" --name "${prefix}flow-config" --out "$out" "/w/$workspace/agents/flows/$flow"
"$HERE/shoot.sh" --name "${prefix}run-detail" --out "$out" "/w/$workspace/agents/runs/$run"
"$HERE/shoot.sh" --name "${prefix}run-detail-expanded" --out "$out" --click "text=运行过程" "/w/$workspace/agents/runs/$run"
