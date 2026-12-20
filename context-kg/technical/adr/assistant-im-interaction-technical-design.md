---
type: Technical Design
title: 智能助手与 IM 待处理及交付技术详设
description: Web 与外部 IM 平等的统一交互和通知技术方案，按架构、数据、来源、API、执行恢复、渠道接入、迁移和验收组织。
tags: [assistant, notification, im, interaction, delivery, idempotency]
status: draft
updated: 2026-09-29
sources:
  - resource: notification-im-attention-and-delivery.md
    title: 已确认方向及产品交互草案
  - resource: ../../../components/console/web/src/components/global-assistant.tsx
    title: Web 全局智能助手
  - resource: ../../../components/control-plane/internal/bot/task/orchestration/manager.go
    title: Task 审批路由与终态观测
  - resource: ../../../components/control-plane/internal/transport/httpapi/taskruntime/task.go
    title: 现有 Task 审批 HTTP 入口
  - resource: ../../../components/agent-runner/internal/transport/grpc/server.go
    title: Runner 命令 inbox 与执行投影
  - resource: ../../../components/agent-runner/internal/execution/dag/approval.go
    title: 原审批及审批日志
  - resource: ../../../components/control-plane/internal/channel/conversation/card_actions_postgres.go
    title: Lark 回调持久队列和租约
  - resource: ../../../components/control-plane/internal/bootstrap/application/lark_chat_actions.go
    title: 现有 IM 动作业务路由
  - resource: ../../../components/control-plane/internal/agents/postgres.go
    title: Automation 终态和事件事务
  - resource: ../../../components/control-plane/internal/userstate/postgres.go
    title: 现有站内通知持久化
  - resource: lark-agent-chat-cards-and-authorization.md
    title: 已确认的 IM 源码分层决策
  - resource: ../../../libraries/imgateway/adapter.go
    title: 中性 IM 端口与静态 Provider 注册
  - resource: ../../../libraries/plugins/im/lark/card_action_transport.go
    title: 供应商卡片回调协议适配
  - resource: ../../../api/openapi/openapi.yaml
    title: 现有 HTTP 合同风格
  - resource: ../../../components/control-plane/internal/bootstrap/application/interactions.go
    title: 统一交互生产装配
  - resource: ../../../components/control-plane/internal/interaction/source/task/source.go
    title: Task 请求与决定来源适配
  - resource: ../../../components/control-plane/internal/interaction/runtime.go
    title: 有界后台调度
  - resource: ../../../components/console/web/src/components/assistant-interaction/interaction-surface.tsx
    title: 助手结构化事项和操作回执
---

# 智能助手与 IM 待处理及交付技术详设

> 设计状态：用户已确认 V2 交互并授权在独立 worktree 开发。本文是实施基线；阶段完成必须有代码与测试证据，设计确认不代表功能已上线。

阅读顺序：第 1–2 节明确目标与边界，第 3–6 节定义数据和操作合同，第 7–8 节定义通知与渠道接入，第 9–10 节用于实施和验收。源码现状集中在附录 A；历次讨论记录保留于任务和变更日志，正文只维护当前方案。

## 1. 目标、范围与设计基线

本文件是 [产品交互方案](/technical/adr/notification-im-attention-and-delivery.md) 的技术实现草案。设计基线为：Web 复用现有智能助手，与外部 IM 平等承载交互和通知；Lark 使用卡片回调，不接飞书审批系统。V2 Demo 已确认，现进入分阶段实施。本文的新包、表、接口和配置是目标合同；已实现边界单独记录在第 10.4 节，不能按设计正文推断上线状态。产品文案和流程以产品方案为准，技术决策集中在本页。

首期完整目标是：当前 Workspace 的有效问题、工具权限和 Task 审批可查询、直接处理、跨端核对结果；Task 与 Automation 的交付显示有来源的产物和验证信息。先以 Task 审批纵向打通，再接交付和其他请求。统一范围包括业务投影、提交协调、回执和通知投递合同，不合并不同业务的审批策略、执行状态和聊天历史。

### 1.1 范围与非目标

本方案复用现有助手、通知和 IM 基础设施；不增加一级工作中心、独立聊天引擎、服务进程或消息中间件，不引入目标管理、组织图、预算或 Watchdog。A0 渠道包迁移属于已确认的实现范围。

### 1.2 设计原则

1. Control Plane 内增加 `interaction` 应用模块，不增加服务进程或消息中间件。
2. 以 PostgreSQL 保存可重建事项/交付投影、不可随意丢弃的操作记录和可恢复投递记录。读列表不扫描最近通知，也不依赖模型。
3. 业务来源拥有有效请求、决定和执行事实；交互层通过窄端口读取及调用，不能直接更改 Task/Run 状态。
4. 前端直接操作与 IM 回调进入同一提交协调服务；原详情入口最终也接入它，原领域命令保持唯一执行实现。
5. 通过至少一次投递、稳定幂等键、源端原子判断和事后核对收敛，不承诺外部消息或运行时天然 exactly-once。
6. Web 是内置消息渠道，与外部 IM 处于同一交互层级；智能助手是业务能力，渠道是访问该能力的方式。首期 Web 使用查询缓存和有界轮询刷新，外部 IM 复用现有回调 inbox/outbox。后续需要时再增加推送协议。
7. 通知采用统一事件、接收资格、渠道偏好、目标记录和投递回执；Web 与各 IM 渠道独立去重与恢复，按各自能力提供送达凭据。已送达、已读和业务已处理分别记录。

## 2. 总体架构与模块边界

### 2.1 角色与统一渠道模型

Web Bot 是内置消息渠道。区分四个角色：智能助手理解意图、解释事实并提出行动；interaction 提供事项、输入、操作和回执的业务合同；渠道承载这些交互；原领域负责执行。通知负责触达，并可将用户定位到任一已授权渠道里的同一事项。

Web 与 Lark 共用事项身份、来源版本、动作含义、必填输入和回执。Web 通过 HTTP 获取视图，以 React 组件呈现；外部 IM 通过 imgateway 中性合同和插件呈现。共用交互语义不要求所有渠道经过相同传输路径，也不要求跨渠道复制聊天历史或自动绑定同一个助手会话。

| 维度 | Web 内置渠道 | 外部 IM 渠道 | 共同约束 |
| --- | --- | --- | --- |
| 身份 | 平台已认证会话 | 经供应商验真、外部身份映射与平台授权 | 原业务动作权实时复验，渠道不是授权凭据 |
| 定位 | 当前 Workspace、显式事项/交付或真实助手会话 | 租户、外部消息/会话绑定、显式事项 | 定位准确来源，导航/群重绑不静默改变目标 |
| 输入 | 受控表单、按钮、用户发送的文本 | 卡片/表单回调或明确关联的文本 | 相同字段与动作后果；不支持的输入明确降级 |
| 展示 | React 组件、局部展开、详情链接 | 供应商卡片/消息/附件 | 证据结论与业务状态一致，内容按当前受众授权 |
| 状态更新 | 查询、轮询、后续可选订阅 | outbox 投递、更新或补充回执 | 最终读取同一业务事实，失败不伪装成功 |

Web 查询、打开事项和直接点击不创建外部消息绑定、IM inbox/outbox 或虚构 Turn。Web 主动读取不创建投递意图；业务事件触发通知时，Web 与外部 IM 平等参与统一投递规划；站内通知是 Web 渠道的持久呈现，不依赖外部 IM 绑定。助手文本对话继续使用既有消息/Turn 合同，本方案统一的是新增事项交互及其与真实对话的关联，不重建通用聊天引擎。

### 2.2 模块所有权

遵循 [Control Plane 分层](/technical/adr/control-plane-product-module-boundaries.md) 和 [IM 源码分层决策](/technical/adr/lark-agent-chat-cards-and-authorization.md)。通用能力按职责组织；实施前的 `channel/lark` 是迁移起点，当前独立 worktree 已收敛到 `channel/conversation`。供应商协议实现继续归插件。下表区分现有模块与拟新增落点。

