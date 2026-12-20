# Fusion-Harness 部署入口

按部署与运维任务选择入口：

- **本地安装与升级**：已有 Kubernetes 集群时，从[本地 Kubernetes 部署指南](helm/local.md)开始；它覆盖配置准备、首次初始化、验收和故障导航。
- **云端部署与 Chart 参考**：查看[Helm 部署说明](helm/README.md)，其中包含通用安装配置及阿里云 ACK、AWS EKS 环境预设；阿里云 ACK（amd64/ARM64、20人轻量云电脑、成本分层）独立套件见 [deploy/aliyun/](aliyun/README.md)。
- **客户自有 EKS 交付**：使用 [Fusion Harness 部署实施与验收白皮书](../context-kg/technical/operations/aws-eks-byoc-deployment-sop.md)准备环境、执行首次安装与升级、逐项留证并完成签收。
- **运维排障**：按[运维手册索引](../context-kg/technical/operations/index.md)查找数据迁移、备份恢复与故障处置 SOP。

新的 Kubernetes 安装统一使用 [Helm Chart](helm/README.md)：

| 环境 | 配置文件 | 持久存储与依赖 |
| --- | --- | --- |
| 本地 Kubernetes | [local.yaml](helm/environments/local.yaml) | local-path，内置 PostgreSQL、GreptimeDB、Ministack |
| 阿里云 ACK | [aliyun.yaml](helm/environments/aliyun.yaml) | Sandbox 使用 NAS；其它组件使用云盘；可选叠加 [Server 节点本地卷](prerequisites/aliyun-node-local/README.md)；PG 自动内置或连接外部 |
| AWS EKS | [aws.yaml](helm/environments/aws.yaml) | EBS CSI gp3；PG 自动内置或连接 RDS；外部 S3 |

[Chart 默认值](helm/fusion-harness/values.yaml) 包含全部配置入口。填写 `postgresql.external.host` 或 `postgresql.external.existingSecret` 后不会部署内置 PG；两者都空时部署带 PVC 的 PG。GreptimeDB 与 OTel Collector 默认一起部署。完整 Fusion 交付必须启用 LightRAG；Automation 与内置 Embedding 按需配置，详见[业务组件 Helm 说明](helm/components/README.md)。Cowork 不是独立新增服务。

## 现有目录职责

- `helm/`：唯一应用安装入口，包含三环境 Chart、[本地部署指南](helm/local.md)、私密 values 工具、`deploy-local.sh` 与离线验证。
- `images/`：本地镜像构建和镜像合同检查；`build-local.sh` 只构建本地镜像，不安装到集群。
- `prerequisites/`：Chart 之外的 Agent Sandbox Controller、节点 Runtime 和网络策略执行器安装，以及 OrbStack Gateway 接入示例。
- `tools/`：Cowork CronJob 渲染、旧部署探测和受限的旧 Docker PostgreSQL 维护工具。
- `tests/`：离线/真实 smoke、Embedding 与 Cowork 工具测试和 Knowledge 验收矩阵。
- `observability/`：历史独立观测清单与排障资产。新安装由 Chart 管理 GreptimeDB 和 OTel；不要对同一安装重复 apply 这些资源。
- `local-agent-ide/`、`local-e2e/`：本地开发与验收辅助资产。

存量集群不能用 `--take-ownership` 直接接管。接入 Helm 前，遵守 [命名与升级 ADR](../context-kg/technical/adr/fusion-naming-and-upgrade.md)，完成停写、备份、数据迁移和资源所有权切换；腾讯云目前没有专属 preset，可从通用 Chart 自定义 site values。此整理没有改动现有集群。

阿里云安装前先完成 [NAS 与官方 CSI 前置部署](prerequisites/aliyun-nas/README.md)，再安装应用 Chart。
