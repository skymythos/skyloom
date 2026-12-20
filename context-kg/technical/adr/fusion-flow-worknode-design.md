---
type: Architecture Decision
title: Flow Template 与 WorkNode 融合设计协议
description: 记录 Fusion 生成可靠性、资产发布与助手编辑边界，当前实施合同统一指向 Fusion Dynamic Workflow 最终方案。
tags: [architecture, flow, worknode, agentbot, yaml, console]
status: stable
updated: 2026-11-04
sources:
  - id: confirmed-design-review
    resource: /context-kg/technical/adr/agent-generated-flow-lifecycle.md
    title: 既有 Flow 生命周期与冻结边界
  - id: workspace-agent-boundary
    resource: /context-kg/technical/adr/workspace-agent-chat-orchestration-and-memory.md
    title: Platform Assistant 与 ActionProposal 边界
---

# Flow Template 与 WorkNode 融合设计协议

## 2026-09-27 最新方向：保留 Fusion，改进生成可靠性

当前统一实施合同见 [Fusion Dynamic Workflow 最终方案](/technical/adr/fusion-workflow-generation-reliability.md)。该方案包含独立 worktree 与最终代码集成 WorkNode；本页下方早期创作/运行方案仅作沿革，不覆盖最新合同。

用户随后明确不引入 Pi dynamic workflow，改为参考其生成机制和设计，提升当前 Fusion Workflow 的生成成功率。当前实施设计以 [Fusion Workflow 生成可靠性](fusion-workflow-generation-reliability.md) 为准，Pi 引擎及 Control Plane Pi SDK 集成均不采用。生成改造先沿用现有 Flow/WorkNode 合同，不把资产格式迁移作为前置条件；此前无画布编辑、自定义资产/Marketplace、多 CLI ACP、Task 控制和会话观察等需求仍保留。未来是否改为脚本资产是独立的产品/合同决策，不能仅因更换生成机制就自动迁移或宣称完成。

## 2026-09-12 发布版本读取与草稿隔离

Task 规划、精确 Flow Release 读取、显式 Flow 输入校验及执行准备仅通过 `PublishedReader.ListPublished/GetPublished` 读取发布版本和标签。PostgreSQL 在查询阶段排除无 Release 的定义，并不选择或解码 Draft；内存实现也不返回 Draft。编辑、导入、保存及管理目录继续使用严格草稿合同。

一个未发布或旧格式 Draft 不得阻断其他发布版本的检索。发布内容本身仍需通过严格解码，调用方继续核验 exact version/digest；不能为保证检索成功而跳过损坏的发布内容、降低输入校验或改写原发布摘要。既有旧草稿通过明确的转换操作保留内容、递增 Draft revision，并以并发条件写入；不在日常读取中隐式升级。

证据：`registry.PublishedReader`、`PostgresRepository.loadPublishedDefinition`、`planningasset.Service.searchFlows` 与 `Catalog.GetFlowRelease`；真实 PostgreSQL 回归 `TestPostgresPublishedFlowDiscoveryIgnoresLegacyDrafts` 覆盖同定义旧草稿与有效 Release 共存、仅旧草稿返回空目录、管理读取严格拒绝、内容与摘要不变、跨 Workspace 拒绝及损坏发布内容拒绝。源码和集成测试证明此边界；实际部署与业务任务恢复另行验收。

## 2026-09-09 命名合同统一

用户确认 Agent Workflow 中节点集合及 Flow 模板 YAML 全部使用 `worknodes`，独立节点文档使用 `kind: WorkNode`，公开资源操作使用 `worknode.*`。这覆盖此前只改产品文案、保留 `stages` 定义的约定。Flow Draft、Release、Generated Snapshot、执行 Manifest、Runner 投影和 Console 编辑器必须使用同一集合名称；本轮的中文模板源码位于 `ai-artifacts/zh-CN/flows/` 与 `ai-artifacts/zh-CN/worknodes/`。

这是序列化合同切换：旧 `spec.stages` 不能作为新模板输入静默丢失，必须显式报错后由作者改为 `spec.worknodes`。既有不可变 Release 的 digest 不可通过后台批量替换伪造为原版本；旧环境如仍有已持久化定义，需在发布切换前按新定义重新导入、发布与生成执行快照。本次代码修改不声称已完成存量环境切换或部署。

