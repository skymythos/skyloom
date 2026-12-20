---
type: Architecture Decision
title: Agent 动态编排与 Flow 市场固化生命周期
description: 规定 Agent 生成 Flow、Release 固化、Preflight 与任务快照生命周期。
tags:
- architecture
- flow
- agent
- marketplace
- preflight
status: stable
links:
- console-workspace-experience
- product-strategy-and-domain-model
- sandbox-local-dag-runtime
- skill-marketplace-supply-chain
updated: 2026-09-13
evidence_count: 15
---

# Agent 动态编排与 Flow 市场固化生命周期

## 2026-09-13 智能编排优化实现

Planner 生成和修复阶段现已内嵌 `fusion-flow-planning@0.2.0`，按单节点候选、必要交接收益、当前交付范围及最终 revision 验收组织计划，详见 [粒度规范](intelligent-flow-planning-granularity.md)。不固定节点数量，不新增默认预算或人工审批。

生成 Schema 要求显式 promoteChanges；该意图沿原快照字段进入执行合同。新生成方案及首次创建的全部代码推进节点必须有明确依赖顺序，只读节点可并行。GitWorktree 捕获准确基线，通过快进检查和 CAS 推进 Task 本地分支；外部发布权限继续沿原合同处理。历史冻结图和 persisted v1 恢复不施加新拓扑准入规则，避免无法续跑既有任务。

上述内容已于 2026-09-14 随 dd6fbc4f 部署 OrbStack 并通过基础设施验收；未重写既有在线任务，未实现并行 Git 合流或执行中增量改图，真实模型任务 E2E 尚未验证。

## 状态

本文关于 Generated Flow Snapshot、Preflight、DAG 与 Task 冻结的合同继续有效。现行 Flow 保存、可见性和维护权限见[资源保存与可见性](/business/resource-lifecycle.md)。YAML 权威、默认 DAG 创作、内联 WorkNode、提取和 AgentBot 实时协作由 [Flow Template 与 WorkNode 融合设计协议](/technical/adr/fusion-flow-worknode-design.md) 替代；当前实现仍只交付旧的 Workspace Registry 切片。

2026-08-29 已确认目标合同，尚未完整实现、部署或通过认证业务 E2E：正式产品术语为 WorkNode，且 `Stage == WorkNode`，不建立转换层。模型必须通过八个仅查询工具发现可用 Flow、WorkNode、Skill、MCP；每个工具由 Control Plane 绑定当前 Principal 与 Workspace 后做实时授权过滤。生产 Planner、Preflight、Runner 和 Provisioner 不得固定资产名称、版本或默认资产集合，也不得以 Scope 遮蔽替模型选择同名资产。

`search` 返回授权候选摘要，`get` 返回选择 Release 的完整合同、兼容性、Scope、Tag、精确版本与 digest。`latest` 仅在查询/选择时解析一次，Proposal 随即记录精确引用；Preflight 使用同一用户和 Workspace 重新授权、校验并冻结 Proposal、TaskSpec 和 CapabilityLock。Task-scoped Flow/WorkNode 可以由模型生成但不会自动写入 Registry；Skill/MCP 只能引用已发布且获授权的资产。没有必需 Skill/MCP 为 `capability_gap`，Tool Loop 失败为可重试 `planning_failed`；两者都不创建 Sandbox，且不存在内置 Catalog、固定角色或默认 Flow 回退。用户显式选择有权 Flow 时可以跳过模型规划，仍必须经过 `flow.get`、Preflight 与冻结。

首个端到端切片已实现的旧实现使用 `internal/flowplanner`、只读 Stage Registry Adapter 和确定性 Catalog 策略；它是待替换的历史实现，不满足本页 2026-08-29 的 Tool Loop、权限过滤和无硬编码要求。`internal/flowregistry` 的 Draft、不可变 Release、Tag 和任务临时 Snapshot，以及 `internal/flowruntime` 的摘要重验与动态 DAG 编译，可作为目标实现的基础，但不证明目标已经完成。

### 待替换的历史实现

