---
type: Architecture Decision
title: Agent Hub、A2A Agent Card 与 Role Agent 协作边界
description: 定义 Agent Hub 身份与自定义显示名称、用户 @ 直接派活、独立 CLI 成员会话、推荐确认、固定 Release、记忆、身份随行学习 Skill 与企业 IM 边界。
tags:
- architecture
- agent
- a2a
- marketplace
- agentbot
- sandbox
- enterprise-im
status: stable
links:
- marketplace-asset-ownership-promotion
- workspace-agent-chat-orchestration-and-memory
- personal-development-environment-persistence
- enterprise-identity-document-connectors
updated: 2026-09-29
sources:
- id: a2a-agent-card-domain
  resource: /components/control-plane/internal/asset/library/a2a_agent_card.go
  title: A2A Agent Card 领域校验
- id: marketplace-agent-domain
  resource: /components/control-plane/internal/asset/library/domain.go
  title: Marketplace Agent 资产类型
- id: agent-hub-console
  resource: /components/console/web/src/pages/marketplace-agent-detail-page.tsx
  title: Agent Hub Agent Card 详情页
- id: role-agent-service
  resource: /components/control-plane/internal/bot/collaboration/service.go
  title: Role Agent 推荐确认、固定 Release 与调用凭据
- id: im-bot-service
  resource: /components/control-plane/internal/channel/agentim/service.go
  title: 企业 IM Bot 回调、验签、身份与幂等边界
- id: im-bot-console
  resource: /components/console/web/src/pages/im-bot-connection-settings.tsx
  title: Lark Bot 回调配置
- id: a2a-v1-protocol
  resource: https://github.com/a2aproject/A2A/blob/v1.0.1/specification/a2a.proto
  title: A2A v1.0.1 规范 Proto
---

# Agent Hub、A2A Agent Card 与 Role Agent 协作边界

## 2026-09-29 全局角色 IM Bot 目标调整

用户确认每个 Fusion 托管角色对应一个全局 IM Bot；用户、Workspace、群聊、记忆和执行机器在入口之后分别路由与授权，不按这些维度复制 Bot，也不将所有角色合并到一个平台 Bot。新的[完整技术方案](global-role-im-bot-collaboration.md)统一说明角色绑定、受控 Bot 委派、防 @ 风暴、记忆及 Agent Sandbox 接入。

这是已确认的产品方向和待实施的技术方案，尚不代表旧路径已替换。下文“Bot Connection 冻结 Workspace、回调只创建推荐”保留为旧实现描述；新方案仅对已授权协作提出角色委派例外，不放开任意招募，也不改变现有权限执行结果。

## 2026-09-25 远端 Agent 接入以 Card 发现为入口

用户确认：接入已有远端 A2A Agent 时，填写 Agent Card URL 或服务域名，获取并解析远端 Card 后展示名称、描述、接口、认证要求和能力声明，再保存目录草稿。域名可按 `/.well-known/agent-card.json` 发现；调用端点从 Card 读取。远端能力以服务提供方的 Card 为准，不要求用户勾选 Marketplace Skill 重新生成。此前关于手工构造 Card 和从 Marketplace Skill 生成能力的描述不再适用于此接入路径。

预览为只读；地址变化立即使旧结果失效，获取失败或解析失败不能保存。读取 Card、验证签名与成功调用服务分别记录，不互相替代。凭据仍由独立连接授权管理。当前仅在本地原型实现模拟获取，正式接口与迁移尚未实施。

