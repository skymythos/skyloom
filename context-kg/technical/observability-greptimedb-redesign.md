---
type: Architecture Decision
title: Agent 平台可观测性 GreptimeDB 重构
description: 规定 GreptimeDB 默认可观测性存储、受治理的会话内容表与 Workspace 级产品信息架构。
tags:
- observability
- greptimedb
- opentelemetry
- agent-platform
status: stable
links:
- task-agent-observability
- community-observability-default-delivery
updated: 2026-09-29
---

# Agent Platform Observability — GreptimeDB Redesign

> 2026-09-29：本文继续保留 GreptimeDB 存储决策和历史验收。当前产品层级、术语、费用与实施合同以 [Fusion 可观测性完整技术方案](adr/task-agent-observability.md) 为准；下文旧 Session 入口和“Eino 未透传 cache-write”描述属于历史状态，后者已在当前工作区费用工具包接入时修复。历史本地集群状态未在本轮重验。

## Decision

Use GreptimeDB as the default OTLP storage backend for the Agent platform. Keep Prompt/Response content in a dedicated, pre-created table and keep trace metadata in the native trace table. Do not place raw content in span attributes.

The current content source is `session_transcript`: ACP user and assistant message events. It is intentionally not named `model_request` or `model_response`, because those events do not contain the provider's complete system prompt, context history, tool protocol or request envelope. Exact model I/O requires a later capture point at the model gateway boundary.

## GreptimeDB versus ClickHouse

| Concern | GreptimeDB | ClickHouse |
|---|---|---|
| OTLP metrics, logs and traces | Native, one backend and one query surface | Strong Collector exporter, but separate schemas and more operation work |
| Prompt/Response text | Good with a typed custom log pipeline and a dedicated table | Good with JSON/wide tables and mature analytical SQL |
| Cross-Run ad hoc OLAP | Adequate for the first product slice | Stronger for complex joins, materialized views and broad BI |
| PromQL/time-series path | Native fit | Requires a different query model or an additional compatibility layer |
| Per-Run content deletion | Works only when the content table is explicitly non-append | More flexible mutations, though asynchronous delete semantics still need care |
| Current Fusion integration cost | Lower: existing Greptime trace adapter and one unified deployment | Higher: content schema, projections and operational lifecycle need more work |

GreptimeDB wins for the current need: a unified Agent observability product with first-class time-series data and governed transcript content. ClickHouse remains a sensible future analytics sink if cross-Run product analysis becomes the dominant workload.

## Product information architecture

The Console exposes one Workspace-level Observe area with three application scopes. They share Run identity and navigation, but not a forced common dashboard.

| Scope | Primary questions | First metrics |
|---|---|---|
| Development machine | Is my machine ready, what was allocated, is it within quota? | ready/failed count, allocated CPU/memory/storage, quota; historical utilization is explicitly unavailable until collected at the machine boundary |
| Workflow | Did the flow finish, where is it slow or failing, what did the Agent consume? | success rate, end-to-end P95, Run/Turn/Tool volume, tokens, Stage/attempt trace |
| Serverless Agent Bot | Are calls accepted and completed quickly, what is the execution cost? | invocation volume, linked Run success, acceptance latency, tokens; TTFT/cold start/concurrency remain explicit data gaps |

Each Run links to its Trace and a separate Prompt/Response tab. Opening a Run does not fetch content. Opening the content tab performs an explicit owner/admin request.

## Storage contracts

- `opentelemetry_traces`: append-only execution evidence, 7-day TTL.
- OTLP metric tables: aggregate counters/histograms, 30-day TTL.
- `fusion_observation_content_v1`: non-append typed transcript rows, 7-day TTL, immediate task-scoped purge.
- PostgreSQL Observability Run index: 90-day searchable index and purge tombstone; no raw content.

Content rows are keyed by Workspace, Run, Task and event sequence so retries remain idempotent. Other high-cardinality IDs such as trace, span and workload IDs remain fields/skipping indexes instead of expanding the primary key. Raw body text has no full-text index in the initial release.

## Follow-up capture gaps

1. Add exact request/response capture at the model gateway if provider-payload debugging is required.
2. Add machine-local resource telemetry; never substitute Kubernetes node utilization for development-machine utilization.
3. Add Serverless invocation completion, TTFT, cold-start and concurrency instrumentation at the invocation boundary.
4. 正文读取先同步写入 PostgreSQL 审计；审计失败时拒绝读取。生产采集仍由 `FUSION_OBSERVABILITY_CAPTURE_CONTENT=true` 显式开启。

