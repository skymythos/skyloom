# syntax=docker/dockerfile:1.19

# 本文件没有默认目标，调用方必须显式传 --target：
#   control-plane            控制面、sandbox-gateway、agent-bot 与 Skill 物化共用，不带工具链。
#   runtime                  任务、Agent Run 与开发机共用，基于工具链镜像的固定 digest（FUSION_TOOLCHAIN_IMAGE）。
# 工具链只由 deploy/images/Dockerfile.toolchain 构建。上层只基于下层的固定 digest，禁止基于上一版输出。
ARG FUSION_TOOLCHAIN_IMAGE=fusion-toolchain:unset
# built-artifacts 在容器内编译（含 Console web 资源）；local-artifacts 读取宿主机 deploy/images/.local-overlay/<commit>/。
ARG FUSION_ARTIFACTS=built-artifacts
# Runtime 不包含 Console 资源，单独选择仅 Go 产物的 stage，避免为 runtime 构建前端。
ARG FUSION_RUNTIME_ARTIFACTS=built-artifacts-go

FROM node:24-alpine AS web-build
ARG npm_config_registry=https://registry.npmjs.org
WORKDIR /src
RUN corepack enable
COPY package.json pnpm-lock.yaml pnpm-workspace.yaml ./
COPY components/console/web/package.json components/console/web/package.json
RUN --mount=type=cache,id=fusion-pnpm-store,target=/root/.local/share/pnpm/store \
    --mount=type=cache,id=fusion-corepack,target=/root/.cache/node/corepack \
    NODE_USE_ENV_PROXY=1 COREPACK_NPM_REGISTRY="$npm_config_registry" npm_config_registry="$npm_config_registry" pnpm install --frozen-lockfile
COPY components/console/web components/console/web
RUN --mount=type=cache,id=fusion-corepack,target=/root/.cache/node/corepack \
    NODE_USE_ENV_PROXY=1 COREPACK_NPM_REGISTRY="$npm_config_registry" npm_config_registry="$npm_config_registry" pnpm build:web

FROM golang:1.27.2-bookworm AS go-build
ARG FUSION_SOURCE_COMMIT
ARG FUSION_GOPROXY=https://proxy.golang.org,direct
WORKDIR /src
COPY go.mod go.sum go.work go.work.sum ./
COPY contracts/go.mod contracts/go.sum ./contracts/
COPY libraries/go.mod libraries/go.sum ./libraries/
COPY components/control-plane/go.mod components/control-plane/go.sum ./components/control-plane/
COPY components/control-plane/third_party/eino-claude/ ./components/control-plane/third_party/eino-claude/
COPY components/helpers/go.mod components/helpers/go.sum ./components/helpers/
COPY components/agent-runner/go.mod components/agent-runner/go.sum ./components/agent-runner/
COPY third_party/acp-go-sdk/ ./third_party/acp-go-sdk/
COPY components/sandbox-gateway/go.mod components/sandbox-gateway/go.sum ./components/sandbox-gateway/
COPY components/sandbox/agent-sandbox/go.mod components/sandbox/agent-sandbox/go.sum ./components/sandbox/agent-sandbox/
RUN --mount=type=cache,id=fusion-go-mod,target=/go/pkg/mod \
    export GOPROXY="$FUSION_GOPROXY" \
    && for module in contracts libraries components/control-plane components/helpers components/agent-runner components/sandbox/agent-sandbox components/sandbox-gateway; do (cd "$module" && GOWORK=off go mod download && GOWORK=off go mod verify) || exit 1; done \
    && test -f /go/pkg/mod/cache/download/github.com/coder/websocket/@v/v1.8.15.zip
COPY components components
COPY libraries libraries
COPY contracts contracts
RUN --mount=type=cache,id=fusion-go-mod,target=/go/pkg/mod --mount=type=cache,id=fusion-go-build,target=/root/.cache/go-build \
    cd components/control-plane && GOWORK=off CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/fusion-control-plane ./cmd/control-plane
RUN --mount=type=cache,id=fusion-go-mod,target=/go/pkg/mod --mount=type=cache,id=fusion-go-build,target=/root/.cache/go-build \
    cd components/control-plane && GOWORK=off CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/fusion-agent-bot ./cmd/agent-bot-server