| 位置 | 所有权 |
| --- | --- |
| `internal/interaction/` | 事项/交付读取、操作受理、恢复协调、持久投影和投递意图；消费来源端口 |
| `internal/interaction/source/task/` | 适配 Task 查询、审批、问题、版本和决定证据 |
| `internal/interaction/source/chat/` | 适配 Bot 问题、权限、真实会话与执行身份 |
| `internal/interaction/source/automation/` | 适配 Automation 完成事实与交付；首期只读 |
| `internal/channel/conversation/`（A0 已迁移） | 从现有 channel/lark 收敛平台会话/群绑定、身份映射、逐次业务授权、会话路由、进度投影及业务 inbox/outbox；按能力命名，provider 是数据维度 |
| `internal/channel/interaction/`（拟新增） | 面向 Web 和外部 IM 的交互视图/输入映射、可信渠道上下文、能力适配与公共 Submit 桥接；外部消息绑定和 actionToken 仅在需要的渠道使用 |
| `libraries/imgateway/`（既有） | 中性入站动作/回复视图、能力声明、投递端口与通用 worker 合同；按需扩展通用事项视图，不导入 Control Plane 领域模型 |
| `libraries/plugins/im/lark/`（既有） | 飞书/Lark SDK、连接、回调协议处理、卡片渲染、错误映射及 CardKit 私有状态；旧 webhook 验签/解密继续归 legacy |
| `libraries/plugins/im/`（既有） | 编译期插件注册，保持同进程静态装配 |
| `internal/userstate/` | 通知记录、来源去重、阅读状态与偏好 |
| `internal/transport/httpapi/interaction/` | Web 内置渠道的 HTTP 适配：认证上下文、DTO 与错误映射，通过 channel/interaction 接入业务交互服务 |
| `internal/bootstrap/application/` | 装配具体 source/channel adapters，启动 worker；不放业务状态机 |
| `web/src/components/assistant-interaction/` | 助手列表、事项表单、交付摘要和回执组件 |
| `api/openapi/paths/interaction.yaml`、`schemas/interaction.yaml` | 新 HTTP 合同，沿现有生成流程生成 Go/TS 类型 |

### 2.3 依赖约束与迁移边界

`interaction` 核心定义消费方端口；具体 source 子包导入核心与对应业务合同，核心不导入这些子包。Bot、Task、Agents 不导入 interaction，不跨产品依赖；来源变更通过各领域自己的事件/读取接口暴露。channel/interaction 经消费方端口接入 interaction 应用服务；Web HTTP 与迁移后的外部 channel/conversation 入口都通过装配调用该能力；迁移期间现有路径只作过渡，不新增第二份绑定/授权权威。供应商插件只消费 imgateway 合同，不导入 interaction、Task 或 Chat。Control Plane 业务与 imgateway 均不能导入具体 IM 插件/SDK，只有组合根静态注册插件。领域对象不直接作为跨渠道 DTO。

原有 `channel/lark` 不作为新增多 Bot 能力的最终落点，也不应并列产生 channel/slack、channel/teams 等各自复制平台业务的目录。`channel/conversation` 收敛属于 A0 必做阶段；具体迁移先逐文件区分通用会话规则、供应商协议残留及持久兼容项。协议残留归插件，通用会话规则真实迁移到目标包，不保留长期 type alias/转发壳。

旧 `lark_channel_*` 表、已生效 SQL、历史幂等键和外部 URL 保持原有语义，源码去供应商命名不要求同步搬表或改写历史身份。`channel/bot` 与 `channel/agentim` 有独立入口合同，本方案不因名称相近直接合并。新增 channel/interaction 持有“业务事项 ↔ 渠道呈现与输入”的映射，复用原绑定和授权，不重复建一套平台会话模型。它的公共类型不要求 externalChatId、tenantId 或 callback token；Web 不注入虚假的外部字段。

### 2.4 核心链路

```mermaid
flowchart TB
  W[GlobalAssistant / 原详情] --> H[HTTP interaction]
  V[IM 插件：协议解码与验真] --> G[imgateway 中性动作]
  G --> L[channel/conversation：授权与回调 inbox]
  L --> C[channel/interaction：渠道适配]
  H --> C
  C --> I[interaction：查询与提交协调]
  I --> S[Task / Chat / Automation 来源适配]
  S --> D[原领域服务与运行时]
  D --> E[持久事件 / 可重建快照]
  E --> P[投影与补偿扫描]
  I --> DB[(事项 / 交付 / 操作 / 投递记录)]
  P --> DB
  DB --> N[统一通知规划与投递 worker]
  N --> U[userstate：Web 收件箱]
  N --> O[外部渠道业务 outbox]
  U --> W
  O --> R[imgateway 中性回复]
  R --> Q[IM 插件：渲染与发送]
```

### 2.5 渠道上下文与边界合同

`interaction` 拥有业务 Item/Action/Receipt 类型；`channel/interaction` 负责把它们变成授权后的渠道视图和输入规范；HTTP DTO 与 imgateway View 分别由边界映射。imgateway 继续是外部 IM 的中性实现库，不反向导入 Control Plane internal，也不因 Web 被视为渠道就必须改名、重建为万能网关或增加 Web Provider 插件。

新增 `ChannelContext` 由可信入口构造：channelKind（web/lark/后续渠道，与投递记录取值一致）、actor、audience、scope，以及可选的外部绑定引用。Web 身份从认证中间件取得，外部身份从既有映射取得，执行身份另按已有委派规则验证；模型/客户端提交的 channelKind 或 actor 不能赋予权限。运行能力由服务端适配器声明并与客户端可呈现控件取交集，只能收窄，不能扩权。

共同入口行为为：LoadView 将当前身份、事项和渠道能力映射为同一业务语义的视图；SubmitAction 将明确输入规范化并调用 interaction.Submit；ReadReceipt 返回同一 operation 的授权视图。三者复用业务授权和版本校验。这个模块只在渠道差异确实存在处做适配，不复制列表、审批策略和操作状态机，也不为逐方法转发制造另一层 Service。

外部 IM 的绑定记录继续使用 channel_interaction_messages；Web 当前选中事项属于界面状态，既有助手消息属于原 Conversation 持久化，不进入这张外部消息映射表。将来需要 Web 主动推送时按实际会话订阅设计，不提前模拟 tenant/chat/message。

列表及计数不为经过渠道层而增加异步队列；channel/interaction 不另建与 interaction 相同的 Service、Repository 或业务状态机。A0 只迁移约定的渠道包，不扩展到无关 Bot/Agents 重组。

## 3. 领域标识、视图与持久合同

### 3.1 标识与版本

- `itemId`：稳定定位同一业务请求。按 Workspace + sourceKind + resourceId + requestId + 请求生命周期标识唯一映射，使用服务端 UUID；不按标题、聊天名称或最新 Turn 推断。
- `requestVersion`：来源的动作前置条件。Task 使用 ApprovalID + executionGeneration + 冻结 artifact digest；问题保留原 revision/attempt/generation；权限绑定原 requestId 与 session/turn incarnation。
- `viewRevision`：交互投影的单调版本，只用于缓存和渠道更新；证据可访问性变化不能凭它替代业务版本校验。
- `operationId`：一次已持久受理的用户意图；同一操作重试复用同一源端 command key。不同用户/不同端的新意图可能有不同 operationId，由源业务竞争规则裁决。

来源元组作为唯一约束，不仅存一个不可审计的散列。对外 `requestVersion` 使用服务端规范序列化生成的不透明 token，表内仍保存类型化来源前置条件。`requestVersion` 不是授权凭据。禁止比较不同来源的 revision 大小。

### 3.2 公共视图

| 模型 | 关键字段及约束 |
| --- | --- |
| `InteractionItem` | itemId、workspaceId、sourceKind、sourceRef、requestVersion、viewRevision、title、subject、state、requestedAt、expiresAt（可空）、evidenceSummary、actions、freshness |
| `ActionDescriptor` | actionId、label、consequence、inputSchema、allowedOptions；服务器按当前身份生成，限于白名单表单类型，不承载任意脚本或 URL |
| `DeliveryView` | deliveryId、sourceRef、executionGeneration、artifactRevision、outcome、completedScope、artifacts、checks、gaps、nextActions、deliveredAt |
| `EvidenceRef` | requirementId（无真实条件时可空）、artifactId、固定 commit/digest、checkKind、result、provenance、generatedAt、accessState、detailLocator |
| `OperationReceipt` | operationId、itemId、requestVersion、actionId、state、domainOutcome、failureCode、acceptedAt、resolvedAt、resultRef、nextPollAfterMs |

