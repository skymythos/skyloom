#!/usr/bin/env sh
# 探测构建期外部资源：官方源足够快时保持默认；明显变慢或不可达时，只为本次本地构建
# 选择更快的临时镜像源。不修改任何全局配置，也不写入镜像。
#
# 用法：
#   build-network.sh env      输出可 eval 的 export 行；探测结论写 stderr
#   build-network.sh report   只输出探测结论（stderr），不输出 export 行
#
# 可选配置：
#   FUSION_IMAGES_AUTO_MIRRORS=0        关闭自动探测
#   FUSION_BUILD_NETWORK_MIN_BYTES      官方源可接受的最低速度（字节/秒），默认 200000
#   FUSION_BUILD_NETWORK_PROBE_SECONDS  单次探测超时（秒），默认 8
#   FUSION_APT_MIRROR / FUSION_NPM_REGISTRY / FUSION_PIP_INDEX_URL /
#   FUSION_UV_INDEX_URL / FUSION_BROWSER_DOWNLOAD_BASE_URL / GOPROXY
#   已显式设置时保持用户值，不探测也不覆盖
set -eu

mode=${1:-env}
case "$mode" in
  env | report) ;;
  *)
    echo "用法：$0 [env|report]" >&2
    exit 2
    ;;
esac

probe_seconds=${FUSION_BUILD_NETWORK_PROBE_SECONDS:-8}
min_bytes=${FUSION_BUILD_NETWORK_MIN_BYTES:-200000}

note() {
  printf 'build-network: %s\n' "$*" >&2
}

rate() {
  awk -v bytes="${1:-0}" 'BEGIN { printf "%.0f KB/s", bytes / 1024 }'
}

measure() {
  # 输出“HTTP 状态 速度(字节/秒)”；缺少 curl、超时、DNS 或 TLS 失败均按不可达处理。
  if ! command -v curl >/dev/null 2>&1; then
    printf '%s\n' '000 0'
    return 0
  fi
  if [ "${2:-}" = range ]; then
    result=$(curl -sSL -r 0-262143 -o /dev/null --max-time "$probe_seconds" \
      -w '%{http_code} %{speed_download}' "$1" 2>/dev/null) || result='000 0'
  else
    result=$(curl -sSL -o /dev/null --max-time "$probe_seconds" \
      -w '%{http_code} %{speed_download}' "$1" 2>/dev/null) || result='000 0'
  fi
  printf '%s\n' "${result:-000 0}"
}

usable() {
  awk -v code="$1" -v speed="$2" -v min="$min_bytes" \
    'BEGIN { exit !((code == 200 || code == 206) && speed + 0 >= min) }'
}

reachable() {
  awk -v code="$1" -v speed="$2" \
    'BEGIN { exit !((code == 200 || code == 206) && speed + 0 > 0) }'
}

# choose <名称> <官方探测地址> <值|探测地址>...
# 官方源达到阈值时不输出；否则选最快可达候选，输出候选的“值”。
choose() {
  choose_with_mode '' "$@"
}

choose_range() {
  choose_with_mode range "$@"
}

