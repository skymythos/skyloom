# Technical

* [可选 MaaS 部署、统一登录与成员凭据托管](maas-platform-integration.md) - ai-gateway 独立部署、OIDC 统一登录、受限管理 API 与成员凭据对账；源码与联合验收分仓维护。

* [SkyBot 同会话消息引用](chat-message-reference.md) - 同会话来源快照、草稿归属与执行输入合同。

* [Projects 持续输入、协调与进展监督](projects-coordination-runtime.md) - 主会话输入与来源、独立停止、代码 worktree 与 PR/MR 交付、工作串行追加及进展监督；新增能力未部署。

* [上下文观测与 OTel 可观测的端到端集成设计](context-observation-otel-integration.md) - 草案：统一 ContextReport、装配算法、埋点补齐、接口与 Console 接入；P0 前端切片已落地为执行详情 Tab；P1 已补 ACP ModelCallID、内容 span 关联与服务端 `task-context` 聚合/分页、真实压缩事件已实施；SkyBot Inspector、文件活动与 Agent 使用聚合已实施；真实后端联调未实施。

* [开发规范](standards/) - 按任务读取开发经验、Console 工程与验收、Git 交付要求。

* [Lark 官方 CLI 与用户授权接入](lark-cli-integration-design.md) - 固定官方 CLI/Skills、当前用户短租约、凭据刷新与原群受众；三项自实现只读 MCP 已退役。

* [Mem0 记忆运行合同](memory-runtime-contract.md) - 原生提取与检索、PostgreSQL 存储、当前授权和实际执行快照。

* [IM 群调研任务与报告交付设计合同](im-group-work-report-delivery-contracts.md) - 共享群、Work、原生文档与固定文本报告边界；新渠道接入开发中，真实租户阅读与交付待验收。

* [系统架构与技术决策地图](architecture-overview.md) - 描述 Console、Control Plane、Runner、Provider、LightRAG 与持久化边界。
* [Architecture Decisions](adr/) - 长期架构与技术决策。
* [Agent Sandbox 与 gVisor 调研](agent-sandbox-gvisor-research.md) - 记录 Agent Sandbox、共享 workload 与 gVisor 的调研和实证。
* [AI Memory 分层与 LightRAG 边界](ai-memory-layering-and-lightrag-research.md) - 区分 Task Working Memory、Personal Memory、Project Knowledge 与数据面职责。
* [Langfuse 成本估算研究](langfuse-cost-estimation-research.md) - 研究 Langfuse 成本内核及 Fusion 最小复刻边界。
* [Langfuse Traces 与 Metrics 复刻调研](langfuse-traces-metrics-replication-research.md) - 核对 Langfuse Observability 能力、许可与 Fusion 复用边界。
* [Knowledge 富 Markdown 编辑器选型](markdown-rich-editor-selection.md) - 记录 Plate、Monaco、Streamdown 与 Markdown 无损持久化边界。
* [Technical research](research/) - 基于官方资料沉淀的可复核技术选型研究。
* [Agent 平台可观测性 GreptimeDB 重构](observability-greptimedb-redesign.md) - 规定 GreptimeDB 默认存储、受治理内容表与 Workspace 级可观测性信息架构。
* [Operations](operations/) - 当前可执行的部署、验收、排障与回滚手册。

* [技术提案](proposals/) - 保留技术方案与历史取舍。

* [Projects 协调、召回与进展监督](projects-coordination-runtime.md) - 主会话工具边界、有界召回与持久监督回执。
* [原生 Harness 统一接入](native-harness-unification.md) - 共享目录、消费方端口和运行时兼容边界。
