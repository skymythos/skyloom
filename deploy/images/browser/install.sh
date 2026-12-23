#!/usr/bin/env sh
# 固定安装 Playwright 和系统依赖；runtime 构建期按 manifest 校验后预装 Chromium，默认不启动。
# 桌面视图依赖单独放在 install-desktop.sh，改变视图包时不需要重跑本层。
set -eu

# 新版 npm 不允许把同一 /dev/null 同时作为 user 与 global config 加载。
# 独立空 global config 保持安装隔离，命令成功或失败都删除，不留下临时构建配置。
npm_global_config=$(mktemp "${TMPDIR:-/tmp}/fusion-npm-global.XXXXXX")
trap 'rm -f "$npm_global_config"' EXIT
browser_root=/opt/fusion/browser
npm ci --prefix "$browser_root" --ignore-scripts --no-audit --no-fund --userconfig=/dev/null --globalconfig="$npm_global_config" \
  --fetch-retries=5 --fetch-retry-mintimeout=1000 --fetch-retry-maxtimeout=20000
sh /opt/fusion/build/with-apt-network.sh sh -ec '
  "$1/node_modules/.bin/playwright" install-deps chromium
  apt-get update
  apt-get install -y --no-install-recommends fonts-noto-cjk
' sh "$browser_root"
ln -sf "$browser_root/cli.mjs" /usr/local/bin/playwright
chmod -R a+rX "$browser_root"
node "$browser_root/node_modules/playwright/cli.js" --version