RUN --mount=type=cache,id=fusion-go-mod,target=/go/pkg/mod --mount=type=cache,id=fusion-go-build,target=/root/.cache/go-build \
    cd components/control-plane && GOWORK=off CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/fusion-agent-bot-smoke ./cmd/agent-bot-smoke
RUN --mount=type=cache,id=fusion-go-mod,target=/go/pkg/mod --mount=type=cache,id=fusion-go-build,target=/root/.cache/go-build \
    cd components/agent-runner && GOWORK=off CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/fusion-harness ./cmd/fusion-harness
RUN --mount=type=cache,id=fusion-go-mod,target=/go/pkg/mod --mount=type=cache,id=fusion-go-build,target=/root/.cache/go-build \
    cd components/sandbox-gateway && GOWORK=off CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/fusion-sandbox-gateway ./cmd/sandbox-gateway
RUN --mount=type=cache,id=fusion-go-mod,target=/go/pkg/mod --mount=type=cache,id=fusion-go-build,target=/root/.cache/go-build \
    cd components/agent-runner && GOWORK=off CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/fusion-agent-bridge ./cmd/agent-bridge
RUN --mount=type=cache,id=fusion-go-mod,target=/go/pkg/mod --mount=type=cache,id=fusion-go-build,target=/root/.cache/go-build \
    cd components/agent-runner && GOWORK=off CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/fusion-ide-host ./cmd/ide-host
RUN --mount=type=cache,id=fusion-go-mod,target=/go/pkg/mod --mount=type=cache,id=fusion-go-build,target=/root/.cache/go-build \
    cd components/agent-runner && GOWORK=off CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/fusion-acp-stdio-shim ./cmd/acp-stdio-shim
RUN --mount=type=cache,id=fusion-go-mod,target=/go/pkg/mod --mount=type=cache,id=fusion-go-build,target=/root/.cache/go-build \
    cd components/helpers && GOWORK=off CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/fusion-capability-materializer ./capability-materializer/cmd/capability-materializer
RUN --mount=type=cache,id=fusion-go-mod,target=/go/pkg/mod --mount=type=cache,id=fusion-go-build,target=/root/.cache/go-build \
    cd components/helpers && GOWORK=off CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/fusion-mcp-proxy ./mcp-proxy/cmd/mcp-proxy
RUN --mount=type=cache,id=fusion-go-mod,target=/go/pkg/mod --mount=type=cache,id=fusion-go-build,target=/root/.cache/go-build \
    cd components/agent-runner && GOWORK=off CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/skymythos ./cmd/skymythos
FROM node:24-bookworm AS harness-runtime
ARG npm_config_registry=https://registry.npmjs.org
# 所有 Harness 使用同一安装锁；CLI 更新不重建语言工具链。
COPY libraries/harness/agentruntime/npm/package.json libraries/harness/agentruntime/npm/package-lock.json /opt/fusion/harness/
COPY libraries/harness/agentruntime/npm/pi-acp/package.json /opt/fusion/harness/pi-acp/
RUN --mount=type=cache,id=fusion-harness-npm,target=/root/.npm \
    cd /opt/fusion/harness && npm_config_registry="$npm_config_registry" npm ci --ignore-scripts \
      --fetch-retries=5 --fetch-retry-mintimeout=1000 --fetch-retry-maxtimeout=20000
