# 阿里云 ACK 部署方案（amd64 / 华为云 SWR 私有仓库 / 20人轻量云电脑 / 单 ALB Gateway）

本目录是面向阿里云 ACK 的独立交付套件，按 **20 人轻量云电脑（`companion-slim`）+ 全必选组件单副本（含 `mcp-gateway`、LightRAG、Task Flow & Automation 标准 E2B）+ `linux/amd64` 节点池（脚本支持 `--arch amd64|arm64`）+ 数据盘挂载 + NAS/NFS 低成本存储 + 包年包月与按量弹性混部 + 单实例 `ALB Gateway` + 华为云 SWR 北京四私有仓库** 组织所有 Helm values 模板与部署脚本。

## 1. 镜像仓库架构（华为云 SWR 私有仓库 + 两级路径约束 + `pullSecrets`）

- **镜像组织地址**：`swr.cn-north-4.myhuaweicloud.com/skymythos-zh`（全量仓库默认私有，未认证访问返回 `401`）。
- **两级路径约束**：仅使用单段仓库名（`swr.cn-north-4.myhuaweicloud.com/skymythos-zh/<repo>`，禁止多级斜杠）。
- **集群拉取凭据（`fusion-swr-pull`）**：因华为云 SWR 为跨云私有仓库，须在 `fusion`、`sandbox-system` 与 `agent-sandbox-system` 三个命名空间预先创建同名 Docker Registry Secret（示例使用占位符，不要提交真实口令）：

```sh
for ns in fusion sandbox-system agent-sandbox-system; do
  kubectl --context YOUR_ACK_CONTEXT create namespace "$ns" --dry-run=client -o yaml | kubectl --context YOUR_ACK_CONTEXT apply -f -
  kubectl --context YOUR_ACK_CONTEXT -n "$ns" create secret docker-registry fusion-swr-pull \
    --docker-server=swr.cn-north-4.myhuaweicloud.com \
    --docker-username=YOUR_SWR_USERNAME \
    --docker-password=YOUR_SWR_LOGIN_SECRET \
    --dry-run=client -o yaml | kubectl --context YOUR_ACK_CONTEXT apply -f -
done
```

## 2. 公网入口设计（单实例 `ALB Gateway` + 0 业务 CLB）

集群对外只需要 **1 个公网入口**（1 个阿里云七层 `ALB` 实例 + 绑定的包年包月固定带宽 EIP），**不申请任何业务四层 CLB，也不运行 `fusion-edge` 或 `ack-ingress-nginx` Pod**：

- **全集群只建 1 个 `Gateway`**：通过 ACK 官方组件 **`alb-ingress-controller`**（`gatewayClassName: alb`）部署 [alb-gateway.example.yaml](alb-gateway.example.yaml)，绑定你预先购买的包年包月 EIP（`AlbInstance.spec.config.zoneMappings[].allocationId`）。
- **只开放 `80` / `443` 两个标准监听端口**：所有业务 `Service` 保持 `ClusterIP`。Console 登录与 API、同源代理的个人云电脑 WebTerminal / IDE / 前端预览全部通过 `HTTPRoute` 走主域名 `443` 转发到 `fusion-http:8080`；如需对外部平台暴露 `8081` Webhook，开启 `httpRoute.webhook.enabled: true` 即可继续复用同一个 `fusion-alb-gateway` 的 `443` 端口。
- **底座注意事项**：在 ACK 控制台启用 **Terway `NetworkPolicy`**（确保 `disable_network_policy` 为 `false`）；不额外安装 `ack-ingress-nginx`。

## 3. 节点池与数据盘规划

| 节点池 | 推荐机型与计费 | 磁盘配置（重点） | 承载负载 |
| --- | --- | --- | --- |
| **常驻包年包月池** | 2 台 **`8C 32G`** `amd64` ECS（如当前集群 `ecs.u2a-c1m4.2xlarge`），预装 `gvisor` (`runsc`) 与 `NetworkPolicy` CNI | 系统盘 `40~60 GiB`；每台挂载 **`250~300 GiB` ESSD 数据盘**，建池时勾选 **「容器和镜像数据盘挂载」**（挂载 `/var/lib/containerd` 与 `/var/lib/kubelet`）。若同时开启 `values-server-node-local.yaml`，数据盘建议 **`400 GiB`** | 全部单副本平台组件（Control Plane、`mcp-gateway`、LightRAG、PG、GreptimeDB + OTel、OpenKruise E2B 单副本套件）+ 20 台轻量云电脑（单台 `250m/768Mi`，上限 `1C/2Gi`，默认 30 分钟空闲休眠） |
| **弹性按量池（可选）** | 1~N 台按量付费 `amd64` ECS（Cluster Autoscaler 最小节点数设为 `0`），标签 `fusion.io/node-pool=elastic-e2b`，污点 `fusion.io/workload=elastic-e2b:NoSchedule` | 系统盘 `40~60 GiB` + 数据盘 `120~200 GiB`（挂载容器运行时） | 叠加 [values-elastic-e2b.yaml](values-elastic-e2b.yaml) 后，Task Flow 与 Automation 并发 E2B 沙箱自动弹到按量节点，空闲缩容至 0 |

