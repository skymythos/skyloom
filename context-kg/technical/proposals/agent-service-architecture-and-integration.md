---
type: Architecture Proposal
title: Agent Service 架构与既有能力衔接
description: 以共同运行合同衔接 SkyBot、专业员工、Projects、Automation、研发 Workflow、企业 IM 与持久 Sandbox，定义状态权威、兼容策略和分阶段验收。
tags: [architecture, agent-service, skybot, employee, automation, projects, im, sandbox]
status: draft
updated: 2026-11-11
sources:
  - resource: /business/digital-colleague-scenarios.md
    title: 数字员工的既定产品身份与经验归属
  - resource: /business/product-strategy-and-domain-model.md
    title: 当前业务对象与生命周期边界
  - resource: /technical/adr/control-plane-product-module-boundaries.md
    title: 产品领域与共同执行能力的职责
  - resource: /technical/adr/automation-approval-waits-reuse-recover.md
    title: Automation 审批等待与冻结授权边界
  - resource: /technical/adr/projects-agent-threads-kanban.md
    title: Projects WorkItem 与可靠派发设计
---

# Agent Service 架构与既有能力衔接

## 1. 评审摘要与适用范围

建议采用“共同 Agent Service 合同 + 多种既有执行器 + 独立状态权威”的架构。SkyBot、专业员工和自动化通过可持久查询的执行请求与回执协作，保留个人持久 Sandbox 和原生 Agent；服务端 Harness 可以继续处理适合它的业务。

本提案的核心变化是跨入口、跨员工、跨执行方式的工作连续性，不是搬动所有 Agent Loop。方案不要求替换 AgentScope/Eino/原生 CLI，不引入另一个通用工作流引擎，也不把 Chat 变成创建 Task 的表单。图执行层同样不新增依赖：Task 与 Automation 目前已经共用同一个 `engine.Run`（§4.2），需要收敛的是节点契约与节点执行器，不是编排框架。

本次范围明确保留研发 Workflow 在任务 Sandbox 内的完整闭环：DAG 推进、节点 Agent、工作目录、Git、Gate、产物和运行 journal 不外移。服务端只负责工作之间的受理、授权、委派、查询控制与交付。协调器外移会引入远程派发、重复执行防护、跨端结果确认和失联恢复成本，不作为本方案的前置或默认后续阶段。

评审时建议先确认以下方向：

1. 保留现有 SkyBot 原生运行与产品能力，以行为不退化作为改造门槛。
2. 长期员工身份、角色版本、会话上下文、执行状态和 Sandbox 分别管理。
3. Automation 的节点允许显式“委派员工”；既有“按配置运行 Agent”保持独立语义。**该能力已决定保留**，作为本期产品范围（三种节点语义见 §8.1，产品定义见 §3.5）。同时新增“节点创建 Task”：编排层把一个节点交给任务 Sandbox 完成研发闭环（S7′，见 §3.3）。仍需产品明确的是首期触发范围与是否允许二级委派。
4. 复用 Projects WorkItem、Thread、协作 Delegation、Task 和 Automation Run，不新增覆盖全部业务的 Work 状态机。
5. 跨域采用持久命令、幂等回执和对账，不承诺 PostgreSQL、Runner SQLite 与外部系统之间的原子事务。
6. 恢复能力按执行器声明；没有证据的中途恢复、进程迁移或副作用重放明确拒绝。
7. 工具层不新建协议：沿用现有 `RuntimeTool` 投影面，授权留在执行侧逐调用复验，协议不携带权限声明（§7.4）。

状态：待评审设计。本文中的新增字段、接口、表和流程均为建议，尚未实现、部署或业务验收。现行 ADR 继续生效；没有通过本提案授权开发、数据迁移、提交、推送或发布。

2026-11-01 范围补充：[原生 Harness 纳管](../native-harness-unification.md)已独立实现不改前端的四种 CLI 接入去重。不实施本文的模型循环替换、员工节点或二级委派建议；本文历史路径和版本数据不作为当前运行事实。

源码核对基线：2026-10-22，HEAD 679555ae48a6aa10b5415edf3cccfede61f9d7ff，包含当时已有未提交改动。下文路径用于定位，实施前按当时 checkout 重查；历史测试与部署不作为本提案的兼容验收证据。

2026-10-22 经三轮核对后修订：代码复核、产品边界与 ADR 对照、统一工具协议与授权路由。逐条变更见 §18，正文只保留结论。本轮另按产品决定重排为“产品架构（§3）→ 技术架构（§4）”，员工节点与 Automation 委派改为本期确定能力；仍需产品明确的是开放范围而非是否要做（§8.1）。

## 2. 文章带来的架构原则

依据用户提供的《Agent as a Service：驱动 Personal Agent 与企业智能体的服务架构》粘贴全文。原文 SHA-256 为 6ec1976e09917e41ec848c22562103bc011ff4fbdfc948760c52f21de9c80204；附件未复制进仓库。下列为原文语义摘要，不代表对其引用产品的外部验证。

| 文章中的原则 | Fusion 采用方式 | 本期不推导出的要求 |
| --- | --- | --- |
| Agent 定义、会话、推理实例、Sandbox 生命周期独立 | 分离身份、会话、执行与环境绑定 | 不要求每项任务新建 Sandbox |
| 身份、Context、Memory 与恢复状态独立于客户端 | 各自保留明确权威，提供受授权访问与稳定引用 | 不把所有聊天正文和文件集中写 PG |
| 服务层持久接单、调度、等待、恢复、结果交付 | 从既有模块提取共同合同和少量必要机制 | 不引入万能调度器或统一业务状态机 |
| Brain/Hands 可以分离 | 服务端 Harness 可使用独立工具执行端 | 不强制将个人开发机内原生 Agent 搬到 CP |
| 工具执行具有稳定身份、结果确认和 unknown 语义 | 对异步委派与长工具逐步建立执行记录 | 不把 MCP call ID、节点 Attempt 当作通用业务幂等键 |
| Harness 和工具执行端可以切换 | 先声明执行器能力和受控续做条件 | 不恢复已停用的本机 Connector，不承诺不同 CLI 之间迁移上下文 |

持久 Sandbox 与文章不冲突。Sandbox 是否保留取决于工作文件、活动进程和后续需要；Agent 身份与任务真相不应由某个 Pod 是否存活决定。

当前产品仍遵守[云 Sandbox 唯一执行模式](/technical/adr/cloud-sandbox-only-execution.md)。企业私有集群属于云端受管环境；未来内网 Hands 或本机执行若要新增，另作范围与授权设计。

## 3. 产品架构

产品形态是“长期数字员工 + 持续工作与项目 + 可重复自动化 + 工作环境”。WebChat、IM 和工作台分别提供沟通、控制及查看入口。本节只定义产品；技术上如何支撑见§4 之后。

### 3.1 产品对象模型

| 用户对象 | 职责 | 不应被等同的对象 |
| --- | --- | --- |
| SkyBot = FusionBot = 本人 Root Employee | 本人主管数字员工，理解目标、组织协作、汇总交付 | 唯一后台调度进程、平台管理员身份 |
| 专业 Employee | 长期实例，关联角色版本，拥有独立经验和工作记录 | 角色资产、一次成员会话、一台机器 |
| Project | 长期目标和资料、仓库、工作记录的上下文 | 任意同名 Git 仓库、自动共享的团队空间 |
| 工作 | 业务目标及其交付，必要时有多轮反馈和子执行 | 每条消息或每次模型请求 |
| Automation Definition / Revision | 可重复执行的方法、触发规则和固定版本 | 员工本身、聊天历史 |
| Turn / Task / Automation Run | 各业务已有的一次处理或执行实体 | 必须合并为同一 ID 的全局 Run |
| Sandbox | 可持续存在的工作环境与资源 | 员工身份、成功证据、通用 checkpoint |

Projects 当前存在个人范围与业务项目语境；本提案不合并其身份，不因群聊绑定个人 Project 就扩大文件或记忆权限。

SkyBot 不是独立于员工体系的第二种对象：它就是 `EmployeeInstance kind=root`，与专业员工同表、同生命周期，按 `ownerUserId + kind=root` 保证唯一；`FusionBot` 是同一实例的产品名。本提案在“身份与归属”上统一按 Employee 处理，两个名字只作展示。这与专业员工的差别在于职责与是否唯一，不是对象类别。现状没有为这层命名单独立 ADR，实施时若要固定术语需另立。

工作台沿用现有 Chat/Projects、Tasks、员工、Automation、Sandbox、Knowledge 与 Marketplace 的工作面。跨对象增加来源、负责人、关联执行、待确认和交付入口，不因后台有 Agent Service 就新建同名一级导航。单 Agent 工作不强制展示 DAG；普通聊天不隐式生成 WorkItem 或 Task。

### 3.2 必须支撑的业务场景

下表是本方案的产品范围基准。每一行都必须能在不改动其他行已有行为的前提下成立——这是§4.6 复用门禁的产品来源。

| # | 场景 | 发起方 | 关键产品要求 |
| --- | --- | --- | --- |
| S1 | 个人日常问答、编码、文件与命令 | 用户 → SkyBot | 保留原生 Coding 与持久工作环境；不强制建工作对象 |
| S2 | 多轮长任务的上下文与工作记忆 | 用户 → SkyBot / 员工 | 跨轮次连续，清理边界明确，经验归对应员工 |
| S3 | 项目内并行开发与验收 | 用户 → Project | 子工作独立目录与版本，验收绑定交付 |
| S4 | 雇用、培养专业员工并委派工作 | 用户 / SkyBot → 员工 | 员工身份、角色版本、经验隔离；交付能回到发起处 |
| S5 | 群聊中按角色协作 | 群成员 → 角色 Bot | 回复身份是角色，执行身份是发言人本人；私有上下文不进入群 |
| S6 | 可重复方法按需或按事件执行 | 用户 / 员工 / 事件 → Automation | 固定 revision，结果可查，审批与取消不依赖假会话 |
| S7 | **Automation 流程中把某个节点交给专业员工** | Automation → 员工 | 节点携带真实 EmployeeID 与角色锁；员工在自己的上下文里执行；结果经 schema 校验回流 |
| S7′ | **Automation 流程中把某个节点交给任务 Sandbox** | Automation → 创建 Task | 节点按已发布 Flow 版本与参数创建一次 Task；DAG、Gate、产物留在 Task 域；重投不重复创建 |
| S8 | 研发 Workflow 的 DAG、Gate 与产物闭环 | 用户 / 员工 → Task | 执行闭环留在任务 Sandbox；外层只做创建、控制与交付 |
| S9 | 一件工作跨入口被查询与控制 | 任意入口 | 同一工作可定位，控制转交原所有者，受众隔离 |

S7 是本轮明确保留的产品能力。它的价值不在“少配一个模型”，而在于**把员工长期积累的经验真正用进可重复流程**：同一个 Automation 每天跑，每次都由那位员工按自己的角色和历史经验执行，而不是复制一份配置当成员工。

S7′ 与 S7 是**同一编排动作的两种目标**：编排层要的不是“再跑一段模型”，而是“把这件事交给某个更合适的执行主体并等结果”。交给员工是为了复用经验与身份，交给 Task 是为了复用研发闭环（DAG、Gate、产物）。两者共用一条等待与回执合同，但产品语义、授权路径与环境来源完全不同，不能合并成一个“万能委派节点”。

### 3.3 执行层级：Task 与 Automation 不是并列关系

这是本方案最容易画错的一层，先把关系说清。

**Task 与 Automation 都可由外部触发调度，但触发能力不同：**

| | Task | Automation |
| --- | --- | --- |
| 触发方式 | **只有创建触发**：提交一次 `CreateRequest` 即得到一次执行，本条链路即告成立 | **可被多种来源触发**：`Activation ∈ {manual, event}`，可被 Agent 发起、被事件驱动、被定时驱动 |
| 环境 | 创建时指定 `ExecutionTarget`（沙箱池），运行在最基础的任务 Sandbox | **有独立的 Environment 概念**：Definition/Revision 带默认 `EnvironmentID`，节点可覆盖；Run 准入时冻结为 `RunEnvironment{EnvironmentID, Revision, Capabilities}`，对接内部各环境的能力清单 |
| 在链路中的位置 | **叶子执行**：它被执行、被验收，不负责编排别的工作 | **编排层**：持有流程、节点、触发与等待；可以把某个节点交给其他执行形态 |

所以正确的链路不是“Task 或 Automation 二选一”，而是：

```
Agent（SkyBot / 员工）─触发→ Automation ─节点→ Task 创建
                              │
                              └─节点→ 员工委派（S7）

用户 ─→ Projects / SkyBot ─创建→ Task
```

| 场景 | 链路 | 说明 |
| --- | --- | --- |
| S1、S2 | 用户 → SkyBot | 会话内直接执行，不建工作对象 |
| S3 | 用户 → Projects → Task | 项目内创建任务，闭环在任务 Sandbox |
| S3′ | 用户 → SkyBot → Task | 个人日常编码同样走 Task 创建（`bot/chat/task_action_executor.go` 已有该路径） |
| S6 | 用户 / 员工 / 事件 → Automation | 固定 revision 运行 |
| **S6′** | **Agent → Automation** | Agent 发起一次 Run；这是“人/员工发起自动化”，与 S6 同源 |
| **S7** | **Automation → 员工节点** | 流程内的节点交给具体员工作为该员工的执行 |
| **S7′** | **Automation → Task 创建** | 流程内的节点创建一次 Task，把研发闭环交给任务 Sandbox |

S7′ 是**新增能力**：Automation 目前只有一种节点执行类型（模型驱动的 Agent 节点，`compile.go:185` 拒绝 `ExecutionClass == "job"`），没有创建 Task 的节点。现状里最接近的是 serverless Function（`agents/function`）——它把一个已发布 Flow 暴露为可调用函数，每次调用创建一次普通 Task，触发方式只有 `manual` 与 `http`（`001_serverless.sql:24`）。但这属于 Function 而非 Automation，两者的资产与触发模型不同，不能直接当作已有能力。

**这条层级关系对技术架构的影响。** Task 是叶子、Automation 是编排层，意味着：
- Automation 创建 Task 与 Automation 委派员工，**在协议上是同一类事**——都是“编排层发起一次子执行并等待结果”。因此§7.2 的 `Invocation` 合同应当同时容纳两者，不要为 Task 和 Employee 各造一套。
- 环境绑定是 Automation 独有的语义。子执行（Task 或员工）拿到的是引用与授权，不是父 Run 的 Environment 快照；环境清单只能由控制面在派发时解析并冻结，Runner 不自行读取（`RunEnvironment` 的既定边界）。
- Task 没有环境概念，所以“Automation 创建 Task”时，Task 的环境由 Task 自己的创建参数决定，不继承父 Run。

### 3.4 场景与执行形态的对应

| 场景 | 产品上的“一次工作” | 执行落在哪里 | 谁拥有状态 |
| --- | --- | --- | --- |
| S1、S2 | Chat Turn | 员工个人 Sandbox 内原生 Agent | 会话域 |
| S3、S3′ | WorkItem / Thread / Task | 项目工作区或任务 Sandbox 内的原生 Agent | Projects 域 / Task 域 |
| S4 | 员工委派（Delegation） | 被委派员工的执行环境 | 协作域 |
| S5 | 群内 Turn | 发言人本人的员工实例 | 会话域 + 渠道域 |
| S6、S6′ | Automation Run | Run 自己的 Sandbox | Automation 域 |
| S7 | Automation Run 内的员工节点 | 员工自己的执行环境 | Automation 域 + 协作域 |
| S7′ | Automation Run 内的 Task 节点 | 新建的任务 Sandbox | Automation 域 + Task 域 |
| S8 | 研发 Task（Workflow DAG/Gate/产物） | 任务 Sandbox 内的 Workflow Runner | Task 域 |

这张表的产品含义：**同一个用户目标，可能横跨多个执行实体，且层级可以嵌套**。因此产品必须允许“一件工作由多个执行共同完成”，而技术上必须让这些执行能被统一引用、查询和控制——否则 S4、S7、S7′、S9 在产品上就不成立。技术侧的对应设计见§4.3 与§7。

### 3.5 员工节点与 Automation 委派的产品定义

这是本方案新增的核心产品能力，先定义清楚产品语义，再谈实现。

**产品承诺。** 用户在 Automation 里放一个“员工节点”，选中某位具体员工，该节点就由这位员工执行：用该员工的角色版本，带该员工的经验，产出归该员工的工作记录。它不是一个“填了员工名字的配置节点”。

**必须成立的产品行为：**

| 行为 | 产品含义 |
| --- | --- |
| 身份可审计 | 每次执行记录 EmployeeID 与角色版本；角色升级不静默改写已受理的执行 |
| 经验能生效 | 该员工的历史经验按当前受众解析后进入执行；不是全体共享或凭空注入 |
| 结果可回流 | 节点输出经流程 schema 校验后供下游使用；不合规要能返工，而不是让整条流程失败 |
| 等待可解释 | 员工执行时间长或需要提问时，用户能看到“正在等谁、等什么”，不是无限转圈 |
| 取消可传播 | 取消父流程时能传播到员工执行，并如实展示传播中/已停止 |
| 失败可归因 | 授权不足、员工不可用、能力不匹配分别给出可读原因，不混成“节点失败” |

**产品上明确不做的事：** 不把员工节点做成“动态挑一个最合适的员工”（首期固定 EmployeeID，动态选人另立步骤）；不因为被 Automation 调用就扩大该员工的权限；不承诺员工节点继承父流程的沙箱隔离。

**仍需产品明确的三件事**（不阻塞§3 的产品定义，但决定实施范围）：

1. 定时/事件触发在本期的开放范围——仅特定场景还是全面开放。现行产品基线把“定时、事件调度”列在本次范围之外（`business/digital-colleague-scenarios.md:61`），而 S6、S7 的典型用法正是事件触发。
2. 员工节点是否允许二级委派，或只允许“Automation → 员工”严格单跳。现行基线写明“二级招募和任意横向委派暂不开放”（`global-role-im-bot-collaboration.md:258`），现状 `DelegationDepth = 1` 也按单跳实现。
3. 员工节点等待期间，父流程是否继续推进其他分支（§8.4 的取舍）。

