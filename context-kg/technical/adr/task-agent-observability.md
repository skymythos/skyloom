---
type: Architecture Decision
title: Fusion 可观测性完整技术方案
description: 统一执行记录、Task/WorkNode/Agent 下钻、OTel 关联、指标与费用口径、数据治理、接口演进及分期验收，明确源码、原型和待实现边界。
tags: [architecture, observability, task, agent, trace, metrics, pricing]
status: draft
updated: 2026-10-26
sources:
  - resource: ../../../libraries/telemetry/model.go
    title: 当前 Span、用量、费用汇总与内容契约
  - resource: ../../../libraries/telemetry/backend.go
    title: 持久遥测查询与内容分离边界
  - resource: ../../../libraries/llm-pricing/README.md
    title: 已实现的统一 Token 和费用工具包
  - resource: ../../../components/control-plane/internal/observability/run/query.go
    title: 执行索引查询与全窗口汇总
  - resource: ../../../components/control-plane/internal/transport/httpapi/taskruntime/handler.go
    title: 当前 HTTP API 路由
  - resource: ../../../deploy/helm/fusion-harness/values.yaml
    title: 当前 Helm 默认观测配置
  - resource: ../../../output/observability-v2-demo/README.md
    title: 本地固定数据交互原型及历次验收记录（未入库附件）
  - resource: https://opentelemetry.io/docs/concepts/signals/traces/
    title: OpenTelemetry Trace 概念
  - resource: https://github.com/open-telemetry/semantic-conventions-genai
    title: OpenTelemetry GenAI 语义约定当前维护仓库
  - resource: https://langfuse.com/docs/observability/features/token-and-cost-tracking
    title: Langfuse 用量分桶与成本追踪
---

# Fusion 可观测性完整技术方案

## 1. 范围、决定与证据等级

可观测性围绕一次实际执行回答五个问题：执行是否完成、失败在哪里、时间花在哪里、哪些 Agent/模型/工具消耗了资源、证据是否完整可信。页面以业务执行组织，OTel 负责记录与关联，不能把 Span 清单直接当产品界面。

本方案整合 2026-09-29 的交互决定和费用工具包实现，供后续产品、前后端、运行时与测试共用。**本页整体为实施设计草案；用户已确认的产品决定继续有效，不代表全部能力已上线。** 2026-09-29 首次整理只修改文档；2026-10-26 SkyBot 采集链路实现另见第 20 节，本页其他设计状态不因此升级为已实现。当时工作区中上一轮实现尚未提交；当前提交与发布状态须另据 Git 与部署证据核实。

| 标记 | 含义 | 本页使用方式 |
| --- | --- | --- |
| 已确认 | 用户明确的产品决定 | 统一执行入口、WorkNode 子页面、事件归入 Trace、Agent 面板默认展开等 |
| 已实现 | 当前源码中可核对的能力 | Run 索引、基本 Trace/Metric 查询、费用工具包等；仍需单列运行验收 |
| 原型 | 固定数据 HTML Demo | 可以验证交互，不证明真实采集、授权或金额正确 |
| 待实施 | 本方案要求的新增或修正 | Events/Links DTO、多 Trace、字段完整性、精准正文关联等 |
| 历史验证 | 旧日期、旧环境的记录 | 不作为当前 GreptimeDB 部署或新公式的 E2E 证据 |