事项 `state` 为 pending/resolved/invalidated，来源不可读另用 freshness 表达；操作的 accepted/executing/reconciling/confirmed/rejected 状态不混入业务请求生命周期。`confirmed` 表示动作结果已核对，`domainOutcome=reject` 可以是成功执行的拒绝决定；`rejected` 表示本次命令未获执行/生效。审批自动超时返回实际 timeout，不伪装用户批准。

无法获得正式验收条件或结构化检查结果时，checks 保持未知/未验证，Agent 总结单列 provenance=agent_report。证据读取权限与历史检查结果分开；IM 投递不含个人签名下载 URL，使用每次访问重新鉴权的 Fusion 详情定位。

### 3.3 持久记录与所有权（拟新增）

| 表 | 核心列、索引与约束 |
| --- | --- |
| `interaction_items` | id PK；workspace_id、source_kind、resource_id、request_id、incarnation UNIQUE；source_version JSONB、view_revision、state、recipient_policy_ref、summary JSONB、requested_at、expires_at、observed_at；pending 部分索引覆盖 workspace/state/expires_at/requested_at/id |
| `interaction_deliveries` | id PK；workspace/source/resource/execution_generation/artifact_revision UNIQUE；summary/checks/artifact refs JSONB、view_revision、delivered_at；workspace/delivered_at/id 索引 |
| `interaction_operations` | id PK；workspace、actor_user_id、idempotency_key UNIQUE 组合；item_id 参与指纹，不允许同键换对象；canonical_fingerprint、immutable input/source version、source_command_key、dispatch_phase（unattempted/may_have_been_sent）、state、outcome、lease_token、lease_until、attempts、available_at、timestamps；可领取状态部分索引 |
| `interaction_delivery_outbox` | id PK；event_key + target_key + notification_kind UNIQUE；channel_kind 标识 web/lark/后续渠道；destination_kind 与类型化地址描述真实接收目标；item/delivery 引用、desired_revision、投递状态、destination_receipt、租约与重试信息；target_key 非空且由服务端规范化生成 |
| `interaction_source_checkpoints` | source partition PK；committed cursor/扫描周期、last_success_at、coverage、失败原因；只有对应投影事务提交后推进 |
| `channel_interaction_messages` | 归 channel/interaction；外部消息绑定，保存 provider、tenant、chat/thread、external_message_id、item/delivery_id、rendered_revision、绑定身份/版本 |
| `channel_interaction_actions` | 归 channel/interaction；token_hash PK、message_binding_id、item_id、request_version、action_id、input_schema_digest、binding_revision、expires_at、state |

这里没有第二份业务审批表。recipient_policy_ref 是接收资格引用/候选范围，不是冻结授权；读取和动作按当前身份复验。敏感答案/原因按现有受治理业务内容策略存储、限制访问，不进入指标标签和普通日志。不可配置自动过期删除未知结果的 operation；已完成记录的清理必须晚于原命令去重有效期与在途消息生命周期，具体保留期沿组织审计策略配置。

所有渠道采用同一投递记录合同，channel_kind 与 destination_kind 分开：例如 web + user_inbox、lark + direct_message/group_thread。类型化地址使用数据库 CHECK 限定合法字段组合：Web 收件箱为 workspace_id/user_id；外部地址引用真实渠道绑定及其版本。target_key 由渠道、Workspace 和规范目标地址生成，外部目标包含绑定版本；必须非空，不能使用 NULL 外部绑定参与唯一键导致去重失效。Web 收件箱不按浏览器标签或助手会话复制。新绑定继承、撤销和目标变更均重新授权，不复用已失效的 binding。

首期避免永久逐用户复制每个事项。source Reader 提供有权处理候选的分页与资格检查；数据库投影负责稳定分页。大范围管理角色不能仅因 Workspace 可读就得到所有决策按钮。

### 3.4 状态的权威来源

| 状态 | 所有者 | 不可替代的含义 |
| --- | --- | --- |
| 请求有效性、决定及执行状态 | Task / Chat / Runtime 等原领域 | 交互投影不能独立推进业务 |
| 事项视图与 freshness | interaction 投影 | 旧视图或来源不可读不等于请求取消 |
| 操作受理与结果核对 | interaction operations | accepted 不代表决定已生效，confirmed 不代表后续执行完成 |
| 各渠道投递结果 | 统一投递记录及渠道凭据 | delivered 不代表用户已读 |
| 阅读状态 | userstate 或有可靠证据的渠道 | 已读不代表业务已处理，也不自动推断其他渠道已读 |

## 4. 来源接入、投影与回填

### 4.1 来源端口

来源端口按能力分离：`Reader` 提供 Load/ListChanges/ReconcilePage，`ActionHandler` 提供 Validate/Apply/LookupOutcome。只读 Automation 不实现空的 Apply。Validate 是前置体验校验，不能替代 Apply 中原子校验。LookupOutcome 必须区分 confirmed、processing、not_found、not_dispatched、conflict、unknown；not_dispatched 必须有明确未派发证据，not_found 不提供该保证。

### 4.2 Task 审批与终态

Task 来源模块增加完整枚举和增量观测能力：当前有效审批/问题从持久 Runner 快照/事件读取，Control Plane 保存 source version 和来源可达性。任务列表不能截取首页；按持久 Task 记录游标扫描，限制同时访问 Runner 的数量。事件作为及时更新，周期扫描补齐漏读；来源离线保留旧视图并标 stale，不当作取消。

Task 终态拟新增源领域 `task_interaction_events` outbox，事件与首次业务终态摘要同事务保存。该摘要包括真实最终状态、generation、最终 snapshot/产物引用和 observed time，独立于保留时长及是否开启 runtime snapshot。现有 memory contribution outbox 保持原语义；不得复用其表伪装通知。

业务终态观察增加独立持久字段/记录，不能直接提前设置原 retention 使用的 TerminalAt 然后触发旧逻辑短路。保留策略仍按原规则执行，通知与交付从独立的业务终态观察读取；测试分别覆盖本机、远端零保留、远端有保留及快照禁用组合。只记录真实观察到的终态，不把环境不可达推断为失败。

事件类型首期包括 `task.approval.observed`、`task.request.resolved`、`task.delivery.observed`。Runner 事实与 Control Plane 数据库无跨进程事务：先取得可重复读取的持久快照，再原子保存观察值和事件；崩溃后重读相同 snapshot/event identity。旧扫描结果用 generation + 源单调序列条件更新，不能覆盖新的决定。

### 4.3 Chat 与 Automation

Chat 持久问题沿原问题仓库及回答回执；原生问题延续必须保留原 Turn + QuestionResponse，由原 SubmitTurn 生成真实后续 Turn。展示事项本身不创建 Turn。运行期权限先确认源端请求持久性、响应去重及结果查询，缺任一项不启用新的自动重试链路。

Automation 消费现有 `cowork.run.completed` 持久事实，保留其事件身份，不改名迁移旧记录。新增交付查询按 generation/输出版本分页，不依赖 ListRuns 最近条数。无真实来源会话仍可形成 Web 交付；IM 必须具有原会话绑定或明确配置目标。

### 4.4 消费、回填与去重

每次消费原事件，在交互仓库同一事务内更新 item/delivery、创建投递意图、记录已消费身份或推进安全 checkpoint。ack 丢失时重复消费，由来源唯一键及投递唯一键收敛。来源端 outbox 使用待消费行/租约确认；不能直接用自增 ID 或 occurredAt 最大值当提交顺序，避免后提交的小序号事件被跳过。其他源若不能提供可靠增量游标，必须使用可重复扫描加事件身份去重。

