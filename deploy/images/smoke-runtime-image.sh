#!/usr/bin/env sh
# 验证运行时镜像：任务 Pod、个人 SkyBot Sandbox 和开发机共用。默认公开镜像仅打包 pi、codex、dsh（剔除 libreoffice-kit），可选 Overlay 按标签校验 claude 与 qwen。
# 最后按开发机方式启动一次（smoke-development-environment-image.sh）。
set -eu

if [ "$#" -ne 1 ] || [ -z "$1" ]; then
  echo "usage: $0 <runtime-image>" >&2
  exit 2
fi
image=$1

label() {
  docker image inspect "$image" --format "{{index .Config.Labels \"$1\"}}"
}

if [ "$(label io.fusion.runtime-content-version)" != 3 ] || [ "$(label io.fusion.image-role)" != runtime ]; then
  echo "$image 的 runtime-content-version 或 image-role 标签不正确" >&2
  exit 1
fi
case "$(label io.fusion.toolchain-tag)" in
  tc-*) ;;
  *) echo "$image 缺少 io.fusion.toolchain-tag 标签" >&2; exit 1 ;;
esac
if [ -z "$(label io.fusion.toolchain-image)" ]; then
  echo "$image 缺少 io.fusion.toolchain-image 标签" >&2
  exit 1
fi

optional_harnesses=$(label io.fusion.optional-harnesses)

docker run --rm --network none -e FUSION_OPTIONAL_HARNESSES="$optional_harnesses" --entrypoint sh "$image" -ceu '
  has_optional() {
    case ",${FUSION_OPTIONAL_HARNESSES:-}," in
      *,"$1",*) return 0 ;;
      *) return 1 ;;
    esac
  }

  for required in \
    /app/fusion-harness \
    /app/fusion-agent-bridge \
    /app/fusion-ide-host \
    /app/fusion-acp-stdio-shim \
    /app/fusion-capability-materializer \
    /app/fusion-mcp-proxy \
    /usr/local/bin/skymythos \
    /usr/local/bin/fusion-pi-acp \
    /usr/local/bin/playwright \
    /usr/bin/zsh
  do
    if [ ! -x "$required" ]; then
      echo "运行时镜像缺少可执行文件：$required" >&2
      exit 1
    fi
  done
  for tool in pi codex dsh codegraph code-server git gh glab rg ssh sh sleep chmod python3 java mvn gradle go cargo node pnpm pdftotext pdftoppm qpdf pandoc soffice tesseract zip; do
    command -v "$tool" >/dev/null || { echo "运行时镜像缺少命令：$tool" >&2; exit 1; }
  done
  for required_file in \
    /etc/fusion/toolchains.json \
    /etc/fusion/codex-models.json \
    /opt/fusion/harness/THIRD_PARTY_NOTICES.md \
    /opt/fusion/code-server/extensions/skymythos.fusion-workspace-0.1.0/package.json
  do
    test -f "$required_file" || { echo "运行时镜像缺少文件：$required_file" >&2; exit 1; }
  done
  for prohibited in \
    /app/fusion-control-plane /app/fusion-agent-bot /app/fusion-agent-bot-smoke \
    /app/fusion-migrate-memory-files /app/fusion-sandbox-gateway /app/web \
    /app/machine-downloads /app/repository-seed \
    /usr/local/bin/bwrap /usr/bin/bwrap \
    /usr/local/bin/dsoffice \
    /opt/fusion/harness/node_modules/@deepseek-ai/libreoffice-kit \
    /opt/fusion/harness/node_modules/@deepseek-ai/libreoffice-kit-wasm
  do
    if [ -e "$prohibited" ] || [ -L "$prohibited" ]; then
      echo "运行时镜像包含不应存在的路径：$prohibited" >&2
      exit 1
    fi
  done

  if has_optional claude; then
    for claude_bin in claude claude-code claude-agent-acp; do
      command -v "$claude_bin" >/dev/null || { echo "Claude Overlay 镜像缺少命令：$claude_bin" >&2; exit 1; }
    done
    test -x /opt/fusion/browser/claude-auth-capture.sh || { echo "Claude Overlay 镜像缺少 /opt/fusion/browser/claude-auth-capture.sh" >&2; exit 1; }
  else
    for claude_forbidden in /usr/local/bin/claude /usr/local/bin/claude-code /usr/local/bin/claude-agent-acp /opt/fusion/harness/node_modules/@anthropic-ai/claude-code /opt/fusion/harness/node_modules/@anthropic-ai/claude-agent-sdk; do
      if [ -e "$claude_forbidden" ] || [ -L "$claude_forbidden" ]; then
        echo "默认公开运行时镜像不得打包 Claude 专有组件：$claude_forbidden" >&2
        exit 1
      fi
    done
  fi

  if has_optional qwen; then
    command -v qwen >/dev/null || { echo "Qwen Overlay 镜像缺少命令：qwen" >&2; exit 1; }
    test -f /etc/fusion/qwen-sandbox-settings.json || { echo "Qwen Overlay 镜像缺少 /etc/fusion/qwen-sandbox-settings.json" >&2; exit 1; }
    test -f /etc/fusion/qwen-sandbox-trusted-folders.json || { echo "Qwen Overlay 镜像缺少 /etc/fusion/qwen-sandbox-trusted-folders.json" >&2; exit 1; }
  else
    for qwen_forbidden in /usr/local/bin/qwen /opt/fusion/harness/node_modules/@qwen-code/qwen-code; do
      if [ -e "$qwen_forbidden" ] || [ -L "$qwen_forbidden" ]; then
        echo "默认公开运行时镜像不得打包内置 Qwen Code：$qwen_forbidden" >&2
        exit 1
      fi
    done
  fi

  home=$(getent passwd 10001 | cut -d: -f6)
  test "$home" = /home/fusion || { echo "UID 10001 的 home 不是 /home/fusion：$home" >&2; exit 1; }
