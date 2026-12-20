---
type: Technical Design
title: 上下文观测与 OTel 可观测的端到端集成设计
description: 定义上下文观测页与现有 OTel Trace、内容平面的统一数据合同、装配算法、埋点补齐、接口和 Console 接入，以及分期验收。
tags: [observability, otel, context, console, trace, content, task, skybot]
status: draft
updated: 2026-10-23
sources:
  - resource: ../../libraries/telemetry/model.go
    title: Span、ContentRecord、Trace 与内容边界的现有 DTO
  - resource: ../../libraries/telemetry/context_snapshot.go
    title: 上下文占用的 OTel 属性编码
  - resource: ../../libraries/telemetry/otel.go
    title: span 产生、内容日志与 session.usage/context.updated 处理
  - resource: ../../libraries/telemetry/projector.go
    title: 无持久化后端时的 EventView 投影与 EventView 字段
  - resource: ../../libraries/telemetry/http_backend.go
    title: Greptime/ClickHouse 查询、属性白名单与内容查询
  - resource: ../../libraries/telemetry/stored.go
    title: StoredSpan 到 Span/Overview 的现有投影
  - resource: ../../components/agent-runner/internal/driver/acp/driver.go
    title: ACP 事件、工具调用、内容事件与 ModelCallID 产生点
  - resource: ../../components/agent-runner/internal/execution/dag/runner.go
    title: dagrun.Event 的运行时事件合同
  - resource: ../../components/agent-runner/internal/execution/supervisor/manager.go
    title: dagrun.Event 到 observability.EventView 的映射
  - resource: ../../libraries/telemetry/otel.go
    title: span/工具内容与上下文快照的 OTel 写入
  - resource: ../../components/control-plane/internal/transport/httpapi/taskruntime/observability.go
    title: task-overview/trace/metrics/content 的权限、reveal 与审计
  - resource: ../../components/console/web/src/lib/observability-execution.ts
    title: 现有逐请求上下文快照解析
  - resource: ../../components/console/web/src/lib/context-observability.ts
    title: P0 的 Trace → ContextReport 装配器
  - resource: ../../components/console/web/src/components/observability/context-observation-view.tsx
    title: P0 的执行详情「上下文观测」Tab 视图
  - resource: ../../components/console/web/src/pages/observability-execution-page.tsx
    title: 执行详情页面与 context Tab 的接入点
  - resource: ../../components/console/web/fixtures/observability-preview.mjs
    title: 可观测页面的 production build + 固定 API 验收夹具
  - resource: ../../libraries/telemetry/context_assembler.go
    title: 服务端 ContextReport 装配与分页
  - resource: ../../components/control-plane/internal/transport/httpapi/taskruntime/observability.go
    title: task-context 接口、权限与分页边界
  - resource: adr/task-agent-observability.md
    title: 既有可观测性方案与内容治理边界
  - resource: adr/native-runtime-context-observation.md
    title: 原生 CLI 上下文观测的数据来源与不可得边界
links:
- task-agent-observability
- native-runtime-context-observation
- acp-stage-agent-runtime-and-runner-state
---

# 上下文观测与 OTel 可观测的端到端集成设计

> 状态：设计草案（未实施、未部署、未验收）。本文规定数据合同、装配算法、埋点补齐、接口与 Console 接入方式，不承诺工期、成本或 SLA。数据面、治理与不可得边界以[既有可观测性方案](/technical/adr/task-agent-observability.md)为准。

## 1. 目标

在 Console 的「上下文」视图中，用户能完成一条完整链路：

1. 看到一次 Task/WorkNode 执行里每次模型请求的上下文占用、分项和趋势；
2. 选中任意请求，看到它对应的工具调用、消息、注入与压缩事件；
3. 任意一个数字或条目都能回到现有 OTel Trace Explorer 的对应 Span；
4. 需要正文时，走现有受控内容平面（`reveal`、owner/admin、审计），不在 Trace 属性或列表里泄露正文；
5. 数据缺失、权限不足、运行时只报总量时，页面明确标注来源与不确定性，不伪造精确。

原则：**不新建第二套观测**。Span 是请求与调用的权威身份，内容平面是正文的独立治理面，页面只消费一个服务端装配结果。