首次扫描记 bootstrap 模式：回填当前有效请求和可用交付索引，默认不重发历史消息。完整扫描成功后才发布 coverage=complete；部分失败保持 partial。只有完整来源快照或明确取消/回答事件才能使缺席请求失效，不用一次列表缺项推断删除。

## 5. 查询与操作 API

### 5.1 HTTP 合同

新 HTTP 接口沿仓库 `/api/v1/<能力>/<动作>` 风格，以下为拟定合同。GET 参数传 workspaceId；POST body 含 workspaceId，均由服务端校验当前 principal。沿用现有 response/error envelope 与 OpenAPI-first 生成流程。

| 方法与路径 | 输入 → 输出 |
| --- | --- |
| GET `/api/v1/interactions/item-list` | workspaceId、kind、cursor、limit → items、nextCursor、count、coverage、asOf、sourceStatus |
| GET `/api/v1/interactions/item-get` | workspaceId、itemId → 当前授权的 InteractionItem；来源不可用返回 stale 视图或明确 unavailable |
| GET `/api/v1/interactions/delivery-list` | workspaceId、cursor、limit → DeliveryView 摘要页及完整性信息 |
| GET `/api/v1/interactions/delivery-get` | workspaceId、deliveryId → 授权后的产物/检查引用 |
| POST `/api/v1/interactions/action-submit` | itemId、expectedRequestVersion、actionId、inputs + Idempotency-Key → OperationReceipt |
| GET `/api/v1/interactions/operation-get` | workspaceId、operationId → 当前回执；仅允许操作者及有明确审计权的主体读取 |
| GET `/api/v1/interactions/operation-lookup` | workspaceId + Idempotency-Key header → 当前操作者该键对应的回执；不要求原答案/原因，不提交任何业务动作 |

示例为合同示意，不是现有可调用接口：

```json
{
  "workspaceId": "ws-example",
  "itemId": "item-example",
  "expectedRequestVersion": "opaque-server-version",
  "actionId": "task.approval.request_changes",
  "inputs": {"reason": "补充旧数据迁移验证，再提交方案"}
}
```

### 5.2 受理响应与错误

提交首次持久受理返回 202，已知终态的同键重试返回 200 + 原回执。未入库前失败不能返回 accepted；客户端超时后保留原 Idempotency-Key，原表单仍在内存时可同键同输入重提获取 operationId；页面刷新丢失输入时使用只读 operation-lookup。幂等查找先于“请求已失效”判断，但仍先认证并校验回执读取权限，不能让重试绕过身份撤销。

稳定错误码：`interaction.invalid_input`（400）、`interaction.forbidden`（403）、`interaction.not_found`（404）、`interaction.version_conflict`/`interaction.already_resolved`/`interaction.idempotency_conflict`（409）、`interaction.source_unavailable`（503）、`interaction.rate_limited`（429）。已受理操作的 unknown 用回执 reconciling 表达，不返回“操作失败请再点一次”。存在性敏感资源统一 404；403 用于已可见事项无动作权。

### 5.3 分页、权限与完整性

列表默认 20、最大 100。游标含版本、Workspace、当前用户/授权指纹、筛选和最后排序键，以服务端签名保护；不包含原始证据。排序为 expiresAt NULLS LAST、requestedAt、id。权限变化使游标失效并要求重查；分页是实时视图，新增项目通过首屏刷新发现，前端按 itemId 去重，不承诺跨页不可变快照。

coverage 按 workspace/source/扫描周期记录，并设置新鲜度期限；曾经扫描完成不代表永远 complete。发生来源失联、缺页、事件缺口或角色资格依赖失败时降级 partial/stale，复原需完整核对。

count 为当前授权和投影水位下的准确值，仅 coverage complete 且接收资格检查完整时返回整数；否则 count=null、knownCount=N，并说明不完整。不得用未鉴权候选总数，或本页条数充当总数。首期通过有界批量资格查询求值；超预算降级 partial，不回退逐个串行无限扫描。列表与计数读取同一投影事务快照；权限检查若涉及不同存储，只在可取得稳定资格版本并在查询结束复验未改变时标为准确，否则返回 count=null。授权不可用时不返回新敏感内容，源业务暂不可用与授权不可用分别处理。游标授权指纹只能来自真实可核验版本；无统一权限版本时采用每页重验，不声称签名游标可以识别所有撤权。asOf/freshness 说明它与实时来源的差异。

## 6. 操作执行与结果恢复

### 6.1 提交过程

1. 认证真实操作者，先按 workspace/actor/key 查找已存在 operation 并校验其当前读取权；同键不同规范化 payload 返回冲突。只有新操作才要求读取当前有效源请求，源请求归档/暂不可用不阻塞有权用户读取已有回执。
2. Reader 加载有效请求，校验 action、版本、必填输入及授权；将服务器解析的 sourceRef 写入 immutable input，客户端不能提供执行用户。
3. 在事务内保存 operation=accepted 与稳定 source_command_key，提交后才返回 202；Web 不等待 Runner 执行。
4. worker 领取租约，重新加载身份和来源权限。首次派发先在事务内由 unattempted CAS 为 may_have_been_sent，提交后再调用 Apply；恢复已可能派发的操作先 LookupOutcome，再按来源能力决定同键重试或只读核对。租约 token 防止旧 worker 写回，不负责源端 exactly-once。
5. 源端返回明确决定证据后，保存 confirmed + 实际 outcome；明确未生效拒绝保存 rejected；超时/断线/源端结果不明保存 reconciling。
6. operation 更新及回执投递意图同事务提交；事项状态最终取原来源确认，不由 operation accepted 自动改成 resolved。

指纹包含 Workspace、item/source version、action、规范化 inputs、actor 及受治理 execution identity（若适用）；同时冻结输入 schema 和规范化算法版本，重试不能使用新 schema 重新解释旧答案；不含渠道 UI 展示信息。Web 与 IM 使用不同 key 的同时提交由源端 pending/version 原子判定，仅一个决定生效；另一个显示已处理，不能覆盖胜出的决定。

合法迁移为 accepted → executing → confirmed/rejected/reconciling；租约失效的 executing 先进入核对，不能直接当作未执行重新发命令。reconciling 只能在明确源结果后进入 confirmed/rejected，或满足下述源端安全同键重试合同后回到 executing。confirmed/rejected 不重开；用户的新意图使用新 operation。原请求取消/过期与操作未知可同时存在，终止请求不抹去可能已经生效的决定。

下图中的所有回执均在持久提交后才对外可见：

```mermaid
sequenceDiagram
  participant U as Web或IM动作适配
  participant I as 交互服务
  participant P as PostgreSQL
  participant W as 操作worker
  participant D as 原领域/Runner
  U->>I: 提交item/version/action和幂等键
  I->>D: 校验当前请求与授权
  I->>P: 事务保存accepted操作
  P-->>I: 已提交
  I-->>U: 202和operationId
  W->>P: 带租约领取
  W->>D: 复验当前授权
  alt 首次派发
    W->>P: 持久标记may_have_been_sent
    W->>D: Apply原source command key
  else 已可能派发
    W->>D: LookupOutcome原命令
    opt 满足源端安全同键重试合同
      W->>D: Apply同key及完整指纹
    end
  end
  D-->>W: 明确结果或不确定
  W->>P: 事务保存回执与投递意图
  U->>I: 查询回执
  I-->>U: 实际决定或待核对状态
```

### 6.2 派发与重试

| 场景 | 允许动作 |
| --- | --- |
| 首次执行，dispatch_phase=unattempted | 当前授权/版本有效后，先持久标记可能派发，再调用原键 Apply；无需等待不存在的历史回执 |
| 已可能派发；源端确认结果 | 保存真实回执，不再次执行 |
| 已可能派发；仅 not_found/临时传输失败；源支持持久原子同键去重且记录仍有效 | 同 key、同完整指纹重投；旧延迟请求与新请求由同一 inbox 合并 |
| 已可能派发；源端明确 OutcomeUnknown 或不具备去重保证 | 不自动重投；保持可定位的 reconciling |
| 源确认未生效的终态拒绝 | rejected；修正后的新意图使用新键 |

持久派发标记和网络发送之间崩溃会留下保守的 may_have_been_sent，不能以进程没有收到响应断言未发送。不同来源必须声明实际具备的重试能力；通用 worker 不猜测。