COPY libraries/harness/agentruntime/npm/pi-acp/tsconfig.json /opt/fusion/harness/pi-acp/
COPY libraries/harness/agentruntime/npm/pi-acp/src /opt/fusion/harness/pi-acp/src
COPY libraries/harness/agentruntime/npm/overlays/claude/package.json libraries/harness/agentruntime/npm/overlays/claude/package-lock.json /opt/fusion/harness/overlays/claude/
COPY libraries/harness/agentruntime/npm/overlays/qwen/package.json libraries/harness/agentruntime/npm/overlays/qwen/package-lock.json /opt/fusion/harness/overlays/qwen/
COPY libraries/harness/agentruntime/npm/THIRD_PARTY_NOTICES.md /opt/fusion/harness/THIRD_PARTY_NOTICES.md
COPY libraries/harness/agentruntime/npm/install.cjs libraries/harness/agentruntime/npm/install.test.cjs /opt/fusion/harness/
COPY libraries/harness/agentruntime/npm/patches /opt/fusion/harness/patches
RUN cd /opt/fusion/harness && npm run build --workspace pi-acp && npm prune --omit=dev --ignore-scripts \
    && node install.cjs \
    && node patches/patch-acp-usage-metadata.cjs \
    && node patches/patch-dsh-acp.cjs \
    && node --test install.test.cjs patches/patch-dsh-acp.test.cjs patches/patch-pi-protocol-effort.test.cjs patches/patch-dsh-effort.test.cjs patches/patch-dsh-subprocess-env.test.cjs patches/claude-context_test.cjs patches/patch-acp-interaction-timeout.test.cjs \
    && rm install.test.cjs patches/patch-dsh-acp.test.cjs patches/patch-pi-protocol-effort.test.cjs patches/patch-dsh-effort.test.cjs patches/patch-dsh-subprocess-env.test.cjs patches/claude-context_test.cjs patches/patch-acp-interaction-timeout.test.cjs \
    && node install.cjs verify
COPY libraries/harness/agentruntime/npm/pi-acp/test/runtime-smoke.test.mjs /opt/fusion/harness/pi-acp/test/runtime-smoke.test.mjs
# 构建上下文可能来自 umask 077 的私密发布目录；仅放宽镜像内的公开 Harness 产物。
RUN chmod -R a+rX /opt/fusion/harness
USER 10001:10001
RUN cd /opt/fusion/harness/pi-acp && node --test test/runtime-smoke.test.mjs

# 容器内编译的 Go 产物，布局与本地产物目录相同；runtime 只用这一层，不触发前端构建。
FROM scratch AS built-artifacts-go
COPY --from=go-build /out/ /out/

# 控制面镜像需要额外带上 Console 静态资源。
FROM scratch AS built-artifacts
COPY --from=built-artifacts-go /out/ /out/
COPY --from=web-build /src/components/console/web/dist/ /out/web-dist/

# 本地快速构建：布局与 go-build 的 /out 相同，web-dist 是 components/console/web/dist。
FROM scratch AS local-artifacts
ARG FUSION_SOURCE_COMMIT
COPY deploy/images/.local-overlay/${FUSION_SOURCE_COMMIT}/ /out/

# 控制面从 artifacts 取 Go 程序与 web-dist；runtime 只取 Go 程序。
FROM ${FUSION_ARTIFACTS} AS artifacts
FROM ${FUSION_RUNTIME_ARTIFACTS} AS runtime-artifacts

# 控制面仅携带受限文档/OCR 解析器；不携带个人 Agent 工具链。
FROM python:3.12-slim-bookworm AS control-plane-base
ARG FUSION_APT_MIRROR=
RUN --mount=type=bind,source=deploy/images/with-apt-network.sh,target=/tmp/fusion-with-apt-network.sh,readonly \
    --mount=type=cache,id=fusion-apt-cache,target=/var/cache/apt,sharing=locked \
    --mount=type=cache,id=fusion-apt-lists,target=/var/lib/apt/lists,sharing=locked \
    sh /tmp/fusion-with-apt-network.sh sh -ec \
      'apt-get update && apt-get install -y --no-install-recommends git ca-certificates tini poppler-utils tesseract-ocr tesseract-ocr-chi-sim antiword catdoc' \
    && groupadd --gid 10001 fusion \
    && useradd --uid 10001 --gid 10001 --create-home --home-dir /home/fusion --shell /bin/sh fusion \
    && mkdir -p /var/lib/fusion \
    && chown fusion:fusion /var/lib/fusion \
    && test -x /usr/lib/git-core/git-remote-https \
    && test -s /etc/ssl/certs/ca-certificates.crt \
    && python3 -c 'import hashlib,hmac,json,os,ssl,time,urllib.request,pathlib; ssl.create_default_context()' \
    && command -v sh cat mkdir rm mv sha256sum
