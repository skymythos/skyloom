#!/usr/bin/env sh
# 构建本地 Helm 安装所需的镜像：工具链（按内容标签复用）、控制面和运行时；不访问 Kubernetes，也不安装或升级 Helm release。
#
# 本地加速（均为可选项，不改变产物合同）：
#   FUSION_IMAGES_HOST_ARTIFACTS=1  在本机编译 Go/前端产物，镜像只做 COPY，避免容器内重复编译。
#   FUSION_IMAGES_SKIP_SMOKE=1      跳过构建后的镜像 smoke；只用于快速迭代，不能作为交付证据。
#   FUSION_IMAGES_AUTO_MIRRORS=0    关闭构建期外网探测；默认官方源过慢或不可达时，只为本次构建选择临时镜像源。
#   FUSION_APT_MIRROR=<host>        runtime/控制面镜像内的 apt 使用指定 Debian 镜像主机（如 mirrors.aliyun.com）。
#   FUSION_NPM_REGISTRY=<url>       前端与浏览器依赖的 npm registry（如 https://registry.npmmirror.com）。
#   FUSION_PIP_INDEX_URL=<url>      Python 工具构建使用的 pip 索引（例如 PyPI 镜像）。
#   已设置的 HTTP_PROXY/HTTPS_PROXY/NO_PROXY/ALL_PROXY（含小写）会作为 Docker 预定义构建参数传给镜像内下载步骤。
set -eu

project_root=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)
source_commit=$(git -C "$project_root" rev-parse HEAD)
control_plane_image=${FUSION_CONTROL_PLANE_IMAGE:-fusion-control-plane:local}
runtime_image=${FUSION_RUNTIME_IMAGE:-fusion-runtime:local}
toolchain_repository=${FUSION_TOOLCHAIN_REPOSITORY:-fusion-toolchain}

if [ -n "${FUSION_IMAGES_REUSE_BASE_IMAGE:-}" ]; then
  echo "FUSION_IMAGES_REUSE_BASE_IMAGE 已改名为 FUSION_IMAGES_HOST_ARTIFACTS，不再使用 -base 标签" >&2
  exit 2
fi

if [ -n "$(git -C "$project_root" status --porcelain --untracked-files=all -- ':!deploy/images/.local-overlay')" ]; then
  echo "镜像构建只接受干净的提交快照；请在干净 worktree 或 detached commit 中运行" >&2
  exit 1
fi

# 探测官方源；只有明显变慢或不可达时才为本次构建注入临时镜像源，显式环境变量优先。
if [ "${FUSION_IMAGES_AUTO_MIRRORS:-1}" = 1 ]; then
  eval "$("$project_root/deploy/images/build-network.sh" env)"
fi
network_build="$project_root/deploy/images/build-with-network.sh"
# 探测仅做一次；子构建复用本进程已选择的 mirror。
export FUSION_IMAGES_AUTO_MIRRORS=0
host_sha256() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{print $1}'
  else
    shasum -a 256 "$1" | awk '{print $1}'
  fi
}

arch=$(docker version --format '{{.Server.Arch}}')
platform=linux/$arch

# 工具链标签由 Dockerfile.toolchain 的内容决定；同名本地镜像内容相同，不重建。
tag=$("$project_root/deploy/images/build-release.sh" toolchain-tag --platform "$platform")
toolchain_image=$toolchain_repository:$tag
if ! docker image inspect "$toolchain_image" >/dev/null 2>&1; then
  # 本机可能已有同一内容标签的镜像（例如从本地 registry 拉取或旧仓库名）；直接复用并校验，
  # 避免每次本地构建都重建 6 GB 工具链。工具链标签由 Dockerfile 内容决定，复用不降低校验强度。
  existing_toolchain=$(docker images --format '{{.Repository}}:{{.Tag}}' | awk -F: -v tag="$tag" '$NF == tag {print; exit}')
  if [ -n "$existing_toolchain" ]; then
    echo "复用本地工具链镜像 $existing_toolchain（内容标签 $tag）" >&2
    docker tag "$existing_toolchain" "$toolchain_image"
  fi
