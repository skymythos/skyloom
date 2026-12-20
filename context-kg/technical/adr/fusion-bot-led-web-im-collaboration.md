---
type: Architecture Decision
title: Fusion Bot 主导的 Web 与 IM 自动角色协作技术方案
description: 定义固定 RootBot、个人角色能力配置、会话到 Work 上下文路由、自动组队、IM 与 Web 统一会话、人为分享及版本化协作交付的完整技术合同。
tags: [fusion-bot, managed-role, collaboration, conversation, work, web-chat, im, sandbox, skill, mcp, review]
status: draft
updated: 2026-11-04
sources:
  - id: managed-role-contract
    resource: /components/control-plane/internal/asset/library/agent_content.go
    title: 角色发布版本及固定 Skill/MCP 引用
  - id: current-main-tools
    resource: /components/control-plane/internal/bot/collaboration/runtimebridge/tools.go
    title: 当前发现、待确认推荐及已确认成员委派工具
  - id: collaboration-root
    resource: /components/control-plane/internal/bot/collaborationrun/domain.go
    title: 协作根任务与固定参与者合同
  - id: current-coordinator
    resource: /components/control-plane/internal/bootstrap/application/role_auto_runtime.go
    title: 当前 IM 协调者激活、已有成员选择与回传
  - id: root-authority
    resource: /components/control-plane/internal/bootstrap/application/role_auto_authority.go
    title: Web/IM 真人来源证明与参与者复核
  - id: role-im-executor
    resource: /components/control-plane/internal/channel/roleexecution/executor.go
    title: IM 会话准备、独立成员绑定与持久执行意图
  - id: role-im-target
    resource: /components/control-plane/internal/bootstrap/application/role_im_targets.go
    title: 当前用户的个人 Sandbox 与运行代次校验
  - id: role-bot-binding
    resource: /components/control-plane/internal/channel/rolebot/service.go
    title: 角色与渠道 Bot 的绑定、可用状态及管理权限
  - id: managed-capability-preparation
    resource: /components/control-plane/internal/bootstrap/application/managed_role_preparation.go
    title: 角色能力快照及当前 MCP 接入限制
  - id: member-runtime
    resource: /components/agent-runner/internal/execution/managed/member_execution.go
    title: 独立成员会话、Skill 物化与 MCP 运行配置
  - id: im-neutral-contract
    resource: /libraries/imgateway/message.go
    title: 渠道中立的来源、聊天、话题和 Bot 身份合同
  - id: feishu-group-management
    resource: https://open.feishu.cn/solutions/detail/groups?lang=zh-CN
    title: 飞书官方应用机器人加入群组方案
  - id: slack-invite
    resource: https://docs.slack.dev/reference/methods/conversations.invite/
    title: Slack 邀请成员接口、权限及 App 可加入性约束
  - id: local-conversation-access
    resource: /components/control-plane/internal/bot/chat/local_conversations.go
    title: Web 与 IM 可复用的 Runner 会话访问及事件读取
  - id: root-admission
    resource: /components/control-plane/internal/bot/collaborationrun/service.go
    title: 当前参与者准入与 Root 创建约束
  - id: root-completion
    resource: /components/control-plane/internal/bot/collaborationrun/postgres.go
    title: 当前收尾、取消与持久工作状态
  - id: participant-schema
    resource: /components/control-plane/internal/bot/collaborationrun/migrations/001_collaboration_runs.sql
    title: 当前参与者唯一键与历史委派约束
---

# Fusion Bot 主导的 Web 与 IM 自动角色协作技术方案

## 2026-10-03：Web 群会话阶段性收敛为只读投影

用户确认 Web 群会话目前仅查看同步的 IM 群记录。此决定覆盖本文及关联方案中 Web 群发送、定向员工、执行与成员管理的设计；个人 Web 会话继续保持原有交互。

- 群目录不提供新建，统一显示“仅查看”。详情以紧凑标题、只读状态、同步状态与刷新入口组织；消息占用剩余工作区，底部仅保留“请在 IM 群中继续交流”的提示。
- 移除群输入框、发送、回复、编辑删除、员工选择、执行配置和成员权限表单。保留真人/主管/员工身份、所属用户、引用展开、复制、已有投递事实与权限范围内的自动补齐。原始群/话题 UUID 不作为主界面说明。
- Web 群命令 create/send/revise/execute/set-member 保留兼容路由并返回 HTTP 403 `groupchat.web_read_only`，在解码和领域副作用前拒绝。不是把持久群成员权限改为只读，IM 准入与执行继续使用原有授权。
- IM 入站、Agent 结果、共享事件日志、Runner 上下文补齐、群权限撤销与重新校验保持原链路。投影不需要读取员工调用目录或启动个人 Sandbox，也不引入代码/仓库同步。
- 验收区分只读 Web/API、内部群历史同步以及真实 IM 新消息；本轮不向真实群发送测试消息。

## 1. 目标、决定与证据范围

用户只向 Fusion Bot 表达工作目标。Fusion Bot 自动发现适合的专业角色，按本人的能力配置准备成员、分配工作、跟进依赖、组织审查并交付。用户也可以直接与某个专业成员交流。IM 与 Web 是同一套会话和工作能力的入口。

本文保留已确认的产品合同和实施方案。首次方案基线为 2026-10-01 的 HEAD 8cb5b1b6b24e61967f0357cd2de01f4e80ac8937；实施 worktree 基线为 790f5ca22282dd5a7bff1d6f43ae54b87422464a。2026-10-02 曾记录 P0–P5 本地实现与门禁完成，但原本地实施验收页已缺失，本次未在 Git 历史中找到该页，不能继续将其作为可复核的通过证据。当前职责与实现入口见 [数字员工与群协作最终方案](employee-current-configuration.md)；本文不证明当前部署或真实供应商/模型业务验收。

### 1.1 已确认的产品规则

1. Fusion Bot 始终是每个用户的 RootBot / 主 Agent，负责整体交付。专业角色不会因被直接点名或拥有 IM Bot 而成为新的主协调者。
2. RootBot 长期存在，具体 Work 按需求建立。普通问答不强制创建 Work；首次工作可以只有 Fusion Bot、零个专业成员。
3. 用户无需先选角色、配置 Workflow 或逐个确认成员。Fusion Bot 在当前任务授权内连续完成发现、准备、加入、委派和跟进，必要资料或资源授权缺失时才处理缺失项。
4. Web 默认直接向 Fusion Bot 表达需求，无需 @。IM 私聊同样如此；群内首次触发遵守供应商可识别入口，已关联话题内续聊无需反复 @。群里无关消息不自动成为任务。
5. 同一个托管角色可以被多个人使用。角色发布身份统一，每个人的 Fusion Bot 保存自己的 Skill/MCP 使用配置和业务连接；实际执行使用本人的 Sandbox、会话、记忆和权限。
6. 本次能力配置差异指不同使用者的个人配置，不要求同一 Work 同时运行同一个角色的多套配置。
7. 其他 Fusion Agent 托管角色由 Fusion Bot 调度。人可直接 @ 或选中成员交流，影响工作的需求变更必须进入同一 Work 并通知主协调者。
8. IM 中发现与角色关联的 Bot，在供应商允许且已有权限范围内自动加入当前群进行交流；缺少独立 Bot 或无法入群不阻断内部专业执行。
9. 会话路由的核心是找到当前用户、当前 Work、目标成员及其执行上下文。渠道 Bot 名称、群成员关系和回调先后顺序不能决定执行归属。
10. IM Bot 会话自动出现在本人 Web Bot Chat，打开和续聊使用同一 Conversation、Work 和成员上下文，不需要额外授权一次“同步到本人 Web”。
11. 私聊内容由人选择后 share 到群。选中的内容和版本构成分享范围；群侧从共享内容开始，后续按当前权限处理，原私人历史和记忆留在原会话。已完成的 share 无需重复确认同一范围。
12. 整项工作完成需要覆盖待招募、待派发、正在执行、待输入及主 Agent 后续处理；成员完成不直接等于整体交付完成。
13. 成员正常替换保留历史，不因历史成员退出误撤销整项工作。审查结论必须绑定确定的需求和产物版本，变更后重新核对受影响部分。
14. Agent Hub 当前仅发现和新招募 Fusion 托管角色。外部 A2A 与未知第三方 Bot 不进入本次自动组队范围。
15. 经验沉淀沿用授权证据与既有候选、维护和发布流程，以团队经验和贡献表达；任务完成不会自动修改共享角色或复制人的身份。

### 1.2 与既有决定的关系

