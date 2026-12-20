---
type: Domain Model
title: Fusion 产品策略与领域模型
description: 定义产品定位、客户边界、核心领域对象、价值闭环与当前验证阶段。
tags:
- product
- domain
- enterprise
- agent
status: stable
links:
- agent-generated-flow-lifecycle
- workspace-agent-chat-orchestration-and-memory
- architecture-overview
- knowledge-save-and-chat-capture
- role-aware-console-capability-map
- sandbox-local-dag-runtime
- console-workspace-experience
- current-slice-quality-strategy
updated: 2026-11-11
evidence_count: 9
---

# Fusion 产品策略与领域模型

## 当前工作面与观测术语校准（2026-09-29）

用户明确纠正：当前产品不再把 `Agent Session` 作为独立用户概念。此处覆盖旧文档将它作为一级工作面或观测入口的表述；内部原生 Session、兼容类型值和持久身份不因页面术语变化而删除或迁移。

当前 Console 的主要执行入口是 **Fusion Bot、Tasks、Fusion Agents**，**Agent Sandbox** 是运行环境入口。Fusion Bot 中用户理解的对象是对话、消息、项目与参与协作的 Agent；一次处理过程由 Turn 承载。Tasks 中的研发任务由 Workflow 执行，包含 WorkNode 与执行尝试。Fusion Agents 的调度编排对应独立的 Agent Automation Definition、Revision 与 Run，不强制归属于某个对话或研发 Task。

观测应从这些原有业务对象进入，并保留返回原对象的定位。`Trace` 是执行证据，`Span` 是证据中的操作；运行时 Session ID 只在需要诊断时作为技术信息展示。Conversation、Turn、Task、Automation Run、观测 Run 和 Trace ID 不可因显示名称统一而混成同一身份。Chat 发起的 Workflow 用持久提案回执关联，不能把后台 Task 完成状态等同于发起它的 Turn 状态。

竞品的 Session、Thread、Run 或 Observation 只用于描述竞品。Fusion 观测导航与分析模型的改造建议见[Agent / LLM 观测交互调研](/technical/research/agent-llm-observability-ux-benchmark-2026-09-29.md)；本节确认术语边界；最新已确认交互与页面验收要求统一见[可观测性页面设计要求](observability-page-design-requirements.md)，技术实现与待建设能力见[完整技术方案](../technical/adr/task-agent-observability.md)。正式页面接入仍须验收。当前代码还存在 `Agent Sessions` 导航、`agent_session` 类型和旧 workload 值，不能据此宣称 UI 或数据迁移已经完成。

## SkyBot 实时语音退役（2026-11-11）

用户要求移除 SkyBot 实时语音及管理平台中的语音配置交互。旧语音绑定、实时播报和语音控制方案不再是当前产品目标；历史记录保留，普通聊天执行及其他音频能力的边界见[退役决策](/technical/adr/skybot-realtime-voice-retirement.md)。

## 成员边界确认（2026-09-23）

用户确认：成员管理中的成员均为真实用户，对应下文 User、Organization Membership 和 Workspace Membership；不再采用“服务用户”作为成员类型。Agent 执行身份不属于成员目录，不使用助手生命周期解释成员的管理限制。成员账户统一遵循平台授权与自身账户保护规则。

旧接口中的机器身份记录仅作为兼容数据排除，不改写为真实用户，也不在本轮删除历史身份。