## 2. 现状与差距

### 2.1 已经具备

- Span 层级：`task.run → stage.attempt → agent.session → agent.turn`；模型调用 `llm.call`，工具调用 `tool.call`。
- 上下文属性（`libraries/telemetry/context_snapshot.go`）：`fusion.context.used_tokens`、`capacity_tokens`、`breakdown`；`agent.turn` 承载轮末快照。
- Span 已有字段：`modelCallId`、`agentExecutionId/parentAgentExecutionId`、`toolCallId`、`tokens`、`cost`、`startSeq/endSeq`（投影路径）、`events/links`。
- 查询与权限：`task-overview/trace/metrics/content` 四个接口；内容接口要求 `reveal=true`、owner/admin 与审计（`taskruntime/observability.go`）。
- 内容平面：`fusion_observation_content_v1`，含 `trace_id/span_id/event_sequence`，TTL 7 天，默认关闭。
- Console 已有 `contextSnapshots()` 解析、`ContextBreakdown` 组件和终态交互夹具。

### 2.2 差距

| 差距 | 影响 | 处理章节 |
| --- | --- | --- |
| 缺少统一装配层，页面只能自己从 Trace 拼 | 两套口径、口径分散 | §4、§5 |
| ACP 路径的 `llm.call` 没有稳定 `modelCallId` | 请求与内容无法精确对应 | §6.1 |
| 内容日志多数挂在 `task.run` span，而不是工具/Turn | 工具正文只能按时间猜 | §6.2 |
| Greptime 路径没有 `startSeq/endSeq` | 只能按时间窗归并，需标注 reconstructed | §5.3 |
| 没有压缩/裁剪事件 | 趋势图只能从用量骤降推断 | §6.3 |
| 文件活动只有工具事件里的零散 `locations` | 无法展示"读过/写过哪些文件" | §6.4 |
| SkyBot 与 Task 数据来源不同 | 页面无法跨入口复用 | §7.4 |
| 正文默认不采集、保留 7 天 | 内容页与计数徽标必须能降级 | §8、§9 |

## 3. 总体架构

```
Runner（Task ACP / SkyBot 原生会话）
  ├─ OTel spans
  │   task.run → stage.attempt → agent.session → agent.turn
  │                         ├─ llm.call   （请求身份 + fusion.context.*）
  │                         └─ tool.call  （工具身份 + 状态 + 时间）
  ├─ 受控内容日志（默认关闭）
  │   prompt / response / tool_request / tool_result
  ▼
Collector → GreptimeDB（Trace 7d / Content 7d / Metric 30d）
  ▼
Control Plane：ContextAssembler（新增，纯函数）
  ├─ 输入：StoredSpan[]（只选 llm.call/tool.call/agent.turn）
  ├─ 输入：ContentRecord[]（只取 ID/元数据，不取 body）
  └─ 输出：ContextReport（§4）
  ▼
Console
  ├─ POST task-context / session-context
  ├─ 选中请求后按需 POST task-content（reveal + 审计）
  └─ 深链现有 Trace Explorer（spanId/traceId）
```

## 4. 统一数据合同

### 4.1 `ContextReport`

| 字段 | 说明 |
| --- | --- |
| `taskId/runId/traceId/workNodeId/attempt` | 定位；WorkNode 为空表示执行级 |
| `availability` | 沿用 `available/partial/degraded/expired` |
| `coverage` | `totalLLMCalls`、`withContext`、`withBreakdown`、`withContent`、`contentEnabled`、`contentAuthorized` |
| `requests[]` | 按执行顺序排列的请求，见 §4.2 |
| `events[]` | 压缩/裁剪/模型切换/清理等上下文事件，见 §4.4 |
| `warnings[]` | 采集不足、后端降级、内容未开启等，直接展示 |

### 4.2 `ContextRequest`

