#!/usr/bin/env bash
# 回归测试 build-network.sh：只有官方源变慢或不可达时才选择临时镜像源，显式配置始终优先。
set -euo pipefail
root=$(cd "$(dirname "$0")" && pwd)
fixture=$(mktemp -d)
trap 'rm -rf "$fixture"' EXIT
mkdir -p "$fixture/bin"

cat > "$fixture/bin/curl" <<'MOCK'
#!/usr/bin/env sh
# 按探测 URL 返回预置的“状态 速度”，忽略 curl 的其它参数。
if [ "${FAKE_ALL_000:-0}" = 1 ]; then
  printf '000 0\n'
  exit 0
fi
url=
for arg in "$@"; do url=$arg; done
case "$url" in
  *deb.debian.org*) printf '%s\n' "${FAKE_APT_OFFICIAL:-200 900000}" ;;
  *mirrors.aliyun.com/debian*) printf '%s\n' "${FAKE_APT_ALIYUN:-200 900000}" ;;
  *mirrors.tuna.tsinghua.edu.cn/debian*) printf '%s\n' "${FAKE_APT_TUNA:-000 0}" ;;
  *mirrors.ustc.edu.cn/debian*) printf '%s\n' "${FAKE_APT_USTC:-000 0}" ;;
  *registry.npmjs.org*) printf '%s\n' "${FAKE_NPM_OFFICIAL:-200 900000}" ;;
  *registry.npmmirror.com*) printf '%s\n' "${FAKE_NPM_MIRROR:-200 900000}" ;;
  *pypi.org*) printf '%s\n' "${FAKE_PYPI_OFFICIAL:-200 900000}" ;;
  *mirrors.aliyun.com/pypi*) printf '%s\n' "${FAKE_PYPI_ALIYUN:-200 900000}" ;;
  *pypi.tuna.tsinghua.edu.cn*) printf '%s\n' "${FAKE_PYPI_TUNA:-000 0}" ;;
  *proxy.golang.org*) printf '%s\n' "${FAKE_GO_OFFICIAL:-200 900000}" ;;
  *goproxy.cn*) printf '%s\n' "${FAKE_GO_CN:-200 900000}" ;;
  *mirrors.aliyun.com/goproxy*) printf '%s\n' "${FAKE_GO_ALIYUN:-200 900000}" ;;
  *goproxy.io*) printf '%s\n' "${FAKE_GO_IO:-000 0}" ;;
  *storage.googleapis.com/chrome-for-testing-public*) printf '%s\n' "${FAKE_BROWSER_OFFICIAL:-200 900000}" ;;
  *cdn.npmmirror.com/binaries/chrome-for-testing*) printf '%s\n' "${FAKE_BROWSER_NPMMIRROR:-206 900000}" ;;
  *) printf '000 0\n' ;;
esac
MOCK
chmod +x "$fixture/bin/curl"

script="$root/build-network.sh"
fail() {
  echo "$1" >&2
  exit 1
}

run_network() {
  env -i PATH="$fixture/bin:$PATH" "$@" "$script" env 2> "$fixture/stderr"
}

# 官方源全部可用时保持默认，不产生任何覆盖。
out=$(run_network)
[ -z "$out" ] || fail "官方源可用时仍输出覆盖：$out"
grep -q 'apt 官方源可用' "$fixture/stderr" || fail "缺少官方源可用结论"

# apt 官方源慢时只覆盖 apt，选择最快的可达候选。
out=$(run_network FAKE_APT_OFFICIAL='200 5000' FAKE_APT_ALIYUN='200 100000' FAKE_APT_TUNA='200 800000')
[[ "$out" == *"export FUSION_APT_MIRROR='mirrors.tuna.tsinghua.edu.cn'"* ]] || fail "未选择更快的 apt 镜像：$out"
[[ "$out" != *"FUSION_NPM_REGISTRY"* ]] || fail "apt 变慢不应影响 npm"

# 官方源不可达时同样切换候选。
out=$(run_network FAKE_APT_OFFICIAL='000 0')
[[ "$out" == *"export FUSION_APT_MIRROR='mirrors.aliyun.com'"* ]] || fail "官方源不可达时未切换 apt"