这三项是**范围问题，不是能力问题**：员工节点本身要做，待定的是首期放多宽。

**Automation 创建 Task 不是这一节的子集。** 它是另一条产品能力：编排层把一个节点交给任务 Sandbox，由 Task 域按自己的 Flow、Gate 与产物语义完成。它不带员工身份，也不涉及经验解析与委派层级——所以 §11 的单跳限制、§3.5 的六项行为、以及本节的三项待定问题都只约束员工节点，不约束 Task 节点。两者在技术侧共用§7.2 的 `Invocation`，在产品侧是两件事，不要合并描述。

### 3.6 产品边界

- 不对外开放高代码构建：用户不写代码定义 Agent、不部署自己的执行器。平台提供的是产品能力与固定扩展点（Skill、MCP、角色、Automation），不是 SDK。这条决定直接影响技术架构——见§4.5“为什么不做可插拔 SDK”。
- 不恢复本机 Connector，遵守云 Sandbox 唯一执行模式。
- 外移研发 Workflow DAG 协调器不在本方案范围。
- 不新增覆盖全部业务的全局 Work 状态机。


## 4. 技术架构

本节回答“怎么用一套可扩展、高复用的技术结构支撑§3 的场景”。目标不是再抽一层框架，而是**把已经重复实现多次的机制收敛成一份，并让新增执行类型只能走这几种接法**。

### 4.1 分层

```mermaid
flowchart TB
    subgraph Access[接入与触发]
        Chat[WebChat / IM 私聊与群聊]
        Desk[工作台 / API / 业务应用]
        Event[定时 / Webhook / 系统事件]
    end
    subgraph Service[Agent Service 逻辑能力：复用现有所有者]
        Admit[身份映射、授权、持久受理]
        Route[执行路由、委派、控制、等待与对账]
        Deliver[结果查询、交互与交付]
        Admit --> Route --> Deliver
    end
    Chat --> Admit
    Desk --> Admit
    Event --> Admit
    Route --> Personal
    Route --> Automation
    Route --> Workflow
    subgraph PersonalSandbox[持久个人 Sandbox]
        Personal[SkyBot / 员工原生 Agent]
        Personal --> Workspace[项目、文件、IDE 与终端]
    end
    subgraph TaskSandbox[任务 Sandbox：保留本地执行闭环]
        Workflow[Workflow Runner：任务编排层]
        Workflow --> Native[Stage 执行器：原生 ACP 会话]
        Native --> Local[文件、Git、Gate 与产物]
        Local --> Workflow
    end
    subgraph AutoSandbox[Automation Run Sandbox]
        Automation[Automation：编排层，持有图与触发]
        Automation --> AutoNode[节点执行器]
    end
    subgraph SharedGraph[两侧共用的图执行]
        GraphRun[engine.Run：依赖推进、并发准入、worker 回收]
    end
    Workflow -.-> GraphRun
    Automation -.-> GraphRun
    AutoNode --> Harness[服务端 Harness：RuntimeTool + 模型循环]
    AutoNode -.本期新增：员工节点.-> Personal
    Automation -.本期新增：Task 节点.-> Workflow
    Harness --> Tools[RuntimeTool 投影面：Connector / MCP / 长工具]
    Harness -.可选后续能力.-> Hands[独立 Sandbox 工具端]
    Route <--> State[各域执行 journal、命令与回执]
    Harness <--> Context[授权 Context / Memory / Knowledge]
    Personal <--> Context
    Deliver --> Chat
    Deliver --> Desk
```

图中的 Agent Service 是逻辑边界，不是新增常驻进程。首期沿用 Control Plane、Runner、Gateway、Provider 与既有数据库；没有独立调度、容量或隔离需求前不拆新部署。

图里有三处刻意的区分，它们对应三个不同层，不能压成两层：

- **编排层有两个**：Workflow Runner（任务域）与 Automation（自动化域），各自持有图、触发、journal 与准入。它们是同级而不是上下级。
- **图执行只有一份**：两者都调 `engine.Run`，差别只在 `Policy`（§4.2）。
- **服务端 Harness 不是第三个编排器**：单方法 `Runtime` 只做一次模型-工具循环，它是**节点执行器**的候选，不持有图。

所以“Automation 与 Harness 合并”这个说法混淆了层级：Automation 是编排层，Harness 是执行器。真正可合并的是**节点执行器**（Automation 节点改用 `Runtime`，不再起 CLI），不是把编排层塞进 `Runtime`。首期仍没有“Workflow 协调器调用服务端 Harness”的路径——Automation 节点换执行器是另一件事，不等于 Task 的 Stage 也搬过去。执行前的需求规划与执行期间的 DAG 推进分别处理。

各层职责：

- 接入层只规范化来源、身份、受众与命令，不持有执行状态机。IM 仍是原消息、群和话题的权威。
- 产品层拥有“该做什么”和业务完成条件；SkyBot、员工协作、Projects、研发 Task、Automation 保持各自用例。
- 共同执行能力负责小而稳定的受理回执、引用、路由、幂等控制、等待和交付机制，不能反向依赖整个 Chat Application。
- 执行器负责“怎样执行”，保留真实事件、原生会话、Attempt、进程与恢复语义。执行器可以替换，编排层不因执行器替换而变化。
- 工具层是单一投影面：所有执行器通过同一 `RuntimeTool` 接口拿到工具，平台绑定参数由服务端注入；授权由持有该执行的域逐调用复验，不放在工具协议里（§7.4）。
- 状态和资源各有权威，跨域读取通过端口；索引、看板与遥测只作投影。

### 4.2 哪一层该统一：编排、节点契约、节点执行器

“Automation 和服务端 Harness 能不能合成一个”这个问题的答案是**不能合成一个，但能少一层重复**。前提是先把三件被混在一起的事分开：

| 层 | 回答什么 | 现状 | 本期判断 |
| --- | --- | --- | --- |
| **图执行** | 谁依赖谁、能并发几个、何时解锁下一轮 | 已统一：`engine.Run`（`execution/engine/engine.go:53`）同时被 `dag/runner.go:1167` 与 `automation/engine.go:66` 调用 | **不动。** 唯一真正共用的地方，换掉是负收益 |
| **节点契约** | 一次节点要什么输入、产出什么 schema、超时重试、要不要审批、哪个模型、哪些能力、产物放哪 | 两套：`dag.Stage`（19 个字段，含 Git/Gate/产物契约）与 `automation.Node`（提示词 + 输出字段 + 能力引用） | **该收敛。** 两者回答的是同一组问题，只是字段集不同 |
| **节点执行器** | 这一次节点在什么进程里、用什么 loop 跑 | 三套：Task Stage 走原生 ACP 会话；Automation 节点走 ACP 一次性 prompt；Chat/Planner 走 `agentruntime.Runtime` | **按需分化，但可以少一套** |

**图执行已经统一，这是重要事实。** 调度语义（依赖判定、并发准入、`Blocked` 传播、worker 回收、`BatchBarrier`）只有一份实现；Task 与 Automation 的差别在 `Policy`：Task 传 `Parallelism: len(schedule), BatchBarrier: true`（保留目录与审批的整批边界），Automation 传 `Parallelism: 4`。这正是“DAG 编排一样、只是节点执行不一样”在代码里的真实形态。

**不要用 eino compose 替换它。** `eino v0.9.15` 已在 control-plane 依赖中，但全仓 `eino/compose` 零引用——只用了 `eino/schema`、`eino/components/model`、`eino/callbacks`，即当模型客户端用。eino 的图是 channel + stream 的值传递模型，为“任意组件拼装”服务；本方案的图需要的是冻结 journal、`Fence`、Attempt 与 unknown 语义。换成它要重新证明 `BatchBarrier`、`Blocked` 传播与恢复边界，收益是零。

**把调度内核交给 compose 也不成立。** 这个想法看起来可行（“核心调度用 eino，节点内部自己写”在职责划分上是对的），但 `engine.Run`（158 行）与 compose 的语义有三处对不上：

| 现状能力 | compose 侧的事实 | 替换后果 |
| --- | --- | --- |
| `Policy.Parallelism` 并发准入（Task 传冻结图规模，Automation 传 `min(Parallelism,16)`，默认 4） | `compose/` 与 `adk/` 中 `maxconcurrent`/`withconcurrent`/`semaphore` 零命中，节点就绪即派发，无并发上限 | 只能在节点内加信号量，而 `Start(ids)` 在派发前已写 `StageRunning`，排队节点会被记成运行中 |
| `Complete(results []T)` 整批提交，守住“同批不得有两次 rework / 两次审批” | 完成回调逐节点（`callbacks.OnEnd`），没有“本 super-step 结束”时点 | 两条不变量要外移到自写的批次收集器，且批次边界不可观测 |
| `Policy.BatchBarrier` 等齐当前全部 worker 再提交 | `WithEagerExecutionDisabled` 只是退回 super-step，不等齐在飞 worker | 目录与审批边界失效 |

另外 compose 真正的价值是编译期边类型检查（`AddEdge` 在 `Compile` 校验上下游类型），而本方案的载荷是 `map[string]any` 与目录产物、边是 `Edge{Source, Target string}` 按名字连接，放进 compose 只能是 `Graph[any, any]`——付了 `Compile` 成本，拿不到任何检查。估算替换需约 150 行适配去换 158 行实现，且 `agent-runner/go.mod` 目前**没有任何 cloudwego 依赖**，引入即把 pre-1.0 库放进调度内核。

**结论：保留接缝，不现在替换。** `engine.Run` 是五参数函数、调用点只有两处、`engine_test.go` 已钉住契约，真要换时换的是实现而非上层。触发重估的条件是明确的三个：需要条件边（`Edge` 目前无分支能力）、需要子图嵌套或扇入字段映射、需要循环步数上限。在那之前更划算的是把 `Policy`/`Hooks` 扩成能表达条件边——那是加法，不是替换。

**eino 的取用要分三类，不是“基于 eino 重建 harness”。** 分界线是**拿它的零件，还是在它的骨架上盖房子**——两者对 Fusion 的含义完全不同。现状只用了最外面一层；真正的 harness 资产在 `eino/adk` 与 `adk/middlewares`（随 `eino v0.9.15` 已进入依赖，一行未用）。

| 类别 | eino 层 | 判断 | 依据 |
| --- | --- | --- | --- |
| **一、直接接进来**（拿零件） | `adk/middlewares`：summarization、reduction、filesystem、skill、agentsmd、plantask | **该借，而当前是真空**。状态：**候选，未验证** | 六者合计约 7000 行，均声明支持 `*schema.AgenticMessage`。Fusion 对应能力为零：无压缩实现（`History` 由调用方给，`validRequest` 超 512 KiB 直接拒绝）、大工具结果直接 `ErrToolOutputTooLarge`、SKILL.md 不解析（交给各家 CLI）、AGENTS.md 靠往文件写 |
| **二、保持现状**（继续用） | `schema` + `components/model` + eino-ext 适配器 | 不动。这是**当前唯一在用且真有价值**的一层 | 全仓仅 5 个文件 import eino（排除 worktree），合计 3340 行，其中触碰 eino 符号的只有 187 行，其余是模型循环、错误分类、presentation、用量归集、planner policy。实际收益三项：`schema.AgenticMessage` 归一两家协议的 content block；`agenticopenai`/`claude` 的 SSE 分片与 tool call 拼装；`ConcatMessages` 合并流式 chunk。逐项测算与两项代价见 §4.2.1 |
| **三、不接，走自己的路** | `adk` 的 ReAct 循环 | 不接 | `chatmodel.go:1103` 对 `*schema.AgenticMessage` 走 single-shot（注释为“agentic models handle tool calling internally”），同处注明 agentic 路径不支持取消监控与流式重试。Fusion 正是 AgenticMessage 协议，工具循环自己在外层跑，因为它要逐调用授权复验、planner policy、预算与 observer——这些不在 adk 的循环里 |
| **四、不接，走自己的路** | `compose` 图与 checkpoint | 不接 | 上一段已述；checkpoint 面向图内恢复，不是跨进程持久 journal |

一句话概括：**模型层与 harness 中间件基于 eino 扩展，编排层不基于 eino。** 若把“基于 eino”理解为“整个 harness 建在 eino 上”，就会把 `engine.Run` 与自写的工具循环一起交出，那不是本节结论。

**第一类的前置验证，不能跳过。** middlewares 的服务对象是 `ChatModelAgent`，而 Fusion 的循环不在 adk 上。复用有两条路：在 `agentruntime` 里按 adk 的 handler 形状直接调用这些中间件的导出函数，或先给 `agentruntime` 的循环加 handler 插点。两条都比“加一个 import”重，所以本期只写为候选（§17）。验证方式是拿 `summarization` 压一次最小样本：

- 通过：其余五项才有讨论价值，按收益排序逐步接入。
- 不通过：该线整体放弃，中间件继续自写。硬接的代价是给 `agentruntime` 加一层为迁就 adk 而存在的抽象，比自写更贵。

**框架选项为何只剩 eino。** 选型不对称：agentscope 的 Go 版仍停留在其仓库讨论提案（#1338），第三方移植 `alanfokco/agentscope-go` 非官方且久未更新，不构成可依赖候选。eino 侧的内核形态是完整的——泛型贯穿（143 处参数化声明）、流式一等公民、`checkpoint`/`interrupt`/`resume` 齐备、`TypedChatModelAgentMiddleware` 提供五类 hook。代价同样真实：**pre-1.0**，v0.9.15 中已有 13 处 `Deprecated:` 与状态结构版本迁移（`stateV080`、`MigrateCheckpointState`），minor 版本可破坏 API。因此 eino 版本升级应作为需要显式评审的依赖变更（§4.6），不随 `go get -u` 漂移。

**可逆性来自合同边界，不来自框架内核。** `agentruntime` 根包当前 eino 引用数为 0（`runtime.go` 只有单方法 `Runtime` 与 provider 中立的 `RuntimeRequest`/`RuntimeResult`），框架类型没有外泄到 Chat、Planner、Automation。换框架的代价因此被限制在 `agentruntime/eino/` 这一个包。**这是一条必须守住的纪律，不是既成事实**：一旦 eino 类型穿过 `Runtime`，上面第一、三类的判断都失去可反悔的余地。

**节点执行器可以少一套：Automation 节点不必起 coding CLI。** 现状 `AutomationExecutor`（`driver/acp/automation.go:83-106`）为每个节点 `exec.Command` 拉起 ACP adapter，并专门准备 CLI 的 HOME（`PI_CODING_AGENT_DIR` 等），配套还有 `automation_packages.go`、`automation_install.go`、`automation_cache.go` 共约 830 行安装/缓存逻辑。而节点实际只做一件事：渲染提示词、发一次 `Prompt`、要求 `StopReasonEndTurn`、把回复解析成 JSON（`automation_session.go:202-216`）。`automation.Node` **没有工具字段**——`Skills`/`MCPs` 已停用，只剩 `Capabilities` 让 CLI 自己发现。这与“Automation 是跑任务的，不是编码 Agent”的定位不一致。

改用 `agentruntime.Runtime` 能在同一层拿到：单方法 `Run`（`runtime.go:18`）、`RuntimeTool` 投影、`RuntimeBudget`、`RuntimeObserver` 用量上报、`StructuredOutput` 约束——正好覆盖节点现在手写的解析与用量逻辑。

| 替换成立的条件 | 现状 |
| --- | --- |
| `agentruntime` 能被 runner 引用 | **不成立。** 它在 `components/control-plane/internal/`，agent-runner 与之零交叉引用；需先下沉到 `libraries`。它只依赖 `model` 与 `llm-pricing`，是干净抽取 |
| 节点不需要原生会话 | 成立。节点每次新建会话，不 `session/load`、不切模型、不跑 plan——与 Task Stage 不同 |
| 仍需要沙箱 | **成立，不能因此取消。** 节点要装 Skill 包、跑 CLI 工具、读写产物（`automation_files.go` 的 `prepareFiles`/`collectFiles`）；[Managed Agents 与标准 E2B 沙箱架构](/technical/adr/managed-agents-e2b-architecture.md) 中的 Run 级隔离与零信任凭据边界不变 |
| 不引入第二个框架 | 成立。`agentruntime` 已有，不新增 agentscope-go 一类依赖 |

**Task 的 Stage 不适用同一替换。** 它需要 `session/load` 续接、运行中切模型、plan 交互、文件与 Git 边界，这些依赖原生 ACP 会话状态，`RuntimeRequest` 表达不了。把节点契约抽出来共用，不等于把执行器也统一——**共用的终点是“同一个节点接口”，不是“同一个进程模型”**。

**结论。** 三个编排概念现状是对的，不必合并：Workflow Runner 与 Automation 都是编排层，服务端 Harness 是一次循环的执行器。需要做的是两件收敛：节点契约抽成一份（含本期新增的 Employee 与 Task 节点），Automation 节点执行器从“起 CLI”改为“调 `Runtime`”。后者需要先把 `agentruntime` 下沉，属于独立工程，列入§17。

#### 4.2.1 “保持现状”这一类的逐项测算

**规模。** 全仓（排除 worktree）只有 5 个非测试文件 import `cloudwego/eino`，合计 3340 行。其中真正触碰 eino 符号的只有 187 行：

| 文件 | 行数 | 触碰 eino 符号的行 |
| --- | --- | --- |
| `internal/agentruntime/eino/openai_responses.go` | 970 | 38 |
| `internal/agentruntime/eino/chat_models.go` | 327 | 17 |
| `third_party/eino-claude/claude.go` | 1677 | 94 |
| `third_party/eino-claude/message_extra.go` | 251 | 20 |
| `third_party/eino-claude/option.go` | 115 | 18 |
| **合计** | **3340** | **187** |

