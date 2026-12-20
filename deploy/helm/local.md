# 本地 Kubernetes 部署指南

面向已有 Kubernetes 的本地安装与升级，当前默认目标为 `minikube-ubuntu` context、`fusion` namespace 和 `fusion` release，域名为 `harness.dev.skymythos.ai`。命令均从仓库根目录执行。本文维护本地部署操作顺序；[Helm 配置参考](README.md)说明通用参数，[Minikube 运维 SOP](../../context-kg/technical/operations/local-minikube-service-deployment-sop.md)负责当前安装点的存储、Gateway 和恢复，[OrbStack 运维 SOP](../../context-kg/technical/operations/local-orbstack-service-deployment-sop.md)保留原环境的凭据与恢复说明。

## 已有配置：一键安装或升级

已有集群前置、真实组织 ID、可拉取的镜像和完整配置时，直接运行：

```bash
deploy/helm/deploy-local.sh "$HOME/.config/fusion/helm-private.yaml" \
  -f "$HOME/.config/fusion/site.yaml" \
  -f "$HOME/.config/fusion/images.yaml"
```

同一命令用于首次完整安装和日常升级。入口等待工作负载、初始化 Job 就绪，再检查实际部署的物化镜像和参数。已有安装必须复用原配置路径、密钥和 PVC，不能用下文的新建步骤覆盖它们。

