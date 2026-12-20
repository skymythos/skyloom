---
type: Technical Research
title: 动态 Workflow 的一手资料研究：Claude Code 与两个 Pi 扩展
description: 区分 Claude Code 官方 Dynamic Workflows 与两个同名 Pi 扩展，提炼适用于 Coding 端到端系统的任务拆分、交接、验证和治理边界。
tags: [workflow, agent, orchestration, claude-code, pi, primary-source]
status: stable
updated: 2026-09-13
sources:
  - id: claude-code-workflows-docs
    resource: https://code.claude.com/docs/en/workflows
    title: Claude Code 官方 Dynamic Workflows 文档
  - id: claude-workflows-announcement
    resource: https://claude.com/blog/introducing-dynamic-workflows-in-claude-code
    title: Anthropic 官方产品公告
  - id: milanglacier-repository
    resource: https://github.com/milanglacier/pi-dynamic-workflow
    title: milanglacier/pi-dynamic-workflow 源码仓库
  - id: michaelliv-repository
    resource: https://github.com/Michaelliv/pi-dynamic-workflows
    title: Michaelliv/pi-dynamic-workflows 源码仓库
---

# 动态 Workflow 的一手资料研究

## 范围、方法与结论强度

本页只阅读了指定 GitHub 仓库的公开源码、GitHub 元数据和 Anthropic/Claude 官方网页；没有安装、构建或执行任何第三方代码。以下标记用于避免把宣传、源码行为和 Fusion 设计建议混在一起：

- **[官方文档]**：Claude/Anthropic 拥有的产品文档或公告。
- **[源码实现]**：指定仓库在本文记录版本的可读源码；不是 Claude Code 官方实现，也不是 Fusion 的行为保证。
- **[工程推断]**：基于前两者给 Coding 端到端系统的建议，需要按 Fusion 自身权限、审计、持久化和执行器契约另行验证。

核心结论是：动态 Workflow 的价值不在固定的「角色数」或「节点数」，而在把**可独立取得上下文、可产生结构化交接物、可由独立检查反馈闭环**的工作单元动态发现出来。固定角色可以是可复用的能力配置，固定 DAG 节点可以是已确认的业务流程；两者都不应成为任务拆分的唯一依据。这一结论是工程推断，官方机制提供的直接证据是动态发现、按项 pipeline、独立验证、迭代收敛和脚本持有中间结果。

## 先区分三个对象

| 对象 | 作者/所有者与记录版本 | 实际定位 | 不应混同为 |
| --- | --- | --- | --- |
| Claude Code Dynamic Workflows | Anthropic 官方；文档页记录的 Claude Code 功能 | Claude 生成脚本，运行时在后台编排大量子 Agent；可保存、检查、恢复 | 任一开源 Pi 插件或任意 JS 执行器 |
| `milanglacier/pi-dynamic-workflow`（单数） | Milan Glacier；`master` `ccf6c47f438a`（2026-07-30），包版本 `0.1.2` | Pi 扩展，创建隔离的 `pi` 子进程，拥有 journal/resume、预算和后台运行设计 | 下一个同名复数仓库 |
| `Michaelliv/pi-dynamic-workflows`（复数） | Michael Livshits；`main` `31b2aca0f1cb`，release `v1.0.1`（2026-05-31） | Pi 原型，内存子 Agent session + AST/VM 脚本运行时 | Claude Code 官方功能或前者的发布分支 |