'

docker run --rm --network none --user 10001:10001 --read-only --tmpfs /tmp \
  --entrypoint gh "$image" --version >/dev/null
docker run --rm --network none --user 10001:10001 --read-only --tmpfs /tmp \
  --entrypoint glab "$image" --version >/dev/null
docker run --rm --network none --user 10001:10001 --read-only --tmpfs /tmp \
  --entrypoint skymythos "$image" --help >/dev/null
docker run --rm --network none --user 10001:10001 --read-only --tmpfs /tmp \
  --entrypoint skymythos "$image" knowledge --help >/dev/null
docker run --rm --network none --user 10001:10001 --read-only --tmpfs /tmp \
  --entrypoint python3 "$image" -c "import pypdf, pdfplumber, reportlab, pypdfium2, pdf2image, pytesseract, pptx, openpyxl, pandas, markitdown, lxml.etree, defusedxml, PIL"
docker run --rm --network none --user 10001:10001 --read-only --tmpfs /tmp \
  --workdir /tmp --entrypoint node "$image" -e "require('docx'); require('pptxgenjs')"

# 以实际任务用户验证 rg 的日常搜索行为；只读根文件系统下仅写临时目录。
docker run --rm --network none --user 10001:10001 --read-only --tmpfs /tmp \
  --entrypoint sh "$image" -ceu '
  work=$(mktemp -d)
  trap "rm -rf \"$work\"" EXIT
  cd "$work"
  mkdir src
  printf "%s\n" "fusion-search-probe" > src/probe.go
  test "$(rg --files -g "*.go")" = src/probe.go
  test "$(rg -n --fixed-strings fusion-search-probe src)" = src/probe.go:1:fusion-search-probe
'

# 实际服务用户必须能读取 Harness 清单，并完成原生配置握手；不调用模型。
docker run --rm --network none --user 10001:10001 --read-only --tmpfs /tmp \
  --workdir /opt/fusion/harness/pi-acp --entrypoint node "$image" \
  --test test/runtime-smoke.test.mjs

pi_version=$(docker run --rm --network none --user 10001:10001 --read-only --tmpfs /tmp \
  --tmpfs /home/fusion:uid=10001,gid=10001 --entrypoint pi "$image" --version 2>&1)
if [ "$pi_version" != 1.6.1 ]; then
  echo "pi 版本应为 1.6.1，实际为：$pi_version" >&2
  exit 1
fi

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
sh "$script_dir/smoke-desktop-view.sh" "$image"
sh "$script_dir/smoke-development-environment-image.sh" "$image"

echo "运行时镜像大小：$(docker image inspect "$image" --format '{{.Size}}') 字节" >&2
echo "运行时镜像检查通过：$image" >&2
