# 本地镜像构建网络与缓存

本地构建使用 `deploy/images/build-with-network.sh` 包装原有 `docker build` 参数。它不修改 Docker daemon、系统代理或 shell 配置，不提交、不推送镜像；发布入口仍是 `build-release.sh`。`build-local.sh` 也复用该入口，并继续要求干净提交快照。

```sh
FUSION_IMAGES_AUTO_MIRRORS=0 \
FUSION_APT_MIRROR=mirrors.aliyun.com \
FUSION_NPM_REGISTRY=https://registry.npmmirror.com \
FUSION_PIP_INDEX_URL=https://mirrors.aliyun.com/pypi/simple \
FUSION_UV_INDEX_URL=https://mirrors.aliyun.com/pypi/simple \
GOPROXY=https://mirrors.aliyun.com/goproxy/,direct \
deploy/images/build-with-network.sh --platform linux/amd64 \
  --target runtime --build-arg FUSION_TOOLCHAIN_IMAGE='<匹配平台的工具链镜像>' \
  -t fusion-runtime:browser-preview .
```

省略 `FUSION_IMAGES_AUTO_MIRRORS=0` 时，沿用 `build-network.sh` 的官方源探测与临时镜像选择；显式配置优先。探测发生在宿主机，最终连通性仍需以镜像构建内下载成功为准。Apple Silicon 若复用已有 amd64 工具链，必须显式指定 `--platform linux/amd64`，不能把它用于 arm64 产物。

| 下载类别 | 本次构建的配置入口 | 边界 |
| --- | --- | --- |
| `FROM`、Dockerfile frontend 镜像 | 当前 Docker daemon / BuildKit builder 的 registry mirror | 不由 `--build-arg HTTP_PROXY` 控制；复用已有匹配平台镜像，或显式配置独立 builder；本脚本不改全局 daemon |
| Debian 包 | `FUSION_APT_MIRROR`，仅主机名 | Runtime、控制面与 Playwright 内部 apt 共用临时源；结束恢复原源，保留包签名验证 |
| npm / pnpm / Corepack | `FUSION_NPM_REGISTRY` | 控制依赖及 Corepack 的包下载；固定 lockfile，不等同于 GitHub 或 Chrome 下载代理 |
| Go module | `GOPROXY` → `FUSION_GOPROXY` | `direct` 回退仍可能访问 GitHub；不关闭 checksum 校验 |
| Chromium 构建归档 | `FUSION_BROWSER_DOWNLOAD_BASE_URL`，可选 HTTPS 根地址 | 例如 `https://registry.npmmirror.com/-/binary/chrome-for-testing`；保留固定版本、架构、大小和 SHA256 校验，运行时不接收此地址 |
| Python 依赖（镜像/测试构建脚本） | `FUSION_PIP_INDEX_URL`、`FUSION_UV_INDEX_URL` | 只用于构建下载，保留 lock/hash；Git clone 仍使用自己的网络路径 |
| GitHub、Maven 归档、Chrome 等二进制 | 已有 `HTTP_PROXY` / `HTTPS_PROXY` / `NO_PROXY`，及小写形式 | 通过 Docker 预定义构建参数传变量名；不声明对应 ARG/ENV，不输出值。各工具对 `ALL_PROXY` 的支持不同，它也会透传但不能代替前两项 |

工具链标签只由 `Dockerfile.toolchain` 与平台决定，网络选择不会改写标签。该 Dockerfile 不读取仓库上下文，本次未修改；其重建继续使用原有源和通用代理。已有同内容工具链直接复用，避免为调整网络从头安装工具链。