| 字段 | 来源 | 说明 |
| --- | --- | --- |
| `requestId` | `llm.call` span id | 页面主键，也是 Trace 深链锚点 |
| `modelCallId` | `fusion.gen_ai.call_id` | 后续内容/工具关联键，可为空 |
| `index` | 装配器排序 | 请求序号 |
| `startedAt/endedAt` | span 时间 | 排序与时间窗口 |
| `model/provider/sessionId` | span 属性 | 展示与筛选 |
| `usedTokens/capacityTokens` | `fusion.context.*` | 真实占用；缺失为 0 并标 unavailable，不能填假值 |
| `breakdown[]` | `fusion.context.breakdown` | 分类与 token；缺失时只显示总量 |
| `source` | `model` / `turn` | 请求快照或轮末快照 |
| `startSeq/endSeq` | 投影路径有，Greptime 路径无 | 有则精确归并，无则时间窗 + reconstructed |
| `toolCallIds[]` | 归入本请求工具 span | 精确到工具 |
| `contentIds[]` | 归入的内容记录 | 只存 ID，正文另取 |
| `provenance` | `measured / estimated / reconstructed` | 页面逐项展示 |

### 4.3 `ContextItem`

| 字段 | 说明 |
| --- | --- |
| `id` | 稳定 ID（请求 + 类型 + 来源 ID） |
| `requestId` | 所属请求 |
| `kind` | `tool / tool_result / prompt / response / system / injection / summary / other` |
| `spanId` | 对应工具或模型 span，可为空 |
| `contentId` | 对应内容记录，可为空 |
| `name/status/durationMs` | 工具名称、成功失败、耗时 |
| `tokens` | 估算归属；明细总量必须落回请求的 used，不能比总量大 |
| `provenance` | `measured / estimated / reconstructed / unavailable` |

### 4.4 `ContextEvent`

| 字段 | 说明 |
| --- | --- |
| `kind` | `compact / prune / model_switch / mode_switch / cleanup` |
| `at` | 发生时间 |
| `spanId/requestId` | 关联调用或轮次 |
| `deltaTokens` | 净变化；压缩为负数 |
| `producer` | 运行时/适配器/平台 |
| `source` | `event`（实测）或 `inferred`（推断） |

## 5. 装配算法

### 5.1 输入准备

1. 只取 `llm.call`、`tool.call`、`agent.turn` 三类 span；按 `workNodeId/attempt` 过滤。
2. `llm.call` 按 `startedAt`（有 `startSeq` 时优先 `startSeq`）升序编号。
3. 内容记录只保留 `id/role/source/messageId/workNodeId/sessionId/attempt/sequence/capturedAt/sizeBytes/truncated`，不加载 body；正文由内容接口单独授权读取。

### 5.2 请求切分

- 每个 `llm.call` 生成一个 `ContextRequest`；`capacityTokens>0` 才写容量，未知不伪造百分比。
- `breakdown` 解析失败或总和与 `usedTokens` 不一致时，丢弃分项并标 `unavailable`，保留总量。
- `agent.turn` 上的快照作为轮末补充：只挂在对应 session/turn，不与 `llm.call` 重复相加。

### 5.3 工具与内容归并

**有 `startSeq/endSeq` 的投影路径（精确）：**

- `tool.call.startSeq` 落在 `(上一请求.endSeq, 本请求.startSeq]` → 工具结果进入本请求上下文。
- 内容按 `event_sequence` 落在同一区间归入对应条目；有 `toolCallId` 时优先按 ID 匹配。

**Greptime 路径（无 seq，best effort）：**

- 以 `agent.turn` 为边界分组；同一 turn 内按 `startedAt` 排序。
- `tool.call` 结束时间早于某个 `llm.call` 开始时间，且晚于上一个 `llm.call` 开始时间 → 归入该 `llm.call`。
- 用户 prompt → 归入其后的第一个 `llm.call`；助手回复 → 归入其前的最近 `llm.call`。
- 工具正文按 `messageId == toolCallId` 或 `capturedAt` 时间窗匹配；匹配不到时只展示工具名/状态/耗时，正文标未采集。
- 所有非精确归并输出 `provenance=reconstructed`，页面不能把它呈现为实测归属。

### 5.4 事件

- P0：没有压缩事件时，只在 `usedTokens` 显著下降且无对应事件时生成 `inferred` 事件；图例明确"推断"。
- P1：读取 `agent.turn` 上的 `context.compacted/pruned` span event，生成 `source=event`；事件带前后 token、原因、生产者。