历史 Task 创建页把“智能编排”绑定到平台维护的确定性 Catalog Agent，并保留固定 Flow 兼容；该路径不是真实 LLM Tool Loop，不能再扩展或作为 fallback。`internal/flowcatalog` 的关键词排序和按角色拼装仅记录旧实现边界；新实现必须替换为本页定义的八个权限过滤 Planning Tools。Knowledge 的语义检索仍由 LightRAG 承担，Flow/WorkNode Registry 不复制为第二套 Knowledge 数据面。

历史实现曾把高风险/低置信度的 Flow 方案阻塞为人工审批；该行为已被本页的系统默认批准策略替代。Registry 保留摘要 CAS 审批能力，但 Flow 方案不得因风险或置信度进入 `waiting_for_approval`；运行中 `ExecutionPlanJournal`、固化参数化向导、公共 Marketplace 审核及 Generated Stage 的 MCP 装配仍属后续切片。Planner 的内部端口保持 search/get/validate 只读权限，不通过 MCP 暴露 Flow/Stage 创建或发布权限。Flow 与 Stage Registry 当前均以 PostgreSQL 为权威；大规模离线向量索引不属于本切片。

## 问题与目标

Flow 的版本、摘要和 DAG 合同保证可复现与可审计，但要求企业在创建第一个 Task 前理解 Stage、DAG、YAML 和发布流程，会把平台内部编排模型变成采用门槛。

目标同时满足两点：普通用户只描述任务即可开始；需要精确控制和复用的用户仍可定义、发布和选择 Flow。平台承担默认编排复杂度，但不得以动态生成绕过 Workspace 权限、不可变版本、审计和安全门禁。

## 三种 Task 入口

Task 支持三种 Flow 来源：

1. 默认“智能编排”：平台 Agent 根据任务意图生成 Task 专属临时 Flow；
2. “使用已有 Flow”：用户从当前 Workspace 可见的 Flow Marketplace 选择不可变 Release；
3. “创建 Flow”：进入独立 Flow 创作页面，不把长期资产编辑塞进 Task 创建表单。

2026-09-12 用户确认自动编排顺序为 `Analyze Task → Retrieve/Evaluate Published Flows → Reuse or Generate`：

1. 先分析任务目标、已提供的需求、约束、交付物及验收条件，形成适配判断依据；不从目录中已有的 Flow 反推任务应该做什么。
2. 再按任务需求检索当前用户可见的已发布 Flow，对可能适合的候选读取精确版本完整合同，比较输入、输出、WorkNode、依赖与能力；名字或关键词相似不等于任务适配，Draft 不参与候选。
3. 有满足任务的 Flow 时优先复用精确 Release；没有合适的才尝试生成新的 Task 专属 Flow，可以按需复用已发布 WorkNode、Skill、MCP。新 Flow 仍需通过确定性校验、授权与冻结，且不会自动变成 Workspace Draft 或公开 Release。

空候选或真实不匹配允许进入生成；目录读取或工具调用失败不代表“没有合适的 Flow”，不得掩盖故障后伪称完成匹配。最终方案说明应简要记录任务需求、适配结论及复用/生成依据。涉及结构调整的派生结果作为新的 Task Snapshot 表达，不改写已有不可变 Release。

2026-09-12 已将该顺序落实到 RuntimeAgent 执行阶段：分析阶段只有结构化输出、没有资产会话或工具；分析成功后由平台按分析检索词调用发布 Flow 搜索。空候选直接进入生成；非空候选进入只开放 Flow search/get 的匹配阶段。所有已见候选必须逐一评估，声明适合及选择复用均要求成功读取同一精确版本的完整合同。工具失败、缺失评估、伪造引用或未完成读取均不能进入成功终态。