统计口径：去掉整行注释后匹配 `(schema|model|callbacks|components)\.[A-Z]`。其余约 94% 是模型循环、错误分类、presentation、用量归集与 planner policy——换成任何框架都得自己写。所以“用 eino”在 Fusion 里的实际重量是 **187 行胶水**，不是 3340 行。

**换来的三件事，逐项对账：**

| 收益 | 对应代码 | 自己写的代价 |
| --- | --- | --- |
| 两家协议的 content block 归一 | `schema.AgenticMessage` 加 `message_extra.go`（251 行：Anthropic 特有字段与 tool result 的转换） | 自建等价的中立消息模型，并维护两种协议的双向映射 |
| SSE 分片与 tool call 拼装 | eino-ext `agenticopenai` 核心 5909 行、`claude` 核心 2081 行（均不含 examples） | 两家协议里最容易出错的部分：分片边界、`input_json_delta` 拼接、并行 tool call 的索引对齐 |
| 流式 chunk 合并 | `schema.ConcatMessages`（`chat_models.go:238`）、`schema.ConcatAgenticMessages`（`openai_responses.go:907`） | 自写要处理 tool call 累加、usage 归并、空 delta |

三项都不是“用 eino 才有的好处”，而是“这两件事不值得自己再写一遍”。保持现状的理由不是架构偏好，是 **187 行胶水换约 8000 行协议适配**。

**代价一：fork 删不掉。** `third_party/eino-claude` 与上游 `claude@v0.1.25` 的唯一源码差异是 `claude.go:446` 起三行：上游在流式 goroutine 内写外层命名返回值 `err`（`message, err = schema.ConcatMessages(...)`），fork 改为局部 `concatErr`。这是竞态修复，不是风格偏好。**上游 `v0.1.26` 与 `v0.1.26-0.20260909094858-6fe16d48b736` 都仍是原写法**，所以 fork 现在无法删除；`FUSION-PATCH.md` 的删除条件（“当上游正式版本包含相同修复”）继续有效，升级 eino-ext 时必须逐版复核这一处，不能直接 `go get`。

**代价二：callbacks 在空注册表上仍然构造参数。** 全仓没有注册任何 callback handler——`callbacks.Append*`/`Init`/`NewHandler*` 在 fork 之外零命中；搜到的 `callbacks.Add` 是测试里的 `sync.WaitGroup` 字段，同名不同物。eino 的 `internal/callbacks.On` 在无 manager 时会短路（`inject.go:74`：`managerFromCtx` 返回 false 即原样返回），所以**没有 handler 分发**。但参数在进入 `On` 之前就已求值：`claude.go:371`/`:400` 每次 `Generate`/`Stream` 新建一个 `*model.CallbackInput`（内含 `getConfig()` 再分配一个 `*model.Config`），`:455`/`:468` 在流式循环里**每个 chunk** 新建一个 `*model.CallbackOutput`（带 usage 时再加 `TokenUsage` 与两个嵌套 detail 结构）。这些对象全部被丢弃。`IsCallbacksEnabled()` 恒为 `true`（`:1053`）也无济于事——它的消费方是框架在装配组件时，不影响组件内部这 8 处无条件调用。

**判定：接受，不改。** 单次分配在百纳秒量级，相对一次模型往返可忽略；改它要动 fork 的 8 个调用点，上游每次升级都要重打一遍补丁——用维护成本换不可测量的收益。记录在案是为了下次看到 `callbacks.*` 时知道这是有意保留的空转，而不是漏了 handler 注册。

**顺带一项低风险收紧（可选，不改行为）。** `chatSession.model`（`chat_models.go:24`）与 `streamChatMessage` 的参数（`:211`）声明为 `model.ChatModel`，这是 eino 中已 `Deprecated` 的接口，保留它只为携带 `BindTools`；而全仓没有任何 `BindTools` 调用（工具通过 `model.WithTools` 选项传入，`openai_responses.go:716`）。改成 `model.BaseChatModel`（只有 `Generate`/`Stream`）是纯类型收紧，编译期即可验证，不需要行为测试。这不是“为了用 eino 而改”，是不让已废弃接口留在新代码的签名里。

**可逆性的落点。** 上述三项收益与两项代价都锁在 `agentruntime/eino/` 与 `third_party/eino-claude/` 内；`agentruntime` 根包的 `Runtime` 方法签名不出现任何 eino 类型。§4.6 的门禁把这条写成可执行检查，§4.2 的三类判断才有“以后可以反悔”的余地。

### 4.3 三条必须收敛的共同能力

S4、S7、S9 要求“一件工作横跨多个执行实体”。这只有在三类机制各收敛成一份时才成立——不是设计偏好，是产品能力的前置条件。

| 共同能力 | 它解决什么 | 现状：已经分散实现的地方 | 收敛后新增执行类型的接法 |
| --- | --- | --- | --- |
| 执行引用与权威查询 | 给定任意入口的任意 ID，能定位到“这是哪一次执行、它属于谁、现在什么状态” | 没有共同的执行身份类型：`bot/collaborationrun.ExecutionRef`、`channel/bot.Execution`、`execution/runner/port.Execution`、`channel/roleworker.ExecutionRecord`、`bot/collaboration/managedruntime.Execution`、`contracts/agentconversation.TurnExecution`、`bot/collaborationrun.ThreadExecution`、`bot/collaborationrun.DispatchExecution`、`bot/chat.ModelExecution`、`memory/employeelearning.formationExecution`、`knowledge.qualityExecution` 等各成一类。更直接的是 `ExecutionTarget` 有三份独立定义（`bot/collaboration`、`bot/collaborationrun`、`bot/task/contract`），同名不同构 | 实现 `ExecutionRef` + `Query`/`ReadEvents` 端口，不改各自内部状态机 |
| 持久受理与幂等回执 | 请求发出后进程崩溃，不重复执行、不丢执行 | outbox 概念在 `channel/conversation`、`bot/chat`、`bot/collaborationrun`、`bot/task/orchestration`、`channel/rolebot`、`channel/groupchat`、`memory/personal` 等约 10 个包各有实现；`reconcile` 逻辑分布在 16 个生产包中 | 复用同一 `Receipt` 合同（§7.2），写自己的权威库，不共用表 |
| 等待与唤醒 | 长任务、外部事件、人工回答能挂起再继续 | `agents/waits.go`（按 `<run>:<node>` 的审批等待，状态 open/approved/rejected/closed）与 `collaborationrun` 的 `ExecutionPhase{absent,running,waiting_input,terminal}` 是两套语义；Automation 调度器 `PendingRuns` 只看 queued/running/canceling，不看 waiting | 等待项统一按“父执行 + 子调用键 + 预期代次 + 结果消费版本”表达；唤醒路径复用各域既有扫描 |

**收敛的边界要说清：** 收敛的是*契约和机制*，不是*表和事务*。各域仍写自己的库、自己的迁移、自己的扫描周期。共用层只提供类型、端口和最薄的一层实现，谁是权威、谁能推进状态不变。这条边界是为了避免“统一”变成新的单点：`Projects` 的派发之所以不能改写成直接 `SubmitTurn`，就是因为它带着 operation revision、请求摘要与 CAS（§12.1），这些必须在原域内。

**为什么现在就要收敛。** 本期要新增的是两类外部执行节点（Employee 与 Task，§8.2）。如果按现状一件事重做一遍，就是再写两套 outbox、两个对账器、两套等待语义——而这两类节点在编排层其实是同一种动作（发起子执行、等待、按原键取回）。S9“一件工作跨入口可查”届时需要枚举所有类型写适配器，且每加一个就漏一个。收敛的收益不是抽象的“更优雅”，是**新执行类型的接入成本从“重写四件事”降到“实现三个端口”**。

### 4.4 可扩展的接法：新增执行类型的准入清单

以后每加一种执行类型（本期是 Employee 节点与 Task 节点两个），必须能回答下表。答不上来就不能进 P3 之后。

| 必须回答 | 落地形式 | 反例 |
| --- | --- | --- |
| 它的一次执行叫什么、属于谁 | 实现 `ExecutionRef`（kind / owner / workspace / id / 代次） | 另起一个 `XxxExecutionRef` 结构，无法被统一查询 |
| 它的权威在哪、谁能推进 | 单一 writer + `Fence`（§7.1、§12.3） | 两个进程都能改同一执行状态 |
| 它支持哪些执行能力 | 按§7.3 三态声明（supported / unsupported / unknown），unknown 永不被规划 | 默认假设支持恢复，运行期才失败 |
| 它的工具从哪来 | 走唯一 `RuntimeTool` 投影面（§7.4） | 为它新造一套工具注册与鉴权 |
| 它的授权由谁复验 | 由持有该执行的域逐调用复验，协议不带权限 | 把权限声明塞进调用参数 |
| 它的等待怎么表达 | 按§4.3 等待合同，绑定父执行与消费版本 | 用内存定时器或无限 `Blocked` |
| 它崩溃后怎么算 | unknown 持久化，不可重试的不重试（§12.3） | 重启后自动重放外部副作用 |

这份清单直接进入§15 P3 的验收出口。

### 4.5 为什么不做可插拔 SDK

平台不对外开放高代码构建（§3.6），这条产品决定决定了技术取舍：agentscope-java 一类框架里的大量抽象，是为“调用方未知”服务的；Fusion 的实现是唯一实现，那些抽象只会增加维护面而不带来收益。

| 为了未知第三方才需要 | Fusion 的做法 |
| --- | --- |
| 可插拔的会话存储/状态后端、多实现与版本协商 | 单一实现，内部格式，升版时一次性改写 |
| `saveIfVersion` 之类的乐观并发策略三选一 | 只留“冲突即拒绝” |
| 通用 Hook / Framework / Formatter 抽象 | 模型适配直接用 Eino 与现有 Adapter；图编排沿用 `engine.Run`；harness 中间件按 §4.2 的三类判断逐项取用 |
| 可插拔的 worker 宿主 | 已有 `RuntimeTool` 投影面，不建第二套 |

**但要区分两类复杂度，不能一起砍。** 上面砍掉的是“对外兼容的柔性”；崩溃、并发、重复调用下的正确性一条都不能少——用户不会因为“这是内部平台”就接受“点了按钮，不知道员工做没做、消息发没发出去”。因此：

- 砍：多实现、版本协商、可插拔策略、对外兼容承诺。
- 留：单一 writer fence、unknown 持久化、幂等键与回执、逐调用授权复验、能力三态声明。

一句话：**减抽象接口，不减状态不变量。**

### 4.6 复用不是靠自觉，要靠门禁

现状里这些机制之所以分散，不是因为没人想复用，而是因为**没有任何东西阻止再写一套**。所以复用要求必须变成可执行检查，否则本轮写完，下一轮又会各自再长出一套。

建议补的检查（并入 §15 P0a，属于只读基线工作）：

| 检查 | 形式 |
| --- | --- |
| 新增执行类型必须引用共同 `ExecutionRef` | 边界脚本检查新包是否在同一 `internal/` 下重复定义 `ExecutionRef`/`Execution` 结构 |
| 新增 outbox/对账不得另造合同 | 检查新包引入的 receipt 类型是否与§7.2 合同同名同构 |
| 执行域不得反向依赖 Chat 应用包 | 已有 `check-component-boundaries.sh` 规则，扩展覆盖新增包 |
| 能力声明不得缺省为“支持” | 检查新执行器的 `Recover` 实现是否显式覆盖三态 |
| 框架类型不得穿过 `agentruntime` 合同 | 检查 `agentruntime` 根包（非子包）不出现 `cloudwego/eino` 及其他框架引用；这是 §4.2 中所有 eino 取舍可反悔的前提 |
| 框架依赖版本变更须显式评审 | `eino` 系列为 pre-1.0，minor 可破坏 API；版本变更单独提出，不随 `go get -u` 漂移 |

这些检查运行成本低，但能把“各自为阵”从设计问题变成提交时就会被拦下的问题。

### 4.7 模型协议：三种协议都要能用，靠的是选择而不是 failover

评审要求“`messages` 与 `responses` 都能正常使用”。核对后**执行侧已经成立**，需要固化的是一条选择原则和一处边界，不是补功能。

**执行侧已支持三种协议。** `newProviderSession`（`agentruntime/eino/chat_models.go:101-112`）按协议分派：Responses 走 `agenticopenai`、ChatCompletions 走 `eino-ext/openai`、Messages 走 fork 的 `claude`，未知协议返回 `ErrInvalidRequest`。覆盖这三条路径的 `multiprotocol_test.go` 有 545 行、16 个测试函数，含 `TestRuntimeChatProtocolsPreserveHistoryStructuredOutputAndUsage`、`TestRuntimeChatProtocolsUseSingleGovernedToolLoop`、`TestRuntimeChatProtocolsAllowUnlimitedToolLoops` 等。本轮实跑 `go test ./internal/agentruntime/eino/ -run 'TestRuntimeChatProtocols|TestRuntimeZeroTimeout|TestChatProtocols' -count=1` → ok。

**“都能用”要落在选择上，不是让一个适配器同时跑两种。** 三个协议常量（`contracts/runner/v1/agent_runtime_catalog.go:14-16`）都 `Valid()`，但每个 CLI 适配器只声明它能吃的：

| 适配器 | 声明的模型协议 | 越界的后果 |
| --- | --- | --- |
| `pi` | Messages、Responses、ChatCompletions（三种全支持） | 无 |
| `codex` | 仅 Responses | `codexAdapter.Configure` 直接报错（`libraries/agentcli/builtin.go`） |
| `claude` | 仅 Messages | `claudeAdapter.Configure` 直接报错 |

所以“用一个支持 Messages 和 Responses 的模型驱动任意 CLI”本身不成立——**协议能力是模型侧的交集属性，运行时可行性是适配器侧的声明**，两者必须显式求交。这个约束已经由 `AgentRuntimeSupports` 承担，生产路径上共 14 个调用点（定义外不计内部调用）：`agentsession/sidecar.go:39`、`agentsession/configuration.go:49`、`agentsession/manager_run_input.go:80`、`contract/start.go:167`、`contract/execution_capabilities.go:39`、`driver/acp/driver.go:149`、`bot/chat/local_request_preparer.go:70`、`bot/chat/application.go:679`、`bot/chat/development_session.go:85`、`bot/task/orchestration/runner_v1.go:133,:436`、`bot/task/orchestration/execution_capabilities.go:94`、`workflow/dependencies.go:73`、`libraries/managedrole/contract.go:260`，覆盖 Chat、Agent Session、Task Stage、Workflow Stage 与成员执行。这是一条守得住的边界。

**选择在受理时完成，不在失败后切换。** `SelectAgentProtocol` 与 `SelectCLIProtocol`（`model/gateway/agent_protocol.go`）都在接受 Turn/Stage 前按能力求交，前者偏好 Messages > Responses > ChatCompletions，后者按适配器声明的顺序取交集。源码注释写明“不在调用失败后切换”。这是正确取舍：协议换路意味着换消息形状、换 tool call 拼装、换用量口径，运行期切换会把一次可控的拒绝变成难以复盘的静默降级。**新增任何执行类型都不得引入运行期协议回落。**

**一处真实边界：开发工作区的原生 CLI 桥只接受 Messages 与 Responses。** `sessionmodel/direct.go:23` 在 `Open` 里显式拒绝 `openai-chat-completions`，并有测试钉住（`direct_test.go` 把它列为必须被拒的非法配置）。这条路径服务的是 `ConversationTypeAgentSession`——用户开发机里的原生会话（`workspace/agent_session.go:46,106`、`agent_configuration.go:39`、`agent_conversations.go:117`），只会绑 codex/claude/pi 这三个原生 CLI，因此与上表的适配器声明一致：**纯 chat-completions 的模型不能作为开发会话的模型**，只能在平台 Chat 或成员执行中使用。这不是缺口，但需要让用户看到明确拒绝，而不是在原生会话启动后才失败。`ListAvailableModels` 已按 `modelLockForRuntime` 预过滤（`model_policy.go:44-47`），选择列表里不会出现跑不了的模型。

**一处重复：五份“provider → 协议”的缺失值兜底。** 当协议字段为空时，五处各自按 provider 名推断——`driver.go:836-841`、`contract/start.go:155-162`、`contract/execution_capabilities.go:31-38`、`bootstrap/workflow/main.go:305-314`、`task/orchestration/runner_v1.go:496-504`：provider 是 `anthropic` 就给 Messages，否则给 Responses。它们**都无法推断出 chat-completions**——这是安全的，因为把未知 provider 猜成 Responses 比猜成 ChatCompletions 更容易在真正不支持的适配器上落到一条明确报错的路径。但这五份是同一段逻辑的五次复制，属于 §4.3“各自为阵”的又一例：将来某处改了判定条件，其余四处不会跟着变。建议收敛成 `AgentRuntimeSupports` 所在包的单一函数，只在“协议为空”时使用，不动任何已声明协议的路径。这是纯重构，行为可逐条对比。

**本节要守的不变量：**

1. 三种协议在服务端 `Runtime` 都必须有实现，新增协议时三者同步——这是 `newProviderSession` 的 `default: ErrInvalidRequest` 保证的显式失败，不允许加一个"尽力而为"的分支。
2. 每个适配器的协议声明是唯一事实来源（`AgentRuntimeCatalog`），`AgentRuntimeSupports` 是唯一判定入口；任何执行类型都不得绕过它。
3. 协议在受理时冻结并持久化，运行期不切换；协议与适配器求交失败必须在受理阶段拒绝。
4. 模型侧协议 ∈ {messages, responses, chat-completions}，字段在 OpenAPI 与 `platform-config.yaml` 中已按三值枚举，新增协议要改三处：常量、目录、枚举。

## 5. 当前实现与缺口定位

以下为已读源码的实现证据，不表示功能已在目标部署验收。