## 4. 模板与脚本清单

| 文件 | 职责 | 说明 |
| --- | --- | --- |
| [alb-gateway.example.yaml](alb-gateway.example.yaml) | 单实例 ALB Gateway | 定义唯一 `AlbInstance`（绑包月 EIP）与 `Gateway`（仅监听 `80`/`443`） |
| [values-base.yaml](values-base.yaml) | 阿里云全必选底座 | `environment: aliyun`、`gvisor`、`fusion-nas`、开启 `httpRoute` 与 `mcp-gateway`、开启 `managedAgents.e2b` + `warmPools`、启用 LightRAG 与可观测、默认固定华为云 SWR `amd64` `@sha256` 镜像与 `fusion-swr-pull`、所有 Service 保持 `ClusterIP` |
| [values-bootstrap.yaml](values-bootstrap.yaml) | 可选临时覆盖 | 关闭 `lightrag.required/enabled`，仅在临时跳过知识库或排障时叠加使用 |
| [values-ip-access.yaml](values-ip-access.yaml) | 无域名公网 IP 覆盖 | 开启 `allowInsecureLoadBalancerIP: true`，将 `fusion-http:8080` 切为 ACK `LoadBalancer` 并关闭 `httpRoute`/`ingress`（支持切换内置 `embedding.enabled: true`） |
| [values-nfs-csi.yaml](values-nfs-csi.yaml) | 极低成本 NFS 覆盖 | 将个人云电脑 PVC 从商业 `fusion-nas` 切换为自建 `fusion-nfs`（标准 `nfs.csi.k8s.io`） |
| [values-server-node-local.yaml](values-server-node-local.yaml) | Server 本地卷覆盖 | 复用包年包月节点 ESSD 数据盘承接 PG/GreptimeDB/LightRAG/OTel PVC（配合 [fusion-node-local](../helm/fusion-node-local/Chart.yaml)） |
| [values-elastic-e2b.yaml](values-elastic-e2b.yaml) | Task/Automation 按量覆盖 | 将 E2B 沙箱定向到带污点的按量弹性节点池，并将热备 `taskReplicas`/`agentsReplicas` 设为 `0` |
| [site.example.yaml](site.example.yaml) | 站点配置模板 | 复制到仓库外私密目录后填写域名与外部/内置 Embedding（单组织 `lightrag.orgId`、镜像与 `pullSecrets` 已内置于 `values-base.yaml`） |
| [build-arm64-images.sh](build-arm64-images.sh) | 构建推送应用镜像 | 默认 `linux/amd64`（支持 `--arch arm64`），推送华为云 SWR 并输出锁定 `@sha256` digest 的 values |
| [sync-thirdparty-acr.sh](sync-thirdparty-acr.sh) | 同步第三方基础镜像 | 默认 `linux/amd64`（支持 `--arch arm64`），按精确平台摘要将 PG/GreptimeDB/OTel/OpenKruise/AgentSandbox 同步至 SWR |
| [install-agent-sandbox-acr.sh](install-agent-sandbox-acr.sh) | 安装个人云电脑控制器 | 安装 `agent-sandbox` v0.5.4，注入 SWR 镜像、`amd64`（支持 `--arch arm64`）调度与 `fusion-swr-pull` 凭据（跳过 Kind 专用网策） |
| [ensure-swr-pull-secret.sh](ensure-swr-pull-secret.sh) | 同步私有 SWR 拉取凭据 | 从本机 Docker Credential Store 或环境变量提取单域名凭据，幂等写入 `kube-system` / `fusion` / `sandbox-system` / `agent-sandbox-system` 的 `fusion-swr-pull` |
| [install-gvisor-ack.sh](install-gvisor-ack.sh) | 节点安装 gVisor (`runsc`) | 将校验后的 gVisor `20260803.0` 打包推送 SWR 私有镜像，通过 `DaemonSet` 注册 `containerd` `runsc`、创建 `RuntimeClass/gvisor` 并做逐节点容器运行时实证 |
| [install-openkruise-single.sh](install-openkruise-single.sh) | 安装 E2B 控制器 | 以单副本 + 轻量 Requests + `amd64`（支持 `--arch arm64`）+ SWR 镜像 + `fusion-swr-pull` 安装 OpenKruise Agents |

