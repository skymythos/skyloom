#!/usr/bin/env bash
# 对内核包运行变异测试（gremlins），有效率低于下限时失败。由夜间 CI 运行，不阻塞 PR。
# 用法：mutation.sh <输出目录> [包目录...]。不指定包时检查全部内核包。
set -euo pipefail

cd "$(git rev-parse --show-toplevel)"
root=$PWD
out="$1"
shift
mkdir -p "$out"

# 内核包。gremlins 按目录名查找包，包名必须与目录名相同。
# components/control-plane/internal/agents 的包名是 agentsservice，gremlins 会测试错误的包，所以不在列表中。
packages=("$@")
if [ "${#packages[@]}" -eq 0 ]; then
  packages=(
    components/agent-runner/internal/execution/state
    components/agent-runner/internal/agentsession
  )
fi
threshold=80
workers=$(($(getconf _NPROCESSORS_ONLN) / 2))
[ "$workers" -ge 2 ] || workers=2

failed=0
for package in "${packages[@]}"; do
  # 在工作区里不带 GOWORK=off 时，go list -m 会列出全部模块，路径里的换行会拆开 sed。
  abs=$(cd "$package" && GOWORK=off go list -m -f '{{.Dir}}')
  module=${abs#"$root"/}
  # gremlins 把模块复制到临时目录，go.mod 中相对的 replace 路径会失效，所以生成一个使用绝对路径的 go.mod。
  modfile=$(mktemp -d)/go.mod
  python3 -c '
import pathlib, re, sys
source, dest, module_dir = sys.argv[1:]
text = pathlib.Path(source).read_text()
text = re.sub(r"=> (\.\.?/[^ ]+)", lambda m: "=> " + module_dir + "/" + m.group(1), text)
pathlib.Path(dest).write_text(text)
' "$module/go.mod" "$modfile" "$root/$module"
  cp "$module/go.sum" "$(dirname "$modfile")/go.sum"
  report="$out/$(echo "$package" | tr '/' '_').json"
  # --exclude-files /：不进入子目录，子包单独检查。
  (cd "$module" && GOWORK=off GOFLAGS="-modfile=$modfile" gremlins unleash \
    --workers "$workers" --timeout-coefficient 10 --exclude-files / \
    --threshold-efficacy "$threshold" -o "$report" "./${package#"$module"/}") || failed=1
done
exit "$failed"