### 6.3 Task 审批的具体核对

增加 Task 合同的结果读取能力：按原 command key + ApprovalID 查询决定，返回实际 decision、generation、artifact reference、持久时间及后续执行状态。优先从 ApprovalJournal 和 Runner durable inbox/receipt 取得；当前公共 Runner port 仅 ApplyCommand 返回 Execution，需要补只读 `LookupCommandOutcome` 及协议映射，不能靠重放一个新命令探测。

Runner 回执丢失时，按同一个 key 查询或在源协议明确允许时重放同一个完整指纹。`OutcomeUnknown` 保持 reconciling 并暴露可定位原因，禁止自动生成新 key。要求修改时 Runner 已切换 generation、Control Plane 保存失败，恢复过程先核对 Runner 决定，再幂等推进已确认代次，不重复批准。

源端 LookupCommandOutcome 请求至少包含 Workspace/Task、command key，服务端匹配原指纹和主体权限；返回 status、实际 decision/request ID、appliedGeneration、appliedAt 及结果引用，不返回完整输入或执行秘密。 Task 重试遵循 6.2 节的同键、完整指纹、持久去重及保留期合同。Control Plane 的代次更新依据实际 appliedGeneration，不能因用户输入 request_changes 就自行加一，尤其要覆盖到期被转换为 timeout 的情况。

旧 HTTP 入口保留 URL 和 accepted 兼容响应，但将协调路由到同一 Submit；新增 operationId 为可选字段。Task 详情页逐步改用统一回执。内部 worker 调原领域命令，不能再次调用兼容 HTTP handler 形成递归。旧调用未进入公共操作记录时，其决定仍会通过源观察使新事项收敛。

### 6.4 私有回执与受众可见结果

操作私有回执与事项公开结果分开：operation-get/lookup 只返回操作者或明确审计主体有权读取的记录；其他渠道/其他有权用户通过 item-get 获取当前事项的授权结果摘要。渠道更新 worker 依据来源决定生成受众可见投影，不冒用操作者身份读取私有 operation，也不把完整答案/拒绝原因自动发群。事项结果可一致，敏感字段按受众不同裁剪。

### 6.5 各来源的完成标准

| 来源 | confirmed 的证据 | 不能据此判断成功 |
| --- | --- | --- |
| Task 审批 | 匹配 command/request/version 的实际审批记录 | HTTP 202、任务不再暂停、前端卡片消失 |
| Task/Chat 持久问题 | 同请求版本的已接受答案/拒答回执 | 新增一条聊天消息 |
| 原生问题延续 | 带原 QuestionResponse 的幂等 Turn acceptance | 任意新 Turn 被创建 |
| 工具权限 | 原 runtime 接受的 requestId/选项及可核对响应记录 | 只有 permission_resolved 且不含决定关联的事件 |

权限响应源若只能一次性内存交互，C 阶段必须先增加请求 incarnation、持久响应意图与结果核对；运行时无法确认结果时保留 unknown/expired，不安全重试。不能以公共队列消除远端不确定性。

### 6.6 worker 运行合同

初始建议：单次调用超时 10 秒，租约 60 秒、每 20 秒续租，每实例最多 8 个并发来源调用；参数需根据真实压测调整，不作为 SLA。退避采用有界抖动的 1/3/10/30 秒，随后每分钟核对；15 分钟未确认标记需关注并降频到 5 分钟，仍保留记录。来源到期不等于可删除不确定命令，继续只读核对。

请求明确未发送且授权撤销可 rejected；已可能发送后授权撤销，worker 禁止再次 Apply，只允许服务端最小结果核对，不能把可能成功动作标成未发生。进程退出停止领取、等待有界执行、续租失败不写结果；后继 worker 通过原 key 恢复。所有恢复动作均保留原意图，操作日志不回写用户新的决定。

## 7. 统一通知投递

### 7.1 目标规划

通知采用统一链路：来源事件 → 接收资格与渠道偏好 → 已授权渠道目标集合 → 每目标一条持久投递记录 → 渠道适配器 → 投递回执。Web、Lark 及后续 Bot 在此模型中平等；channel_kind 只选择适配器，不决定通知的重要性、业务内容或是否有资格参与。相同业务事实和动作语义按受众权限裁剪。平等不表示默认向所有渠道广播；实际目标由明确偏好、通知规则和有效绑定共同确定，没有外部绑定的用户仍可通过 Web 接收。

interaction 负责统一投递规划和 outbox 状态，渠道适配器复用 userstate 或现有渠道 outbox。已规划目标持久化；重试复用原目标和去重键，不重新按“最近活跃渠道”扩散。发送前重验接收资格、偏好及绑定；失去资格的目标记为 suppressed，不影响其他目标。新增渠道或修改偏好不会自动补发历史通知，历史补发需要明确规则。

### 7.2 投递状态、凭据与恢复

各渠道共用 pending/sending/delivered/failed/unknown/suppressed 投递状态及租约、重试、去重规则，每个目标独立记录。适配器返回明确的凭据：Web delivered 表示通知已持久写入用户收件箱；外部 IM delivered 表示供应商已确认接受消息，具体凭据写入 destination_receipt。下游仅入队不等于最终 delivered，须继续核对结果；所有渠道的 delivered 都不表示用户已读或工作已处理。某一渠道失败不阻止另一渠道送达，也不改变业务状态。

目标入队成功但本地 ack 丢失时，重复入队得到同一记录；外部发送成功但供应商响应丢失时可为 unknown，只有支持查询/去重的渠道才自动重发，否则保留待核对。统一恢复规则按渠道能力执行，不能承诺零重复消息。Web 浏览器离线不影响收件箱持久投递；重连读取原通知，不产生新通知。读取状态仅在有可靠证据时记录，不推断外部已读或跨端自动已读。

同一投递行可合并新的 desired_revision；worker 只确认自己实际发送的 revision。发送期间若又有更新，行仍保持待发，不将最新 revision 一并标完成。站内通知与 IM 的 dedupe 分别在目标存储生效，跨渠道不能用一次发送成功跳过另一目标。

### 7.3 站内通知存量兼容

站内通知新增可选 `sourceKey` 与类型化 `target={kind,id,workspaceId}`，保留 title/detail/link/ReadAt。为新 sourceKey 建 user/workspace/sourceKey 条件唯一索引；重投更新内容不清空 ReadAt。旧通知无 sourceKey 保持原行为，不强行按相同标题合并。审批事项与通知按来源关联，已读不修改原事项。

## 8. Web 与外部 IM 渠道接入

### 8.1 Web 智能助手入口

Web HTTP adapter 与外部 IM callback adapter 共用 channel/interaction 的视图/输入/回执映射，再调用同一 interaction 服务；Web 的身份验证与传输仍由现有 HTTP 层负责，不接入供应商插件 worker。

扩展 `fusion:open-assistant` 为带版本的类型化目标事件，兼容原无载荷打开：`{v:1, workspaceId, target:{kind:"item"|"delivery", id}}`。事件只是定位信息，服务端重新授权；跨 Workspace 目标先经过既有显式切换流程，不能把旧 scope 的请求发送到当前 Workspace。

GlobalAssistant 维护内容状态 chat/list/item/delivery，与 conversation params 分离。结构化列表及卡片作为面板内容组件，不伪造消息塞入 WorkspaceChatPage。用户真正追问时，把明确 source/version 引用加入本次 assistant context，再按既有 chat.send；新查询工具仅允许 List/Get/EvidenceSummary，不向模型暴露 action-submit。现有 ActionProposal 仍负责新建工作等后续行动。

### 8.1.1 已确认 V2 交互与页面接入合同

默认仍是原 Task 详情，助手关闭；不新增工作中心或默认三栏。通知铃铛的“在助手中查看”、Task 的“查看待处理/查看处理结果”和原助手入口，均使用同一个类型化目标导航。打开通知可独立标记已读，不改变事项有效性或业务结果。

