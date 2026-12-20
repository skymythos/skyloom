---
type: Architecture Decision
title: 原生 CLI 运行时的上下文观测数据来源与采集合同
description: 规定 Claude、Codex 等原生 CLI 运行时的上下文观测分层数据源、统一采集与归一化合同、内容治理和分期验收；当前仅为设计草案，未实施。
tags: [architecture, observability, context, claude, codex, acp, transcript]
status: draft
updated: 2026-11-04
links:
- task-agent-observability
- acp-stage-agent-runtime-and-runner-state
- pi-native-runtime
- workspace-agent-chat-orchestration-and-memory
sources:
  - resource: https://code.claude.com/docs/en/sessions
    title: Claude Code 官方说明：会话记录属于内部实现，版本间会变
  - resource: https://code.claude.com/docs/en/monitoring-usage
    title: Claude Code 官方 OTel：raw API bodies 全文与内容开关
  - resource: https://code.claude.com/docs/en/hooks
    title: Claude Code hooks 事件、payload 与配置位置
  - resource: https://code.claude.com/docs/en/agent-sdk/typescript
    title: Claude Agent SDK：compact_boundary 与 getContextUsage 契约
  - resource: https://github.com/openai/codex/blob/rust-v0.147.0/codex-rs/rollout/src/recorder.rs
    title: Codex 0.147.0 rollout 记录类型与落盘路径
  - resource: https://github.com/openai/codex/blob/rust-v0.147.0/codex-rs/rollout/src/policy.rs
    title: Codex 0.147.0 落盘白名单：tools schema 不在 rollout
  - resource: https://github.com/openai/codex/blob/rust-v0.147.0/codex-rs/app-server/README.md
    title: Codex app-server 协议与 generate-json-schema
  - resource: https://developers.openai.com/codex/hooks
    title: Codex hooks 事件与配置
  - resource: ../../../libraries/agentruntime/npm/pi-acp/src/cli-extension.ts
    title: Pi 扩展 context 事件与当前仅上报估算的采集点
  - resource: ../../../components/agent-runner/internal/agentsession/manager.go
    title: 原生 CLI 私有 HOME、CODEX_HOME 与 CLAUDE_CONFIG_DIR 注入
  - resource: ../../../libraries/agentruntime/npm/patches/patch-acp-usage-metadata.cjs
    title: 构建期 patch ACP 适配器的既有模式与版本指纹
  - resource: ../../../libraries/agentruntime/npm/patches/claude-context.cjs
    title: Claude getContextUsage 分类上报的既有实现
  - resource: ../../../libraries/telemetry/content_capture.go
    title: 受控内容平面的脱敏、截断与开关
  - resource: ../../../components/control-plane/internal/agentruntime/sessionstream/stream.go
    title: usage 帧禁止携带正文的会话流合同
  - resource: ../../../context-kg/technical/adr/task-agent-observability.md
    title: 既有可观测性方案与内容治理边界
  - resource: ../../../context-kg/technical/adr/acp-stage-agent-runtime-and-runner-state.md
    title: ACP Stage 运行时与沙箱生命周期边界
---

# 原生 CLI 运行时的上下文观测数据来源与采集合同

> 状态：设计草案（未实现、未部署、未验收）。本文只规定数据来源、采集与治理合同、分期边界和开放问题，不承诺工期、成本或吞吐。实施计划与代码差距在方案批准后另记入任务记录。
>
> 2026-10-23 已按锁定版本做一轮只读调研（官方文档 + Codex `rust-v0.147.0` 源码），并据此修订分层与矩阵；未运行真实会话，字段级核对仍以 P1 spike 为准。

## 背景

用户问的是“SkyBot、Task 的上下文观测能否做到 dsh-context 那样的强度”，以及“Claude、Codex 怎么展示尽可能全”。当前事实：