复用直接采用已读取 Release 的 WorkNode 与策略，绑定任务允许的执行模型，并对节点模板及 Skill/MCP 的精确版本进行授权读取；不让模型重新改写执行图。生成阶段只开放 WorkNode/Skill/MCP 六个查询工具，来源固定为 generated，不能反向切换为 Release。三个阶段共用一次模型选择。按用户确认，默认不限制模型和工具调用次数，RuntimeBudget 两个调用次数字段的 0 表示不限次数；不再注入 12/16 的固定默认额度。显式正数仍作为调用方限额，跨阶段累计且包括程序发起的检索和依赖读取；已耗尽的有限额度不能误解为零值无限。2026-09-13 用户确认规划不设置时间上限：Planner 不再注入 120 秒总期限，RuntimeBudget.Timeout 的 0 表示不设置时长上限，并贯通阶段调用、远程 RPC、Eino 与模型 HTTP 客户端。调用方显式正数预算或父 Context 的期限仍受尊重；Context 取消、服务关闭、单工具超时、授权及输出合同校验继续有效。非规划调用方已有的显式超时不受影响。Anthropic 不限时调用使用流式传输并聚合完整模型结果，避免非流式 SDK 按输出额度拒绝请求或自动补默认超时；该传输选择不改变规划阶段和输出合同。当前 Eino Claude v0.1.25 的流协程存在外层错误变量数据竞争；本仓使用保留许可的本地依赖修正版，仅修正变量作用域，详见 components/control-plane/third_party/eino-claude/FUSION-PATCH.md。OpenAI 省略 token 输出额度；Anthropic 协议必填参数采用已冻结的模型声明能力，不另设平台 token 额度。

2026-09-13 任务规划收敛修复：生成前通过同一授权会话、程序工具调用和预算边界读取 WorkNode/Skill/MCP 的无过滤目录摘要。每类最多读取既有单次查询上限 100 条，少于 100 才标记目录完整，达到上限保守标记不完整，不能把截断目录当作全量。已确认完整的目录在生成阶段移除 search 工具；完整空目录同时移除 get，完整非空目录保留 get 读取精确合同，不完整目录保留检索能力。该门禁固定本次目录视图，不以快照替代 get 时的实时授权。完整空目录明确允许生成 prompt-based WorkNode，Skill/MCP 非必需依赖时可为空；不按任务中的每个框架或交付物反复换词搜索。此查询上限是单页大小，不是规划总次数限额。

每个阶段同时通过原生结构化参数和系统上下文发送其 JSON Schema；引用资产中的 YAML/Flow 文档格式不覆盖 Proposal 合同。完整模型响应若无法解码为 Proposal，在同一冻结模型与显式预算内执行一次无工具定向纠正，携带原需求、分析、目录、已查询资产引用和失败候选，禁止补造资产。纠正失败仍失败关闭，不剥离围栏后默许错误，也不绕过原有授权与编译校验；网络错误、取消和运行时失败不触发该格式纠正。默认不限时、不限总调用次数保持不变。

任务分析与逐一候选评估通过服务端注入的 `PlanningRecord` 随 Snapshot 持久化并参与摘要，历史无该字段的 Snapshot JSON 与摘要保持兼容。阶段顺序、工具范围及引用证据由代码强制；自然语言需求是否被充分理解、候选语义是否确实适合，仍由模型判断，不能用本地模拟 Provider 的测试替代真实任务规划效果验收。本切片尚未部署或重试原任务。

## Generated Flow Snapshot

Agent 生成结果是 Task 内部的 `Generated Flow Snapshot`，不是 Workspace Flow Draft，也不自动进入 Flow 列表。Snapshot 至少冻结：

- `snapshot_id`、`task_id`、单调递增 `revision`、规范化内容和 SHA-256；
- 来源 Flow Release 或全新生成标识，以及检索与适配依据；
- 全部 Stage Invocation、Input/Output、Artifact、依赖与 Rework 目标；
- 精确 StageTemplate、模型、Skill、MCP、Connector、Runtime 和策略 Revision；
- 风险分类、置信度、审批状态和确定性编译结果。

临时 Stage 可以动态生成 Prompt、Input/Output、依赖和完成合同，但只能使用当前 Workspace 已批准的模型、Skill、MCP、Connector、Runtime 与权限。Agent 不能通过生成 Stage 申请任意容器、代码执行面、网络出口、Secret 或更高权限。

