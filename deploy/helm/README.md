# Kubernetes Helm 部署

一个 Chart，三份环境预设。基础平台安装 Control Plane（含 Console、AgentBot）、Sandbox Gateway、运行器 ServiceAccount/RBAC/网络策略、PostgreSQL、GreptimeDB 与 OTel Collector；完整 Fusion 交付还必须安装 LightRAG。当前本地预设和部署入口对此设有硬门禁；云环境也须在安装点启用并验收 LightRAG。Automation 和 Embedding 根据运行需求配置。本地额外安装 Ministack 和两个对象存储 bucket。

执行环境使用云 Sandbox；本机 Connector 的登记、连接与下载适配已移除，旧入口明确返回停用状态，不迁移或重跑历史资源。控制面镜像不再构建或携带本机客户端下载制品。

当前不支持原生 SSH 连接 Sandbox；Console 页面 Terminal 仍通过 Sandbox Gateway 提供。2026-09-29 用户确认彻底删除 SSH 数据与旧版兼容：新版 Control Plane 启动迁移会删除 SSH 专用表、公钥列及服务配置；SSH Gateway 和其历史 PVC 不纳入保留范围。发布须同步使用新版 Control Plane 与 Runner；源码清理与隔离数据库测试不代表线上迁移或旧 Pod 停用已经完成。

## 按场景阅读

| 目标 | 入口 |
| --- | --- |
| 本地首次安装、一键升级或只读预检 | [本地 Kubernetes 部署指南](local.md) |
| ACK / EKS 安装与外部数据库、对象存储 | 下文通用配置与云环境章节 |
| LightRAG、Automation、Embedding 详细配置 | [组件配置参考](components/README.md) |
| 默认内置开源 MaaS、关闭开关与外部对接配置 | [内置 MaaS 部署](maas.md) |
| 本地运行排障、数据备份与恢复 | [Minikube 运维 SOP](../../context-kg/technical/operations/local-minikube-service-deployment-sop.md)；原环境见 [OrbStack SOP](../../context-kg/technical/operations/local-orbstack-service-deployment-sop.md) |

## Release 发布包

`.github/workflows/release.yml` 在推送 `v*` tag 或手动指定**已推送的 SemVer tag** 时发布，不部署集群。手动运行使用所填 tag 的源码，而非表单选择的分支；tag 必须与 checkout commit 一致。镜像构建复用 `images.yml`：三个镜像只构建一轮，工具链可按内容标签复用，Control Plane 和 Runtime 按 GHCR digest 拉取并完成冒烟检查后才进入打包。`images.yml` 仍可单独手动构建，也保留 PR 静态检查；不再单独监听 tag，避免重复构建。

Release 附件包括：

| 文件 | 用途 |
| --- | --- |
| `fusion-harness-<version>.tgz` | 当前 Chart，包内 `version` 对应 tag 去掉 `v`，`appVersion` 为完整 tag |
| `images.env` / `images.yaml` | 工具链、控制面、运行时的 digest 清单；Helm values 仅设置控制面与运行时 |
| `fusion-source-<tag>.tar.gz` | `git archive` 生成的准确 commit 源码，不包含未提交文件 |
| `provenance.json` | tag、完整 commit、仓库、平台、Actions run/attempt 与三个镜像 digest 的关联记录；不是签名证明 |
| `SHA256SUMS` | 上述五个附件的 SHA-256 |

发布 job 是唯一拥有 `contents: write` 的 job：先创建 draft，再上传全部附件，最后公开；预发布 tag（如 `v1.2.3-rc.1`）标记为 prerelease。已存在的 Release（含 draft）禁止覆盖，远端 tag 与源码 commit 不符也停止。上传失败保留未公开 draft，排查后由有授权的维护者处理，不能直接反复运行覆盖它。Action 不接收 kubeconfig、云部署密钥或站点私密 values，也不运行 `helm upgrade`；包内不包含安装点配置，安装仍遵循下文前置、保留数据和业务验收要求。

