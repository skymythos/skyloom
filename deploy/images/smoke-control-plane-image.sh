#!/usr/bin/env sh
# 验证控制面镜像的内容边界：必须有控制面程序与 tini，不能包含已退场 Mem0 组件或任务运行工具链。
set -eu

if [ "$#" -ne 1 ] || [ -z "$1" ]; then
  echo "usage: $0 <control-plane-image>" >&2
  exit 2
fi
image=$1

label() {
  docker image inspect "$image" --format "{{index .Config.Labels \"$1\"}}"
}

if [ "$(label io.fusion.runtime-content-version)" != 3 ] || [ "$(label io.fusion.image-role)" != control-plane ]; then
  echo "$image 的 runtime-content-version 或 image-role 标签不正确" >&2
  exit 1
fi

if [ "$(label io.fusion.memory.schema)" != fusion_agent_memory ]; then
  echo "控制面镜像缺少原生记忆 Schema 标签" >&2
  exit 1
fi
entrypoint=$(docker image inspect "$image" --format '{{json .Config.Entrypoint}}')
test "$entrypoint" = '["/usr/bin/tini","--","/app/fusion-control-plane"]'

docker run --rm --network none --entrypoint sh "$image" -ceu '
  for required in \
    /app/fusion-control-plane \
    /usr/bin/tini \
    /app/fusion-agent-bot \
    /app/fusion-agent-bot-smoke \
    /app/fusion-sandbox-gateway \
    /app/fusion-capability-materializer \
    /app/fusion-mcp-proxy \
    /usr/local/bin/skymythos \
    /usr/lib/git-core/git-remote-https
  do
    if [ ! -x "$required" ]; then
      echo "控制面镜像缺少可执行文件：$required" >&2
      exit 1
    fi
  done
  test -f /app/web/dist/index.html || { echo "控制面镜像缺少 /app/web/dist/index.html" >&2; exit 1; }
  for prohibited in \
    /opt/fusion-mem0 /opt/fusion-control-plane/supervisor.py \
    /app/fusion-harness /app/fusion-agent-bridge /app/fusion-ide-host /app/fusion-acp-stdio-shim \
    /opt/java /usr/local/go /usr/local/cargo /usr/lib/code-server /opt/fusion
  do
    if [ -e "$prohibited" ] || [ -L "$prohibited" ]; then
      echo "控制面镜像包含不应存在的路径：$prohibited" >&2
      exit 1
    fi
  done
  for tool in git sh cat mkdir rm mv sha256sum python3 pdftotext pdftoppm tesseract antiword catdoc; do
    command -v "$tool" >/dev/null || { echo "控制面镜像缺少命令：$tool" >&2; exit 1; }
  done
  test -s /etc/ssl/certs/ca-certificates.crt || { echo "控制面镜像缺少 CA 证书" >&2; exit 1; }
  home=$(getent passwd 10001 | cut -d: -f6)
  test "$home" = /home/fusion || { echo "UID 10001 的 home 不是 /home/fusion：$home" >&2; exit 1; }
'

docker run --rm --network none --user 10001:10001 --read-only --tmpfs /tmp \
  --entrypoint skymythos "$image" --help >/dev/null
docker run --rm --network none --user 10001:10001 --read-only --tmpfs /tmp \
  --entrypoint skymythos "$image" knowledge --help >/dev/null
docker run --rm --network none --user 10001:10001 --read-only --tmpfs /tmp \
  --entrypoint skymythos "$image" memory --help >/dev/null

# 以运行时的非 root、只读根文件系统身份确认 python3 与 git 可用。
docker run --rm --network none --user 10001:10001 --read-only --tmpfs /tmp:exec --entrypoint sh "$image" -ceu '
  python3 -c "import hashlib,hmac,json,os,ssl,time,urllib.request,pathlib; ssl.create_default_context()"
  python3 -c "import sys; assert sys.version_info[:2] == (3,12)"
  python3 - <<"PYTHON"
from pathlib import Path
stream = b"BT /F1 20 Tf 40 100 Td (fusion-parser-smoke) Tj ET"
objects = [b"<< /Type /Catalog /Pages 2 0 R >>",
           b"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
           b"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 400 200] /Resources << /Font << /F1 4 0 R >> >> /Contents 5 0 R >>",
           b"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
           b"<< /Length " + str(len(stream)).encode() + b" >>\nstream\n" + stream + b"\nendstream"]
pdf = bytearray(b"%PDF-1.4\n")
offsets = [0]
for index, body in enumerate(objects, 1):
    offsets.append(len(pdf))
    pdf.extend(str(index).encode() + b" 0 obj\n" + body + b"\nendobj\n")
xref = len(pdf)
pdf.extend(b"xref\n0 6\n0000000000 65535 f \n")
for offset in offsets[1:]:
    pdf.extend(f"{offset:010d} 00000 n \n".encode())
pdf.extend(b"trailer << /Size 6 /Root 1 0 R >>\nstartxref\n" + str(xref).encode() + b"\n%%EOF\n")
Path("/tmp/parser.pdf").write_bytes(pdf)
PYTHON
  pdftotext /tmp/parser.pdf /tmp/parser.txt
  grep -q fusion-parser-smoke /tmp/parser.txt
  tesseract --list-langs | grep -q chi_sim
  pdftotext -v
  cd /tmp
  git init -q probe
  printf "#!/bin/sh\nexit 0\n" > askpass.sh
  chmod +x askpass.sh
  ./askpass.sh
'

size=$(docker image inspect "$image" --format '{{.Size}}')
echo "控制面镜像大小：$size 字节" >&2
echo "控制面镜像检查通过：$image" >&2