### 5.5 覆盖与降级

- 请求数来自 `llm.call`；`withContext` 为有 `used_tokens` 的请求数；`withBreakdown` 为分项有效数；`withContent` 为内容可用数。
- `contentEnabled=false` 时工具行显示"内容未采集"，不显示空正文。
- `contentAuthorized=false` 时内容入口可见但提示需要 owner/admin 权限，按现有 reveal 合同。

## 6. 埋点与采集补齐

### 6.1 请求身份（P1）

- 在 `driver/acp/driver.go` 的 `session.usage` 分支生成 `ModelCallID = sessionID + ":" + usageSequence`，写入 `EventView.ModelCallID`；recorder 已支持写到 `fusion.gen_ai.call_id`。
- 同一 turn 的 assistant/user/tool 内容在产生时写入当前/上一个 `ModelCallID`；无法确定时留空，由装配器按时间窗归并。
- 在 `selectedAttributes` 白名单中补充新属性，确保 Greptime 查询 DTO 能读到。

### 6.2 内容与工具的关联（P1）

- `recordContent` 的 ctx 从 `task.ctx` 改为具体 span ctx：
  - 工具 request/result → `tool.call` span（先启动 span，再记录内容）；
  - 消息 → `agent.turn` span；
  - 让 Greptime content 表的 `trace_id/span_id` 指向正确的 span。
- 内容属性补 `fusion.tool.call_id`（工具内容）与 `fusion.gen_ai.call_id`（消息内容）；内容表新增 `model_call_id`，pipeline 从 `fusion.gen_ai.call_id` 映射，查询 DTO 暴露 `modelCallId`。
- `projector.go` 的 `projectContent` 补 `TraceID/SpanID`，让 runtime 投影与持久化后端的行为一致。

### 6.3 压缩/裁剪事件（P1）

- 新事件类型：`session.context.compacted`、`session.context.pruned`，字段 `reason`、`before_tokens`、`after_tokens`、`producer`。
- 来源：Runtime 在上下文分项中观察到 `summaries` token 增长时，由 OTel recorder 在 `agent.turn` 上写入 `context.compacted` span event（属性 `fusion.context.delta_tokens`、`fusion.context.summary_tokens`）；投影路径用同一规则写入 Span.Events。适配器无需各自发明压缩事件。
- recorder 把它们写成 `agent.turn` 上的 span event（`Span.Event`），不新建 Span 类型；查询侧按 span events 展示。
- 事件不采集正文；摘要如需展示，走内容平面。

### 6.4 文件活动（P2）

- 文件类工具在 `tool.call` 上增加受控属性：`fusion.file.op`（read/write/edit/search）与 `fusion.file.path`（或受控计数），不把路径放进 Metric label。
- 或者由内容平面记录工具参数后服务端聚合；两者选一，优先 span 属性（体积小、可按请求归并）。
- 装配器聚合出 File Activity；没有精确数据时标未采集。

### 6.5 Agent 编队（P2）

- Task：沿用 `fusion.agent.execution.id/parent_execution.id`；确保 ACP 子 agent 与主 agent 都写入。
- SkyBot：协作/子会话补同一组身份；没有显式身份时不按名称猜测父子。

## 7. 存储、查询与接口

### 7.1 存储

- 不新增表：复用现有 Trace 表与 `fusion_observation_content_v1`。
- 新增 span 属性必须同步 `http_backend.go` 的 `selectedAttributes` 白名单；Greptime 属性列在首次出现时建列，查询端要容忍旧数据缺列。
- 内容表新增 `model_call_id` 列：新环境由 `greptimedb-content.sql` 创建，已有环境执行 `greptimedb-content-model-call-migration.sql` 并重建 content pipeline；旧记录该列为空时客户端回退到 span/turn 与时间窗。
- 保留期不变：Trace 7 天、Content 7 天、Metric 30 天；跨执行趋势不在这套接口里承诺长保留。
- 内容表仍然是 append-only 关闭、按 Run 清除、正文不建全文索引。

### 7.2 查询层

新增 `Context` 查询（放在 `libraries/telemetry`，复用 `StoredSpan`）：

