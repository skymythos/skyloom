# Operations

* [Fusion Harness 部署实施与验收白皮书](aws-eks-byoc-deployment-sop.md) - 客户自有 EKS 的部署职责、逐步实施和通过条件、业务签收、升级与数据恢复。

* [OpenKruise Agents 与标准 E2B 部署运维](openkruise-agents-e2b-deployment.md) - OpenKruise Agents 前置安装、Helm `managedAgents.e2b` 与 `SandboxSet` 预热池配置、故障排查与安全回滚。

* [原生 Agent 知识库写入与确认等待排障](agent-knowledge-write-troubleshooting.md) - 区分 Pi 五分钟超时、待确认屏障、Embedding 凭据来源及真实 Knowledge 创建与保存状态。

* [ACK 测试环境存储与公网带宽优化](aliyun-cost-optimization.md) - Server 节点本地卷迁移、Sandbox NAS 保留与独立 EIP 固定带宽包月入口。

* [IM 角色 Bot 渠道接入与验收](im-provider-connections.md) - Slack Events API、企微智能机器人和钉钉 Stream 的凭据、覆盖、工作选择与回执边界；真实租户未验收。

* [Agent Memory PostgreSQL 运行手册](agent-memory-runtime.md) - 原生记忆开关、project-memory-master Secret、fusion_agent_memory schema 初始化与策略 B 存量迁移边界。
* [Agent Bot 真实 Gateway Smoke](agent-bot-smoke.md) - 使用加密平台模型配置验证 Agent Bot、Gateway 与 Provider Responses 链路，并提供脱敏故障分层。
* [Embedding Runtime 交付与完整验收](embedding-runtime-delivery.md) - 随 Fusion 交付真实 Embedding Runtime，并验证 Gateway、LightRAG 索引和 Task Recall 链路。
* [Minikube 服务部署 SOP](local-minikube-service-deployment-sop.md) - 当前本地测试环境 minikube-ubuntu、标准 PVC/NFS CSI、外部 S3、Gateway 域名与迁移验收。
* [OrbStack 服务部署 SOP](local-orbstack-service-deployment-sop.md) - 原 OrbStack 安装点的 GHCR 私有镜像、凭据、清理与恢复；当前本地测试默认入口见 Minikube SOP。