在空目录下载所需附件后，先核对 GitHub Release 对应的 commit 和 `provenance.json`，再运行 `sha256sum -c SHA256SUMS`（macOS 可用 `shasum -a 256 -c SHA256SUMS`）。校验成功后，用发布的 Chart 和 `images.yaml` 替换源码目录及镜像覆盖文件，其余环境预设、站点与私密 values 仍由安装方显式提供。不要执行下载源码中的脚本来验证附件本身。

本地打包与回归入口（需要 Git、Python 3.9+、Helm；工作流结构回归另需根目录 `pnpm install`）：

```sh
python3 deploy/release/release_test.py
node --test deploy/release/workflows_test.cjs
# 仅验证 tag 与当前 commit，不发布：
python3 deploy/release/release.py validate --tag v1.2.3
# 干净 tag checkout 下，将冒烟通过的真实 digest 传入；产物目录必须不存在且位于仓库外：
python3 deploy/release/release.py package --tag v1.2.3 \
  --repository SkyMythos-ai/fusion-harness --output /absolute/path/fusion-release \
  --toolchain "$TOOLCHAIN" --control-plane "$CONTROL_PLANE" --runtime "$RUNTIME"
```

旧 `acp-sdk`、`agent-skills`、`nightly-quality`、`providers`、`quality`、`reachability`、`web` 工作流仅保留 `workflow_dispatch`，原测试 job 和本地质量门禁没有删除。当前 Actions 额度限制仍可能阻止 Release 执行；配置和本地回归通过不代表已经构建镜像、完成线上冒烟或发布 Release。

## 1. 集群前置条件

- Helm 3、Kubernetes 1.26+，可用节点、StorageClass 和真正执行 NetworkPolicy 的 CNI。一个 namespace 只安装一个 Fusion 实例；资源名是当前运行协议的一部分。Chart 不接管已有同名资源。
- 预装 OpenKruise Agents（标准 E2B 网关与 `agents.kruise.io` CRD，见 [OpenKruise Agents 前置安装](../prerequisites/openkruise-agents/README.md)）及 `agents.x-k8s.io/v1beta1` Agent Sandbox CRD/Controller（供 SkyBot 个人云电脑与群沙箱使用），并验证选用的 RuntimeClass 能创建实际 Pod。见 [Agent Sandbox 前置安装](../prerequisites/agent-sandbox/README.md)。本地 `default` 使用节点普通 runtime；ACK/EKS 预设 `gvisor` 需要事先准备有 runsc 的节点，可覆盖为已验证的其它 runtime。创建一个 RuntimeClass 对象不能安装节点运行时。
- Task Flow 与 Automations 统一使用标准 E2B 池（默认 `sandbox.taskProvider.type: e2b` 且 `managedAgents.e2b.enabled: true`）；个人云电脑（SkyBot）与群沙箱使用内置 Kubernetes Agent Sandbox（`sandbox.developmentProvider.type: agent-sandbox`）。已下线的 `sandbox.taskProvider.type: agent-sandbox`、`kubernetes`、`external` 及 `managedAgents.e2b.enabled: false` 均会被 Chart 拒绝，不会静默回退。
- 准备控制面（单二进制与内置原生记忆引擎）及运行时（`images.runtime`）镜像，并在安装点 values 中填写可由集群拉取的 `repository@sha256:...`。Chart 不执行 Docker build。`images.runtime` 是任务 Pod（Workflow、Agents、Cowork）与开发机共用的镜像，必须固定 digest，且不能与控制面镜像相同。`images.developmentEnvironment` 默认为空，表示开发机复用 `images.runtime`；只有开发机需要单独发布时才填写。Skill 物化镜像默认复用 `images.controlPlane`，所有环境都要求其固定 digest；需要独立镜像时设置 `images.capabilityMaterializer`，其中必须包含可执行的 `/app/fusion-capability-materializer`。不要直接使用默认的 `:local` 标签安装，可配置 `images.pullSecrets`。
- 云环境需要已存在的 S3 兼容服务和 bucket，默认使用明确的 HTTPS 公网 URL、Ingress/负载均衡及 TLS。短期无域名 ACK 验收可显式启用下文的公网 IP 例外；数据库、Collector 与 Gateway 的内部端口不经公网 Service 暴露。

预检示例（选择正确 context）：