- `QueryTaskContext(TaskQuery) (ContextReport, error)`：只拉 `llm.call/tool.call/agent.turn`，属性按白名单投影；内容只取元数据 ID，不读 body。
- `Project` 路径用同一装配器，输入是 EventView 投影后的 StoredSpan，保证两后端一致。
- 限制：单次最多 5000 个 Span；超过时按 WorkNode/时间窗分页并返回截断警告。

### 7.3 HTTP API

| 方法与路径 | 用途 | 权限 |
| --- | --- | --- |
| `POST /api/v1/observability/task-context` | Task 的 `ContextReport`（`limit`/`offset`，只含内容 ID） | 与 trace 相同；`development_machine` 需 owner |
| `POST /api/v1/observability/task-content`（已有） | 按 reveal 读取正文 | owner/admin + 审计 |
| `POST /api/v1/observability/session-context`（P2） | SkyBot/开发机会话上下文 | 会话 owner |
| 现有 `task-overview/trace/metrics` | 不变，继续供执行详情和 Trace Explorer | — |

请求体：`{workspaceId, taskId, workNodeId?, attempt?}`；返回统一 envelope；错误沿用 `observability.*` 分类。

### 7.4 SkyBot 路径

- SkyBot 原生会话遥测已产生 `llm.call/agent.turn` 与 context 属性，按 `sessionId` 过滤即可得到同构请求列表。
- 内容：优先复用会话事件中的工具/消息记录；不能进入 OTel 内容平面的部分按“未采集”显示。
- 页面侧在聊天右侧 Inspector 增加「上下文」Tab，复用同一 Console 组件和 `ContextReport` DTO。

## 8. Console 接入

1. 新增 `ContextReport` 类型与 `getTaskObservabilityContext`、`getObservabilitySessionContext` 客户端方法。
2. Task 执行详情新增「上下文」Tab：路由参数提供 workspace/task/workNode/attempt；首屏取 context，选中请求后再按需取 content。
3. 页面组件沿用已完成的交互夹具：
   - 趋势 = `requests`；
   - 请求表 = `requests` + `coverage`；
   - 右侧详情 = `request` + `items`；
   - 深链 = `tracePath(workspaceId, runId, workNode, span)`；
   - 内容入口 = 现有 `task-content`，失败/无权限按 `PageState/Alert` 展示。
4. 展示规则：`provenance`、`source=inferred`、`coverage` 和 `availability` 必须在 UI 上可见；不得用估算值冒充实测。
5. 1024/1440/1920 桌面验收；宽表格与长明细在自身边界内滚动，页面无横向溢出。

## 9. 权限、隐私与保留

- 正文默认不采集；采集开启也必须经 `reveal` + owner/admin + 审计，不进入 Span 属性、Metric label 或 URL。
- Trace 列表与 ContextReport 不含正文，只含 ID 与元数据；内容读取失败要失败关闭（沿用现有 `AuditWriter` 目标，生产接线需补门禁）。
- `development_machine` 内容按 owner 隔离，不能复用 Workspace 级 Run 读取。
- 清除：Content 可立即删除，Trace append-only 依赖 7 天 TTL；页面显示"已清除/已过期/部分可用"而不是空。
- 不承诺供应商隐藏 system prompt 与最终 wire envelope；页面只显示可证实范围。

## 10. 性能与容量

- 服务端只查询需要的 span 类型与属性，避免整 Trace 下发；按任务/WorkNode 过滤。
- 单任务并发查询加缓存（短 TTL，按 task/workNode/attempt）；内容体不缓存到 Redis/PG。
- 单请求内工具/内容归并为 O(n log n)；超过上限截断并返回 coverage 警告。
- 容量评估：Trace 表按现有 7 天 TTL；新增属性是标量列，不增加体积数量级；内容表已有列，新增 ID 列只增加索引开销。

## 11. 分期与验收