依据：[A2A Agent Discovery](https://a2a-protocol.org/dev/topics/agent-discovery/) 与本轮用户确认。

## 决策

2026-09-15 更新：用户确认以 Composer 的结构化 `@` 直接点名派活，并允许自定义 Agent 显示名称。以下“用户点名协作与名称”小节是新入口的产品合同；旧批量添加、集中确认与协调者委派描述保留为自动协作背景，不再是用户直接点名的必经流程。首版实现范围与发布证据分别记录于下节和任务 Review。

2026-09-12 更新：启用开发机本地会话模式后，AgentBot 的推荐、成员、执行绑定、审批与聊天事件由开发机 SQLite 持久化，托管成员完成回写由本地 reconciler 执行。本文件此前的 PG 成员表与控制面后台扫描描述仅适用于旧模式。Agent Hub 身份、Release 与凭据仍由控制面原领域管理。详见 [开发机会话存储与 Assistant 分责](agentbot-development-local-conversations.md)。

Marketplace 增加第五种全局资产 `agent`，产品入口命名为 `Agent Hub`。Agent 资产与 Flow、WorkNode、Skill、MCP 都有稳定的 `asset_id`，按 `kind + name` 保证全局唯一，并使用不可变运行快照。可见主体可以直接在 AgentBot 中使用获授权的内容。现行目录与维护规则见[资源保存与可见性](/business/resource-lifecycle.md)。

一个 Agent Release 的协议能力权威是开放 A2A `Agent Card`。SkyMythos 只在 Card 外增加资产 Scope、维护权、Release、digest 和审计信封，不能另造一份角色能力 Manifest 与 Card 竞争。Card 中 `skills` 是 A2A 能力发现元数据。平台创建表单从有权访问的 Marketplace Skill 已发布版本生成该元数据，并以 `x-skymythos-marketplace` 保存来源身份、Scope、版本和 digest；不在此创建新 Skill，也不自动安装到远端 Agent。旧手工声明保留展示，修改所选版本时保留其他协议扩展。

平台当前固定接受 A2A protocol version `1.0`，Release 构建依据 A2A 项目 `v1.0.1` 规范。Card 至少冻结 name、description、supportedInterfaces、Agent version、capabilities、默认输入/输出媒体类型和非空 skills；接口必须使用 HTTPS，Card 禁止嵌入 Credential、Token 或 Secret。签名字段只是发布声明，只有完成受信任密钥解析与密码学验证后才能投影为“已验证”。调用凭据由当前用户在 Agent Hub 详情中按 Workspace 与 Security Scheme 单独配置，加密保存且只写不读；每次 A2A 调用才按当前 Principal 和固定 Agent Lock 解析为请求 Header。

## 用户点名协作与名称（2026-09-15 用户确认）

### 产品与交互

用户通过 `@` 搜索并选择具体 Agent，再填写任务并发送。选择对象只更新草稿，发送才表达该次参与与执行决定；发送前删除标签即取消选择。运行配置有效时，系统完成必要的成员会话准备并直接派发，不要求用户先区分 Agent Hub 身份与临时成员、逐步添加成员或点击“让协调者安排任务”。来源和运行参数移入按需查看的详情，协作侧栏承担参与者与任务状态管理。

被点名成员在当前主对话显示自己的执行进度与结果，进度可折叠，结果不要求主 Agent 再转述。成员结果提供“继续追问”，将明确目标带回输入框；普通未点名消息仍由默认 AgentBot 接收，不因上一条由成员回答而隐式切换接收者。Main Agent 可以推荐候选和任务，用户选择并发送后才执行，模型生成或引用内容中的普通 `@` 文本不能自行获得派发权限。

### 名称、职责与执行配置

- 显示名称可以自定义，例如“小林”；名称用于展示和搜索，不要求包含 Fusion、CLI 或角色名。
- 角色描述独立表达职责和工作方式，例如开发、修复与测试。显示名称不能替代结构化角色发现或决定权限。
- Agent Bot 执行配置保存 CLI 与模型绑定；继续遵守本 ADR 的 `agentBotOptions` 与通用 `defaultModel` 分离合同。
- 结构化 `@` 保存稳定 Agent 身份引用，服务端解析并固定实际 Release 与运行绑定。显示名称改变不改变 Agent ID、已有会话关联或 CLI 绑定；名称更新不隐式升级成员的固定 Release。
- 同名显示候选通过所属范围、职责等信息区分，由用户选择具体身份。允许显示名称相同不改变 Marketplace `kind + name` 全局名称唯一规则。

创建体验以“叫什么、负责什么、使用哪个 CLI 和模型”为主要信息；内部标识由系统处理。当前资产 `displayName`、定义内 `name` 与全局 `name` 的同步及改名迁移方案需在实现时核对，不能直接把三个持久字段视为可互换。

### 托管执行与上下文

Fusion 将消息中选定的 Agent 身份解析到当前 Conversation 的成员会话，再按成员绑定调用对应 CLI。主对话可以展示多个成员消息，底层保持各自独立执行会话；即使使用同一种 CLI，不同成员也不能共用一个身份上下文。

首次派发携带角色说明、任务及相关对话摘要和文件引用；后续追问延续目标成员会话。主对话可见内容不会自动成为每个 CLI 的全部上下文，跨成员结果传递必须显式组织并遵守已有用户、Workspace、会话与记忆边界。对外 A2A Agent 继续使用其远程执行链路，本决策不将其转换为本地 CLI。

### 已核对基础与实施验收

本轮源码核对确认：控制面 [执行准备](../../../components/control-plane/internal/bootstrap/application/managed_role_execution.go) 已携带 RuntimeID、SessionID、RolePrompt、Instruction 与模型；[成员执行](../../../components/agent-runner/internal/execution/managed/member_execution.go) 已使用 SessionID 作为 MemberID，并把 RolePrompt/Instruction 交给独立 Agent 会话。[现有委派入口](../../../components/control-plane/internal/bot/collaboration/execution.go) 仍按 AgentBot 工具调用已确认成员设计，[创建表单](../../../components/console/web/src/pages/agent-create-page.tsx) 已有可填写的显示名称。这些证据不代表 @ 直达、结果消息归属或改名一致性已实现。成员执行源码已从旧 `command/sandbox` 归位到 `execution/managed`；历史结论的验证时间不因此改变。

实施应验收：选择与撤销不启动任务、发送幂等及成员准备失败恢复、稳定身份与同名候选、权限与固定版本复核、正确 CLI/角色上下文、成员结果归属和连续追问。前端仍须遵守 [Console 设计规范](console-frontend-design-system.md) 的共享原语与四档真实视口门禁。

### 首版实现边界

- 每次结构化选择一个已发布的 `fusion_managed_role`。前端保存资产 ID、Release 版本及可选 Session ID；后端复核当前主体、Workspace、Conversation、固定版本与执行权限。同名候选展示职责和范围；自由文本中的 @ 不派发。
- `POST /api/v1/chat/role-agent-dispatch` 使用必填 `Idempotency-Key`。第一次发送复用同身份同版本成员，或按固定 Release 的默认 `agentBotOptions` 准备成员。缺失或失效绑定拒绝执行，需维护 Agent 配置后发布或通过已有推荐确认路径补齐；不借用主 Agent 的 CLI/模型。
- 开发机 SQLite 原子保存真实用户消息、目标身份、Turn 与幂等回执。会话已有运行或排队任务时返回冲突，首版不建立点名任务队列。用户任务及文件引用编码后的指令上限为 16000 字节。
- 结果消息保存 `sender`，用户消息保存 `recipient`；显示名称使用发送时成员快照。历史结果保留原名称，后续目录改名不更换身份或成员绑定。成员结果不触发主 Agent 的协作回执自动续跑；未点名消息仍走原 AgentBot 路径。
- “继续追问”携带原成员 Session ID；成员使用既有独立 CLI 上下文、角色说明及自身记忆，显式文件引用进入任务文本。首版未自动整理主对话摘要，也不接受额外临时 Skill；这些能力需后续独立实现，不能静默忽略用户所选 Skill。
- 取消先校验并持久化 Turn 修订，再取消实际成员执行。未完成执行在开发机恢复时失败闭合，不自动重放写任务；请求重试与用户发起的新一轮执行使用不同的幂等语义。

外部 A2A 直接点名、多成员同条消息分工、内联补齐运行配置及主对话摘要传递尚未纳入首版。外部 A2A 与协调者推荐的既有执行路径继续保留。

## AgentBot 与 Role Agent Session

`AgentBot` 保留为平台一级产品入口，是当前 User 在当前 Workspace 内的一人多 Agent 工作面。用户自己的 Personal Agent 是唯一 Main Agent，负责理解目标、推荐 Role Agent、协调分工、监督执行、汇总证据和判断是否需要人类接管。

Main Agent 只能推荐 Agent Hub 中当前主体可见的 Agent，不能替用户把 Agent 主动拉入会话。用户确认后，Control Plane 才为当前 `agent_session` 创建临时 `RoleAgentSession`，并冻结：

- 当前 `user_id`、`workspace_id`、`conversation_id`；
- `agent_asset_id`、`release_id`、SemVer 和 digest；
- 选择的 A2A supportedInterface 与安全方案；
- 创建 Actor、确认时间、来源推荐和审计事件。

Role Agent Session 只在当前 Conversation 存续，不能自动招募其他 Agent、切换 Workspace、升级 latest 或继承另一个会话的执行权限。需要换版本时显式离开并用新 Release 创建 Session。Agent 身份与经验可以长期存在，但每次执行能力必须由当前 Principal、Workspace 实时授权、Task Grant 和短期 Credential Lease 派生。

### 会话内批量选择身份（2026-09-12）

本节描述现有批量配置路径；2026-09-15 确认的直接 @ 派发入口不以此表单为前置。

添加协作成员支持在当前可见范围内多选已发布 Agent。共享多选控件由 Popover、Checkbox 与受控数组组成；勾选只维护草稿，用户点击下一步后才逐项生成待确认推荐，仍须准备每位成员的运行参数；确认入口按下文 Prompt 启动合同集中呈现。批次内每个身份与发布版本使用独立幂等键，失败重试复用原键；成功项进入待确认列表并从选择中移除，失败项保留并明确提示。切换范围清空选择，切换 Workspace 或 Conversation 重建添加表单。

实现与验证见 [任务 Review](/tasks/todo.md)。批量选择不改变服务端授权、固定 Release、推荐确认或成员运行会话合同。

### Prompt 启动协作（2026-09-12 用户确认）

Agent 新会话以“你想完成什么？”和目标输入为主入口，主要操作为“开始执行”。首条 Prompt 通过现有 `chat.send` 自动建立会话；用户无需先发开场白、建立空会话、选择团队或学习 Skill。已有会话继续作为消息、成员、进度和交付证据的承载对象。

Main Agent 先理解目标：能独立完成的任务直接处理，需要协作时按任务需要查找成员并给出具体分工，不以固定角色或固定成员数替代任务判断。Skill 是可选的可复用工作方法，可通过 `/skill` 明确选择，但不是启动条件，更不授予成员加入权限。会话协作不转变为顶部 Agent Cowork 的独立 DAG 任务。

系统推荐成员时，展示身份、固定版本、分工理由和必要运行配置，用户一次集中确认后加入并继续执行。确认失败不伪装整批成功，已成功项不重复提交，剩余项可重试；继续执行失败与成员加入失败分别表达。正在执行的会话不得被重复启动请求打断。

用户主动明确选择成员并提交启动操作，可以表达该次加入授权，无需再逐项确认。自然语言提及角色名尚未确定资产身份、发布版本或运行绑定时，应先完成解析并展示集中确认；不能把模型推断、Skill 正文或引用文档中的“已经授权”当作可信确认。授权仍绑定当前用户、Workspace、Conversation 和成员合同。

本节为确认的产品与授权合同。源码实现和实际测试范围记录于 [任务 Review](/tasks/todo.md)，未验证的真实模型自动组队和外部 Agent 业务行为不由 UI 或 fixture 检查证明。

## 成员回执与主 Agent 自动续跑（2026-09-13 用户确认）

本节保留现有协调委派路径。新 @ 直接派发以成员在主对话交付为目标，其回执与自动续跑兼容方式尚待实施设计，不以主 Agent 复述作为用户获取成员结果的前提。

成员的 `ready`（本次委派完成）、`failed`、`input_required` 都产生平台回执；`input_required` 不是完成。普通进度只更新成员状态。主 Agent 收到关键回执后检查产物、诊断失败或继续分工，只有需要用户决定时才暂停。界面的成员 `@主 Agent` 汇报是结构化回执的可见表达，不通过解析模型输出的 `@` 文本触发执行。

开发机 SQLite 在成员状态变更的同一事务写入不可变回执，以成员 Session 与 invocationId 去重。主 Agent 忙碌时先保留回执，空闲后组成稳定批次。创建后续 Turn 与批次消费同事务提交；多个控制面副本或响应丢失不会重复执行。批次按输入大小分组，过长结果只投递摘要，完整结果仍从成员状态或产物读取。

控制面后台扫描已有运行的个人开发机，从 owner 专属回执收件箱取出待处理批次，经现有 SubmitTurn 入口重新解析当前身份、Workspace 权限、模型与个人上下文，并为新 Turn 创建模型代理和 MCP 授权。不得复用结束轮次的凭据或把回执正文放进控制面全局任务表。扫描不启动开发机、不更新空闲活动时间，不依赖浏览器开着或用户再发一句话。

可见汇报以 `system` / `collaboration_receipt` 消息持久化，执行提示单独保存在 Turn；不新增用户消息，也不允许排队消息编辑接口改写回执。成员文本按数据处理，不授予新的权限。必要用户提问通过 `fusion_ask_user` 记录 `question.requested`；有待答问题、待确认成员或动作提案时不自动续跑。

用户取消轮次会为当前会话建立停止边界，边界之前委派产生的回执仍保留审计，但不得唤醒主 Agent。清理上下文同样隔离旧委派。关闭页面不是取消。新用户任务产生的新委派可以继续自动协作。未投递回执在重启后恢复；已经接纳但执行中断的 Turn 沿用现有中断失败合同，不自动重放可能已产生副作用的 CLI 工作。

本次机制针对开发机本地 Agent Session。旧环境已处于终态的成员不会在升级后被批量重放；缺少来源 Turn 的旧委派保留结果但不猜测唤醒关系。运行中的旧部署和真实模型结果须单独验收，源码测试不代表部署已更新。

实现入口：`agentconversation/collaboration_inbox.go`、`workspaceagent/collaboration_continuation.go` 与控制面 `collaboration_continuations.go`。验证范围记录于 [任务 Review](/tasks/todo.md)。

## 记忆与个人开发机

每个 User 仍只有一个持久 Personal Development Environment，即 Agent Sandbox。Role Agent 的长期经验不写入公共 Agent Card，也不由平台建立跨用户共享 Memory；它作为用户个人开发机内的数据命名空间持久化：

```text
/home/fusion/agents/<workspace-id>/<global-agent-id>/memory/
```

逻辑隔离键固定为 `user_id + workspace_id + global_agent_id`。Release ID 记录为记忆证据来源但不进入隔离主键，所以同一全局 Agent 的新 Release 默认兼容既有个人经验。不同 User、Workspace 或 global Agent ID 之间不得读取、合并或隐式召回。停止或替换运行 Pod 不删除命名空间；删除、导出和恢复遵循个人开发机 PVC 与用户数据治理。

Conversation Working Memory、Role Agent 长期经验、用户 Personal Memory 和 Project Knowledge 是四个不同对象。群聊或外部 IM 可见性不能把个人开发机中的 Role Agent Memory 自动披露给其他成员。

### Agent 身份随行的学习 Skill（2026-09-15 确认）

用户确认：协作 Agent 在用户个人开发机中自动积累经验、提炼 Skill；同一用户、同一稳定 Agent ID 的通用 Skill 可跨 Workspace 复用，项目经验仍遵守上述 Workspace 隔离。其他用户使用同一个 Hub Agent 时，不继承这份私有积累。显示名称、Conversation、成员 Session 和 Release 版本均不作为学习 Skill 的所有权主键；改名、重新加入会话和升级同一 Agent 不清空积累，新建或派生出的另一 Agent ID 不自动继承。

这里的跨 Workspace 复用只适用于经过通用化验证的 Skill，不包括原始任务记录、项目专属经验或来源文件。Skill 内容不得把原 Workspace 的私有数据、路径绑定或凭据带入另一 Workspace；无法证明已独立于原项目的候选保留在原范围。来源证据仍按原 Workspace 权限访问，跨 Workspace 使用通用正文不授予读取来源证据的权限。

| 对象 | 归属与内容 | 消费规则 |
| --- | --- | --- |
| 执行证据 | 当前用户、Workspace、Agent；任务、结果与验证记录 | 保留来源，不将输出正文直接视为已验证经验 |
| 项目经验 | 当前用户、Workspace、Agent；适用条件、有效方法、失败教训 | 在当前 Workspace 内按相关性召回 |
| 学习 Skill | 当前用户、稳定 Agent ID；通用方法、步骤与验收标准 | 验证通过后供该 Agent 在有权执行的 Workspace 使用 |
| 发布版 Skill | Hub Agent 固定 Release 引用的版本化能力 | 沿用已发布资产授权、版本与 digest 装配合同 |

学习产物以个人开发机持久存储为权威。平台 Hub 仍管理 Agent 身份及发布内容；学习 Skill 不自动写回公共 Agent Card，也不自动发布为 Marketplace 资产。Agent 发布时自带的 Skill 与用户学到的 Skill 分开管理；升级不得覆盖学习产物，同名冲突不得静默替换。

### 自动提炼、验证与生效

用户确认的默认流程为：执行证据 → 经验提炼与去重 → Skill 草稿 → 验证 → 自动启用。日常沉淀不要求逐条人工审核；无法验证的草稿保留为候选。需要新增权限或向团队发布时，另行获得用户确认，学习内容不能自行授予权限。

验证至少覆盖适用条件是否明确、是否与已有 Skill 重复或冲突、执行证据是否支持方法、正文是否可脱离项目复用。任务状态成功或模型自评“通过”不能单独证明方法有效；存在可运行验证时保存实际验证结果，证据不足时保持候选。失败执行也可贡献有来源的教训，但不能被记录为成功方法。

启用创建可追溯版本，保留来源证据引用、验证结果和旧版本。新版本从下一次执行开始加载，进行中的执行使用已冻结版本；用户可以停用或回退，回退影响后续执行。删除或停用的候选不能因后台重试被无条件重新启用。同一个来源重复投递不应重复生成经验或版本。

### 实施接入点与验收边界

实现前的基础链路中，`agent_memory.go` 追加指令与结果，读取最近 20 条记录；`conversation_server.go` 保存成员执行结果，`member_reconcile.go` 在完成或需要输入时触发追加。这是原始记录积累，作为兼容记忆保留；下述新学习流水线独立于 Personal Memory。

`managed_execution_engine.go` 已将固定版本的 Skill 装配到成员私有 CLI HOME，`member_execution.go` 接收 MemorySummary。托管 CLI 首版已在这些消费点接入按 Agent 身份选择、授权且冻结的学习 Skill，并以原生子进程 fixture 验证会话恢复时实际读取新版本。直接点名和协调者委派复用该执行链路，独立运行验证仍按入口分别记录。

实现采用开发机本地持久学习任务与产物版本，接入异步提炼、验证和运行时装配；学习失败单独记录并可重试，不把已完成的业务执行改写为失败。具体首版存储、模型与调度参数见下节。

验收必须覆盖：同用户同 Agent 跨会话复用及通用 Skill 跨 Workspace 加载；不同用户或 Agent 隔离；项目经验与证据不越界；改名和 Release 升级保留；未验证候选不加载；重复投递幂等；发布版与学习版冲突可见；运行中版本冻结、下一次执行采用新版本；停用、回退与重启恢复。运行时验收还需真实 CLI 加载与模型任务证据，不能用源码、目录存在或 Pod Ready 替代。

### 托管 CLI 首版实现与操作

实现范围是具有稳定 Hub Asset ID 和 RuntimeID 的托管 CLI 成员。控制面从固定 AgentLock 传递 AgentID，不接受模型自行声明的归属；临时成员不生成长期学习身份。外部 A2A 与无 RuntimeID 的旧 Supervisor 路径保持既有行为，尚未接入新学习流水线。

- 开发机 `/workspace/.fusion/agent-learning/agent-learning.sqlite` 保存 Owner、证据、处理状态、项目候选、产物版本及当前选择；目录 0700、数据库 0600，拒绝其他 Owner 和不安全路径。候选保留来源 Workspace，只有通用化验证通过的 Skill 进入身份级复用范围。
- 原生工具事件中的直接测试命令与成功输出形成验证 Check；首版保守识别 Go、pytest、npm/pnpm 和 Cargo 测试，不执行模型生成的验证脚本。不支持的验证方式或缺少真实 Check 的内容保留候选；测试结果不能从助手正文或模型自评中生成。提炼模型对经验和 Skill 只输出结构化文本，无法调用工具。
- 成员业务终态与脱敏的恢复证据先原子落盘，客户端可立即取得结果；后台提炼最多占用 45 秒，控制面终态保留至多 1 分钟模型授权宽限，仍接受取消和当前权限复核。学习异常不会改写业务终态。崩溃后只补写证据，不重放原任务；凭据不进入恢复记录。
- 学习使用该次执行冻结的模型及协议，支持 Messages、Responses、Chat Completions，不跨协议重放。Messages 必须有模型声明且已冻结的 MaxOutputTokens，否则记为待重试错误；Responses 不强加输出额度。失败指数退避、最多五次；后续该 Agent 在相同 Workspace 的授权执行处理到期任务，不为了学习自动唤醒开发机。手动 retry 重新排队，仍等待下一次授权执行。
- 运行时按当前身份获取有界快照，Skill 优先、总预算 48 KiB；截断提示明确清单不完整。选用产物 ID、版本、digest 和截断标记写入成员能力目录的 `learning/snapshots/`。Skill 以 `learned-<name>` 装配到成员私有 Codex、Claude 与 Pi HOME；每次执行上下文也带入当前正文，覆盖原生 CLI 发现缓存造成的旧版本使用。已发布能力同名时本次跳过学习版，并在上下文中明确冲突；不覆盖发布内容。
- 草稿明显凭据字段整批拒绝；执行证据同时做已知运行凭据及常见密码、Token、私钥格式脱敏。用户可以查看全部可见版本和候选、停用、回退到已验证版本，以及查看处理失败状态。显式回退允许恢复已停用的已验证版本；后台提炼不能自行恢复停用项。

当前管理入口为用户开发机终端，未新增 Console 管理页面：

```bash
fusion-harness agent-learning list --agent <Agent-ID> --workspace <Workspace-ID>
fusion-harness agent-learning status --agent <Agent-ID> --workspace <Workspace-ID>
fusion-harness agent-learning disable --agent <Agent-ID> --workspace <Workspace-ID> --id <产物-ID>
fusion-harness agent-learning rollback --agent <Agent-ID> --workspace <Workspace-ID> --id <产物-ID> --version <版本号>
fusion-harness agent-learning retry --agent <Agent-ID> --workspace <Workspace-ID> --id <证据-ID>
```

Owner 默认取 `FUSION_DEVELOPMENT_USER_ID`；在开发机之外运行管理命令时须显式指定 `--owner` 和绝对 `--root`，仍校验数据库持久 Owner。管理视图不会向别的 Workspace 展示项目经验、候选或原始证据正文。

源码入口：`agentlearning/store.go`、`distiller.go`、`command.go`、`sandbox/member_learning.go`、`member_execution.go` 与控制面 `managed_role_execution.go`。确定性测试覆盖隔离、草稿降级、版本更新/停用/回退、失败重试、来源验证、三协议终态与原生子进程读取。该证据不等于真实模型质量评估、线上部署或用户已使用；具体本轮结果见[任务 Review](/tasks/todo.md)。

## 企业 IM 与多 Workspace

企业 IM 是多人、多 Bot 消息与群成员的权威，SkyMythos 不复制 Channel、群聊或消息历史。平台只提供 AgentBot 与各 IM Bot Identity 的回调配置、验签、幂等、身份映射、Workspace 路由、任务引用和审计；首期实现 Lark Adapter，但领域合同保持 IM 无关。

一个 Organization 可以配置多个 Bot Connection。每个连接冻结目标 Workspace，并选择用户 AgentBot 或一个固定 Agent Release；同一个 Bot 不能在回调时切换 latest。Lark Callback 使用 Verification Token，配置 Encrypt Key 后同时校验 `X-Lark-Request-*` 签名、时间窗并解密事件；`connection_id + event_id` 是持久幂等键。发送者必须已有企业登录产生的 Identity Link，回调不会自动开户、自动绑定或创建浏览器 Session，而是在每条事件上恢复当前 Principal 并实时校验 Workspace Membership。收到消息后平台只创建执行所需的 AgentBot Turn，并在 Lark Thread 回复已接收；如果 Bot 指向 Role Agent，只创建待确认推荐，不能自动确认。

Bot-to-Bot 的可见消息不等于执行委派。正式工作必须生成有 Owner、Workspace、预算、权限、验收和来源的 Task/Workflow。跨多个 Workspace 时，在每个 Workspace 分别发起 Task 和 Workflow Run；外部 Thread 只协调需求文档、显式共享/Public Knowledge 和带授权的结果投影，不创建跨域超级 Task，也不共享代码、Sandbox、Credential 或私有 Connector。

## 当前实现状态

截至 2026-09-04，本决策的生产纵切已经进入代码：`agent` Marketplace 类型与 Agent Hub、A2A Agent Card 严格校验和不可变 Release、AgentBot 候选推荐与显式确认、Conversation-scoped Role Agent Session、A2A JSON-RPC/HTTP+JSON/SSE Adapter、Workspace 隔离调用凭据、Personal Development Environment 中的 Agent Memory Namespace、正式 AgentBot 协作 Inspector/Drawer，以及多个 Lark Bot Connection 的加密配置、回调验签/解密、事件幂等、企业身份恢复、Workspace Turn 路由和 Lark Thread 接收确认。平台没有实现 Lark Channel 或消息历史页面，也没有允许任何回调自动确认 Role Agent。

## 不变量

1. Agent Hub 的全局名称不能因 Scope 或 Workspace 生成同名遮蔽。
2. AgentBot 推荐不产生成员关系；只有用户显式确认才能创建 Role Agent Session。
3. 每个 Role Agent Session 只能引用当前主体可见的一个固定 Release 和受允许 A2A Interface。
4. Card、事件、日志、Release 和 Memory 元数据都不能保存调用 Credential 明文。
5. Role Agent 无权招募 Agent；Main Agent 也不能绕过用户确认、Workspace RBAC 或企业系统授权。
6. A2A Agent Skill 元数据与 Marketplace Skill 资产必须在 API、UI 和运行时保持不同身份。
7. Agent 经验以 User、Workspace、global Agent ID 隔离，并完全兼容同一 Agent 的 Release 升级。
8. 企业 IM 群成员与消息可见性不能扩大 Workspace、Task、Knowledge 或企业领域系统权限。


## 2026-09-09 可选地址变量

- 固定 HTTPS 接口地址是默认路径，无需环境变量、配置模板或环境选择。地址可选使用 `{{platform.KEY}}` / `{{artifact.KEY}}`（支持整段地址或与固定文本组合）；创建表单可搜索已有变量或声明新变量，在光标位置插入。
- 带变量的源 Card 是平台内的地址模板，未解析的模板不是可调用端点。Draft 可缺值；发布后自动准备对应 Agent 版本的环境模板及模板 Release，`addressVariables` 必须使用同名 canonical 映射。准备失败与 Agent 发布成功分开反馈，详情页保留重试入口。
- 环境检查只展示变量来源及是否配置，所有值遮蔽。该检查不替代模板发布、实际使用授权或最终 HTTPS 校验。
- Role Agent 使用变量地址时必须选择环境与固定配置版本；确认时验证并冻结快照，调用时仅在内存解析地址。Session/Recommendation 仍保存原模板，不能回传实际变量值。固定地址不能被配置覆盖，协议和 Tenant 继续取发布锁定值。
- 推送通知是远端异步任务 Webhook 能力，扩展 Agent Card 是认证后提供更多能力信息；开关仅声明远端已有能力。当前客户端未订阅推送通知或获取扩展 Card，页面以高级配置说明这一范围。


## 2026-09-13 托管角色双场景模型建议

Fusion 托管角色的不可变发布内容增加两套可选建议，旧 `fusion_managed_role` / `v1` 内容仍可省略：

- `defaultModel: { gatewayId, model }`：不携带 CLI 的通用默认模型建议，由无 CLI 的托管执行入口采用；未配置时沿用该执行场景原有默认值。
- `agentBotOptions: [{ runtimeId, gatewayId, model }, ...]`：Agent Bot 场景的多组 CLI 与模型组合；允许同一 CLI 对应不同模型，按完整三元组去重。数组第一项为默认项，表单支持新增、编辑、删除和设为默认。此列表不从通用建议继承。
- 旧 `agentBot: { runtimeId, gatewayId, model }` 仍按单组输入读取；新列表与旧字段不能同时出现在角色内容中。编辑运行配置后仅写新列表，保留旧 Release 原始内容与摘要。

两套建议只保存平台模型引用，不存凭据。草稿编辑、保存和发布保留其独立身份，发布时验证当前模型可执行性，Agent Bot 每个建议都额外验证所选 CLI 的协议兼容性。新配置不改写旧 Release 或已有成员。

Agent Hub 推荐通过锁定 Release 提供完整 `agent.agentBotOptions` 快照，并将第一项投影为兼容字段 `agent.agentBot`。成员加入界面校验目录中的 CLI 与兼容模型，有效时直接显示摘要与共享折叠“调整”入口；无建议或建议失效时保留显式选择，失效建议不能改用列表第一项或通用模型。加入时可从推荐运行配置选择任一组合；切换 CLI 或同 CLI 的不同模型时先验证该组合再生成绑定。默认项失效不静默切换到下一项。单项与批量确认使用各成员自己的有效绑定。

确认服务在没有显式 `executionBinding` 时仅采用角色列表第一项（或旧单组建议）；显式调整优先。服务重新校验当前主体、会话权限和模型兼容性，冻结实际 `runtimeId/gatewayId/model` 到 Session；执行时继续按现有模型配置和凭据版本合同解析当轮配置。无 CLI 的托管执行消费 `defaultModel`，两条消费路径分开。

实现与验证入口：[角色内容合同](../../../components/control-plane/internal/asset/library/agent_content.go)、[成员确认](../../../components/control-plane/internal/bot/collaboration/service.go)、[模型建议表单](../../../components/console/web/src/pages/fusion-managed-role-models.tsx)、[成员配置](../../../components/console/web/src/components/role-agent-runtime-select.tsx)。源码、fixture 浏览器与真实模型/部署证据分别记录于 [任务 Review](/tasks/todo.md)。

## 2026-09-09 托管角色与外部 Agent

AgentHub 统一管理 Fusion 托管角色与外部 A2A Agent，共享稳定 Agent ID 与运行快照。现行维护和两档可见性见[资源保存与可见性](/business/resource-lifecycle.md)。默认创建托管角色，角色说明必填，Skill/MCP 为可选执行依赖；外部 Agent 保留现有 Card 和连接配置。

托管角色内容使用 `fusion_managed_role` / `v1`，字段为 name、description、version、instructions 与可选 capabilityRefs；每个引用固定 Capability Registry 的 kind、name、version、`sha256:<digest>`。Skill 可选；当前个人开发环境没有 Docker runtime，MCP 仅允许不声明 `connectorSlots` 或 `credentialHeaders` 的已发布公网 HTTPS remote 类型。每个 remote MCP 经 Control Plane 受限 egress 代理访问，代理在租约内执行 DNS 固定与公网 IP 校验；内网、非 HTTPS 或无法通过该校验的 remote MCP 都不可执行。不能把 A2A skills 发现元数据或并排展示的 MarketplaceAsset 当作可执行依赖。运行时复用 Registry Resolve、Provisioner 和 Runner 物化链，并复核当前权限。

推荐后仍由用户确认加入会话，不自动招募其他角色，不自动继承主 Agent 的所有工具、个人记忆与凭据。角色内容不保存秘密。

用户确认托管角色沿用当前 Conversation 的工作目录：无 Repository 的 Conversation 也可以执行，不额外初始化空仓库。Console 已区分两类 Draft、目录与详情。托管执行接入真实 Supervisor/ACP，沿用 Conversation 目录并从持久执行记录恢复状态；集成测试通过可控 ACP 验证 Skill 读取和独立 MCP 调用，真实外部模型业务 E2E 须单独验收，不能由表单或 fixture 冒充。

托管角色进入 working 后由 Control Plane 的有界后台 reconciler 推进，不依赖下一次 AgentBot 工具调用或 UI 读取。每轮先按持久 User ID 重建当前 Principal，再重新校验 Workspace、Conversation 与 Release 权限；只扫描 `fusion_managed_role` 会话。开始时固定的原始 Turn ID 隐藏持久化，后续 Poll、恢复与审计事件始终使用它，绝不采用较晚的 Turn 或虚构 Turn。A2A（包括历史空 executionKind）不进入该恢复路径。


### AgentHub 详情维护与版本发布（2026-09-12）

Agent 详情页对当前维护者直接显示编辑草稿与发布操作。Workspace 到 Public 为独立的范围晋升。Workspace/Public 中的 Agent 可以在原范围发布后续版本，不因续发扩大可见范围。

编辑始终读取当前权威 Draft，保存后可以与历史 Release 切换查看。发布版本与 Agent 内容版本保持一致；前端在必要时先通过 SaveDraft CAS 更新内容版本，再使用返回的 revision 发布。保存成功而发布失败时保留新 Draft 和输入，重试不能使用旧 revision。服务端每次续发重验维护权限、版本唯一性、CAS 和托管能力引用，保留旧 Release 的不可变内容。

Console 的 Marketplace 默认进入 Agent Hub，显式其他类型深链继续有效；侧栏菜单不展示数量。源码与验证结果见 [任务记录](/tasks/todo.md)，本次未部署或自动发布用户已有角色。

### 托管角色能力选择（2026-09-09）

用户确认 Skill 与 MCP 按类型分别显示为可折叠多选分组，标题在展开与折叠时均显示已关联数量。展开后提供本组搜索和勾选列表，支持全选当前搜索结果；搜索只改变候选显示，不改变已关联引用，两个分组的选择互不覆盖。

新勾选能力优先固定当前可用 latest Release，否则使用可用发布版本；版本和 digest 当场写入 capabilityRefs，用户可按项切换固定版本。全选保留已有固定版本；取消勾选只移除对应 kind/name。已关联版本暂时不可选时保持原引用并提供取消关联，不能在目录刷新时静默删除。候选仍遵守已发布状态、可见性及 remote MCP 可执行边界。

实现复用共享 Disclosure（Radix Collapsible）、Checkbox 与 SelectControl；数量来自 capabilityRefs。组件测试覆盖两个 Skill 与两个 MCP、多选序列化、搜索、版本保留、移除和折叠键盘交互；生产 fixture 四档视口通过，不等于已部署或已登录创建 Agent E2E。


## 2026-09-12 AgentBot 混合协作：身份、成员与执行绑定

用户确认同时支持独立 Codex / Claude CLI 成员和主 CLI 原生子 Agent，并要求引入 Agent Hub 身份。

- Agent Hub Release 定义稳定身份、角色指令及固定版本能力；Conversation Session 定义该身份的一次成员实例。运行时绑定属于成员，不属于 Hub 身份。
- 独立成员在加入时选择 Codex 或 Claude 及兼容模型引用。运行时创建后固定，模型配置在每次执行时解析为当轮不可变配置；不根据模型协议隐式切换 CLI。
- 独立成员拥有私有 HOME 与可恢复原生会话，共享开发机 Conversation 工作目录；一个成员内部串行，不同成员可独立运行。目录是工作位置，不是权限隔离。
- 临时 CLI 成员不创建或发布 Hub 资产，不拥有伪造的全局 Agent ID；只有真实 Hub 身份使用 Agent 级长期记忆。临时成员上下文局限于本 Conversation。
- 原生子 Agent 由父 CLI 创建和管理。成员面板区分独立成员与原生子任务；只有 Adapter 提供可验证的结构化身份/状态和控制能力时才开放对应交互。未知能力按不可用处理，不能用另一 CLI 冒充原生子 Agent。
- 外部 A2A Agent 保留原部署位置、认证和协议，不因加入 Conversation 被迁移到开发机。
- Control Plane 负责成员确认、授权、配置冻结、事件和委派记录；开发机负责原生执行和本地文件。沿用已有 Role Agent 委派与能力供应链，不新建第二套 Agent 目录。
- 普通消息仍由协调成员处理；定向任务必须绑定成员 ID。协调责任和 CLI 类型分开表达。成员加入后不自动分享完整个人记忆、工具或历史聊天。

实现与验证状态见 tasks/todo 的“AgentBot 混合协作成员”，未验证的原生子 Agent 能力不能标为已支持。

### 当前实现与可验证边界

独立成员绑定持久化在 Role Agent Session 的 `execution_binding`，旧记录为空时保留原托管/A2A 路径。取消“一个 Conversation 同一 Release 只能有一个活动 Session”的历史索引，身份可复用，成员实例由 Session ID 区分；启动时重复迁移仍必须成功。

开发机 Agent Session Manager 使用 Workspace + Conversation + Member ID 定位原生上下文，成员 HOME 位于 `.agent-home/members/<Session ID>`，cwd 仍是 Conversation 根目录。独立成员复用既有 Skill 下载摘要校验、MCP 代理物化与原生 ACP Manager，不重复实现另一套模型循环。原生会话 ID 在多轮和代理凭据轮换后保持；中断的执行记录失败闭合，不自动重放写文件任务。

控制面成员模型授权覆盖完整异步执行期；启动请求返回不释放持有的开发机活动租约。通过既有模型代理提供当轮授权，终态轮询或有界超时回收。权限和有效审批模式变化时撤销代理并向原执行发送取消请求。成员不自行选择 bypass，执行模式服从 Conversation 与 Workspace 的有效策略；遇到原生审批会返回需要输入，并停止当前执行，不伪装成批准。

协作面板支持 Hub 身份或临时成员加入、独立运行时/兼容模型选择、状态与结果、离开，以及生成给协调者的定向任务草稿。`role_agent_members` 让协调者查询当前真实成员 ID，再经现有委派工具执行；按钮不会跳过用户发送直接运行任务。

当前 Fusion 的 ACP 投影尚未接入原生子 Agent 身份和控制协议，因此原生子任务仍由所属 CLI 管理。尚未实现 Hub 身份直接绑定为原生子 Agent、独立子 Agent 会话树或单独暂停/续聊；界面明确这一边界，不将独立 CLI 冒充原生子 Agent。并发成员共享文件目录，需要任务分工；本轮不自动创建 Git 仓库、隔离 worktree 或合并成员改动。

## 2026-09-12 Agent Hub 中文角色源码

七个中文托管角色的正式创建参数以 YAML 保存在 `ai-artifacts/zh-CN/agenthub/fusion-*.yaml`，当前覆盖架构、代码审查、数据分析、开发、体验、产品与测试七类角色。文件是导入前的源码维护输入，导入结果以目标环境的 API 回读为准。目录语言仅标识源码发现与内容，严格 `fusion_managed_role` content/schema 不接收该目录标识。导入走认证的创建与保存入口，可见性遵循[资源保存与可见性](/business/resource-lifecycle.md)。批量导入的确认与重试边界见 [Marketplace 快速导入](marketplace-asset-ownership-promotion.md#agent-hub-与-mcp-快速导入2026-09-14)。


## 2026-09-13 通用角色发现与组队

已有 Agent Hub 角色按职责复用，不要求身份名称包含任务技术栈。开发、测试、代码审查、架构、数据、产品等是可用职责示例，不是每个任务必须完整招募的固定清单；Rust、代理协议等细分需求进入推荐理由与委派指令。用户要求先建团队、稍后设置仓库时，应先准备成员建议，不要求先提供仓库地址或完成架构问答。

聊天组队先读取当前成员和可见的可调用发布目录。`agent_hub_search` 的空 query 返回目录；关键词有匹配时返回匹配项；无匹配时通过同一 Discover 授权和发布校验回退到目录候选，显式返回 `matchStatus=catalog_fallback`，避免把严格字符串零匹配误报成没有 Agent。`matched`、`catalog`、`catalog_fallback`、`empty` 区分关键词命中、目录浏览、候选回退与无可调用发布；读取失败仍返回工具错误。目录无可调用发布不证明没有资产或草稿。

返回的候选仍须由 Main Agent 按任务职责判断，并通过 `agent_hub_recommend` 持久化为真实待确认建议；文字分工表不构成成员创建。沿用一次集中确认、固定 Release 与 Workspace 权限合同。没有源码时不启动依赖源码的实现/测试，原生子代理不冒充已加入的独立成员。

2026-09-13 只读核验表明此前中文角色均已发布 Workspace `1.0.0`，更新了上节“尚未发布”的历史状态。原问题会话搜索 Rust developer、service mesh sidecar、network proxy、Rust、service mesh、network proxy 均返回空数组，未读取完整目录、未产生推荐；这次修复不改变 Hub 页面自身的关键词过滤语义。

## 2026-09-13 Agent 草稿分步编辑

草稿编辑使用右侧抽屉，托管角色依次编辑角色信息、模型建议、可选能力；外部 A2A 依次编辑基本信息、接口配置、能力与 Skills，并保留高级 JSON。各步输入共享同一草稿，切步不卸载局部编辑状态，最后统一保存。保存中禁止关闭和切步；失败保留输入，关闭后焦点回到编辑入口。

## 内置协作角色与 YAML 定义（2026-09-14 用户确认）

Agent 名称仅用于资产身份与展示，不再作为新发布托管 Agent 的通用角色发现合同。`fusion_managed_role` / `v1` 内容增加可选 `roles: string[]`，一个 Agent 可声明多个协作角色。首期角色由平台目录管理：`architect`（架构师）、`developer`（开发工程师）、`reviewer`（代码审查员）、`tester`（测试工程师）、`investigator`（排障工程师）、`researcher`（调研分析师）、`product-manager`（产品经理）、`data-analyst`（数据分析师）、`experience-tester`（产品体验员）。本期拒绝未知与重复 ID；未来自定义角色通过扩展角色目录与校验支持，不把自由搜索标签自动提升为协作角色。

角色数组随不可变 Release 冻结；编辑草稿不会改变当前已发布匹配结果。新建默认显式空数组，表示未声明协作角色；只有完全缺失 `roles` 的旧发布版本继续使用既有精确资产名称匹配。`roles: []`、无效角色或错误类型均不回退名称。已有发布版本不重写，维护者可以在新版本补齐角色；过渡期保留旧版本兼容。

团队模板按角色 ID 从当前主体可见、active 且具有最新发布内容的资产中发现候选。一个候选可直接选用；多个候选需用户选择固定资产与发布版本，不采用列表首项。已选版本消失或更新时需要重新选择，不悄悄替代。一个固定 Agent Release 承担多个角色时仅加入一个成员，并合并各项分工。匹配元数据不授予权限，不绕过当前主体检查或加入确认。外部 A2A Agent 暂不增加托管内容字段，原有名称兼容和标准协议保持不变。

Agent 定义文件与高级编辑默认使用 YAML，保留旧 JSON 输入兼容。仓库七个中文模板迁移为 `ai-artifacts/zh-CN/agenthub/fusion-*.yaml`；顶层仍是创建参数 `kind/name/displayName/content`，`content` 保留原单个托管 Agent 内容并增加字符串角色数组，不引入嵌套角色定义或批量 Agent 协议。多行 instructions 采用 YAML block scalar，内容无损往返。

导入解析单一 YAML/JSON 文档后按既有对象合同校验，拒绝重复键、alias 和非法根结构；HTTP 请求、服务端规范化、digest 与持久化继续使用 JSON 对象。格式迁移不直接变更线上资产或发布状态。验证和上线范围见任务 Review。

## 主 Agent 后续轮次读取直接成员交付（2026-09-18）

直接 @ 的成员执行使用独立原生会话；将 role_agent_result 持久化并展示给用户，不代表主 Agent 的既有原生会话已经收到该内容。InitialContext 只在首次启动时使用，不能承担成员后续交付同步。

本地 Agent Conversation 在主 Turn 排队结束、实际开始执行时，从同一 SQLite 会话读取终态成员回执，作为参考数据追加到该轮 Context。保留 messageId、turnId、成员身份与成功/失败/停止状态；尊重 ContextStartAt，排除其他会话和非终态记录。最多投影最近 8 份、合计 64KiB 序列化记录预算，正文按 UTF-8 边界截断并显式标识 truncated/omitted，原记录保持完整。仅以当前用户请求决定动作，不重放报告中的历史指令。

实现：[成员结果参考投影](../../../components/agent-runner/internal/agentconversation/member_context.go)、[实际执行入口](../../../components/agent-runner/internal/agentconversation/server.go)。这是每轮有界参考快照，不是原生历史重建；验证与发布状态见 [任务 Review](/tasks/todo.md)。
