#!/usr/bin/env sh
# 校验运行时镜像：桌面视图依赖固定存在，普通任务默认不启动 Xvfb/x11vnc/websockify。
# 另在非 root、只读根、无网络下真实启动 Xvfb + desktop serve，验证 noVNC 可访问与停止回收；
# 中文渲染与有头 Chrome 画面由 container 级 PoC 证据覆盖。
set -eu

if [ "$#" -ne 1 ] || [ -z "$1" ]; then
  echo "usage: $0 <runtime-image>" >&2
  exit 2
fi
image=$1

# 非 root、只读根目录、断网运行，确认依赖存在且默认没有桌面进程或 X display。
docker run --rm --network none --user 10001:10001 --read-only \
  --tmpfs /tmp:rw,mode=1777 --entrypoint sh "$image" -ceu '
    for tool in Xvfb Xtigervnc vncconfig xrandr x11vnc websockify; do
      command -v "$tool" >/dev/null || { echo "运行时镜像缺少命令：$tool" >&2; exit 1; }
    done
    test -f /usr/share/novnc/vnc.html || { echo "运行时镜像缺少 noVNC 静态资源" >&2; exit 1; }
    for process in /proc/[0-9]*; do
      [ "$process" = "/proc/$$" ] && continue
      command=$(tr "\000" " " < "$process/cmdline" 2>/dev/null || true)
      case "$command" in
        *Xvfb*|*Xtigervnc*|*x11vnc*|*websockify*) echo "普通任务默认启动了桌面服务：$command" >&2; exit 1 ;;
      esac
    done
    test ! -e /tmp/.X11-unix/X99 || { echo "普通任务默认创建了 X display" >&2; exit 1; }
  '

# 帮助不探测 display；缺少 display 时快速失败并引导先开启有头模式，不能拉起任何子进程。
docker run --rm --network none --user 10001:10001 --read-only \
  --tmpfs /tmp:rw,mode=1777 --entrypoint /app/fusion-harness "$image" desktop serve --help >/dev/null
if output=$(docker run --rm --network none --user 10001:10001 --read-only \
  --tmpfs /tmp:rw,mode=1777 --entrypoint /app/fusion-harness "$image" desktop serve --display :99 2>&1); then
  echo "缺少 X display 时 desktop serve 不应成功运行" >&2
  exit 1
fi
printf '%s' "$output" | grep -Fq "有头模式" || {
  echo "缺少 display 的错误没有引导有头模式：$output" >&2
  exit 1
}
printf '%s' "$output" | grep -Fq "FUSION_DESKTOP_READY" && {
  echo "未就绪时不应输出就绪标记：$output" >&2
  exit 1
}

# 正例：默认镜像必须能真实拉起视图栈（非 root、只读根、无网络），不能只“装好了”。
docker run --rm --network none --user 10001:10001 --read-only \
  --tmpfs /tmp:rw,exec,mode=1777 --tmpfs /home/fusion:rw,uid=10001,gid=10001,mode=0700 \
  -i --entrypoint sh "$image" -s <<'INNER'
set -eu
Xvfb :99 -screen 0 1024x768x24 -nolisten tcp >/tmp/xvfb.log 2>&1 &
xvfb=$!
serve=""
cleanup() {
  kill -TERM "$serve" "$xvfb" 2>/dev/null || true
  wait "$serve" 2>/dev/null || true
  wait "$xvfb" 2>/dev/null || true
}
trap cleanup EXIT
for _ in $(seq 1 50); do
  test -S /tmp/.X11-unix/X99 && break
  sleep 0.1
done
test -S /tmp/.X11-unix/X99 || { cat /tmp/xvfb.log; exit 1; }
/app/fusion-harness desktop serve >/tmp/desktop.log 2>&1 &
serve=$!
for _ in $(seq 1 100); do
  grep -q FUSION_DESKTOP_READY /tmp/desktop.log 2>/dev/null && break
  sleep 0.1
done
grep -q FUSION_DESKTOP_READY /tmp/desktop.log || { cat /tmp/desktop.log; exit 1; }
curl -fsS -o /dev/null http://127.0.0.1:6080/vnc.html || { cat /tmp/desktop.log; exit 1; }
kill -TERM "$serve"
wait "$serve" 2>/dev/null || true
serve=""
trap - EXIT
kill -TERM "$xvfb" 2>/dev/null || true
wait "$xvfb" 2>/dev/null || true
if ps -eo args --no-headers 2>/dev/null | grep -E 'x11vnc|websockify' | grep -v grep; then
  echo "desktop view: 停止后仍有视图进程" >&2
  exit 1
fi
echo "desktop view: positive loopback view and cleanup passed"
INNER

echo "desktop view: Xvfb/x11vnc/noVNC dependencies present; disabled by default; positive view passed"