版本锚点来自 GitHub 的 [单数仓库 HEAD API](https://api.github.com/repos/milanglacier/pi-dynamic-workflow/commits/HEAD)、[单数仓库 package](https://github.com/milanglacier/pi-dynamic-workflow/blob/ccf6c47f438a/package.json)、[复数仓库 HEAD API](https://api.github.com/repos/Michaelliv/pi-dynamic-workflows/commits/HEAD) 和 [复数仓库 v1.0.1 release](https://github.com/Michaelliv/pi-dynamic-workflows/releases/tag/v1.0.1)，查询日为 2026-09-13。复数仓库 README 仍将自身称为 prototype，且明确说没有 persisted/resumable runs 或 `/workflows` manager，故不能因为 release 标签就推断它具备单数仓库或 Claude Code 的恢复语义。[源码实现：[README](https://github.com/Michaelliv/pi-dynamic-workflows/blob/31b2aca0f1cb/README.md#L167-L170)]

## Claude Code：官方能力与任务拆分思想

### 脚本持有计划，不是把所有中间对话塞回主上下文

**[官方文档]** Claude Code 将 Workflow 定义为 Claude 写、可重跑的 JavaScript 脚本；适合 codebase audit、大迁移、交叉核验研究。运行时在后台执行，主会话仍可响应。[官方文档](https://code.claude.com/docs/en/workflows#orchestrate-subagents-at-scale-with-dynamic-workflows) 进一步把差异说得很具体：Subagent/Skill/Team 多由 Claude 在 turn 间决定下一步，而 Workflow 由脚本决定；中间结果放在脚本变量；可重复的是编排本身；规模是数十至数百个 Agent。[官方文档](https://code.claude.com/docs/en/workflows#when-to-use-a-workflow)

**[官方文档]** 动态启动后，Claude 根据输入规划、拆子任务、并行分发，在合并前检查结果；独立视角会尝试反驳发现，并迭代到答案收敛。它还把进度和已完成结果保存下来供同一会话恢复。[官方公告](https://claude.com/blog/introducing-dynamic-workflows-in-claude-code#how-it-works)

这支持下列 **[工程推断]**：

1. 用「能否独立提供最小充分上下文和验收条件」切分，先做 inventory/discovery，再按发现的文件、API、迁移单元或证据分片 fan-out；不预先把任务硬拆为固定数量的 Agent。
2. 每个分片须有显式 handoff：目标对象、输入版本/路径、允许动作、预期结构化输出、证据和未决项。没有可交接产物的「继续看看」不应成为独立 WorkNode。
3. 在需要独立证据的场景，合并前安排与产出 Agent 独立的 verifier/judge；失败、未验证和证据不足必须作为状态流转，而不是被汇总器静默过滤。
4. 发现新分支时可追加工作，但显式配置的资源策略、预算、权限和退出条件应由平台执行器强制，不能由 LLM 文本承诺代替。

### 粒度、pipeline 与质量门禁的直接证据

**[官方文档]** 官方示例既有「每个文件一个 Agent，再收集并 adversarially verify」的审计，也有「发现文件 → 每个文件隔离变更 → 验证」的迁移，还给出「check → fix → 直到通过或连续两轮无进展」和「直到列表不再增长」的反馈终止条件。[官方文档](https://code.claude.com/docs/en/workflows#example-workflow-prompts)

**[官方文档]** 保存的脚本示例先由一个 Agent 列文件，再 `pipeline(found.files, ...)` 逐文件审计；`parallel` 等待一组并行任务。Agent 中止或不可恢复 API 错误会返回 `null`，结构化输出可以由 JSON Schema 约束；输出校验失败最多重试五次（可配置）。[官方文档](https://code.claude.com/docs/en/workflows#what-the-saved-script-looks-like)

因此对 Fusion 的 **[工程推断]** 是：

| 拆分信号 | 合适的动态单元 | 必须形成的 handoff/门禁 | 不该据此拆分 |
| --- | --- | --- | --- |
| 每个目标互不写同一资源 | 每个文件、模块、独立 worktree 或只读证据片 | 输入 revision、目标、变更摘要、测试/证据、冲突状态 | 仅因可叫「reviewer」「coder」而拆 |
| 每项同形但存在阶段依赖 | 每项 `scan → change → verify` pipeline | 上一阶段的结构化结果、失败分类、下一阶段的前置条件 | 把所有 scan 完才开始所有 fix，除非确有全局依赖 |
| 需全局结论 | 一个受控 aggregate/judge 单元 | 去重后的 finding、原始证据、置信度/未验证项 | 让 aggregate 重新执行所有写操作 |
| 发现结果会改变后续范围 | discovery + 有界增量 fan-out | discovery snapshot、扩展理由、上限、终止条件 | 预定死节点数，或无上限递归扩展 |

### 官方运行边界可直接借鉴

**[官方文档]** Workflow 脚本在与会话分离的隔离环境运行，中间值在脚本变量；脚本可查看、diff、编辑；运行时追踪每个 Agent 的结果以便恢复。[官方文档](https://code.claude.com/docs/en/workflows#how-a-workflow-runs) 其限制也很关键：脚本自身没有直接文件系统/shell 权限，不可 module load；Agent 才拥有工作工具；并发最多 16、单次 `parallel/pipeline` 最多 4,096 项、单 run 最多 1,000 Agent。[官方文档](https://code.claude.com/docs/en/workflows#behavior-and-limits)

**[官方文档]** 恢复不是简单重跑：完成的 Agent 可回放结果；中间 Agent 失败时它和之后启动的 Agent 重新运行，以避免后续基于失效 handoff；找不到保存结果时会显式 `nothing to resume`，不会悄悄从头跑。[官方文档](https://code.claude.com/docs/en/workflows#resume-after-a-pause)

**[官方文档]** Workflow 需要人类输入 opt-in；从 CLI `-p`、非 human Agent SDK 输入、计划任务、webhook 或 PR comment 进入的文本不会触发关键词。工作流启动可查看原始脚本、取消或批准；子 Agent 的工具调用仍走正常 permission/sandbox 规则。[官方文档](https://code.claude.com/docs/en/workflows#where-the-keyword-works) [官方文档](https://code.claude.com/docs/en/workflows#approve-the-plan-before-it-runs)

## Pi 单数仓库：`milanglacier/pi-dynamic-workflow`

### 可核验机制

**[源码实现]** README 声称主 LLM 写异步 JS，`agent()` 启动拥有独立 context window 的 `pi` 子进程；`parallel()`/`pipeline()` 组合；子 Agent 失败会变成 `null`，由脚本过滤后继续。[README](https://github.com/milanglacier/pi-dynamic-workflow/blob/ccf6c47f438a/README.md#L1-L7) `src/guide.ts` 是注入 `/workflow` 的 authoring brief：定义 `agent`、`parallel`、`pipeline`、`phase`、`log`、budget、saved workflow、resume 和 background 的契约。[authoring brief](https://github.com/milanglacier/pi-dynamic-workflow/blob/ccf6c47f438a/src/guide.ts#L9-L22)

**[源码实现]** 该 brief 的拆分策略是「默认 pipeline；只有确实需要跨项全局上下文才设 barrier」，且要求 prompt 自包含，使用 JSON Schema 提供机器可读交接，按任务实际规模控制 Agent 数，并设置读-only 工具、timeout 和预算。[authoring rules](https://github.com/milanglacier/pi-dynamic-workflow/blob/ccf6c47f438a/src/guide.ts#L96-L106) 它列出的质量模式是 adversarial verify、bounded loop-until-clean、judge panel 和 multi-angle sweep。[quality patterns](https://github.com/milanglacier/pi-dynamic-workflow/blob/ccf6c47f438a/src/guide.ts#L108-L115)

**[源码实现]** `parallel()` 的 rejected thunk 和 `pipeline()` 的失败 stage 都变成 `null`，后者跳过此项剩余 stages。[scheduler](https://github.com/milanglacier/pi-dynamic-workflow/blob/ccf6c47f438a/src/scheduler.ts#L44-L79) 这提高批处理可用性，却会丢失失败详情；README/authoring guide 的 `.filter(Boolean)` 不能被当作端到端系统的合格失败模型。

**[源码实现]** 它以 run journal 按「prompt + 行为选项」哈希回放未变化的调用，要求脚本确定性，并显式禁止 `Date.now()`、`Math.random()` 和无参 `new Date()`；Agent 总数硬上限 200、子 Agent 嵌套深度上限 3，预算是允许 in-flight 完成的 soft cap。[journal/resume contract](https://github.com/milanglacier/pi-dynamic-workflow/blob/ccf6c47f438a/src/guide.ts#L19-L21) [tool limits](https://github.com/milanglacier/pi-dynamic-workflow/blob/ccf6c47f438a/src/tool.ts#L26-L76) [recursion guard](https://github.com/milanglacier/pi-dynamic-workflow/blob/ccf6c47f438a/src/subagent.ts#L51-L53)

### 能借鉴与不能照搬

**[工程推断，可借鉴]** 可将「确定性编排 + 版本化 input + 结构化 result + 可恢复 checkpoint」映射为 Fusion 的 Task/WorkNode 执行记录；将 budget、最大并发、最大扩展深度和 timeout 做成 server-side policy，而不是 prompt 约定。

**[工程推断，不可照搬]** 不应在 Fusion 直接执行 LLM 生成的任意 JS，也不应把 `null` 当成失败持久化模型。Fusion 需要区分至少：`skipped`、`blocked_by_policy`、`timed_out`、`tool_failed`、`verification_failed`、`cancelled` 和 `unknown`，保留安全诊断、关联证据及可审计重试条件。来源代码自身也承认 VM 只是 isolation hygiene 而非安全边界。[README 安全说明](https://github.com/milanglacier/pi-dynamic-workflow/blob/ccf6c47f438a/README.md#L559-L567)

## Pi 复数仓库：`Michaelliv/pi-dynamic-workflows`

### 可核验机制

**[源码实现]** 此仓库的 workflow tool prompt guidelines 要求只在用户明确要求 workflow/fan-out/多 Agent 编排时使用；要求脚本首段 `meta`、每个 Agent 有短 label、失败要检查 `null`，并建议综合多个结果时使用最终 synthesis/assertion Agent。[workflow tool](https://github.com/Michaelliv/pi-dynamic-workflows/blob/31b2aca0f1cb/src/workflow-tool.ts#L54-L70)

**[源码实现]** `agent` 受 concurrency limiter 约束；`parallel` 接收 thunk，`pipeline` 让每个 item 顺序经过 stages、不同 item 并发；单项失败返回 `null` 并记录日志。phase 由运行时 `phase(title)` 动态收集，条件分支未走到就不显示空 phase。[runtime](https://github.com/Michaelliv/pi-dynamic-workflows/blob/31b2aca0f1cb/src/workflow.ts#L71-L184) [README 动态 phase](https://github.com/Michaelliv/pi-dynamic-workflows/blob/31b2aca0f1cb/README.md#L65-L76)

**[源码实现]** 脚本先由 AST 检查首句为只含字面量的 `meta`，并拒绝非确定性 API；在 Node VM context 中仅注入编排函数和有限数据结构。结构化输出是一个终止型 tool，只有 schema 通过并调用该 tool 才返回。[parser](https://github.com/Michaelliv/pi-dynamic-workflows/blob/31b2aca0f1cb/src/workflow.ts#L228-L264) [determinism guard](https://github.com/Michaelliv/pi-dynamic-workflows/blob/31b2aca0f1cb/src/workflow.ts#L312-L343) [structured output](https://github.com/Michaelliv/pi-dynamic-workflows/blob/31b2aca0f1cb/src/structured-output.ts#L15-L46)

### 可借鉴与不能照搬

**[工程推断，可借鉴]** 动态 phase 是展示与诊断层的运行事实，而不是在开始前伪造的静态 DAG；把 phase 与 agent label、输入、输出、状态、token 和耗时绑定，便于追查动态分支。

**[工程推断，不可照搬]** VM/AST allowlist 是防误用和可重跑的工程手段，不能充当多租户安全沙箱。复数仓库 README 也说明子 Agent 用 standard coding tools，可读文件、跑 shell；Fusion 仍需以受控执行器、WorkNode capability、RBAC、审计和隔离 workspace 作为授权边界。[README](https://github.com/Michaelliv/pi-dynamic-workflows/blob/31b2aca0f1cb/README.md#L132-L144)

## Fusion Coding 端到端系统的落地边界

建议保留既有领域语义：可见产品术语为 **WorkNode**，动态 workflow 只是 Task 内部的编排执行策略。不能把外部脚本语言、Pi Agent type 或 Claude Code 的 UI phase 直接写成 Fusion 持久化领域模型。

1. **先发现、再编译。** Planner 的 discovery 输出受 JSON Schema/领域 DTO 约束，产出候选 WorkNode、读写集合、依赖、验收器和成本估计；Compiler 再把已授权候选编译为可审计的运行计划。
2. **以资源冲突和验证闭环定粒度。** 一个 WorkNode 应有最小输入快照、清晰读写范围、权限/capability、可验证的 completion contract 与结构化 handoff。共享写资源、跨项去重、发布、数据库迁移和外部副作用应串行或由 reservation/CAS 控制。
3. **将质量门禁建模为节点状态。** `verify` 要引用具体 command、test、review 或真实外部回读；失败不能被 `filter(Boolean)` 删除。聚合器只消费 `verified` 或明确标为 `unverified` 的证据，并保留原因。
4. **动态扩展遵循明确的资源策略。** 外部实现的默认硬上限不是 Fusion 的默认设计：Fusion 已确认规划默认不限时、不限总调用，不应借本研究重新引入固定 token、时间或节点额度。执行器落实用户显式预算、平台已配置的并发/资源策略、取消和授权；新发现分支记录原因、进度及无进展状态。未来运行中扩展策略需独立设计，不以静默上限代替收敛机制。
5. **恢复以输入快照和依赖失效传播为准。** 保存 Node 输入/输出/执行器版本/权限决策；一个上游失败或输入变化，应使依赖它的下游成为 stale，而不是把旧输出当作成功复用。
6. **人类与外部事件分开授权。** 把人类发起、定时/PR/webhook 触发、自动重试分别建模；外部文本只能提供任务数据，不能直接提升为可执行编排或权限。

这些建议尚未等同于已实现或已验证的 Fusion 方案；它们是本研究的设计输入。任何实现应在对应 ADR 中确认领域模型和安全边界，并以真实 Task → WorkNode → Runner → 验证器 → 审计回读的端到端证据验收。

最终 Fusion 建议及现状差距见 [智能编排粒度规范](../adr/intelligent-flow-planning-granularity.md)。