| 证据 | 当前可复用基础 | 需要补齐的接缝 |
| --- | --- | --- |
| [Worker 装配](../../../components/control-plane/internal/bootstrap/application/assemble_collaboration.go) / newWorkspaceAgentWorkerConfig | 模型、记忆、知识、协作、Workflow、项目、Lark 与观测端口已装配（`WorkerConfig` 见 `internal/bot/chat/worker.go:47-84`） | 无会话执行消费这些能力时需自己的授权上下文，不能伪造聊天 Turn。该路径目前不存在，`WorkerConfig` 唯一消费者是 Workspace Agent Worker |
| [本轮能力组装](../../../components/control-plane/internal/bot/chat/local_native.go) / LocalCapabilities | 原生 Agent 已通过 MCP 使用已授权的平台能力；交互工具独立等待端点 | 保留当前会话和工具 fence，逐步提取可由其他业务消费的解析逻辑。三道 fence 都在 `:262-296`：`call.TurnID == run.TurnID`、会话内 `TurnRunning`、逐调用重解析 principal 并比对授权指纹 |
| [中立工具合同](../../../components/control-plane/internal/agentruntime/runtime_tool.go) / RuntimeTool | 业务工具已能投影给不同 Runtime；身份带版本、平台绑定参数不受模型控制、本地与远端来源互斥 | 工具定义不等于持久异步执行协议；普通工具 2 分钟上限、无持久调用 ID。见 §7.4 |
| [原生会话宿主](../../../components/agent-runner/internal/agentsession/manager.go) / start | 原生 CLI 启动、加载已有会话、权限与事件 | 增加服务层引用与能力声明，不逐轮重建原生会话 |
| [Projects 可靠派发](../../../components/control-plane/internal/bot/chat/project_thread_dispatch_reconcile.go) | 已有派发意图、Thread 创建与投递对账 | 复用 WorkItem/Thread 业务幂等，不再建一个全局工作目录 |
| [员工 WorkNode 转换](../../../components/control-plane/internal/bootstrap/application/employee_worknode.go) / profile、employeeEmbeddedSpec | 角色指令、模型、Skill/MCP 可转换为节点配置 | 这是配置复用；ConnectionRef 被拒绝，不是员工正式委派 |
| [持久协作协调](../../../components/control-plane/internal/bot/collaborationrun/reconciler.go) | 已有委派核对、取消、终态及 continuation 机制 | 新的 Automation 调用来源需要正式接入，不能冒充当前人类聊天 root |
| [独立自动化合同](../../../contracts/automation/v1/model.go) | Definition、Revision、Run、环境、审批、结果投递和跨 Run 状态 | 增加员工节点属于版本化扩展，不复用旧节点字段暗藏员工身份 |
| [Automation ACP 执行器](../../../components/agent-runner/internal/driver/acp/automation.go) / executeNode | 独立节点 ACP 会话、结构化输入输出与产物 | 保留配置执行；新增员工委派不能走配置复制路径 |
| [Run journal 外置](../../../components/control-plane/internal/agents/journal.go)、[恢复](../../../components/control-plane/internal/agents/sandbox_recovery.go) | waiting/终态保存后可在新 Sandbox 恢复；恢复要求代次相等并使用新实例 | 导出边界比"waiting/终态"更窄：`journal.go:28-49` 拒绝 `running`/`canceling` 且拒绝任何 `running` 的 Attempt；`journal_import.go:65-78` 导入端再拒一次；`RecoveryFor` 在存在 running/unknown/failed/canceled Attempt 时 `CanResume=false` |
| [共同 fence](../../../contracts/execution/run/v1/state.go)、[writer 管理](../../../components/agent-runner/internal/execution/state/journal.go) | `Fence{RunID, ExecutionGeneration, RuntimeGeneration, WriterEpoch}` 已有执行谱系、Sandbox 实例代次与 writer epoch，unknown 防重放 | 服务层关联复用这些值，不能宣称外部系统也遵守其 fence。注意"环境代次"指 `RuntimeGeneration`；`EnvironmentGeneration` 属 agentconversation 合约，与 run journal 无关 |
| [开发会话恢复](../../../components/agent-runner/internal/agentconversation/execution.go) / Recover | 历史和文件保留，在途执行中断后不重放危险 prompt | 能继续下一轮不等于恢复同一在途调用 |

Automation 定时/Webhook/投递以当前 [flow_trigger.go](../../../components/control-plane/internal/agents/flow_trigger.go)、[flowschedule](../../../components/control-plane/internal/agents/flowschedule/scheduler.go)、[run_delivery.go](../../../components/control-plane/internal/agents/run_delivery.go) 为核查入口。早期 Automation ADR 中“定时未实现”等历史描述不能覆盖当前代码；具体渠道、凭据与真实业务交付仍须逐项验收。

## 6. 现有 SkyBot 功能保留矩阵

| 能力 | 保留的实现与归属 | 新架构衔接方式 | 迁移必验行为 |
| --- | --- | --- | --- |
| 原生 Coding、文件与命令 | agentsession、原生 Adapter、持久 Sandbox | 作为完整 Native 执行器接入 | Agent 实际 cwd、文件工作台、diff 和命令结果一致 |
| 多轮历史、清理上下文 | agentconversation、原生 session binding | 保持原 ID 与清理边界 | 清理后不恢复旧上下文；重启不另起空历史 |
| 模型、thinking、plan 与审批模式 | 现有模型锁、配置和 Adapter 合同 | 受理时记录有效版本和运行能力 | 配置下一轮生效，不偷改在途轮次；不支持参数明确拒绝 |
| 消息队列、取消、运行干预 | 会话队列与现有控制入口 | 统一控制引用转交原所有者 | 同会话顺序、重复取消、实际停止与排队动作分开 |
| 计划、流式文本、工具事件、用量 | 既有事件协议与 Console/IM 投影 | 事件封装增加关联，保留原 payload | 计划不因后续排队轮次消失；输出与最终回执不重复 |
| 临时侧聊 | 现有 sidecar 独立上下文与清理 | 声明 ephemeral，不强制持久接单 | 关闭侧聊清理其执行，不污染主会话与长期记忆 |
| 个人 Projects、Thread、Kanban | Project/WorkItem/Thread/Review 原权威 | 关联员工和其他执行；复用派发对账 | 主草稿不丢、项目并行、子工作独立目录/版本、验收绑定交付 |
| IDE、终端、文件预览 | 项目目录与 IDE/terminal 生命周期 | 绑定 EnvironmentRef，沿用访问授权 | 同源文件、重连、未保存内容和活动进程边界 |
| Skill、MCP、知识与文档能力 | 能力 registry、固定包与知识领域 | 复用授权解析；无聊天来源用显式授权 scope | 工具实际可见可调用；群聊不带个人私有上下文 |
| 员工雇用、培养、经验与角色 | employee、role memory、learning 与资产版本 | 现状：`employeeWorkNode` 只做配置转换，`ConnectionRef` 非空即拒绝（`employee_worknode.go:131-134`，返回通用 `ErrNotReady`，无专用错误码）。拟新增：委派记录携带 EmployeeID 和角色锁 | 同角色不同员工经验隔离；配置复制不冒充员工 |
| 成员协作与原生 subagent | 进程内单次执行（详见下注） | 声明为独立执行类型，正式结果形成回执 | 成员交付能进入已存在主会话下一轮，不能只在 UI 可见 |
| CLI 运行时（agentcli） | 云 Sandbox 内的 agentcli 运行时，不是可与云 Sandbox 并列的独立执行形态 | 作为 Native 执行器的一个来源声明 | 不据此推断可跨环境迁移会话 |
| A2A 历史兼容 | 只保留历史已锁定 A2A 会话的兼容执行 | 不作为可扩展执行类型；新目录、接入与新推荐均已关闭（`agent-hub-managed-roles-only.md:29-36`） | 存量会话可继续，新建路径明确拒绝 |
| 研发 Workflow 创建、控制、审查 | 现有 TaskActionExecutor、规划、Gate 与 Artifact | 形成关联 TaskRef，不复制 Task 引擎 | 冻结输入/版本、提案幂等、Gate、PR/MR/发布授权边界 |
| 平台助手与页面诊断 | CP 既有助手和受控查询/表单 | 独立执行策略，不提升为个人开发会话 | 页面输入不是权限；无开发机权限时不能执行任意代码 |
| 企业 IM、材料输入、结果卡片 | connector/channel、来源与受众校验；结果投递已实现 pending/sent/failed 三态 outbox（`run_delivery.go`），但当前只有飞书一个渠道（outbox kind `flow.completed`） | 消息/附件引用、待办与交付关联 | 私群聊、话题、附件权限、回调鉴权、去重及具名结果；新增渠道前按真实入口逐项验收 |
| Lark 官方 CLI/Skill | 当前 Connector 权威、短租约与 CLI broker | 保留明确来源的现行实现，不扩散为所有厂商的通用 CLI 架构 | 供应商长期凭据不进入模型上下文、日志或节点配置 |
| 观测、审计、费用 | 现有 run/content/telemetry 与计费事实 | 多执行关联与用量归属，不重建第二账本 | 主子执行费用不重复累计；Token 总量不冒充上下文窗口 |

矩阵是必须保留的范围与检查目标，不是"全部当前已通过"。原生 subagent、A2A、附件及供应商特性按当前端到端证据声明；新增架构不扩大原 Adapter 的能力承诺。

成员执行的具体边界见 `agent-runner/internal/execution/managed/member_execution.go`：JSON 账本防重、10 分钟上限、崩溃标 `exit is unconfirmed` 且不重放，`agentconversation/member_reconcile.go` 每秒对账。因此成员执行是**进程内单次执行**，不是可持久等待、可跨 Runner 恢复的协作机制，不能当作本方案的基础。

## 7. 核心数据与状态权威

### 7.1 权威分工

| 数据 | 权威 | 共同层保存什么 |
| --- | --- | --- |
| 用户、员工实例、角色 release、授权 | 现有 identity/employee/asset/connector | 稳定引用、角色版本、授权依据与策略版本 |
| IM 原消息、群、话题和成员 | 供应商及现有 channel 映射 | 来源 ID、执行必要投影、受众/投递绑定，不复制聊天产品 |
| Conversation/Turn、原生会话 | 当前选定的 conversation repository、Runner 原生会话 | 后端引用及事件游标；不另存一份可变会话真相 |
| Projects 工作与验收 | WorkItem、Thread、Delivery、Review | 原对象引用、因果和父子关系 |
| 研发 Task | Task 领域与 Runner Task journal | TaskRef、权威状态读取，不替代 Gate/Artifact 合同 |
| Automation Run | agents 控制面受理、Runner 执行 journal 与既有对账 | 原 Run 引用、异步节点绑定和投递状态 |
| 员工委派 | 现有 collaboration/managed execution 与其持久协调 | Delegation/Invocation 引用、调用方、结果去向 |
| Context | 各会话/执行的历史、摘要、参考材料和版本 | 授权引用与所需快照；不是全员共用可变消息列表 |
| Memory / Knowledge | 现有文件记忆权威及知识服务 | 范围、来源、版本与引用；不当作执行恢复日志 |
| 工作文件与交付产物 | PVC/工作目录及既有产物存储 | 文件绑定；已交付产物另有摘要、版本、权限和保留策略 |

共同层沿用现有 execution 分层，首先实现对已有对象的引用、查询与控制 Adapter。只有实际跨域命令缺少持久落点时才增加记录；不存在一张与 Turn/Task/Run 同时更新的全局业务状态表。

### 7.2 建议的引用与请求合同

以下为逻辑字段，具体 Go/Proto/OpenAPI 在实施阶段按消费方最小接口确定。

```text
ExecutionRef = {
  kind: chat_turn | project_thread | employee_invocation | workflow_task | automation_run,
  ownerId, workspaceId, id,
  backendRef, attemptRef?, executionGeneration?, runtimeGeneration?
}

// Invocation 是“编排层发起一次子执行并等待结果”的统一形状。
// Automation 委派员工与 Automation 创建 Task 都是它的实例，不各造一套。
Invocation = {
  requestId, sourceRef, businessIdempotencyKey,
  callerRef,
  // targetKind 决定 targetRef 的语义：
  //   employee  → EmployeeID + roleReleaseRef（走员工运行时，解析经验与授权）
  //   task      → FlowID/Revision + Task 创建参数（走 Task 域，环境由 Task 自己决定）
  targetKind: employee | task,
  targetRef, roleReleaseRef?,
  scope: { workspaceRef, projectRef?, audienceRef?, resourceRefs },
  inputRefs, objective, expectedOutput, acceptanceRef?,
  parentExecutionRef?, environmentBinding?,
  authorityRef, policyVersion, deadline?, budgetRef?,
  resultTarget
}
```

`targetKind` 是这张合同能同时覆盖 S7 与 S7′ 的关键。两条链路在编排层的语义完全相同——固定子执行目标、冻结输入、派发、等待、按原键取回结果、校验后推进——差别只在于子执行由谁拥有、环境从哪里来：

| | `targetKind: employee`（S7） | `targetKind: task`（S7′） |
| --- | --- | --- |
| 子执行权威 | 协作域（Delegation/Invocation） | Task 域 |
| 环境 | 员工自己的持久个人环境 | Task 创建时按 `ExecutionTarget` 决定，不继承父 Run |
| 继承父 Run 的 `RunEnvironment` | 否 | 否。环境清单只能由控制面在派发时解析并冻结 |
| 结果形状 | 员工交付文本/产物 + 角色版本 | Task 状态、Gate、产物引用 |
| 首期状态 | 新增 | 新增（现状 Automation 只有一种节点执行类型） |

**`environmentBinding` 只能引用，不能传递快照。** Automation 的环境语义（`RunEnvironment{EnvironmentID, Revision, Capabilities}`）属于 Automation Run 自己；把它塞进子调用会让子执行获得未授权的环境能力，且违反“Runner 不自行读取 Environment”的既定边界。

受理回执与两者正交：

```text
Receipt = {
  requestId, acceptedExecutionRef?,
  admission: accepted | rejected | unknown,
  reasonCode?, revision, queryRef
}
```

请求方不能伪造 owner、目标员工、授权依据或执行代次；服务端解析并冻结。不适用的代次保持缺失，不用 0 填充为“已验证”；writer epoch 属于执行器内部提交 fence，不能被调用方随请求指定。

requestId 定位一次请求；来源事件键用于供应商重投去重；businessIdempotencyKey 标识同一业务命令；ExecutionRef 负责关联。这四者不互相替代。跨入口只有明确且可信的关联才复用执行，文本相同不能自动合并；用户明确“再做一次”生成新业务命令。

admission=accepted 表示权威已持久受理，不表示进程启动、工具成功或业务验收通过。超时可能已受理时返回 unknown 或保留 pending 对账，不能给同一工作换新键再次派发。

共同控制语义包括 Query、ReadEvents(cursor)、Cancel、RespondInteraction、Continue；具体端口可以按消费方拆分，不要求所有执行器实现同一个大接口。Continue 必须给出原执行、预期 revision/代次、原因与恢复策略；不支持时返回明确理由。

### 7.3 执行能力声明

| 能力项 | 声明方式 |
| --- | --- |
| 原生会话继续 | 同运行时、有效 session binding、工作目录与模型兼容条件 |
| 节点边界恢复 | 有兼容 journal、无未知在途副作用、可取得新执行权 |
| 长工具挂起 | 明确支持的工具有 durable execution ID、查询/取消及持久结果 |
| 活动执行迁移 | 默认不支持；必须另有进程/工具状态转移与退出证明 |
| steer / 队列 / 停止后继续 | 分别声明，不以存在 SendMessage 就推断支持 steer |
| 临时侧聊 | 可独立取消和清理；不持久化为长期工作或记忆 |

同一员工有多个并发执行时，执行权按具体可变执行上下文取得，不对 EmployeeID 加全局推理锁。共享文件与记忆提交有自己的并发策略。

### 7.4 统一工具协议与授权路由

原文图里的"④ 统一工具协议与授权路由"在 Fusion **已经存在**，只是没有作为一层单独写出来。本节确认它是什么、边界在哪，以及新增执行类型时必须守住的约束。

**这一层就是 `RuntimeTool`。** `RuntimeTool`/`RuntimeToolDefinition`（`agentruntime/runtime_tool.go:40-96`）是 Runtime adapter 唯一消费的工具接口；本地平台工具与远端 stream 回调都投影成同一个结构。`ResolveRuntimeTools`（`:160-186`）统一校验，并且**拒绝同时提供本地 `AdditionalTools` 与远端 `ToolDefinitions`/`ToolExecutor`**——一个执行只能选一种来源。

三条已经成立的原则，新增执行类型不得破坏：

| 原则 | 实现 | 破坏后的后果 |
| --- | --- | --- |
| 工具身份带版本 | `ProviderName()` = `Name__Version`（`:54-59`） | 模型可见名与实现脱钩，历史执行无法按版本复现或拒绝 |
| 平台绑定参数不可由模型选择 | `BindArguments`（`:105-133`）注入不可变 `WorkspaceID`，模型回传不同值即拒绝；`DeclaresPlatformBoundInput`（`:234-247`）在注册时拒绝声明 `workspaceId`/`userId`/`workspaceRole`/`platformRole` 的 schema | 模型可通过参数跨 Workspace/跨身份调用 |
| 注册即约束 | `validRuntimeToolDefinition`（`:222-231`）限定 kind、name/version 格式、描述长度、超时、输出上限、schema 大小 | 半成品工具进入模型可见列表 |

**MCP 是投影，不是第二套协议。** `platformmcp` 为单个已授权 Turn 建 turn-local MCP server，只接收已授权的 `RuntimeTool` 投影，不持有数据库、Kubernetes、凭据或 OpenAPI 句柄（`platformmcp/session.go:1-5`、`:61-105`）。只读标记来自平台注册的 `ReadOnlyTools`，**不采信远端 MCP annotations**（`agentsession/mcp_readonly.go:10-29`、`pi-acp/src/mcp.ts:88-97`），且只对 `fusion-platform` 生效。这是有意的：注释是工具自己的声明，不能当作平台授权。

