#!/usr/bin/env bash
# 解析本机 Chrome，并在状态目录准备 playwright-core。shoot.sh 会 source 这个文件。
# FUSION_CHROME 可指定可执行文件；未设置时按常见路径和 PATH 查找，不写死单一路径。

resolve_chrome() {
  if [ -n "${FUSION_CHROME:-}" ]; then
    if [ ! -x "$FUSION_CHROME" ]; then
      echo "FUSION_CHROME 不可执行：$FUSION_CHROME" >&2
      return 1
    fi
    printf '%s\n' "$FUSION_CHROME"
    return 0
  fi
  local candidate name
  for candidate in \
    /usr/bin/google-chrome-stable \
    /usr/bin/google-chrome \
    /usr/local/bin/google-chrome \
    /opt/google/chrome/chrome
  do
    if [ -x "$candidate" ]; then
      printf '%s\n' "$candidate"
      return 0
    fi
  done
  for name in google-chrome google-chrome-stable chromium chromium-browser; do
    candidate=$(command -v "$name" 2>/dev/null || true)
    if [ -n "$candidate" ] && [ -x "$candidate" ]; then
      printf '%s\n' "$candidate"
      return 0
    fi
  done
  echo "找不到 Chrome。请安装后重试，或设置 FUSION_CHROME。" >&2
  return 1
}

ensure_playwright() {
  local state="$1"
  if [ ! -d "$state/tools/node_modules/playwright-core" ]; then
    mkdir -p "$state/tools"
    (cd "$state/tools" && npm init -y >/dev/null && npm install --silent playwright-core >&2)
  fi
}