沿用 [全局角色 IM Bot 方案](global-role-im-bot-collaboration.md) 最新决定：群不绑定一个 Workspace；逐个真人解析本人资源；唯一 Workspace 可自动开始；普通会话不强制项目；群中发起的工作默认回复原群；既有显式关闭群投递的设置保持有效。不恢复历史的全群预绑定、额外群分享卡或 Bot 企业必须等于登录企业的限制。

本文覆盖 [既有协作方案](agent-hub-a2a-role-agent-collaboration.md) 中新任务默认“推荐后集中人工确认”和“专业角色可以作为根协调者”的流程。历史 pending 推荐不自动批准，历史在途任务不静默迁移。本人 Web 打开 IM 会话的默认同步规则也覆盖首次草案中仅靠显式跨端绑定的描述；不同独立会话不按内容相似性自动合并。

角色使用配置遵守 [平台统一运行配置决定](workspace-sandbox-runtime-overrides.md)，不恢复 Workspace 对 Sandbox 集群、镜像、资源和生命周期的覆盖。聊天与事项交互复用 [统一交互合同](assistant-im-interaction-technical-design.md)，不另建审批引擎。

## 2. 方案基线、适配点与实施范围（2026-10-01）

下表仅记录方案形成时的基线与适配范围，不作为当前实现清单；当前实现需按 [最终方案的实现与证据](employee-current-configuration.md)及对应源码重新核对。

| 能力 | 方案基线 | 实施适配范围 |
| --- | --- | --- |
| 专业角色发现 | agent_hub_search 可搜索可用发布角色 | 本人的配置适配、必要连接、执行就绪和渠道参与条件 |
| 自动招募 | agent_hub_recommend 返回 pending；delegate 面向已确认成员 | 新请求自动准备并加入的领域命令，保持旧推荐语义 |
| Root / Work | collaborationrun 有参与者、委派、恢复和取消 | 固定主 Agent，允许零专业成员开始，支持集合修订 |
| IM 自动协作 | 当前准备偏向已有成员，可激活托管角色协调者 | Fusion Bot 统一主入口，以及首次发现和加入新成员 |
| 个人能力配置 | Release 固定能力引用；Runner 物化成员 Skill/MCP | RoleUseProfile、能力槽合同、冻结快照及独立上下文 |
| MCP 认证 | 托管角色准备路径目前拒绝本地和需要连接器/凭据头的 MCP | authenticated Remote MCP；本地 MCP 单独后续设计 |
| IM 会话基础 | roleexecution 准备本人 Conversation 和 MemberSession | 多 Bot 对同一 Work 的可信关联与完整来源记录 |
| Web 历史与事件 | AgentBot 使用 Runner SQLite，控制面提供历史及事件入口 | IM 来源呈现、自动列表可发现性、跨端续聊与协作状态汇总 |
| 跨端来源证明 | 当前 ProveRoot 分开识别 Web Turn 与 IM Message | 已绑定 IM Conversation 的 Web 输入受理与来源证明适配 |
| 成员替换 | 当前复核所有 participant，退出成员不可执行 | 当前成员与历史绑定分离，旧委派真实停止后再切换 |
| Work 收尾 | FinishRoot 检查 active_count、continuation 和主激活 | 增加招募/派发/变更待处理检查及版本一致的交付判定 |
| Bot 关联与入群 | rolebot 有绑定与连接状态；渠道有各自适配 | 中性参与端口、入群事实核对和成员署名降级 |
| 平台 Main Bot 渠道 | 最新 ADR 记录逐用户群入口限当前飞书平台连接 | Lark/飞书及 Slack 分别核对 Main、角色 Bot 和真实双端闭环 |

零专业成员是现有 OpenRoot 的接口适配问题，RootBot 始终存在，不属于架构启动循环。不同用户的 Profile 差异不冲突于现有 root_id + agent_id 唯一约束；替换生命周期另行适配。跨 Bot 场景主要补可信 Work 路由，不要求合并所有连接的会话和群受众 ID。

源码证据入口：[主 Agent 工具](../../../components/control-plane/internal/bot/collaboration/runtimebridge/tools.go)、[Root 准入](../../../components/control-plane/internal/bot/collaborationrun/service.go)、[Root 收尾](../../../components/control-plane/internal/bot/collaborationrun/postgres.go)、[来源与参与者复核](../../../components/control-plane/internal/bootstrap/application/role_auto_authority.go)、[IM 执行准备](../../../components/control-plane/internal/channel/roleexecution/executor.go)、[本地会话访问](../../../components/control-plane/internal/bot/chat/local_conversations.go)、[能力准备](../../../components/control-plane/internal/bootstrap/application/managed_role_preparation.go)。

## 3. 总体架构、存储与运行生命周期

### 3.1 模块归属

复用当前 Control Plane 和 agent-runner。Fusion Bot 调度属于协作应用能力，CLI 执行属于 Runner；不增加每个 Bot 独立部署的调度服务，不替换现有执行内核。归属遵守 [Control Plane 边界](control-plane-product-module-boundaries.md) 与 [Runner 边界](agent-runner-module-boundaries.md)。

| 模块 | 职责 | 权威归属 |
| --- | --- | --- |
| Web / IM Adapter | 入站验真、消息规范化、卡片、成员操作和投递回执 | 渠道原始事实及接入记录 |
| Channel Conversation Router | 恢复真人身份，定位 Conversation / Work / 成员，裁决重复入口 | Control Plane 路由、绑定、接入 receipt |
| Fusion Bot Runtime | 理解目标、发现成员、分工、评估、请求变更和最终交付 | 本人主原生会话；受限调度工具 |
| Collaboration Application | Work 准入、招募、委派、需求版本、成员生命周期和收尾 | Control Plane 协作控制元数据 |
| Agent Hub / Capability / Connector | 角色 Release、个人 Profile、能力制品、连接与凭据解析 | 原资产、能力和连接领域 |
| Environment / Execution Router | 本人执行目标、代次、受管目录、按需唤醒 | 环境与目录领域 |
| agent-runner | Conversation/Turn、主/成员原生上下文、能力物化、执行账本和恢复 | 本人 SQLite 与原生状态 |
| Interaction / Delivery | 原问题、审批、产物投影、渠道通知与回执 | 原业务对象及可靠投递记录 |

Control Plane 可读引用与授权投影，但不持久复制原生 CLI 私有上下文。成员聊天的本地权威、角色发布的资产权威和主调度的 PG 控制元数据各自保持单一来源。

### 3.2 存储边界

遵守 [AgentBot 会话权威](agentbot-development-local-conversations.md)：

- 本人的 Conversation、Message、Turn、事件、成员会话及既有本地交互数据保存在 Runner SQLite。Web 与 IM 读取和提交到同一份记录。
- PG 保存账号/Workspace、发布资产、角色使用配置、Work/委派控制元数据、可靠招募意图、渠道绑定及回执。IM inbox 为接入可靠性保留的消息不扩展成全量聊天镜像。
- 聊天全文、私人 CLI HOME 和历史日志不写入 PG 协作表。Work、需求和审查通过固定来源、版本及受权引用关联必要资料。
- Sandbox 离线时不伪造空历史、不回退旧 PG 镜像。界面明确不可用，连接恢复后读取权威历史并补齐事件；不承诺平台离线保存一份完整聊天。
- 个人与项目记忆沿用 [文件记忆权威](../memory-runtime-contract.md)，Skill 制品沿用 Capability Registry；不因同步聊天新增记忆数据库。

### 3.3 Bot 常驻与 CLI 调用

常驻描述持续可寻址的 Bot 身份、渠道入口、路由和可恢复状态。Runner 随本人 Sandbox 提供会话与执行服务，模型原生进程按真实适配器能力创建、复用、恢复和回收；不要求每个角色永久占用一个 CLI 进程或单独一个 Pod。

IM Gateway 接收请求后，Control Plane 解析本人目标，按环境域策略准备/唤醒 Runner，再以稳定 invocation 调用托管执行。Claude、Codex 等沿用 agentsession 与 localcli 的既有适配、模型绑定及凭据物化；“选中了远程环境”不能代替真实目标和 runtime generation 校验。

原生 CLI 内部状态按主会话和 MemberSession 隔离。环境代次改变、能力/连接配置改变和进程重启按当前会话/账本核对。OpenMausBot 的参考价值主要在入口与运行宿主解耦、CLI 生命周期和持久恢复；本方案的状态权威、授权和执行仍以 Fusion 现有合同为准。

## 4. 领域模型：会话、工作、角色与成员