复用现有 `AssistantPanel`、`AssistantLauncher` 和头像，维持悬浮及右侧停靠两种模式。停靠由既有 ProductShell 布局让出空间，不在 Task 内另建助手。面板内容提供待处理、交付、对话；真实聊天保留原会话、历史及执行身份，不将结构化卡片写成假消息。关闭、重开、切换标签及停靠保留同 scope 的未提交草稿；跨用户/Workspace/请求版本不得串用。

| 用户动作 | 导航与数据合同 | 可见结果 |
| --- | --- | --- |
| 从通知进入 | workspaceId + 类型化 itemId；查询最新授权视图 | 精确定位该项，不按标题匹配或默认选第一项 |
| 查看审核依据 | 卡片内的受限交付摘要；证据绑定请求版本 | 明示通过、未验证和不可访问；不把运行成功当验收通过 |
| 查看完整证据 | 回原 Task 的产物位置，保留来源参数并关闭助手 | 使用原详情权限与产物浏览，不做第二套文件系统 |
| 批准 | 持久受理后显示核对状态；confirmed 后刷新事项和 Task | “审核已通过，等待继续”与执行完成分别显示 |
| 要求修改/拒绝 | 共享 Dialog 收集必填原因，关闭返回原触发按钮 | 空输入不提交，确认后禁用重复提交并保留同一意图 |
| 在另一渠道查看 | 相同来源请求与版本重新授权读取 | 已处理显示“审核记录”和真实决定，移除失效操作 |
| 通知失败重试 | 同 target_key 重试，重新渲染当前已授权 revision | 不重做审批、不重复创建另一渠道通知 |

Demo 中顶栏场景、投递故障开关、日志和 Web/Lark 切换属于评审控制，不进入生产 Console。生产 Lark 是外部消息界面，Console 不嵌入模拟 IM 面板。V2 是交互验证，不构成真实 API、跨进程持久化或真实 Lark 验收证据。

### 8.2 Web 刷新、草稿与回执恢复

React Query key 必须包含 user/session scope、workspace、kind/itemId/filters。事项显示时可先展示已授权缓存，但 fresh 查询完成前禁用动作。切换 Workspace/登出取消在途请求、清除可执行上下文及对应缓存；使用 AbortSignal 和 scope 校验防止旧响应写入新页面。

初始刷新建议：助手可见时列表/事项每 10 秒，操作未决时按 nextPollAfterMs（初始 2 秒、逐步至 10 秒），窗口重新聚焦立即刷新；页面隐藏停止展示轮询，后台业务 worker 继续。通知铃铛复用同一 query，不多建轮询。所有计时为可调整体验参数，不保证外部渠道即时一致。

提交前生成并保存一个当前表单意图的 Idempotency-Key，双击/超时/重载沿用；明确失败且用户修改内容后才生成新 key。sessionStorage 仅保存 operationId/key/目标，不保存敏感答案或证据；表单草稿保留内存并按 user/workspace/item/requestVersion 隔离。刷新后：已有 operationId 用 operation-get，仅有 key 用 operation-lookup。lookup 的 404 仅表示尚未观察到受理，原请求仍可能晚到；短时继续查询并保留 key，不自动新建意图。输入已丢失时不自动重提；用户重新填写并确认后仍使用原 key，服务端拒绝同键不同输入，直到旧意图结果明确。未提交草稿不承诺持久保存。

共享组件建议为 InteractionList、InteractionDetail、InteractionActionForm、OperationReceipt、DeliverySummary；先查看现有 primitives，复用 Button/Dialog/Tabs/Select 等，不重复组件行为。限制 Web 支持的 schema 控件为现有文本、单/多选等；不支持时显式跳原详情，禁止忽略必填字段。生产样式及桌面验证遵循 [Console 规范](/technical/adr/console-frontend-design-system.md)。

### 8.3 外部消息与动作 token

外部消息映射使用第 3.3 节的 `channel_interaction_messages`。CardKit cardId、sequence、pending 等供应商私有字段由插件解释，沿既有不透明 Delivery JSON 合同持久化，业务层不解析。卡片按钮仅携带随机 `actionToken` 与表单输入；token 在服务端映射准确 item/version/allowed action/目标消息，绑定 message/chat/tenant，转发不能获得权限。旧卡继续走旧目标解析；新卡不用空 TurnID 冒充原 ProgressCard。

actionToken 使用第 3.3 节的 `channel_interaction_actions` 持久化。原始随机 token 只存在待渲染的受控 payload 中，审计日志不记录；业务查询按 hash 定位并重新鉴权。

在调用供应商发送前，以同一业务事务保存 pending 消息绑定、完整动作 token 集合和待发消息。发送成功回写 external_message_id 后才激活 token；发送结果未知或回调先到而消息定位尚未确认时返回可重试的“卡片同步中”，不能执行，也不消费 token。恢复通过投递回执/供应商核对补齐绑定，无法核对保持未知。新消息版本或修正输入可以生成新 token，但不能仅因重复渲染生成第二个执行意图：同一持久 render revision 复用 token；旧版本的 token 禁止新意图，仍允许有权操作者查询其既有回执。

### 8.4 外部回调与执行身份

Lark 回调流程：插件处理协议验真/解码 → imgateway 中性动作 → Control Plane 校验身份/业务绑定并由现有 card action inbox 持久受理 → worker 经 channel/interaction 调公共 Submit → 保存 operationId → 公共回执形成中性回复 → 插件渲染并更新卡片。协议真实性与平台业务授权属于不同层，不互相替代。新卡 callback 的公共幂等键固定为 provider/tenant/actor/actionToken 的服务端派生值；actionToken 绑定一项动作及版本，输入内容参与指纹，同键换答案返回冲突。表单校验失败不占用提交意图；已明确未生效且允许修正输入时，刷新卡片生成新的 actionToken；不能复用一个已拒绝的操作去覆盖原输入。渠道 inbox completed 只表示成功转交公共 Submit，不表示业务决定生效；即时提示使用“操作已收到，正在处理”。Task 新动作和旧 permission/answer 分阶段接入，同一条消息只能指定一个动作路由，避免双重执行。

区分 actorUserId 与 executionUserId：Task 以真实审批人为主体；群 Bot 若按现有规则使用执行身份，由可信渠道适配证明委派关系，并同时校验操作者动作权和原执行主体权限。不能把群 Bot 身份的广权限转给任意群成员，也不能为了“跨端一致”强行将两种身份合并。

### 8.5 卡片更新与群受众

卡片更新按 message binding 串行，发送前重读最新 desired_revision，旧 worker 不能把本地 rendered_revision 回写为新值；外部更新接口缺少 CAS 时，崩溃/超时可能短暂乱序，后续重新投影修复。按钮执行仍读取实时状态。群消息只投递适合该群授权范围的摘要，个人可读不代表可以发群。

## 9. 迁移与实施计划

渠道包收敛与待处理、交付能力共同交付。各阶段均有退出条件；设计确认不代表已实施。

### 9.1 实现前置条件

以下是已发现的工程工作，不是需要重新询问用户的产品选择：

- Task 终态通知与 retention 条件解耦，补源事务 outbox；有效审批/问题完整枚举不能只依赖当前加载对象。
- Runner/Task 新增只读命令结果查询，保留 timeout/unknown 及 request_changes 部分成功事实。
- 工具权限响应需确认并补齐源端去重/核对；未满足前不能宣称 C 阶段完成。
- 逐来源明确当前接收资格，不能用 Workspace membership 统一替代业务权限；共用来源资格查询同时服务 Web 与 IM。
- 产物证据需绑定真实版本，缺少条件 ID/检查报告时保留未验证，不能用模型补齐。

源端合同测试必须覆盖工具权限持久决策、Runner 只读回执与命令保留期、完整来源枚举及权限资格、证据版本映射。协议不可满足时保持不可用/未知并修订阶段计划，不能用展示层替代源端保证。

### 9.2 A0 渠道包收敛

