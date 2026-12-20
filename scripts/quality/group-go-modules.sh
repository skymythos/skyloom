#!/usr/bin/env bash
# 把模块 JSON 分成重模块和轻模块。
# 重模块各自一个任务：control-plane、agent-runner、libraries。
# 其余模块合成一个任务。用法：group-go-modules.sh '<json 数组>'
# 输出两行：heavy=<json> 和 light=<json>。
set -euo pipefail

[ "$#" -eq 1 ] || { echo "用法：group-go-modules.sh <json 数组>" >&2; exit 2; }

python3 -c '
import json, sys
modules = json.loads(sys.argv[1])
if not isinstance(modules, list) or not all(isinstance(item, str) for item in modules):
    raise SystemExit("模块列表必须是字符串数组")
heavy_order = ["components/control-plane", "components/agent-runner", "libraries"]
heavy = [name for name in heavy_order if name in modules]
light = sorted(name for name in modules if name not in heavy_order)
print("heavy=" + json.dumps(heavy, separators=(",", ":")))
print("light=" + json.dumps(light, separators=(",", ":")))
' "$1"