### 4.1 核心对象

| 对象 | 内容 | 关键不变量 |
| --- | --- | --- |
| Fusion Bot / MainSession | 本人主 Agent、Conversation、主原生会话与受限调度能力 | 逻辑 RootBot 始终存在；独占整体交付归属 |
| Conversation | owner、Workspace、可选 Project、历史、来源和当前工作定位 | 持续交流，可先后关联多项 Work；不按每个渠道复制 |
| Work | 产品中的一项具体需求，以 CollaborationRun / Root 实现 | owner、协调者、执行范围与原受众固定；不另建影子 Task |
| WorkRevision | 需求版本、验收条件、受权来源引用、变更原因 | 版本不可变；需求变化不等于资产 Release 变化 |
| Role Release | AgentID、ReleaseID/version/digest、职责和能力合同 | Agent Hub 发布身份统一，运行不原地修改 |
| RoleUseProfile | 本人、角色、Workspace/可选 Project、能力选择、连接引用、revision | 表达个人使用方式；不嵌 Secret、不自行授予权限 |
| EffectiveCapabilitySnapshot | 固定角色/能力版本、连接 revision、工具范围和摘要 | 准备时冻结，权限与连接状态仍持续复核 |
| MemberSession | 本人、Conversation、角色版本、Profile 摘要、目标代次、受众上下文 | 专业成员独立原生会话，不借用别人的环境与配置 |
| ParticipantBinding | Work、角色逻辑槽、MemberSession、bindingRevision、当前/退出状态 | 当前成员与历史绑定分开；旧委派引用原绑定 |
| Delegation | Work、成员绑定、assignment、需求版本、输入/产物快照、invocation | 一次具体工作；独立幂等和真实终态 |
| BotChannelEndpoint | 角色、provider、安装命名空间、connection、真实 Bot 身份、代次 | 来自受信角色绑定；不由显示名称推断 |
| ChannelSessionBinding | 外部入口、本人、Conversation、chat/thread/引用定位 | 入口定位，不等于业务授权 |
| WorkChannelParticipation | Work、成员、外部端点/话题、原受众及投递策略 | 将不同 Bot 映射到同一 Work；不重新执行 |
| ShareSnapshot | 用户选中的内容/产物版本、来源、目标群及受众 | 只发布选中内容；不订阅原私人历史和未来事件 |

MainSession、MemberSession 与外部 IM Session 属于不同身份。Work 使用现有 RootID；业务 Workflow Task 仍归 Task 域，Root 通过已有引用跟进它的节点和结果。

### 4.2 会话到工作上下文的路由

统一逻辑为：

~~~text
外部会话/话题或 Web 会话 + 当前真人 + 引用/当前工作定位
  → 本人的 Conversation
  → Work / Root
  → Fusion Bot 主会话，或目标 ParticipantBinding
  → MemberSession + 当前 Delegation + 需求/能力/产物版本
~~~

不能建立全局 agentId → currentWork 映射。同一角色可服务多人，一个会话可先后处理多项工作，同一个工作中的成员也有独立执行状态。

Work 定位优先使用服务端验证的 root/delegation/question 引用、供应商 reply/thread 与已有绑定，再使用明确且唯一的会话当前工作。终态工作不默认吞入新需求。仅凭“加一个字段”“继续”但无法唯一定位时，要求选择目标；不根据最后活跃成员或相似文本猜测。

V1 保留现有单 Conversation 单活跃 Root 约束；独立会话/话题可分别开展工作，同一人的多个专业成员可以并行执行。新独立工作创建/选择独立会话，不让一个原生会话同时承载多个未区分的执行上下文。扩展同会话多活跃 Work 要另行证明队列与原生隔离。

### 4.3 固定主协调者与直接角色交流

新 Work 固定 coordinatorRef 为当前本人 Conversation 的 Fusion Bot 主会话，创建时允许专业参与集合为空。Main 不放入专业成员列表以绕过人数检查，自委派仍被拒绝。RootBot 逻辑存在不意味着必须每条消息启动主模型。

用户直接选中专业角色时，普通讨论可只形成成员消息。明确工作由应用层建立/续接归属于 Fusion Bot 的 Work 和 Delegation，直接派到目标成员，不额外运行主模型复述同一输入。协作需要、成员提问、工作变更和结果通过结构化回执唤醒 Main。

真人对成员的直接输入、内部 continuation 和成员 RequestHelp 保持不同来源。只有可证明的真人工作输入可创建新 Root，内部结果不能借续聊取得新的根授权。

## 5. 每个人的角色使用配置

### 5.1 统一角色与个人配置

Agent Hub 中维护同一个 Fusion Developer 发布角色。添加到“我的团队”后，本人的 Fusion Bot 解析本人的 Profile；不为每个人重新发布一个同名角色，也不按用户复制外部 Bot。

以下是目标 schema 允许选配时的示例，不代表当前固定 capabilityRefs 已支持任意替换：

| 使用者 | 发布角色 | 本人配置 |
| --- | --- | --- |
| 张三 | Fusion Developer | Go 开发 Skill、GitHub MCP、张三授权连接 |
| 李四 | 同一 Fusion Developer | Java 开发 Skill、GitLab MCP、李四授权连接 |

角色职责和基础方法长期变化才发布新角色版本或明确变体。账号、项目和选配能力差异落在个人 Profile；连接引用始终解析到当前使用者可访问的连接。

### 5.2 能力合同与选择

现有 v1 capabilityRefs 作为基础依赖，不能用个人选项静默删除。目标发布 schema 明确 required、optional 和允许扩展槽；历史 Release 不原地改写。同一职责下配置不同能力，仍须满足该角色发布合同及各制品访问权限。

选择次序：本次显式选择 → 本项目已绑定配置 → 本人在当前 Workspace 的默认配置 → 角色发布默认。无歧义时自动解析，必要能力、连接或兼容性缺失才返回 blocked / actionRequired。Project 可空，普通交流不强制选择仓库。

RoleUseProfile 不保存 Skill/MCP 正文或 Secret，不与 Capability Registry、Connector 或运行环境配置竞争权威。版本和制品 digest 必须可追溯，不能只记录能力名称。

### 5.3 冻结、隔离与配置更新

成员绑定至少包含 owner + workspace + conversation + agentId + releaseDigest + effectiveProfileDigest + targetGeneration + audienceScope。Profile 摘要包含实际能力身份/版本/digest、连接 revision 引用、可调用工具范围及既有执行绑定，不包含秘密值。

启动时生成 EffectiveCapabilitySnapshot。不同人的配置和原生上下文始终隔离；同一使用者配置更新后，新工作解析新快照，已接受工作保持原快照。默认 Profile 更新本身不撤销旧任务；连接撤销、权限收紧、资产不可用和目标代次变化仍按当前权威处理。

配置变化导致原生运行配置不匹配时，使用新绑定/会话或按 CLI 适配器证明的恢复方式切换，不让旧进程残留配置污染新工作。当前 Work 默认同一角色一个有效绑定；不同用户的 Profile 不要求放开这一约束。成员替换的历史版本按第 6.4 节处理。

### 5.4 MCP、凭据与操作边界

角色声明 MCP 定义与连接槽，Profile 保存本人连接引用。准备时解析连接，按既有 SecretLease/代理能力注入运行期受限凭据；角色、Profile、Root、聊天和审计正文不记录 Secret。

有效业务操作范围由当前用户授权 ∩ 根工作授权 ∩ 角色能力合同 ∩ 本轮工具范围决定。模型提出的工具清单不是授权来源；只读操作必须有服务端/代理可执行的限制，不能靠 Prompt 作为权限证据。

首期补齐 authenticated Remote MCP。当前托管准备路径限制解除前准确返回 unsupported/blocked，不用其他路径的成功代替验收。本地 MCP 涉及进程、依赖、端点隔离和回收，另行设计。CLI/模型沿用既有执行绑定，RoleUseProfile 与 Runtime Profile 使用不同类型。

## 6. 自动组队、委派与成员生命周期

### 6.1 发现和预检

Fusion Bot 按目标检索当前真人可用的已发布托管角色，候选返回职责、版本、个人 Profile 适配、必要连接、执行条件及渠道参与条件。目录文本只作为候选资料，不能覆盖系统指令。

优先复用本会话职责与冻结配置匹配的就绪成员，再解析本人默认角色。Bot 是否已在群里只是交流条件，不能替代专业适配或权限。无独立 Bot 的角色仍可内部执行。