**不要为授权扩展这个协议。** `RuntimeToolCall` 只有 `TurnID`、`WorkspaceID`、`Name`、`Arguments`、`SourceCallID`（`:61-67`），没有 principal、授权策略或授权快照字段。授权由 executor 侧逐调用复验（§14 的 Turn fence）。这是正确设计：协议只传"在什么执行语境下调什么工具"，不传"这个主体被允许做什么"。一旦协议能携带授权声明，就成了可自报权限。员工节点要做的是提供一个与 Turn 同构、可查询状态的执行实体，让 executor 的 fence 能指向它，而不是给协议加字段。

**三处真实缺口**，都会限制员工节点的能力，且都不是配置问题：

| 缺口 | 现状 | 影响 |
| --- | --- | --- |
| 普通工具 2 分钟上限 | `maxRuntimeToolTimeout = 2 * time.Minute`（`:22`）；唯一豁免是 `Interaction == user_question` 放宽到 1 小时（`:228`） | Automation Run 的 `TimeoutMinutes` 上限 1440 分钟，但节点内的单个工具调用 2 分钟即断。员工节点内的构建、批量检索这类长任务无法在工具层等待，§7.3 的"长工具挂起"目前是零支持 |
| 平台工具没有持久调用记录 | `SourceCallID` 是唯一的逐调用关联，但只被两个工具用于幂等去重（`user_question_tool.go:85-88`、`project_thread_tools.go:132-135` 的 digest），其余工具不落记录 | 调用中断后没有可查询的"工具执行 ID"。§12.3 的"按原工具执行 ID 查询/取消"只对声明支持该协议的工具成立，当前没有工具声明。工具级恢复若要做，是新增持久合同 |
| 交互豁免只认一种形状 | `fusion.io/interaction` 只接受 `kind=user_question` + `waitPolicy=bounded`，1～3600 秒，runner 另加 5 秒余量（`mcp.ts:9-19`） | 不能借它表达"任意长等待"；新增等待形状必须显式设计，不能塞进现有元数据 |

**Fusion 这一层没有 Hands 分支。** 原文的 ④ 把工具意图路由到本地/云端/内网三种 Hands。Fusion 遵守[云 Sandbox 唯一执行模式](/technical/adr/cloud-sandbox-only-execution.md)，工具要么在 CP 进程内执行，要么投影给云 Sandbox 内的 Runner/MCP。所以本层在 Fusion 的正确职责是"同一投影面 + 执行端按能力声明选择"，不是跨设备路由；新增内网 Hands 需另立范围与授权设计（§2）。

**对员工节点的具体要求（并入 §15 P3 验收）：**

- 员工执行中的平台工具调用必须选定**一条**投影路径。建议统一走 MCP 投影，与 Agent Bot 一致，从而复用现有授权 fence 与只读声明；不要另建第二套工具注册。
- 员工执行实体替代 `TurnID` 后，executor 的逐调用检查（当前是 `call.TurnID == run.TurnID` 加 principal 指纹比对）换成等价的"执行会话仍活动且未撤销 + 主体授权未变"，语义不变。
- 执行终态、取消或撤权后，已投影的工具必须立即不可调用，不依赖模型不再发起调用。

## 8. 员工、配置节点与自动化的衔接

### 8.1 编排层发起的三种节点语义

Automation 的节点有三种语义，必须分开定义，不能靠一个字段的取值暗示区别。

| 节点语义 | 身份与上下文 | 授权与经验 | 环境 |
| --- | --- | --- | --- |
| 按角色/节点配置运行（现状） | 固定 release/模型/能力的新执行，保留现有节点 | 只使用节点获准资源；不继承某位员工私有经验、连接或身份 | 父 Run 的 `RunEnvironment` |
| 正式委派 Employee（本期新增） | 固定 EmployeeID、角色版本、任务输入和受众，独立执行上下文 | 经员工运行时解析适用经验与本次有效授权，结果归该员工的实际贡献 | 员工自己的持久环境，不继承父 Run |
| 创建 Task（本期新增） | 新建一次 Task，携带 Flow 版本与创建参数 | 走 Task 域既有创建与 Gate 语义 | Task 自己的 `ExecutionTarget`，不继承父 Run |

三者在编排层的派发-等待-取回形状相同（§7.2 的 `Invocation`），差别在上表后三列。这决定了技术实现可以共用一套等待与回执机制，而不必为每种节点重写一遍。

现有 employeeWorkNode 转换继续作为“配置复用”能力；UI 和结果不得仅凭名称宣称它就是原员工。若员工角色升级，不静默改变已受理执行的配置；后续新工作使用新角色，历史贡献保留原版本。

**正式委派 Employee 与创建 Task 都是本方案的产品能力，不是待批事项**（产品定义见 §3.5）。下面的核对只影响本方案的实施范围与验收证据，不改变能力本身要做。

**两条现状约束需要在实施时正面处理，不能靠实现细节绕过。**

| 约束 | 现行事实 | 与本方案的关系 |
| --- | --- | --- |
| 触发范围 | 产品基线写明“定时、事件调度及 CLI-Anything 不进入本次范围”（`business/digital-colleague-scenarios.md:61`）；数字员工 ADR 的排除表同样列出定时/事件工作（`employee-current-configuration.md:71`） | 员工节点本身不依赖定时触发：由人手动启动的 Automation Run、由 SkyBot/员工发起的 Run 都能放员工节点。**事件/定时触发是额外开放范围**，与节点能力解耦。因此首期可先交付“手动与调用式触发 + 员工节点”，事件触发作为独立开关 |
| 委派层级 | “执行角色只能返回结果、问题或帮助请求；二级招募和任意横向委派暂不开放”（`global-role-im-bot-collaboration.md:258`），现状 `DelegationDepth = 1` | “Automation → 员工”是单跳，落在此约束允许的范围内。真正受限的是“员工再委派员工”，即二级。首期按严格单跳实现：员工节点内的员工不得再发起委派，运行期显式拒绝而不是靠深度计数兜底 |

结论：**P3 不再有产品闸门**。原先列为阻塞的两项已分解为：①员工节点与 Automation 委派——已决定保留，按 §3.5 实施；②事件/定时触发与二级委派——**范围开关**，影响开放面而非可行性，未确认时按关闭实现。

需要产品明确的仍是三件事（§3.5 末尾），但它们只决定“首期放多宽”，不决定“做不做”：

1. 定时/事件触发是否随首期开放，若开放是仅特定场景还是全面开放；
2. 是否允许二级委派，或维持“Automation 直接调用员工、员工不得再委派”的严格单跳；
3. 员工节点等待期间父流程是否继续推进其他分支（§8.4）。


### 8.2 Automation 的外部执行节点（Employee 与 Task）

建议增加两类显式节点执行类型，保留现有配置节点的默认语义。两类节点都至少表达目标引用、输入/输出 schema、超时、验收与失败策略；无权使用、目标不可用、能力锁不匹配时明确拒绝。二者的派发-等待-取回形状相同（§7.2 `Invocation`），差异见 §8.1 表格。

**Employee 节点**的目标是具体员工，输入只来自声明的上游输出、授权资料与工作约束；不自动继承发起者聊天全文或供应商凭据。输出仍经 Automation schema 校验后提供下游。返工有新请求键与交付版本，不重置整个父 Run。

**Task 节点**的目标是一个已发布的 Flow 版本加创建参数。它把研发闭环交给任务 Sandbox：DAG、Gate、产物都在 Task 域内完成，Automation 只保存引用、等待与结果消费。因此：

- Task 节点不继承父 Run 的 `RunEnvironment`；Task 的环境由自己的创建参数决定；
- Task 的审批、取消与 Gate 仍由 Task 域权威判定，Automation 不复制第二份；
- Task 已有 `CreateRequest.IdempotencyKey`（`bot/task/contract/model.go`），节点等待与重投必须复用它，不能另造幂等键；
- 现状没有“创建 Task”的节点执行类型（`compile.go:185` 拒绝 `ExecutionClass == "job"`），这是本期新增，与 Employee 节点同属一次 journal 升版。

**两类节点都不能接入现有 collaborationrun 的 root 路径。** 现状下这条路本就不通（Automation 域与协作域无引用，root 由服务端证明，见 §14），新增的是正式调用端口上的受信 Automation 来源及父 Run 校验；如扩展协作域，先核查现有 root/depth/参与者/预算限制（§11 说明其中多数在线上未生效），避免绕过门禁。Task 节点走 Task 域既有创建入口，不经过协作域。

```mermaid
sequenceDiagram
    participant F as Automation所有者
    participant J as Run journal
    participant E as 员工调用所有者
    participant N as 原生Agent
    F->>J: 提交节点执行意图、调用键与等待关系
    F->>E: AdmitInvocation(稳定键、员工与输入)
    E-->>F: 持久受理回执
    E->>N: 按授权启动/继续员工执行
    Note over F,J: 释放可释放的执行资源，保留父节点等待
    N-->>E: 产物、提问或终态证据
    E-->>F: 结果事件（允许重投）
    F->>E: 按原键查询权威结果
    F->>J: CAS合并结果与版本，满足条件后推进
```

这是拟新增的异步外部执行节点协议，不表示当前同步 ACP prompt 已支持它。**Task 节点共用同一条时序**，只把「员工调用所有者」换成 Task 域的创建入口、把「员工与输入」换成 Flow 版本与 `CreateRequest`：受理回执、结果重投、按原键查询、CAS 合并与推进条件都不变。差别只在目标侧——Task 的门禁、审批与取消由 Task 域自己判定。父 Run 一般不能导出带 running Attempt 的 journal：新增节点要先把子调用关系持久保存并落在明确可恢复的等待边界，再决定能否释放 Runner/Sandbox；未实现该边界前不能包装成无成本挂起。

首期采用保守的并行规则。**前提：员工节点在派发前停住，不在父 Run 本地启动 Attempt。** 这不是风格选择，而是现有 journal 的硬约束（见下）。

| 员工节点状态 | 其他分支状态 | 父 Run 与资源处理 |
| --- | --- | --- |
| 已写入员工节点等待记录，子调用已持久受理，**本地未启动 Attempt** | 仍有普通 ACP Attempt 运行 | 保留 Runner；不导出整个 Run。等待记录须包含子调用键、预期代次与结果消费版本 |
| 同上 | 所有分支已完成，Run 停在全部节点非 running 的状态 | 可导出 Run waiting：此时没有任何 running Attempt，`Validate` 与 `checkImport` 均放行；确认控制面保存后才回收 Sandbox |
| 子结果已到达 | 其他分支仍运行 | 先持久保存结果消费事实，正常推进满足条件的后继；不能因一次唤醒重派员工 |
| Runner 在活动普通分支中崩溃 | 普通 Attempt 结果未知 | 沿既有 unknown/no-replay 处理：`InterruptRun` 把 running Attempt 改为 unknown，`RecoveryFor` 随即 `CanResume=false`，父 Run 不可恢复。员工调用仍按原键查询，已完成结果保留，不自动重跑父 Run |
| 等待超过 Run 剩余超时 | 任意 | Sandbox 墙钟到期，`sandbox_lifecycle.go:113-117` 以 `sandbox_deadline_exceeded` 结束整个父 Run，仍在运行的普通分支一并失败。见 §8.4 |

**为什么必须"启动前停住"。** 现有导出规则不允许带 running Attempt 的 journal 离开环境：`contracts/automation/v1/journal.go:38-49` 的 `Validate` 拒绝任何 `attempt.Status == "running"`，`journal_import.go:65-78` 在导入端复检，`journal_transfer.go` 发现本地 cancel 句柄仍在时返回 Conflict。因此"员工子调用已派发、正在执行，同时父 Run 可导出"在现有合同下不成立。可行的形态只有一个：把员工节点建模成与"节点开始前审批"同构的等待——节点停在 waiting，尚未产生 Attempt，子调用的执行发生在员工自己的执行宿主里。

外部等待不是把现有 running Attempt 强改为成功，也不应把"已启动但挂起"做成可导出的新 Attempt 状态作为首期方案：那需要同时修改 `Validate`、`checkImport`、`RecoveryFor` 与 `InterruptRun`，并重新定义 unknown 的语义。

需要修改的面（按现有代码逐项列，见 §15 P3）：

| 层次 | 现状 | 改动 |
| --- | --- | --- |
| journal 合同 | `RunJournalVersion = 1`，读取方拒绝不同版本；Runner 解码启用 `DisallowUnknownFields`（`transport/automation/journal.go:48`） | 升版本并新增等待负载，按 Runner 能力准入 |
| 节点结果 | `NodeResult`（`model.go:123-136`）无等待负载或外部引用 | 新增字段 |
| 执行请求 | `ExecuteRequest`（`model.go:251-271`）只有 `Approved []string` | 增加等待相关的输入/恢复语义 |
| 调度器 | `engine.go:11-21` 只有 Pending/Running/Succeeded/Failed/Blocked/Canceled；审批借 `Blocked` 实现 | 复用 `Blocked` 或新增状态 |
| 控制面存储 | `cowork_waits` 按审批设计，状态只有 open/approved/rejected/closed | 扩表或新表 |
| 控制面轮询 | `PendingRuns` 只轮询 queued/running/canceling（`postgres.go:338`），**不看 waiting** | 外部事件唤醒需要新的投递与恢复命令路径；否则等待永远不会被唤醒 |

注意 `journal` 目前**没有校验和字段**，完整性靠 `Fence`、`Sequence` 的 CAS 与导入摘要（`journalDigest` 只用于判重）。本方案不假设存在可"扩展"的校验和；若需要，是全新设计，不计入首期。

只有升级后明确支持该合同的 Runner 才接纳员工节点与 Task 节点。普通引擎不持有 Employee 概念，原有节点边界与 unknown 限制保留。

**Task 节点沿用同一个等待边界，理由完全相同。** Task 的创建请求一旦被 Task 域受理，实际执行就发生在新建的任务 Sandbox 里，父 Run 侧同样不产生 Attempt；父节点只保存 `ExecutionRef`、预期代次与结果消费版本。因此"创建前停住"与"委派前停住"是同一件事，不需要第二套机制——这也是 §4.3 要把等待收敛成一份的直接原因。

Task 节点**不引入新的交互语义**：Task 内的提问、审批与 Gate 由 Task 域自己的交互权威处理，Automation 侧只读投影、不提供答复入口。这一点与员工节点不同，后者的答复要回到员工执行宿主，因此 §8.2 后面关于答复修订与超时冲突的取舍只适用于员工节点。Task 节点的时限冲突表现为另一种形态：Task 自己的运行时限与父 Run 墙钟可能不一致，实施时须明确以域名时限为准还是取两者较小值，并在结果里给出实际生效的那一个。

员工提问或权限确认只保留其执行宿主既有 question/permission store 一份权威。父节点只保存交互引用和可见投影，不生成第二份独立可答复待办。答复携带 interaction revision、子调用/执行代次、角色和输入版本，经原权威验证当前答复者、交互未结束及取消 fence 后受理。父节点只消费子执行结果，不能以“已回答”直接判节点成功。

**员工提问没有业务超时，这与父 Run 的墙钟时限直接冲突。** 已确认合同是"用户问题没有业务超时，直到用户明确回答、拒绝或取消；连接 deadline 与执行租约只中断等待"（`adr/agent-user-question-and-wait.md:34-35`）。员工在 Automation 里提问时，父 Run 却有 §8.4 的硬时限。两者不能同时原样成立，必须在实施前择一：

- 员工提问不等同父 Run 的等待（父节点不阻塞到期），父节点只登记"已派发待回答"，父 Run 可先结束并把结果回执留待后续；
- 或父 Run 在员工提问期间不承担该等待的墙钟消耗，需要 §8.4 之外的时限暂停语义，这是新语义、需单独设计；
- 或明确接受"父 Run 到期即放弃员工提问的答案"，并在 UI 如实标注提问已失效。

本提案不在首期引入"暂停父 Run 计时"，因为它需要重新定义超时、计费与回收契约。首期建议第一种：父节点不因等待员工回答而延长父 Run 寿命。

父取消先保存取消意图并传播到子调用和交互；回答与取消在子执行权威内按版本/fence 仲裁。跨库传播有延迟，已在途动作不承诺被撤回；子停止未确认前显示取消传播中。重复/晚到回答、员工终态后的回答不得重新启动执行。

### 8.3 SkyBot 和 Employee 调用 Automation

提供受授权的查询定义、启动固定 revision、查询结果、取消和处理待办的工具。先解析定义、输入与授权，按既有确认策略启动，拿到真实 RunRef 后回复“已受理”；不以模型正文生成假回执。

同一 Automation 可由聊天、员工委派、API 或事件启动，ConversationRef 可选。完成后可同时更新原工作记录与获授权投递目标；发送通知不重新执行业务。员工成为一次 Run 的责任参与者，不代表将整个 Definition 私有化归该员工。

### 8.4 父 Run 墙钟超时会波及并行分支

现有 Run Sandbox 有墙钟硬时限：`sandbox.go:139-144` 取"Run 超时策略 + 15 分钟"，无策略时取 `MaxLifetime`（默认 6 小时）。`contracts/automation/v1/model.go:78` 把超时定义为"一次 Run 的总时限"，**不排除挂起时间**。

`prepareRunning` 在超时时无条件 `settleLost(..., "failed", "sandbox_deadline_exceeded")`（`sandbox_lifecycle.go:113-117`），不区分该 Run 是"在算"还是"在等"。因此 §8.2 第一行"保留 Runner 等待"的代价是：

- 员工等待时间直接消耗父 Run 的总时限；
- 一旦到期，**包括仍在正常推进的普通 ACP 分支在内**整个 Run 失败；
- 等待越久，能留给后续分支的时间越少。

这与 ADR《每个编排 Run 在自己的 Sandbox 中执行》"等待总是释放 Sandbox"的决定方向相反。该 ADR 明确否决了"等待期间保留 Sandbox"，理由是长时间等待占用节点资源、凭据在无执行时留在 Pod 中。本方案保留 Runner 的做法需要单独说明为何不适用，或在 §17 中作为待决项处理。

