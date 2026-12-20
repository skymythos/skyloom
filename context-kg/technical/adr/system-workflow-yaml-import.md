---
type: Architecture Decision
title: 官方 Flow 与 WorkNode YAML 导入合同
description: 定义官方 Flow 和 WorkNode YAML 导入、Draft、Release 与 latest 解析合同。
tags:
- architecture
- flow
- stage
- yaml
- tdd
- supply-chain
status: stable
links:
- agent-generated-flow-lifecycle
- skill-marketplace-supply-chain
- current-slice-quality-strategy
updated: 2026-09-12
evidence_count: 39
---

# 官方 Flow 与 WorkNode YAML 导入合同

> 2026-09-09：命名以 [Flow/WorkNode 设计合同](fusion-flow-worknode-design.md) 的最新约定为准：集合 `worknodes`、文档 `WorkNode`、操作 `worknode.*`；下文旧 Stage 拼写属于历史实现记录。

> 本文的 YAML、依赖解析、Draft/Release/Tag 内核与当前实现证据继续有效。Marketplace 的当前可见性与维护权限见[资源保存与可见性](/business/resource-lifecycle.md)。

> 2026-08-29 确认：`Stage == WorkNode`，WorkNode 是正式产品名，`stage` 仅是旧协议/存储兼容拼写。`ai-artifacts/` 的具体名称、版本和 YAML 内容是可发布资产数据或测试 Fixture；导入和发布不赋予它们任何 Task 默认选择权。生产编排只能通过权限过滤的 `flow/worknode/skill/mcp.search/get` 查询资产，解析 `latest` 后在 Proposal、Preflight 和 Lock 中冻结精确版本与 digest；不存在导入后自动选择、内置 Catalog 或同名 Scope 遮蔽回退。

## 决策

`ai-artifacts/` 是平台分发 Flow、WorkNode 与 System Skill 的源码权威。Control Plane 不在启动时读取或自动发布这些文件；用户通过认证 RPC 显式导入为 Draft，完成依赖检查后再走 Registry Publish。只有经当前用户授权并由动态规划或显式 Flow 选择的不可变 Release，才能进入 Task Snapshot 与 Sandbox。

当前分发输入包含两个中文 Flow YAML 与十一个中文 WorkNode YAML，分别位于 `ai-artifacts/zh-CN/flows/` 和 `ai-artifacts/zh-CN/worknodes/`；它们仍须由认证用户导入 Draft 后显式发布。语言目录只用于源码发现和内容标签，不能作为授权、运行时选择或自动发布依据。

1. `scope`：形成后台验收条件与测试计划；
2. `implement`：在同一 Stage/Worktree 内循环 RED、GREEN、REFACTOR；
3. `review`：独立检查正确性、兼容性、安全、失败语义和测试缺口；
4. `backend-e2e`：只运行后台 API 或业务链 E2E，不默认加入浏览器/UI 验收；
5. `delivery`：由 `backend-delivery@1.2.0` 汇总红绿证据、审查、E2E、产物与未验证边界，并准备 PR/MR 标题和正文；Agent 不得取得 Git 凭据，随后由该 WorkNode 的 Runner 受控步骤执行 push 和远端 PR/MR API，并把真实结果追加到 WorkNode 输出。

全部上游 WorkNode 与 `delivery` Artifact Contract 通过后，`delivery` 的 Runner 受控完成步骤自动推送 `fusion/<task-id>` 并创建或幂等解析 GitHub PR / GitLab MR。该副作用属于 WorkNode 执行合同但不向 Agent 暴露凭据，也不增加人工审批节点；缺少 Task-scoped Git 凭据或发布失败时，该 WorkNode 与 Task 失败关闭，不能先 completed 再由页面补创建。

RED/GREEN/REFACTOR 不拆成三个 Stage，因为它们需要共享实现上下文并高频循环。最终 E2E 是组装验收门，不替代实现 Stage 内靠近公开 seam 的快速测试。

## YAML 与 Registry 边界

`workflowartifact.ParseStage/ParseFlow` 要求单文档、固定 `fusion.io/v1alpha1`、合法名称/SemVer，并对 Spec 拒绝未知字段。`stage.importDraft` 与 `flow.importDraft` 复用 Workspace 授权、Registry `expectedRevision` 和 Draft 合同；导入不会自动发布。

模板型 Flow Invocation 只保存 `id/title/template/dependsOn/inputs/outputs/promoteChanges`。`prompt/model/agentRuntime/skills/mcp/hooks/subagents/attemptBudget/interaction/environment/caches` 属于 Stage Release；Parser 与 Registry 为兼容既有 Artifact 可以读取这些重复字段，但在返回或保存规范化 Spec 前必须剥离。Generated Stage 没有 Stage Release 权威来源，继续在 Flow 内保存自身执行配置。

