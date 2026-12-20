# LightRAG 与 Embedding

LightRAG、Automation 与 Embedding 均由 `fusion-harness` Chart 管理 Deployment、Service、Secret、PVC、探针、网络策略、调度和镜像拉取配置；Automation 作为控制面内置能力始终启用，无启停开关。完整 Fusion 交付必须安装 LightRAG；通用 Chart 的关闭默认值只供首次创建组织等临时 bootstrap 使用，不能作为交付完成状态。本地预设和部署入口已强制要求 LightRAG；其它环境须在安装点显式启用并验收。

`all.yaml` 同时启用 LightRAG 与内置 Embedding 并让 LightRAG 连接内置 Embedding；不需要内置 Embedding 时，仍须启用 LightRAG，并为它配置外部 Embedding 网关。与任一 [环境预设](../environments/) 叠加使用，存储类和容量随环境选择。它们均为单副本和 Recreate 更新策略，升级有短暂维护窗口；不把增加 replicas 当作高可用方案。

## 安装顺序

1. 本地首次建站按[本地部署指南](../local.md#首次安装)完成临时 bootstrap 和组织初始化；取得真实 Organization ID 后继续完整安装，这一步不能单独算交付完成。云端环境见 [Helm 配置参考](../README.md)。
2. 构建并发布 Fusion LightRAG fork、Embedding 镜像；Automation 默认复用控制面镜像，镜像内需包含统一 Harness 和使用的 Agent CLI。
3. 准备组件技术凭据和安装点 values，再用 Helm upgrade 启用 LightRAG 并完成交付验收；按需启用内置 Embedding。

已有安装可以单独生成附加凭据，不覆盖平台加密密钥、原 PG 密码或对象存储凭据：

```sh
python3 deploy/helm/prepare-values.py --components-only \
  "$HOME/.config/fusion/components-private.yaml"
```

全新安装若要一次准备全部技术密钥，可使用 `--with-components` 生成一份新的私密文件。工具拒绝覆盖，生成的 operator 账号是独立的数据面运维账号；不会生成 Organization、Workspace 或 Provider 模型凭据。已有安装不得重新生成基础私密文件。使用 existingSecret 时只提供对应引用，不同时叠加新生成的该组件凭据。

安装点 `components-site.yaml` 示例（替换说明性字段，模型密钥放入私密文件）：

```yaml
lightrag:
  image: registry.company/fusion-lightrag:v1.5.6-namespace.3@sha256:实际镜像摘要
  orgId: 实际组织ID
embedding:
  image: registry.company/embedding@sha256:实际镜像摘要
automation:
  workspaceId: 实际WorkspaceID
```

```sh
helm upgrade --install fusion deploy/helm/fusion-harness \
  --kube-context YOUR_CONTEXT --namespace fusion --create-namespace \
  -f deploy/helm/environments/local.yaml \
  -f deploy/helm/components/all.yaml \
  -f /secure/site.yaml -f /secure/helm-private.yaml \
  -f /secure/components-site.yaml -f /secure/components-private.yaml \
  --wait --wait-for-jobs --timeout 40m
```

ACK/EKS 仅替换环境文件。云上控制面、开发机、Automation 覆盖镜像和 Embedding runtime 都要求 digest；LightRAG 在所有环境都要求指定受审查版本的 fork digest。Chart 不构建镜像，不下载源码补丁，不创建业务对象或自动注册模型。

## LightRAG

`lightrag.enabled: true` 自动把控制面组织 Runtime 的初始端点设为本 namespace 的 `lightrag-data-plane:9621`。API Key、模型桥接 token 同时投影到调用双方，namespace assertion key 复用平台 Secret，不生成第二套断开的签名密钥。内置模式和旧的 `knowledge.lightrag` 外部三元组互斥。

镜像必须使用 [本仓 fork 构建流程](../../../components/control-plane/deploy/local/lightrag/fork/build-image.sh) 对应的 `v1.5.6-namespace.3`，标签后附实际 digest。允许在自己的 ACR/ECR 等仓库镜像同步；标签/摘要格式检查不能证明远端镜像内容已验证。不能直接替换为未包含 Fusion namespace overlay 的上游镜像。

默认资源请求 768Mi，限制 2Gi，运行目录 `/app/data` 挂载保留 PVC。可通过 `lightrag.persistence.existingClaim` 复用已迁移卷。数据库按以下合同接入：

- 主 PG 内置时，初始化器使用管理凭据在 `fusion` 库内创建专用 `lightrag` 角色、schema 和 vector 扩展，应用容器只收到专用角色密码。重复执行同步该角色密码并保留业务表；随后以应用身份验证 vector、schema 权限和 search_path。
- 主 PG 外部 host 模式下，LightRAG 默认继承该 host、port 和 database，可通过 `lightrag.postgresql` 覆盖这三个连接定位字段。不会给云 PG 执行管理级 SQL。
- 主 PG 只有 `external.existingSecret` 时，Helm 无法解析其 DSN，必须明确填写 `lightrag.postgresql.host`、`database` 和必要的非默认 port。仍使用独立角色 `lightrag`，密码来自组件 Secret。
- 外部 DBA 先按 [已审查 schema bootstrap](../../../components/control-plane/deploy/local/lightrag/postgres/bootstrap-schema.sh) 准备角色、vector、schema、权限和 `search_path=lightrag,public`。Chart 中校验 initContainer 只验证应用权限。TLS/证书由实际 PostgreSQL 服务、LightRAG 镜像和网络配置提供；不把 psql 客户端连接参数误称为全部 Python 驱动的 TLS 配置。

默认 LLM 通过 `fusion-knowledge-model:8083/internal/lightrag/v1` 使用平台治理的模型配置；安装 Pod 不会创建平台 LLM Gateway。Embedding 默认同样留空 `baseURL`，自动复用控制面模型桥与 `model-bridge-token`（实际向量请求使用 Console 中配置的平台向量服务）；如需内置 CPU/GPU Embedding 或让 LightRAG 容器直连外部网关，可显式配置：

```yaml
lightrag:
  embedding:
    useBuiltin: false
    baseURL: https://实际Embedding网关/v1
    apiKey: 实际凭据
    model: BAAI/bge-m3
    dimensions: 1024
```

`useBuiltin: true` 时要求启用 `embedding.enabled`，自动复用同一 API Key，并固定 BGE-M3 / 1024 维。LightRAG initContainer 等待内置 Embedding 健康后才启动。自行配置外部模型时应保持现有向量索引兼容，不能只改 dimensions 就认为旧索引已完成迁移。

VLM 默认关闭；需要图片/多模态文档处理时显式提供完整配置：

```yaml
lightrag:
  vlm:
    enabled: true
    baseURL: https://实际VLM网关/v1
    apiKey: 实际凭据
    model: 实际VLM模型
```

知识源对象存储复用 `knowledge.s3`，同一 bucket 和凭据在控制面与数据面保持一致。本地先等待 bucket 初始化；外部存储应事先建立 bucket。原生运维 WebUI 没有公开 Ingress，组件网络策略仅允许控制面访问；需要 break-glass 访问时必须另行配置受限网络入口并保留原生运维认证。

使用 `lightrag.existingSecret` 时，以下 keys 必须存在：

| key | 用途 |
| --- | --- |
| postgres-password | 专用 lightrag 角色密码 |
| api-key | 控制面访问数据面的 Key |
| model-bridge-token | 数据面访问控制面模型桥接的 Key |
| operator-auth-accounts | 独立运维账号，沿用 AUTH_ACCOUNTS 格式 |
| operator-token-secret | 原生运维会话签名密钥 |
| embedding-api-key | 仅显式填写 `lightrag.embedding.baseURL` 时必需；默认留空复用平台模型桥 |
| vlm-api-key | 仅启用 VLM 时必需 |

## Automation

Automation 与定时调度作为控制面内置能力始终启用，无启停开关。没有长期运行的 Worker：控制面为每个 Run 创建一个 Sandbox（`agent-run` 用途，运行时类同 `sandbox.runtimeClass`，阿里云是 gVisor），Run 的全部步骤在其中执行。Run 结束，或等待审批时，控制面先保存 Run 的 journal，再删除 Sandbox；审批或恢复在一个新的 Sandbox 中从保存的 journal 继续。Sandbox 只有临时卷：文件在 S3，输出和 journal 在 PostgreSQL。

定时 Flow 一并启用，不再单独准备调度 Secret 或镜像配置：入口根密钥从平台 `FUSION_SANDBOX_TOKEN_KEY` 按 `fusion/flow-ingress/v1` 用途派生；CronJob 使用 `images.controlPlane`，命名空间使用控制面服务账号所属命名空间。数据库、有效入口签名密钥、固定 digest 的调度镜像和集群客户端配置均为启动必需项，缺失直接报错。Chart 自动注入镜像，平台签名密钥沿用已有必填项（至少 32 字节），无需增加安装点 values。

升级时若已有 `fusion-automation-control-plane` Secret 的 `routine-ingress-secret`，继续优先使用它，避免已有 Webhook/Connector 签名失效。保留该 Secret 及原值；新部署不再创建它。更换平台签名密钥也会更换新部署派生的 Flow 入口密钥，须同步更新外部 Webhook 配置。

每个 Sandbox 的 Worker 令牌按 Run 和实例派生，令牌和产物密钥经一次性 Secret Lease 下发，Sandbox 就绪后删除它的 Kubernetes Secret，不挂载 ServiceAccount 令牌。只有控制面能访问 Sandbox 的 8081 端口；出站暂时不限制。模型凭据由控制面从平台 LLM 网关按 Run 解析并随执行请求下发。

`automation.sandbox` 设置限制：`maxPerWorkspace`（默认 4，超过的 Run 保持排队）、`startTimeout`（默认 5m，超过时 `sandbox_start_timeout`）、`lostGrace`（默认 2m，Sandbox 不可访问超过它时 `sandbox_lost`）和 `maxLifetime`（默认 6h，没有超时策略时的硬时限；有超时策略时是超时加 15 分钟，超过时 `sandbox_deadline_exceeded`）。Sandbox 的 CPU 和内存来自平台运行时配置的 Agents 规格。

`automation.artifacts` 把节点文件存到 S3。`reuse: knowledge` 或 `reuse: capability` 复用该子系统的 S3 Secret；产物对象键以 `automation/` 开头，可以共用一个桶。`endpoint` 是 Sandbox 在集群内访问的地址，`publicEndpoint` 是浏览器下载的地址。没有产物存储时，声明了文件的流程在派发时以 `artifact_store_unavailable` 失败。

## Embedding

服务提供内部 OpenAI-compatible `/v1/embeddings`，别名 `BAAI/bge-m3`，1024 维。`embedding.maxInputTokens` 统一设置 `ctx-size/batch-size/ubatch-size`，默认 8192；安装点可设为 2048 以降低长输入推理的内存峰值。`parallel=1` 和 `pooling=cls` 保持不变。使用内置 Embedding 的 LightRAG 同步获得 `EMBEDDING_TOKEN_LIMIT`；外部 Embedding 保持自己的限制。上限必须为正整数，显式 `null` 遵循 Helm 合并语义，回退默认值。

[本地构建脚本](../../images/build-local.sh) 负责独立产出 runtime 镜像，不安装到集群；Chart 使用该兼容镜像，负责模型下载、缓存、部署与鉴权。模型默认采用现有固定 revision URL 与 SHA-256，可通过 `embedding.model` 切换到经过验证的镜像源；仍要求 HTTPS、合法文件名和精确 SHA。下载使用 PVC 的 `.part` 缓存，拒绝续传时回退完整下载，SHA 不匹配删除坏缓存，校验成功才原子改名。

`embedding.apiKey` 与 `embedding.existingSecret` 互斥，已有 Secret 的 key 固定为 `api-key`。模型 PVC 默认保留，也可设置 `embedding.storage.existingClaim`。默认请求 768Mi、上限 8Gi；与 LightRAG/Automation 全量开启前核对节点可用内存，不能凭渲染成功判断模型可以加载。

NVIDIA GPU 部署需要节点驱动、容器运行时 GPU 支持和设备插件均已就绪，且节点可分配 `nvidia.com/gpu`。将 `embedding.image` 替换为经过验证且固定 digest 的 CUDA 兼容镜像，再为 `embedding.resources.requests` 和 `embedding.resources.limits` 设置相同的 `nvidia.com/gpu: 1`。集群通过独立 NVIDIA RuntimeClass 提供 GPU 时，设置 `embedding.runtimeClassName: nvidia`，名称须与已有 RuntimeClass 一致；默认空值不渲染此字段，复用集群默认运行时。Chart 不安装驱动、设备插件或 RuntimeClass。切换后复用原模型文件、PVC、API Key 和服务地址，按安装点选择 `maxInputTokens`，并通过 CUDA offload 日志、实际显存使用及该上限内的长文向量调用验证加速与兼容性。

`embedding.extraArgs` 默认为空数组，非空时在固定模型参数后按顺序追加独立 CLI 参数；token 上限使用 `maxInputTokens`，避免额外参数覆盖后与 LightRAG 的限制不一致。量化模型的 GPU 数值一致性须实测，可通过 `extraArgs: ["--flash-attn", "off"]` 关闭 Flash Attention，并复核长文结果；不能以短文本相似或 Pod Ready 代替精度验收。执行 `tests/e2e/knowledge/test-embedding-runtime.py` 时，使用 `--max-input-tokens` 传入安装点的上限，默认仍为 8192；基础合同脚本不替代精确 token 边界与超限行为检查。

默认 NetworkPolicy 仅允许同 namespace 的控制面与 LightRAG。AI Gateway 可显式添加调用方：

```yaml
embedding:
  networkPolicy:
    aiGateway:
      enabled: true
      namespaceSelector:
        matchLabels: {kubernetes.io/metadata.name: 实际Gateway命名空间}
      podSelector:
        matchLabels: {app.kubernetes.io/name: 实际Gateway标签}
```

两个选择器同时提供时是 AND 关系。至少一个必须非空；API Key 仍然必需。

启用 `embedding.enabled` 时，默认同时启用 `embedding.bootstrapGateway`。Chart 将内网 `/v1` Base URL 和同一个运行时 Secret 的 `api-key` 引用注入控制面；控制面首次启动在尚无任何 Embedding Gateway 时，原子写入内置网关、`BAAI/bge-m3` / 1024 维模型目录和加密的平台 Key，无需管理员手工复制 Key。此初始化不依赖组织或 Workspace 已存在。

已有任意 Embedding Gateway 时保持原样，包括管理员配置的外部网关、模型目录和凭据；重启或升级不会重新覆盖。只部署推理服务而不自动注册时，设置 `embedding.bootstrapGateway: false`。关闭内置服务不会删除已保存的网关；切换外部服务、删除或轮换 Key 时应同步维护平台配置。已有安装升级需同时包含支持初始化的新控制面镜像，旧镜像不会处理新增环境变量。

Chart 不直接写平台数据库，也不替 Workspace 或 Knowledge 选择默认模型。`useBuiltin` 仍是 LightRAG 的显式直连选项。初始化只注册网关与模型目录，不以数据库写入成功代替模型健康检查；部署后应执行真实 Embedding 探测。

## 升级与验证

技术凭据默认必须保持稳定。内置 LightRAG 角色密码由其初始化器同步；主 PG 管理账户密码仍需先在数据库里轮换，再更新 Secret。外部 PG 的 lightrag 密码由 DBA 先更新。

组织 Runtime 的 Base URL / API Key 在数据库中持久化，控制面环境变量只做首次 bootstrap，后续不会覆盖已有绑定。轮换 LightRAG API Key 前，在维护窗口通过现有平台 API 同步 Runtime：先以管理员身份调用 `GET /api/v1/knowledge-runtime/get?organizationId=...` 取得 revision，再通过 `POST /api/v1/knowledge-runtime/configure` 提交 `organizationId/baseUrl/apiKey/expectedRevision`。不要直接修改密文表。

Chart 对其管理的已有 Secret 使用 Kubernetes `lookup` 检查 API Key 变更，默认拒绝直接轮换；完成 Runtime 同步后，仅本次升级设置 `lightrag.allowRuntimeCredentialChange: true`，升级完成后恢复 false。客户端离线 `helm template` 无法检查集群旧值；使用 `existingSecret` 时也无法拦截外部 Secret 管理器的轮换，管理员仍须协调持久化绑定。更改 orgId 或从外部 LightRAG 迁入内置服务也需要同步实际绑定，不靠 Pod 重启隐式迁移。

验证入口：

```sh
python3 deploy/helm/test-chart.py
python3 deploy/helm/test-embedding-seed.py
python3 deploy/helm/test-lightrag-rotation.py
# 可选真实 SQL 验证：仅创建/删除自身临时容器，镜像必须事先存在。
python3 deploy/helm/test-lightrag-postgres.py --image pgvector/pgvector:pg16
helm lint deploy/helm/fusion-harness \
  -f deploy/helm/fusion-harness/ci/test-values.yaml \
  -f deploy/helm/fusion-harness/ci/components-values.yaml
```

CI 文件包含假的测试 ID、摘要和凭据，不能拿来真实安装。部署验收还需在目标集群验证 PVC 挂载、模型实际加载、LightRAG 文档索引与检索、Automation 编排 Run 与模型调用，以及重启后的数据保留；离线清单与独立 SQL 测试不代替这些 E2E。
