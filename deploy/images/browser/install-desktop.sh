#!/usr/bin/env sh
# 有头模式与按需桌面视图依赖：Xvfb 由 Playwright 依赖提供，这里固定安装 VNC/noVNC；
# 不下载浏览器，也不启动任何桌面服务。独立成层，修改视图依赖不重跑 Playwright 系统依赖。
set -eu

sh /opt/fusion/build/with-apt-network.sh sh -ec '
  apt-get update
  apt-get install -y --no-install-recommends x11vnc novnc websockify tigervnc-standalone-server tigervnc-common x11-xserver-utils
'

# 显式断言依赖存在，避免基础镜像或 apt 仓库变化后静默缺失。
command -v Xvfb >/dev/null || { echo "browser image: Xvfb missing" >&2; exit 1; }
command -v Xtigervnc >/dev/null || { echo "browser image: Xtigervnc missing" >&2; exit 1; }
command -v vncconfig >/dev/null || { echo "browser image: vncconfig missing" >&2; exit 1; }
command -v xrandr >/dev/null || { echo "browser image: xrandr missing" >&2; exit 1; }
command -v x11vnc >/dev/null || { echo "browser image: x11vnc missing" >&2; exit 1; }
command -v websockify >/dev/null || { echo "browser image: websockify missing" >&2; exit 1; }
test -f /usr/share/novnc/vnc.html || { echo "browser image: noVNC web assets missing" >&2; exit 1; }