Artifact 导入产生的 Draft 会保存 `suggestedVersion` 作为来源标识和发布建议版本。Stage Skill 可写精确 `name@version`，也可显式写 `name@latest`；Flow 模板 Stage 可写精确 `name + version + digest`，也可省略 `version` 或写 `version: latest` 来跟随最新版，这两种浮动写法都不得携带 digest。Registry 在保存与计算不可变摘要前把缺省版本规范化为 `latest`，因此两种写法具有相同的存储和执行语义。发布前两类引用都必须能在当前 Registry 解析。历史表单 Draft 继续遵循兼容合同，未带 `@` 的 Skill 按 `latest` 处理。

Flow Release 始终不可变，但可以冻结“跟随 Stage latest”的别名策略。每次 Task Preflight 都从所选 Stage Release 装配 Prompt、Model、Skill、MCP、Runtime 与高级执行配置：latest 引用先读取当时的 `latest` Tag，精确引用先核验 SemVer 与 SHA-256；两条路径最终都生成精确引用和同一种完整执行快照，不读取 Flow 中可能残留的历史执行字段。随后 Capability Registry 把 `skill@latest` 解析为精确 Skill Release并写入 CapabilityLock。既有 Task、运行中 Session、Retry 与历史证据不随 Tag 移动而变化；同一 Flow Release 在不同 Task 上可能解析到不同依赖版本，Console 必须明确标记其跟随 `latest`。Tag 缺失、目标 Release 缺失、Skill 被 Yank 或 digest 不匹配时 Preflight 失败关闭。

当前导入单位是单个 Artifact，不是原子 Bundle。Flow、Stage 页面分别提供本地 YAML 文件入口；System Skill 继续使用 Marketplace ZIP 入口。用户可以任意顺序保存 Draft，响应会列出当前缺失依赖；推荐发布顺序仍为 System Skill → 五个 Stage → Flow。任一步失败时保留已有 Draft 供用户修正，不宣称整包回滚。若以后增加一键安装，必须另行定义 Bundle 事务、幂等和同名冲突语义。

## 内部版本生命周期边界

Flow 与 Stage 是两个独立领域 Registry，但它们共同消费 Control Plane 内部的 `workflow/versioned` 深模块。该模块只拥有机械状态转换：Draft Revision CAS、不可变 Release、Tag Revision CAS、SemVer、规范化版本元数据、内容摘要调用和防别名深拷贝。Memory 与 PostgreSQL 四个 Adapter 都必须通过同一状态机生成 Draft/Release/Tag 结果，数据库只负责行锁、唯一约束和持久化。

领域权威不下沉到通用内核：Flow 继续拥有 DAG、Stage Reference、Generated Snapshot/Approve/Promote 与 Workspace Scope；Stage 继续拥有模板执行配置、Subagent 校验、Seed 与整资源 Delete/Tombstone。权限、依赖解析、错误值和外部请求/响应仍由各 Registry/RPC 拥有。内核返回无领域文案的 Violation，再由 Flow/Stage 映射到原有错误身份；因此它不是 Capability/Skill 的万能 Registry，也不是新的跨 Component Contract。

这次收敛不修改 JSON 字段、RPC method、SQL schema 或不可变摘要算法。Stage Memory 过去保留 `baseVersion` 两侧空格，而生产 PostgreSQL 会去除；两者现统一为生产行为并由回归测试锁定。未来增加版本化资源时，只有确实复用完整 Draft/Release/Tag 状态机的第二个消费者才应接入该模块，不能仅为共享 SemVer 建立假想抽象。

## Console 定义与依赖状态

> YAML 保真编辑、默认 DAG 创作、内联 WorkNode 和 AgentBot Design Session 的目标合同由 [Flow Template 与 WorkNode 融合设计协议](/technical/adr/fusion-flow-worknode-design.md) 替代。本节保留当前结构化 Registry 的实现事实，不能被误读为目标编辑器状态。

当前 Flow Registry 保存的是严格解析后的结构化 Spec，不保留上传文件的注释、空行或原始键顺序。当前 Console 详情由该权威 Spec 生成包含 `apiVersion`、`kind`、`metadata` 和完整 `spec` 的规范化语义 YAML；这是现有实现事实，不是目标的 YAML 往返合同。