LABEL io.fusion.naming-version="1" \
      io.fusion.runtime-content-version="3" \
      io.fusion.image-role="control-plane-base"
WORKDIR /app
USER 10001:10001

FROM control-plane-base AS control-plane
ARG FUSION_SOURCE_COMMIT=unknown
LABEL io.fusion.image-role="control-plane" \
      io.fusion.memory.schema="fusion_agent_memory" \
      io.fusion.source-commit="${FUSION_SOURCE_COMMIT}" \
      org.opencontainers.image.revision="${FUSION_SOURCE_COMMIT}"
ENV PYTHONDONTWRITEBYTECODE=1
COPY --from=artifacts /out/fusion-control-plane /app/fusion-control-plane
COPY --from=artifacts /out/fusion-agent-bot /app/fusion-agent-bot
COPY --from=artifacts /out/fusion-agent-bot-smoke /app/fusion-agent-bot-smoke
COPY --from=artifacts /out/fusion-sandbox-gateway /app/fusion-sandbox-gateway
COPY --from=artifacts /out/fusion-capability-materializer /app/fusion-capability-materializer
COPY --from=artifacts /out/fusion-mcp-proxy /app/fusion-mcp-proxy
COPY --from=artifacts /out/skymythos /usr/local/bin/skymythos
USER 10001:10001
COPY --from=artifacts /out/web-dist/ /app/web/dist/
EXPOSE 8080
ENTRYPOINT ["/usr/bin/tini", "--", "/app/fusion-control-plane"]
CMD ["-address=0.0.0.0:8080", "-web-dir=/app/web/dist", "-runtime-dir=/var/lib/fusion"]

FROM ${FUSION_TOOLCHAIN_IMAGE} AS runtime
ARG FUSION_TOOLCHAIN_IMAGE
# io.fusion.toolchain-tag 从工具链镜像继承，不重写。
LABEL io.fusion.runtime-content-version="3" \
      io.fusion.image-role="runtime" \
      io.fusion.toolchain-image="${FUSION_TOOLCHAIN_IMAGE}"
# 个人工具目录固定在 /home/fusion，Agent 换 HOME 时不漂移；对任务 Pod 也无害。
# 只有开发机才改的 RUSTUP_HOME（可写副本）和 GOTOOLCHAIN=auto 由开发机启动程序设置。
ENV FUSION_PLAYWRIGHT_MODULE="/opt/fusion/browser/index.mjs" \
    FUSION_RUNTIME_FEATURE_ROOT="/home/fusion/.fusion/runtime-features/browser" \
    PYTHONUSERBASE="/home/fusion/.local" \
    PNPM_HOME="/home/fusion/.local/share/pnpm" \
    NPM_CONFIG_GLOBALCONFIG="/etc/fusion/development-npmrc" \
    NPM_CONFIG_USERCONFIG="/home/fusion/.npmrc" \
    PATH="${PATH}:/home/fusion/.local/bin:/home/fusion/.local/share/pnpm:/home/fusion/go/bin:/home/fusion/.cargo/bin"
COPY deploy/images/development-npmrc /etc/fusion/development-npmrc
USER root
ARG npm_config_registry=https://registry.npmjs.org
# 受限网络可指定 Debian 镜像主机；默认空值保持发行版默认源。
ARG FUSION_APT_MIRROR=
COPY deploy/images/with-apt-network.sh /opt/fusion/build/with-apt-network.sh
# 浏览器和 zsh 很少变化，放在源码产物之前，层缓存可以复用。
COPY deploy/images/browser/package.json deploy/images/browser/package-lock.json deploy/images/browser/install.sh /opt/fusion/browser/
RUN --mount=type=cache,id=fusion-browser-npm,target=/root/.npm \
    --mount=type=cache,id=fusion-apt-cache,target=/var/cache/apt,sharing=locked \
    --mount=type=cache,id=fusion-apt-lists,target=/var/lib/apt/lists,sharing=locked \
    npm_config_registry="$npm_config_registry" FUSION_APT_MIRROR="$FUSION_APT_MIRROR" sh /opt/fusion/browser/install.sh