当某个 `FROM` 拉取缓慢时，也可仅对本次构建使用 Docker 的 [named context 镜像覆盖](https://docs.docker.com/build/concepts/context/#example-pin-or-override-images)：先从原始镜像核实完整 digest，再让受信缓存仓库提供**相同 digest**。包装脚本原样接受该参数，不需要修改 Dockerfile 或重启 daemon：

```sh
deploy/images/build-with-network.sh --platform linux/amd64 --target control-plane \
  --build-context 'node:24-alpine=docker-image://<受信镜像缓存>/library/node@sha256:<原始完整digest>' \
  -t fusion-control-plane:browser-preview .
```

镜像覆盖只改变拉取路径，不替换 Node 版本、平台或依赖内容。缓存仓库不保证长期保留所有镜像，失败时移除该覆盖后使用原路径或其它已核实的同 digest 缓存；不要用未核实的同名 tag 替代。基础镜像拉取、构建内包仓库和 Chrome 官方归档是独立网络路径；默认镜像在构建期预装 Chrome，Sandbox 首次开启无需运行期下载。

代理地址从容器/BuildKit 看必须可达：宿主机的 `127.0.0.1` 不等于容器宿主机。已有代理若只监听 loopback，不应直接把该地址传入构建，也不要自动改代理监听范围。repository URL 参数不得含账号、口令、query token 或 fragment；私有仓库认证使用 BuildKit secret，不能写入普通 ARG、ENV 或 npmrc 镜像层。

BuildKit 的 Go、npm、pnpm、Corepack、pip/uv 缓存留在 builder。APT 使用 `sharing=locked` 的索引和包缓存；构建期间临时关闭 Debian 的 `docker-clean`，避免它清空 `.deb`，结束后恢复配置。缓存目录不进入运行镜像，也不能在该 RUN 尾部再 `rm -rf /var/lib/apt/lists/*`。临时镜像源只覆盖构建命令，运行镜像仍保持原配置。

```sh
bash deploy/images/build-network_test.sh
bash deploy/images/build-with-network_test.sh
bash deploy/images/build-runtime-overlay_test.sh
# 依赖本机已有 Debian 镜像，仅验证临时配置与失败恢复，不联网安装软件：
bash deploy/images/with-apt-network_test.sh node:24-bookworm
```

## 可选 Harness Overlay 镜像构建（Claude / Qwen）

默认公开 `fusion-runtime` 镜像仅内置 `Pi`、`Codex` 与 `DeepSeek Harness`（且剔除 `libreoffice-kit`）。企业部署如需启用 `Claude Code` 或 `Qwen Code`，可在自身环境中基于已有 `fusion-runtime` 镜像从指定 npm 仓库（官方源或企业内部制品库）构建衍生镜像，并在控制面与 Runner 配置 `FUSION_OPTIONAL_AGENT_RUNTIMES=claude,qwen`：

```sh
deploy/images/build-runtime-overlay.sh \
  --base-image ghcr.io/skymythos/skyloom-runtime@sha256:<原始完整digest> \
  --harnesses claude,qwen \
  --npm-registry https://registry.npmjs.org \
  --tag <私有镜像仓库>/fusion-runtime:with-overlays
```

## 配套组件镜像与本地镜像仓库

除三个核心发布镜像（`skyloom-toolchain`、`skyloom-control-plane`、`skyloom-runtime`）外，按需构建配套组件镜像：

```sh
# MCP Gateway（内置 fusion-lark-mcp）
deploy/images/build-with-network.sh --platform linux/amd64 \
  -f components/mcp-gateway/Dockerfile \
  -t fusion-mcp-gateway:local .

# LightRAG fork 镜像
components/control-plane/deploy/local/lightrag/fork/build-image.sh

# Embedding Runtime 镜像
deploy/images/build-local-embedding-runtime.sh

# 本地 S3 模拟服务（Ministack 补丁版）
deploy/images/build-ministack.sh
```

推送至本地 registry 时通过 `FUSION_LOCAL_REGISTRY` 显式指定地址（如 `push-local-registry.sh` 默认 `localhost:5001`，与 `agent-sandbox` 测试脚本的 `localhost:5000` 区分；切换时保持双方一致）。

参考：[Corepack registry 与代理](https://github.com/nodejs/corepack#environment-variables)、[Docker 预定义代理参数](https://docs.docker.com/build/building/variables/#proxy-arguments)、[BuildKit registry mirror](https://docs.docker.com/build/buildkit/configure/#registry-mirror)、[BuildKit 缓存](https://docs.docker.com/build/cache/optimize/)。