容量上，默认每工作区同时 4 个 Sandbox（`sandbox.go` `defaultSandboxesPerWorkspace`），超出排队。若员工的每次委派都占用一个保留中的 Sandbox 等待，并发容量会迅速耗尽。

首期建议：员工节点一律进入"启动前停住"的等待边界（与审批等待同构），从而复用已经端到端实现的"Sandbox 释放 → 新实例导入 journal → 继续"链路（`gate.go`、`run_state.go:141`、`lifecycle.go`、控制面 `cowork_waits` + `execution_recovery_commands`、`sandbox_recovery.go`），不为并行分支引入额外的保留期。如果需要"父 Run 边等边算"，必须在 §17 明确接受上面的超时传导。

## 9. 私聊、群聊与跨入口连续性

每次接入至少解析 connector/provider、tenant、消息/事件 ID、用户主体、目标 Bot/员工、chat/topic、Workspace、授权上下文与结果去向。长期 Agent、企业 IM 外部 Bot 身份与执行授权主体分别映射。同一 SkyBot/员工可在获准的群里响应，但必须使用群执行 scope，不能继承其私人会话权限或上下文；不为进入群聊强制复制一个新员工身份。

群内"回复身份"与"执行身份"不是同一个东西，本提案不合并它们。回复身份是渠道身份：一个托管角色对应一个经验证的 Bot 绑定，群内发言人看到的始终是该角色 Bot；不是每位员工各有一个群内 Bot。执行身份按发言人解析：同一条群消息，A 与 B 各自触发的是**本人**拥有的员工实例（`ownerUserId` 不同，经验与记忆不同），执行主体与授权是发起人本人，不是 Bot 的机器身份。因此"群里 @ 某员工"实际语义是"@ 该角色，由我本人的对应员工执行"，结果可见性仍按群的受众校验。

这条对 SkyBot 同样成立：`kind=root` 的唯一性约束是 `ownerUserId + kind=root`，群里多人各自的 SkyBot 互不共享。Bot 的服务身份只用于运输，不能当作机器所有者或业务管理员。

| 场景 | 执行与回传规则 |
| --- | --- |
| WebChat 或 IM 私聊 SkyBot | 沿现有 Conversation/Turn 运行，必要时委派或启动流程 |
| 直接私聊 Employee | 进入该员工的授权会话，不强制经过 SkyBot |
| 群里 @某员工或主管 Bot | 群共享上下文作为输入；可见发言身份与后台参与员工分别记录 |
| 群内话题与普通群消息 | 尊重现有显式话题策略；消息引用不自动变成新话题 |
| 多 Bot 协作 | 正式委派形成持久关系；@消息只作可见沟通，不作为递归自动执行依据 |
| 从 IM 打开工作台 | 经当前用户授权定位同一工作/执行，保持来源返回入口 |
| 私聊追问群内工作 | 按工作引用和当前访问权查询；不自动合并私群历史或改变原交付受众 |
| 无 Chat 的事件运行 | 工作台和投递绑定提供查询、确认、取消；不创建虚构 Conversation |

执行主体权限与交付受众分别检查。Connector 能读取某份私人资料，不意味着整个群可看。群任务默认不加载个人项目说明、个人记忆或私人附件；允许的员工群经验也按当前作用域解析。

跨入口切换默认延续工作定位，不承诺复用相同模型上下文。确需接入原 Conversation 时验证双方身份和 scope；无法共享时以授权摘要和产物继续，不复制隐私历史。

投递前检查目标绑定、当前可用授权和产物访问权。目标失效时保存 delivery blocked/failed，等待修复，不把内容改投到其他群。审批只能由允许的主体对指定动作及参数版本作出；聊天答复不产生额外数据权限。

## 10. Context、Memory、Knowledge 与文件

- Context 是某次执行实际使用的历史、压缩摘要、计划、参考资料和待处理输入。保留来源、版本与可见范围；并发员工不共享同一可变 Context。
- 执行恢复记录保存下一步和未完成调用、确认结果、待办、代次；仅有聊天历史或 Memory 不足以恢复。
- Memory 是经管理的跨工作经验。复用 Mem0、现有 PostgreSQL、员工验证与发布流程；不另建平行记忆后端。原生向量、历史与业务回执不在同一事务中，扩容须另行验证并发及故障恢复。
- Knowledge 沿现有当前授权与可用版本读取；记录实际命中版本。配置冻结不等于所有知识内容永久冻结，不把历史“Knowledge Release Set”描述当成当前普遍事实。
- 工作文件由已有持久目录/Thread worktree 保存；环境切换显式准备文件、版本与依赖。不同执行环境只传引用不代表对方已经获得文件。
- 交付使用版本化产物引用与摘要；Task/Run 归档或 Sandbox 回收后，仍在保留期内的交付要能通过独立受权入口获取。临时路径和 Pod URL 不作为稳定产物地址。
- 已交付产物、运行期恢复包和聊天归档各有用途；不将原生全部聊天复制到 PG 来实现统一查询。

## 11. 授权与配置的兼容策略

不能给所有执行套用“每次重查创建者权限”这一条规则。

| 场景 | 现有语义/本方案建议 |
| --- | --- |
| Chat 平台工具、员工会话工具 | 保留当前身份、Workspace、活动 Turn/lease 和工具权限复验；结束或撤销后已缓存工具不可继续调用 |
| 已准入且批准的 Automation | 沿现行[审批恢复 ADR](/technical/adr/automation-approval-waits-reuse-recover.md)，恢复使用冻结环境；创建者失权不自动改变已批准运行 |
| Automation 新增员工委派 | 显式采用员工调用的授权策略，冻结角色/范围上限，并在受理及需动态授权的调用处复验；无法取得有效授权时节点受阻/失败，不能借父 Run 的旧快照扩大权限 |
| Automation 创建 Task | Task 域按自己的创建者与 Workspace 授权判定，Automation 只提供调用依据；父 Run 的 Environment 与旧凭据不随请求传入。创建者失权时按 Task 域现行语义处理，不由 Automation 代为放宽 |
| 后续新增业务工具/长期任务 | 受理时记录 authority policy，明确动态授权还是冻结授权；没有策略就不派发 |
| 读取结果、审批和 IM 投递 | 按当前访问及允许受众校验，不能只凭历史执行被批准就开放结果 |

固定配置、动态凭据与紧急停用分别处理。Secret 由现有 Connector/SecretLease 在调用时交付，不写进 Definition、共同索引或模型上下文。供应商撤销可能令冻结 Run 失败；冻结授权不保证凭据永远可用。

停止员工、撤销连接、平台紧急取消的传播范围需要显式策略和真实停止证据。首期不把所有历史 Automation 切成新策略；若未来改变现行批准后继续语义，必须另写已确认 ADR 与迁移方案。

父子预算和截止时间不能因委派重新获得额度；共享计费事实按实际模型/工具调用记录一次，父视图聚合引用，不能重复计费。不同来源的权限、模型凭据与计费承担者在受理时明确。

**现行委派上限比表面窄。** 生产装配使用 `BudgetMode: collaborationrun.BudgetNone`（`bootstrap/application/role_auto_runtime.go:86`）。在该模式下，`postgres_delegation.go` 的总委派数（`:225`）、token/费用/时间窗（`:231-247`）、续接次数（`:625`）以及 `domain.go:192` 的 `deadlineExpired` 全部因 `if l.BudgetMode != BudgetNone` 短路而不生效。真正无条件生效的只有四项：

| 限制 | 现值 | 位置 |
| --- | --- | --- |
| `MaxConcurrency` | 生效 | `postgres_delegation.go:228` |
| `MaxDepth` | `DelegationDepth = 1`，硬编码为阶段一唯一支持深度 | `domain.go:27`、`service.go:293-298` |
| `MaxReworkPerTask` | 生效 | `postgres_delegation.go:220` |
| `MaxParticipants` | `16` | `domain.go:22`、`service.go:154` |

因此"沿用已有预算上限"目前不成立：没有预算、时间窗、总委派数或续接次数在拦。**这不是配置疏漏，而是 2026-09-30 用户明确确认的产品决定**：首期不设置整项任务共享的次数、时间、token 和费用预算，生产路径使用显式 `budget_mode=none`，"本期 none 模式不设置根截止期限"，并覆盖了该 ADR 先前的默认累计次数、根期限与费用预算门禁（`global-role-im-bot-collaboration.md:263-276`）。`hard` 模式作为未启用可选能力保留，启用须重新明确产品策略并取得执行端真实强制预算证明。

所以 P3 前的正确表述不是"补上缺失的预算实现"，而是"取得产品决定"。本条闸门因此分两支：若维持 `none`，本提案的所有跨域委派都不得宣称有预算或截止兜底，验收与文档必须如实写明只有并发、深度、返工与参与人数四项在拦；若决定启用，才轮到实现与证明。

**`DelegationDepth = 1` 与"Automation → 员工"不冲突，与"员工再委派"冲突。** 需要区分两种链路：

| 链路 | 跳跃次数 | 与 `DelegationDepth = 1` 的关系 |
| --- | --- | --- |
| 用户 → Automation → 员工节点 | 一次委派 | 允许。父 Run 由人/员工发起，员工是唯一被委派方 |
| 用户 → SkyBot → 员工 | 一次委派 | 允许。现行协作路径 |
| 用户 → Automation → 员工 → 员工 / Automation | 两次及以上 | 拒绝。第二跳即 `ErrDepthExceeded` |

所以首期必须实现的约束只有一条：**员工节点内的员工不得再发起委派**，运行期显式拒绝并给出可读原因，而不是让深度计数在深处才失败。多跳能力不是改常量就能开放——它先撞上"二级招募和任意横向委派暂不开放"（`global-role-im-bot-collaboration.md:258`），是需要产品解禁 + 准入策略的后续项，不属本期。

SkyBot → 员工 → Automation → 员工必须保留同一因果链，不能通过跨域新 root 重置深度、并发、预算或截止时间。新增调用方向若超出现行限制须明确准入策略，禁止默认无限递归。按 User/Workspace/环境实行有界准入和排队，不让同一员工的后台任务占满交互容量；具体额度沿现有策略和实施测量确定。

## 12. 可靠受理、等待、恢复和交付

### 12.1 受理与跨库一致性

1. 所属领域在本地事务内保存请求、参数摘要、幂等键和派发意图。
2. worker 按原键派发；目标在自己的权威中去重并返回可查询回执。
3. 响应丢失先查受理结果；无法确认时保留 unknown，不另建执行。
4. 回执保存后更新本地关联；进程崩溃由 outbox/扫描恢复 pending。

Projects 已有相似机制，应复用其业务路径。共同代码只提取被多个真实消费者使用的机制，不先建只有一层转发的总管。

复用 Projects 路径时必须走它的正式入口，不能为了"统一"改成直接提交 Turn。现有派发是有意设计的多段流程：`project_thread_dispatch__v1` 工具（参数含 `workItemId`、`operationRevision`、`objective`、`acceptanceCriteria`、可选 `existingThreadId`）→ 意图与 phase 机 → 容量/审批决策（`ProjectThreadDispatchDecision`，带 `expectedRevision` 与 `RequestSHA256`）→ 工作区/集成步骤。它包含请求摘要、operation revision 和 CAS，这些都不是 `SubmitTurn` 能提供的。改写为直接提交会话会丢掉幂等、审批和阶段可观测性，也会让拒绝路径（如外部 `workspaceId` 被拒）失效。

新增共用受理层时同理：只把"持久意图 + 幂等键 + 回执查询"这一层抽象出来，不把 Projects 的阶段语义抬进共用层。

### 12.2 等待与唤醒

等待项至少绑定父执行、子调用/交互 ID、预期代次、输入/验收版本、截止时间和唤醒消费版本。先持久保存关系，再发起或查询子调用。

收到事件后读权威结果，用 CAS 合并；事件早于 waiting 状态时立即重查，不能只注册内存监听。超时、取消、批准与完成乱序到达时由版本检查决定；定期对账弥补丢失通知。

**读取与后台恢复同样要复验权限。** 授权不是只在受理时检查一次：查询结果、读取产物、对账唤醒、后台恢复时的每次读取都按当前访问权判定。受理时的授权快照只证明"当时可以派发"，不能证明"现在可以看"。撤销、降权、Workspace 变更后，已保存的关联仍可查元数据，但内容读取必须再判定；判定失败时返回明确的不可见/需重新授权，不回退到旧快照。

**限额只能有一个强制点。** 并发、队列、Sandbox 数量等硬限制由拥有该资源的域统一持有并强制（当前是 Manager/Sandbox 侧），上层不得自行复制一份计数器当门禁。两层计数会漂移，且崩溃后无法判断哪份是权威。上层可以做提示与预估，但不能据此拒绝或放行。

**费用只采用运行时上报的事实。** 计费与用量以模型/工具实际回报为准；字符数、时长、上下文长度都是估算，不写成账单事实。运行时没回报的成本保持未知，不用 0 或估算值填充。这与 `budget_mode=none` 下"原始用量可以记录，未知成本仍为未知"一致。

### 12.3 恢复与副作用

| 状态事实 | 允许动作 |
| --- | --- |
| 请求尚未被目标受理 | 沿原幂等键重试受理 |
| 原生会话文件保留但进程退出 | 按 Adapter 继续下一轮或明确中断，不重放未知在途 prompt |
| 节点审批等待且 journal 可导出 | 沿现有恢复协议取得执行权，在新环境继续 |
| 外部子执行（员工/Task）等待且本地无 running Attempt | 按原调用键查询子执行权威结果；结果未到则重建等待，不重派、不新建调用键 |
| 长工具仍在运行 | 按原工具执行 ID 查询/取消；仅声明支持该协议的工具可脱离 Brain 等待（现状见下） |
| 工具可能已产生外部动作 | 保留 unknown，查原业务操作或人工核对，不能盲重试 |
| 不同 CLI/Harness 之间切换 | 默认不支持同一原生 Session 迁移；允许明确的新执行消费授权交付继续 |

**"按工具执行 ID 查询/取消"目前没有实现基础。** 没有任何平台工具提供持久调用 ID（§7.4）：`SourceCallID` 只被 `user_question`（`user_question_tool.go:85-88`）与 `project_thread_dispatch`（`project_thread_tools.go:132-135`）用于幂等去重，其余工具不留持久调用记录。因此上表该行在现状下是目标声明，不是可用能力；工具级恢复若要做，是新增持久合同（§17）。

一个可变执行上下文同一时刻只有一个合法推进者；公共关联不能替代后端 writer fence。外部副作用还需目标系统幂等/授权或查证能力，平台写入 fence 不能阻止已发出的旧网络请求。

### 12.4 取消、交付与验收

取消受理、子执行停止、外部动作结果、通知投递、业务验收分别保存。父取消后持续核对子执行；若子 Run 被其他工作共享，不能未经所有权检查直接取消。

终态后的迟到事实保留审计，旧代次不能推进新执行。交付失败只重试投递；不得重跑已成功业务。IM 供应商响应丢失无法确认时，对账或标未知，不承诺无条件 exactly-once 消息送达。

Agent 结束表示执行完成，不等于结构化输出合格、Workflow Gate 通过、用户验收、代码合并或生产发布。主子执行的验收版本和产物引用分别保留。

## 13. Sandbox 生命周期、并发与部署

个人环境沿用 User 持有的单例与原 PVC，跨 Workspace 复用时仍通过各自授权；任务 Sandbox 保持已有任务隔离与保留策略。Automation 已有 waiting 回收后新建 Sandbox 的机制，不套用个人环境策略。

**员工在自己的个人 Sandbox 里执行，绕过了 Run 级隔离。** Automation Run 的隔离来自"每个 Run 一个标准 E2B 沙箱 + ModelProxy 零信任凭据"（见 [Managed Agents 与标准 E2B 沙箱架构](/technical/adr/managed-agents-e2b-architecture.md)）。员工执行发生在员工自己的持久个人环境中，不具备这些性质，且该环境可能同时承载员工的其他人机会话。因此：

- 员工节点产出的东西不能默认继承父 Run 的隔离承诺；父 Run 的安全论证须显式排除员工子执行；
- 员工个人环境中的读写范围由员工侧授权决定，不因为被某个 Automation 调用而收窄或放宽；
- 跨资源所有者执行保持关闭（`global-role-im-bot-collaboration.md:326`）：员工执行所用环境须为其 owner 本人持有。Automation 由他人创建时，员工节点不能借 Bot 服务身份使用创建者或被调用者的机器。

若未来要求员工节点也满足 Run 级隔离，就需要为员工起独立 Sandbox，这与"员工拥有持久个人环境"的产品前提冲突，须先取得产品决定，不在本提案首期。

文件持久、原生会话持久、活动进程存续是三项能力。Stop/升级/Pod 重建不承诺保留进程；启动后先验证环境和协议代次，再决定继续。

多会话共享环境时分别保护原生 session、Thread 工作区、checkout、依赖目录和编辑资源。禁止为了调度方便锁住整个 Project 或整台个人环境；任意 shell 写入和共享依赖仍可能冲突，不能以文件 API 锁保证所有命令安全。涉及并行改同一仓库时沿既有工作区/集成策略，不擅自将所有共享目录换成 worktree。

初期没有新基础设施：沿用 PG、SQLite、记忆卷、既有对象存储和 Gateway/Provider。流量与模型/工具等待规模有证据后再决定是否拆独立 Agent Service worker。无可恢复持久状态时不能靠横向扩容实现可靠性；多实例可写范围与 lease 必须逐域核查。

升级保持 CP/Runner/合同兼容矩阵：新 Employee 节点只派给声明支持的版本；不支持就拒绝，不回退配置复制。备份结构化状态、原生会话和文件；不重分配 ID、不移动原生绝对 HOME、不换空卷。

## 14. 现有模块落位与最小新增范围

