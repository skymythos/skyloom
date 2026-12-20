---
type: Technical Research
title: Langfuse Traces 与 Metrics 复刻调研
tags: [technical, observability, langfuse, trace, metrics, analytics]
links: [task-agent-observability, langfuse-cost-estimation-research, community-observability-default-delivery]
updated: 2026-08-23
---

# Langfuse Traces 与 Metrics 复刻调研

## 结论

截至 2026-08-23，Langfuse v4 已提供可完全本地或私有化部署的 OSS 版本。Docker Compose 是官方支持的本地/低规模方案；生产方案是官方 Helm 或云 Terraform。它不是轻量单进程：完整拓扑包含 Web、Worker、PostgreSQL、ClickHouse、Redis/Valkey 与 S3/对象存储，外部 LLM API/Gateway 只在评测等能力需要模型时才使用。[官方自托管说明](https://langfuse.com/self-hosting)

Langfuse 的核心 Observability、Evaluation、Prompt、Dataset、Dashboard、Alerts 和 Public API 在自托管 OSS 中可用，核心代码为 MIT；项目级 RBAC、自定义保留期、审计日志、服务端 Masking、SCIM 等外围治理能力需要商业 License。Fusion 若参考或移植代码，必须限定于根 `LICENSE` 覆盖的 OSS 区域，不得复制 `ee/` 商业代码。[官方 OSS/Enterprise 边界](https://github.com/langfuse/langfuse-docs/blob/main/content/self-hosting/license-key.mdx) [Enterprise License](https://github.com/langfuse/langfuse/blob/main/ee/LICENSE)

Fusion **不需要重做现有 Trace 采集链**。当前已经具备 Langfuse 最核心的 Agent 执行证据：OTel、层级 Span、逐 LLM 调用 Token/成本、Victoria 持久化、Run 索引、保留/清除语义和 Jaeger 风格时间轴。真正缺失的是：

1. 可按 Observation 任意筛选、分组和聚合的分析读模型；
2. Session/User/Environment/Release/Tag/Prompt 等跨 Run 维度；
3. TTFT、Streaming Latency、吞吐、错误率、Score/质量等指标；
4. 通用 Metrics Query、可保存视图、自定义 Dashboard、Alert；
5. Score、人工反馈、Evaluator 与 Annotation 的质量闭环。

对本地 `../langfuse@627514461`（`v4.16.0-30-g627514461`）源码复核后，优先建议已经调整为：**部署 Langfuse 作为 Agent/LLM Observability Backend，不再由 Fusion 自研 Observation 宽表、Metrics 引擎、Score 和 Dashboard 内核**。Fusion 只保留领域适配、Workspace 鉴权、Run 索引、敏感内容边界和产品 UI。

Langfuse 可以替代 VictoriaTraces 保存 Fusion Agent Trace，也可以用 Observation/Metrics API 替代当前 VictoriaMetrics 中的 `agent.turns/tool.calls/llm.tokens` 产品聚合；但它不能作为通用 OTel Metrics Backend。源码中的 `/api/public/otel/v1/metrics` 只是鉴权后返回成功的空处理器，没有解析、队列、写入或查询实现。因此若 Fusion 需要 CPU、内存、Kubernetes、Collector 和服务 SLO 的历史指标，仍需 VictoriaMetrics 或另一套 Prometheus-compatible Backend；当前 Console 的实时节点资源来自 Kubernetes Metrics API，不依赖 VictoriaMetrics。

## Langfuse 本地版与部署边界

Langfuse v4 于 2026-08-17 正式发布。v4 将 Trace 级属性复制到每个不可变 Observation，使用单一宽 Observation 表避免查询时联结和去重；官方称大项目 Dashboard 至少提升一个数量级。Cloud 会在 2026-11-16 移除 v3 入口，自托管 v3 没有强制切换日并获得安全修复至 2027-01。[v4 发布与迁移说明](https://langfuse.com/changelog/2026-08-17-langfuse-v4)

| 场景 | 官方方案 | 边界 |
|---|---|---|
| 本机验证/低规模 | Docker Compose | 官方支持；无 HA、横向伸缩和内建备份 |
| 生产 Kubernetes | Helm | 官方支持；需要独立治理 PG、ClickHouse、Redis/Valkey、S3 |
| 云生产 | AWS/Azure/GCP Terraform | 官方支持 |
| 离线/内网 | 可运行 | Internet 可选；模型评测若调用外部 LLM 仍需对应出口 |

本地版适合做行为基准和 UI/查询语义验证，但不适合直接嵌入 Fusion 产品面：它会引入第二套 Project/User/RBAC、API Key、保留策略和大数据栈。若采用 Langfuse，只应作为独立 Backend Adapter；若决定复刻，Langfuse 本地实例更适合作为测试 Oracle，而不是生产同步依赖。

源码复核后的更精确边界是：**不把 Langfuse UI、Project、用户和 API Key 直接暴露给 Fusion 用户，但可以把 Langfuse 作为集群内受管平台服务。** Control Plane 通过 Project Key 调用 Public API，Console 继续只认 Fusion Workspace/Run DTO。这样可以复用 Langfuse 的 ClickHouse Schema、摄取 Worker、Observation/Metrics/Scores、Dashboard 和 Evaluator，同时避免第二套前台权限成为产品权威。

## Langfuse 支持的 Trace

### 数据层级

Langfuse 的核心层级是 `Session → Trace → Observation tree`：

- `Trace` 表示一次请求或操作；同一 `trace_id` 的 Observation 构成完整 Trace。
- `Session` 可选，用于把多次 Trace 组织为一次多轮会话或工作流，并提供 Session replay、收藏和 Session Score。
- `Observation` 是可嵌套的执行步骤；v4 把 `user_id`、`session_id`、tags、metadata 等 Trace 属性传播并复制到 Observation，便于直接聚合。[数据模型](https://langfuse.com/docs/observability/data-model) [Session](https://langfuse.com/docs/observability/features/sessions)

Observation 类型包括：

| 类型 | 语义 | Fusion 当前最接近的对象 |
|---|---|---|
| `event` | 离散事件 | Runner Event，尚未作为独立 Span 查询 |
| `span` | 有持续时间的通用步骤 | `task.run`、`stage.attempt`、`unit.gate` |
| `generation` | LLM 生成，带模型、Token、成本 | `llm.call` |
| `agent` | 决策并驱动流程的 Agent | `agent.session` / `agent.turn` |
| `tool` | 外部函数/API/命令调用 | `tool.call` |
| `chain` | 串联多个步骤 | Flow/Stage 依赖，当前不是 Observation 类型 |
| `retriever` | 向量库/数据库检索 | Knowledge Recall 当前未显式投影 |
| `evaluator` | 自动质量评测 | 当前缺失 |
| `embedding` | Embedding 调用，带 Usage/Cost | 当前缺失 |
| `guardrail` | 内容安全与越狱防护 | 当前缺失 |

类型定义来自 [Langfuse Observation Types](https://langfuse.com/docs/observability/features/observation-types)。

### Observation 字段与 Trace 产品能力

Langfuse v4 Observation API 的字段组覆盖：

- 核心：ID、Trace ID、Parent ID、类型、开始/结束时间、逻辑 Root；
- 状态：name、level、status message、environment、version、bookmark/public；
- 关联：user、session、tags、release、trace name、prompt name/version；
- LLM：model、model parameters、input/output、usage/cost details、pricing tier；
- 性能：latency、completion start、time to first token；
- 扩展：metadata、多模态输入输出、Score、评论、纠正输出。

v4 API 按字段组选择性返回并用 Cursor 分页；Trace 重建方式是按 `traceId` 分组 Observation，而不是读取一个巨大的 Trace 对象。[Observations API v2](https://langfuse.com/docs/api-and-data-platform/features/observations-api)

界面能力包括 Observation/Trace 表、嵌套 Trace 详情、Session/User 视图、字段过滤、URL 可分享查询、全文检索、列表即时制图、Pulse 异常峰值、收藏/公开链接、评论、纠正输出和 Score。Fusion 复刻时应优先复制筛选与诊断工作流，不应默认复制 Prompt/Response 正文；现有“Telemetry 不保存 Session 正文”的安全边界继续成立。

## Langfuse 支持的 Metrics

Langfuse v4 Metrics API 以不可变 Observation 和 Score 为事实源，不是预先固定的 Prometheus 指标列表。

### Observation measures

| 类别 | Measures |
|---|---|
| 数量 | `count`、`countScores` |
| 延迟 | `latency`、`streamingLatency`、`timeToFirstToken` |
| Token | `inputTokens`、`outputTokens`、`totalTokens` |
| 吞吐 | `outputTokensPerSecond`、`tokensPerSecond` |
| 成本 | `inputCost`、`outputCost`、`totalCost` |

### Score measures

- Numeric/Boolean Score：`count` 与 `value`；Boolean 的 `avg(value)` 是 true rate。
- Categorical Score：`count`，可按分类值分组。
- Score 来源区分 `API`、`EVAL`、`ANNOTATION`，可关联 Trace、Observation、Session 或 Dataset Run；类型为 Numeric、Categorical、Boolean、Text。[Score 数据模型](https://langfuse.com/docs/evaluation/scores/data-model)

### Dimensions、聚合与时间

Observation 常用维度包括 environment、type、name、level、version、tags、release、trace name/release/version、model、prompt name/version、logical root 和月份。Score 还支持 name、source、data type、config、父 Trace/Observation 的模型与 Prompt。

支持 `sum / avg / count / min / max / p50 / p75 / p90 / p95 / p99 / histogram`，时间粒度为 auto、minute、hour、day、week、month。v4 明确禁止把 `id / traceId / userId / sessionId / parentObservationId` 作为 group-by 高基数维度，但允许用作 Filter。[Metrics API v2 Schema](https://github.com/langfuse/langfuse/blob/main/fern/apis/server/definition/metrics.yml)

Dashboard 不是固定报表：Widget 保存 view、measures、dimensions、filters、time range、chart type 与 layout；默认提供 Latency、Cost、Usage Dashboard，也支持导入导出 JSON/CSV、跨项目复制和 Home Dashboard。[Custom Dashboards](https://langfuse.com/docs/metrics/features/custom-dashboards)

## 与 Fusion 当前实现的差异

### Fusion 当前已具备

- 独立 `Observability Run`，Run 不依赖 Task 存活；Task 删除后仍可查，支持 `available/partial/degraded/expired/purged` 与管理员清除墓碑。
- `task.run → stage.attempt → agent.session → agent.turn → llm.call/tool.call/unit.gate` 的稳定层级。
- W3C Trace Context、OTLP、VictoriaTraces/VictoriaMetrics 持久化与 Runtime 降级查询。
- Trace Tree/Waterfall、Stage/Error 筛选、Span 属性、Session 深链。
- LLM provider/model、互斥 Token buckets、逐 bucket 成本、Provider-reported/目录推算来源、冻结价格 Release。
- Run/Stage 聚合：Duration、Attempt、Turn、LLM/Tool Calls、Tool Errors、Token、Cost。
- 五个产品 Series：`stage.duration`、`agent.turns`、`tool.calls`、`llm.tokens`、`llm.estimated_cost`；其中 Victoria 当前直接读取 Turns、Tools、Tokens，耗时与成本由 Trace 投影。
- 额外记录 `fusion.execution.duration` Histogram，但当前产品查询尚未把它用于跨 Run 百分位。

### 差异矩阵

| 能力 | Langfuse v4 | Fusion 当前 | 判断 |
|---|---|---|---|
| Trace 根语义 | 一次请求/交互 | 一个完整 Agent Task Run | 领域差异，不应强行改成一对一 |
| Session | 跨 Trace 多轮聚合 | Agent Session 位于 Run 内 | 缺跨 Run Conversation/Thread 维度 |
| Observation 类型 | 10 类通用 LLM/Agent 类型 | 6 个 Fusion 执行 Span 名 | Agent 编码场景更专一，缺 Retriever/Evaluator/Embedding/Guardrail |
| Trace 内容 | 可保存 input/output/metadata/多模态 | 主动排除正文，只留受控摘要与 Session 定位 | Fusion 更安全；评测内容应走单独授权数据面 |
| Trace 检索 | 多字段、全文、Saved View、Pulse | Run 文本/Availability；Trace 仅 Stage/Error | 明显缺口 |
| Usage/Cost | 任意 usage type、自动模型目录、tier pricing | 5 类 Token + 冻结 Workspace 模型价格 | 核心已具备；缺 tier/audio/embedding 与自动目录 |
| 性能指标 | Latency、TTFT、Streaming Latency、TPS | Run/Stage Duration | 缺 LLM 首 Token 与流式吞吐 |
| 质量指标 | Score、反馈、Evaluator、Annotation | 无 | 最大产品缺口 |
| Metrics Query | 任意 measure/dimension/filter/percentile | 固定 5 Series，按 Stage 点位 | 最大技术缺口 |
| Dashboard/Alert | 自定义 Widget、Dashboard、阈值通知 | 固定卡片，无通用 Alert | 缺失 |
| User/版本切片 | User、Environment、Release、Tag、Prompt Version | owner、Flow/Version、Model 仅存在于 Run/Span | 字段部分存在，但无跨 Run Analytics |
| 数据生命周期 | OSS 默认基础能力；自定义保留/审计为 EE | 90 天索引、7 天 Trace 设计及 Purge 审计 | Fusion 领域合同更强、更明确 |
| Ingestion | SDK、Framework、OTel、API、Proxy | Runner 结构化 Event → OTel | 当前只覆盖 Fusion Runtime，符合产品边界 |

## Langfuse 集群替代方案（优先）

### 可替代与不可替代

| 当前组件/能力 | Langfuse 是否替代 | 结论 |
|---|---|---|
| VictoriaTraces Agent Trace | 是 | Collector 将 OTLP Trace 发到 `/api/public/otel/v1/traces`；Control Plane 改查 Observations API v2 |
| VictoriaMetrics Agent counters | 是 | Turns、Tools、Tokens、Duration、Cost 由 Observation/Metrics API 聚合，不再需要重复写时序 Counter |
| VictoriaMetrics 通用 OTel/Kubernetes Metrics | 否 | Langfuse `/otel/v1/metrics` 当前是 no-op；需要历史基础设施指标时继续保留 VictoriaMetrics |
| Fusion PostgreSQL Run Index | 否 | Run 身份、Task 删除独立性、Availability、到期和 Purge 审计仍由 Fusion 掌握 |
| Fusion Console | 否 | Workspace 权限与产品路由不交给 Langfuse Project/RBAC |
| 自研 Observation ClickHouse | 是 | 直接使用 Langfuse 内置 ClickHouse/Worker/Schema/API |
| 自研 Score/Dashboard/Evaluator | 大部分是 | 使用 Langfuse Public API；Fusion 只做领域编排、权限和受治理内容授权 |

### 目标链路

```text
Runner Event Journal → Fusion OTel Recorder
                         │
                         ▼
                  OTel Collector
                         │ OTLP traces + Basic Auth + ingestion v4 header
                         ▼
              Langfuse Web → S3/Redis → Worker → ClickHouse
                         ▲
                         │ Observations v2 / Metrics v2 / Scores v3
Fusion Console → Control Plane LangfuseBackend Adapter

可选独立链：OTLP metrics → VictoriaMetrics（只在需要历史平台/基础设施指标时保留）
```

接入并非零代码，至少需要：

1. Collector 增加带 Project Basic Auth 与 `x-langfuse-ingestion-version: 4` 的 Langfuse exporter；先与 Victoria 双写 canary，再切换。
2. OTel Span 补 `langfuse.observation.type`：`task/stage/gate=span`、`session/turn=agent`、`llm.call=generation`、`tool.call=tool`。
3. LLM Span 补 `langfuse.observation.usage_details`、`cost_details` 与 `completion_start_time`。当前 `gen_ai.request.model`、input/output tokens 可被 Langfuse识别，但 `fusion.gen_ai.cost.*`、cache/reasoning buckets 与价格 Release 需要显式映射。
4. 稳定映射 Workspace/Run/Task/Stage/Attempt。建议先使用一个受管 Langfuse Project，以 metadata 隔离 Workspace；Control Plane 必须在每次查询中强制 Workspace Filter，浏览器不得拿 Project Key。
5. 新增 `LangfuseBackend`，把 Observations v2 Cursor 结果重建为 Fusion Trace，把 Metrics v2 投影为现有/扩展 Metrics DTO，把 Scores v3 投影为 Fusion 质量事实。
6. 保留 PG Run Index、Runtime 降级读取和 Purge 审计；验证 Langfuse Trace Delete 对完整 Run 的幂等删除，并在失败时保持 fail-closed。
7. 明确是否采用 Langfuse 自带 UI。推荐默认不暴露；否则必须解决 Fusion Workspace 与 Langfuse Project RBAC/SSO 的一致授权问题。

若当前范围只要求 Agent 产品可观测性，部署 Langfuse 后可以同时移除 VictoriaTraces 和 VictoriaMetrics 的 Agent 数据路径；实时 CPU/内存/节点资源仍由现有 Kubernetes Metrics API 提供。只有确定需要历史基础设施 Metrics、告警和 SLO 时，才保留/重建 VictoriaMetrics。

## 自研回退方案（仅在不采用 Langfuse 时）

### 数据面

保留现有证据链，并新增异步 Analytics 投影：

```text
Runner Event Journal
  ├─ OTel Recorder → Collector → VictoriaTraces/VictoriaMetrics（原始执行证据、SLO）
  └─ Observation Projector → immutable Observation Analytics rows（产品查询）
                                      ├─ Metrics Query
                                      ├─ Trace/Observation Search
                                      └─ Score/Dashboard/Alert

PostgreSQL：Run Index、ScoreConfig、Dashboard/Widget、SavedView、Alert Rule、Purge Audit
ClickHouse：不可变 Observation、Score Fact、聚合查询
Session Content Store：Prompt/Response/Tool Output，继续受 Task 权限与显式评测授权保护
```

当需求明确要达到 Langfuse 级多维分析时，建议正式采用 ClickHouse 作为 `ObservationAnalyticsBackend`；VictoriaMetrics 不适合承载 user/session/trace/metadata 等高基数任意 group-by，VictoriaTraces Jaeger API 也不是通用 OLAP 查询面。若首期只做固定 Dashboard，可暂由 PG Run Index + Victoria 完成，但公共合同必须保持 Backend-neutral，避免把 PromQL 或 ClickHouse Schema 暴露给 Console。

建议的不可变 `Observation` 最小字段：

- identity：workspace/run/trace/span/parent、logical root、type、name；
- execution：task/flow/release、stage/attempt、agent/session/turn/tool、actor user；
- timing：start/end、latency、completion start、TTFT、streaming latency；
- status：status、受控 error category、level；
- llm：provider/model/model revision、受控 model parameters、Token/Cost Snapshot；
- segmentation：environment、tags、release、runtime profile、prompt/skill/flow release；
- content refs：只保存授权内容引用、摘要和 hash，不默认复制正文；
- provenance：event sequence、OTel trace/span ID、schema version、ingested at。

### Query API

不要兼容 Langfuse URL 或字段名；定义 Fusion 自有 `ObservabilityQuery`：

- views：`observations`、`scores.numeric`、`scores.boolean`、`scores.categorical`；
- measures：count、duration/latency、TTFT、tokens、cost、tool errors、score；
- aggregations：sum、avg、min、max、p50/p75/p90/p95/p99、histogram；
- dimensions：time、flow/stage/agent/tool/model/release/environment/tag/score；
- high-cardinality ID 仅允许 Filter，不允许 Group；
- 强制 Workspace scope、time range、row limit、cursor 和属性 allowlist；
- Decimal 存成本，RPC 展示层再格式化，不能用二进制 float 作为账单事实。

## 分阶段实施

### P0：冻结数据合同与正确性基线

- 新增 Observation Type 与宽表 Schema；从现有 Span 一一投影，不改变 OTel 发送。
- 补全 `environment / release / ownerUser / runtimeProfile / flowRelease`。
- 在 ACP 流式事件边界采集 `completionStartAt`，得到 TTFT、streaming latency、output TPS。
- 用现有 Codex/Claude 五调用 Fixture 验证 Observation 数、树结构、Token/Cost 守恒与幂等。

### P1：Trace/Observation Explorer

- Workspace Observation 表、Cursor 分页、时间/类型/状态/Flow/Stage/Model/Tool/错误筛选。
- 现有 Run Waterfall 保留，增加 Observation Detail、可分享 URL、Saved View。
- 首期不做全文检索，不复制 Prompt/Response 正文。

### P2：Metrics Query 与 Dashboard

- 先交付 count、latency、TTFT、tokens、cost、tool error rate；支持 sum/avg/p50/p95/p99。
- 首批维度为 time、Flow、Stage、Model、Tool、Runtime、Release、Environment。
- 默认 Dashboard：Run Health、LLM Latency、Cost/Token、Tool Reliability。
- Query 与 Widget 定义版本化，Dashboard JSON 可导入导出。

### P3：Scores 与质量闭环

- `ScoreConfig` 不可变；Score 支持 Numeric/Categorical/Boolean/Text 与 API/Eval/Annotation 来源。
- Score 可挂 Run、Span、Session；人工反馈与自动 Evaluator 共用事实模型。
- 评测从显式授权的 Session Content Snapshot 读取 input/output，不放宽全局 Telemetry 边界。

### P4：高级能力

- Alert、Annotation Queue、Evaluator、跨 Run Session/User 分析。
- 受治理的全文检索、多模态引用、Correction、数据导出。
- 只有出现明确跨服务/第三方 SDK 场景后，再开放通用 OTLP Ingestion；当前不需要复制 Langfuse 的全部 SDK 生态。

## 验收标准

- 同一真实 Task 在 Runtime Journal、Victoria Trace、Observation Analytics 三处的 Span/Observation 数和父子关系一致。
- 每个 `llm.call` 的 Provider 请求数、Token buckets、成本快照一一对应；Run/Stage/Model/Time 聚合守恒。
- P50/P95/P99 用固定数据集与独立参考实现对照；时区统一 UTC。
- 高基数 ID group-by、无时间范围查询、任意 metadata key 和超限结果必须拒绝。
- Analytics/ClickHouse 故障不影响 Task，Console 明确 `degraded`，恢复后投影可幂等补偿。
- Task 删除后 Run 与允许保留的 Analytics 仍可读；Purge 同时清除 Trace 与 Analytics 明细并保留审计墓碑。
- Prompt、回复、命令输出、Diff、Secret 不出现在 Trace/Observation 宽表、Metrics labels、日志或 Dashboard JSON。

## 证据

- Langfuse 官方：Self-hosting、v4 Data Model/Release、Observation Types/API、Metrics API/Schema、Dashboard、Session/User、Score、Token/Cost、License。
- Fusion：`libraries/telemetry/{model,projector,stored,otel,victoria_backend}.go`。
- Fusion Console：`components/console/web/src/pages/{observability-runs-page,task-observability-page}.tsx` 与 `src/lib/types.ts`。
- Fusion Run Index：`components/control-plane/internal/observability/run/`。
- 既有架构与真实 E2E：[[task-agent-observability]]、[[langfuse-cost-estimation-research]]。

## 相关页面

- [[task-agent-observability]]
- [[langfuse-cost-estimation-research]]
- [[community-observability-default-delivery]]
