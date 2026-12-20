---
type: Research
title: Paperclip 与 Fusion 产品异同及借鉴优先级
description: 基于两个本地仓库的源码对照工作责任、执行、协作、交付、预算与学习，区分实现、实验、设计及运行验证边界。
tags: [paperclip, fusion, product, collaboration, governance, learning]
status: draft
updated: 2026-11-04
sources:
  - resource: https://github.com/paperclipai/paperclip/tree/53aad90b9e83dc147707797bf224bec12600b171
    title: Paperclip 本地检出的固定版本
  - resource: ../../business/product-strategy-and-domain-model.md
    title: Fusion 当前产品领域与已确认边界
  - resource: ../architecture-overview.md
    title: Fusion 当前组件和执行权威
  - resource: ../adr/notification-im-attention-and-delivery.md
    title: 已确定方向但尚未实现的 Web 与 IM 交互设计
  - resource: ../../../components/control-plane/internal/bot/task/policy/model.go
    title: Fusion 现有模型月度额度准入
---

# Paperclip 与 Fusion 产品异同及借鉴优先级

## 1. 范围、版本与证据口径

本文是 2026-09-29 的研究快照。已删除的 Routine 与 Bot 配额源码引用固定到调查提交，仅证明当时行为，不作为当前运行合同；现行自动化边界见 [助手退役决定](../adr/agent-cowork-assistants-retired.md)与[定时编排实现](../../../components/control-plane/internal/agents/flowschedule/cronjob.go)。

- Paperclip：本地检出 `paperclip` 仓库，提交 `53aad90b9e83dc147707797bf224bec12600b171`。本文外部源码链接固定到该提交，内容从本地读取。
- Fusion：当前 `fusion-harness` 仓库，调查基线提交 `e3435527c8db3149e4c0303e084a25f1af4638ef`，同时读取当前工作区。产品模型、通知/IM、前端与分层文档存在并行未提交内容；这些设计不能计为该提交已交付功能。
- 方法：CodeGraph 准备与窄查询，随后核对 UI 路由、API 挂载、领域 schema、应用接线、服务实现及已有测试入口。Paperclip 索引 init/complete（6152 files）；Fusion sync/complete（3531 files）。对动态插件和外部 Provider 不宣称遍历完整。
- “已接线”表示能在源码中追踪入口至实现；不表示本地环境已运行成功。“设计”表示当前项目文件中的目标；“建议”表示本报告的取舍，尚未成为实施授权。
- 本次不启动产品、不调用真实模型、不进行数据库迁移、浏览器验收或认证业务 E2E；不据此评价两边的稳定性、性能、安全认证或生产成熟度。只新增研究文档及其索引/日志，不修改业务代码。

## 2. 产品关系：相邻竞品，局部可协作，不是天然的上下层

Paperclip 把长期工作组织为 Company、Goal、Project、Issue、Agent，再通过多次 Run 推进。其核心承诺是让人能管理一组持续工作的 Agent：谁负责、为什么做、何时继续、哪里需要人、交付什么、花了多少。Fusion 从企业私有化研发交付出发，现有 Fusion Bot、Tasks、Fusion Agents 三类工作入口，已有对话协作、版本化 Workflow、独立 Automation、个人开发环境和治理底座。两者在工作管理和基础设施上均有重叠，不能概括为“Paperclip 是产品，Fusion 只是运行库”。

Paperclip 的长期目标/责任管理更集中；Fusion 的工程执行规格、资产锁定、Workspace 权限、个人环境与私有学习边界更明确地围绕既定客户需求组织。这里是设计重心比较，不是“哪一边技术更强”的实测排名。