- SkyBot 主会话与 Task WorkNode 可运行 Pi、Claude Code、Codex CLI。Pi 由 Fusion 自己的适配器承载；Claude、Codex 是第三方 CLI，经 ACP 适配器在沙箱内执行，平台不做模型流量代理。
- 平台已有上下文摘要链路：Pi 扩展在每次模型调用前计算分类估算并上报（[cli-extension.ts](../../../libraries/agentruntime/npm/pi-acp/src/cli-extension.ts#L82)），Claude 经构建期 patch 读取 `getContextUsage` 分类（[claude-context.cjs](../../../libraries/agentruntime/npm/patches/claude-context.cjs)），Codex 经 ACP patch 上报 `used/size` 与逐调用 usage；快照写入 `llm.call`/`agent.turn` 的 `fusion.context.*` 并进入 GreptimeDB。
- 会话流合同要求 usage 帧只承载占用快照、不得携带正文（[stream.go](../../../components/control-plane/internal/agentruntime/sessionstream/stream.go#L113)）；正文走默认关闭的受控内容平面，单条上限 64KiB（[content_capture.go](../../../libraries/telemetry/content_capture.go#L14)）。
- 平台已经给每个 CLI 隔离可写 HOME，并注入 `CLAUDE_CONFIG_DIR`、`CODEX_HOME`（[manager.go](../../../components/agent-runner/internal/agentsession/manager.go#L913)）。开发机 Root 为持久卷 `/workspace`；Task 沙箱随执行结束销毁。
- 既有可观测性方案已明确边界：正文默认不采集，且“启用也不等于能读取供应商隐藏系统提示或 Runtime 内部最终 wire envelope”（[task-agent-observability.md](/technical/adr/task-agent-observability.md)）。

因此问题不在“再补几个卡片”，而在先回答：**面向不同 runtime，观测数据从哪来、以什么粒度归一、正文如何治理、哪些能力明确不可得。**

## 决策

1. **分层数据源，结构化事件优先。** 按可靠性排序取数，不把解析厂商会话文件当作唯一方案：
   - L1 实时结构化事件：Claude hooks/OTel/Agent SDK、Codex hooks/app-server、Pi 扩展与 ACP 事件。
   - L2 厂商持久记录：Claude 会话 JSONL、Codex rollout JSONL。只用于正文回填、会后归档和与 L1 对账，**不作为长期解析合同**；Claude 官方明确该格式属于内部实现、版本间会变（[sessions](https://code.claude.com/docs/en/sessions)）。
   - L3 构建期 ACP 适配器 patch：把 L1/L2 的事件映射为现有 ACP 合同，复用既有镜像 patch 模式与版本指纹校验（[patch-acp-usage-metadata.cjs](../../../libraries/agentruntime/npm/patches/patch-acp-usage-metadata.cjs)）。
   - L4 统一模型网关代理：唯一能对 Codex 通用拿到最终 wire 请求的手段，但改变凭据与出网安全模型；不作为本方案默认路径，只在产品明确要求 wire 级观测时单独立项。
2. **Claude 全文优先走官方 OTel，不走 JSONL。** `OTEL_LOG_RAW_API_BODIES=file:<dir>` 每次 API 尝试落一份未截断的 Messages 请求体（system + messages + tools）与响应体，并写 `index.jsonl`，含 `session_id`、`request_id`、`message_uuid`、`query_source` 等字段，可与 transcript 回链；`query_source="compact"` 可区分压缩请求（[monitoring-usage](https://code.claude.com/docs/en/monitoring-usage)）。默认关闭，按环境与授权开启。
3. **Codex 以 app-server + hooks 为主，rollout 作回填。** app-server 提供线程/轮次/条目、`turn/started|completed`、`item/*`、`thread/tokenUsage/updated`、`contextCompaction` 与 `items/list(itemsView:full)`；用 `codex app-server generate-json-schema` 锁定与版本严格一致的 schema（[app-server](https://github.com/openai/codex/blob/rust-v0.147.0/codex-rs/app-server/README.md)）。Codex 0.147 已内置 hooks（PreCompact/PostCompact/Stop/SubagentStop 等），可作压缩与子 agent 边界来源（[hooks](https://developers.openai.com/codex/hooks)）。
4. **统一能力声明与归一化记录，不为每个 CLI 写专属解析器。** 适配器声明 `RuntimeContextObservationCapability`，Runner 采集，Normalizer 归一化，Console 只消费归一化记录：`ContextExchange`（定位、模型、实测/估算用量、条目、事件、关联、provenance）。
5. **持久记录是会话转写，不是逐请求快照。** 每个请求的拼装内容必须按事件边界重放重建（请求分组、压缩切段、注入归属）；无法精确重建的部分标记 `reconstructed`，不能表述为实测。
6. **正文默认不采集。** 内容观测独立开关，按环境与 Workspace 启用；读取走显式 `reveal` 与 owner/管理员校验，审计不可用时失败关闭；正文不得进入 Span 属性、Metric 标签或 URL。
7. **UI 分两档并标注 provenance。** 确定性视图（实测用量、分类、压缩事件、agent 编队）与内容视图（按请求浏览消息、工具、结果、注入）。每个数字与每段正文都标 `measured / estimated / reconstructed / truncated / unavailable`，不把可见转写称为“完整上下文”。
8. **分阶段推进。** P1 先做“零正文采集”的结构化观测；P2 再做 Claude 全文与 Codex 回填、内容视图；P3 再处理 agent 编队与（可选的）wire 级。

## 数据来源矩阵

| 数据项 | Pi | Claude Code | Codex CLI |
| --- | --- | --- | --- |
| 逐请求边界 | `context` 事件（每次 LLM 调用前） | SDK 消息流 / OTel `index.jsonl` | app-server `turn/*` 与 `item/*` |
| 真实 token 与窗口 | Provider usage（经 ACP `usage_update`） | 每条消息 `usage` + `compact_boundary.pre_tokens` + `getContextUsage` | `thread/tokenUsage/updated` / rollout `event_msg.token_count` |
| 分类构成 | 本地估算后按真实 used 缩放 | `getContextUsage({detail:"full"})` 分类与 memoryFiles 路径（只有计数，无正文） | 只有总量，无分项 |
| 消息、思考、工具与结果正文 | `context` 事件的 messages + 会话事件 | 会话 JSONL；OTel raw body 可拿最终请求全文 | rollout `response_item` |
| system prompt 全文 | `getSystemPrompt` 可取语义内容 | **可得**：OTel raw API body（beta tracing 另有 `claude_code.system_prompt` 事件） | 只有 `session_meta.base_instructions`；AGENTS/developer 注入位置待核实 |
| 工具 schema 全文 | `getAllTools` 可取 | **可得**：OTel raw API body 的 `tools` | **不可得（硬缺口）**：`AdditionalTools` 不在 rollout 落盘白名单 |
| 压缩事件 | Pi `session_compact` 钩子（未使用） | `compact_boundary` + Pre/PostCompact（`PostCompact.compact_summary` 给摘要全文） | `compacted`（含 `replacement_history`、window id） |
| 子 agent / 编队 | 无 subagent 概念 | `subagents/agent-*.jsonl` + `parent_tool_use_id` + `SubagentStop.agent_transcript_path` | `parent_thread_id` + SubagentStart/Stop（子线程 rollout 另开文件） |
| 最终 wire envelope | 不可得 | **可得**：`OTEL_LOG_RAW_API_BODIES=file:<dir>` 未截断请求/响应体 | 无等价接口；只能靠代理 |

注：Claude、Codex 的具体字段名与事件名必须以平台锁定的版本为准（`claude-agent-acp 0.84.0` / `claude-agent-sdk 0.3.284` / `codex-acp 1.2.0` / `codex 0.147.0`）。0.3.284 低于部分公开示例版本，`categories[].id`、`mcpInstructions`、`skills.skillFrontmatter` 等字段可能缺失，P1 spike 必须实测；Codex rollout 在 0.147 还引入压缩层（`materialize_rollout_for_append`），磁盘文件可能不是可直接解析的纯 JSONL，应以 app-server 为主、rollout 仅作回填。

## 已核实的关键事实（2026-10-23）

- Claude transcript 不是稳定接口：官方建议用 `/export` 或脚本接口，直接解析随时可能坏；子 agent 在 `projects/<project>/<session>/subagents/`，大工具输出溢出到 `tool-results/`。
- Claude 压缩有两路可靠信号：SDK/stream 的 `system.compact_boundary`（`compact_metadata:{trigger,pre_tokens}`）和 hooks 的 `PostCompact.compact_summary`；hook 侧 `transcript_path` 异步写、可能落后当前轮，拿最终文本应取 `last_assistant_message`。
- Claude `getContextUsage({detail:"full"})` 返回分类计数、`memoryFiles{path,type,tokens}`、`messageBreakdown` 等，但官方注明 `systemTools`/`systemPromptSections`/`deferredBuiltinTools` 留空：**只有计数与文件名，没有正文**。
- Codex rollout 记录：`session_meta`（含 `base_instructions`、`context_window`、`parent_thread_id`）、`response_item`（Message/Reasoning/FunctionCall/ToolSearch/…）、`compacted`（`message` + `replacement_history` + window id）、`turn_context`、`world_state`、`event_msg`（`token_count`）。`AdditionalTools`、`CompactionTrigger` 等不落盘，所以 tools schema 不在 rollout 里。
- Codex app-server 的 `items/list(itemsView:full)` 是 ThreadItem 投影，不是原始 Responses item；`contextCompaction` 已有独立 item；旧 `compacted` 通知已弃用。

## 统一合同

### 能力声明 `RuntimeContextObservationCapability`

由每个 runtime 适配器随版本声明，进入执行清单的冻结范围：

- `formatVersion`：事件/记录格式版本与来源版本（如 `codex 0.147.0`、`claude-agent-sdk 0.3.284`）。
- `sources[]`：`kind`（hook / otel / app-server / sdk / transcript）、位置（路径 glob、OTel 目录或协议名）、触发时机。
- `capabilities`：`perRequestBoundary`、`usage`、`composition`、`content`、`compaction`、`subagentLineage`、`systemPrompt`、`toolsSchema`、`wireEnvelope`，各取 `full / partial / none / unknown`。
- `governance`：正文是否需要额外授权、默认开关、单条与单会话体积上限。

UI 与 API 依据能力声明决定显示“未采集 / 不支持 / 待核实”，不能把缺失填 0。

### 归一化记录 `ContextExchange`

每次模型请求一条，供趋势、浏览器和事件时间线共同消费：

- 定位：Workspace、Conversation/Task、Session、Attempt、Turn、Step、请求序号。
- 模型：Provider、Model、上下文窗口容量。
- 用量：`measured`（Provider 上报）与 `estimated`（启发式拆分）分别保存，不可互相覆盖；缓存读写与推理 token 单独列出。
- 条目：分类、角色、来源、token、正文摘要、存储引用（对象存储 key 或分片 ID）、是否截断、是否脱敏。
- 事件：注入、压缩、裁剪、模型切换、模式切换；带生产者、净 token 变化与发生位置。
- 关联：`modelCallId`、`spanId`、`requestId`（Claude OTel `request_id`）、父请求或父 agent 标识。
- provenance：`measured / estimated / reconstructed`，以及采集器版本与能力声明版本。

### 采集时序与恢复

- 触发点：每轮结束、压缩事件、会话结束、沙箱销毁前。Task 沙箱是一次性的，必须事件驱动实时上传或销毁前 flush；开发机/持久 HOME 可增量 tail，并按会话边界做定期对账。
- Claude：以 OTel 导出（raw body 文件目录 + `index.jsonl`）和 hooks 为主，transcript 仅回填；`PreCompact` 兜底扫目录，不能只信 `transcript_path`。
- Codex：订阅 app-server 事件流为主，hooks 补充压缩与子 agent 边界，rollout 与会话结束后对账补正文。
- 幂等：以 `sessionId + 事件序号/请求序号 + 内容摘要` 去重；迟到内容不得覆盖已清除墓碑；采集失败只降级为 `unknown`，不阻塞模型执行与交付。
- 重建：`ContextExchange` 的条目从会话事件重放；压缩点之前的内容以压缩事件切段，超出可回溯范围标 `reconstructed`。
- 对账：L1 与 L2 的分歧以“时间更早、与 Provider usage 一致、可回读原文”者为证据，记录采集缺口而不是静默合并。

### 存储与内容治理

- 元数据与索引进入现有遥测/内容平面；大正文进入对象存储（content-addressed），超过既有 64KiB 上限的内容按分片保存，只把引用写入内容记录。
- Claude raw API body 是未截断完整请求，体积与敏感度都高于普通内容记录：单独 TTL、单独开关、默认只在显式授权环境启用；不得与普通日志混存。
- 保留期沿用或按环境配置：Trace 7 天、Metric 30 天、内容 7 天为当前设计值；transcript/raw body 原文单独设 TTL，不与 Trace 混用。
- 清除复用现有内容平面的 Purger 与墓碑；原始 Span 的 append-only 语义不因本方案改变。
- 脱敏在采集侧做第一道（复用现有 secret 替换与截断），存储侧做第二道；不承诺识别任意自由文本中的秘密。

## UI 信息架构

- 会话与 Task 详情新增统一“上下文”视图：当前构成、逐请求趋势、事件时间线、内容浏览器；默认只读，不改变 Composer 与执行交互。
- 内容浏览器按请求展开：消息、思考、工具调用与结果、注入内容、附件；每一项显示 token、来源、provenance 与权限状态。Claude 的 raw body 可展示完整 system/tools；Codex 的 tools 明确显示“该运行时不提供”。
- 能力缺失显示“该运行时不提供分项/正文”并给出证据来源；同一页内不混合不同 runtime 的口径。
- 压缩、清理、模型切换在趋势图上以事件标记表达；清理边界只影响后续模型输入，不删除可见历史。

## 分期与验收

- **P1 结构化观测（不采正文）**：逐请求趋势、分项、采集覆盖率、压缩事件（先标记为估算推断）。验收：Pi/Claude 真实会话各产生可查询的逐请求记录；Codex 标明仅有总量；无正文进入存储；锁定版本字段实测记录。
- **P2 transcript 采集与内容视图**：Claude OTel raw body 接入、Codex app-server 事件与 rollout 回填、归一化、对象存储与 reveal 授权。验收：沙箱销毁前可 flush；`request_id`/`message_uuid` 可回链；压缩前后可回溯；权限、审计、TTL 与清除各有正反用例。
- **P3 编队与增强**：统一 `agentExecutionId/parentAgentExecutionId`，还原 Claude sidechain 与 Codex 子线程；按锁定版本评估 Codex 事件补充；仅在产品确认时评估 wire 级来源。

## 被否方案

- **只解析 JSONL 并做可视化。** Claude 官方明确该格式属于内部实现、版本间会变；Codex rollout 还引入压缩层。且 transcript 不含 system prompt、tools schema 与逐请求边界，无法支撑趋势与浏览器。
- **把厂商会话文件当作长期解析合同。** 维护成本高、升级即断；应改为“结构化事件为主、厂商记录兜底”，并以版本指纹与降级路径约束。
- **让 CLI 生成我们自有的 JSONL/导出格式。** 需要 fork 或包裹闭源 CLI，升级即断；现有 hooks/OTel/app-server 已足够作为来源。
- **为每个 CLI 写专属前端解析器。** 多套口径、多套 UI，无法保证同一页面语义一致；统一合同是更低成本的边界。
- **把正文写入 Span 属性或 Metric 标签。** 违反既有治理与隐私约束，且无法做权限分级与清除。
- **全量网关代理换取 wire 级。** 改变凭据与出网安全模型，涉及第三方 CLI 认证与延迟，不能作为观测项目的默认代价；仅在明确要求时单独立项。
- **用总 token 反推分项。** 既有合同已禁止；缺失时显示未采集，不制造可信假象。

## 风险与未决问题

- Claude 锁定 `claude-agent-sdk 0.3.284` 与公开示例版本存在差异（`categories[].id`、`mcpInstructions`、`skills.skillFrontmatter` 等），字段需实测；`detail` 参数在 0.3.257+ 才有，升级路径要记录。
- Claude hook `transcript_path` 异步写、可能落后当前轮；`PreCompact` 在该版本的行为需 spike 验证，并以扫描会话目录兜底。
- Claude raw API body 体积大且含完整 system/tools/消息，可能包含敏感信息；采集开关、保留期、导出与审计需要产品与安全共同确认。
- Codex rollout 的压缩层与 `history_mode`（Legacy/Paginated）会改变落盘粒度；磁盘文件不一定可直接解析，应以 app-server 为准并在版本升级时重跑 schema 校验。
- Codex tools schema 不在 rollout、hooks 也不提供，当前只能标“不支持”；若必须展示，需要 app-server 以外的 patch 或统一代理，成本另算。
- Codex 非托管 hooks 需要人工审核信任（`/hooks`，或 `--dangerously-bypass-hook-trust`）；托管场景需通过平台配置预置信任，不能依赖交互确认。
- Task 沙箱销毁前采集失败的兜底策略（丢弃并标记、重试、还是保留最小摘要）需要产品决策。
- 每请求全文的容量、对象存储成本、Greptime 写入与查询压力未评估，不能承诺 SLA。
- 多 runtime 能力不一致时，UI 与导出的可比性口径需在 P1 评审时固定。
- 现有内容读取审计在 `AuditWriter` 为空时放行，生产接线与启动门禁需另行补齐，本方案不视为已满足。

## 相关页面

- [Fusion 可观测性完整技术方案](/technical/adr/task-agent-observability.md)
- [ACP Stage Agent Runtime 与 Runner 持久执行态](/technical/adr/acp-stage-agent-runtime-and-runner-state.md)
- [Pi 原生运行时](/technical/adr/pi-native-runtime.md)
- [Workspace Agent 对话编排与开发机 ACP Runtime 边界](/technical/adr/workspace-agent-chat-orchestration-and-memory.md)