COPY deploy/images/browser/install-desktop.sh /opt/fusion/browser/
RUN --mount=type=cache,id=fusion-apt-cache,target=/var/cache/apt,sharing=locked \
    --mount=type=cache,id=fusion-apt-lists,target=/var/lib/apt/lists,sharing=locked \
    FUSION_APT_MIRROR="$FUSION_APT_MIRROR" sh /opt/fusion/browser/install-desktop.sh
ARG TARGETARCH
ARG FUSION_BROWSER_DOWNLOAD_BASE_URL=
COPY --chmod=0444 deploy/images/browser/bundle.py /opt/fusion/browser/bundle.py
COPY --chmod=0444 components/agent-runner/internal/runtimefeature/browser-manifest.json /opt/fusion/browser/browser-manifest.json
RUN FUSION_BROWSER_DOWNLOAD_BASE_URL="$FUSION_BROWSER_DOWNLOAD_BASE_URL" \
    python3 /opt/fusion/browser/bundle.py /opt/fusion/browser/browser-manifest.json "$TARGETARCH" /opt/fusion/browser/browsers
COPY deploy/images/browser/smoke.mjs deploy/images/browser/README.md deploy/images/browser/serve.mjs deploy/images/browser/display-sync.mjs deploy/images/browser/index.mjs deploy/images/browser/cli.mjs deploy/images/browser/actions.mjs deploy/images/browser/actions-overlay.mjs /opt/fusion/browser/
RUN chmod +x /opt/fusion/browser/cli.mjs
RUN --mount=type=cache,id=fusion-apt-cache,target=/var/cache/apt,sharing=locked \
    --mount=type=cache,id=fusion-apt-lists,target=/var/lib/apt/lists,sharing=locked \
    sh /opt/fusion/build/with-apt-network.sh sh -ec \
      'apt-get update && apt-get install -y --no-install-recommends zsh' \
    && usermod --shell /usr/bin/zsh fusion \
    && test "$(getent passwd fusion | cut -d: -f7)" = "/usr/bin/zsh"
COPY --from=harness-runtime /opt/fusion/harness /opt/fusion/harness
RUN node /opt/fusion/harness/install.cjs \
    && codex debug models --bundled > /etc/fusion/codex-models.json \
    && chmod 0444 /etc/fusion/codex-models.json
ARG FUSION_SOURCE_COMMIT=unknown
LABEL io.fusion.source-commit="${FUSION_SOURCE_COMMIT}" \
      io.fusion.harnesses="codex,deepseek,pi" \
      io.fusion.optional-harnesses="" \
      org.opencontainers.image.revision="${FUSION_SOURCE_COMMIT}"
COPY --from=runtime-artifacts /out/fusion-harness /app/fusion-harness
COPY --from=runtime-artifacts /out/fusion-agent-bridge /app/fusion-agent-bridge
COPY --from=runtime-artifacts /out/fusion-ide-host /app/fusion-ide-host
COPY --from=runtime-artifacts /out/fusion-acp-stdio-shim /app/fusion-acp-stdio-shim
COPY --from=runtime-artifacts /out/fusion-capability-materializer /app/fusion-capability-materializer
COPY --from=runtime-artifacts /out/fusion-mcp-proxy /app/fusion-mcp-proxy
COPY --from=runtime-artifacts /out/skymythos /usr/local/bin/skymythos
COPY --chown=10001:10001 components/agent-runner/extensions/fusion-workspace /opt/fusion/code-server/extensions/skymythos.fusion-workspace-0.1.0
RUN test -f /opt/fusion/code-server/extensions/skymythos.fusion-workspace-0.1.0/package.json \
    && test ! -e /app/fusion-control-plane \
    && test ! -e /app/web \
    && test -d /home/fusion
USER 10001:10001
# 以实际运行用户验证 CodeGraph 的默认 PATH 与可执行性。
RUN test "$(which codegraph)" = /usr/local/bin/codegraph \
    && test "$(codegraph --version)" = "1.5.0"
EXPOSE 8080 8081 17681
ENTRYPOINT ["/app/fusion-harness"]
CMD ["sandbox"]