发现为空、发现服务故障、角色存在但配置缺失、目标暂不可用分别返回。执行预检核对本人环境、代次、受管目录、模型/CLI、能力制品与授权；不把“角色被发现”显示为“已经开始工作”。

### 6.2 可恢复招募

不建立跨 PG、Runner SQLite 和供应商的长事务。按稳定 commandId / EnrollmentIntent 推进：

1. 在锁定 Root 的 PG 事务中校验当前任务与权限，记录 preparing 意图。此时就计入未完成工作，防止 Main 返回后提前收尾。
2. Runner 按原准备键创建/查找 MemberSession，冻结能力快照。响应丢失查询原键，不换 ID 重复创建。
3. 返回后复核 Root 状态、当前集合修订、本人权限、快照和环境代次。失败保存准确原因，取消或终态 Root 不恢复派发。
4. 在同一 PG 事务追加 ParticipantBinding、递增 participantSetRevision、记录招募 joined 及可靠回执。任务同时派发时，优先在此事务完成已有 Delegation 准入并写出站意图，使 active_count 在 Worker 启动前已经覆盖该工作。
5. 若招募和委派受理分开，待委派命令保持持久 pending，直到 Delegation 已准入或明确拒绝。joined 与真正准入之间不能出现“没有未完成工作”的间隙。
6. Worker 使用固定 delegation/invocation 启动，Runner 账本决定实际受理和结果，重复回执不推进两次。

Runner 已准备但 PG 未提交的成员没有执行授权，可被查找复用或回收。所有重试围绕原意图；确认准备不等于执行成功。对并行招募造成的 revision 冲突，重新加载并复核后提交，不能把其他成员正常加入误当撤权。

### 6.3 委派、依赖和帮助请求

Delegation 固定 Work、ParticipantBinding、需求 revision、输入快照、验收引用、目录及 invocation。开发、测试、审查等依赖只在对应输入版本就绪后派发；能力就绪和依赖就绪分别展示。

独立成员原生会话可以并行，单一原生会话保持串行。涉及代码并行写入时使用受管目录/worktree 隔离，并安排指定集成步骤；共同 Sandbox 不提供额外 OS 级隔离。

专业成员缺少帮助时提交 RequestHelp，由 Fusion Bot 选择支持角色并继续组队。成员不能自行升级为 Main、招募整个团队或通过 Bot @ 链创建新根任务。现有单层委派、每子任务至多一次返工、稳定幂等、技术超时和容量约束继续适用。

预算保持现行 budget_mode=none，不新增累计 token、费用或任务期限门禁。实际用量可记录，未知成本不伪装为已知。

### 6.4 成员加入、退出与替换

参与集合追加和替换都以 Root 锁、集合 CAS 和当前授权控制。集合修订不能扩大 owner、Workspace、资源范围或原受众，旧委派始终固定原绑定。

| 生命周期 | 语义 | 准入与检查 |
| --- | --- | --- |
| active | 当前有效成员绑定 | 可接受范围内的新委派，持续复核权限 |
| retiring | 已请求退出/替换，旧执行尚待核对 | 禁止新委派；仍核对原执行权限、取消和终态 |
| retired | 旧执行已真正结束，绑定保留历史 | 不再作为当前可用成员复核；旧委派、产物引用保留 |

新替换成员可提前准备，但旧委派真实停止/终态以前，不把它激活到同一角色槽。切换事务将旧绑定 retired、新绑定 active，并递增集合版本；unknown 执行不能因租约过期被视为已停止。

当前 UNIQUE(root_id, agent_id) 是“一个 Work 同角色一个当前成员”的起点。支持历史替换时保留旧行及委派外键，改为当前/retiring 绑定的部分唯一约束，并增加绑定版本；不能删除旧 participant 或只放开唯一键。

权限复核区分当前成员、尚在执行的旧委派和只作历史的成员。正常 retired 不触发整个 Root 的 participant_access_revoked；真正 owner/根授权失效仍按原取消合同处理，不能以“历史成员”绕过仍在运行的执行复核。

## 7. Work 变更、审查与最终交付

### 7.1 版本各自表达什么

| 版本 | 表达内容 | 不替代的对象 |
| --- | --- | --- |
| Root revision | 控制状态 CAS | 需求正文版本 |
| participantSetRevision | 当前参与集合 | 某个成员原生会话 |
| bindingRevision | 成员绑定历史 | 角色发布版本 |
| requirementRevision | 本次需求/验收条件 | Profile 或 Release |
| artifact digest / commit | 确定产物内容 | 当前工作目录的最新内容 |
| event cursor | 同一事件流读取位置 | 跨流事件顺序或命令授权 |

不同事件源 cursor 不作大小比较。历史版本保持不可变；当前有效状态通过授权投影呈现。

### 7.2 直接找成员修改需求

“再加一个金额字段”这类影响工作的输入先以稳定 WorkInput/Change 命令记录到原 Root，区分普通讨论和需求变更。需求来源、原用户、目标成员、expected requirementRevision 与原消息引用可追溯。

成员收到明确变更时提交结构化变更提案；Fusion Bot 或已定义的应用规则确定它是否在当前授权范围内。服务端提交新 requirementRevision、更新受影响 assignment、使相关旧审查失去当前有效性，并写 continuation/派发意图。范围内、无歧义的真人要求不重复要求一次确认。

变更应用后再让受影响成员继续。运行端支持 steer 时调用真实能力；不支持时排队或等待安全边界，必要时核对取消后返工，不只在界面显示“已更新”。运行中的旧结果仍保存其接受时版本，不能伪装为满足新需求。

Main 接收结构化 Work 变更和必要摘要，不复制成员全部私人侧聊。普通交流保留在成员会话；影响工作、依赖、权限或交付的事实进入统一 Work 事件。

### 7.3 版本绑定的审查与返工

Developer 交付固定 commit、产物版本/digest、验证记录和已完成范围。Reviewer 输入包含相同 requirementRevision 与产物快照；读可变目录时须先产生可验证快照，不能声称在审查一个固定版本。

ReviewReceipt 至少关联 review delegation、requirementRevision、artifact digest/commit、结论和证据引用。Agent 总结与实际测试事实分开，未知/未执行检查保持未验证。

开发继续修改、需求变化或集成生成新版本时，旧审查保留历史，其 currentValidity 转为 stale。Fusion Bot 重新安排受影响范围的审查，不把旧“通过”套用到新文件。返工沿用现有一次限制；超出后准确交付失败或待人工处理原因，不以无限新子任务规避限制。

### 7.4 完成判定与并发收尾

完成必须针对当前 requirementRevision 和最终集成产物。Main 生成最终交付判定，引用真实主执行终态、需求版本、产物、相关审查及验证事实；模型自然语言“完成了”不是收尾证据。

FinishRoot 在锁定 Root 的事务内核对：

1. Root 为 active，版本与本次交付判定一致，没有停止/撤权要求。
2. 没有 preparing 招募或尚未决定的准备结果，没有未准入/待派发工作命令。
3. 没有运行、待输入、取消核对或 unknown 的委派；已准入但尚未启动的委派同样未完成。
4. 没有已受理但未处理的 Work 输入/变更、未提交 continuation 或非终态主激活。
5. 所需问题/审批已有有效决定，依赖已核对；主会话和成员的事实通过原领域受理/终态回执进入控制记录，不尝试跨 SQLite/PG 查询形成假原子性。
6. 当前交付判定覆盖最新需求和最终产物，要求的审查/检查可证明有效。

招募、委派准入、变更和 FinishRoot 统一遵守 Root 锁与 CAS。命令若先获受理，其 pending 必须阻止完成；完成先提交，则后续新意图明确拒绝或进入用户选择的新 Work，不能在旧终态 Root 下偷偷执行。未完成计数采用同一事务的权威记录/条件查询，不依赖进程内计数或 UI 状态。

失败、取消、撤权使用已有终态与真实退出合同。消息发送失败单列 delivery 状态，不把执行成功改为重复执行，也不把 unknown 视为已停止。终态旧回执只补历史，不重新激活 Main。

## 8. Web Chat 完整交互合同

### 8.1 主会话与成员工作区

用户默认对 Fusion Bot 说需求，首次响应展示简短分工和真实受理状态。协作面板按成员显示 preparing、ready、running、waitingInput、结果/产物、退出/替换和渠道参与事实；候选、加入与真实执行不合并成一个“成功”状态。

主时间线展示关键推进、成员问题、Work 变更、审查和交付。成员会话用于直接沟通和查看本人的成员上下文；工具/中间日志折叠。直接 @ 保存 AgentID、MemberSession、Work/Delegation 和绑定版本，不能只发显示名称。