2026-09-09 用户追加确认：关联 ID 同步改名。JSON/TypeScript 使用 `workNodeId`，Go 使用 `WorkNodeID`，Protobuf 使用 `work_node_id`（生成 Go 字段 `WorkNodeId`）；`sourceStageId`、`targetStageId`、`inheritedFromStageId` 同步为相应的 `*WorkNodeId`。HTTP 参数、运行事件、会话绑定、能力锁、结构化产物与 Agent 环境注入均遵守同一命名。Protobuf 保留原字段编号，JSON 不继续接受旧 `stageId`。

遥测 ID 属性为 `fusion.worknode.id`，查询列/标签分别为 `work_node_id` / `fusion_work_node_id`；节点标题、次数等其它属性不随 ID 改名。控制面的已有 SQL 物理 `stage_id` 列可通过显式映射继续保存 `WorkNodeID`，不把存储列拼写暴露到 API。结构化产物 Schema 的字段变化会改变原始字节 SHA-256，源码模板的 `schemaDigest` 必须同步更新，不能修改已发布 Release 的摘要冒充原版本。

## 决策

Flow Template 是用户直接在平台创建和编辑的一级资产。其 YAML 是唯一的语义权威，DAG 画布与源码编辑器是同一份 YAML 的同步视图：默认进入 DAG 可视化创作，用户可随时切换到 YAML 源码；画布编辑必须定点修改 YAML，而不是生成第二份 JSON/DAG 定义。解析合法时画布显示该 revision 的完整投影；语法错误时保留恢复文本和最后一个合法 DAG。注释、字段顺序和未知扩展字段必须在编辑往返中保留；仅编辑器坐标等非执行信息可位于可选 `metadata.editor`。

Flow 可以从空白开始，节点默认是内联 WorkNode，不要求用户先创建、上传或发布独立 WorkNode。内联 WorkNode 包含 Agent、Prompt、Input/Output Schema、Skill、MCP、Runtime 与完成合同；节点 ID、坐标、上游依赖、Flow 输入绑定、Artifact 路由和重试目标继续由 Flow Invocation 拥有。用户也可以显式引用一个已发布的精确 WorkNode Release；执行引用不得追随 `latest`。

用户认为内联节点值得复用时，可以显式“提取为 WorkNode Draft”。提取复制可复用执行定义并记录原 Flow、revision、node ID 和内容 digest；原 Flow 保持字节级不变，平台不会自动把它改成引用。用户审阅、完善并发布独立 WorkNode 后，才可自行修改任何 Flow 节点为该精确 Release 引用。

Platform Assistant 仍是一个平台级 AgentBot 身份；打开编辑器时，由页面向 Product Shell 的右侧 Agent Bot 注册单一 Flow Template 或 WorkNode Draft、revision 和当前授权的 Design Session。Design Session 是右侧会话的内部治理绑定，不是编辑器底部的第二套面板。该会话可以读取其他获授权资产，但普通 Change Set 不得隐式写多个资产。跨资产的提取、引用替换和发布必须是独立且显式的用户动作。

## 实时协作与并发

AgentBot 不直接写数据库。它以完整语义操作流式形成 `AI Change Set`，例如新增节点、连接依赖或变更输入绑定；编辑器可实时展示高亮、幽灵节点和差异，不能解析半截文本 Token 作为 YAML。每个 Change Set 带 `base_revision`，由 Control Plane 用语义路径校验并在不相交时重放；相交修改暂停，向用户展示局部差异以选择保留人工修改、采用建议或手动合并。AgentBot 永远不得覆盖基线之后的用户更新。

所有实际 Draft 写入都必须由 Control Plane 执行 Revision CAS、实时授权、审计和可撤销记录。低风险结构调整可以在 CAS 成功后自动应用到未发布 Draft；删除节点、改变 Output 合同、替换 Skill/MCP、扩大权限和发布必须经过明确确认与策略检查。断网或保存失败只保留本地恢复草稿，UI 必须显示未保存状态而不能伪报成功。

YAML 不可解析时只保存独立恢复文本，不推进服务端语义 Draft；YAML 可解析但业务校验失败时可保存带诊断的 Draft。发布、提取、建立 Release 引用和执行均须通过完整 YAML、DAG、Schema、权限与风险校验。

