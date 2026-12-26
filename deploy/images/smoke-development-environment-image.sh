#!/usr/bin/env sh
# 按开发机方式启动运行时镜像并验证；由 smoke-runtime-image.sh 调用。
set -eu

if [ "$#" -ne 1 ] || [ -z "$1" ]; then
  echo "usage: $0 <runtime-image>" >&2
  exit 2
fi

image=$1
script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
container_name="fusion-development-image-smoke-$$"

verify_image_contents() {
  role=$(docker image inspect "$image" --format '{{index .Config.Labels "io.fusion.image-role"}}')
  if [ "$role" != runtime ]; then
    echo "Development Environment image role 不正确：$role" >&2
    exit 1
  fi
  docker run --rm --network none --entrypoint node "$image" -e '
    const fs = require("node:fs");
    const root = "/opt/fusion/code-server/extensions/skymythos.fusion-workspace-0.1.0/";
    const manifest = JSON.parse(fs.readFileSync(root + "package.json", "utf8"));
    if (manifest.publisher !== "skymythos" || manifest.name !== "fusion-workspace") {
      throw new Error("Development Environment image is missing the Fusion workspace extension");
    }
    fs.accessSync(root + manifest.main, fs.constants.R_OK);
    fs.accessSync(root + "control-client.js", fs.constants.R_OK);
  '
  docker run --rm --network none --entrypoint sh "$image" -ceu '
    for prohibited_path in \
      /app/repository-seed \
      /app/web \
      /app/fusion-control-plane \
      /app/fusion-agent-bot \
      /app/fusion-agent-bot-smoke \
      /app/fusion-migrate-memory-files \
      /app/fusion-sandbox-gateway
    do
      if [ -e "$prohibited_path" ] || [ -L "$prohibited_path" ]; then
        echo "Development Environment image contains prohibited path: $prohibited_path" >&2
        exit 1
      fi
    done

    for required_executable in \
      /app/fusion-harness \
      /app/fusion-agent-bridge \
      /app/fusion-ide-host \
      /app/fusion-acp-stdio-shim \
      /app/fusion-capability-materializer \
      /app/fusion-mcp-proxy \
      /usr/local/bin/skymythos \
      /usr/bin/zsh
    do
      if [ ! -x "$required_executable" ]; then
        echo "Development Environment image is missing required executable: $required_executable" >&2
        exit 1
      fi
    done

    if [ ! -f /etc/fusion/toolchains.json ]; then
      echo "Development Environment image is missing /etc/fusion/toolchains.json" >&2
      exit 1
    fi
  '
}

cleanup() {
  docker rm -f "$container_name" >/dev/null 2>&1 || true
}
trap cleanup EXIT HUP INT TERM

verify_image_contents
sh "$script_dir/smoke-browser-base-image.sh" "$image"
# 默认预装浏览器必须先通过真实启动与页面渲染，失败时不启动 development 容器。
sh "$script_dir/smoke-browser-image.sh" "$image"

smoke_daemon_token="image-smoke-sandbox-daemon-token-32bytes"

docker run -d --name "$container_name" --network none --cpus 1 --memory 1536m --pids-limit 128 --read-only \
  --cap-drop ALL --security-opt no-new-privileges --tmpfs /tmp:rw,exec,mode=1777 \
  --tmpfs /workspace:rw,uid=10001,gid=10001,mode=0755 \
  --tmpfs /var/lib/fusion:rw,uid=10001,gid=10001,mode=0700 \
  --tmpfs /home/fusion:rw,exec,uid=10001,gid=10001,mode=0700 \
  --tmpfs /var/run/fusion-agent:rw,uid=10001,gid=10001,mode=0700 \
  --tmpfs /var/run/fusion-owner:rw,uid=10001,gid=10001,mode=0700 \
  -e FUSION_DEVELOPMENT_USER_ID=image-smoke-user \
  -e FUSION_DEVELOPMENT_ENVIRONMENT_ID=image-smoke-environment \
  -e FUSION_RUNTIME_GENERATION=1 \
  -e FUSION_PROJECT_MEMORY_URL=http://127.0.0.1:8085 \
  -e FUSION_PROJECT_MEMORY_TOKEN=image-smoke-project-memory-token-only \
  -e FUSION_SANDBOX_DAEMON_TOKEN="$smoke_daemon_token" \
  "$image" >/dev/null