本地 Fusion 镜像使用 GHCR 私有包，拉取仅用 `read:packages`，写凭据使用独立推送配置。凭据初始化与轮换、同 digest 搬仓、既有 Runtime 更新及旧版本回滚见[运维 SOP](../../context-kg/technical/operations/local-orbstack-service-deployment-sop.md#ghcr-私有镜像与凭据分离)。

只想检查配置时，在同一命令末尾加 `--check`。它读取集群并执行服务端 Helm dry-run，不安装、升级或打印渲染清单；通过不等于镜像能拉取、Secret 内容完整、Sandbox 隔离有效或模型可用。

| 当前状态 | 接下来做什么 |
| --- | --- |
| 全新安装，尚无配置和组织 | 从下文“首次安装”开始 |
| 已有组织和配置 | 执行上述命令，再按“部署后验收”检查 |
| 只更新版本 | 更新 `images.yaml` 中经验证的 digest，保留其余原配置，预检后升级 |
| 旧清单安装、旧 PostgreSQL 记忆、要换数据库或存储类 | 先走运维迁移流程，不能直接覆盖安装 |

## 首次安装

首次建站需要先启动基础平台、创建真实组织，再启用 LightRAG 完成安装。这个业务初始化步骤不能由随机 Organization ID 或临时关闭组件代替。

### 1. 确认集群和访问方式

准备 `kubectl`、Helm、Bash、`jq` 和 Python 3。`--check` 需要 Helm 支持 `--dry-run=server` 与 `--hide-secret`；旧客户端须先升级。Kubernetes 版本要求见 [Chart.yaml](fusion-harness/Chart.yaml)。

```bash
kubectl --context minikube-ubuntu get nodes
kubectl --context minikube-ubuntu get storageclass
kubectl --context minikube-ubuntu get crd sandboxes.agents.x-k8s.io
```

尚未安装 Agent Sandbox Controller 和网络策略执行器时，先按[前置安装说明](../prerequisites/agent-sandbox/README.md)安装并验证，执行时显式设置 `FUSION_KUBE_CONTEXT=minikube-ubuntu`。当前本地使用节点普通 OCI runtime，即 `sandbox.runtimeClass: default`；仅存在 `RuntimeClass` 或 `NetworkPolicy` 对象不能证明隔离有效。

本文首次安装示例通过端口转发访问 `http://localhost:8080`。当前域名接入按 [Minikube Gateway 与存储说明](../prerequisites/local-minikube.md)配置，站点 `publicURL` 必须与实际访问来源一致；已有 HTTPS 安装保留原 URL 与有效证书。原 OrbStack 安装点继续使用其[专用 Gateway 说明](../prerequisites/local-orbstack-gateway.md)。

### 2. 准备镜像与配置文件

配置保存在仓库外。建议固定使用以下三份文件，备份后继续用于升级：

| 文件 | 保存内容 | 来源 |
| --- | --- | --- |
| `helm-private.yaml` | 平台、数据库、LightRAG、Embedding 技术密钥 | 下一步一次性生成；真实模型凭据仍需在平台配置 |
| `site.yaml` | 访问地址、Secret 引用、组织 ID、组件与存储选择 | 按本机安装点填写 |
| `images.yaml` | 控制面、运行时、LightRAG、Embedding 的不可变镜像引用 | 已发布镜像及其实际 digest |

镜像必须匹配节点架构且可被节点拉取；本机 Docker 中有标签不代表 Kubernetes 能拉取。优先使用已验证的发布镜像；自行构建时见 [Control Plane/Runtime 构建入口](../images/build-local.sh)、[LightRAG fork 构建入口](../../components/control-plane/deploy/local/lightrag/fork/build-image.sh)和 [Embedding 构建入口](../images/build-local-embedding-runtime.sh)。构建不执行 Helm 安装，产出的镜像仍需发布并取得实际 digest；主构建入口要求干净提交快照。

`images.yaml` 的结构如下，所有占位内容必须替换为实际已发布引用：

```yaml
images:
  controlPlane: ghcr.io/skymythos-ai/fusion-control-plane@sha256:<实际64位摘要>
  runtime: ghcr.io/skymythos-ai/fusion-runtime@sha256:<实际64位摘要>
  pullSecrets:
    - name: fusion-ghcr-pull
lightrag:
  image: ghcr.io/skymythos-ai/fusion-lightrag:v1.5.6-namespace.3@sha256:<实际64位摘要>
embedding:
  image: ghcr.io/skymythos-ai/fusion-embedding-runtime@sha256:<实际64位摘要>
```

`fusion-ghcr-pull` 必须事先创建在安装 namespace 中，内容仅包含 GHCR 专用只读认证；本机 `docker login` 不会自动给 Kubernetes 配置凭据。不要将写 token 写入 values，也不要直接把含 credential helper 的宿主 Docker config 当作拉取 Secret。

Control Plane 镜像为单二进制控制面并包含能力物化器；Runtime 是任务和开发机共用的独立镜像。LightRAG 必须使用上述 Fusion fork 版本，不能直接替换为未经适配的上游镜像。工具链镜像不进入 Helm 配置。

本例使用内置 Embedding，`site.yaml` 从以下结构开始：

```yaml
publicURL: http://localhost:8080
capabilityS3:
  existingSecret: fusion-capability-s3
knowledge:
  s3:
    existingSecret: fusion-knowledge-s3
memory:
  existingSecret: fusion-memory-auth
lightrag:
  orgId: "" # 完成第4步后填真实组织ID；临时 bootstrap 期间才允许为空
  embedding:
    useBuiltin: true
embedding:
  enabled: true
```

使用外部 Embedding 时，关闭内置服务并配置明确的外部地址、模型和凭据，见[组件配置参考](components/README.md#lightrag)。MCP Gateway 按需配置；Automation 与完整安装的 LightRAG 始终启用。不要直接把 `components/all.yaml` 当作最小部署，它还会启用内置 Embedding。

当前 `minikube.yaml` 使用 `fusion-nfs`，关闭内置 Ministack，并要求通过 `capabilityS3.existingSecret` 和 `knowledge.s3.existingSecret` 提供 S3 配置。原 `local.yaml` 仍适用于 OrbStack/Kind 的 `local-path` 安装点。Minikube 默认的 `standard` 为节点 hostPath，不能据此承诺跨节点或集群重建保留数据。切换存储时统一核对 Sandbox、PostgreSQL、GreptimeDB、Collector、LightRAG 和 Embedding 的 StorageClass；已有卷必须走迁移恢复流程。配置键及资源 `requests` / `limits` 以 [values.yaml](fusion-harness/values.yaml)为准。

### 3. 一次性生成密钥并创建记忆 Secret

本步骤只用于全新安装。已有安装复用原 PostgreSQL 与 `project-memory-master`；不得重建、轮换原密钥或删除旧卷。旧 EverOS 令牌不再使用。

```bash
mkdir -p "$HOME/.config/fusion"
chmod 700 "$HOME/.config/fusion"
python3 deploy/helm/prepare-values.py --with-components \
  "$HOME/.config/fusion/helm-private.yaml"
```

生成工具以 `0600` 创建文件并拒绝覆盖；它不生成业务组织或模型 API Key，也不创建记忆 Secret。下面为项目记忆密钥生成只读入 Secret 的私密文件，同样拒绝覆盖：

```bash
python3 - <<'PY'
import os
from pathlib import Path
import secrets

root = Path.home() / '.config/fusion'
fd = os.open(root / 'project-memory-master', os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600)
with os.fdopen(fd, 'w') as stream:
    stream.write(secrets.token_hex(32))
PY

kubectl --context minikube-ubuntu create namespace fusion
kubectl --context minikube-ubuntu -n fusion create secret generic fusion-memory-auth \
  --from-file=project-memory-master="$HOME/.config/fusion/project-memory-master"
```

如果 namespace 或 Secret 已存在，先核对它是否属于预期安装；不要删除它们来让命令通过。密钥值不经命令参数、终端输出或 Git 传递。限制 `site.yaml` 等可能含私密值的文件权限，并将配置、Secret 和数据卷纳入备份。

### 4. 临时启动平台并创建组织

此时 `site.yaml` 的 `lightrag.orgId` 仍为空，只对全新安装执行一次临时 bootstrap：

```bash
helm upgrade --install fusion deploy/helm/fusion-harness \
  --kube-context minikube-ubuntu --namespace fusion \
  -f deploy/helm/environments/minikube.yaml \
  -f "$HOME/.config/fusion/helm-private.yaml" \
  -f "$HOME/.config/fusion/site.yaml" \
  -f "$HOME/.config/fusion/images.yaml" \
  --set lightrag.required=false --set lightrag.enabled=false \
  --wait --wait-for-jobs --timeout 40m
```

在另一个终端保持端口转发运行：

```bash
kubectl --context minikube-ubuntu -n fusion port-forward service/fusion-http 8080:8080
```

打开 [http://localhost:8080](http://localhost:8080)，用私密配置中的 `secrets.setupToken` 完成首位管理员和组织初始化，取得该组织真实的 Organization ID，填回 `site.yaml` 的 `lightrag.orgId`。在平台中配置有效的模型网关、平台凭据和支持 OpenAI Chat Completions 的默认模型；原生记忆引擎复用这套配置，无须第二套模型 Key。

若界面未展示组织 ID，可在已登录浏览器的开发者工具 Network 中查看 `GET /api/v1/auth/me` 响应，按组织名称匹配 `data.organizations` 中的 `id`；不要用组织名称、slug 或 Workspace ID 代替它。

模型尚未配置时设置页和基础健康可以可用，但模型调用仍会失败。此阶段没有 LightRAG，不能算完整交付。

### 5. 预检并完成安装

使用与第4步相同的三份配置，恢复标准入口：

```bash
deploy/helm/deploy-local.sh "$HOME/.config/fusion/helm-private.yaml" \
  -f "$HOME/.config/fusion/site.yaml" \
  -f "$HOME/.config/fusion/images.yaml" --check
```

通过后去掉 `--check` 再执行。标准入口最后强制 `lightrag.required=true`，不接受第4步的临时关闭参数。首次下载模型较慢时，可在命令前加 `FUSION_HELM_TIMEOUT=40m`。

覆盖顺序为 Chart 默认值 → context 对应 preset（`minikube-ubuntu` 使用 `minikube.yaml`，其他 context 使用 `local.yaml`）→ 私密配置 → 按顺序出现的各份 `-f` 文件。文件名不会改变优先级，额外的组件私密配置可以继续用 `-f` 叠加。

| 可选环境变量 | 默认值 |
| --- | --- |
| `FUSION_KUBE_CONTEXT` | `minikube-ubuntu` |
| `FUSION_HELM_NAMESPACE` / `FUSION_HELM_RELEASE` | `fusion` / `fusion` |
| `FUSION_HELM_TIMEOUT` | `10m` |
| `FUSION_HELM_VALUES` | 无默认值；可替代私密文件位置参数 |

切换 namespace/release 时须同步修改 Secret、端口转发和验收命令；切换集群时须先核对 StorageClass、runtime 和网络策略，不能直接照搬 OrbStack preset。

## 部署后验收

先检查安装结果：

```bash
helm --kube-context minikube-ubuntu -n fusion status fusion
kubectl --context minikube-ubuntu -n fusion get deploy,pod,svc,pvc,job
curl --fail http://localhost:8080/healthz
curl --fail http://localhost:8080/readyz
```

上述 HTTP 检查依赖仍在运行的端口转发。`deployed`、Pod Ready、PVC Bound 和 Job 完成只证明基础安装状态；按以下顺序完成体验验收：

1. 登录 Console，确认组织和平台模型配置有效，发起一次真实模型调用。
2. 执行 [Sandbox 运行时与网络检查](../prerequisites/agent-sandbox/README.md)，再通过正式页面创建开发机、操作文件并验证持久化；原生编辑需要将审核过的运行时 digest 加入 `controlPlane.workspaceSource.runnerImages`，空 allowlist 不授予编辑权。
3. 在 Knowledge 创建知识库，完成文档索引与召回，确认 LightRAG、Embedding 和组织 Runtime 实际连通；验收要求见[组件配置参考](components/README.md)。
4. 对需要的能力执行含已发布 Skill 的真实任务和遥测查询；入口的部署参数检查不能替代这些业务验证。

## 本地镜像构建加速

`deploy/images/build-local.sh` 要求干净提交快照；以下选项只影响本地构建，不改变发布镜像合同：

| 措施 | 用法与效果 |
| --- | --- |
| 复用工具链 | 内容标签 `tc-*` 不变时脚本会复用任意本地仓库的同标签工具链镜像并校验；只有缺失时才重建约 6 GB 工具链。 |
| 构建缓存 | Go module/build、pnpm store、npm、apt `.deb`、pip 均使用 BuildKit cache mount；runtime 目标不再触发 Console 前端构建，桌面视图依赖单独成层，改视图包只重跑小层。 |
| 本地网络镜像 | 构建前自动探测 apt、npm、PyPI/uv 与 Go module proxy；官方源达到阈值时保持默认，变慢或不可达时只为本次构建选择最快可达镜像（见下节）。显式设置的 `FUSION_APT_MIRROR`、`FUSION_NPM_REGISTRY`、`FUSION_PIP_INDEX_URL`、`FUSION_UV_INDEX_URL` 或 `GOPROXY` 始终优先；`FUSION_IMAGES_AUTO_MIRRORS=0` 可关闭探测。 |
| 主机产物 | `FUSION_IMAGES_HOST_ARTIFACTS=1` 先在本机编译 Go/前端，镜像只 COPY；适合反复迭代，发布脚本也走同一形态。 |
| 跳过 smoke | `FUSION_IMAGES_SKIP_SMOKE=1` 只用于快速迭代，不能作为交付证据。 |

本机 OrbStack/arm64 实测（层缓存已热、镜像源可用）：runtime 目标无改动约 15 秒；只改 agent-runner 约 22 秒；只改 Console 约 32 秒且不执行 web-build；首次需下载 Playwright/apt 依赖时约 6 分 4 秒。首次构建的瓶颈是 npm/apt 下载（单层 apt 可占 4 分钟以上），热层后主要是镜像导出；保持 BuildKit 缓存，不要在迭代间清理，磁盘压力大时再用 `docker builder prune` 统一回收。

### 构建期网络与临时镜像源

`deploy/images/build-local.sh` 在干净快照校验后调用 `deploy/images/build-network.sh`，在构建前探测官方源。只有官方源低于速度阈值或不可达时才选择候选镜像，且仅注入本次构建的进程环境；不修改 Shell 配置、不写入镜像、不改变发布流程 `build-release.sh` 的默认源。

| 历史现象 | 原因与证据 | 当前处理 |
| --- | --- | --- |
| apt 层下载接近半小时 | 2026-11-09 实测 `deb.debian.org` 仅约 5.6 KB/s，9.4 MB 索引下载 28 分钟 | 自动切换最快可达的 `mirrors.aliyun.com`、清华或中科大镜像 |
| 前端/浏览器依赖安装超时 | `registry.npmjs.org` 在部分网络下不可达或很慢 | 自动切换 `registry.npmmirror.com`，作用于 Console、浏览器与工具链重建 |
| Python 构建脚本依赖慢 | PyPI 索引慢或超时 | 构建时显式设置可信 PIP_INDEX_URL，保留固定依赖与上游 SHA |
| Go module 下载慢 | `proxy.golang.org` 不可达 | 自动设置 `GOPROXY=https://goproxy.cn,direct`（候选 goproxy.io）；host 编译与镜像内 `go mod download` 同时生效 |
| 仅能经 HTTP(S) 代理出网 | Docker 构建不继承 Shell 代理 | `build-local.sh` 将 `HTTP_PROXY`、`HTTPS_PROXY`、`NO_PROXY`（含小写）作为 Docker 预定义构建参数传入，不打印其值、不写入镜像历史 |
| 基础镜像拉取慢或失败 | Docker Hub/GHCR 受网络影响 | 不属于构建期镜像源；先在本机准备好基础镜像或配置 registry mirror，镜像导入节点的 SSH 传输也与镜像源无关 |

- 阈值与超时：`FUSION_BUILD_NETWORK_MIN_BYTES`（默认 200000 字节/秒）、`FUSION_BUILD_NETWORK_PROBE_SECONDS`（默认 8 秒）。
- 查看探测结论但不构建：`deploy/images/build-network.sh report`；构建日志会打印每个资源保持默认或切换到的镜像。
- 显式配置优先：已设置对应变量时不探测、不覆盖；`FUSION_IMAGES_AUTO_MIRRORS=0` 完全关闭自动探测。
- 回归检查：`deploy/images/build-network_test.sh`（`make check-boundaries` 会运行），覆盖官方源可用、变慢、不可达、显式配置优先与关闭探测。镜像合同仍由镜像 smoke 与 `check-runtime-base-image.sh` 校验，不因镜像源变化而放宽。

## 日常升级与故障定位

升级前备份原配置、Secret 和持久数据，确认目标版本及本次资源差异；更新经验证的镜像 digest 后，使用原三文件执行预检与一键升级，再重复受影响业务的验收。控制面和相关组件使用单副本更新策略，需预留维护窗口。原生编辑 allowlist 和平台中持久化的 Runtime 目录也要按实际升级范围核对；旧任务/开发机不会因 Helm 镜像值更新而自动换版本。

| 现象 | 处理入口 |
| --- | --- |
| `--check` 找不到 CRD、无法访问集群 | 检查 context/权限及 Agent Sandbox 前置；CRD 存在仍须确认 Controller 正常 |
| `ImagePullBackOff`、模型下载或组件启动超时 | 核对节点架构、镜像可达性、pull Secret、模型下载网络和 Pod events |
| LightRAG 缺 orgId、关闭或鉴权失败 | 完成第4步；核对技术密钥及组织 Runtime，勿用关闭组件绕过门禁 |
| 端口转发可用但 iframe、Cookie 或预览异常 | 保持浏览器访问来源与 `publicURL` 一致；域名入口按 Gateway 文档配置 |
| 旧记忆升级被拒绝、需要迁移/回退 | 按[运维 SOP](../../context-kg/technical/operations/local-orbstack-service-deployment-sop.md)及其专用迁移链接处理 |

应用资源继续由 Helm 管理；不要把 `helm template` 输出对已有 release 执行 `kubectl apply`。离线渲染没有完整的集群 `lookup` 保护。测试 fixtures 的 ID、密码和镜像 digest 只用于离线检查，不能用于真实安装；`helm uninstall` 也不等于安全清空数据或恢复旧版本。