# npm 慢时切换 registry，值为主机根地址。
out=$(run_network FAKE_NPM_OFFICIAL='200 1000')
[[ "$out" == *"export FUSION_NPM_REGISTRY='https://registry.npmmirror.com'"* ]] || fail "未切换 npm registry：$out"

# PyPI 慢时同时覆盖 pip 与 uv 索引。
out=$(run_network FAKE_PYPI_OFFICIAL='200 1000')
[[ "$out" == *"export FUSION_PIP_INDEX_URL='https://mirrors.aliyun.com/pypi/simple'"* ]] || fail "未切换 pip 索引：$out"
[[ "$out" == *"export FUSION_UV_INDEX_URL='https://mirrors.aliyun.com/pypi/simple'"* ]] || fail "未切换 uv 索引：$out"

# Go module proxy 慢时切换，并保留 direct 回退。
out=$(run_network FAKE_GO_OFFICIAL='200 1000')
[[ "$out" == *"export GOPROXY='https://goproxy.cn,direct'"* ]] || fail "未切换 GOPROXY：$out"

# browser 官方源慢时切换 cdn.npmmirror.com 镜像。
out=$(run_network FAKE_BROWSER_OFFICIAL='200 1000')
[[ "$out" == *"export FUSION_BROWSER_DOWNLOAD_BASE_URL='https://cdn.npmmirror.com/binaries/chrome-for-testing'"* ]] || fail "未切换 browser 镜像：$out"

# 显式配置优先，不探测也不覆盖。
out=$(run_network FUSION_APT_MIRROR=custom.example \
  FUSION_NPM_REGISTRY=https://registry.example FUSION_PIP_INDEX_URL=https://pypi.example \
  FUSION_UV_INDEX_URL=https://uv.example FUSION_BROWSER_DOWNLOAD_BASE_URL=https://browser.example \
  GOPROXY=https://goproxy.example \
  FAKE_ALL_000=1)
[ -z "$out" ] || fail "显式配置被覆盖：$out"
for expected in 'apt 已显式设置' 'npm 已显式设置' 'PyPI/uv 已显式设置' 'GOPROXY 已显式设置' 'browser 已显式设置'; do
  grep -q "$expected" "$fixture/stderr" || fail "缺少显式配置结论：$expected"
done

# 显式源可能含凭据：探测日志不得在校验前泄漏值。
run_network FUSION_APT_MIRROR=custom.example \
  FUSION_NPM_REGISTRY=https://user:fixture-secret@registry.example \
  FUSION_PIP_INDEX_URL=https://pypi.example FUSION_UV_INDEX_URL=https://uv.example \
  FUSION_BROWSER_DOWNLOAD_BASE_URL=https://user:fixture-secret@browser.example \
  GOPROXY=https://user:fixture-secret@goproxy.example > /dev/null
! grep -q fixture-secret "$fixture/stderr" || fail "显式源凭据泄漏到探测日志"

# 全部不可达时保持默认并继续，构建不能被网络探测中断。
out=$(run_network FAKE_ALL_000=1)
[ -z "$out" ] || fail "全部不可达时仍输出覆盖：$out"
grep -q '均不可达' "$fixture/stderr" || fail "缺少不可达提示"

# 可关闭自动探测。
out=$(run_network FUSION_IMAGES_AUTO_MIRRORS=0 FAKE_ALL_000=1)
[ -z "$out" ] || fail "关闭自动探测后仍输出覆盖：$out"
grep -q '跳过自动探测' "$fixture/stderr" || fail "关闭自动探测时缺少提示"

# report 只写结论，不输出 export 行。
env -i PATH="$fixture/bin:$PATH" FAKE_APT_OFFICIAL='200 5000' "$script" report 2> "$fixture/stderr" > "$fixture/stdout"
[ -s "$fixture/stdout" ] && fail "report 不应输出到 stdout"
grep -q '本次使用 mirrors.aliyun.com' "$fixture/stderr" || fail "report 缺少选择结论"

# 输出可直接 eval，且值保持完整。
out=$(run_network FAKE_APT_OFFICIAL='200 5000')
evaluated=$(eval "$out"; printf '%s' "${FUSION_APT_MIRROR:-}")
[ "$evaluated" = 'mirrors.aliyun.com' ] || fail "export 行不可 eval：$out"

echo 'build-network_test: PASS'
