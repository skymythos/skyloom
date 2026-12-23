#!/usr/bin/env bash
# 代理值不能进入 argv，且原始 docker build 参数必须保持边界。
set -euo pipefail
root=$(cd "$(dirname "$0")" && pwd)
fixture=$(mktemp -d)
trap 'rm -rf "$fixture"' EXIT
mkdir -p "$fixture/bin"
cat > "$fixture/bin/docker" <<'MOCK'
#!/bin/sh
printf '%s\n' "$@"
[ "${HTTP_PROXY:-}" = 'http://user:fixture-secret@proxy.example:8080' ]
MOCK
chmod +x "$fixture/bin/docker"
run_build() {
  env -i PATH="$fixture/bin:$PATH" FUSION_IMAGES_AUTO_MIRRORS=0 \
    HTTP_PROXY='http://user:fixture-secret@proxy.example:8080' \
    ALL_PROXY=socks5://proxy.example:1080 "$@" "$root/build-with-network.sh" \
    --platform linux/amd64 --label 'description=browser preview' 'context with spaces'
}
out=$(run_build FUSION_NPM_REGISTRY=https://registry.npmmirror.com FUSION_BROWSER_DOWNLOAD_BASE_URL=https://mirror.example/chrome)
[[ $out != *fixture-secret* ]] || { echo '代理凭据泄漏到 argv' >&2; exit 1; }
for arg in HTTP_PROXY ALL_PROXY npm_config_registry=https://registry.npmmirror.com \
  FUSION_BROWSER_DOWNLOAD_BASE_URL=https://mirror.example/chrome \
  'description=browser preview' 'context with spaces'; do
  printf '%s\n' "$out" | grep -Fxq -- "$arg"
done
for name in FUSION_NPM_REGISTRY FUSION_BROWSER_DOWNLOAD_BASE_URL; do
  for registry in 'https://user:fixture-secret@registry.example' 'https://registry.example/?token=fixture-secret'; do
    if run_build "$name=$registry" > "$fixture/out" 2> "$fixture/err"; then
      echo '凭据 registry 应失败' >&2; exit 1
    fi
    ! grep -q fixture-secret "$fixture/err"
  done
done
echo 'build-with-network_test: PASS'