| 模块/合同 | 处理建议 |
| --- | --- |
| control-plane bot/chat、bot/workspace | 保留交互与会话规则；新增不依赖 Conversation 的授权 fence 端口（见下）。这是一项独立工程，不是"逐步提取" |
| bot/employee、bot/collaboration、collaborationrun | 保留身份、正式委派、结果回主会话；为新来源增加受信调用适配 |
| bot/chat Projects 派发与 Review | 保留 WorkItem/Thread/交付版本；增加跨执行引用，不建立平行工作列表 |
| agents + contracts/automation/v1 | 保留独立定义/运行；版本化增加 Employee 节点及可恢复等待合同。现状只有一种节点执行类型：模型驱动的 Agent 节点（`compile.go:185` 拒绝 `ExecutionClass == "job"`，`:34` 要求 `ModelMode ∈ {fixed, pool}`），审批是节点属性而非节点类型；`Node.Skills`/`Node.MCPs` 已停用（`model.go:32-36`），能力只能经 `Node.Capabilities` 从环境清单选取。员工节点是在单类型引擎上开出第二类节点，并需适配 Capabilities 选取模型。Task 节点是第三类，只负责"按参数创建一次 Task 并等待"，不触碰 Capabilities 选取 |
| bot/task、planning 与 Task Runner | 保留研发执行和质量门槛；Workflow DAG 及文件/Git/Gate/产物闭环留在任务 Sandbox，外层复用已有创建/控制/交付用例 |
| execution 共同能力 | 小范围增加 ExecutionRef、命令回执/关联、查询控制 Adapter；复用既有 outbox/recovery，不引入业务总状态机 |
| agent-runner agentsession、agentconversation、execution/managed | 保留 CLI、原生上下文、事件和成员执行；声明真实恢复能力 |
| execution/automation、engine、state | Employee 异步等待在 Automation 应用层实现，共享 engine 只接收必要结果，不混入员工产品概念 |
| connector/channel/sessionmcp/clibroker | 保留业务语义和凭据权威；适配新执行 scope，禁止把共享工具调用当成授权 |
| Console / IM | 保留现有会话体验；补来源、执行与交付关联及实际可用控制，不新造后台概念导航 |

建议新增的持久内容限于现有表缺少的关联与异步节点记录：父/子引用、稳定调用键、预期版本、等待条件、结果消费回执和投递绑定。数据放在拥有该用例的域中；先审计现有字段再决定迁移，不先建一张全能 invocations 表。

**非聊天执行的授权 fence。** 现有平台工具的授权以 Chat Turn 为边界：`LocalCapabilities` 的执行器逐调用检查 `call.TurnID == run.TurnID`、该 Turn 在会话中为 `TurnRunning`、并重解析 principal 比对授权指纹（`local_native.go:262-296`）；`WorkflowToolResolver`、协作 `Resolver.ResolveTurnTools` 等也都以 Turn 为入参。`Turn` 在控制面有 141 处调用者。员工在 Automation 里独立执行、调用平台能力，需要一个等价的 fence：

- 绑定一个可查询状态的执行实体（替代"会话内 running Turn"），终态或撤销后工具立即不可调用；
- 逐调用复验执行主体授权，与现有指纹比对语义一致；
- 不伪造 Conversation 或 Turn，不复用 `web_turn`/`im_message` 来源。

这是 P3 的前置工程，单独设计、单独验收（见 §15）。没有它，P3 的"授权正确"验收出口无法成立。

**关于"伪造聊天来源"的风险。** 现状下 Automation 无法冒充协作 root：`internal/agents` 对 `collaborationrun` 零引用，`contracts/automation` 无通往根授权的入口；`ProveRoot` 要求调用者本人在 CP 会话上的最新 Turn 与 `role:"user"` 消息，来源由服务端从 `role_im_execution_ledger` 反查（`role_auto_authority.go:427-433`），`RootProof.validate` 按来源分支校验证据（`ports.go:117-200`）。真实保证来自架构隔离与服务端证明，`SourceKind` 只是被动记录。新增调用来源时须保持这一性质，不在协作域开放可自报来源的入口。

## 15. 分阶段实施与回退

| 阶段 | 可独立交付的范围 | 验收出口 | 回退边界 |
| --- | --- | --- | --- |
| P0a 只读基线 | 读代码、配置与测试，补齐功能保留矩阵、执行器能力声明与权威清单；列出未知项 | 每项能力有入口路径与现状结论；未知项明确列出 | 无运行语义变化；不需开发授权 |
| P0b 行为验证 | 为矩阵中需要运行证据的项补最小行为测试或真实链路验证 | 测试或运行证据可复现 | 仅新增测试；需按开发授权执行 |
| P1 引用与查询 | 沿现有执行路径加入来源/父子/结果引用，接统一只读查询与事件适配 | 同一工作可定位 Turn/Thread/Task/Run/委派，投影不改变原状态 | 关闭新读入口，原路径仍可运行；历史缺字段保持未知 |
| P2 调用自动化 | SkyBot/员工启动和查询固定 Automation Run，结果关联回来源 | 无假 Conversation；重复受理和响应丢失不重复启动；投递失败不重执行 | 停止新增调用准入，既有 Run 沿原能力继续并保留查询 |
| P3 外部执行节点与可靠等待 | **前置条件（缺一不可）**：①非聊天执行授权 fence（§14）；②外部执行节点满足§4.4 新增执行类型准入清单；③预算维持或改变的产品决定（§11）；④严格单跳已确认实现方式（§8.1，属范围开关不阻塞开工）。之后完成两类外部执行节点"启动前停住"的等待合同（`Invocation` 一次定义，`targetKind` 分 employee/task）：journal 升版、`NodeResult`/`ExecuteRequest` 扩展、调度器等待态、`cowork_waits` 扩展、waiting 唤醒路径（§8.2）；再按目标逐个开放 Automation 正式委派 Employee 与创建 Task；补提问、取消与回主会话。工具投影按 §7.4 只走一条路径并复用现有授权 fence。**事件/定时触发与二级委派按范围开关单独准入，默认关闭** | 三道工程前置条件各有独立验收；员工节点按 §3.5 的六项产品行为逐项验证，Task 节点按 §16 的建单/幂等/环境三项验证；身份/输出/授权正确；完成早到、超时、旧代次和 unknown 均有证据；子执行等待不导致父 Run 携带 running Attempt；员工侧工具调用在执行终态/取消/撤权后立即不可调用；未开放的事件触发路径被明确拒绝而非静默可用 | 停止新节点准入；已有调用按原键结清；不能降级成配置节点或丢弃待办 |
| P4 多入口与交付 | IM/工作台控制关联、无 Chat 事件链、交付与经验来源闭环 | 受众隔离、结果可取回、主会话实际收到、交付重试不重执行 | 关闭新增渠道绑定，原工作及产物保留 |
| P5 可选执行优化 | 为确有收益的长工具增加独立 Hands/异步协议 | 释放 Brain 后原工具仍可查询、取消、取结果并恢复 | 只禁用新工具准入；已有调用按原 ID 结清 |

P0–P5 均不包含研发 Workflow DAG 协调器外移。P5 的长工具优化不构成迁出 Workflow Runner 的授权。只有确认跨环境节点调度或独立扩缩容等实际需求，并有收益与迁移成本证据后，才另立外移提案。

实施拆成窄改动：合同与读取 → 一个真实调用方向 → 反向 Employee 节点 → 故障闭环 → 多入口。先通过原路径回归，再切一个受控目标；禁止同时重写数据权威、Loop、Sandbox 生命周期和全部 UI。

阶段能力门禁放在合同版本/受控准入，不按历史未定义开关静默改变已准入执行。发布前列出不支持的旧 Runner、存量 Run 和回滚条件；破坏性 schema 回退不靠旧二进制猜测读取新数据。

## 16. 场景验收与证据要求

以下为本方案计划验收范围，全部状态均为“待实施后验证”，不是本轮已通过的测试。实施时按项目 Test Case 规范形成独立用例与自动化映射。

| 场景 | 必须观察的结果 |
| --- | --- |
| 普通问答、侧聊和短查询 | 不强制创建 Task/WorkItem；原计划/消息/上下文体验保留；侧聊不污染主执行 |
| 现有项目两会话并行开发 | 时间重叠、文件正确、停止其一不影响另一；原生 session 与产物对应 |
| 员工完成后主会话追问 | UI 回执和实际原生模型输入都包含获准结果，排队轮次读最新事实 |
| Chat 启动 Automation 后断线 | Run 继续且可查；重连不重复启动；原 Conversation 来源可定位 |
| Automation 无聊天独立触发 | 固定版本、授权与结果去向完整；审批/取消不依赖假会话 |
| Automation 委派真实 Employee | EmployeeID/role/memory scope 正确，配置节点不能冒充员工 |
| Automation 节点创建 Task | 一个节点创建一次 Task，重投复用同一 `CreateRequest.IdempotencyKey`；Task 用自身 `ExecutionTarget` 而非父 `RunEnvironment`；Task 的审批、取消与 Gate 仍由 Task 域权威判定，Automation 不另存第二份状态 |
| IM 私聊与群任务并发 | 私人上下文与文件不进入群；话题、审批者和交付目标正确 |
| 原请求已受理但响应丢失 | 原键查得回执，只有一个被接受的执行；参数不同同键冲突 |
| 完成先于父等待落盘/观察 | 对账能唤醒；无永久睡眠、重复消费或重复下游执行 |
| 员工等待/完成时另一 ACP 分支仍活动 | 员工节点未启动本地 Attempt；Runner 不提前回收；故障后普通 Attempt 保持 unknown、父 Run 不可恢复，员工仅查询不重派 |
| 员工等待超过父 Run 剩余超时 | 结果符合 §8.4 选定的策略；若保留 Runner，父 Run 以 `sandbox_deadline_exceeded` 结束且原因可见，员工调用按原键结清 |
| 等待中的 Run 被外部结果唤醒 | 控制面对 waiting Run 有唤醒路径；无永久睡眠 |
| 委派深度与预算 | 超过 `DelegationDepth` 时明确拒绝；启用预算后子委派不重新获得额度 |
| 员工等回答期间父取消、回答重复或晚到 | 只有原交互权威受理答复；取消传播及实际停止可查，无二次待办或终态复活 |
| CLI 发出外部写操作后断连 | outcome 未知被保留；无自动重放；人工/查询能确认原操作 |
| 员工执行中调用平台工具 | 只走一条投影路径；`workspaceId` 等平台绑定参数不能由模型改；执行终态/取消/撤权后同一工具立即拒绝 |
| 长工具超过 2 分钟 | 明确拒绝或按已声明的长工具协议执行；不得静默截断或伪造成功。若走 §7.4 尚未实现的持久调用 ID，须先补该合同 |
| 审批等待时 Runner 被回收 | 使用兼容 journal 新建环境，按原授权策略恢复；不宣称进程迁移 |
| 创建者/成员/连接权限变化 | Chat 动态策略与 Automation 冻结策略分别符合约定；无凭据扩大 |
| 父取消与子成功、旧回调竞争 | 取消请求、停止证据和结果分别可查；旧代次不推进当前状态 |
| 投递失败与供应商响应丢失 | 不重跑业务；按原投递 ID 核对，未知/受阻如实展示 |
| Employee/能力版本升级 | 在途语义不漂移，下一次工作使用新版本，历史来源可追溯 |
| PVC 保留但进程丢失 | 原文件保留且状态准确，不声称活进程已恢复；交付不依赖临时 Pod 地址 |
| 子执行完成但未通过验收 | 下游输出检查、研发 Gate、人工 Review、集成与发布分别判断 |

故障注入覆盖每个“提交前/提交后/远程受理后/本地保存回执前”的退出点、重复消息、乱序、延迟、租约过期、网络分区和数据库短暂不可用。不承诺外部副作用绝不重复；支持幂等的目标证明其幂等，不支持的目标证明 unknown/no-replay。

证据分层：合同测试 → PG/SQLite/真实进程集成 → 浏览器/IM 交互 → 真实模型与业务工具 → 发布运行验证。fixture、模型策略评测、健康检查及历史 E2E 不能互相替代；运行恢复与业务验收也分别报告。

## 17. 待评审取舍与建议

| 问题 | 建议默认方案 | 影响 |
| --- | --- | --- |
| 是否新增全局 Work 实体 | 首期不新增；复用既有 WorkItem/Delegation/Run 与跨域引用 | 避免双状态机；统一查询需组合授权投影 |
| 是否外移研发 Workflow DAG | 本方案不外移，保留 Sandbox 内完整闭环 | 避免把本地执行链改为分布式节点协议；未来有明确收益再独立评估 |
| 图执行是否改用 eino compose | 不换。保留 `engine.Run`（§4.2） | 已统一且被两处共用；eino 图是 channel/stream 值传递模型，换掉要重新证明 `BatchBarrier`、失败传播与恢复边界，收益为零。eino 的分层取舍见下三行 |
| 节点契约是否合并成一份 | 合并。节点接口共用，载荷按域扩展（DAG 字段与提示词字段并存） | 收敛后新增节点类型只需实现一个接口；代价是 `dag.Stage` 需要做一次向后兼容的字段归并 |
| Automation 节点是否改用服务端 Harness | 建议改，但不进 P3 阻塞项。前置条件是 `agentruntime` 从 control-plane 下沉到 `libraries` | 收益是去掉每节点起 coding CLI 的约 830 行安装/缓存与 CLI HOME 准备；风险是 `Runtime` 首次在 runner 侧使用，须先证明工具投影与用量上报等价 |
| 是否复用 eino 的 harness 中间件 | **候选，未验证。** 建议先做可行性验证，不进 P3 阻塞项。候选是 summarization、reduction、filesystem 大结果外置、skill、agentsmd、plantask（约 7000 行，声明支持 `*schema.AgenticMessage`） | 这六项 Fusion 目前不是“重复实现”而是“没有实现”；上下文压缩与技能装载尤其如此。前提是 Fusion 的工具循环不在 `adk` 上：拿 `summarization` 压最小样本，通过则按收益排序逐步接入，不通过则该线整体放弃、继续自写 |
| 是否改用 eino 的 adk ReAct 循环 | 不改 | 对 `*schema.AgenticMessage` 走 single-shot，且不支持取消监控与流式重试；Fusion 需要的逐调用授权复验、planner policy、预算与 observer 不在其中 |
| 是否把编排层也迁到 eino compose | 不迁。"基于 eino"只覆盖模型层与 harness 中间件 | 编排层保留 `engine.Run`；把整层交出会失去 journal/fence/unknown 语义，并连带放弃自写工具循环的授权控制 |
| 框架选型是否在 eino 与 agentscope-go 之间二选一 | 实际只有 eino。agentscope 的 Go 版仍在其仓库讨论提案（#1338）阶段，第三方移植 `alanfokco/agentscope-go` 非官方且久未更新 | 不构成选型；eino 为 pre-1.0，版本升级按 §4.6 显式评审 |
| `third_party/eino-claude` fork 是否去除 | 保留。与上游 `claude@v0.1.25` 只差 `claude.go:446` 三行（流式 goroutine 写外层命名返回值 `err` 的竞态），`v0.1.26` 与 `v0.1.26-0.20260909094858-6fe16d48b736` 都仍是原写法 | 删不掉；每次升级 eino-ext 必须逐版复核该处，不能直接 `go get`。见 §4.2.1 “代价一” |
| 模型协议选择是否做运行期 failover | 不做。三种协议在服务端 `Runtime` 都有实现，但选择在受理时按 `AgentRuntimeSupports` 求交后冻结；`SelectAgentProtocol`/`SelectCLIProtocol` 的源码注释已写明“不在调用失败后切换” | 换协议等于换消息形状、tool call 拼装与用量口径，运行期切换会把可控拒绝变成难以复盘的静默降级。§4.7 另列五份重复的 provider→协议兜底，建议收敛为一处，不动已声明协议的路径 |
| `chatSession.model` 是否从 `model.ChatModel` 收紧为 `model.BaseChatModel` | 建议收紧。原接口在 eino 中已 `Deprecated`，只为携带 `BindTools`，而全仓无一处调用 | 纯类型收紧，编译期验证；不改行为，也不属于“为了用 eino 而改” |
| 工具层是否新增统一协议 | 不新增。沿用 `RuntimeTool` + MCP 投影，员工节点只换执行实体，不给协议加授权字段（§7.4） | 协议保持"只传语境、不传权限"；新增 Hands 设备路由另立提案 |
| 是否为长工具引入持久调用 ID | 首期不引入；先按 2 分钟上限明确拒绝，需要时按工具逐个声明 | 不做则长任务受限但语义诚实；做则是新增持久合同与恢复协议，工作量不小 |
| Automation 中员工节点的目标 | 默认固定具体 EmployeeID 与 role lock；动态选人另作显式步骤 | 可审计与稳定，员工失效时明确受阻 |
| Automation 中 Task 节点的目标 | 固定已发布 Flow 版本加创建参数，版本在受理时冻结；不提供"动态挑一个 Flow" | 与员工节点同构，可审计；Flow 升级需显式改节点，不在运行时漂移 |
| 新员工节点的授权变化 | 采用员工调用策略，不继承父 Run 的宽泛用户权限；保留既有 Automation 语义 | 同一父流程可在员工节点受阻，须给明确原因 |
| 等待时是否回收 Sandbox | 各执行器按文件/活动调用与可恢复边界决定；员工节点首期采用"启动前停住"，复用审批等待的释放-恢复链路 | 持久个人环境保留；Automation 沿合法 waiting 回收 |
| 员工等待期间父 Run 是否保留 Runner 并行推进 | 首期不保留（§8.4）；若业务确需，接受墙钟超时传导到全部分支，并另行评估与《每个编排 Run 在自己的 Sandbox 中执行》ADR 的冲突 | 保留则容量与超时风险上升；不保留则父 Run 在员工等待期间不推进其他分支 |
| 员工节点的触发方式 | 首期交付"手动启动 + 调用式触发 + 员工节点"，事件/定时触发作为独立范围开关默认关闭（§8.1）。两者解耦，不因触发范围未定而阻塞节点能力 | 节点能力先可用；事件触发开放时另补触发规则、幂等与预算策略，不需要重做节点合同 |
| 预算治理 | 维持 `budget_mode=none`（已确认决定），并在所有跨域委派文档与验收中如实标注"无预算兜底"；改变须产品重新决定 | 若维持，只有并发、深度 1、返工与参与人数生效；若启用，须执行端真实强制证明 |
| 多跳委派 | 首期严格单跳（Automation → 员工，员工不得再委派），运行期显式拒绝第二跳。多跳需提高 `DelegationDepth`、配套准入，且先解除"二级招募与横向委派暂不开放" | 主场景首期可用；"员工再委派员工"不可用，需产品解禁后才评估 |
| 跨入口是否合并会话 | 默认只关联工作，授权后才复用或交换摘要 | 保持私群隔离，用户能查同一工作但上下文不混合 |
| 是否现在实现统一远程文件/命令工具 | 不作为前四阶段前置条件 | 优先兼容现有原生 Agent，长工具按收益后置 |
| 是否增加企业共享员工 | 本提案不把本人员工变成共享员工；保留现有受治理群 Bot/角色映射 | 组织所有权、经验和凭据模型需另行批准 |