## 智能编排方案默认批准

默认“智能编排”的批准对象仅是生成或适配出的 **Flow 方案**。Planner 仍须把风险分类、置信度和 `ApprovalRequired` 作为不可变 Snapshot 评估数据持久化，用于解释、审计、后续策略分析和重现；它们不构成 Flow 方案的人工阻塞条件。

`ApprovalRequired=false` 的方案由 `SaveGenerated` 直接持久化为已批准；仅当 `ApprovalRequired=true` 时，Control Plane 才会在同一 SHA-256 的方案已持久化后调用 `ApproveGenerated`，记录 `ApprovedBy=system:flow-auto-approve`，再继续冻结与 Sandbox 创建。新的需要批准的智能方案以及对历史审批阻塞方案的重试都经过同一默认策略；重试只批准已持久化且摘要匹配的方案，不改写历史 Snapshot、其原始风险/置信度评估或审计摘要。已有的人工批准记录按幂等语义保留。

此规则不改变执行层边界：确定性编译、摘要校验、实时授权、能力可见性、策略校验和持久化错误处理仍须成功，失败时仍在 Sandbox 创建前失败关闭。WorkNode 若合同要求显式审批，仍必须等待该 WorkNode 的审批；Flow 方案的系统默认批准不能代替 WorkNode 审批，也不能扩大任何能力或权限。

## Preflight 与执行

`task.create` 先持久化 Task 并返回 `task_id`，再进入用户可见的 Preflight：

1. 解析身份、Workspace、需求、Repository、Branch 和可用能力；
2. 按用户选择冻结现有 Release，或执行检索、评估、适配与生成；
3. 使用共享确定性编译器规范化 Flow，校验 DAG、Schema、Artifact、能力、权限和风险；
4. 持久化风险、置信度和 `ApprovalRequired` 评估后，系统默认批准该 Flow 方案；生产写入、发布、删除、权限扩大、敏感 Connector 或低置信度仍由确定性策略、能力锁与相应 WorkNode 合同校验，不把方案本身转为人工审批；
5. 冻结初始执行 Flow Snapshot、TaskSpec 和精确能力锁；Snapshot 标记其来自现有 Release 还是 Agent 生成；
6. 只有 Preflight 成功后才创建 Sandbox。Runner 按相同编译器和摘要重验冻结计划，不重新解释自然语言或解析浮动引用。

用户不需要在 Task 提交前阅读 DAG。Task Preflight 和详情页必须持续展示“为何选择或生成该 Flow”、Stage 摘要、能力、副作用、风险与审批原因，供审计、排障和主动检查。

## 运行中重规划

已冻结 Revision 不允许原位修改。运行中发现计划不成立时，Agent 提议新的 `Generated Flow Revision`，重新执行编译、权限、风险评估与系统默认批准；TaskSpec 保留初始快照，后续 Revision 写入追加式 `ExecutionPlanJournal`，完整保留旧拓扑、变更原因、发起者和审批记录。任何 WorkNode 合同要求的显式审批仍在该 WorkNode 执行前完成。

已完成 Stage 只有在 Invocation、输入、上游 Artifact、StageTemplate 和 Capability 摘要兼容时才可复用；否则显式标记失效并重跑。重规划不能删除历史证据，也不能把尚未执行的新节点伪装成初始计划的一部分。

## 用户自定义 Flow

Flow 创作的具体编辑器模型已由 [Flow Template 与 WorkNode 融合设计协议](/technical/adr/fusion-flow-worknode-design.md) 替代；本段不再定义 YAML 与 DAG 的权威关系或 WorkNode 创作边界。

用户可从空白、Marketplace Release 或历史 Generated Flow Snapshot 开始。生命周期统一为 `Draft → Validate/Test → Immutable Release`：Draft 使用 Revision CAS 协作编辑；正式 Task 只冻结不可变 SemVer Release；修改生成新版本，`latest` 移动不改变历史或在途 Task。

## 固化到 Flow Marketplace