1. 按实际职责清点 `channel/lark` 的生产代码、测试、装配和迁移入口；通用会话绑定、授权、路由、投影及业务 inbox/outbox 迁入 `channel/conversation`，同步包名、导入和业务注释。
2. 供应商 SDK、协议验真、卡片渲染、私有错误/投递状态归既有 `libraries/plugins/im/lark`；中性端口归 `libraries/imgateway`，不新增部署单元或远程调用。
3. 保留现有数据库内容、已生效 SQL、外部协议和稳定幂等身份；迁移源码所有者及 embed 路径时核对历史 SQL 内容不变、迁移只运行一次。
4. 更新 bootstrap、相关来源/渠道适配、测试和依赖门禁；完成切换后删除旧 Go 包，不以长期 alias 或转发壳保留两个业务入口。
5. 验证私聊/群聊授权、绑定切换、问题/权限回调、投递租约、去重、顺序和崩溃恢复；新增通用能力消费迁移后的包，不再向 channel/lark 添加业务。

A0 完成条件：原渠道行为回归通过，存量持久身份与事务保证保留，供应商依赖没有进入 Control Plane 业务或 imgateway，旧源码路径不再有生产消费者。历史文档、SQL 表名和幂等键中的 lark 字样不按代码路径残留处理。A0 先于 A2 Web/IM 接入完成；A1 中不依赖渠道迁移的仓库与来源工作可独立推进。整体验收必须包含 A0，不能只交付新 UI 和回调。

### 9.3 数据迁移与分阶段交付

所有迁移采用新增表/可选列/索引，不修改已生效 SQL。新表归 interaction 自有 migrations，Task outbox 归 Task，通知扩展归 userstate 新迁移，新增通用 IM 事项绑定归 channel/interaction，既有会话业务表随源码由 channel/conversation 持有，历史 lark 表名与迁移内容保持；bootstrap 仅装配各域 migrator。历史混合迁移位置保持。全新库与存量库都运行相同追加迁移。

| 阶段 | 代码边界 | 退出条件 |
| --- | --- | --- |
| A0 渠道边界收敛 | 审计并将 channel/lark 的平台会话业务迁往 channel/conversation，协议残留归既有插件；同步导入、装配和门禁 | 保留原事务/租约/身份/数据，旧渠道回归通过，无新旧双权威和长期转发壳；只处理本能力涉及的渠道包 |
| A1 基础及来源 | interaction 仓库/查询/operations；Task 完整来源读取、终态事件与审批结果查询；相关 Runner port/Proto | 实库验证枚举完整、持久受理、命令丢响应恢复、代次和并发决定；尚未启用 UI |
| A2 Web/IM 纵向链路 | GlobalAssistant/Web HTTP 渠道、通知目标、统一 channel/interaction、外部消息绑定、imgateway 合同和 Lark 插件渲染/回调、统一 HTTP/OpenAPI；原详情兼容接入 | 同一 Task 请求两端可处理，模型不可用仍能操作，旧入口有效、旧卡不误执行 |
| B 交付证据 | Task/Automation delivery 投影、证据查询和统一展示 | generation/产物版本明确，未验证/不可访问分开，消息重放不复制交付 |
| C 问题与权限 | 各自来源 adapter 与源端核对缺口；现有渠道动作逐项切换 | 同身份权限及输入合同一致，问题答复/授权不会因恢复重复执行；新 Bot 合同测试通过 |

### 9.4 开发隔离与落地顺序

用户已授权在独立 worktree 开发。以明确的主干提交为基线，仅迁入本任务已确认方案；不带入主工作区未提交的遥测、定价及其他并行修改。分支使用 `codex/unified-interaction`。任务记录逐阶段列出代码、验证结果和剩余范围，未经测试不标完成；本次授权不包含提交、推送或部署。

实施顺序为 A0 与独立 A1 存储并行，随后先完成源端命令只读核对，再联调 A2。核心操作记录必须经过隔离 PostgreSQL 的幂等冲突、并发认领、租约接管、派发前后崩溃和授权撤销验证，才能接 UI。禁止先以进程内 map、占位成功或直接调用旧接口宣称跨渠道链路已完成。源端查询、HTTP/OpenAPI、生产界面和外部卡片分别形成可审查变更；初始未装配的基础代码不改变线上路由。

各阶段退出条件沿用上表。基础设施合入不自动开启来源：只有完整枚举、实时权限、版本判断、持久去重及结果核对齐备的来源才可开启操作。缺失其中任一条件时继续保留原详情入口，不能将局部通过说成整套已交付。

### 9.5 灰度、兼容与关闭策略

启用按来源和 Workspace 范围控制，先部署可兼容后端并完成回填，再启用新卡/Web；不把所有旧卡强制失效。单条请求明确选择旧/新呈现路由；旧入口决定仍由源事件同步。新通知发送替换原尽力回调时，在同一启用范围关闭旧发送路径，避免双发。

关闭功能只关闭新发现/呈现入口，继续处理已经受理的操作和投递核对。数据不回滚删除，旧详情仍可操作；数据库有未决新格式记录时不得降级到完全不识别它的旧二进制。版本兼容由显式 schemaVersion 控制，未知版本拒绝处理并保留记录。

## 10. 验收与可观测性

### 10.1 风险验收矩阵

| 风险 | 必需验证证据 |
| --- | --- |
| 事务提交前/后崩溃 | 实库故障注入证明源事实、投影和投递意图可恢复；不以 mock worker 代替事务验证 |
| 首次派发与晚到旧包 | 首次操作可以正常发送；在派发标记后、发送前崩溃，再出现同键迟到包，源端仍只产生一个决定；OutcomeUnknown 不被重放 |
| 刷新丢失首个响应 | 服务端已受理但客户端无 operationId/输入，凭原 key 只读找回；lookup 404 不导致自动新键重提 |
| 渠道平等投递 | 同一事件依偏好生成 Web/Lark 平等目标并独立去重；覆盖 Web-only、IM-only、双渠道、一端失败、浏览器离线和重试期间偏好/绑定变更；不误报送达/已读，不自动补发或扩散历史事件 |
| token 与卡片生命周期 | 发送前后崩溃、回调早于消息绑定、重复渲染、过期/旧 token，均不误执行；完整绑定恢复后可重试 |
| Runner 已接受但响应丢失 | 相同 source key 恢复到真实决定；统计源端副作用一次，保留 unknown 场景 |
| 统一渠道合同 | 相同主体/权限、事项版本和输入在 Web/外部 IM 得到相同动作语义及业务回执；能力裁剪不扩大权限或丢弃必填项；Web 不要求外部租户/消息绑定 |
| Web/IM 同时相反决定 | barrier 控制交错，源端仅一个决定生效，另一端得到冲突/实际回执 |
| 要求修改及代次更新失败 | Runner 已更新、Control Plane 保存失败后恢复；旧审批和证据不能批准新版本 |
| 授权撤销/群重绑 | 读取、回调入队、后台执行和投递四个时间点分别撤权；不泄漏或擅用执行身份 |
| 查询完整性 | 超过 100 条通知、多个分页、来源失联后水位过期、部分未就绪、跨存储权限变化；count/null 与展示一致 |
| 跨端结果与私有回执 | 操作者能只读找回私有回执，其他端按事项授权显示结果，群摘要不复制私人原因/答案 |
| 重放/乱序 | 重放历史事件、旧 revision、两个投递 worker、外部发送结果未知；不重开事项或重复业务动作 |
| Web 状态 | 旧响应、跨 Workspace、草稿、双击、刷新恢复、模型不可用、键盘和焦点；production build 浏览器验收 |
| IM 真实链路 | 测试租户卡片/表单/回调、批准与修改、旧卡、群转发、权限拒绝；不能只用 JSON fixture 宣称通过 |
| 迁移与兼容 | 空库/旧库升级、旧 notification 和 card payload、新旧入口同时存在、关闭新入口后的在途恢复 |

### 10.2 工程与真实链路门禁

实施门禁：受影响 Go 包测试及 race、隔离 PostgreSQL 集成、OpenAPI/Proto 生成检查、依赖门禁、组件合同/相关页面测试、TypeScript 和 production build，最终运行仓库 `make verify`。桌面 1024/1440/1920px，涉及超宽追加 2300px；真实 IM 与真实模型证据独立报告。