工作区显示当前 Work 与可切换的历史工作，来源标注 Web 或 IM 群/话题。普通聊天无需项目；明确仓库工作使用现有 Project 与受管目录解析，不自动进入任意已有仓库。

### 8.2 连续输入与控制

本会话明确的续问进入当前 Work；新独立目标进入独立工作会话，必要时只选择一次目标。问题/审批、停止子任务、替换和取消复用既有对象与 expectedRevision；页面选择只是草稿，提交才产生意图。

直接输入给成员时可见接收者与当前 Work。需求变化的应用、排队或真实 steer 状态及时呈现，不能用成员回复掩盖 Root 未更新。

两端同时提交按同一命令/队列与版本处理。先提交者获得有效回执，后者读到已处理或 revision 冲突。普通消息重复回显不会重新创建 Turn。

### 8.3 桌面实现边界

实施遵守 [Console 设计规范](console-frontend-design-system.md)：React 管理受控业务状态，Tailwind CSS v4 管理视觉，shadcn/Radix 管理交互语义。组合现有原语，不新增手写业务 CSS 或移动端导航。

验收 1024/1440/1920px，超宽追加 2300px；包含键盘、焦点、受控状态、共享组件合同、页面测试、类型检查和生产构建/真实浏览器证据。本文不作为前端已实现的证明。

## 9. IM 主入口、多 Bot 参与与上下文路由

### 9.1 私聊、群聊与个人执行归属

2026-10-02 群聊天增补：跨 Workspace 的群成员共享同一 GroupChat 消息流，各人执行身份与 Work 操作权限仍遵守本节。共享聊天不等于共享个人原生 Session、角色权限或资源；水位补齐与执行准入见 [最终方案第 11 节](employee-current-configuration.md)，群聊新增范围不包含代码同步。

同一个外部 Fusion Bot/专业 Bot 服务多人。私聊按经验证的外部身份恢复本人账号，解析 Workspace 和本人 Sandbox。唯一 Workspace 自动继续；多选择、缺失身份关联或明确项目工作沿用已有选择入口。普通消息不强制选择项目。

群不绑定一个 Workspace，不要求群成员同属一个组织工作区。每条真人工作输入解析自己的资源，不能继承原发起者或群管理员的执行权。V1 原任务的控制和卡片操作仍归原发起者；其他人提出新工作进入自己的 Fusion Bot。若未来开放共同操作，需在原 Work 权限域增加明确协作者授权，不靠群成员关系赋权。

群中通过可识别入口发起工作表示结果回复原群，既有关闭投递设置有效。后续在已绑定话题内自然续聊。专业成员后台可执行，不要求外部 Bot 都已入群。

### 9.2 角色 Bot 绑定与参与

角色候选确定后，从受信 rolebot 绑定解析 BotChannelEndpoint，核对 provider、安装/连接命名空间、真实 Bot 身份、可用状态、凭据和 bindingGeneration。当前组织全局 IM 配置及角色单活动绑定沿用既有产品合同，不开放个人覆盖渠道或任意多安装。

| 条件 | 行为 | 展示事实 |
| --- | --- | --- |
| Bot 已在群且可发言 | 为本 Work 登记参与与定向投递 | 已参与，群中可交流 |
| Bot 未在群且已有权限可加入 | EnsurePresence，核对实际成员关系 | 加入中 / 已加入 |
| 供应商需要渠道操作或缺权限 | 准确 actionRequired；内部工作继续 | 内部已参与，群内加入待处理 |
| 角色没有独立 Bot | Fusion Bot 展示署名问题/结果 | 内部协作成员 |
| 原 Bot 连接失效/替换 | 停止旧身份投递，核对原操作 | 渠道不可用，执行单独显示 |

任务结束只结束该 Work 的订阅和执行，不自动踢出 Bot、删除群或注销第三方应用。Bot 创建、应用权限/事件配置、发布和跨租户安装仍由既有人工接入合同管理。

增加 InspectPresence / EnsurePresence / ObservePresenceOperation / ResolveMention 中性端口，供应商 SDK 归 Adapter。持久操作固定 connection、Bot、chat、bindingGeneration、operationId；响应丢失查询成员事实，确认前保持 unknown，不更换群或 Bot 盲重试。