fi
if ! docker image inspect "$toolchain_image" >/dev/null 2>&1; then
  "$network_build" -f "$project_root/deploy/images/Dockerfile.toolchain" \
    --build-arg "FUSION_TOOLCHAIN_TAG=$tag" \
    -t "$toolchain_image" "$project_root"
fi
"$project_root/deploy/images/check-runtime-base-image.sh" "$toolchain_image" toolchain "$tag"

overlay_dir="$project_root/deploy/images/.local-overlay/$source_commit"
artifacts_arg=
runtime_artifacts_arg=
if [ "${FUSION_IMAGES_HOST_ARTIFACTS:-0}" = 1 ]; then
  # 在本机编译产物，由 local-artifacts 阶段复制进镜像；目录布局与 go-build 的 /out 相同。
  npm_config_registry="${FUSION_NPM_REGISTRY:-https://registry.npmjs.org}" \
    NODE_USE_ENV_PROXY=1 COREPACK_NPM_REGISTRY="${FUSION_NPM_REGISTRY:-https://registry.npmjs.org}" \
    pnpm --dir "$project_root/components/console/web" install --frozen-lockfile
  pnpm --dir "$project_root/components/console/web" build
  mkdir -p "$overlay_dir"
  rm -rf "$overlay_dir/web-dist" && cp -R "$project_root/components/console/web/dist" "$overlay_dir/web-dist"
  (cd "$project_root/components/control-plane" && GOWORK=off CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -ldflags="-s -w" -o "$overlay_dir/fusion-control-plane" ./cmd/control-plane)
  (cd "$project_root/components/control-plane" && GOWORK=off CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -ldflags="-s -w" -o "$overlay_dir/fusion-agent-bot" ./cmd/agent-bot-server)
  (cd "$project_root/components/control-plane" && GOWORK=off CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -ldflags="-s -w" -o "$overlay_dir/fusion-agent-bot-smoke" ./cmd/agent-bot-smoke)
  (cd "$project_root/components/agent-runner" && GOWORK=off CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -ldflags="-s -w" -o "$overlay_dir/fusion-harness" ./cmd/fusion-harness)
  (cd "$project_root/components/sandbox-gateway" && GOWORK=off CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -ldflags="-s -w" -o "$overlay_dir/fusion-sandbox-gateway" ./cmd/sandbox-gateway)
  (cd "$project_root/components/agent-runner" && GOWORK=off CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -ldflags="-s -w" -o "$overlay_dir/fusion-agent-bridge" ./cmd/agent-bridge)
  (cd "$project_root/components/agent-runner" && GOWORK=off CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -ldflags="-s -w" -o "$overlay_dir/fusion-ide-host" ./cmd/ide-host)
  (cd "$project_root/components/agent-runner" && GOWORK=off CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -ldflags="-s -w" -o "$overlay_dir/fusion-acp-stdio-shim" ./cmd/acp-stdio-shim)
  (cd "$project_root/components/helpers" && GOWORK=off CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -ldflags="-s -w" -o "$overlay_dir/fusion-capability-materializer" ./capability-materializer/cmd/capability-materializer)
  (cd "$project_root/components/helpers" && GOWORK=off CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -ldflags="-s -w" -o "$overlay_dir/fusion-mcp-proxy" ./mcp-proxy/cmd/mcp-proxy)
  (cd "$project_root/components/agent-runner" && GOWORK=off CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -ldflags="-s -w" -o "$overlay_dir/skymythos" ./cmd/skymythos)
  artifacts_arg="--build-arg FUSION_ARTIFACTS=local-artifacts"
  runtime_artifacts_arg="--build-arg FUSION_RUNTIME_ARTIFACTS=local-artifacts"
fi

# artifacts_arg 为固定片段，故意不加引号以按词拆分；为空时不产生参数。
# shellcheck disable=SC2086
"$network_build" $artifacts_arg --build-arg FUSION_SOURCE_COMMIT="$source_commit" \
  --target control-plane -t "$control_plane_image" "$project_root"
# shellcheck disable=SC2086
"$network_build" $artifacts_arg $runtime_artifacts_arg --build-arg FUSION_SOURCE_COMMIT="$source_commit" \
  --build-arg FUSION_TOOLCHAIN_IMAGE="$toolchain_image" \
  --target runtime -t "$runtime_image" "$project_root"