if ! docker exec -e SMOKE_DAEMON_TOKEN="$smoke_daemon_token" -i "$container_name" python3 - <<'PY'
import base64
import hashlib
import json
import os
import socket
import sys
import time
import urllib.request

# Both full builds and local overlays must ship the bundled Codex catalog.
with open("/etc/fusion/codex-models.json", encoding="utf-8") as catalog_file:
    catalog = json.load(catalog_file)
if not isinstance(catalog, dict) or not isinstance(catalog.get("models"), list) or not catalog["models"]:
    raise SystemExit("bundled Codex model catalog is missing or empty")

deadline = time.monotonic() + 30
last_error = "services did not become ready"
daemon_token = os.environ["SMOKE_DAEMON_TOKEN"]

def request(port, payload):
    with socket.create_connection(("127.0.0.1", port), timeout=2) as connection:
        connection.sendall(payload)
        response = b""
        while b"\r\n\r\n" not in response and len(response) < 16384:
            chunk = connection.recv(4096)
            if not chunk:
                break
            response += chunk
        return response

def verify_proc1_environ_scrubbed():
    with open("/proc/1/environ", "rb") as env_file:
        proc_env = env_file.read()
    for secret_name in (b"FUSION_SANDBOX_DAEMON_TOKEN", b"SMOKE_DAEMON_TOKEN"):
        if secret_name in proc_env or daemon_token.encode() in proc_env:
            raise RuntimeError("daemon secret remained in /proc/1/environ")

def verify_browser_stays_disabled():
    browser_root = os.environ["FUSION_RUNTIME_FEATURE_ROOT"]
    browser_status = urllib.request.Request(
        "http://127.0.0.1:8081/internal/v1/runtime-features/browser",
        headers={
            "Authorization": "Bearer " + daemon_token,
            "X-Forwarded-User": "image-smoke-user",
            "X-Fusion-Runtime-Generation": "1",
        },
    )
    with urllib.request.urlopen(browser_status, timeout=2) as response:
        feature = json.load(response)
    if feature.get("installed") is not True or feature.get("state") != "stopped" or feature.get("downloadCachePresent") is not False:
        raise RuntimeError("bundled browser must report installed, stopped and no HOME download cache: " + str(feature))
    for filename in ("cache", "download.zip.part", "connection.json"):
        if os.path.exists(os.path.join(browser_root, filename)):
            raise RuntimeError("browser started or downloaded during default development startup")
    for pid in os.listdir("/proc"):
        if not pid.isdigit():
            continue
        try:
            with open("/proc/" + pid + "/comm", encoding="utf-8") as process_file:
                process_name = process_file.read().strip().lower()
        except (FileNotFoundError, PermissionError):
            continue
        if process_name.startswith(("chrome", "chromium", "xvfb")):
            raise RuntimeError("browser process started during default development startup: " + process_name)

while time.monotonic() < deadline:
    try:
        health = request(8081, b"GET /healthz HTTP/1.1\r\nHost: 127.0.0.1\r\nConnection: close\r\n\r\n")
        if not health.startswith(b"HTTP/1.1 200"):
            raise RuntimeError("workspace API health endpoint did not return HTTP 200")
        unauth_capability = request(8081, b"OPTIONS /internal/v1/session-workspaces/clone HTTP/1.1\r\nHost: 127.0.0.1\r\nX-Forwarded-User: image-smoke-user\r\nX-Fusion-Runtime-Generation: 1\r\nConnection: close\r\n\r\n")
        if not unauth_capability.startswith(b"HTTP/1.1 401"):
            raise RuntimeError("workspace API did not reject unauthenticated request with HTTP 401")
        capability = request(8081, ("OPTIONS /internal/v1/session-workspaces/clone HTTP/1.1\r\nHost: 127.0.0.1\r\nAuthorization: Bearer " + daemon_token + "\r\nX-Forwarded-User: image-smoke-user\r\nX-Fusion-Runtime-Generation: 1\r\nConnection: close\r\n\r\n").encode())
        if not capability.startswith(b"HTTP/1.1 204") or b"session-clone-egress-v1" not in capability:
            raise RuntimeError("workspace API does not support scoped clone egress")
        key = base64.b64encode(os.urandom(16))
        websocket = request(17681, b"GET /healthz HTTP/1.1\r\nHost: 127.0.0.1\r\nAuthorization: Bearer " + daemon_token.encode() + b"\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: " + key + b"\r\nSec-WebSocket-Protocol: fusion.terminal.v1\r\n\r\n")
        headers = {line.split(b":", 1)[0].lower(): line.split(b":", 1)[1].strip() for line in websocket.split(b"\r\n\r\n", 1)[0].split(b"\r\n")[1:] if b":" in line}
        expected_accept = base64.b64encode(hashlib.sha1(key + b"258EAFA5-E914-47DA-95CA-C5AB0DC85B11").digest())
        if not websocket.startswith(b"HTTP/1.1 101 ") or headers.get(b"sec-websocket-protocol") != b"fusion.terminal.v1" or headers.get(b"sec-websocket-accept") != expected_accept:
            raise RuntimeError("terminal health endpoint did not negotiate WebSocket fusion.terminal.v1")
        with socket.socket() as connection:
            connection.settimeout(2)
            if connection.connect_ex(("127.0.0.1", 2222)) == 0:
                raise RuntimeError("SSH endpoint is still listening on port 2222")
        verify_proc1_environ_scrubbed()
        verify_browser_stays_disabled()
        sys.exit(0)
    except Exception as error:
        last_error = str(error)
        time.sleep(0.5)