| 阶段 | 交付 | 验收 |
| --- | --- | --- |
| **P0（前端切片已实现）** | Console 侧 `ContextAssembler`（`lib/context-observability.ts`）+ 执行详情第 4 个 Tab「上下文观测」，复用现有 `observability.runs.get` 与 `task-content`，不改 Runtime 埋点；工具/消息按时间窗归并并标 `reconstructed`；旧 `/context` 深链重定向到 `?view=context`；服务端 `task-context` 聚合接口顺延到 P1 | 页面请求数 = `llm.call` span 数；占用/分项与 Trace 属性一致；点请求跳对应 span；无内容/无权限时降级正确；1440/1920 两列等高，1024 单列可用 |
| **P1（第一批与消息关联已实现）** | ACP `ModelCallID`；工具内容改用 `tool.call` span 的 ctx，消息内容优先挂 `agent.turn` 并携带 `model_call_id`；`dagrun.Event → EventView → OTel` 身份贯通；projector 内容按 Seq 归属 span；真实压缩/prune event 生产、服务端聚合与 SkyBot 仍待补 | ACP usage 事件带稳定 callId；工具内容日志 `span_id` 等于 tool.call span；content 查询返回 `modelCallId`；现有 telemetry/ACP/supervisor 与客户端装配测试通过 |
| **P2** | SkyBot `session-context` + 聊天 Inspector「上下文」；文件活动；Agent 编队 | SkyBot 会话能看到同构请求/构成；文件活动按请求聚合；父子 agent 不靠名称猜测 |
| **P3** | 跨执行上下文 KPI、Context Insights 类页面、阈值提醒 | 服务端聚合口径固定；范围不全时显示覆盖而不是全量结论 |

工作量级别：P0 `M`，P1 `M`，P2 `L`，P3 `M–L`；不含真实部署、模型与内容采集开启的外部验收。

## 12. 测试策略

- 装配器单元测试：golden fixture（有 seq / 无 seq、有/无 breakdown、有/无内容、压缩事件、跨 WorkNode）。
- 后端查询测试：属性白名单、列缺失、空 trace、截断、权限。
- Handler 测试：`reveal` 强制、owner/admin、development_machine 隔离、审计调用。
- Console 测试：真实父页面 + 子组件，覆盖选择请求、Tab、筛选、工具展开、无权限/无内容状态。
- 端到端：本地 verify 环境跑一个真实 Task，页面数字与 Trace Explorer、overview 对照；内容开启前后各跑一次。

## 13. 风险与开放问题

- **Greptime 无 seq**：时间窗归并只能近似；是否在 span 上补 `fusion.request.seq` 需要先确认 OTel Collector 列扩展成本。
- **内容关联**：ACP 事件是否稳定携带 messageId/toolCallId 随适配器版本变化，需要 P1 前按锁定版本核实。
- **压缩事件来源**：Pi/Claude/Codex 的压缩表示不同，适配器转换后必须保留 `producer`，否则无法解释差异。
- **内容采集开关**：默认关闭；未开启时页面必须仍完整可用（只是没有正文）。
- **历史数据**：不回填；旧 Trace 只有总量时不能补出分项或类别。
- **性能**：单任务 span 数上限、Content 查询次数和 7 天 TTL 需要实测；当前不能承诺 SLA。
- **权限**：内容审计 fail-open 的现有缺口修复前，不宣称生产内容读取已受控。

## 14. 相关页面

- [Fusion 可观测性完整技术方案](/technical/adr/task-agent-observability.md)
- [原生 CLI 运行时的上下文观测数据来源与采集合同](/technical/adr/native-runtime-context-observation.md)
- [ACP Stage Agent Runtime 与 Runner 持久执行态](/technical/adr/acp-stage-agent-runtime-and-runner-state.md)
- [Workspace Agent 对话编排与开发机 ACP Runtime 边界](/technical/adr/workspace-agent-chat-orchestration-and-memory.md)
- [Console 前端工程与验收规范](/technical/standards/console-frontend.md)

## 15. 当前实现进度（P0 前端切片 + P1 第一批）

已在 Console 落地，尚未接入真实部署验收：