任意 Generated Flow Revision 都可保存为 Draft，失败 Revision 也可供后续修正，但不能直接发布。固化创建新的 Flow Draft 身份，并保留来源 Task、Snapshot Revision、原始摘要和执行结果。

固化向导必须把内容分为“保留、参数化、删除”：Repository、Branch、需求、路径和 Connector 等 Task 专属值尽可能提取为 Flow Input；Secret、临时 Token、用户身份和私有正文强制删除，不允许用户选择保留。参数化后的最终 Draft 获得新摘要，因此来源 Task 的成功只属于 provenance，不能代替最终内容验证。

发布 Release 前必须对最终摘要执行确定性编译、Schema、能力可见性、安全策略和代表性试运行。默认发布为 `Workspace Private`；进入 Public Flow Marketplace 需要额外的安全、质量、许可证和运营审核。Marketplace 共用一级入口，但 Flow、Skill、MCP 是独立资源类型、列表、详情和发布合同；Flow 不是 Capability Bundle。

## 安全与审计不变量

- Planner 只看完成编排所需的最小 Task Context，不获得长期 Secret 或绕过控制面的工具；
- 生成、候选评估、风险判断、审批、重规划、固化、发布、Yank 和 `latest` 移动均写审计事件；
- Task 与 Release 只保存引用、Revision 和摘要，不保存 Secret；
- Sandbox 不从外部 Marketplace 解析浮动内容，不执行未经 Local Registry 与 Workspace Policy 批准的能力；
- 动态生成失败时 Task 保留结构化 Preflight 结果，不创建 Sandbox，也不静默回退到更宽权限。

## 实施切片

1. 领域与协议：Flow Registry、Draft/Release、Generated Flow Snapshot、ExecutionPlanJournal、Planner 和 Preflight 状态；
2. 确定性核心：规范化、共享编译器、摘要、策略评估、能力锁和 Runner 重验；
3. Planner：Marketplace 检索、适配度、临时 Stage 生成、解释与风险升级；
4. Console：默认智能编排、已有 Flow 选择、Preflight 计划、审批、重规划历史和结构化 Flow 编辑器；
5. 固化与市场：脱敏参数化、来源链、验证证据、Workspace Private Release 与 Public 审核。

每一切片都必须用真实持久化、鉴权 RPC 和 Sandbox 数据链验证；Fixture 只能证明交互，不得冒充 Agent Planner、Registry 或发布闭环已交付。

## 当前代码证据

- `internal/flowplanner/service.go`：深模块 interface、System Skill、规范化、策略/DAG 校验、风险/置信度评估与 Snapshot 摘要重验；
- `internal/flowplanner/catalog.go` 与 `catalog_agent.go`：平台默认 Agent 的 Flow-first/Stage-fallback 只读端口和编排策略；
- `internal/flowcatalog/catalog.go`：Workspace/能力过滤、确定性关键词检索、匹配解释与精确 Release 摘要重验；
- `internal/workflow/registry/postgres_repository.go`：PostgreSQL 持久化的 Workspace Draft/Release/Tag 与 Generated Snapshot 审批、固化；
- `internal/flowruntime/compiler.go`：冻结摘要重验和动态 DAG 编译；
- `internal/remotetask/manager.go`、`internal/demo/manager.go`：Sandbox 前规划和冻结计划传递；
- `components/control-plane/internal/transport/rpc/flow_registry.go`：鉴权 Flow 生命周期兼容 RPC；其跨组件 Contract 待统一由 `controlplane/v1` Proto 定义；
- `web/src/pages/create-task-page.tsx`、`task-detail-page.tsx`、`flows-page.tsx`：默认智能编排、显式 Release、固化 Draft、服务端列表与发布入口。

## 相关页面

- [Fusion 桌面工作台体验](/technical/adr/console-workspace-experience.md)
- [Fusion 产品策略与领域模型](/business/product-strategy-and-domain-model.md)
- [Sandbox 内 DAG 与 Stage 运行时](/technical/adr/sandbox-local-dag-runtime.md)
- [Skill Marketplace 多来源供应链](/technical/adr/skill-marketplace-supply-chain.md)