当前默认部署依据 [Helm 三环境方案](kubernetes-helm-environments.md) 和 Chart，使用 GreptimeDB + OTel Collector。原 ADR 中的 Victoria 默认部署、JSON-RPC 和 Agent Session 页面记录已移至[历史档案](https://github.com/SkyMythos-ai/fusion-harness/blob/3ddacd6f5089c71ee4e541810ee6019273b6612e/context-kg/technical/research/task-agent-observability-history-2026-08.md)。遇到旧文档冲突时，本页决定新的产品与数据合同，实际部署仍以当前 Chart 和运行证据为准。

## 2. 产品对象、身份与归属

### 2.1 业务执行与观测身份

`Observability Run` 是独立的观测索引，用户看到的名称是“执行记录”。`runId` 是稳定查询身份；`taskId`、对话轮次、Automation Run 等是来源身份。业务对象删除或 Runtime 退出，不应让仍在保留期内的观测索引和授权证据消失。

| 产品来源 | 一次执行的边界 | 详情组织 | 不做的身份替代 |
| --- | --- | --- | --- |
| Fusion Bot | 一轮请求处理/响应，关联所属 Conversation | 结果 → Agent 活动 → 调用链；可看相邻轮次 | Conversation 是容器，消息、模型调用都不等于一轮执行 |
| Tasks | 一次研发任务执行，保留 Workflow/定义版本 | Task → WorkNode → Attempt → Agent 执行实例 → 调用 | `stage` 是兼容协议名，页面使用 WorkNode |
| Fusion Agents | 一次 Automation Run，关联 Definition/Revision | Run → 节点/Attempt → Agent/调用 | 不强制依附 Bot Conversation 或普通 Task |
| Agent Sandbox | 执行环境上下文 | 作为环境筛选和定位入口 | 环境、Pod、原生 Session ID 都不是业务执行身份 |

上表是产品映射目标。当前后端仍有 `workflow`、`agent_cowork`、`development_machine`、`assistant` 等 `workloadKind` 以及 `sessions-*` 兼容接口；以明确的来源适配器映射显示名称，不能全库替换字符串，也不能把独立 Automation 自动算作已完整接入。

### 2.2 三类关系分开保存

1. **调用包含关系**：同 Trace 中的 `parentSpanId`，回答“谁调用了谁”。
2. **业务依赖关系**：Workflow 冻结 DAG 与调度事实，回答“哪个 WorkNode 依赖哪个节点、交接何种产物”。同父 Span 不代表没有业务依赖。
3. **跨执行因果关系**：Bot 发起 Task、异步委派或续跑，使用业务回执和 Span Links 指向另一 Trace/Span；不能把已结束的 Bot Turn 伪装成整个后台 Task 的同步父调用。

一个 Run 可关联多个 Trace；一个 Trace 的 Span 按 `(traceId, spanId)` 唯一标识。`agentId` 表示 Agent 定义身份，`agentExecutionId` 表示本次实例，`parentAgentExecutionId` 表示真实委派；不能按名称去重 Subagent。后三者为待完善的统一合同，当前 `SessionID` 仅保留为兼容关联。

不新建 Agent Session 产品入口。技术 Session 可在高级属性中出现，便于排障，但不作为默认导航或用户理解执行的必经层。

## 3. 页面设计要求与技术约束

页面与交互要求独立维护在 [Fusion 可观测性页面设计要求](../../business/observability-page-design-requirements.md)，该文档是默认状态、操作行为、视觉表达与页面验收的权威入口。本方案继续负责数据口径、关系模型、API、存储与权限；共享视觉/组件规则由 Console ADR 负责，避免重复维护。

### 3.1 Workspace 四个入口

固定为总览、执行记录、用量与成本、采集状态。Trace 检索归入执行记录，日志/事件归入 Span 详情。页面范围与导航见页面设计要求第2节。

### 3.2 执行列表

列表、图表、统计与下钻必须共享服务端筛选范围和截止点。身份检索、分页、摘要与返回行为见页面设计要求 P02；高级检索依赖本方案第10节接口演进。

### 3.3 Task 执行概览

保留结果、四项核心摘要与 WorkNode 列表，更多指标按需展开。首屏和节点图形要求见页面设计要求 P03，计算口径见本方案第7节。

### 3.4 WorkNode 独立子页面

按 runId、workNodeId、attempt 定位，支持 Task/节点切换；主 Agent 与全部 Subagent 面板默认展开且独立收起，逐请求上下文按需展示。行为与恢复要求见页面设计要求 P04及第12节。

### 3.5 Trace 调用链与 Span 详情

真实父子关系、共享时间轴、Trace/Span/Parent ID与证据范围不可丢失。交互见页面设计要求 P05；多 Trace、Events/Links和精准内容关联的数据要求见本方案第6、9节。

### 3.6 图形与桌面规范

数字、图标、图形与语义色共同表达，未知数据不能填零。阈值、异常态和四档桌面验收见页面设计要求第3、11、14节；实现遵守 [Console 前端规范](console-frontend-design-system.md)。

## 4. 系统架构与模块职责

```mermaid
flowchart LR
  B[Bot / Tasks / Automation 业务生命周期] --> R[PostgreSQL Run 索引]
  P[Control Plane Eino / Planning] --> N[llm-pricing 归一化与计价]
  A[Runner / Native ACP Adapter] --> N
  G[LLM Gateway 模型目录] --> S[调用使用的冻结价格快照]
  S --> N
  N --> O[telemetry Recorder / OTel SDK]
  O --> C[OTLP Collector]
  C --> T[GreptimeDB Trace / Metric]
  O --> D[受控内容采集：显式启用]
  D --> C
  R --> Q[鉴权 Query / 聚合 / 完整性]
  T --> Q
  Q --> U[Fusion Console]
```

图表示职责和目标数据路径，不表示每种来源都已端到端接入。内容通过独立逻辑平面和授权查询，不能通过普通 Trace 属性透传；是否共用 GreptimeDB 物理服务不改变这一边界。

| 层 | 当前责任/位置 | 目标边界 |
| --- | --- | --- |
| 业务生产者 | Control Plane Chat/Planning、Task Runner、原生 ACP | 产生稳定执行/调用身份与真实生命周期；不依赖观测查询完成才能执行 |
| 协议适配 | Eino、ACP `_meta["fusion/usage"]` | 解释原始包含关系、上报范围和累计/增量，版本化归一，不按模型名猜测 |
| 计价工具包 | `libraries/llm-pricing` | 纯函数、可复用、无数据库或账户扣款依赖 |
| 遥测库 | `libraries/telemetry` | Span/Metric/受控 Content、持久查询 Adapter、统一 Report |
| Collector | Helm Collector 配置 | 标准 OTLP 接收、过滤、批处理、重试、路由；明确各信号队列可靠性 |
| Run 服务 | `internal/observability/run` | 独立身份、持久聚合、查询、保留期限、清除墓碑 |
| Query 编排 | `internal/bot/task/orchestration` + HTTP handler | 授权后读取索引/遥测，合并生命周期与完整性，明确降级来源 |
| Console | `observability-api.ts` 与观测页面 | 仅消费业务 DTO；不解析数据库列或重新实现计费公式 |

业务终态以业务生命周期/Run 索引为准；部分 Trace 不能把已失败执行改成“成功”或“仍运行”。持久聚合不得被更不完整的回流覆盖，终态后仍允许迟到 Span 在有界窗口内补齐用量。

## 5. 执行生命周期、采集与去重

```mermaid
sequenceDiagram
  participant Biz as 业务执行
  participant Run as Run 索引
  participant Adapter as Runtime / Adapter
  participant Cost as llm-pricing
  participant Store as OTel / Collector / 存储
  Biz->>Run: Ensure 执行身份、来源和权限归属
  Biz->>Adapter: 执行 + trace context + 冻结配置
  Adapter->>Store: WorkNode / Agent / 调用开始
  Adapter->>Cost: 原始用量 + 包含标志 + 价格快照
  Cost-->>Adapter: 规范分桶 + 费用状态/分项
  Adapter->>Store: 调用结束 + 唯一调用标识 + 用量/费用
  Biz->>Run: 业务终态（不等待遥测查询）
  Store-->>Run: 异步查询投影并补全聚合
```

### 5.1 每个调用只核算一次

- 传输重试按 `(traceId, spanId)` 幂等；模型调用核算另以稳定 `modelCallId` 去重，工具尝试以 `toolCallId + attempt` 区分。目标身份必须在调用开始生成，不能在重传时生成新 ID。
- 一个真实重试请求可能消耗 Token，应该单独计入；同一次请求的多条 streaming usage、最终快照、Turn 累计回执不能再各算一次。
- Adapter 必须声明 `scope=model_call|turn` 与 `delta|cumulative`。同作用域累计值只允许按已确认游标差分；断流重连或游标丢失时标记不确定，不静默相减负数或猜测。
- 父 Task、WorkNode、Agent 的聚合是调用的归属视图，不作为新收费项再叠加。使用模型/工具直接调用作为事实；“叶子”指计量拥有者，不能仅靠有没有子 Span 判断。
- Provider 成本只有确认属于当前调用且币种、数值合法才整体采用。Turn 累计成本只做有证据的兜底，不能与逐调用金额相加。

当前已有模型级 usage 与 Turn 兜底逻辑，但跨全部来源的稳定调用 ID、重复事件核验、恢复后的去重和水位仍需统一验收。

### 5.2 时间与上下文传播

通过 W3C Trace Context 在控制面、Runner 与受控子调用间传播；上下游使用可信业务归属，不接受客户端自报 Workspace 作为授权。耗时优先使用调用本地测量，跨主机时间条保留时钟偏移异常标记，不裁剪成伪造的合法耗时。

开始、首 Token、结束、排队、审批等待、取消受理与实际退出是不同事实。只有实际采集的时刻才能派生 TTFT、生成速度或等待分解；当前缺失时间回退导致的零时长须增加 `timingStatus` 修正，不能靠 UI 猜测。

## 6. OTel、领域字段和读模型演进

### 6.1 标准与自定义边界

采用标准 OTLP 传输不等于所有属性已经符合某一版 GenAI 语义约定。`traceId/spanId/parentSpanId`、Span Event 和 Span Link 遵循 [OTel Trace 模型](https://opentelemetry.io/docs/concepts/signals/traces/)；业务 WorkNode、执行归属、上下文和费用状态使用受控 `fusion.*` 属性，不伪称标准字段。

GenAI 文档已迁移到 [官方维护仓库](https://github.com/open-telemetry/semantic-conventions-genai)。实施时固定 schema/约定版本和 adapter 版本，建立字段映射测试，不在上线时自动追随最新字段名。

当前内部 `TokenUsage.Input` 是排除缓存的输入，OTel 导出仍直接写同值到 `gen_ai.usage.input_tokens`。**这属于兼容债务，不能直接向第三方宣称标准语义已完全对齐。** 新出口应单独映射标准需要的总量和细分字段，并携带归一化版本；内部 DTO 不因出口适配而再次扣除缓存。Langfuse 对 OTel 输入细分有自身归一化，接入前须验证不会二次扣减，见[官方说明](https://langfuse.com/docs/observability/features/token-and-cost-tracking)。

### 6.2 建议新增的领域字段（待实施）

| 对象 | 当前基础 | 待补合同 |
| --- | --- | --- |
| Run | Run/Task/Workspace、来源、状态、Trace ID、期限、聚合、费用是否已知 | 多 Trace 索引、业务来源身份、字段覆盖、版本归因、更新时间/水位 |
| Span | ID/ParentID、WorkNode/Attempt、Session/ToolCall、时间、属性、Token、Cost | 每 Span TraceID、ModelCallID、Agent 实例身份、Events、Links、时间/用量完整性 |
| Agent 实例 | 来源相关 Session 与角色信息 | 实例 ID、Agent 定义/版本、父实例、所属 WorkNode/Attempt、直接调用集合 |
| ContentRecord | MessageID、Sequence、WorkNode/Session、正文、来源、截断 | TraceID/SpanID/ModelCallID/ToolCallID 精确关联、采集阶段、内容可见范围 |
| ContextSnapshot | 占用量、有效容量与分项已写入 `llm.call` / `agent.turn` 的 `fusion.context.*`（见第 19 节） | 请求 ID、测量时刻/方法、证据来源 |
| Aggregation | Token/CostSummary 与 Run 聚合版本 | 归一化版本、来源/完整性、重复排除数、全窗口范围、更新水位 |

逻辑示例，尚非已生成的 API DTO：

```json
{
  "runId": "run-example",
  "traceId": "0123456789abcdef0123456789abcdef",
  "spanId": "0123456789abcdef",
  "parentSpanId": "fedcba9876543210",
  "workNodeId": "verify",
  "attempt": 2,
  "agentExecutionId": "agent-exec-example",
  "timingStatus": "complete",
  "usageStatus": "partial",
  "normalizationVersion": "fusion-usage-v2",
  "events": [],
  "links": [],
  "contentRefs": []
}
```

同一 Run 多 Trace 必须分别保持根、时间轴和复合 ID，不能用首个 Trace ID 给所有 Span 重新冠名。生产接口分页返回 `hasMore`、完整性与稳定游标，不能截到固定数量后宣称完整。

## 7. 指标字典与汇总口径

所有指标同时定义对象、时间范围、分子/分母、缺失语义和下钻目标。执行成功是运行结果，不等于质量评价通过。

| 指标 | 计算口径 | 展示/证据要求 |
| --- | --- | --- |
| Task/Run 成功率 | completed / (completed + failed)，同来源/范围/截止点 | 显示分母；运行中、取消、未知单列；0 分母显示“—” |
| 失败率 | failed / (completed + failed) | 与成功率同分母，点击筛选失败执行 |
| WorkNode 结果 | 节点最终业务结果；另列各 Attempt | 重试成功不隐藏先前失败；“成功节点数/已终态节点数”不能写 Task 成功率 |
| 墙钟耗时 | 结束时刻 − 开始时刻 | Task 不等于并发节点耗时之和；失败/取消可有已知耗时 |
| 节点/Agent 耗时 | 各自经过时间；含等待时明确标签 | 活跃执行、排队、等待的拆分需真实时间段证据 |
| 工具调用总次数 | 去重后的实际调用尝试数，包含重试 | 同时显示失败数、重试数；按工具/Agent/WorkNode 下钻 |
| 工具成功率 | 成功的终态尝试 / 已知成功或失败的终态尝试 | 取消、未结束、缺失结果另列，不能共用 Task 分母 |
| 模型调用数 | 去重后的实际模型请求数 | 失败请求有 usage 仍计资源；只有开始无结束标记不完整 |
| Subagent 数 | 去重 `agentExecutionId`，排除主 Agent | 定义数、实例数和嵌套委派数不能混用；无身份时未知 |
| 总 Token | 未缓存输入 + 缓存读 + 缓存写 + 含推理输出 + Unclassified | Reasoning 不额外加；无 usage 不是 0；不能从字符数冒充实际计费 Token |
| 上下文利用率 | 单次请求占用 Token / 当次有效上下文容量 | 容量/占用缺失即未知；超容量不截成100%；不能用累计 Token 作分子 |
| 上下文峰值 | 范围内有效请求比值的最大值 | 不累加 Agent 百分比；注明已采集请求数/已知模型调用数；范围不全写“已采集峰值” |
| 缓存命中占比 | cacheRead / 包含缓存的输入总量 | 0 分母未知；这是输入 Token 比例，不是请求命中率 |
| TTFT / 生成速率 | 首 Token−请求起点；可见输出 Token/生成时间 | 仅流式且时间、用量齐全时计算；推理输出是否包含需明示 |
| P50/P95 | 服务端同范围、同样本类型的有效耗时分位数 | 返回样本数和范围，不能平均各节点或各页的 P95 |
| 费用 | 同调用的可信上游总额或冻结价估算，再按唯一调用归属汇总 | 保留币种、来源、分项和覆盖；不能把 parent 聚合再次计费 |
| 质量 | 独立评价结果及方法、版本、评价者 | 没有评价显示未评价，不拿执行成功率替代答案正确率 |

当前 `CostSummary.Calls` 表示有已知金额的调用数量，`UnknownCalls` 表示未完整计价的调用数量；partial 调用会同时进入两者，**二者不能相加当总调用数**。展示计价覆盖应以可去重的模型调用总数及完整计价调用数为分母/分子，或补独立字段；缺失调用连分母都无法确定时，标记覆盖未知。

任务与 WorkNode 汇总包含下属 Agent，Agent 面板仅计算直接调用；分组之间不能跨层相加。上下文不适用普通相加；时间区间重叠也不能相加为墙钟时间。未归属的已知调用保留“未归属”组，不能从总量消失。

## 8. Token 与费用统一工具包

### 8.1 入口和价格来源（已实现）

工具包为 [`libraries/llm-pricing`](../../../libraries/llm-pricing/README.md)，公开 `Normalize(Usage)`、`Estimate(Usage, Snapshot)` 和 `PriceBuckets([]TokenBucket)`。Control Plane Chat、Planning、Native ACP、Runner ACP 共用；Console 不实现第二份公式。详细 Java 参考与实现证据见[公式对照](../research/llm-token-cost-normalization-2026-09-29.md)。

Gateway 提供模型目录价格，模型/配置 revision 冻结为调用使用的 Snapshot；工具包只接收用量和已解析的价格，不获取凭据、不查询 Gateway、不扣款。切换模型或价格必须生成新快照，历史 Trace 继续读取写入时结果。

### 8.2 归一化和公式

令 I 为包含缓存的输入总量，O 为包含推理的输出总量，Cr/Cw/R 分别为缓存读取、缓存写入、推理。普通输入为 `I−Cr−Cw`；有独立推理价时普通输出为 `O−R`。Eino 设置输入包含缓存；Pi ACP 输入本来排除缓存。包含关系必须由 Adapter 明示。

```text
单项费用 = HALF_UP(Token数量 × 每百万Token美元单价 / 1,000,000, 12位)
已知总费用 = 各个互斥计费桶的单项费用之和

有独立推理价：输出费用 = 普通输出桶费用 + 推理桶费用
推理已含在输出且无独立推理价：整个输出按输出价计一次
推理不含在输出且缺推理价：该桶缺价，不默认免费
```

负 Token、子桶超过总量、int64 溢出、非法价格、明确的非 USD 或非 USD/1M 单位返回 unknown/原因。0 单价当前代表未配置；确认免费需要未来独立合同。Unclassified 没有可确认的单价时，不能把五类桶估算宣称为整次调用的完整账单。

合成验收：I=1,000、Cr=800，普通输入 $10/1M、缓存 $1/1M，费用为 `$0.0028`；不能重复得到 `$0.0108`。再加 O=500、R=100、输出 $20/1M，推理同输出价时总额 `$0.0128`；独立推理价 $30/1M 时为 `$0.0138`。这些是测试价格，不是当前模型报价。

### 8.3 费用状态与可解释性

| 状态 | 条件 | 页面要求 |
| --- | --- | --- |
| complete | 已纳入核算的所有正用量桶都有有效价格/可信调用总价 | 显示金额与来源；供应商只报总价时不伪造分项 |
| partial | 一部分桶可计价、一部分缺价 | 显示“已知费用”及缺价桶；保留已知小计，不能当完整费用排序依据而不标注 |
| unknown | 无有效可计价用量/价格、合同异常或未采集 | 显示具体原因，“—”不等于 `$0` |

按调用展示实际桶数量、有效单价、币种/单位、价格 Release ID、费用来源、缺价项、是否仅估算；当前 Breakdown 已有金额/状态/原因/ReleaseID，单价明细及完整快照查询尚需补 API。运行完整性与费用完整性独立；调用部分采集时，桶 complete 不自动说明执行成本完整。

`PriceBuckets` 接受显式命名的 TTL/多模态桶，可复用算术；它不会自动识别重叠、长上下文档位、地域或时段价格。不得硬编码 Java 项目的模型名前缀、缓存默认倍率、租户折扣或缺缓存价免费特例。若未来接入规则，先确定本次调用有效单价并固定规则版本。

当前金额对外仍是 float64 兼容字段，单项计算在转浮点前完成十进制舍入；持久账本若要求端到端精确合计，应另立 decimal/string 合同。旧 Runtime Run 汇总还有按总用量重新估算的路径，与逐调用舍入之和可能有末位差异；目标改为保存并汇总调用级结果，不用新价格重算历史。

## 9. 日志、事件与输入输出证据

Span Event 表示一个调用内部带时间戳的事实，例如重试、压缩、限流或工具进度；它不是新的收费调用。关联日志是独立信号，通过可信 `traceId/spanId/runId` 关联；没有 ID 的记录标记为未关联，不按时间相近自动挂靠。

目标交互：树行显示事件计数/异常图标 → 选中 Span → 查看该 Span 自身事件与关联日志；不把子 Span 事件重复复制给父 Span。事件按时间和稳定序列分页，保留 severity、名称、受控属性和原始定位信息。当前 Collector 只配置受控 Content 与知识质量两类 logs pipeline，通用应用日志被过滤，并非已经提供任意执行日志查询。当前公开 Span DTO 未有 Events/Links；需贯通 OTel、存储适配、查询 DTO 和 UI 后才能交付。

Prompt、回复、工具参数、命令输出、Diff 属于受控内容平面。当前 ContentRecord 缺少显式模型调用/Span 关联，不能把整个 Turn 的文本标成某次模型请求。新增关联后才支持精确消息列表；每条内容保留来源、采集范围、截断、长度/hash、脱敏与无权限状态。

正文默认不采集；启用也不等于能读取供应商隐藏系统提示或 Runtime 内部最终 wire envelope。前端显示实际可证实的内容范围，不能把可见摘要叫作完整上下文。全文搜索和评价样本必须复用内容授权与审计，不把正文塞进 Span attributes、Metric labels 或 URL。

## 10. 存储、查询和接口演进

### 10.1 数据面分工

PostgreSQL 持有 Run 索引、来源归属、生命周期、恢复、期限与清除墓碑；统计事实与汇总统一由 GreptimeDB 提供，边界以[三类执行统计决策](execution-statistics-greptimedb.md)为准。GreptimeDB 同时持有持久 Trace/Metric 和受控内容流水线。浏览器通过控制面授权 DTO 查询，不直连数据库，不暴露 SQL 或供应商存储模型。

当前 `Backend.QueryTask(TaskQuery{WorkspaceID, TaskID})` 是查询边界，内容另走 `ContentBackend`，清除是可选 `Purger`。目标扩展为 Run/多 Trace/Span 查询时仍将查询语言与表结构封装在 Adapter，不能让 Session 页面或费用组件直接拼数据库查询。

### 10.2 现有接口基线

当前统一前缀为 `/api/v1/observability/`，不是旧 JSON-RPC：

| 方法与路径 | 当前用途 |
| --- | --- |
| GET `runs-list` / `runs-get` / `runs-resolve-task` | 执行列表、详情、Task 解析 |
| GET `workspace-overview` / `workspace-heatmap` / `workspace-model-cost` | Workspace 时间窗口汇总 |
| GET `status` | 当前健康与索引证据；不等于全链路采集验收 |
| GET `sessions-list` / `sessions-get` | 兼容会话聚合，不代表新产品入口 |
| POST `task-overview` / `task-trace` / `task-metrics` / `task-content` | 存量 Task 明细/内容读取 |
| POST `runs-purge` | 有授权的清除 |

高级筛选、Trace/Span 精确搜索、多 Trace、事件/Links、Agent 明细与 ContextSnapshot 为新增查询能力；先更新 OpenAPI 和生成合同，再补 handler/服务/adapter/前端。读取 API 的 GET 化按 [HTTP Query/Command ADR](http-query-command-api.md) 渐进迁移，不能仅在文档中宣布已完成。

### 10.3 目标查询约束

Query 统一 workspace、来源、执行结果、时间半开区间 `[from,to)`、时区和版本条件，返回 `asOf`、实际范围、样本数、字段覆盖和数据来源。排序稳定，分页使用可恢复游标；与当前 offset/limit 兼容阶段要明确版本。

精确 ID 查询先在授权范围内解析关联，不能跨 Workspace 搜索后再过滤。全文/高级谓词采用白名单，参数化查询；限制范围、页大小、并发和查询预算。树骨架、Span 详情、正文、事件、属性分别按需加载，避免一次传回全部敏感内容和大属性。

现有 Run Query 最大范围 90 天、limit 最大 100。新增数值阈值、保存视图、准确分位数和跨 Span 条件不能靠下载所有页在浏览器算。为 `workspace+time/source/status/model` 和 `(traceId,spanId)` 建立与存储匹配的索引/投影；实际索引、缓存 TTL 和负载目标按测量确定，不把设计数字冒充性能证明。

## 11. 完整性、降级与生命周期保留

| 场景 | 执行结果 | 观测呈现 |
| --- | --- | --- |
| 执行成功，遥测仍在传输 | completed | partial，显示已到达范围与刷新状态 |
| 执行失败，Trace 完整 | failed | available；错误可定位 |
| Backend 故障，PG 索引可读 | 原业务状态 | degraded；明确显示索引/Runtime 兜底来源 |
| 有 Span，缺 usage/开始时间 | 独立显示 | 字段级缺失，费用/时间分别未知 |
| 明细保留期已过 | 保留索引结果 | expired，不用空树表示没有调用 |
| 管理员清除 | 保留审计墓碑 | 已清除、操作者/时间按权限可见 |

当前合同具有 available/partial/degraded/expired。Query 编排仅在 `ErrTelemetryNotFound` 等特定路径回落索引；其他后端错误仍可能返回查询错误，尚未统一实现“Backend 故障自动返回 Runtime 报告”。上表描述目标交互，实施须保留错误类别而非吞掉错误。目标进一步提供独立 `timing/usage/cost/content/relations` 覆盖。业务终态、遥测可用性、价格覆盖与内容授权不能压成一个绿色状态。

Run 服务当前声明明细 7 天、索引 90 天；Chart 的 Collector 配置向存储声明 Trace 7 天、Metric 30 天、Content 7 天、知识质量事件 30 天 TTL。配置证据见 [collector-greptimedb.yaml](../../../deploy/helm/fusion-harness/files/observability/collector-greptimedb.yaml)。运行环境的实际表 TTL、已有表是否继承新配置及备份/恢复仍须检查，不能把应用查询期限当作物理删除证明。删除业务对象不自动删除合法保留的观测数据。

Collector/Exporter 有界队列、重试、丢弃计数和清晰水位；队列满或出口故障不无限占用业务内存。需要可持续重放时基于有持久化证据的 journal/outbox 和幂等键建设，不能把“SDK 非阻塞”表述为“零丢失”。按信号检查队列配置，知识质量流水线有持久队列不代表 Trace/Metric 全部具备相同保证。

默认目标是业务执行调用完整保留；规模化若采样，执行结果/用量账本与采样 Trace 分离。采样样本不能用于精确总费用和成功率；返回采样信息，保证用户知道数据范围。

## 12. 采集状态与可观测系统自身监控

采集状态按层回答：执行是否建索引、生产者是否发出、Collector 是否接收、存储是否写入、查询是否可读、字段是否齐全。单纯 Backend Health 成功只能证明检查点可达。

目标面板显示最后成功时间、导出失败、队列积压/丢弃、写入延迟、查询失败率、孤立 Span、缺开始时间比例、模型 usage 覆盖、价格覆盖、内容捕获开启与授权状态。统计必须标明来源、时间窗口和分母。

Canary 需要生成唯一的非敏感执行身份，从真实生产者经过 Collector 写入，再经同一控制面查询读回并核对 TraceID、父子关系、Token、费用和字段状态。分别报告：配置检查、组件健康、合成链路往返、真实协议调用、认证用户业务 E2E；不互相替代。

不把 Kubernetes CPU/内存运维指标混入 Agent 成功率。运维指标可以帮助定位环境问题，但属于环境诊断维度。

## 13. 权限、隐私与清除

所有读取都以当前授权主体、Workspace 与执行来源做服务端校验；产品来源不同可能有不同 owner/service-user 规则，不能统一放宽成“Workspace 成员都能读任何私人对话”。默认普通追踪不含正文。

正文当前要求显式 `reveal=true`，并进行管理员/Run owner 与来源相关的二次授权；development_machine 读取还有 owner 限制。正文独立开关、读取授权和访问审计；目标要求审计不可用时失败关闭。当前实现是“配置 AuditWriter 后写入失败则拒绝；AuditWriter 为 nil 时允许继续”，生产接线和启动门禁须补验，不能声称所有路径已经强制审计。持久指标标签禁止包含 Prompt、用户文本、Secret、任意文件路径；Trace/内容采用受控脱敏和体积限制。技术 ID 是定位信息，不是权限凭证。

当前清除需要 Workspace Admin 并满足执行来源权限，先调用可选 `Purger`，成功后写 PG 墓碑。**GreptimeDB 当前只立即删除独立 Content 表；默认原始 Trace 表 append-only，元数据继续按 7 天 TTL 到期。** 不能把这个操作表述为“所有原始 Span 已物理删除”。目标返回内容删除、元数据隐藏、元数据预计到期分别的状态；若产品要求立即物理删除全部遥测，需要存储方案另行满足后才能承诺。清除失败应可重试，补 pending/failed/completed 与幂等请求；迟到内容和索引回流不得绕过墓碑重新可见。

分享链接仅携带定位参数，接收者仍实时鉴权。导出和评价样本使用相同权限/脱敏，不因转为 CSV 或保存到实验而绕开内容治理。

## 14. Langfuse 对照与后续产品能力

Fusion 借鉴可观测产品的问题定位路径，保留自己的业务对象、权限与 UI。已有对照见[Agent/LLM 交互研究](../research/agent-llm-observability-ux-benchmark-2026-09-29.md)。本次重新核对了 Langfuse 官方 Token/Cost 文档；其他比较保留该研究的文档证据边界，未实测第三方登录态产品。

| 优先级 | 补齐能力 | Fusion 用户价值与实现前提 |
| --- | --- | --- |
| P0 | 统一执行检索、可解释树与时间轴 | 找得到异常，知道每个 Span 属于哪个业务对象；需稳定身份和服务端筛选 |
| P0 | 输入输出/工具/检索证据、Events/Links | 看懂调用发生了什么；需精准关联与正文权限 |
| P0 | Token/费用分项、上下文覆盖、缺失时间 | 回答贵在哪里、慢在哪里；缺数据不填零 |
| P1 | 保存视图、版本归因、两个执行对比 | 定位回归；Agent/Workflow/模型配置/代码版本分别冻结，价格版本不是 Prompt 版本 |
| P1 | 就地人工反馈、注释和通用评价 | 运行完成与内容正确分开；复用知识质量已有局部能力，不宣称已存在通用平台 |
| P1 | 阈值告警和趋势 | 固定统计口径、最小样本、持续窗口、去重/冷却、恢复与权限，再接通知服务 |
| P2 | 问题样本 → 数据集 → 受控实验 → 回归 | 样本脱敏且可追溯；有副作用工具须隔离回放，生产样本比较不等于因果结论 |

Langfuse 若作为可选后端/评价能力接入，放在独立 Adapter 内；不成为业务执行同步依赖，不让其项目/内部 ID/API Key 成为 Fusion 公共合同。Prompt 管理仍由现有冻结与版本权威决定，不自动迁移到第三方。

## 15. 当前能力矩阵与实施顺序

| 能力 | 当前状态 | 下一步 |
| --- | --- | --- |
| PG Run、基本查询、生命周期回流 | 已实现 | 统一来源映射、多 Trace 与字段覆盖 |
| GreptimeDB/Collector Helm 默认配置 | 已实现配置 | 按当前环境核实队列、TTL、Canary、真实来源往返 |
| Trace 树/瀑布 | 正式 Task 页已有，Run 页仍有平铺 | 复用共享树与详情，保留来源适配器独立 |
| 新四入口、WorkNode 子页面、Agent 图形/默认全展开 | 已确认且原型验证 | 接正式 API 与权限后按桌面门禁验收 |
| Trace Events/Links、跨 Trace 关联 | 原型；正式 DTO 未完整表达 | 从生产者到存储到 API 全链路补齐 |
| 费用工具包与主要调用入口 | 上一轮源码/测试已完成、未部署 | 出口语义版本、快照单价展示、逐调用精确聚合、历史边界 |
| partial 费用状态 | 已进入 Breakdown/OTel/汇总 | OpenAPI/前端完整显示金额、缺价和覆盖，不只看 available |
| Subagent 统一身份/请求上下文快照 | 原型；部分底层信号存在 | 跨来源实例归属与逐请求合同，不能由总 Token 推算 |
| 精确逐调用内容、全文检索 | 独立内容平面存在，关联/高级检索不足 | 内容引用、审计、分页、受控索引 |
| 通用评价/实验/告警 | 设计/局部模块基础 | 独立领域合同和验证，不先上空页面 |

实施按可验收切片推进，每一片包含生产者、存储、查询和交互，避免只补页面字段：

1. **P0-A 数据可信**：统一来源/实例/调用身份，冻结归一化版本，补时间完整性、Events/Links/多 Trace、正文精确关联；费用工具包复用，明确标准出口转换及历史语义。以合成与真实协议样本验收。
2. **P0-B 用户可用**：统一执行列表、Task 概览、WorkNode 子页面、Agent 面板、Trace 树/详情、费用与采集状态；所有下钻与 URL 恢复、权限、未知/失败状态闭环。
3. **P1 分析协作**：高级筛选与保存视图、版本对比、质量反馈、趋势告警。建立全窗口服务端统计，标明覆盖与样本。
4. **P2 工程闭环**：治理样本、受控实验、回归与性能容量治理，明确隔离、费用预算与清除/保留。

本方案不承诺工期、吞吐或成本 SLA。具体实现以字段清单、版本兼容和验收证据为完成标准。

## 16. 验收矩阵与发布要求

| 场景 | 必须观察到的结果 |
| --- | --- |
| Bot 发起后台 Task | 两次执行独立终态、回执/Link 可跳转，不伪造跨执行父子 |
| 并行 WorkNode + 重试 + 嵌套 Subagent | 时间重叠正确，尝试可追踪，实例数/调用数/Token/费用不跨层重复 |
| 相同 usage 经 Eino/Pi 输入 | 包含关系归一后桶、总量和费用相等 |
| 缓存读/写、含推理/独立推理 | 互斥计价；12 位 HALF_UP；零、负值、溢出、缺价、错误币种各自正确 |
| Provider 只给总价 | 总额整体优先，分项不可用，不重复加目录估算 |
| 流式中断、重复投递、累计 usage、恢复重放 | 同调用只计一次，真实重试可计多次，无法确认时标记不完整 |
| 起点缺失/乱序/时钟偏差/只有计划 Span | 不显示伪造0ms/完整树，不覆盖 Run 业务终态 |
| Collector/数据库停机与恢复 | 执行继续；明确降级；队列/丢弃可见；恢复不重复计量 |
| 多 Trace、父缺失、循环、过滤 | 复合 ID 正确、祖先可定位，坏数据显式呈现 |
| 价格更新、Runtime删除、业务删除、明细到期 | 新执行用新快照，历史不静默重算，保留索引并给出准确状态 |
| 正文关闭、无权限、审计故障、清除竞态 | 不泄露正文；审计配置强制/失败关闭；清除墓碑阻止迟到数据复活，区分已删正文与等待 TTL 的元数据 |
| 全窗口检索与分页 | 表、图、分母一致；跨页不重复/遗漏；未知费用不伪装完整 |
| 四档桌面与键盘 | 1024/1440/1920/2300px 核心操作可达，局部滚动，选择器/折叠/弹窗回焦正确 |
| WorkNode 切换 | Task/节点/Attempt 身份一致，Agent 默认全开且互不影响，快照按需，URL 可恢复 |

上一轮费用实现已运行相关 Go 测试/vet、前端 187 文件 1,543 项测试、TypeScript/production build；那是公式接入与前端计算的验证，不等于本方案全部能力验收。原型截图和浏览器记录只证明固定数据交互。本次文档整理只运行结构、链接和 diff 检查，没有重新执行付费模型、认证 E2E 或部署。

上线前应选择干净构建快照，保留旧查询读取能力，先部署可读新旧字段的消费者，再部署新生产者。新增归一化版本与旧事件并存验证；历史字段语义不足时标记 legacy/unknown，不批量猜测转换。灰度对比同一合成/真实受控调用的业务结果、Span 数、Token、费用和聚合，回滚不修改已写入历史。

## 17. 源码证据与相关文档

| 主题 | 当前证据入口 |
| --- | --- |
| Run 身份、期限、聚合、查询 | [service.go](../../../components/control-plane/internal/observability/run/service.go)、[query.go](../../../components/control-plane/internal/observability/run/query.go)、[postgres.go](../../../components/control-plane/internal/observability/run/postgres.go) |
| HTTP、权限、内容审计 | [handler.go](../../../components/control-plane/internal/transport/httpapi/taskruntime/handler.go)、[observability.go](../../../components/control-plane/internal/transport/httpapi/taskruntime/observability.go)、[内容审计](../../../components/control-plane/internal/transport/httpapi/taskruntime/observability_content_audit.go) |
| Run 生命周期与部分 Trace 合并 | [observability_projection.go](../../../components/control-plane/internal/bot/task/orchestration/observability_projection.go)、[manager.go](../../../components/control-plane/internal/bot/task/orchestration/manager.go) |
| Trace/Content/Cost DTO 与 Backend | [model.go](../../../libraries/telemetry/model.go)、[backend.go](../../../libraries/telemetry/backend.go) |
| OTel 导出、持久读回与投影 | [otel.go](../../../libraries/telemetry/otel.go)、[stored.go](../../../libraries/telemetry/stored.go)、[http_backend.go](../../../libraries/telemetry/http_backend.go)、[projector.go](../../../libraries/telemetry/projector.go) |
| 计价与协议入口 | [llm-pricing](../../../libraries/llm-pricing/README.md)、[runtime_observability.go](../../../components/control-plane/internal/bot/chat/runtime_observability.go)、[native_session_telemetry.go](../../../components/control-plane/internal/bot/chat/native_session_telemetry.go)、[planning.go](../../../libraries/telemetry/planning.go)、[ACP driver](../../../components/agent-runner/internal/driver/acp/driver.go) |
| Console 当前数据合同与页面 | [observability-api.ts](../../../components/console/web/src/lib/observability-api.ts)、[Token helper](../../../components/console/web/src/lib/observability-tokens.ts)、[Run 页面](../../../components/console/web/src/pages/observability-runs-page.tsx)、[执行详情页面](../../../components/console/web/src/pages/observability-execution-page.tsx) |
| 当前部署基线 | [Helm values](../../../deploy/helm/fusion-harness/values.yaml)、[Collector](../../../deploy/helm/fusion-harness/files/observability/collector-greptimedb.yaml)、[部署 ADR](kubernetes-helm-environments.md)、[GreptimeDB 存储决策](../observability-greptimedb-redesign.md) |

CodeGraph 本轮 sync 后状态 complete（3,535 文件、53,770 节点、pending 0）；以 QueryObservabilityRuns、GetObservabilityRun、aggregateFromRunReport 和 Backend.QueryTask 定位查询链，并核对明确源码。动态派发图含测试实现，未当作运行态调用证明。

相关：[产品领域模型](../../business/product-strategy-and-domain-model.md)、[Console 规范](console-frontend-design-system.md)、[费用研究](../research/llm-token-cost-normalization-2026-09-29.md)、[交互对照](../research/agent-llm-observability-ux-benchmark-2026-09-29.md)、[历史档案](https://github.com/SkyMythos-ai/fusion-harness/blob/3ddacd6f5089c71ee4e541810ee6019273b6612e/context-kg/technical/research/task-agent-observability-history-2026-08.md)、[知识质量 OTel](knowledge-quality-otel-hooks.md)。本地 Demo 属于未入库附件，正式实施与验收不得仅依赖其可用性。


## 18. 2026-09-29 独立 Worktree 首批实施状态

本节区分方案目标与当前成果，不表示第 16 节全量场景已经完成。工作区 `.worktree/observability-console`，分支 `codex/observability-console`，基线 `e3435527`；首批实现与本地验证已完成，提交及合并状态以 Git 记录为准，尚未发布，主工作区其他任务的原有改动保留。

| 范围 | 本轮实现 | 尚未覆盖 |
| --- | --- | --- |
| 页面导航与执行记录 | 四个入口；服务端业务标题/执行 ID/索引 Trace ID 搜索；分页总量同口径；列表摘要和返回筛选；旧 Task 观测 URL 进入统一执行详情 | 全局 Span ID 与子 Span 条件检索未实现；完整度筛选明确仅当前页；非主 Trace 尚未进入 Run 索引 |
| 执行与 WorkNode | 结果/四指标/更多指标；独立 WorkNode 页与 Task/Attempt 切换；Agent 面板默认全开、独立收起；语义色/Token 条/上下文环 | 真实 Agent 实例和 context 快照上游尚不完整，缺失显示未采集；汇总 Span 面板统计采集记录，不能冒充实际调用数 |
| Trace | 逐 Span Trace ID、Parent、ModelCall ID、同 Trace 树、公共时间轴、未知时间、过滤保留祖先、父/失败定位与深链；运行事件投影显式标识 | 全局跨执行 Trace 检索仍依赖 Run 的索引主 Trace；DAG 业务依赖不推断为父子 |
| Events/Links 与正文 | Greptime 原生 JSON 解码，缺失/空数组区分；Victoria FOLLOWS_FROM 保留 Link；正文仍走显式 reveal API，存储已有 Trace/Span 关联透传 | ClickHouse 嵌套 Events/Links 尚未适配；普通应用日志未全量接入；无 Span 关联的正文仅显示执行边界内容 |
| 重试与费用 | WorkNode 按 ID+Attempt 独立汇总；Task 保留全部重试消耗，节点结果按最新尝试；共享 llm-pricing、部分已知金额和缺价状态贯通 | 历史存量不回填；聚合 usage 估算与逐请求固定精度累加的舍入差异仍见费用研究；未验证实际网关/Greptime 联调 |
| 总览/采集 | 保留真实统计与索引/明细后端探测；缓存/未分类 Token 纳入总量；成功率与分母共同呈现 | 延迟图标明最近记录样本，不声称全窗口 P95；周/小时热力只比较，日期图下钻；采集页不宣称具备 canary/积压/丢弃监控 |

前端实现：[统一执行详情](../../../components/console/web/src/pages/observability-execution-page.tsx)、[Trace Explorer](../../../components/console/web/src/components/observability/trace-explorer.tsx)、[Agent 消耗](../../../components/console/web/src/components/observability/execution-metrics.tsx)。本地浏览器验收入口为 [production dist + 固定 API fixture](../../../components/console/web/fixtures/observability-preview.mjs)，不连接 Control Plane；其可视化 Agent/context 是明确标识的测试数据。

验证：前端全量 189 文件 / 1564 测试通过；最终交互补充后 66 项相关/共享合同、旧入口接入后 91 项相关测试通过；TypeScript 与 production build 通过。Go 定向 8 包通过，telemetry vet 通过；OpenAPI lint/bundle/Go+TS 生成一致性通过。构建仍有已有大 chunk 和 Monaco source-map 警告。

真实浏览器：5 个页面（总览、列表、Task、WorkNode、Trace）×4 档桌面，document/body 宽度均等于 1024/1440/1920/2300，无页面横向溢出；宽表/调用树保持局部滚动。键盘验证 Agent Space 独立展开、Tabs 箭头切换、摘要 Escape 回焦、节点切换、失败叶子/父定位、事件、刷新恢复与返回筛选。生产 computed style：context 环 `rgb(5,150,105)`，失败 `rgb(185,28,28)`。证据位于本地 `output/playwright/observability-p0/`，不代表已认证真实业务 E2E。生产环境、真实 Gateway 价格与 Collector/Greptime 往返未验证。

文档检查：OKF 基础结构通过（121 概念、10 索引）；仍报告基线已有的知识图本地附件缺失和 tasks 索引 4 条告警，本轮不扩改其他任务目录。CodeGraph 使用共享主仓索引并提示 worktreeMismatch，本轮修改以独立 worktree 当前源码和测试核对。

## 19. 2026-09-29 上下文快照与分项采集

此前前端已读取 `fusion.context.used_tokens` / `capacity_tokens`，但生产链路没有写入方，真实执行的上下文环始终显示未采集。本节补齐采集，分项来源与分类见 [Workspace Agent 对话 ADR](workspace-agent-chat-orchestration-and-memory.md) 的“上下文占用分段明细”。

- **采集**：Task Runner 的 `session.usage` / `session.context.updated` 事件数据携带 `used`、`size` 与经 `agentbotv1.ContextBreakdownFromMeta` 校验的 `breakdown`；Supervisor 解析为 `EventView.Context`。Fusion Bot 原生会话遥测对 `model_call` 用量附带快照，其余只含上下文的帧记为 `session.context.updated`。
- **Span 归属**：随单次模型调用用量到达的快照写在该 `llm.call` 上；不属于单次调用的快照（Claude 轮末 `getContextUsage`、Codex 窗口更新）写在所在 `agent.turn` 上，同一 Turn 后到者覆盖，保留轮末状态。OTel 已导出属性无法删除，实时路径以空值覆盖本次缺失字段，持久化读取跳过空值。
- **属性**：`fusion.context.used_tokens`、`fusion.context.capacity_tokens`（>0 才写）、`fusion.context.breakdown`（`category:tokens,...`，保持单个标量属性以固定持久化列白名单）。前端对分项再次校验，总和不等于占用量时只展示总量。
- **展示**：Agent 面板按 Session 把轮末快照并入对应 Agent；峰值环覆盖模型调用与轮末快照，另显示带分项快照中占用最高的一次构成；快照表增加“来源”和“构成”列。任务会话时间线的上下文指示器同步透传分项。
- **边界**：历史执行不回填；Codex 与未升级镜像只有总量。验证覆盖投影/OTel/Runner/Supervisor/Fusion Bot 单测、前端 89 文件测试与 production build，以及固定数据预览在 1024/1440/1920 的真实浏览器检查（无页面横向溢出，1024 下快照表局部滚动）；Collector 与 ClickHouse/Greptime 往返及真实模型会话未验证。

## 20. 2026-10-26 SkyBot PDE 执行链路接线

当前 SkyBot 的 `agent_session` 经 `LocalConversationRepository` 转发到个人开发机的 AgentConversation SQLite，不经过旧 Control Plane `Worker.runNativeSession`。仅旧 Worker 有 recorder 不代表新链路已有采集。此次源代码修复覆盖下述合同；部署与真实模型验收另记，不由单元测试推定。

- **索引权威。** SQLite 与 Turn/usage/tool 事实同事务维护按 Turn 合并的 `observability_outbox`，稳定 `SourceEpoch` 识别原数据库，revision 递增。独立 CP 后台枚举现有运行个人环境，以 owner/generation 受控 RPC 拉取最多 20 条元数据快照，授权后原子写入 PG Run，再按 epoch/revision ACK。旧 ACK 不吞掉新变化，PG/ACK 故障留待重试；不启动环境、不续租、不依赖浏览器 GET。会话软删仍通过专用最小元数据 binding 完成终态出箱并保留删除标记，普通会话读取继续拒绝软删。已有本地 Turn 初始化补建引用，历史 Trace 不伪造。
- **身份与并发。** `TaskID=TurnID`，`WorkloadID=ConversationID`，`WorkloadKind=development_machine`。双方用 workspace+turn 的命名空间 hash 生成稳定 RunID。Owner 来自受信个人环境与 principal，payload 不能改 owner；CP 再核对会话绑定和 Workspace 权限。PG 事务锁和来源版本保护抵御旧快照与旧整行刷新覆盖，保留清除墓碑和明细信息。来源 epoch 改变拒绝，普通数据库重启保持 epoch。
- **用量。** Pi `model_call` 帧已有 input/output/cache/费用，零值 completed 占位不再覆盖真实调用和。摘要沿用 turn 总量优先、逐调用其次、completed fallback 的既有合同，只有有证据时 `usageKnown=true`；Reasoning 属于归一化 Output 子集，缓存输入单列，不重复相加。缺价保持未知或部分金额，不能冒充完整零费用。
- **Trace 与出口。** 普通会话真实执行边界接标准 `task.run → agent.session → agent.turn → llm.call/tool.call` recorder，先持久事件后记录，稳定调用 ID 使用 turn+原生序号，重复帧不重复计量。缺失模型调用开始时间明确 timing unknown。Provider 仅把无凭据标准 OTLP endpoint/protocol/metric interval 投影到个人 Runtime；新建和已停止环境的受控升级都包含该投影，升级 CAS/readback/fence 验证完整目标。PDE 不获得 PG 凭据，默认 Trace 不携带提示词/响应正文。Exporter 使用查询后端认可的 `fusion-runner-controller` service name，业务类型由 workload 属性区分。成员执行在本地 reconcile 成功提交终态后，按页回放已持久进度补投；只有真实 `session.running` 证据才创建执行起点，缺失则明确降级。成员 Trace 非实时，回放失败显式 partial。
- **可用性边界。** Run 摘要由 SQLite 恢复；Trace 通过 SDK 批量出口尽力发送，进程 SIGKILL 或长期出口故障仍可丢失明细，Run 保持 degraded/partial。CP 后台有界轮转补刷晚到明细，不把只有摘要标成 Trace 完整；该补刷只读 PG/遥测后端，个人环境停止或源 RPC 临时失败仍可进行。停止的个人环境需恢复运行后才继续同步尚未出箱的本地摘要。本轮不包含现场部署、运行中机器配置变更或真实模型调用。

合同与实现：[RPC 快照](../../../contracts/agentconversation/v1/observability.go)、[SQLite outbox](../../../components/agent-runner/internal/agentconversation/observability.go)、[后台同步](../../../components/control-plane/internal/bootstrap/application/conversation_observability.go)、[原子 Run 投影](../../../components/control-plane/internal/observability/run/source_snapshot.go)、[PDE recorder](../../../components/agent-runner/internal/agentconversation/observability_telemetry.go)、[安全 OTLP 投影](../../../components/sandbox/agent-sandbox/development_telemetry.go)。验收场景及证据边界见 [SkyBot 采集回归](../../quality/test-cases/skybot-observability.md)。