依赖门禁继续验证控制面业务及 imgateway 不导入 IM 插件/SDK、插件不导入 Control Plane internal，Web 公共交互不依赖 Lark 或外部消息必填字段；新增能力不得因复用渠道而绕开已确认的三层边界。

### 10.3 观测与审计

新增指标只使用低基数 source/action/outcome：source_lag、partial_queries、operation_age、reconcile_pending、delivery_retry、lease_lost；日志携带 item/operation/source-command/event ID，输入和凭据脱敏。原业务审计记录 actor、受委派 execution identity、对象/版本、决定与命令关联；交互日志不是业务审计替代品。

### 10.4 当前实现与验证边界

2026-09-29，独立开发分支 `codex/unified-interaction`，基线 `e3435527`。下表描述源码实现；尚未提交、推送或部署。

| 范围 | 已实现 | 边界 |
| --- | --- | --- |
| A0 分层 | 通用平台渠道从 `channel/lark` 迁移到 `channel/conversation`，保留历史 SQL、绑定和回调身份 | Lark 协议仍归插件；组合根只负责接线 |
| A1 Task 来源 | 持久 Task keyset 分页、事项投影、实时权限、新鲜度、已处理记录；请求版本绑定 Workspace/Task/WorkNode、精确请求时间、代次、产物摘要 | 覆盖保守标为 partial/stale，`count=null`；旧 Runner 缺精确版本能力时停用操作 |
| A1 操作恢复 | 私有回执、不可变意图、来源命令键、租约、派发标记和纯读 Lookup；Runner 在实际决定时原子校验版本；本地代次修复失败独立重试 | `not_found` 不授权重发，`unknown` 不自动执行；批准不等于 Task 完成 |
| A2 Web | 五个 `/api/v1/interactions/` API、可信主体、实时 scope、幂等恢复；助手待处理和回执、原因表单、通知与 Task 定位、原详情证据入口 | 复用原聊天；交付页明确说明尚未接入，不用 Demo 数据伪装生产结果 |
| A2 通知 | 首次启用水位持久化；新请求与结果事件同事项事务保存；失败事件持久退避；目标独立 outbox、空目标冻结、真实凭据与修订更新 | 首期只自动规划明确 Task owner 的 Web 收件箱；不要求 IM 绑定，不广播 Workspace |
| A2 外部渠道 | 中性卡片合同、持久 token、供应商发送检查点、同卡结果更新、持久回调 inbox，真实 Lark factory 接线 | 只有显式个人来源绑定才能选为外部目的地；Task 尚无此绑定来源，默认不会发 Lark；群受众未开启 |
| B / C | 保留设计合同及现有入口 | Task/Automation 交付、问题、运行期工具权限尚未纳入统一来源 |

#### 启动与执行

组合根 `configureInteractions` 依次迁移操作、事项、投递和渠道消息存储，装配 Task adapter、核心服务、HTTP handler、Web sender 与 Lark 会话桥。统一操作接口只经过身份中间件，幂等由交互服务负责；不能再套通用 HTTP 响应缓存，否则旧 202 会遮蔽最终回执，缓存还可能跳过当前资格检查。

`Runtime` 分别运行有界操作、事件规划、投递及分页扫描，来源失联不阻塞其他循环；取消后等待 worker 退出，再关闭 Manager/数据库。扫描每页 10 个 Task，每页有总超时；不会把扫描失败当作来源请求取消。`ResultReconciler` 仅在来源已确认后补齐本地状态，失败保留 reconciling；后续通过原命令 Lookup 和本地修复恢复，不再次 Apply。

#### 数据与通知

Runner 明确返回请求条件冲突时，核心记录 `Rejected/request_changed`。当前 Runner 尚无持久拒绝日志；若拒绝响应丢失，之后查不到命令或缺少匹配 journal 仍保留结果待核对，不推断为拒绝，也不重发。这是已知恢复能力边界，后续需源端持久 rejection 合同才能收敛。

`RequestVersion` 是业务请求身份；`ViewRevision` 是字符串摘要，仅反映展示变化。Runner 投影保留精确时间与实际审批日志，不能用毫秒截断时间做原子比较，也不能只按可重用的 ApprovalID 关联历史决定。

首次新请求生成 revision 1，已有请求变为已处理/失效生成 revision 2，两者使用同一个 ItemID 作为稳定 SourceKey。仅已产生首个通知事实的事项允许生成结果事件；部署前的历史事项可查询但不自动群发。目标首次规划后冻结，即使当时为空；后续绑定或偏好变化不扩大历史受众。Web 重投更新原通知，保留创建时间与已读事实；外部消息更新保留原供应商消息身份。

当前 `Intent.Inputs` V1 为文本键值，覆盖首个 Task 审批来源。复杂问题、多选与权限 schema 需在 C 阶段单独升级。业务资格仍按原 Task 的当前 Workspace 访问规则；没有新增一个虚构的审批人名单。每次接受与执行均重验资格，外部绑定只用于定位，不能授予业务权限。

#### 验证记录

`make verify` 通过；最终前端全量 187 文件/1553 项、TypeScript 和 production build 通过。相关来源、Runner、持久队列、渠道、HTTP 和启动装配的隔离 PostgreSQL、race 及接口测试通过。正式浏览器夹具覆盖 1024/1440/1920/2300px 的悬浮/停靠八组布局、长摘要、原因表单、焦点/草稿、原键恢复和通知定位，pageerror=0；详细证据记录于任务 Review。浏览器使用 production build 与隔离 API 夹具，区分前端合同验证和真实认证业务验收。真实 Lark 租户、真实模型及部署后业务 E2E 未执行。

## 附录 A：现状证据与能力缺口

以下是实施前的源码基线与能力缺口；当前新增实现以第 10.4 节为准。本次独立 worktree 已完成 CodeGraph `init`，索引 `complete`，并据实际源码与测试核对操作恢复链路。静态调查不代表真实 IM 或模型业务验收。

| 现有链路 | 已确认事实 | 设计影响 |
| --- | --- | --- |
| `taskruntime.decideApproval → Manager.DecideCompletionApproval → runner.ApplyCommand` | 实施前 HTTP 返回 accepted，Manager 丢弃 Execution 并按预期代次加一；A1 已改用真实结果并增加只读核对 | HTTP 202 仍只是受理；公开统一回执与页面接入尚待 A2 |
| Runner `ApplyCommand` | 已有持久 inbox、指纹检查和 applied snapshot 恢复；不确定结果明确阻止自动重放 | 复用同一个命令键；新增只读核对能力，不绕过 outcome unknown |
| DAG `DecideApproval` | 审批绑定 ID、产物和 generation，有 ApprovalJournal；到期可能将输入决定转换成 timeout | 用户点击批准不一定得到批准；回执读取实际决定 |
| Task `observeTerminal` | 通知在保存后尽力执行；终态观测还受快照/保留策略条件影响 | 需把业务终态记录与保留策略拆清，并同事务记录通知事实；只补一个发送 worker 不够 |
| `userstate.PostgresRepository` | 通知按 user/workspace 查询，最近 100 条；没有业务来源去重键 | 新增可选目标/来源键及幂等写入，保持现有已读行为 |
| Lark card actions | 验真/鉴权后持久排队，租约 worker 执行；目标依赖 Conversation/Turn，动作含 permission、answer 等 | 新增类型化业务目标及公共 Submit 适配，保留原卡兼容，不伪造 Turn |
| Lark permission 业务路由 | 当前调用 `RespondAgentSessionPermission`；此调用参数没有通用操作幂等键 | C 阶段先补源端决策核对合同；不能仅凭交互层记录宣称权限响应可安全重试 |
| Agents Run 持久化 | 终态更新与完成事件在同一 PostgreSQL 事务；列表有数量限制 | 消费既有持久完成事实，新增专用分页，不拿受限列表当全集 |
| Web `GlobalAssistant` | 已有浮动/固定、页面关联、历史、草稿；打开事件无事项载荷 | 扩展打开目标与内容区，保持助手会话及原 Bot 会话独立 |

来源适配必须区分 Task 持久问题、Bot 持久问题、需新 Turn 延续的原生问题以及运行期权限；它们可以共用显示合同，但不能共用一个猜测式答复函数。