```sh
kubectl --context YOUR_CONTEXT get crd sandboxes.agents.x-k8s.io
kubectl --context YOUR_CONTEXT get storageclass
kubectl --context YOUR_CONTEXT get runtimeclass
```

这些只检查对象存在；实际运行时、卷挂载与网络隔离仍需部署后验收。

## 2. 本地安装

本地操作统一从[本地 Kubernetes 部署指南](local.md)开始，按状态选择：

- [已有配置的一键安装/升级](local.md#已有配置一键安装或升级)：复用私密文件、站点配置与已发布镜像。
- [首次安装](local.md#首次安装)：准备前置与密钥，临时启动平台创建组织，再启用 LightRAG 完成安装。
- [部署后验收](local.md#部署后验收)：区分 Helm/Pod 就绪、Sandbox 隔离和真实模型/Knowledge 业务。
- [日常升级与故障定位](local.md#日常升级与故障定位)：保留已有数据；特殊迁移与恢复转到运维 SOP。

统一入口为 `deploy/helm/deploy-local.sh`，接受私密文件、重复的 `-f` 文件和只读 `--check`；本节不重复维护操作步骤。`make deploy-local` 保留单文件配置调用兼容。

记忆启用（`memory.enabled`）、PostgreSQL `fusion_agent_memory` schema 复用与 Secret（`project-memory-master`）配置见 [Agent Memory 运维手册](../../context-kg/technical/operations/agent-memory-runtime.md)。没有原生记忆表的新环境会在控制面启动时自动初始化 `fusion_agent_memory` schema；存量环境升级使用 `fusion-migrate-agent-memory` 执行只读复制迁移。

Chart 默认所有服务、sidecar、初始化容器和初始化 Job 的 limit 至少为 `2 CPU / 4 GiB`；控制面保留 `4 CPU / 5 GiB`，Embedding 保留 `4 CPU / 8 GiB`。requests 保持较小以允许调度超卖，公共初始化预算通过 `initResources` 配置。动态 Sandbox 的资源来自平台 Runtime Catalog，需另行配置；已有安装的 values 覆盖优先于新默认值，升级时须同步原资源覆盖。

## 3. PostgreSQL 自动选择

| 配置 | 结果 |
| --- | --- |
| 外部 host、existingSecret 都空 | 创建 pgvector PostgreSQL StatefulSet、Service、PVC 与两个数据库 |
| `postgresql.external.host` 非空 | 生成外部连接 Secret，不创建内置 PG 资源 |
| `postgresql.external.existingSecret` 非空 | 引用已有连接 Secret，不创建内置 PG 资源或连接 Secret |
| host 和 existingSecret 同时非空 | 拒绝渲染，避免连接来源歧义 |

直接配置外部地址（将密码放在私密文件）：

```yaml
postgresql:
  external:
    host: pg.example.internal  # 只填主机名或 IP，不填 postgres:// 或路径
    port: 5432
    username: fusion
    password: "实际密码"
    database: fusion
    sslmode: require
```

用户名、密码和数据库名会进行 URI 编码。需要两套独立账户、完整 DSN 或额外连接参数时，使用已有 Secret：

```yaml
postgresql:
  external:
    existingSecret: fusion-external-postgres
```

此 Secret 必须位于安装 namespace，包含平台 `database-url`。平台业务库及相应角色由外部 DBA 提前创建。`sslmode: require` 加密连接，需要证书主机校验时采用 `verify-full` 并在镜像/Pod 中准备相应 CA；Chart 不自动创建云 RDS 实例。旧记忆库仅供维护窗口中的一次性文件迁移读取，运行 Pod 不再连接它。

内置实例首次在空卷上创建平台 `fusion` 数据库。旧实例中的 `fusion_memory` 不由 Chart 删除，须先完成独立备份与迁移核对。内置数据库是单实例，账户用于本安装的初始化和业务；外部数据库推荐独立权限账户。PG 镜像主版本及首次初始化数据库名不可随意更改。修改密码 values 不会修改已有 PG 卷中的角色密码，应先执行受控数据库密码轮换再更新连接 Secret。

## 4. 阿里云 ACK / AWS EKS 与其他云

替换安装命令中的环境文件，另提供 `site.yaml` 与私密 values：

```sh
helm upgrade --install fusion deploy/helm/fusion-harness \
  --kube-context YOUR_CONTEXT --namespace fusion --create-namespace \
  -f deploy/helm/environments/aws.yaml \
  -f /secure/site.yaml -f /secure/helm-private.yaml \
  --wait --wait-for-jobs --timeout 15m
# ACK 使用 deploy/helm/environments/aliyun.yaml
```

`helm upgrade` 在安装、升级和回滚后通过 `fusion-runtime-catalog-sync` Hook 同步持久化镜像目录，并等待事务结果。仍指向上次部署摘要的镜像引用推进到本次目标；管理员改成其他摘要的项、资源规格、集群、启停和用户实例保持原值。Hook 保存部署基线，重复执行不增加目录版本；失败会使 Helm 返回失败，诊断保留在同名 Job。不要使用 `--no-hooks` 跳过同步。

首次接管旧安装时，Chart 从当前 Deployment 取得旧镜像；若此前已更新启动参数却遗漏目录，必须显式提供经过核对的旧摘要，不能把新参数当成旧基线：

```yaml
runtimeCatalogSync:
  previousImages:
    runtime: registry.example/fusion-runtime@sha256:此前实际部署摘要
    developmentEnvironment: registry.example/fusion-runtime@sha256:此前开发机目录摘要
```

旧基线无法核实时同步拒绝接管。原来共用一个摘要、现在需要分离 runtime 和 developmentEnvironment，或目标摘要会造成目录重复时，先在管理员镜像目录拆分/合并用途引用，再发布。数据库连接角色需有目录更新及创建 `sandbox_runtime_deployment_images` 内部基线表的权限；Job 复用 PostgreSQL 客户端镜像和正式数据库 Secret，无需浏览器账号。回滚到尚未包含该 Hook 的旧 Chart 不会回滚数据库目录，应通过管理员目录 API 按 `expectedRevision` 显式恢复目标。

发布后同时核对 Hook 成功、受管目录目标和存量开发机的升级计划。目录更新只恢复升级发现，不自动停止或升级用户开发机；实例仍通过正式升级流程保留 PVC 后更新。真实事务回归运行 `python3 deploy/helm/test-runtime-catalog-sync.py`，也纳入 `make test-postgres`；优先使用本地 `FUSION_TEST_DATABASE_URL` 创建隔离测试数据库，否则启动一次性 `postgres:16` 容器，不连接安装点数据库。

`site.yaml` 至少配置：

```yaml
images:
  controlPlane: registry.example/fusion-control-plane@sha256:实际发布摘要
  runtime: registry.example/fusion-runtime@sha256:实际发布摘要
  pullSecrets: [{name: registry-auth}]
publicURL: https://fusion.company.example
capabilityS3:
  existingSecret: fusion-capability-storage
knowledge:
  s3:
    existingSecret: fusion-knowledge-storage
# 根据集群已安装的 Ingress Controller 配置 class/annotations/TLS。
ingress:
  enabled: true
  className: your-ingress-class
  host: fusion.company.example
  tls:
    - hosts: [fusion.company.example]
      secretName: fusion-public-tls
```

不要照抄示例摘要、域名或 ingressClass；这些值需要替换。默认公网流量统一进入 `fusion-http:8080`，控制面负责 Gateway 同源代理。

两份云预设均关闭本地网络回包兼容规则和 insecure Cookie，默认要求 HTTPS。它们不创建集群、CSI、CNI、IAM、Ingress Controller 或云负载均衡。ACK 的 Sandbox 预设使用 `fusion-nas`：先完成 [官方 CSI 与 NAS 前置部署](../prerequisites/aliyun-nas/README.md)，独立 `fusion-aliyun-nas` Chart 创建 NAS StorageClass。其它组件使用延迟绑定的 `alicloud-disk-topology-alltype`，需确认集群实际存在并满足磁盘容量约束。[ACK 动态卷文档](https://help.aliyun.com/en/ack/ack-managed-and-ack-dedicated/user-guide/use-dynamically-provisioned-disk-volumes)

ACK 测试安装点可按 [Server 节点本地卷流程](../prerequisites/aliyun-node-local/README.md)准备静态 PV/PVC，再叠加 `environments/aliyun-node-local.yaml`；Sandbox 继续使用 NAS。各组件 `existingClaim` 只引用已准备的 PVC，不会复制旧数据。面向 20 人轻量云电脑、amd64/ARM64、MCP Gateway 与 Task/Automation 按量弹性的阿里云独立部署目录与模板见 [deploy/aliyun/README.md](../aliyun/README.md)。公网固定带宽包月使用独立 EIP 与私网 CLB，配置和切换步骤见 [公网带宽流程](../prerequisites/aliyun-fixed-bandwidth/README.md)。`service.name` 默认为 `fusion-http`，可为新入口指定独立名称，Ingress 后端随之引用。

### 无域名 ACK 公网 IP 验收

没有域名和 TLS 的短期验收，必须明确开启 `publicAccess.allowInsecureLoadBalancerIP`，且仅能把公网入口设为 `fusion-http` 的 LoadBalancer：

```yaml
publicURL: http://203.0.113.10:8080 # 替换为实际 LoadBalancer IPv4 和端口
publicAccess:
  allowInsecureLoadBalancerIP: true
service:
  type: LoadBalancer
ingress:
  enabled: false
```

该开关只接受 `http://IPv4[:端口]`，拒绝 local 环境、Ingress 和非 LoadBalancer Service；云端镜像 digest、私有镜像拉取凭据、关闭 `insecureCookie` 与 NetworkPolicy 本地兼容规则仍是必需条件。它不是生产 HTTPS 的替代方案。

开启后，控制面不再传递 `-sandbox-gateway-proxy-upstream`，并将 `-sandbox-gateway-url` 指向 ClusterIP 的 `fusion-sandbox-gateway`。因此公网 IP 仅提供控制面和 Console；外部浏览器无法使用 Sandbox Web、IDE 或同源 Sandbox API。Sandbox Gateway 仍是 ClusterIP，这个模式只验证无域名管控面入口，不构成 Sandbox 公网或运行时验收。

### Caddy 自动 TLS edge

在有可公开解析域名、LoadBalancer 的 80/443 入站以及可访问 Let's Encrypt 的出站网络时，可让 Chart 运行单副本 Caddy edge。它复用同名 `fusion-http` Service，因此既有 LoadBalancer 会改为选择 edge Pod：外部 `80 → 8080` 自动跳转 HTTPS，`443 → 8443` 反向代理控制面，既有 `8080 → 8081` 固定跳转到域名 HTTPS。Ingress 必须关闭。

```yaml
publicURL: https://fusion-dev.skymythos.ai
service:
  type: LoadBalancer
ingress:
  enabled: false
sandbox:
  publicGateway: false
edge:
  enabled: true
  host: fusion-dev.skymythos.ai
  image: ghcr.io/skymythos-ai/fusion-deps/caddy:2.11.4-alpine@sha256:98eb57d882ccd5213d1688764db10c1ca2c58a1ca3a6717a3411ad798f7a423a
  persistence:
    storageClass: alicloud-disk-topology-alltype
    size: 20Gi
  # 默认 Let's Encrypt production；验证链路时才改为 staging。
  acmeDirectory: https://acme-v02.api.letsencrypt.org/directory
  # 可选，供 ACME 到期或异常通知使用。
  email: ops@example.com
```

edge 开启时，Chart 要求 `publicURL` 精确为 `https://edge.host`、Caddy 镜像固定 digest、LoadBalancer、禁用 Ingress、关闭无域名 IP 模式，并且 `sandbox.publicGateway: false`。这样控制面使用内部 Sandbox Gateway URL，且不注册同源 Sandbox 代理；HTTPS 不会意外公开 Sandbox Web、IDE 或 API。

Caddy 以 UID/GID `10001` 运行，`/data` 使用带 keep 注解的 20Gi PVC 保存账户和证书，`/config` 与 `/tmp` 为临时卷，Caddyfile 只读；Pod 的只读根文件系统不妨碍续期状态写入 `/data`。其 admin 仅监听 `127.0.0.1:2019`，readiness/liveness 使用独立的 `9090/healthz`，避免首张证书签发前因上游 TLS 状态互相阻塞。Caddyfile 仅配置 ACME issuer，不启用自签名或 on-demand TLS。

该配置使 Caddy 按标准自动 HTTPS 行为申请和续期证书，但不证明真实证书已经签发或未来续期已经发生。目标环境仍须分别验收 DNS、HTTP-01 可达、首次签发、HTTPS 访问，以及重启 edge Pod 后 PVC 中证书仍被复用。

EKS 预设使用管理员预建的 `gp3` StorageClass，面向有 EBS CSI 的 EC2 节点；普通 EBS CSI 与 EKS Auto Mode 的 provisioner 不同，Auto Mode 必须选择对应的 StorageClass。Fargate 不能直接套用此本地块存储及自定义 runtime 预设。[EBS CSI 文档](https://docs.aws.amazon.com/eks/latest/userguide/ebs-csi.html)、[Auto Mode StorageClass](https://docs.aws.amazon.com/eks/latest/userguide/create-storage-class.html)

腾讯云没有专属 Helm preset。TKE 安装从与集群实际 CSI、Ingress、RuntimeClass、镜像仓库和对象存储匹配的 site values 开始；不要复用已退役清单或假定 ACK/EKS 的 StorageClass 名称适用。

## 5. 对象存储和 Knowledge

Control Plane 启动必须有能力资产与 Knowledge 源对象存储配置，即使尚未启用检索。Chart 本地部署 Ministack 并先创建两个 bucket，再启动控制面；云环境关闭 Ministack，使用两个已有 Secret。

| Secret key | Capability Secret | Knowledge Secret |
| --- | --- | --- |
| endpoint | `s3.region.amazonaws.com`，不带 scheme/path | `https://s3.region.amazonaws.com` 根 URL |
| access-key / secret-key | 静态 S3 凭据 | 静态 S3 凭据 |
| bucket | 已创建的能力资产 bucket | 已创建的知识源 bucket |
| region | bucket 所在区域 | bucket 所在区域 |
| secure | `1` 开启 TLS，`0` 关闭 | `true` 开启 TLS，`false` 关闭 |
| prefix | 如 `capabilities` | 当前客户端不消费，可不提供 |

阿里云 OSS 原生 API 不等于此客户端需要的 S3 协议；需提供兼容端点或兼容网关。当前应用使用静态 access key / secret key，Chart 不宣称支持 IRSA/Pod Identity 临时凭据。Ministack 是本地模拟依赖，不能作为云生产对象存储。

LightRAG、Automation 与 Embedding 已纳入同一 Chart。完整交付须启用 LightRAG；可用 [业务组件部署说明](components/README.md) 中的 `components/all.yaml` 同时启用三者，或单独启用 LightRAG 并连接外部 Embedding 网关。Automation 与内置 Embedding 按运行需求选择。真实组织、Workspace、Provider 模型与凭据仍须明确提供。

保留旧的 `knowledge.lightrag` 三元组供现有外部数据面安装兼容使用；它与 `lightrag.enabled: true` 互斥，不能代替本次要求的完整交付验收。外部模型桥接 Token 可用 `knowledge.lightrag.modelBridgeToken` 配置。`controlPlane.extraEnv` 可接入既有 Lark、Automation 例行任务等 Secret，避免重复覆盖 Chart 已生成的变量。

## 6. GreptimeDB 与 OTel

默认路径：Control Plane / Task Sandbox → `fusion-otel-collector:4318` → GreptimeDB OTLP HTTP 接口，控制面通过 `4000` 查询。Chart 包含内容/知识事件表、pipeline、质量队列 PVC、启动初始化和健康探针。初始化器运行幂等 SQL、上传 pipeline 并 dry-run 后，Collector 才启动；未使用会与 `helm --wait` 相互阻塞的安装后 hook。质量事件队列持久化，其他信号仍按已有 Collector 配置使用内存队列。

默认 `observability.captureContent: false`；明确允许采集正文后再开启。内置 GreptimeDB 是持久化 standalone；云上高可用需求应另行部署 GreptimeDB 集群，再配置：

```yaml
observability:
  greptimeDB:
    enabled: false
    queryEndpoint: http://greptime.internal:4000
    database: public
```

当前外部 GreptimeDB 只支持受信网络内的无认证 HTTP(S) 端点；Chart 未实现 Basic Auth、自定义 CA 或客户端证书投影。数据库须已创建；内置默认库为 `public`。`observability.enabled: false` 会同时关闭本 Chart 的遥测组件及控制面 exporter 配置。

## 7. 升级、数据与验收

- 所有新安装均应使用新 namespace 或已完成显式迁移的空 namespace；不使用 `--take-ownership` 直接接管旧 shell 资源。已有环境先按 [命名升级 ADR](../../context-kg/technical/adr/fusion-naming-and-upgrade.md) 完成停写、备份、数据迁移与镜像确认。
- PG / GreptimeDB StatefulSet 卷保留；Ministack / Collector PVC 带 keep 注解。`helm uninstall` 不意味着删除业务数据。重新安装必须复用原密钥与密码；备份私密 values/Secret 以及 PVC，特别是平台 32 字节加密密钥。
- 升级不需要 post-renderer。Chart 用 `lookup` 读取发布命名空间里已有的 PVC。对象已绑定（`status.phase` 为 `Bound`）时，渲染保留它当前的 `spec.volumeName`、`spec.volumeMode`、`spec.storageClassName` 和申请容量，Helm 不会清掉这些不可变字段。`helm template` 和全新安装看不到已绑定 PVC，渲染只使用 Chart values，不写出 `volumeName` 或 `volumeMode`。StatefulSet 的 `volumeClaimTemplates` 仍由控制器创建数据卷，不在这次 lookup 范围内。
- 把 PG 从内置切换到外部仅改变资源和连接配置，不复制数据。先恢复数据和权限再切换；旧 PG PVC 留存供回退。改变 StorageClass、PVC 容量或数据库主版本需单独规划，Helm 不完成磁盘迁移或数据库跨版本升级。
- 对已有 Secret 的内容变更，Helm 无法计算值变化；按维护窗口滚动重启消费者。修改 Chart 管理的密钥也必须先遵守实际密码轮换/加密迁移流程。
- 部署后检查 `helm status`、Pods、PVC、初始化 Job、`/healthz`、`/readyz`，并执行真实登录、创建个人开发机、文件持久化、模型调用及遥测写入/查询。Pod Ready 和表初始化通过不等于这些业务 E2E 成功。

离线验证：

```sh
python3 deploy/helm/test-chart.py
python3 deploy/helm/test-deploy-local.py
python3 deploy/helm/test-pvc-binding.py
helm unittest deploy/helm/fusion-harness
helm lint deploy/helm/fusion-harness -f deploy/helm/fusion-harness/ci/test-values.yaml
helm template fusion deploy/helm/fusion-harness -n chart-test \
  -f deploy/helm/fusion-harness/ci/test-values.yaml
```

`ci/test-values.yaml` 只有公开测试凭据，禁止真实安装。渲染结果包含 Secret，实际私密 values 的模板结果不应输出到共享日志或提交 Git。

HTTP IP 测试模式下，企业公网回调要求的 HTTPS 域名与 TLS 尚未就绪时，保持相应登录或授权能力关闭；管理平台公网地址可记录实际 HTTP 测试入口，`publicURL` 仍用于部署路由。

管理平台和 Webhook 的公网地址在平台首次初始化或管理控制台的连接器目录 → 平台公网地址中统一填写，保存到数据库；修改后各实例下一次读取使用新值，无需重启或重新部署。两项分别为管理平台自身的外部入口（登录授权回调、身份确认和会话等 Console 链接）和外部事件 Webhook 的入口，不能混用。首次初始化可暂留空，之后再补齐；需要 HTTPS 的登录或授权仍按其原有规则校验。旧 `FUSION_PUBLIC_BASE_URL` 只在地址字段尚未初始化时导入数据库，不再作为运行时覆盖值；管理员保存或明确清空后，后续启动不会重新覆盖。Chart 的 `publicURL` 仍用于实际 Ingress 和部署路由，平台设置不会自动修改 DNS、TLS 或代理。

外部事件代理转发到 `fusion-control-plane` Service 的 8081 端口，该端口仅提供事件回调，不提供 Console 和业务 API；Console 与 OAuth 登录使用管理平台地址对应的业务端口。本机 Webhook 默认监听 `127.0.0.1:8081`，可用 `FUSION_WEBHOOK_ADDRESS` 或 `--webhook-address` 修改；Tailscale Funnel 可代理该端口，再将其 HTTPS 地址填入平台的 Webhook 地址。修改任一公网地址后，还需在 GitHub 或登录服务提供方更新已登记的回调 URL，平台不会自动修改外部配置。企业登录中途变更管理平台地址会使旧授权失效，需要重新发起登录；Custom Connector、Tracker 和 MCP 的在途授权仍绑定发起时的回调地址。集群内 Flow 定时任务使用 8081，不依赖公网地址。

## Skill 能力部署门禁

新安装和升级按以下顺序验收：

1. **离线渲染**：执行 `python3 deploy/helm/test-chart.py`（已纳入 `make verify`），覆盖 local/aliyun/aws、默认复用、独立物化镜像、无效 digest 与重复参数。安装点执行 `helm lint` / `helm template`；输出含 Secret，保留在受限位置，不能贴到日志或提交仓库。缺项直接停止安装。
2. **发布前核对**：固定 Chart 快照与镜像摘要，升级复用原 values 和 Secret；比较渲染结果与既有 release，确认只包含本次变更。镜像包必须包含 `/app/fusion-capability-materializer`，不能只检查镜像名。
3. **部署后配置检查**：等待 rollout 后执行下列只读检查，核对 Deployment 与 Ready Pod 中实际生效的镜像和参数。检查失败即部署验收失败。本地 `make deploy-local` 已自动执行此检查；直接使用 Helm 的云端部署需执行下列命令。
4. **业务验收**：使用验收用户通过正式 API 创建或重试含已发布 Skill 的任务，确认能力冻结、任务专属 Token 下载授权、物化 initContainer 成功退出、Runner 启动。Pod Ready 或配置检查通过均不代替业务验收；记录 Task ID 和终止结果，外部依赖失败独立报告。

```sh
deploy/tools/check-capability-materializer-deployment.sh --context YOUR_CONTEXT --namespace fusion
```

任务专属下载 Token 由控制面签发，不由安装者手填，禁止写入 Helm values。`controlPlane.extraArgs` 不得重复传入物化镜像参数，统一使用 `images.capabilityMaterializer`；未填写时按已发布的控制面镜像继承，不继承 `images.runtime`。`controlPlane.extraArgs` 不得覆盖 `runner-image`，统一使用 `images.runtime`。配置检查证明部署接线，真实含 Skill 任务证明业务链路。

## Fusion Bot 内嵌前端预览

可信本人项目预览常开，使用 `publicURL` 对应 Console 同源路径，无需新增域名、DNS 或通配证书。默认直接登记开发服务端口，由平台自动适配预览路径及 HTML/CSS 资源、API 和长连接，不要求手工设置 Vite `base` 或静态站点的 strip-base；依赖 `location.pathname` 匹配的客户端路由仍需支持子路径。开发机镜像须包含 `projectPreviewPathV1` Runner 能力；Console 显示升级提示时先替换开发机运行时，再登记端口。Ingress 必须允许 WebSocket Upgrade，超时须覆盖开发会话。

项目脚本与 Console 同源，具有同源访问能力，只用于可信本人代码；iframe 不是恶意项目隔离边界。

授权默认 30 分钟，注销、撤销、权限变化或开发机 generation 变化会终止预览；长连接最多 30 秒复验一次。授权表位于控制面内存，重启需重新登记；多副本需会话粘滞或另行实现共享授权。镜像构建与本地验收不代表线上已启用，发布时分别更新控制面、Console 和个人开发机镜像。

## 镜像来源

代码合入 main 后，`.github/workflows/images.yml` 构建并推送三个镜像：工具链、控制面和运行时。运行摘要和 `images.yaml` 工件给出 `controlPlane` 和 `runtime` 的 digest。把这两个值复制到安装点 values 即可。工具链镜像只是运行时镜像的基础层，不进入 Helm。