## 2026-09-13 执行入口与查询投影补齐

当前本地 `fusion` Namespace 使用 GreptimeDB。早期 Victoria 本地验收记录属于历史部署，不能据此推断当前后端；Helm `deploy/helm/environments/local.yaml` 与实时 Collector 配置是本次环境证据。

- 智能规划在 Sandbox 创建之前执行，需要 Control Plane 自己产生关联 Workspace/Task 的遥测。Runner 采集无法覆盖此阶段，普通 HTTP Span 也不能替代规划的用量和错误证据。
- 个人开发机原生 Agent 的每个 Turn 对应一个 `development_machine` Run，`workloadId` 关联 Conversation；现有 `taskId` 字段仅作为兼容执行关联键承载 Turn ID，不表示存在 Workflow Task。详情返回 Agent 会话，不能生成 `/tasks/<turnId>` 链接。
- 开发机执行记录沿用个人会话的 owner-only 边界，Workspace 成员或管理员身份本身不授予读取其他人的开发机 Run/内容权限。列表、详情、兼容 Task 查询和清除均需要一致校验。
- ACP 桥接只导出状态、时间、稳定关联、工具计数和明确的 Token Usage；上下文窗口 `used/size` 不作为计费用量。Prompt、回复、工具标题中包含的命令和参数不进入 Span 属性。
- PostgreSQL 索引持久化执行生命周期；部分 Trace 到达时不得清空已保存的失败状态、结束时间或耗时。缺少完整生命周期的聚合保留 `partial` 并继续刷新，不能提前缓存为“完整”。
- 缺少遥测的数字显示未知；已收到的部分统计可展示，但必须保留数据完整性提示。执行状态、数据状态与来源删除是独立事实。

本次历史诊断中，GreptimeDB 持续接收 Control Plane HTTP Span，但最新 Workflow 在智能规划失败，未进入 Runner；开发机 ACP 事件尚未接入 Run 索引。新增采集覆盖之后的执行，不会自动恢复旧 Trace。没有持久来源的规划用量不能补造；既有开发机会话如需恢复索引，必须单独从有权访问的持久 Turn/事件作有界、幂等回填，并继续标明没有原始 Trace。

实现入口：`internal/workflow/planner/planning_telemetry.go`、`internal/workspaceagent/development_session.go`、`libraries/telemetry/planning.go`、`internal/task/orchestration/observability_projection.go`。受控模型测试、真实 Collector/GreptimeDB 往返、生产前端预览与实际发布分别验收，结果见 [任务记录](/tasks/todo.md)。

## 2026-09-13 执行入口与查询投影补齐

当前本地 `fusion` Namespace 使用 GreptimeDB。早期 Victoria 本地验收记录属于历史部署，不能据此推断当前后端；Helm `deploy/helm/environments/local.yaml` 与实时 Collector 配置是本次环境证据。

- 智能规划在 Sandbox 创建之前执行，需要 Control Plane 自己产生关联 Workspace/Task 的遥测。Runner 采集无法覆盖此阶段，普通 HTTP Span 也不能替代规划的用量和错误证据。
- 个人开发机原生 Agent 的每个 Turn 对应一个 `development_machine` Run，`workloadId` 关联 Conversation；现有 `taskId` 字段仅作为兼容执行关联键承载 Turn ID，不表示存在 Workflow Task。详情返回 Agent 会话，不能生成 `/tasks/<turnId>` 链接。
- 开发机执行记录沿用个人会话的 owner-only 边界，Workspace 成员或管理员身份本身不授予读取其他人的开发机 Run/内容权限。列表、详情、兼容 Task 查询和清除均需要一致校验。
- ACP 桥接只导出状态、时间、稳定关联、工具计数和明确的 Token Usage；上下文窗口 `used/size` 不作为计费用量。Prompt、回复、工具标题中包含的命令和参数不进入 Span 属性。
- PostgreSQL 索引持久化执行生命周期；部分 Trace 到达时不得清空已保存的失败状态、结束时间或耗时。缺少完整生命周期的聚合保留 `partial` 并继续刷新，不能提前缓存为“完整”。
- 缺少遥测的数字显示未知；已收到的部分统计可展示，但必须保留数据完整性提示。执行状态、数据状态与来源删除是独立事实。

