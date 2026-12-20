#!/usr/bin/env bash
# 本次本地 docker build 的 repository proxy 与网络配置；不改 daemon 或全局 shell。
# 用法: build-with-network.sh [docker build 的原有参数...]
set -euo pipefail
root=$(cd "$(dirname "$0")/../.." && pwd)
if [[ ${FUSION_IMAGES_AUTO_MIRRORS:-1} == 1 ]]; then
  eval "$("$root/deploy/images/build-network.sh" env)"
fi

args=()
# 预定义代理不声明 ARG/ENV；仅传变量名，由 Docker 从本进程环境读取，避免值进入 argv。
for name in HTTP_PROXY HTTPS_PROXY NO_PROXY ALL_PROXY http_proxy https_proxy no_proxy all_proxy; do
  if [[ -n ${!name:-} ]]; then
    args+=(--build-arg "$name")
  fi
done
for pair in \
  "npm_config_registry=${FUSION_NPM_REGISTRY:-https://registry.npmjs.org}" \
  "FUSION_APT_MIRROR=${FUSION_APT_MIRROR:-}" \
  "FUSION_PIP_INDEX_URL=${FUSION_PIP_INDEX_URL:-}" \
  "FUSION_UV_INDEX_URL=${FUSION_UV_INDEX_URL:-}" \
  "FUSION_BROWSER_DOWNLOAD_BASE_URL=${FUSION_BROWSER_DOWNLOAD_BASE_URL:-}" \
  "FUSION_GOPROXY=${GOPROXY:-https://proxy.golang.org,direct}"; do
  # repository URL 通过普通 ARG 传递，必须不含凭据；私有认证应使用 BuildKit secret。
  value=${pair#*=}
  if [[ $value == *://*@* || $value == *\?* || $value == *\#* ]]; then
    echo "${pair%%=*} 不能包含凭据、query 或 fragment；请使用 BuildKit secret" >&2
    exit 2
  fi
  args+=(--build-arg "$pair")
done
exec docker build "${args[@]}" "$@"