本轮交付：待评审方案与源码映射；没有修改业务实现、执行迁移、创建部署或宣布兼容验收通过。方案批准后，第一批实施应从 P0a/P1 及一个明确的真实场景开始；P0b 按开发授权执行。

## 18. 修订记录

### 2026-10-22 修订

当日四轮核对：控制面/Runner/Automation 代码、`context-kg` 产品基线与 ADR、原文图 ④、eino 实际用量与模型协议执行侧。以下只记录改了什么与为什么；代码证据保留在各自正文段落，此处不重复。

**eino 用量实测与模型协议（本轮新增）**

起因是评审定下两条：不要为了多用 eino 而改代码；但模型协议必须让 `messages` 与 `responses` 都能用。核对下来，前者需要把“已经用了多少、删不删得掉”量出来，后者需要确认缺口在哪一层——结论是**执行侧已成立，缺的是选择原则的固化，不是补功能**。

- §4.2 的“保持现状”一行原写“1297 行里只有 71 行”，是上一轮抽样估算，口径也不对。**更正为实测 3340 行 / 187 行**：全仓（排除 worktree）仅 5 个非测试文件 import eino，去掉整行注释后匹配 `(schema|model|callbacks|components)\.[A-Z]` 得 187。原有结论不变，但“用 eino”的实际重量从估算值降到“187 行胶水”这个可直接复核的数。
- 新增 §4.2.1，承接 §4.2 里挂着的“详见”。三类取用中“保持现状”这一类此前只有结论没有账，补上逐文件行数、三项收益的对应代码与两项代价。**一项必须写明的量级更正**：eino-ext 适配器的核心行数此前按递归计数，把 `examples/` 一起算了进去；剔除后 `agenticopenai@v0.2.2` 为 5909、`claude@v0.1.25` 为 2081、`openai@v0.1.13` 为 433。fork 为 2082 行——**恰好比上游核心多 1 行**，这与“唯一源码差异三行”相互印证。
- fork 的删除条件再次实测：`v0.1.26` 与 `v0.1.26-0.20260909094858-6fe16d48b736` 都在 `claude.go:446` 保留写外层命名 `err` 的原写法，`FUSION-PATCH.md` 的“上游包含相同修复”仍未满足。§17 相应新增一行，写明升级须逐版复核。
- §4.2.1 记录 callbacks 的**精确成本**，避免写成可被一次 grep 推翻的说法：`internal/callbacks.On`（`inject.go:74`）在无 manager 时短路，`newManager`（`manager.go:32`）在零 handler 时返回 `nil, false`，所以**没有 handler 分发**；但 8 处调用点的参数在进入 `On` 之前已求值，`claude.go:455`/`:468` 还在流式循环里**逐 chunk** 分配一个 `*model.CallbackOutput`。判定为“接受，不改”，并说明这不是漏注册 handler。
- 新增 §4.7。评审要的两协议可用，核对后发现**执行侧本来就已经支持三种**：`newProviderSession` 按协议分派并有 `default: ErrInvalidRequest`，`multiprotocol_test.go` 545 行 16 个测试函数，本轮实跑 `TestRuntimeChatProtocols` 等为 ok。因此这一节写的不是缺口清单，而是三条要守住的边界——适配器协议声明必须求交（`AgentRuntimeSupports`，14 个生产调用点）、选择在受理时冻结不 failover、`sessionmodel.Direct` 只接受 Messages/Responses 且这一限制同时覆盖开发工作区会话与成员模型桥。另记录五份重复的 provider→协议兜底，并说明它们**都无法推断出 chat-completions**，这个方向是安全的，建议收敛但不动已声明协议的路径。
- §17 新增三行：fork 是否去除、协议选择是否做 failover、`model.ChatModel` 是否收紧为 `model.BaseChatModel`。三行都写明“不改行为”，与“不为用 eino 而改”的前提一致。

**分层纠正与框架选型（本轮新增）**

起因是评审提出“Automation 与服务端 Harness 是不是可以做成一个、是否用 eino 或 agentscope-go 的 DAG 能力统一两者”。结论是**不能合并，但都有该收敛的地方**，据此改了图的画法与一节正文。

- §4.1 架构图原把“既有服务端 Harness”与“Automation Runner”画成两个并列顶层框，读者会理所当然地认为二者可合并。**更正**：Automation 是编排层（持有图、触发、journal、准入），服务端 Harness 是节点执行器（`Runtime` 一次模型-工具循环）。改图为两侧编排层共用 `engine.Run` 子图，Harness 落到 Automation 节点执行器之下。
- 新增 §4.2，把“哪一层该统一”拆成图执行、节点契约、节点执行器三层分别判断，并给出替换成立的四项条件与逐项现状。
- **图执行已经统一，且不该换框架。** `engine.Run` 就是两侧的唯一执行器：`dag/runner.go` 用 `Policy{Parallelism: len(schedule), BatchBarrier: true}`，`automation/engine.go` 用 `Policy{Parallelism: e.parallelism()}`。评审“DAG 编排一样、只是节点执行逻辑不一样”的判断在代码里已经成立。`eino/compose` 在仓库中零引用，且其 channel/stream 值传递模型与 journal、fence、unknown 的要求不一致，替换只有成本没有收益；要借的是 eino 的模型抽象，不是编排。
- **Automation 确实不该耦合 coding CLI。** §4.2 记录证据：`AutomationExecutor` 按 ACP 适配器 `exec.CommandContext` 起 codex/claude/pi，并准备 CLI 专用 `HOME`、`PI_CODING_AGENT_DIR`、`TMPDIR`；而每个节点实际只做“渲染一个提示词 → 发一次 `Prompt` → 解析 JSON”，`Node` 也没有工具字段。约 830 行的组件安装与缓存逻辑对节点语义没有贡献。
- §17 新增三行取舍：图执行不换 eino compose、节点契约合并成一份、Automation 节点改用服务端 Harness（做，但不进 P3 阻塞项，前置是把 `agentruntime` 从 control-plane 下沉到 `libraries`）。
- §1、§4.5 补交叉引用，避免摘要与“不做可插拔 SDK”一节仍暗示要选一个工作流引擎。

**框架选型的第二版判断（本轮更正）**

上一版把“eino 能不能当地基”答成了“要不要用 eino compose 换掉 `engine.Run`”，把编排和 harness 能力当成了一件事。更正后按层分开看，结论是**该借的很多，只是不在编排层**。

- 选型实际只有一个候选。agentscope 的 Go 版仍停留在其仓库 discussion 提案，没有可依赖实现；不存在 eino 与 agentscope-go 二选一。
- eino 已在用，但只用了最外面一层：`schema`、`components/model`、`callbacks` 加三个 eino-ext 适配器。`eino/adk`（v0.9.15 随依赖进入，约 1.4 万行）与 `adk/middlewares` 一行未动。
- **`adk/middlewares` 是真空而非重复实现。** summarization（2211 行）、reduction（2275）、filesystem（1741，含大工具结果外置）、plantask（1404）、skill（1098）、agentsmd（512）合计约 7000 行，均声明支持 `*schema.AgenticMessage`。Fusion 对应位置：无任何上下文压缩（`History` 由调用方给，`validRequest` 超 512 KiB 直接拒绝，Lark 侧按 24 条硬截）；大工具结果直接 `ErrToolOutputTooLarge`；SKILL.md 不解析而交给各家 CLI；AGENTS.md 靠往 `~/.codex/AGENTS.md` 写。
- **`adk` 的 ReAct 循环不借。** `chatmodel.go:1103` 对 `*schema.AgenticMessage` 走 single-shot，注释为“agentic models handle tool calling internally”，同处注明 agentic 路径不支持取消监控与流式重试。Fusion 恰是 AgenticMessage 协议，工具循环在其外层自写，因为要逐调用授权复验、planner policy、预算与 observer。
- **`compose` 的图与 checkpoint 不借**，理由同上一版。
- 未验证的前提已写入正文与 §17：middlewares 服务对象是 `ChatModelAgent`，Fusion 的循环不在 adk 上，复用需按 adk handler 形状直接调导出函数，或先给 `agentruntime` 循环加 handler 插点。因此写为候选，不写为已可省除。

**框架选型的第三版判断：分三类取用（本轮调整）**

上一版把 eino 的取舍写成四种层的判断，但没标清哪些是已定、哪些还是候选，容易被读成“已决定基于 eino 重建 harness”。本轮改为按**取用方式**分类，并补可逆性条件。

- §4.2 改为三类：**一、直接接进来**（`adk/middlewares` 六件，标注为“候选，未验证”）；**二、保持现状**（`schema`、`components/model`、eino-ext 适配器）；**三、不接**（`adk` 循环、`compose` 图与 checkpoint）。一句话结论：**模型层与 harness 中间件基于 eino 扩展，编排层不基于 eino。**
- 补上验证方式与失败分支：拿 `summarization` 压最小样本，通过则按收益排序接入，不通过则该线整体放弃、继续自写。硬接会让 `agentruntime` 长出一层为迁就 adk 而存在的抽象，比自写更贵。
- 补框架内核对比作为“为何只剩一个候选”的证据：agentscope 无官方 Go 实现，第三方移植 `alanfokco/agentscope-go` 非官方且久未更新；eino 泛型贯穿、流式与 checkpoint/interrupt/resume 齐备、middleware 五类 hook。同时记录反向证据：**eino pre-1.0，v0.9.15 已有 13 处 `Deprecated:` 与状态结构版本迁移**，minor 可破坏 API。
- **可逆性来自合同边界，不来自框架内核。** `agentruntime` 根包 eino 引用数为 0，换框架代价被限制在 `agentruntime/eino/` 一个包。§4.6 新增两条门禁：框架类型不得穿过 `agentruntime` 合同；eino 版本变更须显式评审、不随 `go get -u` 漂移。前者是本节所有取舍可反悔的前提，写成检查而不是自觉。
- §17 对应行改为“候选，未验证”，并新增“是否把编排层也迁到 eino compose：不迁”，避免把“基于 eino”外延到编排层。
- 保持不变的两条边界：节点仍必须跑在独立的 Run 级 Sandbox（[Managed Agents 与标准 E2B 沙箱架构](/technical/adr/managed-agents-e2b-architecture.md) 的每 Run 一沙箱隔离结论不因换执行器而变）；Task 的 Stage 不适用同一替换，因为它的执行语义包含工作目录、Git、Gate 与产物。

**结构调整：产品与服务分离（本轮新增）**

- §3 重写为产品架构：对象模型、必须支撑的九类业务场景（S1–S9）、场景与执行形态的对应、员工节点的产品定义、产品边界。原 §3 只有对象表，读者无法从文档看出“这套架构到底支撑什么业务”。
- §4 重写为技术架构：分层、三条必须收敛的共同能力、新增执行类型的准入清单、为什么不对外做可插拔 SDK、复用门禁。核心是把“可扩展、高复用”从愿望写成有现状证据和强制点的约束。
- 结论变化：员工节点与 Automation 委派由“待产品确认、P3 不可开工”改为**本期确定能力**。原先把“定时/事件触发”与“Automation 发起委派”捆在一起当作闸门，但两者可以解耦——节点能力不依赖事件触发，手动与调用式触发即可跑通。因此 §8.1 把阻塞项拆成“能力（做）”与“范围开关（默认关）”，§15 P3 前置条件由四道闸门改为三道工程条件加一项范围开关，§17 对应行同步。
- §11 多跳段落改写：区分“Automation → 员工”（单跳，允许）与“员工再委派”（二级，拒绝）。原先写成“主场景与 `DelegationDepth = 1` 冲突”，实际冲突的只是二级委派。
- §4.3 给出跨模块碎片化的现状证据：十来个互不相认的执行/引用类型（逐个点名列在表中，不写总数）、约 10 个包各写 outbox、16 个生产包各有对账器、两套等待语义。这是“各自为阵”的具体形态，也是收敛的收益来源。

**执行层级更正：Task 与 Automation（本轮新增）**

- §3.3 原按“两条并列执行形态”写 Task 与 Automation。**更正**：Task 与 Automation 都可被触发调度，差别在于 Task **只有创建触发**、是叶子执行，而 Automation **带 Environment**、可被 Agent/事件触发、并可在流程内触发 Task 创建。§3.3 改为执行层级描述，补 S3′（SkyBot → Task）、S6′（Agent → Automation）、S7′（Automation → Task 创建）三个场景，§3.4 对应表同步。
- §7.2 `Invocation` 增加 `targetKind: employee | task`。两类节点在编排层是同一动作——固定目标、冻结输入、派发、等待、按原键取回、校验后推进——不应各造一套合同；同时明确 `environmentBinding` 只允许引用，不允许把父 `RunEnvironment` 快照传给 Task。
- §8.1 由“两种节点语义”改为“三种节点语义”（按配置查 Agent / 委派 Employee / 创建 Task），§8.2 从只写 Employee 节点改为两类外部执行节点，并补 Task 节点四条约束（不继承环境、不改 Task 域权威、复用 `CreateRequest.IdempotencyKey`、走 Task 域入口不经协作域）。
- §15 P3、§16 验收同步补 Task 节点。现状没有“创建 Task”的节点执行类型（`compile.go:185` 拒绝 `ExecutionClass == "job"`），最近的只有 serverless Function（暴露已发布 Flow 为可调用、触发类型仅 `manual`/`http`），属本期新增而非改造。

**等待与恢复语义**

- §8.2 员工节点由"所有分支完成后导出 Run 等待"改为"启动前停住"。原写法与 journal 导出合同冲突，且没有第三种形态——带 running Attempt 的 journal 在现有合同下不能离开环境。改动面与状态表已按新形态重列。
- §8.2 删去"扩展 journal 校验和"的说法。现有 journal 无该字段，若需要属全新设计，不列入首期。
- 新增 §8.4。原方案未区分"在算"与"在等"，而 Run 墙钟不排除挂起时间，导致保留 Runner 等待会把超时传导到并行分支，且与 Run Sandbox ADR 的方向相反。该节把这一取舍显式化。
- §12.3 长工具行由"可用能力"降级为"目标声明"，证据移出表格另段说明。

**产品边界与预算**

- §3、§8.1 曾把“定时/事件工作”与“Automation 发起委派”新增为两条前置产品闸门。**本轮已推翻该结论**：两条被混为一谈，但员工节点不依赖事件触发，手动与调用式触发即可跑通。现改为“能力确定做 + 范围开关默认关”（§4、§8.1），P3 不再有产品闸门。
- §11 更正 `budget_mode=none` 的性质：不是待补的实现缺口，而是已确认的产品决定。闸门表述随之由“补实现”改为“取得产品决定”。多跳委派同理——先撞产品边界，再撞 `DelegationDepth`。
- §17 新增"本期是否包含定时/事件触发的员工委派"一行。

**身份、受众与执行类型**

- §3 统一 SkyBot 与 FusionBot 的身份：同属 `EmployeeInstance kind=root`，原文并列为两类实体易被误读。
- §9 区分群内回复身份与执行身份。原文未区分，会使"群里的员工是谁的"悬空。
- §6 修正 A2A 与"独立 CLI"措辞，使其与现行 ADR 一致。

**授权、隔离与实施约束**

- §13 新增员工执行绕过 Run 级隔离，明确父 Run 的安全论证须排除员工子执行。
- §14 把非聊天执行的授权 fence 从"逐步提取"改为 P3 前置工程；该项涉及 `Turn` 的大量调用者，是独立工程。
- §14 更正"伪造 web_turn"风险的表述：现状下 Automation 无法冒充协作 root，保证来自架构隔离与服务端证明，不是 `SourceKind` 字段。
- §14 补充 Automation 只有一种节点执行类型，`Node.Skills`/`Node.MCPs` 已停用。
- §12 补充四条实施约束：Projects 派发走正式入口、读取侧复验权限、限额单一强制点、费用只取运行时事实。
- §8.2 新增员工提问超时冲突，并选定"父节点不因等待员工回答而延长父 Run"。

**统一工具协议与授权路由**

- 新增 §7.4。该层在 Fusion 已存在（`RuntimeTool` 系列，MCP 是其投影），原提案只在 §5 提到一次，易被误读为需要新建；同时明确**不给协议增加授权字段**，并记录三处真实缺口（2 分钟上限、无持久调用 ID、交互形状单一）。
- 说明该层没有"本地/内网 Hands 设备路由"分支，职责是同一投影面 + 执行端按能力声明选择。

**全文一致性**

- §1 评审方向第 3 条加产品闸门限定，新增第 7 条把"工具层不新建协议"带入摘要。
- §4 架构图补 `RuntimeTool` 投影面节点，各层职责新增"工具层是单一投影面"。
- §5/§6 更正若干现状表述：环境代次指 `RuntimeGeneration`；journal 导出与恢复的精确边界；成员执行为进程内单次执行；结果投递当前只有飞书；`ConnectionRef` 拒绝返回通用 `ErrNotReady`；EmployeeID 委派标为拟新增。
- `proposals/index.md` 索引描述同步，避免从索引看仍像可直接实施。