账户禁用保留成员关系、可恢复。账户删除撤销所有成员关系及登录访问，保留带删除时间和操作者的永久墓碑与历史业务引用，不能通过启用恢复；删除后释放邮箱，允许使用同邮箱创建全新 UUID 的账户，旧权限、身份绑定、会话和私有数据仍归原 UUID，不因邮箱相同转移。未删除账户（包括禁用账户）继续独占邮箱，忽略大小写。移出 Workspace 仅撤销当前 Workspace 成员关系，不影响平台账户。页面实现与预览边界见[Console 前端规范](/technical/adr/console-frontend-design-system.md#成员管理单表与详情2026-09-23)。

## AgentBot 个人 Project 术语补充（2026-09-18）

**个人 Project**：User 在当前 Workspace 下的长期工作对象，拥有固定目录、项目说明、共享项目记忆及多个会话。项目内共享仅发生在自己的会话间，不等于团队项目或 Git 仓库。

**项目工作目录**：同一 Project 的多个会话共同使用的实际文件目录。会话可以同时工作；该目录不代表共享聊天历史或共享原生会话身份。

**项目记忆**：属于一个 Project、带来源的事实、决策、有效经验与问题线索。它区别于个人通用偏好、Agent 通用 Skill 与完整会话档案。

以上为用户已确认并已实现的个人开发机项目语义。下文既有 Conversation Workspace 的单会话路径适用于无项目会话；项目会话按[个人项目 ADR](/technical/adr/bot-personal-projects.md)共享项目目录，保留独立上下文。原材料中的 Cowork Projects 已统一归入 AgentBot 的个人 Project 与 Agent Session 语义。

## 产品命题

SkyMythos 是面向企业私有化部署的自主研发平台；当前仓库、协议、数据库键与 Kubernetes 资源继续保留 `fusion` 兼容标识。平台把需求或技术设计与代码仓库作为输入，通过版本化研发 Flow 驱动隔离的 Agent Session，最终产出经过确定性检查、可审查且可交付的代码变更与 PR/MR。

产品覆盖的核心区间是“需求/设计到代码交付”，与 GitLab、Jenkins、Argo CD 等代码协作、测试和发布系统协作，不以替代完整 DevOps 工具链为目标。新功能开发是一等入口；CI 失败和线上故障修复是共享工程执行底座上的后续触发器，不应反向把产品定位收窄为故障修复工具。

## 目标客户与边界

- 目标客户是需要在自身网络、身份、代码和凭据边界内使用 Agent 完成研发工作的企业。
- 交付形态以纯私有化为前提；核心控制面、Sandbox、模型接入、Artifact 与遥测链路均能在客户环境独立运行。
- 默认策略追求端到端自治，但 Flow 可以显式启用提问、审批或强制介入；人机协作是策略能力，不是所有任务的强制步骤。
- Prompt、Skill 与 Agent 自律不构成安全边界。外部副作用、企业凭据和高风险写操作必须由平台策略及受控工具约束。

## 核心领域对象

| 对象 | 职责 | 关键约束 |
|---|---|---|
| Organization | Workspace 上层的唯一企业与团队治理边界 | 一套部署恰好一个 Organization；不提供多 Org 创建、切换或归档语义 |
| Organization Membership | User 的平台角色 | 角色为 Admin、Operations、Member；Admin 与 Operations 运维等权，Admin 只额外治理团队成员和 Workspace 分配 |
| User | 部署内稳定的人类账户 | 使用 UUID；本地账户只能以唯一邮箱登录；属于唯一 Organization，外部身份不按邮箱自动合并 |
| IdentityLink | Org 内 User 与当前或历史企业登录身份的绑定 | 活跃绑定在 `(org,user)` 与 `(org,provider,tenant,subject)` 两侧均唯一；切换 Provider 保留 inactive 历史并要求显式重绑 |
| Workspace | Organization 内 Task、Flow、私有能力和 Connector 的逻辑组织与权限范围 | 明确属于一个 Org；不与仓库绑定；每个 Task 只属于一个 Workspace；成员可创建私有 Workspace |
| Workspace Membership | User 在一个 Workspace 内的授权 | 角色为 Admin、Member 或 Viewer；系统管理权不自动获得 Workspace 会话、项目等数据权，平台 Admin 仅按[资源维护分档](/business/resource-lifecycle.md)操作普通资源 |
| Public Workspace | Organization 的共享系统 Workspace | 全部署唯一且不可删除；Organization 激活成员自动为 Member，Admin 管理其 Workspace Admin |
| Project | Workspace 内围绕持续工程目标组织 Repository、Task、Knowledge 与 Decision 的长期范围 | 不等同于仓库；可以关联多个 Repository |
| Repository | Project 关联的独立版本化代码库 | 仓库事实由自身 `.context-kg/` 随 Git 演进 |
| LLM Gateway | 企业批准的模型端点和上架模型目录 | Admin 与 Operations 维护地址与模型，不保存或代填成员消费 Key |
| User LLM Credential | 用户访问一个 Gateway 的私有凭据 | 以 User 与 Gateway 唯一；可跨该用户有权访问的 Workspace 使用 |
| Platform LLM Credential | 平台 Agent 访问一个全局 Gateway 的托管凭据 | Admin 与 Operations 管理；普通成员不可读取或写入，Workspace Agent 不 fallback 到 User LLM Credential |
| Conversation | 一个 User 在一个 Workspace 中的连续对话容器 | 内部仍有 `assistant_chat`、`agent_session` 等兼容类型；这些字段不作为当前产品工作面分类 |
| Platform Assistant Chat | 用户与部署级 Platform Assistant 的平台问答、页面解释和行动建议会话 | 可使用 Workspace 上下文，但不绑定个人开发机、AgentBot Selection 或 Conversation Workspace |
| Agent Session（历史叫法） | 旧文档对 Bot 工作对话的称呼；不再作为独立用户对象或导航入口 | 当前按 Fusion Bot 对话表达；内部原生 Session 与兼容类型仍保留各自执行和身份边界 |
| Conversation Workspace | Bot 工作对话所关联的执行目录上下文 | 旧独立目录合同使用 `/workspace/sessions/<workspace-id>/<conversation-id>/`；当前项目绑定与共享目录以 [Bot 项目 ADR](/technical/adr/bot-personal-projects.md) 为准，不是新的 Sandbox、PVC 或 Workspace 资源 |
| AgentBot Selection | 对话执行所绑定的受治理 AgentBot 身份与 revision | 不是 Agent Bot Server 进程、Pod 或副本；主执行身份与协作 Agent 成员分别处理，不以新建 Agent Session 解释用户动作 |
| Platform Assistant | Fusion 部署级、在 Platform Assistant Chat 中理解意图、组装上下文、解释平台并提出平台行动的 AI 助手 | 可在 Workspace 上下文中工作但不归 Workspace 所有；不取代 AgentBot、Workflow、Agent Sandbox 或 Agent Run/Session 的执行 Agent |
| Agent Turn | Conversation 中一次持久化、可恢复且具有冻结模型、上下文和预算的处理过程 | 不是一条同步 HTTP 请求，也不是 Stage Attempt |
| Agent Event | Agent Turn 的追加式文本、工具、审批、资源、用量和终态事实 | Chat Message 只是其用户可读投影，不能覆盖原始事件 |
| PersonalContext | Turn 或 Task 实际消费的 Agent Profile 与 Personal Memory 不可变投影 | 不包含 Project Knowledge、原始 Session Archive 或 Secret |
| ActionProposal | Platform Assistant 形成、尚未产生业务副作用的结构化行动 | 必须经确认或审批后由 ActionExecutor 调用领域服务 |
| TaskSpec | Task 创建前解析完成的不可变执行规格 | 冻结创建者、Workspace、仓库、初始 Flow Snapshot、Stage、模型、OpenCode、能力版本与输入摘要；不含 Secret |
| Task | 一次冻结输入后的研发执行 | 绑定一个 TaskSpec 和一个 Sandbox；创建后异步进入运行状态机 |
| Agent Automation Definition / Revision | Fusion Agents 中的自动化定义与发布快照 | 独立于研发 Task 的 Flow 资产；现行合同见 [Automation 编排 ADR](/technical/adr/automation-task-orchestration.md) |
| Automation Run | 基于自动化定义版本发起的一次运行 | 保存节点尝试与结果；不强制创建 BotConversation 或普通研发 Task；不等同于观测 Run 或 Trace ID |
| Sandbox | 一个 Task 的隔离运行边界 | 一 Task 一 Sandbox Pod；内部持有 Supervisor、OpenCode、DAG、Session 与运行期 Artifact |
| Personal Development Environment | 一个 User 在当前部署中唯一的个人开发机运行身份 | 以 `user_id` 全局唯一；可启动、停止或因空闲退出，不能按 Workspace 重复创建 |
| Personal Development Workspace | Personal Development Environment 的持久化数据身份 | 一个 User 对应一个 Kubernetes PVC；持久化 `/workspace` 与 `/home/fusion`，Stop、Pod 重建和控制面重启不得更换或删除该卷 |
| Managed Development Service | Personal Development Environment 中由平台随运行模板托管的稳定服务入口 | 当前为 Workspace API、Web Terminal 与 SSH；端口、协议、暴露和健康探测由冻结 Managed Service Manifest 统一定义，不等同于用户应用端口或公网开放 |
| Managed Service Health | Managed Development Service 经调用方真实协议路径得到的时效状态 | 与开发机 lifecycle 独立；支持 healthy、unhealthy、checking、unknown，公共投影不泄露 Pod IP 或原始网络错误 |
| Development Port Forward | User 为开发机内用户应用显式创建的受治理端口映射 | 当前未实现；不得通过扫描监听端口自动创建，也不能混入 Managed Development Service 清单 |
| Flow | 用户或平台维护的可复用研发过程资产 | 以结构化 Stage Invocation 形成 DAG；Draft 可编辑，Release 不可变 |
| Generated Flow Snapshot | Agent 根据单个 Task 生成的临时执行计划 | 只属于 Task，按 Revision 和摘要冻结；不自动进入 Workspace Flow 列表 |
| Marketplace Asset | Employee、Task Flow、Task Node、Skill 或 MCP 的稳定资产身份 | 工作区与公开两档可见性，当前内容保存即用，见[资源保存与可见性](/business/resource-lifecycle.md) |
| Asset Maintainer | 当前维护 Workspace 内获授权编辑权威 Draft 的 User | Workspace Member/Admin 共享编辑并保留创建与编辑审计；删除按创建者、Workspace Admin、平台 Admin 分档，见[资源权限](/business/resource-lifecycle.md) |
| Flow Release | Flow 的不可变发布版本 | 在稳定 Asset 身份下使用全局 SemVer；`latest` 只是可移动别名 |
| StageTemplate | 可复用的 Agent 能力定义 | 只描述 Runtime、模型、Prompt、Skill、MCP 与 Unit Gate，不保存某个 Flow 节点的数据连线 |
| Capability | Marketplace Asset 中可被 Agent 装配的 Skill 或 MCP 内容类型 | 保存即用，保留自身 Bundle、Schema、Credential 与物化合同 |
| CapabilityRelease | Capability 的不可变发布版本 | 使用 SemVer、内容摘要和发布状态；`latest` 只是可移动别名 |
| CapabilityLock | Task 实际使用的精确能力集合 | 在 Task 创建时解析版本与摘要；Sandbox 不再自行解析外部浮动版本 |
| RegistryProvider | 外部 Marketplace 的可插拔导入适配器 | 只负责发现与导入，不能绕过 Local Registry 直接向 Sandbox 分发 |
| Connector Slot | MCP 或 StageTemplate 声明的逻辑企业资源需求 | Capability 不绑定具体实例；Task 创建时映射到当前 Workspace Connector |
| Capability Resolution Journal | Sandbox 内追加式记录的实际能力解析结果 | 初始结果来自 CapabilityLock；仅记录显式 Rework Skill 刷新，不回写 TaskSpec |
| Stage Invocation | Flow 中的一次能力调用 | 唯一定义节点 ID、Input 来源、Output、Artifact 路径和依赖 |
| Stage Session | 一个 Stage Attempt 的 Agent 执行现场 | 每个 Stage 都是独立 Agent Session；确定性命令属于 Unit Gate |
| Attempt | Stage 的一次不可变执行版本 | 成功后冻结 Artifact；Retry 与 Rework 分开计数 |
| Artifact | Stage 间正式交接的数据 | 由名称、路径、大小与摘要标识；下游不能修改上游版本 |
| Git Connector | 部署级 Git 服务目录项 | 管理员全局配置 Provider、实例地址、API 地址、CA 与网络策略；不包含任何用户 Token，也不随 Workspace 重复创建 |
| User Git Credential | 用户访问一个 Git Connector 的私有 Token | 以 User 与 Git Connector 唯一；可跨该用户有权访问的 Workspace 使用，Token 加密保存且不进入 TaskSpec |
| Enterprise Connector | Organization 级 IM 应用配置、成员内容 Grant 与 Workspace 外部资料导入 | 唯一 Organization 可保存多个 Provider 配置但只能激活一个；Grant 与同步必须冻结 Org、外部 Tenant 和配置 revision |
| Knowledge Space | 具有独立权威、版本历史和访问边界的长期知识范围 | 分为 Repository Knowledge 与 Project Knowledge，不把搜索索引当作权威 |
| Knowledge Revision | Knowledge Space 的一次原子、可追溯且可回滚修改 | 由 Knowledge Compiler 归并主题页面，不按 Task 追加流水账 |
| Knowledge Access Policy | Task 调用实时 Recall 的最小授权委托 | Task 创建时绑定 Subject、Org 与 Workspace；每次 Recall 重新检查 Scope、Grant 和最新 `ready` 版本 |
| Knowledge Recall Skill | Agent 在 Sandbox 内调用实时 Knowledge Recall 的系统能力 | 由控制面提供只读接口并封装为系统 Skill；精确 Skill 版本随 TaskSpec 固化、向全部 Stage 注入且不可由 Flow 移除 |
| Decision | 由人确认并改变 Project 方向、约束或取舍的特殊 Knowledge | Project Knowledge 是唯一正文权威，保留替代和撤销关系 |

## 价值闭环

```text
需求/技术设计 + 仓库
        ↓
冻结 Task 输入与选定或生成的 Flow/能力版本
        ↓
通过只读 Knowledge 接口与系统 Skill 实时召回授权内容
        ↓
Sandbox 内并行 Stage Agent Session
        ↓
Artifact 契约 + Unit Gate + 定向 Rework
        ↓
Git 变更、验证结果、交付摘要与 MR
        ↓
Knowledge Compiler 归并 Repository / Project Knowledge
```

产品差异不只来自“能调用模型”，而来自五个组合能力：可版本化且可由 Agent 按任务生成的研发流程、隔离且可治理的执行环境、以 Artifact 为中心的确定性交接、保留原生 Coding CLI 体验的实时工作台，以及把多次 Task 认知持续归并并在后续 Sandbox 中重新调用的 Project Knowledge 反馈闭环。普通用户默认只描述任务，平台在 Preflight 中优先复用市场 Flow，无法适配时生成可审计的临时 Flow；用户仍可自行定义 Flow，或把验证过的临时 Snapshot 固化为市场 Draft。完整生命周期见 [Agent 动态编排与 Flow 市场固化生命周期](/technical/adr/agent-generated-flow-lifecycle.md)。

Knowledge 必须同时具备治理面和执行面：用户维护与审阅 Knowledge，Agent 则通过只读系统 Skill 在 Task 执行时实时查询最新 `ready` 内容；每次调用重新检查 Subject、Organization、Workspace、Scope 和 Grant，并保存检索证据。只有存储或 Console 页面、没有 Sandbox 消费接口，都不构成完整 Knowledge 产品。Knowledge 子域见 [Knowledge 保存与 Agent Memory 边界](/technical/adr/knowledge-save-and-chat-capture.md)，运行时边界见 [Sandbox 内 DAG 与 Stage 运行时](/technical/adr/sandbox-local-dag-runtime.md)，Console 信息架构见 [Fusion 桌面工作台体验](/technical/adr/console-workspace-experience.md)，当前实现与目标架构的对应关系见 [Fusion 系统架构与技术决策地图](/technical/architecture-overview.md)。

当前 Fusion Bot 以对话、项目和协作 Agent 组织工作，使用异步 Agent Turn 表达一次处理。项目可关联多段对话和共享文件上下文，不能继续假定每段对话都对应一个独立 Agent Session 工作面；当前目录与项目边界见 [Bot 项目 ADR](/technical/adr/bot-personal-projects.md)。`assistant_chat`、`agent_session` 等旧类型继续承担各自兼容与权限边界，历史合同见 [Workspace Agent 对话编排、Eino Runtime 与 Memory 边界](/technical/adr/workspace-agent-chat-orchestration-and-memory.md)，不据此新增用户分类。实际共享环境副作用仍由既有领域服务治理。

## 产品工作面

产品不再只有 Task 工作台。所有能力共用唯一 Organization、Workspace、账号、权限、模型、Git、Connector 与运行时底座，但面向不同工作目的组织为三类视角：

- Member 以 Fusion Bot、Agent Sandbox、Tasks、Fusion Agents、Knowledge、Memory、Marketplace 与个人 Connector 完成日常研发；
- Workspace Admin 在 Member 能力之上管理被授权 Workspace 的成员、用量、成本、内容授权与配额，但不因此获得平台运维能力；
- Operations 在 Member 能力之上管理 Workspace 生命周期、Provider/Sandbox、平台遥测、企业 IM、LLM Gateway、Git、Marketplace、LightRAG 模型与 Connector 暴露策略；
- Admin 拥有与 Operations 完全相同的平台运维能力，只额外治理 Organization 团队成员、平台角色和 Workspace 分配。

这些视角只改变信息架构，不改变 RBAC。完整路由、用户结果与真实权威映射见 [SkyMythos 角色化 Console 能力地图](/business/role-aware-console-capability-map.md)。

## 非目标

- 不建设通用 CI/CD、代码托管或生产发布平台。
- 不把 DAG 大画布作为统一产品中心；用户从 Fusion Bot 对话、Tasks 任务或 Fusion Agents 自动化进入具体工作，执行图按需解释过程。
- 不为所有 Coding CLI 维护同质化的第一方适配矩阵；正式首版只收敛 OpenCode。
- 不将完整 Agent 对话或按 Task 排列的摘要当作长期 Knowledge；长期认知必须经过综合、带来源并进入 Repository 或 Project Knowledge Space。

## 当前验证阶段

仓库当前已经形成可运行的本地与 OrbStack 纵向切片：Control Plane 的主要领域权威进入 PostgreSQL，Knowledge 正文与索引进入 LightRAG，Task 在 Agent Sandbox 中通过 Runner V1、真实 ACP Coding Driver、DAG、Artifact、冻结 Stage 文件、Diff 与 PR/MR 发布链执行。Chat、Serverless、个人账号、团队治理和平台配置已经具备真实 API 与持久化链路；开发机虽已有 Provider 创建、启动、停止和删除链路，但实例权威仍位于 Sandbox CR annotation，工作目录仍为 `emptyDir`，个人唯一实例、PVC 身份与自动空闲停止尚属目标合同。

这不等于生产版本完整交付。当前仍需分别确认高可用、外部企业配置、生产安装升级，以及每项能力的认证业务 E2E；受控 fixture 的全路由浏览器验收、集群 smoke 或单个真实 Task 都不能互相替代。统一声明边界见 [当前纵向切片质量策略与验证边界](/quality/current-slice-quality-strategy.md)。

## 证据

- `README.md`：产品定位、本地闭环能力与未实现边界。
- `context-kg/technical/adr/sandbox-local-dag-runtime.md`：运行时、权限、Artifact、Retry/Rework 和数据生命周期决策。
- `context-kg/technical/adr/console-workspace-experience.md`：Workspace、Task、Flow、Stage、Marketplace、Connector 与 Session 体验决策。
- `context-kg/technical/adr/knowledge-save-and-chat-capture.md`：Project、Knowledge Space、Memory Compiler 与 Knowledge Snapshot 决策。
- `components/control-plane/internal/bootstrap/application/main.go`：当前 PostgreSQL 领域仓库、外部数据面与运行服务组合根。
- `components/console/web/src/app.tsx`、`components/console/web/src/components/product-shell.tsx`：当前路由与角色化工作面。

## 相关页面

- [Marketplace 定义导入与运行配置边界](/technical/adr/marketplace-asset-ownership-promotion.md)
- [Agent 动态编排与 Flow 市场固化生命周期](/technical/adr/agent-generated-flow-lifecycle.md)
- [Workspace Agent 对话编排、Eino Runtime 与 Memory 边界](/technical/adr/workspace-agent-chat-orchestration-and-memory.md)
- [Fusion 系统架构与技术决策地图](/technical/architecture-overview.md)
- [Knowledge 保存与 Agent Memory 边界](/technical/adr/knowledge-save-and-chat-capture.md)
- [SkyMythos 角色化 Console 能力地图](/business/role-aware-console-capability-map.md)
- [Sandbox 内 DAG 与 Stage 运行时](/technical/adr/sandbox-local-dag-runtime.md)
- [个人开发机唯一身份、持久化工作区与空闲生命周期](/technical/adr/personal-development-environment-persistence.md)
- [Fusion 桌面工作台体验](/technical/adr/console-workspace-experience.md)
- [当前纵向切片质量策略与验证边界](/quality/current-slice-quality-strategy.md)


## 云端执行环境

每个用户只有一个持久个人开发环境。Agent Sandbox 只开放平台管理的云端环境，本地机器 Connector 已停用。Workflow 使用平台 Sandbox 执行；任务 Sandbox 的数量与个人开发环境的唯一性分别约束。参见[云 Sandbox 唯一执行模式](../technical/adr/cloud-sandbox-only-execution.md)。