本次历史诊断中，GreptimeDB 持续接收 Control Plane HTTP Span，但最新 Workflow 在智能规划失败，未进入 Runner；开发机 ACP 事件尚未接入 Run 索引。新增采集覆盖之后的执行，不会自动恢复旧 Trace。没有持久来源的规划用量不能补造；既有开发机会话如需恢复索引，必须单独从有权访问的持久 Turn/事件作有界、幂等回填，并继续标明没有原始 Trace。

实现入口：`internal/workflow/planner/planning_telemetry.go`、`internal/workspaceagent/development_session.go`、`libraries/telemetry/planning.go`、`internal/task/orchestration/observability_projection.go`。受控模型测试、真实 Collector/GreptimeDB 往返、生产前端预览与实际发布分别验收，结果见 [任务记录](/tasks/todo.md)。

## Primary references

- [GreptimeDB OTLP mapping and custom log pipeline input](https://docs.greptime.com/user-guide/ingest-data/for-observability/opentelemetry/)
- [GreptimeDB pipeline management](https://docs.greptime.com/user-guide/logs/manage-pipelines/)
- [GreptimeDB table options: TTL, append mode and merge mode](https://docs.greptime.com/reference/sql/create/)
- [ClickHouse OpenTelemetry integration and observability schema guidance](https://clickhouse.com/docs/use-cases/observability/build-your-own/integrating-opentelemetry)
- [OpenTelemetry Collector ClickHouse exporter](https://github.com/open-telemetry/opentelemetry-collector-contrib/tree/main/exporter/clickhouseexporter)


## 2026-09-13 用户确认的完整观测交互

正式 Console 复用原有 ProductShell 与共享交互原语，增加 Workspace 活动日历、时段热力、模型成本、Session 列表与详情、采集状态，以及 Run 内的叶子 Span 热力与 Span Inspector。Workflow 热力按执行相对时间定位调用，Session 热力以持久 Conversation ID 对应的 Turn 为行；热力单元可下钻，父 Span 不重复计量。当前状态页只展示真实后端证据，不提供没有持久化接口的策略保存。

Session 同时覆盖开发机原生 Turn 与普通 AgentBot 对话 Turn，均按持久 Conversation 归属和当前所有者过滤。Workflow 在执行终态后有界重试刷新明细聚合，普通 AgentBot 与开发机直接持久化终态累计，首次打开总览不依赖逐个访问 Run。

Workspace 查询在 PostgreSQL 内完成 owner、时间、scope、model、status 过滤和分页；窗口最大 90 天。时区只决定热力桶的自然日边界。执行聚合与 GreptimeDB 明细健康是不同证据：总览读取 Run 索引不会自动证明 Trace 已采集。`usageKnown`、`costKnown` 区分未知和已知零；价格由执行时冻结快照估算，provider 明确报告的 USD 费用优先。

Runtime observer 为模型与工具产生逐调用事件，远程 AgentBot 协议保留详细 Usage 与失败前累计。原生 ACP 识别 `fusion/usage` 的 model_call/turn scope；上下文窗口占用始终不作为计费 Token。没有 adapter 明细时，不能补造 cache/reasoning/cost。Eino 当前不提供 cache-write 或 provider 账单费用；默认数值不是这些字段已采集的证明。`usageKnown` 是 Run 级用量证据，不代表每个细分 Token 桶都有上游覆盖。

正文从独立内容表按需读取。开启采集后保存执行边界可见的系统输入、用户输入、历史、可见回复与工具内容；它们不是 provider 原始 wire payload。正文在写入前执行已知凭据与常见敏感字段脱敏、64 KiB UTF-8 限长，元数据与正文分离。读取前校验 Workspace、Run 和开发机所有权、保留期，再同步记录审计；审计故障拒绝读取，过期/清除不可通过旧链接读取。不会采集模型隐藏推理。

验收包括受控 runtime 回归、独立 PostgreSQL 实例、真实 Collector→GreptimeDB 合成规划/开发机/正文往返，以及 production build 的 API fixture 交互。真实模型调用、实际用户业务 E2E 和重新部署独立验收；本次请求的交付边界是本地 main 合入。