依据：[Paperclip 产品定位](https://github.com/paperclipai/paperclip/blob/53aad90b9e83dc147707797bf224bec12600b171/README.md#L34)、[Issue schema](https://github.com/paperclipai/paperclip/blob/53aad90b9e83dc147707797bf224bec12600b171/packages/db/src/schema/issues.ts#L25)、[Fusion 当前工作面](../../business/product-strategy-and-domain-model.md#当前工作面与观测术语校准2026-09-29)、[Fusion 架构](../architecture-overview.md)。

### 用户目的与使用方式

| 使用者/场景 | Paperclip 的组织方式 | Fusion 的组织方式 | 对我们的含义 |
| --- | --- | --- | --- |
| 负责人管理长期工作 | Goal/Project、Issue 负责人、阻塞、Attention、预算 | Tasks/Automation/对话分别持有执行事实，Workspace 承载授权 | 优先补可行动的跨工作面投影；目标树是否成为产品对象需单独决定 |
| 研发人员完成代码交付 | 给 Agent 分派 Issue，经 Run、工作目录、产物和审核持续推进 | 需求/仓库/Flow 冻结为研发 Task，Workflow/WorkNode 执行并交付代码与 PR/MR | 保留工程交付合同，借鉴责任与结果呈现 |
| 业务人员做重复任务 | Routine 生成或推进工作，Heartbeat 执行 | Fusion Agents Definition/Revision/Run，事件与 Routine 接入 | 两边都有自动化；差距应沿创建、触发、失败处理、交付完整体验比较 |
| 能力维护者改进 Agent | Skill Studio、保存输入、试跑；可选 Reflection Coach | Marketplace 草稿/Release、Knowledge、私有 Agent learning、CLI 管理 | 补齐能力试验与学习管理的可见入口有直接价值 |
| 企业平台团队 | 本地可信与认证部署模式、Adapter/插件/运行目标 | 单 Organization 私有部署、Workspace、模型/Git/凭据、Sandbox/Runner | 不能照搬对方默认信任、外发数据和部署策略 |

以上用户画像是从当前模型与入口得出的产品判断，不是客户调研结论。

## 3. 相同术语背后的不同对象

| Paperclip 对象 | Fusion 中可对照的对象 | 不应直接等同的原因 |
| --- | --- | --- |
| Company | Organization | Paperclip 有多 Company 上下文；Fusion 已确认一套部署一个 Organization，Workspace 是内部授权范围 |
| Agent | Hub Agent 资产、对话协作成员、Bot 执行绑定 | Paperclip Agent 是公司内持续受派的身份；Fusion 资产定义、固定发布版本与执行成员有不同生命周期；Fusion Agents 导航实际管理 Automation |
| Goal / Project | 长期工程目标、个人 Project、知识项目等相关概念 | Fusion 当前存在不同项目语义，不能仅按名称合并；本次未找到与 Paperclip Goal 树完全对等的已接线产品闭环 |
| Issue / Task | 研发 Task 或长期工作请求的关联投影 | Paperclip Issue 跨多次 Run；Fusion 研发 Task 是冻结规格后的执行；Automation Run 又独立于它 |
| Heartbeat Run | Agent Turn、Workflow 执行/Attempt、Automation Run | 都是执行事实，但身份、恢复、上下文、触发和产物归属不同 |
| Issue dependency / child issue | Workflow DAG 边、Automation DAG 边 | 前者主要是工作责任和阻塞，后者控制节点执行与输入输出；图形相似不代表同一个调度模型 |
| Work Product | Artifact、Diff、PR/MR、文档、检查记录 | 可借鉴统一发现与交付投影，保留原始产物及授权权威 |
| Attention | 待问题答复、权限请求、Task 审批等来源投影 | 它回答谁现在应做什么，不是新执行状态机或“所有通知” |

源码依据：[Goal](https://github.com/paperclipai/paperclip/blob/53aad90b9e83dc147707797bf224bec12600b171/packages/db/src/schema/goals.ts#L12)、[Project](https://github.com/paperclipai/paperclip/blob/53aad90b9e83dc147707797bf224bec12600b171/packages/db/src/schema/projects.ts#L7)、[Heartbeat Run](https://github.com/paperclipai/paperclip/blob/53aad90b9e83dc147707797bf224bec12600b171/packages/db/src/schema/heartbeat_runs.ts#L20)、[Fusion 领域模型](../../business/product-strategy-and-domain-model.md)、[Automation 合同](../../../contracts/automation/v1/model.go)。

```mermaid
flowchart TB
  subgraph P[Paperclip 的典型工作关系]
    G[Goal / Project] --> I[长期 Issue：责任、依赖、审核]
    I --> R1[Heartbeat Run 1]
    I --> R2[Heartbeat Run 2]
    R1 --> W[产物与决策证据]
    R2 --> W
  end
  subgraph F[Fusion 的既有工作关系]
    C[Bot Conversation] --> T[Agent Turn 与协作]
    C -.持久提案关联.-> K[研发 Task / Workflow]
    D[Automation Definition / Revision] --> A[Automation Run]
    K --> N[WorkNode / Attempt]
  end
  I -.可选集成：显式关联，不合并身份.-> K
  I -.可选集成：显式关联，不合并身份.-> A
```

图中的跨产品连接仅为候选集成方式；不代表已有集成。

## 4. 功能与闭环逐项比较

### 4.1 任务入口、责任和计划

Paperclip 默认任务详情同样是聊天式界面，Classic Task Interface 才是可选旧界面。真正的区别是 Issue 持续持有负责人、状态、优先级、父任务、依赖和执行引用；一次 Run 完成不会抹去工作对象。它允许人或 Agent 受派，但服务端拒绝二者同时成为 assignee。checkout 会检查未解决依赖并条件更新运行占用。计划分解要求指定计划版本与已接受确认，再按指纹建立子 Issue；并非所有任务都强制先计划。[聊天默认值](https://github.com/paperclipai/paperclip/blob/53aad90b9e83dc147707797bf224bec12600b171/ui/src/pages/IssueDetail.tsx#L940)、[受派约束](https://github.com/paperclipai/paperclip/blob/53aad90b9e83dc147707797bf224bec12600b171/server/src/services/issues.ts#L9756)、[checkout](https://github.com/paperclipai/paperclip/blob/53aad90b9e83dc147707797bf224bec12600b171/server/src/services/issues.ts#L11382)、[计划分解](https://github.com/paperclipai/paperclip/blob/53aad90b9e83dc147707797bf224bec12600b171/server/src/services/issues.ts#L9370)。

Fusion 当前导航直接提供 Bot、Tasks、Fusion Agents、Sandbox、Knowledge、观测和 Marketplace；这些入口背后确有不同合同。Task 创建页已区分模型不可用、凭据缺失、运行时不兼容、仓库读取失败等原因。建议保持业务对象分立，用相关工作、来源和后续动作降低用户理解成本，而不强行把所有工作改成同一种聊天任务。[导航](../../../components/console/web/src/components/product-shell.tsx#L47)、[创建前置检查](../../../components/console/web/src/pages/create-task-page.tsx#L264)。

### 4.2 人与 Agent 协作

Paperclip 的 reportsTo 与 permissions 是独立字段，任务指派还要经过 tasks:assign 授权。组织图可以表达责任和升级路径，不能当作权限继承的证据。[Agent schema](https://github.com/paperclipai/paperclip/blob/53aad90b9e83dc147707797bf224bec12600b171/packages/db/src/schema/agents.ts#L20)、[指派授权](https://github.com/paperclipai/paperclip/blob/53aad90b9e83dc147707797bf224bec12600b171/server/src/routes/issues.ts#L4945)。

Fusion 以固定版本的角色资产、显式加入成员、成员委派及回执组织协作；已有用户/Workspace/Conversation 边界和主 Agent 续跑。应学习“每项工作能找到当前责任与下一步”，保留轻量的直接协作入口，不为获得组织图而引入固定 CEO/经理层级，也不把 Agent 放进真实用户成员目录。[角色协作合同](../adr/agent-hub-a2a-role-agent-collaboration.md)、[回执存储](../../../components/agent-runner/internal/agentconversation/collaboration_inbox.go#L27)。

### 4.3 主动运行、Routine 与恢复

Paperclip 的定时 heartbeat 默认开启；wake、执行前和重试晋升分别检查是否可运行。Routine 有到期扫描、条件领取、暂停项目跳过与有界补跑。启动过程接线了恢复/接管、孤儿清理、重试晋升与队列恢复。输出静默 watchdog 分级为可疑/严重，可 snooze/继续/解除；不是“无输出就自动杀死”。[调度配置](https://github.com/paperclipai/paperclip/blob/53aad90b9e83dc147707797bf224bec12600b171/server/src/config.ts#L365)、[Routine](https://github.com/paperclipai/paperclip/blob/53aad90b9e83dc147707797bf224bec12600b171/server/src/services/routines.ts#L3175)、[恢复接线](https://github.com/paperclipai/paperclip/blob/53aad90b9e83dc147707797bf224bec12600b171/server/src/index.ts#L1433)、[静默策略](https://github.com/paperclipai/paperclip/blob/53aad90b9e83dc147707797bf224bec12600b171/server/src/modules/active-run-watchdog/domain/policy.ts#L19)。

2026-09-29 调查时，Fusion 已有 CronJob → 持久 Event → Subscription → Run 的 Routine；成员回执也能触发后续 Turn。Automation Definition 自身只接收 manual/event，不能据此推断平台没有定时功能。回执续跑只扫描已有运行环境，不启动开发机；Runner 中断会把未明结果标为 unknown，恢复保留命令键、代次与写者约束。应借鉴唤醒原因/结果/暂停原因的呈现和处置，避免用通用自动重试破坏既有未知副作用边界。[Routine](https://github.com/SkyMythos-ai/fusion-harness/blob/e3435527c8db3149e4c0303e084a25f1af4638ef/components/control-plane/internal/agents/routine/domain.go#L1)、[EventQueue](../../../components/control-plane/internal/agents/events.go#L296)、[Automation 冻结](../../../contracts/automation/v1/compile.go#L185)、[协作续跑](../../../components/control-plane/internal/bootstrap/application/collaboration_continuations.go#L22)、[恢复判断](../../../components/agent-runner/internal/execution/state/journal.go#L270)。

### 4.4 待处理、审批和验收

Paperclip Attention 聚合 approval、interaction、blocked、review、failed run 等来源，包含 whyNow、decisionVerbs、进入/退出规则和去重身份；前端 WhatNeedsMe 消费它。阻塞工作依据原因及负责人决定是否需要人介入，不是所有 blocked 都弹给用户。[Attention 类型](https://github.com/paperclipai/paperclip/blob/53aad90b9e83dc147707797bf224bec12600b171/server/src/services/attention.ts#L69)、[阻塞投影](https://github.com/paperclipai/paperclip/blob/53aad90b9e83dc147707797bf224bec12600b171/server/src/services/attention.ts#L1453)、[前端](https://github.com/paperclipai/paperclip/blob/53aad90b9e83dc147707797bf224bec12600b171/ui/src/pages/WhatNeedsMe.tsx#L161)。

Paperclip 也不强制所有完成都经过外部 QA：原生执行 completion policy 仅对 human_only/not_creator 要求外审，其余可走低风险 agent claim policy；状态仲裁既接受完整证据，也存在满足策略的 claim 路径。只有具体 attention request 才自动产生相应 review 交互。该结论限定于已查原生执行路径，不能概括其它模式全部相同。[completion policy](https://github.com/paperclipai/paperclip/blob/53aad90b9e83dc147707797bf224bec12600b171/server/src/services/native-runtime/completion-contracts.ts#L67)、[status arbiter](https://github.com/paperclipai/paperclip/blob/53aad90b9e83dc147707797bf224bec12600b171/server/src/services/native-runtime/status-arbiter.ts#L272)。

Fusion 已有持久问题、工具权限、Task 审批和取消/恢复命令；普通通知仍保存标题/详情/链接/已读，最近100条不能成为待处理全集。Task 的终态通知目前在保存后尽力调用，错误被忽略，不能宣称可靠送达。现有 Web/IM 交互设计已识别这些问题，并确定复用 GlobalAssistant，不新增一级工作中心。优先落实该设计，学习的是 Paperclip 的行动合同，不是复制菜单。[通知查询](../../../components/control-plane/internal/userstate/postgres.go#L74)、[终态通知](../../../components/control-plane/internal/bot/task/orchestration/manager.go#L2832)、[Task 审批](../../../components/agent-runner/internal/execution/dag/approval.go#L44)、[现有产品草案](../adr/notification-im-attention-and-delivery.md)、[技术详设](../adr/assistant-im-interaction-technical-design.md)。

### 4.5 交付与证据

Paperclip 的 IssueWorkProduct 保存类型、来源、URL、状态、reviewState、主产物标识与 createdByRunId；前端将 work product、文档、附件放在产物视图并关联运行。可借鉴的是“结果可发现并可追溯到产生它的执行”，不能把产物存在推断为已验证。[Work Product](https://github.com/paperclipai/paperclip/blob/53aad90b9e83dc147707797bf224bec12600b171/packages/db/src/schema/issue_work_products.ts#L18)、[产物视图](https://github.com/paperclipai/paperclip/blob/53aad90b9e83dc147707797bf224bec12600b171/ui/src/components/issue-properties/IssuePropertiesArtifactsTab.tsx#L350)。

Fusion 已有 Diff、文件、PR/MR、WorkNode 结果及审批绑定的产物 SHA；交付 WorkNode 会记录真实发布结果。可改进之处是把目标、产物版本、检查结论、未验证项与后续动作形成统一摘要，并支持从 Bot、Tasks、Automation 回到来源。执行成功、检查通过、人工批准和外部发布保持独立事实，不增加普遍人工验收门禁。[发布结果](../../../components/agent-runner/internal/execution/supervisor/manager.go#L1339)、[审批产物](../../../components/agent-runner/internal/execution/dag/approval.go#L19)、[交付设计](../adr/notification-im-attention-and-delivery.md)。

### 4.6 成本、预算与运营

Paperclip 支持 company/agent/project 预算范围。费用事件入账后评估阈值，创建 incident、暂停并请求取消；唤醒与真正执行前都查预算阻断。值得借鉴的是“归因 → 告警/暂停 → 明确原因 → 处理 → 恢复”的运营闭环。由于其依据已入账费用再触发暂停，不能宣称并发和在途 provider 调用永不超过金额上限；本次未证实 provider 侧额度预留。[费用入账](https://github.com/paperclipai/paperclip/blob/53aad90b9e83dc147707797bf224bec12600b171/server/src/services/costs.ts#L68)、[预算阈值](https://github.com/paperclipai/paperclip/blob/53aad90b9e83dc147707797bf224bec12600b171/server/src/services/budgets.ts#L649)、[停止活动工作](https://github.com/paperclipai/paperclip/blob/53aad90b9e83dc147707797bf224bec12600b171/server/src/services/heartbeat.ts#L29374)。

调查基线中的 Fusion 有两类相关检查：Bot 每日 Turn/Token/并发配额，Token 用量缺失时为软限制；研发 Task 的 Workspace+Model 月度 Token/金额准入，模型被禁用或累计达到额度会拒绝创建。观测已经区分已知/未知成本并聚合估算费用。月度准入不是在途计费预留；当时 Task 用量仍归初始模型，代码会限制带月度额度的模型切换。建议补统一归因和处置，不重做已有统计，也不把估算写成账单金额。[Bot 配额](https://github.com/SkyMythos-ai/fusion-harness/blob/e3435527c8db3149e4c0303e084a25f1af4638ef/components/control-plane/internal/bot/governance/policy.go#L131)、[月度准入](../../../components/control-plane/internal/bot/task/policy/model.go#L37)、[创建接线](../../../components/control-plane/internal/bot/task/orchestration/creation.go#L525)、[成本汇总](../../../components/control-plane/internal/observability/run/query.go#L261)、[切换边界](../../../components/control-plane/internal/bot/task/orchestration/session_model.go#L42)。

### 4.7 运行环境、权限、集成与数据边界

Paperclip 有多 Agent Adapter、local/SSH/sandbox 运行目标、插件 Provider 和运行时 connector 授权复核。不能把 Adapter 目录丰富等同于所有运行都隔离：未指定 target 默认 local。默认部署配置为 local_trusted，在该模式注入隐式 board 管理身份；认证部署及 Secret strict mode 是另外的条件。[Adapter registry](https://github.com/paperclipai/paperclip/blob/53aad90b9e83dc147707797bf224bec12600b171/server/src/adapters/registry.ts#L12)、[执行目标](https://github.com/paperclipai/paperclip/blob/53aad90b9e83dc147707797bf224bec12600b171/packages/adapter-utils/src/execution-target.ts#L1458)、[默认配置](https://github.com/paperclipai/paperclip/blob/53aad90b9e83dc147707797bf224bec12600b171/server/src/config.ts#L175)、[授权复核](https://github.com/paperclipai/paperclip/blob/53aad90b9e83dc147707797bf224bec12600b171/server/src/services/connector-runtime.ts#L104)。

Fusion 的单 Organization、Workspace 数据授权、User 私有凭据与个人环境、发布资产和执行快照是既定产品约束。Personal Development Environment 的 user_id 和 PVC 标识有数据库唯一约束；Automation 运行重新核对 Revision、当前能力权限与摘要。应继续强化这些明确合同，不为了对齐对方模型引入多公司切换、Agent 人类账户混用或自动共享个人学习。具体 Provider 的隔离效果仍须部署验证，不能从本报告推导安全等级。[个人环境 schema](../../../components/control-plane/internal/sandbox/development/migrations/002_personal_development_environments.sql#L1)、[Automation 调用](../../../components/control-plane/internal/agents/service.go#L149)、[资产 scope/release](../../../components/control-plane/internal/asset/library/domain.go#L43)。

Paperclip 的第一方 telemetry 默认启用，支持关闭/DNT/CI 豁免，默认 endpoint 指向 Paperclip；OTLP tracing 需配置 endpoint，run log 则存本地数据库。这三者不应混称“自托管所以数据不外发”。这是部署默认值差异，不是漏洞结论。若借用组件，需按 Fusion 的私有部署数据策略逐项复核，不复制对方默认值。[telemetry 配置](https://github.com/paperclipai/paperclip/blob/53aad90b9e83dc147707797bf224bec12600b171/packages/shared/src/telemetry/config.ts#L66)、[默认 endpoint](https://github.com/paperclipai/paperclip/blob/53aad90b9e83dc147707797bf224bec12600b171/packages/shared/src/telemetry/client.ts#L14)、[OTLP 启用](https://github.com/paperclipai/paperclip/blob/53aad90b9e83dc147707797bf224bec12600b171/server/src/instrumentation.ts#L1)。

## 5. Skill、学习、Evals 与 Knowledge 的专项核对

“训练”至少要拆成能力编辑、保存输入试跑、回归评测、决策样本、经验提炼及模型参数训练。源码仅证明它实际承载的部分，不能从功能总称推出完整闭环。以下表格保留入口级证据。

| 领域 | Paperclip 源码事实 | Fusion 源码事实 | 产品判断 |
| --- | --- | --- | --- |
| Skill 制作入口 | `App` 挂载 `skills/studio`、`new`、`:skillId`，`SkillStudio` 读取当前公司和 Skill；列表还直接链接 Studio。见 [`App` 路由](https://github.com/paperclipai/paperclip/blob/53aad90b9e83dc147707797bf224bec12600b171/ui/src/App.tsx#L258)、[`SkillStudio`](https://github.com/paperclipai/paperclip/blob/53aad90b9e83dc147707797bf224bec12600b171/ui/src/pages/SkillStudio.tsx#L272)。 | `App` 有 Marketplace Skill 详情路由，`MarketplacePage` 挂载 `SkillCreateDialog`，创建后跳入 Skill 详情编辑；核对该路由表未见单独 Skill Studio/训练台。见 [`App`](../../../components/console/web/src/app.tsx#L98)、[`MarketplacePage`](../../../components/console/web/src/pages/marketplace-page.tsx#L215)。 | Paperclip 提供独立 Studio；Fusion 已有 Skill 草稿/发布管理入口，但不能称为同等训练台。 |
| Skill 测试运行 | `SkillStudio` 的 `createTestRun` mutation 调用公司 Skill API；服务端校验 Skill 测试和编排权限、创建 `skill_test` harness issue、持久化版本与输入快照后唤醒受派 Agent。见 [`SkillStudio`](https://github.com/paperclipai/paperclip/blob/53aad90b9e83dc147707797bf224bec12600b171/ui/src/pages/SkillStudio.tsx#L2475)、[`company-skills` route](https://github.com/paperclipai/paperclip/blob/53aad90b9e83dc147707797bf224bec12600b171/server/src/routes/company-skills.ts#L583)、[`createTestRun`](https://github.com/paperclipai/paperclip/blob/53aad90b9e83dc147707797bf224bec12600b171/server/src/services/company-skills.ts#L6561)。 | Console 当前 Skill Marketplace 路由与创建弹窗证据如上；未在核对的 `app.tsx` 路由表看到 Skill 专属 test-run 页面。 | Paperclip 的“Run”是受权限约束的实际 Agent 测试任务，不是编辑器内模拟。Fusion 的缺口是可见的 Skill 专属运行/结果工作台；是否已有其它后端测试 API 尚待专题核对。 |
| Decision Training | `decisionTrainingRoutes` 在服务端 `app.ts` 挂载，提供公司级创建、预览、列表、导出及单例修改/删除；写入要求 human board user。见 [`app`](https://github.com/paperclipai/paperclip/blob/53aad90b9e83dc147707797bf224bec12600b171/server/src/app.ts#L792)、[`decision-training` routes](https://github.com/paperclipai/paperclip/blob/53aad90b9e83dc147707797bf224bec12600b171/server/src/routes/decision-training.ts#L52)。本次扫描 `ui/src` 没找到 `DecisionTraining`/`decision-training` 使用。 | Fusion 的 Agent 学习不同于人工决策样本库；见下两行。 | Paperclip 前端入口删除或缺席不等于后端退役；当前只能确认 API 挂载，不能称为可见的训练 UI，更不能推断样本已进入在线训练。 |
| 开发 Evals | `doc/evals.md` 区分 Runner Evals（真实 Runner/provider 对 seeded mock control plane）与 Product E2E Evals（真实浏览器、服务端、DB、Runner/provider）；结果快照归 `paperclip-evals`，应用测试与 fixtures/graders 留本仓。见 [`evals` 指南](https://github.com/paperclipai/paperclip/blob/53aad90b9e83dc147707797bf224bec12600b171/doc/evals.md#L1)、[结果归属](https://github.com/paperclipai/paperclip/blob/53aad90b9e83dc147707797bf224bec12600b171/doc/evals.md#L155)。 | Fusion 此处尚无对等 Evals 调查结论。 | Paperclip 开发/发布评测框架不等于客户可操作的 Skill 评测产品入口；不要把外部 eval hub 和 Studio test run 合并计数。 |
| Reflection Coach 启用条件 | `AUTO_PROVISION_ON_COMPANY_CREATE_KEYS` 为空；Coach 默认 Agent 与 routine 均 `paused`，定时 trigger `enabled:false`。运行时只产提案，修改须展示 diff、接受确认，并在后续独立 run 应用。见 [`built-in-agents`](https://github.com/paperclipai/paperclip/blob/53aad90b9e83dc147707797bf224bec12600b171/server/src/services/built-in-agents.ts#L327)、[自动供应开关](https://github.com/paperclipai/paperclip/blob/53aad90b9e83dc147707797bf224bec12600b171/server/src/services/built-in-agents.ts#L474)、[routine](https://github.com/paperclipai/paperclip/blob/53aad90b9e83dc147707797bf224bec12600b171/server/src/built-ins/agents/reflection-coach/routines/recent-agent-reflection.md#L41)、[审批门槛](https://github.com/paperclipai/paperclip/blob/53aad90b9e83dc147707797bf224bec12600b171/packages/skills-catalog/catalog/bundled/paperclip-operations/reflection-coach/SKILL.md#L174)。 | Fusion 的自动学习触发在 Member 执行结束后，见下行。 | Paperclip 不能被描述成默认开启的自动持续学习；它是可选择启用的反思提案流程。 |
| Fusion 私有 Agent 学习链 | Reflection Coach 是暂停的提案流程，见上行；本节未发现与 Fusion 相同的默认执行后私有学习链证据。 | 开发环境启动时 `agentlearning.Open` 并 `ConfigureLearning`；Member 执行结束调用 `learn`，捕获原生工具 Check，脱敏后持久化 evidence、调用 distiller、完成草稿；学习失败不会改变业务结果。见 [`development/main.go`](../../../components/agent-runner/internal/bootstrap/development/main.go#L160)、[`member_execution.run`](../../../components/agent-runner/internal/execution/managed/member_execution.go#L203)、`member_learning.learn`（历史实现已由 Mem0 替换）。`Store.Complete` 仅在 completed、general、applicability、Check 和内容安全条件成立时把 Skill 放到通用范围并激活，否则保持 Workspace/Project 候选；`SnapshotForProject` 读取同 Agent 通用 Skill 和当前 Project 经验。见 `Store.Complete`（历史实现已由 Mem0 替换）、`SnapshotForProject`（历史实现已由 Mem0 替换）。 | Fusion 已实现私有执行证据→经验/Skill 草稿→验证后启用的代码链；同一用户、同一 Agent 的通用 Skill 可跨 Workspace，项目经验隔离。源码不证明真实模型提炼质量或生产环境启用情况。 |
| 学习管理与呈现 | Paperclip Coach 管理的是提案与接受后的人工变更；上行证据。 | Fusion `agent-learning` Cobra 子命令提供 `list/status/disable/rollback/retry`；Console 在 Workspace Chat/Task 详情显示“本次沉淀”与失败重试，但当前路由表无私有 Agent 学习版本管理页。见 `learning.NewCommand`（历史实现已由 Mem0 替换）、[`workspace-chat-page`](../../../components/console/web/src/pages/workspace-chat-page.tsx#L2749)、[`task-detail-page`](../../../components/console/web/src/pages/task-detail-page.tsx#L567)、[`App` 路由](../../../components/console/web/src/app.tsx#L75)。 | Fusion 的私有学习管理目前偏 CLI/运行详情；不宜与 Marketplace 已发布 Skill 的管理和发布混为一谈。 |
| Knowledge 入口 | 本专项未完成 Paperclip Knowledge 全面审计；此处不作缺席断言。 | Fusion `App` 明确挂载 Knowledge 首页、质量、知识库/文档、项目页与决策页；Marketplace 的 Skill 详情另走资产路由。见 [`App` 路由](../../../components/console/web/src/app.tsx#L87)、[Skill 详情](../../../components/console/web/src/app.tsx#L104)。 | Fusion 的 Knowledge 是独立产品导航，不能以私有 Agent learning 或 Skill 资产目录替代。两产品的检索、治理和内容质量差异需另做运行与 API 对照。 |


## 6. Fusion 借鉴清单与建议顺序

P0 表示与当前已确定方向重合、应优先完成的闭环；P1/P2 是后续候选，不自动加入现有实现任务。验收栏是建议的交付标准，不是本次已通过检查。

| 顺序 | 借鉴主题 | Fusion 建议落点 | 最小交付与验收 | 范围控制 |
| --- | --- | --- | --- | --- |
| P0 | 可行动的待处理事项 | 现有 GlobalAssistant、通知、Web/IM 公共交互 | 显示来源、原因、责任人、有效动作；Web 处理后 IM 不能重复执行；已读不等于已处理；过期权限/版本明确失效 | 接续现有 interaction 设计，不另建任务中心/审批状态机 |
| P0 | 以证据组织交付 | Task/Automation 结果及 Bot 来源关联 | 同一产物版本可看到目标、Diff/文件/PR、已通过/失败/未验证检查；命令成功不伪装验收；通知失败可补发且不改业务终态 | 先接真实产物和状态，不要求所有成果人工批准 |
| P1 | Skill 编辑—试跑—回归 | 现有 Skill 详情中的调试面板，复用现有执行能力 | 固定 Skill 版本、Agent/runtime/model、输入和输出；保存至少一个测试样例；新版与旧版可在同样条件重跑对照；失败保留证据 | 不把测试任务塞进用户正常任务列表；首期不做模型微调平台 |
| P1 | 私有学习可见与可控 | 既有角色 Agent/本次沉淀详情及版本管理 | 看到证据、草稿/候选/启用、作用范围、版本、停用/回退、失败重试；能证明下一次执行实际加载；跨用户/项目无串用 | 复用 agentlearning Store/CLI 合同；不自动发布到团队或Marketplace |
| P1 | 主动执行的解释与处置 | Routine、Event receipt、协作回执、Run 详情 | 能回答为什么启动、为何跳过、下次何时、最后有效进展、如何暂停/继续；重复事件不重复副作用；取消不被旧回执唤醒 | 不替换调度器；未知副作用仍不能自动重放；watchdog 先诊断再讨论自动修复 |
| P2 | 成本与预算运营 | 现有模型额度、观测、Agent/Task/Run 详情 | 可按业务对象归集成本，标出未知/估算/实际；拒绝或暂停有原因、负责人和恢复动作；在途费用边界明确 | 先统一费用归因与口径，再决定多范围预算与预留，不新建孤立账本 |
| P2 | 长期工作责任和目标关联 | 当前项目/任务的关联与责任展示 | 跨多次执行仍能找到原请求、当前负责人、依赖、结果与下一步；真实场景证明需求再引入目标层级 | Paperclip Issue 不能直接替换 Task/Run；暂不引入强制CEO组织图或OKR系统 |
| P2 | 能力组合与首次成功路径 | Marketplace/Agent Hub/环境预检与引导 | 用户用已授权组合完成第一个真实任务，缺模型/凭据/环境时给准确修复入口，保留草稿 | 不以预配置绕过个人凭据或授权，也不为演示生成假成功 |

建议衡量产品进展时使用：从收到请求到首个有效执行的耗时、停滞到下一责任人采取动作的耗时、交付证据可定位比例、学习候选经验证进入下一次执行的比例、未知成本比例。当前没有测量基线，不设置虚构改善百分比。

## 7. 三个场景说明取舍

### 场景 A：完成一个代码需求并持续修改

Paperclip 用同一 Issue 持有责任，后续评论和审核可引发新的 Run，产物归属于该 Issue。Fusion 应让用户清楚看到 Bot 来源、Task、WorkNode、产物与后续修复/恢复的关系；冻结规格仍保留。最值得学的是请求与多次执行的可追溯关联，不能为了一个“继续”按钮覆盖原结果或创建第二个执行权威。

### 场景 B：每天汇总工作并在 IM 交付

两边都有定时触发与后端运行。验收焦点应是：授权谁在执行、触发哪个版本、为什么跳过、输出到哪里、失败谁处理、停用后是否仍会启动。Fusion 已有 Routine/事件/outbox 的相关实现，优先补可见状态和公共交互；无需先引入一个新的 Heartbeat 领域去取代全部既有触发。

### 场景 C：改进一个反复出错的审查 Agent

Paperclip 的 Studio 适合保存失败输入、修改 Skill、固定版本试跑；Coach 是可选择启用的证据反思/变更建议机制。Fusion 已有执行证据提炼与私有 Skill 生效的代码链，更需要可见样例回归和版本管理。两条能力可以互补：自动学习产物有来源与作用范围，人工修改后有可复现试跑；但本次没有质量对比结果，不能断言哪条学习路线更有效。

## 8. 不建议直接照搬，以及可选集成边界

- 不复制 CEO/员工组织隐喻为 Fusion 的硬领域结构。责任展示与授权、角色资产与人类账户分开；组织关系不能替代 Workspace 数据权。
- 不把 Issue 树当 Workflow/Automation DAG 的替代。前者解决持续工作的责任和协调，后者解决一次运行的依赖与输入输出。
- 不因功能名为 Training 就新建“模型训练平台”。先做 Skill 实验和私有学习管理，开发 Evals、决策样本和参数训练分别论证。
- 不默认添加所有任务的人工 QA、Review 或批准门禁。两个产品都需要按策略与具体工作决定，普通成功交付不制造永久待办。
- 不把静默检测当执行失败，不把重试当恢复保证，不把预算停止当 provider 原子费用上限。
- 不照搬 local_trusted、local target 或默认 telemetry 外发。Fusion 的部署和数据边界必须保持显式。
- 不以对方支持手机为由改变 Fusion 仅桌面的已确认约束；借鉴信息层次和交互合同，不复制所有设备形态。

如果客户确实采用 Paperclip 管理工作，可以让一个 Paperclip Issue 通过专用 Adapter/受治理 API 关联多个 Fusion Task/Automation Run，回传状态、产物、费用与明确错误。Paperclip 持有工作责任，Fusion 持有执行事实。最小集成须验证身份/Workspace 映射、固定版本、幂等启动、异步回执、取消后的真实终态、重复回调及产物权限；不共享两边数据库、不双写同一运行状态、不让外部 Issue ID 成为权限凭证。该方案只是候选，本次未实现或证明接入兼容。

## 9. 当前尚不能下的结论

- 不能仅凭官网或源码目录判定 Paperclip 所有训练/企业功能可开箱使用；需结合开关、默认状态、UI 路由和真实调用。
- 不能因为 Fusion 具备冻结/恢复/学习代码，就声称在真实模型或生产环境中比 Paperclip 更可靠、更便宜或学习更好。
- 本次未完成两边所有 Knowledge 检索、连接器、外部 Provider、插件及组织授权路径的全面对等审计；表中的未知项不记成缺失。
- Paperclip Decision Training 后端挂载并不等于样本进入在线训练；Reflection Coach 默认不自动供应且暂停，不能算默认持续学习。
- Skill Studio Run 是真实执行编排代码，但本次没有启动浏览器、Provider 或验证生成质量。Fusion 学习也需用 evidence、Check、版本和下一次加载记录做真实验收。

## 10. Review 与验证

- 已核对两个仓库版本和 dirty 状态，保留其它任务改动；Paperclip 仅生成本地 CodeGraph 索引并通过 `.git/info/exclude` 排除。
- 入口级重点链：Paperclip `SkillStudio → company-skills.createTestRun → harness Issue → heartbeat`；`costEvent → budget incident → pause/cancel → invocation block`；Fusion `creation → AuthorizeTaskModel`、`Routine → Event → Run`、`member receipt → ReconcileCollaboration`、`MemberExecution → learn → Store.Complete`。
- 已实施、实验/默认关闭、已有设计、建议及未验证运行结果分别标注；本报告不升级任何草案为已确认架构决定。
- 文档结构、来源链接和差异格式检查结果由本次交付记录说明；业务测试、production build、浏览器和认证 E2E 未执行，因为本次只修改研究文档。