允许任意导入顺序也意味着依赖状态不能冻结在首次导入响应中。每次打开 Registry Flow 详情，Console 都按当前 Workspace Stage Registry 重新校验 Template：精确引用要求 `name + version + digest` 全部匹配，缺省版本或 `latest` 引用要求 Definition 存在有效 latest Tag 及目标 Release。后导入 Stage 后无需重导 Flow；只匹配名称或版本、但 Digest 不同的精确 Release 仍属于未解析依赖。

Registry Flow 详情对有管理权限的身份提供显式“编辑”。若已有 Draft，进入该 Draft；否则从当前 latest Release 的结构化 Spec 克隆 Draft，记录 `baseVersion` 并建议下一个 patch 版本。保存复用 `flow.importDraft` 的 Revision CAS，禁止通过编辑入口改名；Release 本身保持只读和不可变。

## 归属与访问

- 根级 YAML 是 Fusion 仓库维护的分发源码，不属于任何 Workspace，也不会因为随部署包交付而获得 Control Plane 读取权。
- 导入后的 Flow/Stage 归目标 Workspace。Viewer、Member、Admin 可以读取；只有 Workspace Admin，或已获该 Workspace 访问权的 System Admin，可以导入、保存、发布、丢弃 Draft、移动 Tag、批准或固化 Generated Flow。`system_admin` 身份本身不绕过 Workspace 分配边界。
- 跨 Workspace 请求失败关闭；资源名称、版本或 digest 不能作为跨租户读取凭据。
- Flow/Stage 没有 Public Registry。需要在另一个 Workspace 使用时必须显式导入并发布，形成该 Workspace 自己的 Definition/Release。

## Skill 来源

`test-driven-development@5.1.3` 与 `verification-before-completion@5.1.3` 基于 OpenAI 官方 Codex 插件市场分发的 Superpowers，固定仓库 commit `11c74d6ba24d3a6d48f54a194cd00ef3beea18f9`、上游路径和 MIT LICENSE；真实作者为 Jesse Vincent，不表述为 OpenAI 自研。

运行期只允许 Local Registry 中经 Preflight 解析并写入 CapabilityLock 的不可变 Skill Release，不访问 GitHub、不跟随 `main`，也不把上游插件安装命令作为执行依赖。`latest` 只移动 Local Registry Tag，不是远端源码分支。

## 历史实现证据与目标缺口

- 十一个 WorkNode YAML、两个 Flow YAML 与按语言目录维护的 Skill Bundle 已在 `ai-artifacts/zh-CN/` 或 `ai-artifacts/en/`；
- Artifact Parser 会严格读取单个文件，并验证精确引用或无 digest 的缺省/`latest` 引用合同；默认 Flow 的五个 Stage 省略版本以跟随 `latest`，Stage 内 Skill 显式使用 `@latest`；
- 认证 `stage.importDraft`、`flow.importDraft` 只保存 Workspace Draft，返回 `suggestedVersion` 与 `missingDependencies`；Publish 对 Artifact Draft 缺失依赖返回明确错误；
- Flow 与 Stage 页面文件入口、缺失依赖反馈、建议版本保留均有组件测试，TypeScript 检查通过；
- Registry Flow 详情已从 Stage 编号摘要改为规范化完整 YAML，Template 节点不展示 Stage 执行配置；页面实时展示精确、缺省或 latest Stage 解析数量，并提供 Release→Draft 编辑入口；Digest 不匹配、编辑改名与 Revision 冲突保持失败关闭；
- 自动 Bootstrap、后台 Workflow Importer、内嵌 Catalog Loader 与 `workflowTemplate.*` RPC 已删除；
- Flow/Stage Registry 的读写权限已经分离：成员可读，Workspace Admin 或已获目标 Workspace 访问权的 System Admin 可写；Console 对成员隐藏导入与生命周期写操作；
- 完整 `make verify` 通过，覆盖全部 Go workspace、Console 41 个文件 197 项测试、TypeScript、生产构建和二进制构建；
- Flow/Stage 的 Draft、Release、Publish 与 MoveTag 机械状态转换已收敛到 `internal/workflow/versioned`；kernel、两个 Registry、Planner 与 RPC 的定向及 race 测试通过，完整门禁覆盖四个 Memory/PostgreSQL Adapter 的编译与现有契约回归；
- 缺省 latest 合同已通过 Control Plane/Console overlay 更新到 OrbStack；默认 Release 的实际人工发布、登录态 Task Snapshot 与真实 Agent 后台 E2E 尚未完成。

## 相关页面

- [Agent 动态编排与 Flow 市场固化生命周期](/technical/adr/agent-generated-flow-lifecycle.md)
- [Skill Marketplace 多来源供应链](/technical/adr/skill-marketplace-supply-chain.md)
- [当前纵向切片质量策略与验证边界](/quality/current-slice-quality-strategy.md)