"$project_root/deploy/images/check-runtime-base-image.sh" "$runtime_image" runtime "$tag"

if [ "${FUSION_IMAGES_HOST_ARTIFACTS:-0}" = 1 ]; then
  for binary_contract in \
    "$control_plane_image|$overlay_dir/fusion-control-plane|/app/fusion-control-plane" \
    "$control_plane_image|$overlay_dir/fusion-agent-bot|/app/fusion-agent-bot" \
    "$control_plane_image|$overlay_dir/fusion-agent-bot-smoke|/app/fusion-agent-bot-smoke" \
    "$control_plane_image|$overlay_dir/fusion-sandbox-gateway|/app/fusion-sandbox-gateway" \
    "$control_plane_image|$overlay_dir/fusion-capability-materializer|/app/fusion-capability-materializer" \
    "$control_plane_image|$overlay_dir/fusion-mcp-proxy|/app/fusion-mcp-proxy" \
    "$control_plane_image|$overlay_dir/skymythos|/usr/local/bin/skymythos" \
    "$runtime_image|$overlay_dir/fusion-harness|/app/fusion-harness" \
    "$runtime_image|$overlay_dir/fusion-agent-bridge|/app/fusion-agent-bridge" \
    "$runtime_image|$overlay_dir/fusion-ide-host|/app/fusion-ide-host" \
    "$runtime_image|$overlay_dir/fusion-acp-stdio-shim|/app/fusion-acp-stdio-shim" \
    "$runtime_image|$overlay_dir/fusion-capability-materializer|/app/fusion-capability-materializer" \
    "$runtime_image|$overlay_dir/fusion-mcp-proxy|/app/fusion-mcp-proxy" \
    "$runtime_image|$overlay_dir/skymythos|/usr/local/bin/skymythos"
  do
    contract_image=${binary_contract%%|*}
    contract_paths=${binary_contract#*|}
    local_binary=${contract_paths%%|*}
    image_binary=${contract_paths#*|}
    local_sha=$(host_sha256 "$local_binary")
    image_sha=$(docker run --rm --entrypoint sha256sum "$contract_image" "$image_binary" | awk '{print $1}')
    if [ "$local_sha" != "$image_sha" ]; then
      echo "$contract_image binary mismatch for $image_binary" >&2
      exit 1
    fi
  done
fi

# 只保留本次提交的 overlay 产物；旧提交的目录不再使用。
if [ -d "$project_root/deploy/images/.local-overlay" ]; then
  find "$project_root/deploy/images/.local-overlay" -mindepth 1 -maxdepth 1 -type d ! -name "$source_commit" -exec rm -rf {} +
fi

for built_pair in "$control_plane_image|control-plane" "$runtime_image|runtime"; do
  built_image=${built_pair%%|*}
  expected_role=${built_pair#*|}
  image_source_commit=$(docker image inspect "$built_image" --format '{{index .Config.Labels "io.fusion.source-commit"}}')
  image_oci_revision=$(docker image inspect "$built_image" --format '{{index .Config.Labels "org.opencontainers.image.revision"}}')
  image_role=$(docker image inspect "$built_image" --format '{{index .Config.Labels "io.fusion.image-role"}}')
  if [ "$image_source_commit" != "$source_commit" ] || [ "$image_oci_revision" != "$source_commit" ]; then
    echo "$built_image source commit label does not match $source_commit" >&2
    exit 1
  fi
  if [ "$image_role" != "$expected_role" ]; then
    echo "$built_image image role 是 $image_role，应为 $expected_role" >&2
    exit 1
  fi
done
if [ "${FUSION_IMAGES_SKIP_SMOKE:-0}" = 1 ]; then
  echo "已跳过本地镜像 smoke（FUSION_IMAGES_SKIP_SMOKE=1），不能以此结果作为交付证据" >&2
else
  "$project_root/deploy/images/smoke-control-plane-image.sh" "$control_plane_image"
  "$project_root/deploy/images/smoke-runtime-image.sh" "$runtime_image"
fi
printf '%s\n' "本地镜像已完成并标注 source commit: $source_commit" >&2
printf '%s\n' "toolchain=$toolchain_image" "controlPlane=$control_plane_image" "runtime=$runtime_image"