## System Skills

`fusion-flow-design` 和 `fusion-worknode-design` 是 Fusion 维护、版本化且不可删除的 System Skill 源码。右侧 Agent Bot 获得相应 Design Session 绑定时，目标形态应由 Platform Assistant 自动装配它们；Skill 仅指导受治理的读取、校验和 Change Set 提案，不能自行发布资产、绕过确认或获得数据库写入能力。它们随标准 System Skill ZIP 显式导入和发布链分发，不是 Control Plane 启动时的隐式 Bootstrap。

## 与既有决策的关系

本文替代 [Agent 动态编排与 Flow 市场固化生命周期](/technical/adr/agent-generated-flow-lifecycle.md) 中“YAML 只是高级模式、DAG 主要用于预览和诊断、不以画布为产品中心”的 Flow 创作表述；不改变 Generated Flow Snapshot、Preflight、CapabilityLock、不可变 Release 或任务冻结合同。

本文还替代 [官方 Flow 与 WorkNode YAML 导入合同](/technical/adr/system-workflow-yaml-import.md) 中“Registry 只保存严格解析 Spec 且不保留 YAML 注释、空行或字段顺序”的创作编辑器表述。导入、Draft/Release/Tag 生命周期、依赖解析和现有结构化执行存储仍保持既有合同，直到具备 YAML 保真实现和迁移证据。

## 实施状态与门禁

2026-08-31 完整实现已包含平台内空白 Flow 创建、默认 DAG/源码/桌面分屏工作台、内联 WorkNode Inspector、非法 YAML 恢复文本与最后合法 DAG、结构化 Change Set、Revision CAS、高风险确认、撤销/重做、WorkNode 提取来源证明，以及两项 System Skill 源码、目录登记和运行时自动装配。公开 Console RPC 只接受认证人工主体，不能伪造 `agent_bot`。

Chat Turn 现在持久化由 Control Plane 授权的 Design Session，冻结 Workspace、资产类型、名称和 `baseRevision`；同一对话不能切换资产。Workspace Agent Worker 只在该绑定存在时注入对应 Fusion Skill 上下文和受信 Command Tool。低风险 Change Set 经 CAS 成功后产生 `design.change.applied` 持久事件；高风险结果只产生 `design.change.pending`，由用户通过人工 RPC 明确确认；冲突产生 `design.change.conflict`。Flow 与 WorkNode 编辑页复用现有 WebSocket 重放/续订链实时刷新，不建立第二套影子通道。

当前结构化 Registry 仍未承诺 YAML 注释、字段顺序和未知字段的完整往返保真；语义 rebase 仍以 Revision CAS 冲突拒绝为边界，不自动合并相交或不相交修改。这些边界必须继续诚实呈现，不能把最后合法 DAG 或浏览器恢复文本称为服务端 YAML 保真存储。

当前验证覆盖 Control Plane 聚焦合同、Console 全量测试、System Skill 构建、Context-KG lint、production build，以及受控 RPC fixture 下的真实 Chromium 布局与交互；尚未提交、推送、部署或执行认证业务写 E2E。

建议按以下依赖顺序交付并分别验收：

1. 主题语义令牌与 Flow 空白创建，同时修复暗色漏底；
2. YAML 保真存储、解析/诊断与 DAG/源码双视图；
3. 内联 WorkNode、精确 Release 引用与提取 Draft；
4. Design Session、Change Set、CAS 冲突呈现与实时 UI；
5. 完整策略门禁、审计、发布与认证用户 E2E。

每一步都必须把“代码实现、测试、部署 smoke、认证业务 E2E”分开报告；Ready Pod、画布 Fixture 或 `chat.send` 接受均不替代真实 Draft 保存、冲突处理或发布链证明。

## 相关页面

- [Agent 动态编排与 Flow 市场固化生命周期](/technical/adr/agent-generated-flow-lifecycle.md)
- [官方 Flow 与 WorkNode YAML 导入合同](/technical/adr/system-workflow-yaml-import.md)
- [Workspace Agent 对话编排、Eino Runtime 与 Memory 边界](/technical/adr/workspace-agent-chat-orchestration-and-memory.md)
- [System Skill 源码权威与动态物化](/technical/adr/system-skill-source-and-sandbox-injection.md)
