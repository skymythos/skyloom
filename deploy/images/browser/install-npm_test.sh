#!/usr/bin/env bash
# 真实 npm 安装必须越过配置加载；后续 apt 故障仍须删除临时 global config。
set -euo pipefail
root=$(cd "$(dirname "$0")" && pwd)
image=${1:-fusion-toolchain:tc-5dea193443edd3333a9a}
docker run --rm --platform linux/amd64 --user root -i \
  -v "$root:/inputs:ro" \
  -e npm_config_registry="${FUSION_NPM_REGISTRY:-https://registry.npmjs.org}" \
  --entrypoint sh "$image" -s <<'CHECK'
set -eu
mkdir -p /opt/fusion/browser /opt/fusion/build /tmp/npm-config-fixture
cp /inputs/package.json /inputs/package-lock.json /opt/fusion/browser/
# 让真正的安装脚本在 npm 成功后停止，避免回归检查联网安装整套系统依赖。
printf '%s\n' '#!/bin/sh' 'exit 42' > /opt/fusion/build/with-apt-network.sh
if TMPDIR=/tmp/npm-config-fixture sh /inputs/install.sh; then
  echo '预置 apt 故障未生效' >&2; exit 1
else
  result=$?
fi
test "$result" = 42 || { echo "unexpected install status: $result" >&2; exit 1; }
test -x /opt/fusion/browser/node_modules/.bin/playwright || { echo "playwright npm bin missing" >&2; exit 1; }
for file in /tmp/npm-config-fixture/fusion-npm-global.*; do
  test ! -e "$file" || { echo '临时 npm global config 未清理' >&2; exit 1; }
done
echo 'browser install npm: real install and temporary config cleanup PASS'
CHECK