## 5. 构建/同步 SWR 镜像与前置安装

1. **按需重新构建应用镜像 + 同步第三方镜像（默认 `linux/amd64`，加 `--arch arm64` 可切换 ARM64）**：

```sh
./deploy/aliyun/build-arm64-images.sh \
  --arch amd64 \
  --cache registry \
  --with-lightrag \
  --values-file /secure/dir/images-amd64.yaml

./deploy/aliyun/sync-thirdparty-acr.sh \
  --arch amd64 \
  --values-file /secure/dir/thirdparty-amd64.yaml
```

> 注：[values-base.yaml](values-base.yaml) 已预先固定好当前基线的华为云 SWR `linux/amd64` `@sha256` 镜像摘要；仅当源码升级需要更新镜像或切换到 `arm64` 时，才需重跑上述脚本并用生成的 values 覆盖。

2. **创建 SWR 拉取凭据、为节点启用 gVisor、安装前置组件并创建唯一 ALB Gateway**：

```sh
# 1) 同步私有 SWR 拉取凭据到 kube-system / fusion / sandbox-system / agent-sandbox-system
./deploy/aliyun/ensure-swr-pull-secret.sh --kube-context YOUR_ACK_CONTEXT

# 2) 在节点安装 gVisor (20260803.0)、注册 containerd runsc 并创建 RuntimeClass/gvisor（含逐节点 ctr 运行时实证）
./deploy/aliyun/install-gvisor-ack.sh --kube-context YOUR_ACK_CONTEXT --arch amd64 --pull-secret fusion-swr-pull

# 3) 安装 Agent Sandbox Controller（个人云电脑）与 OpenKruise Agents 单副本（E2B）
./deploy/aliyun/install-agent-sandbox-acr.sh \
  --kube-context YOUR_ACK_CONTEXT --runtime-class gvisor --arch amd64 --pull-secret fusion-swr-pull
./deploy/aliyun/install-openkruise-single.sh \
  --kube-context YOUR_ACK_CONTEXT --version 0.6.0 --e2b-domain e2b.local --arch amd64 --pull-secret fusion-swr-pull

# 4) 验证节点 gVisor + Agent Sandbox 端到端冒烟
FUSION_KUBE_CONTEXT=YOUR_ACK_CONTEXT FUSION_SANDBOX_RUNTIME_CLASS=gvisor \
  ./deploy/prerequisites/agent-sandbox/smoke-runtime.sh

# 5) 在目标命名空间准备 TLS Secret `fusion-public-tls` 后创建唯一 ALB Gateway
kubectl --context YOUR_ACK_CONTEXT apply -f /secure/dir/alb-gateway.yaml
```

## 6. Secret 契约与一步到位安装

在目标命名空间（如 `fusion`）预先创建 `fusion-swr-pull`、`fusion-public-tls`、`fusion-capability-s3`、`fusion-knowledge-s3`、`fusion-memory-auth`、`fusion-mcp-gateway`、`fusion-e2b-credentials`、`fusion-lightrag-auth`，并运行 `python3 deploy/helm/prepare-values.py /secure/dir/helm-private.yaml` 生成私密配置后执行（`values-base.yaml` 已预设单组织 `lightrag.orgId: 00000000-0000-4000-8000-000000000001`，无需先做两阶段 bootstrap；无域名时追加 `-f deploy/aliyun/values-ip-access.yaml`，使用内置 CPU Embedding 时在 `site.yaml` 开启 `embedding.enabled=true` 与 `lightrag.embedding.useBuiltin=true`）：

```sh
NS=fusion
SITE=/secure/dir
helm upgrade --install fusion deploy/helm/fusion-harness -n "$NS" --create-namespace \
  -f deploy/aliyun/values-base.yaml \
  -f "$SITE/site.yaml" \
  -f "$SITE/helm-private.yaml" \
  --wait --wait-for-jobs --timeout 30m
```

## 7. 离线回归

```sh
./deploy/aliyun/build-arm64-images_test.sh
./deploy/aliyun/install-openkruise-single_test.sh
./deploy/aliyun/sync-thirdparty-acr_test.sh
python3 deploy/helm/test-aliyun-suite.py
```