自动入群可行性以供应商与真实安装事实为准。实施对照 [飞书官方群操作方案](https://open.feishu.cn/solutions/detail/groups?lang=zh-CN) 与 [Slack 官方邀请接口](https://docs.slack.dev/reference/methods/conversations.invite/)，分别验证目标 Bot 类型、权限、会话限制、加入、发言及回调；不能由“存在邀请 API”推断任意 Bot 都可自动加入。

### 9.3 跨 Bot 找回当前 Work

问题本质是多个外部入口定位同一个内部工作上下文。保留各连接原始命名空间和接入回执，不把所有 IM Session 或群受众 ID 合并。

建立参与绑定时固定：

| 信息 | 用途 |
| --- | --- |
| ownerUserId、Organization、Workspace | 恢复本人执行归属 |
| ConversationId、RootId | 找到统一历史与 Work |
| ParticipantBinding / MemberSession | 找到目标成员和个人配置 |
| provider、安装命名空间、connection、外部 Bot 身份 | 确定真实入口与发言身份 |
| 外部 chat/thread、任务卡/回复消息关联 | 在一个群的多项工作中定位目标 |
| 根受众引用、执行目标代次、bindingGeneration | 持续校验上下文、资源与渠道有效性 |

绑定来自原任务、受信角色关联、供应商成员/加入事实和实际话题/回复定位。外部 ID 只在供应商证明的命名空间内使用；不能按显示名、群名称、裸 open_id 或消息相似性关联。跨 App 群/消息身份无法证明时，由 Fusion Bot 署名投影继续，不声称专业 Bot 可直接续接。

张三向 Fusion Bot 提订单导出 → 建立张三的 Work T → 准备张三配置的 Developer → 登记 Developer Bot 参与 T。张三在关联话题向 Developer 说“再加金额字段”时，恢复 T 和原 MemberSession，受理 Work 变更后继续；李四向同一 Developer Bot 提需求则解析李四自己的会话与配置。

当前 GroupAudienceID(connection, chat) 可保留历史隔离语义。找到已验证的参与绑定后，使用原 Work 的受众与 Conversation scope 进行授权复核，不因新 Bot 连接重新生成一个独立任务受众。新增绑定的外部目标必须证明对应原群/话题；不能删除 connection 命名空间或跳过 audience 校验来实现续接。

### 9.4 多 Bot 入站裁决

| 输入 | 接收目标 |
| --- | --- |
| Fusion Bot 私聊普通需求 | 本人的 Fusion Bot |
| 群里明确向 Fusion Bot 提需求 | Main；被提及专业角色作为成员偏好 |
| 只点名一个专业角色 | 恢复本人的成员会话；工作归属仍为 Main |
| 同句点名多个专业角色 | 一个真人输入，由 Main 分工；不各建一个 Root |
| 同句点名 Main 和成员 | 一个根意图；成员回调关联同一 receipt |
| 原发起者在已绑定话题续聊 | 引用/成员指向明确时定向，否则 Main |
| 同群其他用户的新需求 | 该用户自己的会话、Profile 和 Sandbox |
| Bot、自身或未知发送者 | 不创建真人输入或新 Root；内部回执使用 delegation 关联 |

首个回调不决定 Main 身份。结构化 mention、reply 和服务器绑定决定接收者；普通 @ 文本、引用/转发或截图不能授予角色或任务操作权。多个 Work 无法唯一定位时只处理一次选择事项，不用“最后一次活跃”自动指派。

### 9.5 接入去重、业务去重和出站身份

接入 receipt 按 connection/app/installation/event 保留，业务受理按已验证真人、可证明关联的聊天/消息身份及命令意图去重。唯一约束和稳定 receipt 选出一次受理；无法证明跨 App 原消息关系时使用已知主入口/参与绑定，不能按正文 hash 或时间近似 dedup。

Bot 发出的消息不会回灌为新真人请求。真实委派通过内部命令和 invocation，不靠 Bot 互相 @ 执行。成员输出落入统一会话后，各投递端按稳定事件/目标键发送，消息发送失败只恢复投递。

Main 默认展示整体计划与最终交付；专业 Bot 展示本成员关键进度、问题和结果。同一事实不向所有 Bot 广播多份回复。原连接被替换后旧回执不借新身份发出；任何署名降级都遵守已有投递策略并显示真实身份。

## 10. IM 会话同步到本人 Web Bot Chat

**2026-10-02 共享 GroupChat 范围增补（设计）：** 本节原单一 Conversation 合同继续用于个人工作及执行历史；多人公开群聊天由平台共享 GroupChat 权威承载，IM/Web 是同一群的接入端，本人 Runner 保存受权投影。群源执行先补齐本轮上下文水位，广播/重放不会创建所有人的 Turn；私人历史只按明确分享进入群。详见 [最终方案第 11/14.3 节](employee-current-configuration.md)。此增量待实施，不改变既有个人 SQLite 权威，不引入代码、仓库或目录同步。

### 10.1 单一会话记录

IM 入口准备/解析本人的 Conversation 后，所有被 Fusion 受理的用户输入、Bot 回复、成员消息、问题、工作变更与结果写入既有 Runner 会话权威。各专业成员原生上下文仍分别保存，统一时间线不意味着把 CLI HOME 合并。

IM 与 Web 共享 ConversationId、RootId、MemberSessionId、DelegationId 和问题/审批 ID。Web 列表通过本人会话查询发现 IM 来源，展示 provider、群/话题和参与角色；不复制一份 Web 聊天，不需用户再确认“同步”。

统一消息包含来源渠道、真实发言者/成员、接收者、关联 Work/Delegation、稳定消息 ID 和受权外部引用。渠道发送、更新及送达回执属于投递域，不作为第二份回复内容权威。

同步的是进入本人 Fusion 会话的 Bot 工作交流。它不等于导入整个 IM 群历史，也不把其他人的任务挂到本人的 Web 列表；可见历史按当前账号和原受众校验。

### 10.2 双端续聊与受众

打开本人 IM 来源会话时加载同一历史与成员状态，Web 输入恢复原 Work 和接收成员，走同一受理/变更命令，保持原能力快照及本人执行归属。SourceWebTurn 进入已绑定 IM Conversation 的情况要补来源证明适配，不能只加 UI 深链就声称能续做。

群来源 Work 在 Web 打开后仍使用群上下文，按原策略回复原群。输入区域标明此会话关联的群/话题；私人讨论使用明确的私人侧聊上下文，不能仅因为入口是 Web 就注入个人记忆。

个人 IM 私聊在本人 Web 续聊不扩大接收者，不需要新分享授权。不同独立 Web/IM 会话也不按文本相似自动合并；用户选择原会话/任务后才续接。

打开链接恢复当前登录 Principal，重新验证本人和 Workspace 权限，深链本身不是授权令牌。群中分享的产物链接也按原资源与分享范围重新鉴权，不包含个人连接凭据或长期下载秘密。

### 10.3 历史、实时状态和恢复

Web 使用权威历史快照加既有事件订阅。客户端按 message/event ID、revision 和流内 cursor 更新，断线从已应用游标补齐；Cursor 保持流命名空间，不能把 PG 和 SQLite cursor 当成一条全局序号。

同一 Root 的控制状态由协作域投影读取，聊天事件仍来自 Runner。状态聚合只保存必要版本/引用，不能制造另一份可写聊天或独立任务状态。卡片、Web 和成员面板显示同一问题/决定及回执。

双端同时回答同一问题只一次有效；发送请求响应丢失按原 commandId 查询；重复消息回显不创建新 Turn。外部编辑或删除不静默重写已执行输入，按新消息修订/变更或既有删除合同处理，并保留必要执行来源。

浏览器关闭不取消已受理工作。Sandbox 断开时明确显示不可用/状态待核对；恢复后加载权威记录，不盲目重放工具。长历史分页和消息上限需要按真实接口补齐，不能宣称支持无限历史或离线完整镜像。

## 11. 人为 Share 与群侧上下文边界

### 11.1 Share 的含义

用户在私人会话中选择消息、摘要或产物并指定目标群，形成 ShareSnapshot。服务端记录原用户、源版本/摘要、目标及稳定 commandId，复核其访问权和目标可投递条件。选定范围构成这次分享授权，不逐条重复确认。

ShareSnapshot 固定内容版本。分享一份结果不等于订阅原私人 Work 的未来事件，也不发布原始私人记忆、未选中的历史或其他成员侧聊。私人 IM 与本人 Web 的同步不经过此流程。

### 11.2 分享结果与在群里继续

| 用户意图 | 实现语义 |
| --- | --- |
| 将选中结果发到群 | 发布选中快照；不创建执行 Turn，不重跑工作 |
| 从共享资料开始群内讨论 | 建立/恢复群 Conversation，输入只含共享资料及之后群消息 |
| 在群里继续完成工作 | 群侧执行使用新的群上下文和受权资料，与原工作保持可追溯关联 |
| 后续再分享私人新结果 | 形成新的显式分享版本，不自动追随原私人历史 |

为保持 Root 的原受众不变，群侧需要执行时建立关联的新 Root，保存来源 Work/ShareSnapshot 引用；产品展示为从原工作共享内容继续。仅分享结果不创建 Root，新群侧也不重跑已经完成的内容。若接续正在执行的工作，记录切换边界并核对旧在途委派，避免同一修改被两边执行。

同一个人的 Sandbox 和业务账号可按授权继续使用，群侧 Main/成员原生会话却必须以共享资料为起点，不能恢复包含私人历史的旧 CLI Session 再只给新消息加权限检查。

### 11.3 持续授权

群侧每次输入、资源访问、任务控制及输出都复核当前真人、Work、资源和受众。分享资料不授予群成员操作原用户 Sandbox 的权限，新增群成员也不获得原私人会话读取权。

群任务按本人的 RoleUseProfile 解析允许的能力与连接，但群上下文不自动注入个人私有记忆/个人学习 Skill。资源授权与内容发布范围分别处理，Prompt 中的“不要透露”不能代替实际输入边界。

除用户明确选择分享或改变范围外，不新增一套群授权表单；从群中直接发起工作沿用原群结果投递规则。

## 12. 数据增量、命令与事件合同

本节记录目标合同，概念名称不等同于实际表或 API。实现复用当前对象与端口，实际命名见 OpenAPI/gRPC 及实施验收，不单独引入 Work CRUD 服务或影子 Workflow 引擎。

### 12.1 持久化增量

| 归属 | 建议增量 | 约束 |
| --- | --- | --- |
| 角色配置域 PG | role_use_profiles 与不可变配置版本 | owner/Workspace/角色/适用 Project、revision CAS、连接引用，无 Secret |
| 能力准备域 | EffectiveCapabilitySnapshot 与制品引用 | 不可变摘要；凭据解析属运行期；复用既有制品存储 |
| 协作域 PG | Root coordinatorRef、requirementRevision、participantSetRevision、contractVersion | Main 固定；明确旧/新 Root 合同；原授权及受众保持可核对 |
| 协作域 PG | collaboration_enrollment_intents | root + command 唯一，preparing/prepared/joined/blocked/cancelled；原准备键固定 |
| 协作域 PG | participants 的 bindingRevision、membershipState、profileDigest | 原主键/委派外键可追溯；当前角色槽部分唯一；旧行保留 |
| 协作域 PG | Work 需求修订/变更 receipt、review/finalization 的版本与证据引用 | 保存控制事实、摘要及来源引用，不复制聊天正文 |
| 协作域 PG | Delegation 的需求/绑定/输入/产物引用 | 在准入事务形成执行授权与可靠 outbox |
| 渠道域 PG | 既有 route 的 Conversation 与来源定位增量 | 复用 role_im_* 与 channel/conversation 路由，不维护平行 owner 解析 |
| 渠道域 PG | channel_projection_bindings 的 Work 参与、成员与受众引用 | 跨 Bot 定位及投递订阅；验证外部命名空间和 bindingGeneration |
| 渠道域 PG | channel_participation_operations、ShareSnapshot 操作与引用 | 入群 unknown 可查询；分享内容版本固定；正文属受权消息/产物域 |
| Runner SQLite | 成员冻结配置/受众绑定、消息来源、Work/Delegation 引用及本地 receipt | 同一历史权威，使用真实迁移；原生 HOME 不原地改写 |
| 交互/投递域 | 原问题、审批、业务 receipt 与渠道 delivery 关联 Root/来源 | 不新增第二套问题决定或取消状态 |

只对实际选中的内容准备共享快照和受权产物引用，不将整个私人会话归档到渠道域。各表查询索引围绕 owner/Conversation、Root pending、binding 当前状态及出站目标建立，不使用客户端提交的 owner 作为查询授权。

### 12.2 应用命令

| 命令/读取 | 调用者 | 输入定位与结果 |
| --- | --- | --- |
| agent_hub_search | Main / 授权界面 | 需求和范围内候选；返回版本、本人配置与就绪条件 |
| role_agent_ensure_member | Main / 授权用户操作 | Root、角色 Release、Profile 引用、集合版本、commandId；返回准备/加入 receipt |
| role_agent_delegate | Main / 人直接派活的应用适配 | Root、成员绑定、assignment、需求/输入版本、commandId；返回 Delegation/Invocation 与准入状态 |
| role_agent_request_help | 当前任务成员 | 原 Delegation、所需职责及理由；返回原 Root 下的帮助 receipt，不授予协调权 |
| work_input / work_change | 真人入口 / 成员提案 / Main 范围内处理 | 原 Work、消息来源、目标成员、expected requirementRevision；返回接受/应用/排队或冲突 |
| work_member_replace | 授权用户 / Main | Root、原绑定、替代角色/Profile、集合版本；返回退出/准备/切换事实 |
| work_finalize | Main，经应用层验证 | Root revision、当前需求、产物和审查引用、主终态依据；原子完成或 pending/conflict |
| status / history / events | 当前授权查看者 | 同一 Conversation/Root/成员及事件游标；返回权威状态和授权投影 |
| respond / approve / cancel / pause | 真人或原合同允许的 Main | 原对象 ID、expectedRevision、commandId；返回同一业务 receipt |
| Inspect/Ensure/ObservePresence | Channel Application | 受信 endpoint/chat/代次；返回真实成员事实或 actionRequired |
| share_selected | 原用户 | 选中消息/产物版本、目标、commandId；返回 ShareSnapshot 和 delivery 状态 |

任何“模型工具名”必须接入同一应用命令、真实权限检查、持久受理和副作用，不以 Prompt 宣称能力。模型/浏览器提供目标意图与受权引用；owner、Workspace 授权、原受众、执行代次和凭据由服务端上下文恢复。

### 12.3 共同请求与返回语义

写命令具有 commandId / Idempotency-Key、目标身份、expectedRevision 和规范化内容指纹。同键同内容读取原 receipt；同键不同内容返回 conflict，不更新原意图。

返回区分 accepted、prepared、joined、executionAccepted、terminal 和 delivery。等待输入使用原问题/审批领域；blocked/actionRequired 附明确缺失能力或权限，notFound、forbidden、unsupported、unavailable、unknown 与正常空结果不合并。

Web 发送和 IM 入站的规范化命令共用身份与路由解析结果。渠道卡片保存服务端 option snapshot，回调复核原用户、原卡片、绑定代次和业务版本，不用页面曾经可见代替提交鉴权。

### 12.4 事件与可靠推进

协作域在本地事务写控制事实及 outbox，Runner 在 SQLite 事务写消息/执行/receipt 事实。两者通过稳定 Root/Delegation/Invocation/command 引用和幂等消费者关联，不宣称跨数据库 exactly-once。

事件类型至少覆盖角色准备/加入、Delegation 受理/运行/等待/终态、Work 变更、成员退出/替换、审查有效性、Main 待处理/交付、渠道参与和投递结果。事件携带来源版本、completionId 与必要引用，不携带 Secret 或未经授权的私人正文。

CP 受理与 Runner 记录间的响应丢失通过原命令查询核对。已受理的工作输入在其会话写入/处理确认前保持 pending；既有主激活与 continuation 账本扩展到 Web/直接成员来源，不能只在 IM 路径计数。

消费者重复收到终态不重复追加 Main 输入；终态来源仍可补审计。历史读取加事件补齐不反向驱动执行，通知/消息回显也不作为真人输入。

## 13. 失败、取消与恢复合同

| 时点/故障 | 系统行为 | 禁止的误判 |
| --- | --- | --- |
| Main 创建 Work，尚无专业成员 | Root 可 active，Main 继续发现或自己工作 | 当作没有 RootBot、强制先添加成员 |
| 发现或能力解析失败 | 保存具体原因，按范围调整候选/补必要资料 | 无法发现统一说“没有 Agent” |
| Runner 准备完成，PG 加入未提交 | 按原意图查询/复核，未加入对象无执行权 | 准备成功直接启动 |
| 已加入，委派尚待准入/派发 | pending/admitted 阻止 Root 完成，Worker 恢复原 ID | 主模型返回就宣称整体完成 |
| Start 被接受但响应丢失 | 查询同 Invocation 和执行账本 | 换 ID、换机器重复执行 |
| 成员执行 unknown 或目标离线 | 保持待核对，按原端恢复事实 | 租约过期等于进程已停止 |
| 取消/替换进行中 | 先持久意图，禁止新委派，等待真实退出 | UI 移除成员即完成取消 |
| 旧成员 retired | 保留绑定、委派和产物历史 | 重新校验为当前成员而误撤销 Root |
| 用户修改需求时旧审查返回 | 保存旧版本结果，标明对当前需求 stale | 旧“通过”覆盖新版本 |
| Web/IM 同时提交决定 | 原业务 CAS 和 receipt 只一次生效 | 各端各存一份已批准 |
| Bot 入群响应丢失 | 查询原 Bot/群成员事实，保持 unknown | 再拉一个 Bot 或直接显示已入群 |
| 成员 Bot 不可用 | 内部工作继续，按原策略 Main 署名展示 | 借另一 Bot 身份无提示发旧回复 |
| 结果执行成功但 IM 投递失败 | 单独恢复原 delivery，不重新执行 | 把执行成功/送达成功合并 |
| Main/CP 重启 | 从原 Root、意图、激活/continuation 和 outbox 恢复 | 只靠内存团队状态 |
| Runner 重启 | 依本地真实账本/原生会话核对，无法证明执行的记录按既有 interrupted/unknown 处理 | 自动重放可能写入的旧工具 |
| Root 已终态，旧回执到达 | 只补历史，显示原版本 | 激活新根或追加新执行 |

等待输入不另造“暂停”状态；只有明确暂停才沿用 paused。取消、撤权与终态使用既有 stop_kind/状态，必要的 pending 事实来自命令与执行账本。

并行写目录使用受管目录或 Git worktree。集成步骤核对最终产物和审查版本；共享环境上的只读/写权限由项目执行策略和业务服务约束，不将多 MemberSession 宣称为 OS 级安全隔离。

## 14. 经验沉淀与专业角色生命周期

2026-10-02：本节的长期员工与学习规则以 [专业数字员工最终技术方案](employee-current-configuration.md) 为准。该方案补齐 EmployeeID、逐轮证据、验证采用、员工形成与 Console UI；本 ADR 继续负责 Work、协作、授权及 Web/IM 执行合同。新增设计不等同已有 P0–P5 代码实现。

发布角色、个人使用配置、长期员工、执行成员和经验候选是不同对象。用户使用一个角色不会将其个人连接、私人记忆或全部聊天写回共享 Role Release。缺少合适员工时 FusionBot 先承担，再通过主动培养或重复工作形成专业能力与员工；已有 Hub 角色的主动使用继续保留。

经验固定积累，不提供用户关闭开关；只处理已授权工作/指导/反馈，候选经真实验证后自动采用。合规方法可在目标工作区形成 Skill，完整职责可形成工作区托管角色并关联稳定员工，后续可自动调度。私人及受众限定经验留在其原范围。公开需要显式发布，消费者可选择升级。

来源、贡献、适用范围、验证与版本可追溯，群任务按授权使用工作区能力，本人私有记忆独立保留。同角色不同员工独立成长，新增记忆范围不能仅以 AssetID 识别员工。经验与形成复用既有文件、作业和 Capability 生命周期，不另建业务 Task、审批或调度权威。

## 15. 实施分工、迁移与回退

### 15.1 阶段与完成证据

| 阶段 | 交付范围 | 必须有的证据 |
| --- | --- | --- |
| P0 合同/迁移 | Main 固定、零专业成员、直接输入、Profile、成员历史、Work/版本及路由合同 | schema/调用方兼容、权限负例和状态时序设计 |
| P1 Web 自动协作 | ensure_member、招募/委派、完整收尾、变更同步、版本审查和成员交互 | 无点名需求自动发现/真实执行/审查/交付；中途加入、替换、重启 |
| P2 个人能力配置 | Profile、能力槽、authenticated Remote MCP、Runner 冻结与进程失效 | 两用户同角色不同能力/连接；实际权限和配置变化证据 |
| P3 IM 主入口与 Web 同步 | 每人 Main、统一 Conversation、来源列表、跨端输入/事件、多 Bot Work 路由 | IM 开始→Web出现→Web续聊→IM结果；逐用户 Sandbox；同句多 Bot 一次执行 |
| P4 Bot 群参与 | 参与端口、实际加入、绑定、定向发言及降级 | 各供应商真实 Bot 加入/已有成员/缺权/响应丢失/回调 |
| P5 Share 与完整交付 | 人为选中分享、群新上下文、原工作关联、双端操作与投递恢复 | 私聊无未选内容泄露；双端同问题一次处理；真实模型完整闭环 |

P1 可先用当前可运行固定能力组合，不能报告为 P2 全能力/MCP 验收。P3 需同时补来源证明、会话呈现和续聊准入，不用单纯列表可见代替双向执行；P4 不能用角色 SDK fixture 代替平台 Main 与真实供应商证据。Lark/飞书和 Slack 分别验收，不相互代替。

### 15.2 文件与模块责任

| 范围 | 实施责任 |
| --- | --- |
| bot/collaboration、bot/collaborationrun | 自动招募、成员绑定、委派、Work 变更、审查引用和收尾 |
| asset/library、capability、connector | Release 能力合同、个人 Profile、制品/连接/凭据解析 |
| channel/conversation、roleingress、roleexecution、rolebot | 真人路由、入口绑定、角色端点与可信 Work 续接 |
| libraries/imgateway、libraries/plugins/im | 中性协议、供应商身份/消息/入群/投递事实 |
| Runner agentconversation、agentsession、execution/managed | 本地历史、成员原生上下文、能力物化和实际执行/恢复 |
| interaction 与既有 Task 域 | 原问题/审批/产物/投递，关联 Work |
| Console | 主会话、成员、IM 来源、当前 Work、真实状态和分享交互 |

不修改全仓包结构，不另建 Control Plane 服务，不把供应商 SDK 引入协作域，不直接把 CLI 私有文件格式作为 Console API。

### 15.3 数据兼容与发布

使用加法字段/版本及可核对迁移，保留 owner、既有 SessionID、Delegation、Invocation、CLI HOME、历史能力 digest 和运行账本。participant 唯一约束迁移前核对外键与所有调用方，不删除历史行来满足新约束。

旧 Profile 缺失记录映射到可证明的 release-default 快照。来源不明、权限不明、受众无法证明或连接槽不兼容的记录标待核对，不能用当前操作者补 owner。普通 Project 为空保持为空，不批量创建隐藏项目。

旧 pending 推荐、在途 Root 和原协调者保持原合同，contractVersion 区分新请求。新灰度请求默认启用 Main 自动招募，功能开关限制对象与渠道，不自动批准历史记录。

关闭自动招募只停止新招募；在途继续按原意图核对/取消。回退构建必须能够读取已提交的新状态和 pending 记录，不能切回忽略招募/变更的旧收尾逻辑。保留增量字段、快照、原生会话与产物，不重置数据卷或注销 IM 连接。

## 16. 验收场景、可观测性与证据分层

### 16.1 业务和边界验收

| 场景 | 必须证明 |
| --- | --- |
| 首次说“实现订单 CSV 导出，并安排审查” | 固定 Main、允许零成员、自动发现/准备/开发/审查/交付，无逐个确认 |
| 一般讨论或专业角色问答 | 不强制 Work/Project；正确会话与接收成员 |
| 招募异步且 Main 已返回 | Root 保持 active，准备与派发不丢失 |
| 两用户使用同 Developer 的不同 Skill/MCP | 实际能力、连接、原生上下文和 Sandbox 各归本人 |
| Profile 默认更新、旧工作仍运行 | 新工作用新快照；旧工作保持原快照，撤权仍有效 |
| 必需能力缺失/连接撤销 | 明确 blocked/revoked，不借角色创建者或他人凭据 |
| 中途需要审查员 | 原 Work 追加成员，不重启已有执行、不改旧冻结版本 |
| 成员替换或正常退出 | 旧执行真实停止、历史保留、Root 不误撤销 |
| 直接告诉 Developer“再加金额字段” | Work 需求版本更新、Main 被通知、受影响依赖重新安排 |
| 旧版本审查在变更后返回 | 保留历史，当前有效性 stale，不能作为最终通过依据 |
| Reviewer 查看开发结果 | 读指定需求/commit/产物快照，检查与 Agent 报告分别可追溯 |
| IM 开始任务，打开本人 Web | 自动可见同 Conversation、Work、成员和交流，不重复创建 |
| Web 继续 IM 群任务 | 原受众/个人配置保持，Main/成员正确接收，按原策略回复群 |
| 同群多人分别提任务 | 各自账号、Workspace、环境和 Work，不继承别人的操作权 |
| 同句 @ Main 和成员 / 多成员 | 多回调只一次业务受理，不按先到入口创建不同 Root |
| 用户向已参与的 Developer Bot 续问 | 通过可信绑定找回同 Work/MemberSession，不另派一遍 |
| 多 Work 或跨 App 身份不可证明 | 正确定位/选择或准确降级，不按文本/裸 ID 猜测 |
| Bot 无绑定/无法加入/连接替换 | 内部执行正常；真实参与与投递状态独立，旧身份不借新 Bot |
| Bot 互相 @ 或消息回显 | 不生成新真人输入、循环执行或群消息风暴 |
| Web/IM 同时回答同一问题或取消 | 同一对象/revision，只一次有效，双方更新 |
| 选中私人结果 share 到群 | 只选中版本送达，无私人历史/记忆和未来事件自动流入 |
| 从 share 资料在群中续做 | 新群上下文、原工作关联、本人授权，已完成步骤不重跑 |
| 响应丢失、任意准备/派发阶段重启 | 固定 ID 核对，无幽灵执行、重复成员或丢失 pending |
| Root 取消/撤权、Runner 离线 | 真正退出或准确 unknown，租约过期不冒充停止 |
| 执行成功、IM 投递失败 | 只恢复 delivery，不能重复业务执行 |
| 多角色并行修改仓库 | worktree/受管目录隔离，指定集成与当前版本验收 |
| Root 完成与新命令并发 | 同一锁/CAS 决定受理边界，终态不接受新派发 |
| 生产 Web 布局与交互 | 桌面视口、语义/键盘/焦点、构建与相关页面证据完整 |

### 16.2 可观测性

关联 RootId、actor/owner、ConversationId、MemberSessionId、binding/profile digest、DelegationId、InvocationId、requirementRevision、artifact digest、source command、connection/外部 operation 和目标代次。

记录发现候选/阻断、准备与派发时序、去重 receipt、当前/历史成员、Work 变更及审查有效性、Main 收尾原因、未知执行、入群与投递状态。日志不记录凭据或未经授权的私人正文。实际成本/用量有来源时记录，未知保持未知，不恢复预算门禁。

### 16.3 证据阶梯

按领域合同/时序与故障注入 → 真实 PG/SQLite/代理集成 → production build 桌面交互 → 各供应商真实应用/模型端到端执行。每阶段明确已运行和未运行的场景。

文档、模型 mock、SDK fixture、局部测试、部署 readiness、真实消息送达和完整业务交付属于不同证据，不能互相代替。原 2026-10-02 本地验收页缺失，本文无法独立复核其存储、进程与桌面构建通过范围；真实供应商与付费模型业务也不在本文已证明范围内。

## 17. 方案核实项与外部运行条件

以下保留方案基线的核实清单。已完成的本地条件与尚未执行的外部条件以实施验收区分，不能将本地 fixture 当作真实供应商事实。

1. 飞书/Lark、Slack 真实安装下的 Bot 添加类型、成员查询、消息可见范围，以及跨 App 群/消息/用户身份可以可靠关联的范围。
2. 各平台 Main Bot 的实际工具装配与个人会话接线；尤其只有查询/表单能力的入口如何接入真实调度命令。
3. RoleUseProfile 与 Connector 的现有 schema、受限 Remote MCP 凭据消费及工具范围，避免新增 Secret 权威。
4. Runner SQLite 迁移、成员唯一键、长历史分页、CLI 配置变化的恢复/重启行为和会话串行容量。
5. 当前 Work 与 Workflow Task、问题/审批、Review 产物引用的实际合同及其恢复消费者。
6. Root 锁、pending 准入和事件/receipt 的真实故障注入结果，确保不是只在 UI 上表现为完成。

这些属于实施证据条件，不重新开放已确认的 RootBot、个人配置、统一会话、人为 share 和协作规则。供应商或原生运行能力尚未证明的部分准确降级，验收后开放。