choose_with_mode() {
  probe_mode=$1
  label=$2
  official_url=$3
  shift 3
  official=$(measure "$official_url" "$probe_mode")
  official_code=${official%% *}
  official_speed=${official##* }
  if usable "$official_code" "$official_speed"; then
    note "$label 官方源可用（$(rate "$official_speed")），保持默认"
    return 0
  fi
  best_value=
  best_speed=0
  for candidate in "$@"; do
    value=${candidate%%|*}
    probe_url=${candidate#*|}
    measured=$(measure "$probe_url" "$probe_mode")
    code=${measured%% *}
    speed=${measured##* }
    if reachable "$code" "$speed" \
      && awk -v speed="$speed" -v best="$best_speed" 'BEGIN { exit !(speed + 0 > best + 0) }'; then
      best_value=$value
      best_speed=$speed
    fi
  done
  if [ -n "$best_value" ]; then
    note "$label 官方源不可用（$(rate "$official_speed")），本次使用 ${best_value}（$(rate "$best_speed")）"
    printf '%s\n' "$best_value"
  else
    note "$label 官方源与候选镜像均不可达，保持默认并继续"
  fi
}

emit() {
  [ -n "$2" ] || return 0
  [ "$mode" = env ] || return 0
  printf "export %s='%s'\n" "$1" "$2"
}

if [ "${FUSION_IMAGES_AUTO_MIRRORS:-1}" = 0 ]; then
  note '已设置 FUSION_IMAGES_AUTO_MIRRORS=0，跳过自动探测'
  exit 0
fi

if [ -z "${FUSION_APT_MIRROR:-}" ]; then
  apt_value=$(choose 'apt' 'https://deb.debian.org/debian/dists/bookworm/InRelease' \
    'mirrors.aliyun.com|https://mirrors.aliyun.com/debian/dists/bookworm/InRelease' \
    'mirrors.tuna.tsinghua.edu.cn|https://mirrors.tuna.tsinghua.edu.cn/debian/dists/bookworm/InRelease' \
    'mirrors.ustc.edu.cn|https://mirrors.ustc.edu.cn/debian/dists/bookworm/InRelease')
  emit FUSION_APT_MIRROR "$apt_value"
else
  note "apt 已显式设置，保持用户值"
fi

if [ -z "${FUSION_NPM_REGISTRY:-}" ]; then
  npm_value=$(choose 'npm' 'https://registry.npmjs.org/react/-/react-18.3.1.tgz' \
    'https://registry.npmmirror.com|https://registry.npmmirror.com/react/-/react-18.3.1.tgz')
  emit FUSION_NPM_REGISTRY "$npm_value"
else
  note "npm 已显式设置，保持用户值"
fi

if [ -z "${FUSION_PIP_INDEX_URL:-}" ] || [ -z "${FUSION_UV_INDEX_URL:-}" ]; then
  pypi_value=$(choose 'PyPI' 'https://pypi.org/simple/pip/' \
    'https://mirrors.aliyun.com/pypi/simple|https://mirrors.aliyun.com/pypi/simple/pip/' \
    'https://pypi.tuna.tsinghua.edu.cn/simple|https://pypi.tuna.tsinghua.edu.cn/simple/pip/')
  [ -n "${FUSION_PIP_INDEX_URL:-}" ] || emit FUSION_PIP_INDEX_URL "$pypi_value"
  [ -n "${FUSION_UV_INDEX_URL:-}" ] || emit FUSION_UV_INDEX_URL "$pypi_value"
else
  note 'PyPI/uv 已显式设置，保持用户值'
fi

if [ -z "${GOPROXY:-}" ]; then
  go_value=$(choose 'Go module proxy' 'https://proxy.golang.org/github.com/google/uuid/@v/v1.6.0.zip' \
    'https://goproxy.cn,direct|https://goproxy.cn/github.com/google/uuid/@v/v1.6.0.zip' \
    'https://mirrors.aliyun.com/goproxy/,direct|https://mirrors.aliyun.com/goproxy/github.com/google/uuid/@v/v1.6.0.zip' \
    'https://goproxy.io,direct|https://goproxy.io/github.com/google/uuid/@v/v1.6.0.zip')
  emit GOPROXY "$go_value"
else
  note "GOPROXY 已显式设置，保持用户值"
fi

script_root=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)
browser_manifest="$script_root/components/agent-runner/internal/runtimefeature/browser-manifest.json"
browser_official_url='https://storage.googleapis.com/chrome-for-testing-public/153.0.8010.12/linux64/chrome-linux64.zip'
if [ -r "$browser_manifest" ]; then
  parsed_url=$(awk '/"amd64"/{in_amd64=1} in_amd64 && /"url":/{match($0, /https:\/\/[^"]+/); if (RSTART>0) {print substr($0, RSTART, RLENGTH); exit}}' "$browser_manifest" || true)
  [ -n "$parsed_url" ] && browser_official_url=$parsed_url
fi
browser_rel_path=${browser_official_url#https://storage.googleapis.com/chrome-for-testing-public/}
if [ -z "${FUSION_BROWSER_DOWNLOAD_BASE_URL:-}" ]; then
  browser_value=$(choose_range 'browser' "$browser_official_url" \
    "https://cdn.npmmirror.com/binaries/chrome-for-testing|https://cdn.npmmirror.com/binaries/chrome-for-testing/${browser_rel_path}")
  emit FUSION_BROWSER_DOWNLOAD_BASE_URL "$browser_value"
else
  note 'browser 已显式设置，保持用户值'
fi