- 装配器：[context-observability.ts](../../components/console/web/src/lib/context-observability.ts)，输入现有 `ObservabilityRunDetail` 的 `trace/overview/content`，输出 `ContextReport`；按 `llm.call` 切请求、按 `tool.call` 时间窗归并、按 `content.span_id` 关联正文，无精确关联时输出 `reconstructed`。
- 页面：作为[执行详情页](../../components/console/web/src/pages/observability-execution-page.tsx)的第 4 个 Tab「上下文观测」呈现，复用其页面骨架、返回入口和错误横幅；视图在 [context-observation-view.tsx](../../components/console/web/src/components/observability/context-observation-view.tsx)，旧 `/observability/:runId/context` 深链重定向到 `?view=context`。趋势、请求表、Token 构成、上下文明细、工具正文展开、Trace 深链均已接真实数据。
- 视觉：不再使用独立 `PageFrame`/标题/卡片；跟随执行详情的 `w-full min-w-0 bg-canvas px-6 py-5`、18px 工作台标题、underline Tabs、连续表面与细分隔线。
- 数据来源：复用现有 `POST /api/v1/observability/runs-get`（带 overview/trace/content）与 `POST /api/v1/observability/task-content`（`reveal=true`）；没有新增服务端接口，也没有新增采集点。
- 交互与布局：1440/1920/2300 两列等高（实测表格 807px / 详情 807px）；1024 单列，表格自身不横向溢出；正文只在打开「上下文明细」时按需请求。
- 测试：装配器单测、页面渲染与交互测试、路由测试、PageFrame 合同测试、i18n 检查、TypeScript 检查、production build。
- P1 第一批已实施：ACP `session.usage` 生成 `sessionId:sequence` 形式的 `ModelCallID`，经 `dagrun.Event.ModelCallID` 和 supervisor 映射写入 `fusion.gen_ai.call_id`；工具内容日志改用 `tool.call` span 的 context 记录，消息内容优先使用 `agent.turn` 的 context，使 content 表的 `trace_id/span_id` 指向真实 span。相关 Go 包测试通过。
- 页面会优先读取 span 上的 `context.compacted` / `context.pruned` 事件（带 `fusion.context.delta_tokens`）并标「实测」；没有真实事件时按 `usedTokens` 显著下降推断并标「推断」，两种来源共用同一展示结构。Runtime 侧尚未开始产生该 span event。
- 选中请求、详情面板、构成/明细 Tab 和折叠状态写入执行详情 URL（`request`/`panel`/`tab`），刷新和分享深链可恢复；正文接口失败时区分「未采集」与「需要 owner/admin 权限」，不再显示为空正文；请求详情展示 OTel 请求身份 `modelCallId`。
- projector 路径的内容记录补 `TraceID` 和 `SpanID`：按内容事件的 Seq 落在对应 `tool.call` / `agent.turn` span 区间内恢复关联，运行时投影与持久化后端的 content 关联口径一致。
- 客户端装配器对消息内容优先按 `agent.turn` span 归属请求，其次才回退到时间窗；工具内容仍按 `tool.call` span 精确归属。
- 消息级 `ModelCallID` 已实施：ACP assistant message 继承本会话最近一次 usage 的 callId，content pipeline 写入 `model_call_id`，查询 DTO 和客户端装配器优先按它归属消息；缺失时回退 turn span 与时间窗。
- 服务端 `task-context` 已实施：Go `ContextReport` 装配器（请求来自 `llm.call`、工具来自 `tool.call`、内容只保留 ID）、权限与 `development_machine` owner 校验、`limit`/`offset` 分页；OpenAPI path/schema 已生成，Console `getTaskObservabilityContext` 已接入，页面优先用服务端报告、失败时回退现有 trace 装配。
- 真实压缩事件已实施：OTel recorder 与 projector 在 `summaries` token 增长时写入 `context.compacted` span event；页面优先显示「实测」，不再只依赖 used 下降推断。
- SkyBot 聊天 Inspector 已增加「上下文」Tab：按当前 Turn 的 observability taskId 解析 Run，使用同一 `ContextObservationView` 的紧凑模式；没有 Turn 或遥测时显示明确空态。
- 文件活动从已授权工具内容的结构化 `path`/`file_path` 提取，按工具类型标读取/写入/编辑/搜索，只接受 JSON 路径，不做字符串猜测；Agent 使用按显式 `agentExecutionId` 聚合请求数和 token，没有身份时不按名称推断。
- 明确未做：真实 OTel 后端联调（需要部署环境）；Agent 的组织层级展示（当前是显式身份的 usage 聚合，不是编队树）。