raise SystemExit(last_error)
PY
then
  echo "Development Environment image smoke failed for $image" >&2
  # Startup logs are retained solely as failure evidence.
  docker logs "$container_name" >&2 || true
  exit 1
fi

# 穿过真实配置 HTTP 入口；隔离探测不发送 Prompt，离线地址也不允许模型调用。
docker exec -e SMOKE_DAEMON_TOKEN="$smoke_daemon_token" -i "$container_name" python3 - <<'PY'
import json
import os
import urllib.request
import uuid

probe = {
    "workspaceId": "image-smoke-workspace",
    "conversationId": "configuration-" + str(uuid.uuid4()),
    "requestId": str(uuid.uuid4()),
    "runtimeId": "pi",
    "runtimeGeneration": 1,
    "model": {
        "protocol": "openai-chat-completions",
        "baseUrl": "http://127.0.0.1:1",
        "apiKey": "image-smoke-placeholder",
        "modelId": "runtime-smoke",
        "contextWindowTokens": 8192,
        "maxOutputTokens": 1024,
    },
}
request = urllib.request.Request(
    "http://127.0.0.1:8081/internal/v1/agent-sessions/configuration",
    data=json.dumps(probe).encode(),
    headers={
        "Content-Type": "application/json",
        "Authorization": "Bearer " + os.environ["SMOKE_DAEMON_TOKEN"],
        "X-Forwarded-User": "image-smoke-user",
        "X-Fusion-Runtime-Generation": "1",
    },
)
with urllib.request.urlopen(request, timeout=35) as response:
    configuration = json.load(response)
    assert response.status == 200, response.status
    assert configuration["currentWorkMode"] == "default", configuration
    assert any(mode["id"] == "default" for mode in configuration["workModes"]), configuration
print("Development Environment native configuration HTTP smoke passed")
PY

# HOME 在本门禁中使用 tmpfs；内存预算包含首次离线复制的预装工具链。
# 用实际 rustup 写操作和 rustc 编译覆盖版本检查无法发现的只读路径回归。
# 开发机启动程序把下面两个变量传给终端和 Agent；docker exec 不继承，所以在这里显式传入。
development_exec_env="-e RUSTUP_HOME=/home/fusion/.rustup -e GOTOOLCHAIN=auto"
# shellcheck disable=SC2086
docker exec $development_exec_env "$container_name" sh -ceu '
  # 启动程序为新 HOME 写入 .zshrc，终端不显示 zsh 新用户向导。
  test -f /home/fusion/.zshrc
  test "$RUSTUP_HOME" = /home/fusion/.rustup
  test -w "$RUSTUP_HOME"
  cd /tmp
  rustc --version
  cargo --version
  bundled=$(rustup show active-toolchain | cut -d " " -f 1)
  rustup toolchain link fusion-smoke "$RUSTUP_HOME/toolchains/$bundled"
  rustup run fusion-smoke rustc --version
  rustup toolchain uninstall fusion-smoke
  printf "fn main() { println!(\"fusion-rustup-smoke\"); }\n" > rustup-smoke.rs
  rustc rustup-smoke.rs -o rustup-smoke
  test "$(./rustup-smoke)" = fusion-rustup-smoke
'

# shellcheck disable=SC2086
docker exec -i $development_exec_env "$container_name" python3 - < "$script_dir/smoke-development-tools.py"

echo "Development Environment image smoke passed: $image"
