---
type: Technical Proposal
title: 基于 GroupChat 共享总线的多 Managed Agent 驻群协作与群定时任务技术方案
description: 定义平台级 IM Bot 与多 Managed Agent Bot 在单聊与群聊全景下的信息、资料、四域记忆隔离、跨 Bot 物理群归并、mcp-gateway 可信回源工具解耦、异步防死锁委派、群定时任务调度及存量代码退役路线（路线已确认、待编码实施）。
tags: [im, groupchat, managed-agent, autopilot, schedule, delegation, mcp-gateway, memory, groupmaterials, lark, architecture]
status: draft
updated: 2026-12-19
sources:
  - id: adr-im-sandbox
    resource: ../adr/im-user-group-sandbox-execution.md
    title: IM 默认执行按用户与群划分 Sandbox
  - id: adr-managed-e2b
    resource: ../adr/managed-agents-e2b-architecture.md
    title: Managed Agents 与标准 E2B 沙箱架构
  - id: adr-agent-memory
    resource: ../adr/fusion-agent-memory.md
    title: Fusion Agent Memory 原生虚文件记忆引擎
  - id: proposal-group-sandbox
    resource: group-owned-sandbox.md
    title: Group Sandbox 管理与个人项目记忆
  - id: contract-group-report
    resource: ../im-group-work-report-delivery-contracts.md
    title: IM 群调研任务与报告交付设计合同
  - id: standard-runtime-tools
    resource: ../standards/runtime-tools.md
    title: 内置 RuntimeTool 与 MCP 工具装配规范
  - id: groupchat-schema
    resource: ../../../components/control-plane/internal/channel/groupchat/schema.go
    title: GroupChat 物理群跨渠道身份与事件表结构
  - id: groupmaterials-service
    resource: ../../../components/control-plane/internal/channel/groupmaterials/service.go
    title: 群消息附件原安装拉取与结构化解析服务
  - id: autopilotim-bridge
    resource: ../../../components/control-plane/internal/channel/autopilotim/bridge.go
    title: Managed Agent 企业 IM 渠道桥接实现
  - id: mcp-gateway-lease
    resource: ../../../components/mcp-gateway/internal/gateway/lease.go
    title: MCP Gateway Bearer v4 租约与 ManagedToolScope 裁剪
  - id: memory-resolver
    resource: ../../../components/control-plane/internal/memory/engine/resolver.go
    title: 原生记忆引擎 ReadChain 与隐私防火墙裁剪
---

# 基于 GroupChat 共享总线的多 Managed Agent 驻群协作与群定时任务技术方案

> [!IMPORTANT]
> **生命周期状态**：`draft`（架构与产品决策已定稿确认，**尚未编码实施与部署验收**；当前运行行为仍以源码现状为准）  
> **适用范围**：Control Plane（`groupchat`、`groupmaterials`、`autopilot`、`autopilotim`、`groupschedule`、`memory/engine`、`platformcli`、`sandbox/group`）、独立组件 `components/mcp-gateway`、IM 插件层 `libraries/im/plugins/lark`、OpenAPI 契约与 Console Web  
> **高危变更门禁**：本方案涉及认证/授权、记忆隐私防火墙、DB 迁移、共享契约与无人值守定时执行，实施须按 [AGENTS.md](../../../AGENTS.md) 走分支/PR 并通过 `make verify-heavy` 与 `runtime_tool_assembly_matrix_test.go`（`-race`）。

## 0. 与既有 Concept 的生命周期对账

本提案在既有群聊、托管 Agent 与原生记忆架构之上做增量演进，与现行有效文档的边界关系如下：

- **[IM 默认执行按用户与群划分 Sandbox](/technical/adr/im-user-group-sandbox-execution.md)**：保留其「群资源与持久卷归 `GroupChat`、群管理员可交接、仅可信渠道确认群解散才销毁数据」的权威约束。本提案扩展以下目标演进：专业数字员工进群统一收敛为独立 `ManagedAgent` Bot（默认跑隔离 `Managed Run`，显式开启共享工作区时按需挂载 `Group Sandbox` PVC）；平台级 IM Bot 实时群执行仍归触发人身份，而**无人值守群定时任务**统一采用群归属工作区（`bound_workspace_id`）的 `CredentialModeWorkspace` 共享凭据与配额，与个人实时交互分轨。
- **[Group Sandbox 管理与个人项目记忆](/technical/proposals/group-owned-sandbox.md)**：沿用 Web 侧 `Group Sandbox` 管理页入口与只读浏览框架，在群详情增量扩展归属工作区绑定（`bound_workspace_id`）以及 `Agents / Schedules / Delegations` 治理视图。
- **[IM 群调研任务与报告交付设计合同](/technical/im-group-work-report-delivery-contracts.md)**：直接复用其 `groupchat.Collect` 全员收录与 `groupmaterials` 原安装受权下载/解析底座，将其扩展为同群多 Managed Agent 跨 Bot 共享群附件的统一中转层；同时为无人值守群定时与异步委派增加 Bot 应用/Workspace 凭证创建本群可读云文档能力，解除对个人 `LARK_USER_ACCESS_TOKEN` 的强依赖。
- **[Fusion Agent Memory 原生虚文件记忆引擎](/technical/adr/fusion-agent-memory.md)** 与 **[提案](/technical/proposals/fusion-agent-memory.md)**：沿用 `ResolveReadChain` 架构，修复 `managed_e2b.go` 沙箱磁盘快照导出与 `platformcli` 的 `Personal Base` 旁路缺口，并将全量 IM 场景细化为四域记忆隔离模型。

---

## 1. 背景、现状盘点与设计目标

### 1.1 当前架构的割裂点与跨场景隐患（代码现状实证）

核对仓库现有实现，在「平台级 IM Bot / Managed Agent Bot」×「单聊 / 群聊」全景下存在以下 4 类结构性问题：

1. **Employee 独立进群的唯一路径是 Managed Agent**：旧版 RoleBot 直连 IM 已退役（[work_report_tools.go](../../../components/control-plane/internal/bootstrap/application/work_report_tools.go#L219-L221)、[groupchat_invocations.go](../../../components/control-plane/internal/bootstrap/application/groupchat_invocations.go#L36) 均拒绝 `RoleBotID != ""`）。目前 Employee 要作为独立 Bot 出现在 IM，只能经 [employee_import.go](../../../components/control-plane/internal/agents/autopilot/employee_import.go#L74-L102) 导入为 `ManagedAgent`，再通过 [im_binding.go](../../../components/control-plane/internal/agents/autopilot/im_binding.go#L29-L62) 绑定企业 IM Bot（`autopilot.IMConnection`）。
2. **多 Managed Agent 同群彼此失明且缺失生命周期与引用回复支持**：[bridge.go](../../../components/control-plane/internal/channel/autopilotim/bridge.go#L99-L157) 未接入 `groupchat`，还会把消息中 `@队友/@同事` 的提及全部抹成空格（[bridge.go](../../../components/control-plane/internal/channel/autopilotim/bridge.go#L432-L440)）；[supervisor.go](../../../components/control-plane/internal/channel/autopilotim/supervisor.go#L295-L304) 未挂载 `GroupLifecycle`；飞书普通群聊「引用回复」因 [sdk.go](../../../libraries/im/plugins/lark/sdk.go#L280-L291) 仅识别 `ThreadId`（`omt_xxx`）而无法续接 `IMRoute`；且飞书适配器未订阅 `im.message.recalled_v1` 消息撤回事件。
3. **已有定时与群沙箱机制未打通群协作**：
   - `SkybotSchedule`（[schedule_policy.go](../../../components/control-plane/internal/bot/chat/schedule_policy.go#L36)）硬性绑定个人云端沙箱（`ErrScheduleCloudSandboxOnly`）；
   - `Group Sandbox`（[domain.go](../../../components/control-plane/internal/sandbox/group/domain.go#L1-L52)）闲置 30 分钟自动休眠，内部不可跑定时时钟；
   - `Flow` 的 `platformDirect` 投递仅限私聊（[outcome.go](../../../contracts/automation/v1/outcome.go#L18-L31)）。
4. **「信息 · 资料 · 记忆」跨场景兼容与隐私隐患**：
   - **记忆隐私旁路**：[managed_e2b.go](../../../components/control-plane/internal/bootstrap/application/managed_e2b.go#L203-L225) 的 `attachMemorySnapshotsToSpec` 与 [memory.go](../../../components/control-plane/internal/platformcli/memory.go#L14-L29) 的 `memoryReadChainForClaims` 对 `DomainSession` 默认开启 `IncludePersonalBase: true` 且未传外部/多人会话标志，绕过了 `autopilot.ResolveMemoryChain` 防火墙；同时 [resolver.go](../../../components/control-plane/internal/memory/engine/resolver.go#L61-L78) 将 `shared/workspace` 绑在当前发言人 `Owner` 下造成记忆孤岛；
   - **资料收发断路与跨 App 403**：Managed Agent 在单聊/群聊均丢弃图片与文件（[sdk.go](../../../libraries/im/plugins/lark/sdk.go#L249-L253)、[bridge.go](../../../components/control-plane/internal/channel/autopilotim/bridge.go#L107-L117)），跨 Bot 直接按飞书 `file_key` 下载非 `@自己` 的群文件会触发飞书 `403`（[resource_download.go](../../../libraries/im/plugins/lark/resource_download.go#L24-L37)），且群云文档工具强依赖个人 `LARK_USER_ACCESS_TOKEN`（[work_report_tools.go](../../../components/control-plane/internal/bootstrap/application/work_report_tools.go#L24)）。

### 1.2 可直接复用的现有底座

- **物理群跨 Bot 唯一归并表与全员幂等采集**：[schema.go](../../../components/control-plane/internal/channel/groupchat/schema.go#L25-L34) 的 `fusion_group_channel_identities`、[verified_channel.go](../../../components/control-plane/internal/channel/groupchat/verified_channel.go#L31-L34) 与 [collection.go](../../../components/control-plane/internal/channel/groupchat/collection.go#L29-L100) 的 `groupchat.Service.Collect`。
- **群资料统一中转与解析服务（`groupmaterials`）**：[service.go](../../../components/control-plane/internal/channel/groupmaterials/service.go#L29-L111) 已实现按原采集安装核验消息未撤回、下载并解析 PDF/Excel/Office/图片至对象存储 `org/group-materials/...`。
- **独立 `components/mcp-gateway` 与内置可信回源通道**：[lease.go](../../../components/mcp-gateway/internal/gateway/lease.go#L24-L109) 与 [lark_enterprise.go](../../../components/mcp-gateway/internal/gateway/lark_enterprise.go#L70-L95) 已提供 `Bearer v4.` 无状态 HMAC 租约、`ManagedToolScope` 裁剪及 `cfg.BuiltinURL` 生产内网可信回源。
- **群记忆溯源与群解散写屏障**：[memory.go](../../../components/control-plane/internal/channel/groupchat/memory.go#L56-L123)、[group_sandbox_authorization.go](../../../components/control-plane/internal/bootstrap/application/group_sandbox_authorization.go#L115-L152) 与 [purge.go](../../../components/control-plane/internal/channel/groupchat/purge.go#L16-L90)。

---

## 2. 已确认产品与架构决策（ADR 基线）

| 编号 | 决策主题 | 已锁定方案 |
| --- | --- | --- |
| **ADR-1** | **IM Bot 通道形态** | **双层协同**：专业 Employee 进群各自绑定**独立 Managed Agent Bot**（`autopilot.IMConnection`）；**平台级 IM Bot 完整支持私聊与群聊**——私聊承担个人平台总入口，进群后自动成为内置通用管家（`agent_kind='platform_bot'`，`agent_id='builtin-platform-assistant'`）与默认 `Primary Collector`，通过 `GroupAgentRuntimeAdapter` 统一支持实时协作、群管理指令与群定时任务。 |
| **ADR-2** | **配置权限、群工作区与凭据** | `GroupChat` 显式维护归属 `bound_workspace_id`；仅**群管理员或该工作区管理员**可配置/启停群定时任务；无人值守执行强制使用 **Workspace 共享凭据（`CredentialModeWorkspace`）** 并禁用交互式 `ask` 审批挂起（降级为 `deny` Fail-Closed）；全链路纳入群解散写屏障。 |
| **ADR-3** | **多 Agent 群上下文与记忆** | 同物理群统一归并到唯一 **`GroupChat`**：由**单一 `Primary Collector`** 通过 `groupchat.Collect` 收录全员发言与撤回状态；所有驻群 Agent 回复自动回写群时间线，按入驻水位 `history_from` 共享 `group:<groupChatId>` 群记忆并在多轮续聊时增量刷新。 |
| **ADR-4** | **运行时与文件工作区** | 默认跑各 Agent 隔离的 **`Managed Run`**；仅对显式开启共享工作区的群按需挂载 **`Group Sandbox` PVC**。 |
| **ADR-5** | **配置与交互入口** | **Console + IM 群内提案双入口**：Console 提供完整管理视图；群管理员亦可在群内 `@对应 Agent` 自然语言起草定时任务，经数据库持久化的飞书确认卡（校验点击者本人 `union_id`）二次确认生效。 |
| **ADR-6** | **触发会话与普通群引用续答** | 支持任务级选择 **`fresh`（默认）** 或 **`thread`**：补齐飞书普通群引用回复 `RootMessageID / ParentMessageID` 路由回退匹配；`thread` 模式遇实时追问忙时在 `grace_seconds` 内退避重试。 |
| **ADR-7** | **一期 IM 范围与生命周期闭环** | **一期先打通飞书 / Lark**（同租户 `chat_id` 自动归并，补齐 `autopilotim` `GroupLifecycle` 退群/解散回调、飞书消息撤回回调 `P2MessageRecalledV1`、外部联营群访客触发围栏与永久发群错误自动熔断）；预留显式关联位供二期扩展 Slack / 企微 / 钉钉。 |
| **ADR-8** | **定时任务群记忆写入** | 默认**只读群记忆 + 输出回写群时间线**；任务级提供「允许沉淀群记忆」开关，开启后以该次发群消息作为 `MemorySource` 两阶段原子溯源提交。 |
| **ADR-9** | **Agent 感知与受控委派** | 驻群 Agent 注入同群花名册（Roster）并保留入站消息中其余 `@队友/@同事` 的真实名称；支持异步受控任务委派（防环、深度/扇出上限、子委派独立池配额、零凭据透传，`internal_subtask \| group_visible`）。 |
| **ADR-10** | **工具协议解耦（方案 A）** | Control Plane **不承载 MCP 协议服务**，仅在内部可信路由暴露 `/internal/v1/group-runtime/*`；由独立 **`components/mcp-gateway`** 经 `cfg.BuiltinURL` 投影为 `skymythos_group_*` 工具集，单群单 Agent 仅维护 1 条静态连接，单次 Run 上下文随无状态 `Bearer v4.` `ManagedToolScope` 透传。 |
| **ADR-11** | **全场景信息·资料·记忆统一规范** | 严格实施**四域记忆隔离**（封堵沙箱磁盘物化与 `platformcli` 的 `Personal Base` 旁路，隔离单聊默契域与公开群记忆）；打通 Managed Agent 单聊/群聊入站附件与出站 `outbox` 文件回传；群附件统一经 `Primary Collector` 写入 `groupmaterials` 跨 Bot 共享；无人值守云文档改用应用/Workspace 凭证授权本群可读。 |

---

## 3. 总体架构与全场景矩阵

### 3.1 跨组件架构拓扑

遵循 [Control Plane 边界](../../../components/control-plane/AGENTS.md) 与 [工具装配规范](/technical/standards/runtime-tools.md)：
1. 新建独立子域包 `internal/groupschedule/`，不在 `internal/bootstrap/application/` 或 `internal/bot/chat/` 堆叠业务逻辑；
2. 沙箱工具访问经 `components/mcp-gateway` `BuiltinURL` 回源 `/internal/v1/group-runtime/*`，兼容 `FUSION_MCP_ALLOW_PLAINTEXT=false`，不改动 `ManagedAgentVersion.ExecutionDigest`；
3. 工具命名严格遵守 `skymythos_` 前缀门禁（`scripts/quality/check_runtime_tools.py`）。

```mermaid
flowchart TB
    subgraph IM["企业 IM 渠道 (单聊 1:1 + 多人多 Agent 群聊)"]
        Human["企业员工 / 群管理员"]
        BotA["Managed Agent A 独立 Bot"]
        BotB["Managed Agent B 独立 Bot"]
        PBot["平台级 IM Bot (私聊总入口 / 默认群主采集 & 内置管家)"]
    end

    subgraph Ingress["IM 接入、附件归一化与生命周期层"]
        Sup["autopilotim.Supervisor & Bridge\n(GroupLifecycle / 引用路由 / 撤回回调 / 提及姓名还原 / 卡片鉴权)"]
        LarkC["larkPlatformChannel\n(私聊助手 + 群主采集 + group_schedule 路由)"]
    end

    subgraph Domain["Control Plane 领域权威层"]
        GC["internal/channel/groupchat & groupmaterials\nbound_workspace_id / 全员采集 / 群资料中转解析 / 群记忆 / 解散屏障"]
        GS["internal/groupschedule (新增子域)\nGroupAgentRuntimeAdapter / 群定时Poller / 异步委派 / 提案状态机"]
        GRAPI["/internal/v1/group-runtime/*\nBuiltin 可信回源与 Run Scope 验签接口"]
        AP["internal/agents/autopilot\nManagedAgent版本 / Workspace凭据 / IMRoute / 四域记忆解析"]
    end

    subgraph ToolGW["独立工具网关组件"]
        MCPGW["components/mcp-gateway\n单群单 Agent 静态连接 + BuiltinURL 可信回源\nBearer v4. ManagedToolScope 动态白名单"]
    end

    subgraph Compute["计算与存储执行层"]
        MR["internal/execution/managed\n隔离 Managed Run (inbox/outbox 附件物化 + 隐私围栏)"]
        GSB["internal/sandbox/group\n按需可选 Group Sandbox PVC"]
        MEM["记忆与对象存储\ngroup:<id> 群记忆 / Agent 共享记忆 / groupmaterials 对象库"]
    end

    Human --> BotA
    Human --> BotB
    Human --> PBot
    BotA --> Sup
    BotB --> Sup
    PBot --> LarkC
    Sup --> GC
    LarkC --> GC
    Sup --> AP
    Sup --> GS
    LarkC --> GS
    GS --> GC
    GS --> AP
    GS --> MR
    AP --> MR
    MR -->|"Bearer v4. 租约"| MCPGW
    MCPGW -->|"BuiltinURL + Run Scope"| GRAPI
    GRAPI --> GS
    GS -.->|"按需挂载"| GSB
    GC --> MEM
    AP --> MEM
    MR --> MEM
```

---

### 3.2 IM Chat 全景设计矩阵（2 类 Bot × 单聊 / 群聊 × 信息 / 资料 / 记忆）

| 场景象限 | 信息（Messages & Context） | 资料（Files / Works / Cloud Docs） | 记忆（Memory Read / Write / Isolation） |
| --- | --- | --- | --- |
| **1. 平台级 IM Bot × 单聊（1:1）** | 个人平台总入口（自然语言 + `/assistant`、`/workspace`、`/dev-machine`、`/project`、`/task`、Flow `platformDirect` 通知与 OAuth 绑定推送）；会话严格归属本人 `Principal` | 入站图片/文件直传本人云端沙箱或关联 Task；出站支持发回文件、流式卡片及以本人身份创建云文档 | **可读可写本人 `Root Personal Base`** + 当前选定 Workspace / Project 共享记忆；单聊记忆永不自动流入任何群聊 |
| **2. 平台级 IM Bot × 群聊（多人 + 多 Agent）** | 默认 `Primary Collector` 全员采集（含未绑号同事）；内置通用管家（`builtin-platform-assistant`），支持实时 `@`、`/group-admin`、群定时任务及委派专业 Bot；**联动飞书消息撤回/修订** | 由主采集通道统一拉取群附件写入 `groupmaterials` 解析缓存；定时/委派长报告改用 **Bot 应用/Workspace 凭证** 创建本群可读云文档（免个人 OBO） | **严禁挂载任何人的 `Personal Base`**；仅读 `seq >= history_from` 的 `group:<id>` 群记忆 + `bound_workspace_id` 共享记忆；群记忆写入强制绑定源消息 `MemorySource` |
| **3. Managed Agent Bot × 单聊（1:1）** | 员工个人的「专业数字员工直聊窗口」；按 `(connection, chat, thread)` 维护多轮 Session，支持引用续聊与 `/new` 开启新话题；默认限制本企业同租户已关联员工访问 | **支持单聊发图/发文件与图文混排**（物化至沙箱只读 `/workspace/session/inbox/`）；沙箱 `/workspace/session/outbox/` 产出文件/图片经 Bot 自身凭证回传单聊 | **不挂载用户全局 `Root Personal Base`**（防越权读取用户其他私密）；开启 `KeepPerUserHistory` 时读写 **`(agentId, userId)` 单聊专属默契域**，并只读挂载跨人共享的 Agent `shared/workspace` 专业记忆 |
| **4. Managed Agent Bot × 群聊（多人 + 多 Agent）** | 团队公开专业席位；`@谁` 谁主答，其余 `@队友/@同事` 还原真实名称供委派与点名；共享群时间线与 Roster，支持异步受控委派；拦截联营群外部租户访客越权触发 | **跨 Bot 共享 `groupmaterials`** 已下载/解析的群附件（彻底规避飞书跨 App `403`）；可选挂载 `Group Sandbox` `/workspace/shared`；`outbox/` 产出回发群聊并登记至群 `Works` | **双重隐私阻断：同时剥离 `Root Personal Base` 与 `(agentId, userId)` 单聊默契域**（防把单聊私话带进公开群）；仅读 `group:<id>`（`>= history_from`，多轮增量刷新）+ Agent 跨人共享的 `shared/workspace` 专业记忆 |

---

## 4. 数据模型与 PostgreSQL Schema 设计

### 4.1 扩展现有 `groupchat` 表与 IM 事件契约

1. **正名 `RoleBotID`**：将 `imgateway.InboundEvent` 与 `groups.InvocationSource` 中被 `autopilotim` 借用的 `RoleBotID` 字段正名为 `ManagedAgentID`，清理 `work_*` 与 `groupchat_invocations.go` 中针对旧 `RoleBotID` 的历史拦截桩。
2. **扩展 `imgateway` 入站与撤回事件契约**：
   - `imgateway.InboundEvent` 新增 `RootMessageID` 与 `ParentMessageID`，在 [sdk.go](../../../libraries/im/plugins/lark/sdk.go#L280-L291) 中无论 `ThreadId` 是否为空均完整保留飞书 `root_id` 与 `parent_id`；
   - 新增 `imgateway.MessageLifecycleEvent`（`MessageRecalled` / `MessageUpdated`），在 `libraries/im/plugins/lark` 订阅飞书 `P2MessageRecalledV1`（`im.message.recalled_v1`）。
3. **扩展 `fusion_group_channels`、`fusion_group_chats` 与 `fusion_group_events`**：

```sql
-- 1. 标识群通道类型、关联连接与单一主采集标记
ALTER TABLE fusion_group_channels
  ADD COLUMN IF NOT EXISTS channel_kind text NOT NULL DEFAULT 'platform_bot', -- 'platform_bot' | 'managed_agent_bot'
  ADD COLUMN IF NOT EXISTS connection_id text NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS agent_id text NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS is_primary_collector boolean NOT NULL DEFAULT false,
  ADD COLUMN IF NOT EXISTS group_all_msg_verified boolean NOT NULL DEFAULT false, -- 飞书全量群消息权限核验状态
  ADD COLUMN IF NOT EXISTS explicit_link boolean NOT NULL DEFAULT false;

-- 保证每个 GroupChat 至多只有一个 Primary Collector
CREATE UNIQUE INDEX IF NOT EXISTS fusion_group_channels_primary_collector_uniq
  ON fusion_group_channels(group_id) WHERE is_primary_collector = true;

-- 2. 群级绑定工作区（支撑纯平台 Bot 群的凭据/配额/RBAC）与可选共享沙箱开关
ALTER TABLE fusion_group_chats
  ADD COLUMN IF NOT EXISTS bound_workspace_id text NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS shared_sandbox_enabled boolean NOT NULL DEFAULT false;

-- 3. 扩展群时间线作者标识，记录驻群 Managed Agent 与平台 Bot 输出
ALTER TABLE fusion_group_events
  ADD COLUMN IF NOT EXISTS author_kind text NOT NULL DEFAULT 'user', -- 'user' | 'employee' | 'managed_agent' | 'platform_bot' | 'system'
  ADD COLUMN IF NOT EXISTS author_agent_id text NOT NULL DEFAULT '';
```

> **`bound_workspace_id` 绑定规则**：
> - 首个 `ManagedAgent` 入驻群且 `bound_workspace_id = ''` 时，自动初始化为该 `ManagedAgent.WorkspaceID`；
> - 仅拉入平台级 IM Bot 的群在启用群定时任务前，由管理员通过 Console（`PATCH /api/v1/group-chats/{groupChatId}`）或群内 `/group-admin` 显式绑定 `bound_workspace_id`。

### 4.2 新增 6 张领域与协调表

#### （1）驻群智能体绑定：`fusion_group_agents`
```sql
CREATE TABLE IF NOT EXISTS fusion_group_agents (
  group_id             text NOT NULL REFERENCES fusion_group_chats(id),
  workspace_id         text NOT NULL,
  agent_kind           text NOT NULL DEFAULT 'managed_agent', -- 'managed_agent' | 'platform_bot'
  agent_id             text NOT NULL,                         -- ManagedAgent.ID 或 'builtin-platform-assistant'
  connection_id        text NOT NULL,                         -- autopilot_im_connections.id 或 platform-bot-<hash>
  provider             text NOT NULL,
  external_chat_id     text NOT NULL,
  status               text NOT NULL DEFAULT 'active', -- 'active' | 'paused' | 'revoked'
  history_from         bigint NOT NULL DEFAULT 1,      -- 该 Agent 可见群消息、群资料与群记忆起始 seq 水位
  share_group_context  boolean NOT NULL DEFAULT true,
  allow_delegation_in  boolean NOT NULL DEFAULT true,
  allow_delegation_out boolean NOT NULL DEFAULT true,
  revision             bigint NOT NULL DEFAULT 1,
  bound_by             text NOT NULL,
  created_at           timestamptz NOT NULL DEFAULT now(),
  updated_at           timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (group_id, workspace_id, agent_id)
);

-- 仅对未解绑记录施加唯一约束，支持软解绑 (status = 'revoked') 后保留历史外键并随时重绑
CREATE UNIQUE INDEX IF NOT EXISTS fusion_group_agents_active_conn_chat_uniq
  ON fusion_group_agents(connection_id, external_chat_id)
  WHERE status <> 'revoked';

CREATE INDEX IF NOT EXISTS fusion_group_agents_agent_idx
  ON fusion_group_agents(workspace_id, agent_id)
  WHERE status = 'active';
```

#### （2）群定时任务权威配置：`fusion_group_schedules`
```sql
CREATE TABLE IF NOT EXISTS fusion_group_schedules (
  id                     text PRIMARY KEY,
  group_id               text NOT NULL REFERENCES fusion_group_chats(id),
  workspace_id           text NOT NULL,
  agent_id               text NOT NULL,
  connection_id          text NOT NULL,
  name                   text NOT NULL,
  schedule_kind          text NOT NULL,             -- 'once' | 'recurring'
  status                 text NOT NULL,             -- 'active' | 'paused' | 'completed' | 'deleted'
  cron_expr              text NOT NULL DEFAULT '',
  run_at                 timestamptz,
  until_at               timestamptz,
  timezone               text NOT NULL DEFAULT 'Asia/Shanghai',
  prompt                 text NOT NULL,
  session_mode           text NOT NULL DEFAULT 'fresh', -- 'fresh' | 'thread'
  thread_session_id      text NOT NULL DEFAULT '',
  thread_root_message_id text NOT NULL DEFAULT '',
  allow_memory_write     boolean NOT NULL DEFAULT false,
  use_group_sandbox      boolean NOT NULL DEFAULT false,
  max_duration_seconds   integer,
  grace_seconds          integer NOT NULL DEFAULT 300,
  enabled                boolean NOT NULL DEFAULT true,
  generation             bigint NOT NULL DEFAULT 1,
  next_run_at            timestamptz,
  last_run_at            timestamptz,
  last_status            text NOT NULL DEFAULT '',
  last_error             text NOT NULL DEFAULT '',
  created_by             text NOT NULL,
  updated_by             text NOT NULL,
  created_at             timestamptz NOT NULL DEFAULT now(),
  updated_at             timestamptz NOT NULL DEFAULT now(),
  FOREIGN KEY (group_id, workspace_id, agent_id)
    REFERENCES fusion_group_agents(group_id, workspace_id, agent_id)
);
CREATE INDEX IF NOT EXISTS fusion_group_schedules_due_idx
  ON fusion_group_schedules(next_run_at)
  WHERE status = 'active' AND enabled = true AND next_run_at IS NOT NULL;
```

#### （3）群定时运行实例：`fusion_group_schedule_runs`
```sql
CREATE TABLE IF NOT EXISTS fusion_group_schedule_runs (
  id                   text PRIMARY KEY,
  schedule_id          text NOT NULL REFERENCES fusion_group_schedules(id),
  group_id             text NOT NULL REFERENCES fusion_group_chats(id),
  workspace_id         text NOT NULL,
  agent_id             text NOT NULL,
  connection_id        text NOT NULL DEFAULT '',
  generation           bigint NOT NULL,
  idempotency_key      text NOT NULL UNIQUE,
  scheduled_for        timestamptz NOT NULL,
  status               text NOT NULL, -- 'claimed' | 'running' | 'delivering' | 'completed' | 'failed' | 'skipped_running' | 'skipped_stale'
  session_id           text NOT NULL DEFAULT '',
  managed_run_id       text NOT NULL DEFAULT '',
  context_cutoff_seq   bigint NOT NULL DEFAULT 0,
  staged_memories      jsonb NOT NULL DEFAULT '[]'::jsonb,
  delivered_message_id text NOT NULL DEFAULT '',
  external_message_id  text NOT NULL DEFAULT '',
  memory_written_count integer NOT NULL DEFAULT 0,
  schedule_snapshot    jsonb NOT NULL,
  error_code           text NOT NULL DEFAULT '',
  error_message        text NOT NULL DEFAULT '',
  started_at           timestamptz NOT NULL DEFAULT now(),
  finished_at          timestamptz
);
CREATE INDEX IF NOT EXISTS fusion_group_schedule_runs_sched_idx
  ON fusion_group_schedule_runs(schedule_id, started_at DESC);
CREATE INDEX IF NOT EXISTS fusion_group_schedule_runs_ext_msg_idx
  ON fusion_group_schedule_runs(connection_id, external_message_id)
  WHERE external_message_id <> '';
```

#### （4）IM 群内定时任务提案（持久化卡片真源）：`fusion_group_schedule_proposals`
```sql
CREATE TABLE IF NOT EXISTS fusion_group_schedule_proposals (
  id                  text PRIMARY KEY,
  group_id            text NOT NULL REFERENCES fusion_group_chats(id),
  workspace_id        text NOT NULL,
  agent_id            text NOT NULL,
  connection_id       text NOT NULL,
  external_chat_id    text NOT NULL,
  proposer_user_id    text NOT NULL,
  action              text NOT NULL, -- 'create' | 'update' | 'pause' | 'resume' | 'delete'
  target_schedule_id  text NOT NULL DEFAULT '',
  expected_generation bigint NOT NULL DEFAULT 0,
  payload             jsonb NOT NULL,
  card_message_id     text NOT NULL DEFAULT '',
  state               text NOT NULL DEFAULT 'pending', -- 'pending' | 'confirmed' | 'rejected' | 'expired'
  confirmed_by        text NOT NULL DEFAULT '',
  expires_at          timestamptz NOT NULL,
  created_at          timestamptz NOT NULL DEFAULT now(),
  updated_at          timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS fusion_group_schedule_proposals_card_idx
  ON fusion_group_schedule_proposals(connection_id, card_message_id)
  WHERE card_message_id <> '';
```

#### （5）群 Agent 间异步受控委派表：`fusion_group_delegations`
```sql
CREATE TABLE IF NOT EXISTS fusion_group_delegations (
  id                   text PRIMARY KEY,
  trace_id             text NOT NULL,
  parent_delegation_id text NOT NULL DEFAULT '',
  group_id             text NOT NULL REFERENCES fusion_group_chats(id),
  workspace_id         text NOT NULL,
  caller_agent_id      text NOT NULL,
  caller_run_id        text NOT NULL,
  target_agent_id      text NOT NULL,
  target_session_id    text NOT NULL DEFAULT '',
  target_run_id        text NOT NULL DEFAULT '',
  depth                integer NOT NULL,
  visibility           text NOT NULL, -- 'internal_subtask' | 'group_visible'
  trigger_mode         text NOT NULL, -- 'realtime' | 'scheduled'
  task_summary         text NOT NULL,
  status               text NOT NULL, -- 'queued' | 'running' | 'completed' | 'failed' | 'canceled' | 'rejected'
  delivered_message_id text NOT NULL DEFAULT '',
  result_summary       text NOT NULL DEFAULT '',
  artifacts_json       jsonb NOT NULL DEFAULT '[]'::jsonb,
  error_code           text NOT NULL DEFAULT '',
  error_message        text NOT NULL DEFAULT '',
  created_at           timestamptz NOT NULL DEFAULT now(),
  finished_at          timestamptz
);
CREATE INDEX IF NOT EXISTS fusion_group_delegations_group_idx
  ON fusion_group_delegations(group_id, created_at DESC);
CREATE INDEX IF NOT EXISTS fusion_group_delegations_trace_idx
  ON fusion_group_delegations(trace_id, caller_run_id);
```

#### （6）跨应用多 `@` 消息认领协调表：`fusion_group_message_claims`
> 飞书机器人的 `open_id` 按 App 隔离且无跨应用 `union_id`（[im_verify.go](../../../components/control-plane/internal/agents/autopilot/im_verify.go#L46-L51)），通过 `(group_id, external_message_id)` 轻量认领记录实现同群平台 Bot 与专业 Managed Agent 的无竞态防抢答（超过 24h 的记录由定时任务自动清理）。

```sql
CREATE TABLE IF NOT EXISTS fusion_group_message_claims (
  group_id            text NOT NULL REFERENCES fusion_group_chats(id),
  external_message_id text NOT NULL,
  claimed_by_agent_id text NOT NULL,
  claimed_at          timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (group_id, external_message_id)
);
CREATE INDEX IF NOT EXISTS fusion_group_message_claims_claimed_at_idx
  ON fusion_group_message_claims(claimed_at);
```

### 4.3 群解散写屏障与级联清理联动

1. **数据库写屏障**：6 张新表全部注册 `BEFORE INSERT OR UPDATE` 触发器 `fusion_guard_group_execution_write()`（[group_sandbox_authorization.go](../../../components/control-plane/internal/bootstrap/application/group_sandbox_authorization.go#L133-L152)）。
2. **级联清理顺序**：在 [purge.go](../../../components/control-plane/internal/channel/groupchat/purge.go#L75-L90) 的 `deleteGroupRows` 中追加：`fusion_group_message_claims` → `fusion_group_delegations` → `fusion_group_schedule_proposals` → `fusion_group_schedule_runs` → `fusion_group_schedules` → `fusion_group_agents`；同步清理关联 `groupmaterials` 对象缓存、`autopilot_im_routes`、`botchannel` `group_schedule` 路由，并异步 `CancelRun` 未终态 Run。

---

## 5. 核心流程与三层数据面（信息 · 资料 · 记忆）详细设计

### 5.1 跨 Bot 物理群归并、双运行时适配器与群生命周期闭环

1. **准入权威替代 `botgovernance`**：以管理员建立的 `fusion_group_agents(status='active')` 绑定 + 组织租户一致性（`OrganizationID + Provider + ExternalTenantID`）全面替代无写接口的遗留 [allowlist.go](../../../components/control-plane/internal/bot/governance/allowlist.go#L5-L6)。
2. **同租户自动归并与 `Primary Collector` 采集**：
   - 入驻飞书 / Lark 群时按 `ChannelNamespace(provider, orgID, externalTenantID)` 查 `fusion_group_channel_identities` 归并至同一 `group_id`，记录 `history_from = committed_seq + 1`；
   - 群内存在**平台级 IM Bot** 时默认优先以其为唯一 `is_primary_collector = true`；无平台 Bot 或其退群时由已核验 `im:message.group_all_msg`（`group_all_msg_verified = true`）的 Managed Agent Bot 接任，调用 [collection.go](../../../components/control-plane/internal/channel/groupchat/collection.go#L29) 的 `groupchat.Service.Collect` 全量幂等收录。
3. **双运行时适配器（`GroupAgentRuntimeAdapter`）**：
   - **`ManagedAgentAdapter`（`agent_kind = 'managed_agent'`）**：走 `autopilot.Service` + `autopilotim` 主动发群 + `autopilot_im_routes`；
   - **`PlatformBotAdapter`（`agent_kind = 'platform_bot'`, `agent_id = 'builtin-platform-assistant'`）**：基于 `fusion_group_chats.bound_workspace_id` 默认模型与 Workspace 共享凭据构造无头 `managed.RunSpec`（挂载同套 `skymythos_group_*` 工具与群记忆），经 `larkPlatformChannel` 发群并写 `botchannel` `route.Kind = "group_schedule"`。
4. **`autopilotim.Supervisor` 群生命周期钩子（`GroupLifecycle`）**：
   - 补齐 [supervisor.go](../../../components/control-plane/internal/channel/autopilotim/supervisor.go#L295-L304) 的 `GroupLifecycle`（对齐平台 Bot [lark_managed.go](../../../components/control-plane/internal/bootstrap/application/lark_managed.go#L171)）：
     - `GroupLifecycleBotRemoved`：事务级软解绑 `fusion_group_agents(status = 'revoked')`、暂停关联定时任务、自动重选 `Primary Collector`；
     - `GroupLifecycleDisbanded`：调用 `groupchat.ConfirmChannelDissolved` 激活解散屏障与级联清理。

---

### 5.2 工具协议解耦设计（方案 A：Builtin 可信回源 + `Bearer v4.` 无状态 Scope）

1. **复用 `cfg.BuiltinURL` 可信内部回源通道**：Control Plane 暴露内部接口 `/internal/v1/group-runtime/*`；`components/mcp-gateway` 复用 [lark_enterprise.go](../../../components/mcp-gateway/internal/gateway/lark_enterprise.go#L70-L95) 同款 `cfg.BuiltinURL`（`safehttp` 内网放行 + `ManagementToken`）回源，在生产 `FUSION_MCP_ALLOW_PLAINTEXT=false`（[endpoint.go](../../../libraries/mcp/mcpendpoint/endpoint.go#L46-L108)）下原生通行。
2. **静态单连接 + `Bearer v4.` `GroupRuntimeScope`**：每个 `(workspace_id, agent_id, group_id)` 仅建 1 条静态连接；单次 Run 上下文（`GroupID`、`AgentKind`、`AgentID`、`RunID`、`TraceID`、`Depth`、`TriggerMode`、`ProposerUserID`）签入 `Bearer v4.` `ManagedToolScope`（[managed.go](../../../contracts/mcpgateway/v1/managed.go)），零 PG 行膨胀且并发 Run 完全隔离。
3. **动态工具白名单与无人值守审批降级**：按 `allow_delegation_out`、`trigger_mode`、`allow_memory_write` 动态裁剪 `skymythos_group_*` 5 个工具；`trigger_mode == 'scheduled'` 时强制将所有外部 MCP 的 `ask` 策略降级为 `deny`（Fail-Closed）。

---

### 5.3 全场景记忆架构：四域隔离、P0 隐私防火墙闭环与多轮增量刷新

```mermaid
flowchart LR
    subgraph Scopes["四层记忆作用域 (严格单向防火墙)"]
        PB["1. Root Personal Base\n个人全局私密记忆"]
        DM["2. Direct Rapport Scope\n(agentId, userId) 单聊专属默契"]
        GM["3. Group Memory\ngroup:<groupChatId> 群共享记忆\n(绑 MemorySource + history_from)"]
        WM["4. Agent Workspace Base\nshared/workspace & global 专业经验\n(Owner 归一为工作区/Agent)"]
    end

    P1["平台 Bot 单聊"] -->|"读写"| PB
    P1 -->|"只读"| WM
    M1["Managed Agent 单聊"] -.->|"阻断"| PB
    M1 -->|"KeepPerUserHistory 时读写"| DM
    M1 -->|"只读"| WM
    G1["群聊 (平台 Bot / Managed Agent / 定时)"] -.->|"硬阻断"| PB
    G1 -.->|"硬阻断"| DM
    G1 -->|"读写 (按开关与溯源)"| GM
    G1 -->|"只读"| WM
```

1. **【P0 隐私补丁】封堵沙箱磁盘物化与 `platformcli` 的 `Personal Base` 旁路穿透**：
   - 在 `managed.RunSpec` 与 `platformcli.Claims` 中新增冻结字段 `AudienceKind`（`'personal' | 'im_direct' | 'im_group'`）、`IsExternalIM` 与 `IsMultiUserSession`；
   - 改造 [managed_e2b.go](../../../components/control-plane/internal/bootstrap/application/managed_e2b.go#L203-L225) 的 `attachMemorySnapshotsToSpec` 与 [memory.go](../../../components/control-plane/internal/platformcli/memory.go#L14-L29) 的 `memoryReadChainForClaims`：凡 `AudienceKind == 'im_group'` 或非 Root 的 `im_direct`，强制置 `IncludePersonalBase = false, IsExternalIM = true, IsMultiUserSession = (AudienceKind == 'im_group')`，从磁盘导出与 CLI 查询双通道彻底阻断个人私密记忆外泄。
2. **消除 `shared/workspace` 按提问人分裂 + 修复单聊 `KeepPerUserHistory`**：
   - 改造 [resolver.go](../../../components/control-plane/internal/memory/engine/resolver.go#L61-L78) 与 [memory_scope.go](../../../components/control-plane/internal/agents/autopilot/memory_scope.go#L12-L31)：在 `autopilot` 场景下，`shared/workspace` 与 `shared/global` 挂载点的 `Owner` 统一固定为工作区/Agent 域（`Owner = ""`），不再随当前 IM 发言人 `callerUserID` 分裂，确保张三、李四与无人值守定时任务共享同一份数字员工专业知识；
   - **单聊 vs 群聊分流**：
     - **Managed Agent 单聊（1:1）**：若 `agent.Memory.KeepPerUserHistory == true` 且发言人已关联平台 `Principal`，`writable` 作用域设为 `AudienceKind = "direct_user", AudienceID = principal.SubjectID`（跨 `/new` 保留该数字员工与该员工的单聊协作习惯，但仍不读用户的全局 `Root Personal Base`）；
     - **群聊（多人 + 多 Agent）**：强制剥离 `Root Personal Base` 与 `direct_user` 单聊默契域，仅读取 `seq >= agent.history_from` 的 `group:<groupChatId>` 群记忆与 Agent `shared/workspace` 专业记忆。
3. **多轮续聊与 `thread` 定时任务增量记忆刷新**：
   - 解决 [session_launch.go](../../../components/control-plane/internal/agents/autopilot/session_launch.go#L37) 仅首轮注入记忆的问题：在群会话元数据记录 `last_injected_group_seq` 与 `last_group_memory_digest`，每次 `PostSessionEvent`（群话题多轮追问或 `session_mode = 'thread'` 定时续跑）前自动增量注入新增的群讨论与变更的群记忆（且自动剔除期间已撤回失效的记忆）。

---

### 5.4 全场景资料流转：入站附件物化、跨 Bot `groupmaterials` 中转与出站产物/云文档

1. **打通 Managed Agent 单聊与群聊入站附件（图片 / PDF / Excel / Word / 富文本）**：
   - 改造 [sdk.go](../../../libraries/im/plugins/lark/sdk.go#L249-L253) 与 [sdk.go](../../../libraries/im/plugins/lark/sdk.go#L314-L321)：当 `len(event.Attachments) > 0`（`image` / `file` 或含附件的 `post`）时不再作为 `UnsupportedContent` 返回 `ErrInvalid`；
   - 当 `Primary Collector` 采集纯图片/纯文件群消息（`Text == ""`）时，自动合成结构化附件占位描述（如 `[群附件: Q4经营分析.xlsx]`），确保 [collection.go](../../../components/control-plane/internal/channel/groupchat/collection.go#L73) 的 `groupchat.Collect` 稳定落库；
   - **单聊附件物化**：在 Managed Agent 1:1 单聊中，支持「图文混发」或「先发文件、下一条发分析指令」（同一会话暂存最近未消费附件引用），由该 Bot 自身凭证下载校验（单文件 ≤ 20MB）后物化至沙箱只读目录 `/workspace/session/inbox/<message_id>/<filename>`，并在 Turn Prompt 中附带文件路径索引。
2. **跨 Bot 群资料共享（复用 `groupmaterials.Service` 根治飞书跨 App `403`）**：
   - 针对飞书 `GetMessageResource` 按接收 App 隔离权限（未开 `group_all_msg` 的 Bot B 无法直接下载群内非 `@B` 消息的 `file_key`，见 [resource_download.go](../../../libraries/im/plugins/lark/resource_download.go#L24-L37)）：
   - 统一由**收到该群消息的 `Primary Collector` 通道 `SDKConfig`** 调用 `MessageResourceSource`（核验原群与未撤回）及 `groupmaterials.Service.Prepare`（[service.go](../../../components/control-plane/internal/channel/groupmaterials/service.go#L64-L111)），完成源文件拉取与 Office/PDF/Excel/图片结构化解析并存入受控对象库 `org/group-materials/...`；
   - 同群任何满足 `message.seq >= agent.history_from` 的驻群 Agent（或被委派的子 Agent）启动/续跑 Turn 时，直接从 `groupmaterials` 受控注入解析摘要或按需物化至 `/workspace/session/inbox/group/`，跨 Bot 零 `403` 且避免多 Bot 重复下载解析。
3. **出站资料回传（`/workspace/session/outbox/`）与免个人 OBO 云文档发布**：
   - **沙箱文件/图表回传**：约定沙箱标准导出目录 `/workspace/session/outbox/`（单轮上限 5 个文件、单文件 ≤ 20MB）；Turn 结束时由适配器扫描新增导出文件，经当前响应 Bot 自身飞书凭证上传发送图片/文件消息回单聊或群聊，并在群聊场景自动登记至群 `Works` 产物列表；
   - **云文档报告双轨凭证（解耦个人 `LARK_USER_ACCESS_TOKEN`）**：针对现有 `skymythos_work_report` 强绑个人 OBO（[work_report_tools.go](../../../components/control-plane/internal/bootstrap/application/work_report_tools.go#L24)）的问题，为无人值守 `GroupSchedule` 与异步委派增加 **Workspace / Bot 应用凭证模式（`tenant_access_token`）**——使用应用凭证创建飞书云文档后，自动调用飞书文档权限接口授予当前群 `external_chat_id` 群成员只读权限，全程不依赖任何个人的 OAuth Token。

---

### 5.5 信息层完整性：普通群引用续答、消息撤回联动、`@提及` 姓名还原与联营群访客围栏

1. **飞书普通群聊「引用回复」与顶层独立话题隔离**：
   - 在 `autopilotim.Bridge` 与 `larkPlatformChannel` 中按 `ExternalThreadID (当 ReplyInThread) -> RootMessageID -> ParentMessageID` 依次回退匹配 `autopilot_im_routes` 或 `botchannel` `group_schedule` 路由，确保飞书普通群点击「回复」定时消息 100% 续接原 Session；
   - 群内无引用/无话题的全新顶层 `@Bot` 提问不再混用空字符串 `threadKey = ""` 全群单会话，改以 `ev.ExternalMessageID` 建立独立会话路由，杜绝群内不同同事的独立提问互相串台。
2. **飞书消息撤回（`P2MessageRecalledV1`）与记忆/资料即时失效闭环**：
   - 在 `libraries/im/plugins/lark` 注册飞书 `im.message.recalled_v1` 处理器：收到撤回事件后，更新 `fusion_group_events` 对应 `(group_id, external_message_id)` 为 `deleted = true`，同步标记并清理 `groupmaterials` 中关联的附件对象；
   - 由此自动激活 [memory.go](../../../components/control-plane/internal/channel/groupchat/memory.go#L105-L120) 已有的 `MemorySource` 校验机制——任何基于已撤回消息沉淀的群记忆立即停止对外可见与注入。
3. **`@提及` 真实姓名与队友 Agent 语义还原（禁止一刀切抹空）**：
   - 修复 [bridge.go](../../../components/control-plane/internal/channel/autopilotim/bridge.go#L432-L440) 的 `cleanInboundText`：**仅剥离当前接收 Bot 自身**的 `@_user_k` 占位符；对其余所有 `ev.Mentions` 中的 `@_user_m`，原地替换为可读的 `@<m.Name>`（若 `m.Name` 唯一匹配同群 `active` Roster 中的队友 `botName`，附注 `@<m.Name>[agentId:<id>]`），完整保留用户「算完后交给 `@财务助手` 并提醒 `@李四`」的委派与点名语义；
   - 多 `@` 防抢答继续由 `fusion_group_message_claims(group_id, external_message_id)` 协调（专业 Managed Agent 优先认领，平台 Bot 在多 Bot 提及时延迟 `150ms` 避让）。
4. **跨企业联营群（外部租户访客）触发围栏**：
   - 针对飞书跨企业外部群（联营群）中 `ev.SenderTenantKey != conn.ExternalScope` 的外部访客：默认拒绝外部租户访客触发内部 Managed Agent 会话、群定时提案或委派（仅在本组织 IAM 中已显式关联为活跃成员的 `Principal` 可触发执行），防止外部访客套取企业内部工作区记忆与工具数据。

---

### 5.6 群 Agent 彼此感知与异步防死锁任务委派

1. **Roster 感知**：每次驻群 Run 启动时注入同群 `status='active'` 的队友名录（含专业 Managed Agent 与内置 `builtin-platform-assistant`），支持 `skymythos_group_roster_list` 实时查询。
2. **异步受控委派与防沙箱池饥饿死锁**：
   - `POST /internal/v1/group-runtime/delegations` 强制校验：同群 `active`、`allow_delegation`、禁环（`targetAgentId` 不在 `trace_id` 祖先链）、`depth <= 2`、单根总委派 `<= 5`、目标 Agent `CredentialModeWorkspace` 就绪；
   - 在 `managed` 并发调度层为 `depth > 0` 的子委派预留独立并发槽位（或限制 `depth = 0` 最多占用工作区总槽位的 70%），根除父任务占满沙箱等待子任务分配的饥饿死锁；
   - 支持 `internal_subtask`（仅后台返回结构化结果与产物引用）与 `group_visible`（目标 Agent 经自身 Bot 发群并回写 `fusion_group_events`），全程零凭据透传。

```mermaid
sequenceDiagram
    participant A as "Agent A (Managed Run)"
    participant GW as "components/mcp-gateway"
    participant API as "/internal/v1/group-runtime/*"
    participant B as "Agent B (子委派配额池 Run)"
    participant GC as "GroupChat & groupmaterials"
    participant IM as "Agent B 对应 Bot"

    A->>GW: tools/call skymythos_group_delegate_task (Bearer v4.)
    GW->>API: POST /internal/v1/group-runtime/delegations (BuiltinURL + GroupRuntimeScope)
    API->>API: 校验同群active / 禁环 / depth<=2 / 扇出<=5 / B的Workspace凭据
    API->>B: 经 GroupAgentRuntimeAdapter 提交子 Run (共享群时间线与 groupmaterials)
    API-->>GW: 返回 delegationId (短等完成或 running 句柄)
    GW-->>A: MCP 工具返回
    B-->>API: 子 Run 完成产出结论及可选 outbox 产物
    opt visibility == "group_visible"
        API->>IM: 经 Agent B 自身 Bot 发群汇报/上传产物
        API->>GC: 写入 fusion_group_events(author_agent_id=B)
    end
    A->>GW: tools/call skymythos_group_delegation_status(delegationId)
    GW->>API: GET /internal/v1/group-runtime/delegations/{id}
    API-->>A: 返回结构化结果与产物引用
```

---

### 5.7 群定时任务调度器（`GroupSchedulePoller`）、忙时退避与投递熔断

```mermaid
sequenceDiagram
    participant Poller as "GroupSchedulePoller"
    participant PG as "PostgreSQL (SKIP LOCKED)"
    participant GC as "GroupChat & groupmaterials"
    participant Adapter as "GroupAgentRuntimeAdapter"
    participant GW as "components/mcp-gateway"
    participant IM as "IM Proactive Sender"

    Poller->>PG: ClaimDue(now) 抢占到期任务并写 run(claimed) + 快照
    Poller->>GC: 1. 复核群未解散 + 绑定active + 按 agent.history_from 读时间线/未撤回群记忆/群资料
    Poller->>Adapter: 2. 复核目标 Agent / bound_workspace_id 就绪 + 全 Workspace 凭据 (禁 OBO 与 ask)
    Poller->>Adapter: 3. 启动 fresh 或增量刷新续跑 thread Session (遇忙在 grace_seconds 内退避)
    opt allow_memory_write == true
        Adapter->>GW: Agent 调用 skymythos_group_schedule_stage_memory
        GW->>PG: POST /internal/v1/group-runtime/staged-memories 暂存至 run.staged_memories
    end
    Adapter-->>Poller: 本轮结束 (含文本结论与可选 outbox 产物/应用凭证云文档)
    Poller->>IM: 4. 主动发群拿到 external_message_id (遇 230002 等永久群错误自动暂停熔断)
    Poller->>GC: 5. 写入 fusion_group_events 并归档群 Works
    opt allow_memory_write == true 且 staged_memories 非空
        Poller->>GC: 6. 以该 delivered_message_id 为 MemorySource 原子提交群记忆
    end
    Poller->>Adapter: 7. 登记续答路由 (autopilot_im_routes 或 botchannel group_schedule)
```

- **两阶段群记忆提交**：运行期仅暂存至 `fusion_group_schedule_runs.staged_memories`（单次 ≤ 3 条、单条 ≤ 32KB）；仅在结果消息成功发群并落库 `fusion_group_events` 后，才以该消息作为 `MemorySource` 原子提交群记忆。
- **`thread` 模式忙时宽限退避**：遇群成员正在同一 `thread_session_id` 上实时追问（`autopilot.ErrConflict`）时，在 `grace_seconds` 内按 `15s -> 30s -> 60s` 退避重试；超时仍忙则记 `skipped_running`（`error_code = 'thread_session_busy'`），不覆盖原 `thread_session_id`。
- **永久性群投递错误自动熔断**：发群遇飞书 `230002`（Bot 不在群内 / 群已解散）等永久性错误时自动将任务置为 `paused` 并记录 `last_error`。

---

### 5.8 IM 群内提案卡片与持久化点击者独立鉴权

1. **卡片回调协议补齐点击者真实身份**：从飞书 `card.action.trigger` 的 `operator` 提取点击者本人的 `OperatorOpenID`、`OperatorUnionID`、`OperatorTenantKey`，严禁回退复用原发起人的 `originUnionID`（修复 [card_actions.go](../../../components/control-plane/internal/channel/autopilotim/card_actions.go#L82-L84)）。
2. **数据库持久化查卡**：按 `(connection_id, external_message_id)` 查 `fusion_group_schedule_proposals`（脱离内存 [card_state.go](../../../components/control-plane/internal/channel/autopilotim/card_state.go#L16)），实时验证点击者本人为当前群管理员或归属工作区管理员后 CAS 生效。

---

### 5.9 按需挂载 Group Sandbox PVC（Phase 3）

- 默认 `shared_sandbox_enabled = false`，跑隔离 `Managed Run`。
- 开启 `shared_sandbox_enabled = true` 且 `use_group_sandbox = true` 时，通过 `group.Service.AcquireForSchedule(ctx, groupID, scheduleID)` 持租约唤醒群 PVC，工作目录隔离在 `/workspace/runs/<agent_id>/<run_id>`，共享文档区为 `/workspace/shared`，全程零凭据落盘。

---

## 6. 安全、权限与合规门禁

| 风险域 | 强制门禁设计 |
| --- | --- |
| **四域记忆隐私防火墙（磁盘 + CLI + Prompt）** | `managed.RunSpec` 与 `platformcli.Claims` 冻结 `AudienceKind`：群聊同时阻断 `Root Personal Base` 与 `(agentId, userId)` 单聊默契域；Managed Agent 单聊阻断 `Root Personal Base`；Agent `shared/workspace` 记忆 `Owner` 归一为工作区域。 |
| **物理群合群、工作区归属与联营群围栏** | 仅同 `OrganizationID + Provider + ExternalTenantID` 且管理员显式绑定的群可合群；纯平台 Bot 群须绑 `bound_workspace_id`；默认拦截 `SenderTenantKey != conn.ExternalScope` 的外部联营群访客触发执行。 |
| **消息撤回与入驻水位隔离** | 驻群 Agent 仅可读 `seq >= history_from` 的消息、资料与记忆；飞书 `P2MessageRecalledV1` 撤回事件实时置 `deleted = true`、清理 `groupmaterials` 对象并令关联群记忆即时失效。 |
| **跨 Bot 资料安全中转与免 OBO 云文档** | 群附件统一由 `Primary Collector` 核验原群未撤回后经 `groupmaterials` 受控共享；无人值守定时与委派禁止个人 OBO，云文档采用应用/Workspace 凭证创建并按 `external_chat_id` 授本群只读。 |
| **管理与卡片点击越权** | 管理 API、提案起草及飞书确认卡点击均基于点击者本人真实 `union_id` 实时复核群管理员或归属 Workspace 管理员权限。 |
| **无人值守审批降级与 `mcp-gateway` 可信回源** | 定时 Run 强制将外部 MCP `ask` 策略降级为 `deny`；`mcp-gateway` 经 `cfg.BuiltinURL`（兼容 `FUSION_MCP_ALLOW_PLAINTEXT=false`）+ `Bearer v4.` 无状态 `GroupRuntimeScope` 回源，零 PG 连接行膨胀。 |
| **群解散、被踢退群与投递熔断** | 6 张新表全绑 `fusion_guard_group_execution_write()` 与 `DeleteGroupData`；`autopilotim` 挂载 `GroupLifecycle` 软解绑（`status <> 'revoked'` 部分唯一索引）与主采集切换；永久发群错误自动暂停熔断。 |

---

## 7. HTTP / OpenAPI 契约与 Console UI 设计

### 7.1 新增 API 接口清单
管理端公开接口先修改 `api/openapi/{paths,schemas}/*.yaml`，再运行 `make openapi-generate` 与 `pnpm run api:generate:web`；内部运行时接口供 `mcp-gateway` 通过 `BuiltinURL` 调用：

| 分类 | Method & Path | 鉴权 | 说明 |
| --- | --- | --- | --- |
| **管理端 API** | `PATCH /api/v1/group-chats/{groupChatId}` | 群管理员 / WS 管理员 | 绑定或更新群归属 `bound_workspace_id` 与 `shared_sandbox_enabled` |
| **管理端 API** | `GET /api/v1/group-chats/{groupChatId}/agents` | 群读成员 | 列出驻群 Agent（含 `builtin-platform-assistant`）、入驻水位、委派开关与主采集状态（含 `group_all_msg_verified`） |
| **管理端 API** | `POST /api/v1/group-chats/{groupChatId}/agents` | 群管理员 / WS 管理员 | 绑定 Managed Agent 入驻群（或激活/重绑曾软解绑的 Agent） |
| **管理端 API** | `PATCH /api/v1/group-chats/{groupChatId}/agents/{agentId}` | 群管理员 / WS 管理员 | 启停驻群 Agent、切换 Primary Collector、修改上下文/委派策略 |
| **管理端 API** | `DELETE /api/v1/group-chats/{groupChatId}/agents/{agentId}` | 群管理员 / WS 管理员 | 事务级软解绑（`status = 'revoked'`），自动暂停其群定时任务并按需切换主采集 |
| **管理端 API** | `GET\|POST /api/v1/group-chats/{groupChatId}/schedules` | 读成员 / 管理员 | 列表查询与创建群定时任务（含 Cron 校验、`bound_workspace_id` 与 OBO 凭据预检） |
| **管理端 API** | `PATCH\|DELETE /api/v1/group-chats/{groupChatId}/schedules/{scheduleId}` | 群管理员 / WS 管理员 | 更新、暂停、恢复或删除群定时任务 |
| **管理端 API** | `POST /api/v1/group-chats/{groupChatId}/schedules/{scheduleId}/run-now` | 群管理员 / WS 管理员 | 立即触发一次运行 |
| **管理端 API** | `GET /api/v1/group-chats/{groupChatId}/schedules/{scheduleId}/runs` | 群读成员 | 查看定时运行记录、关联 Session、产出产物、跳过/熔断原因与沉淀记忆数 |
| **管理端 API** | `GET /api/v1/group-chats/{groupChatId}/delegations` | 群读成员 | 查看群内多 Agent 委派树与耗时/状态 |
| **管理端 API** | `GET /api/v1/autopilot/agents/{agentId}/group-bindings` | WS 写成员 | Managed Agent 详情页反查已入驻群与定时任务 |
| **内部运行时 API（`mcp-gateway` `BuiltinURL`）** | `GET /internal/v1/group-runtime/roster` | `ManagementToken` + `GroupRuntimeScope` | 对应 `skymythos_group_roster_list` |
| **内部运行时 API（`mcp-gateway` `BuiltinURL`）** | `POST /internal/v1/group-runtime/delegations` | `ManagementToken` + `GroupRuntimeScope` | 对应 `skymythos_group_delegate_task` |
| **内部运行时 API（`mcp-gateway` `BuiltinURL`）** | `GET /internal/v1/group-runtime/delegations/{delegationId}` | `ManagementToken` + `GroupRuntimeScope` | 对应 `skymythos_group_delegation_status` |
| **内部运行时 API（`mcp-gateway` `BuiltinURL`）** | `POST /internal/v1/group-runtime/schedule-proposals` | `ManagementToken` + `GroupRuntimeScope` | 对应 `skymythos_group_schedule_propose` |
| **内部运行时 API（`mcp-gateway` `BuiltinURL`）** | `POST /internal/v1/group-runtime/staged-memories` | `ManagementToken` + `GroupRuntimeScope` | 对应 `skymythos_group_schedule_stage_memory` |

### 7.2 Console Web 改造点
- **群工作区页**（[group-sandbox-page.tsx](../../../components/console/web/src/pages/groupchat/group-sandbox-page.tsx)）：
  - `Overview` 支持查看/绑定归属工作区 `bound_workspace_id`（针对纯平台 Bot 群给出绑定引导）；
  - `Works` 统一展示实时协作与群定时任务产出的文件/云文档报告；
  - 新增 `Agents`（含内置平台管家与专业 Managed Agent 列表、主采集切换及飞书 `im:message.group_all_msg` 权限提示）、`Schedules`、`Delegations` 三个视图。
- **Managed Agent 详情页**（[managed-agent-detail.tsx](../../../components/console/web/src/components/fusion-agents/editor/managed-agent-detail.tsx)）：增加「已入驻 IM 群与定时任务」概览卡片并支持一键跳转群配置页。

---

## 8. 存量代码清理与退役路线（Deprecation & Cleanup Plan）

### 8.1 梯队 1：当前已不可达或零调用的遗留代码（Phase 1 前置或同步删除）
1. **`internal/channel/conversation` 中不可达的旧版 Lark 直聊/群聊入站状态机**（[lark_managed.go](../../../components/control-plane/internal/bootstrap/application/lark_managed.go#L170)、[lark_platform_channel.go](../../../components/control-plane/internal/bootstrap/application/lark_platform_channel.go#L29-L115) 全路径短路 `handled = true`）：删除 `HandleInbound`、`routeDirect`、`AuthorizeActor`、`ThreadBinding`、`MessageBinding`、`EventReceipt`、`ReplyRelay`、`ProgressRelay`、`CardActions`、`larkAgentSubmitter`、`lark_chat_actions.go`、`lark_chat_projection.go` 及 `ChatBinding` 上的 `direct / AgentBotID` 逻辑（仅保留轻量 Flow `Outbox` 投递）。
2. **企业连接器中的零调用组织级角色 IM 策略（[organization_im.go](../../../components/control-plane/internal/connector/enterprise/organization_im.go#L25-L158)）**：删除代码与测试并废弃 `organization_im_policies` / `organization_im_generations` 表。
3. **`/api/v1/role-im/*` 下前端零调用的 4 组旧角色 IM 路由**（[assemble_roles.go](../../../components/control-plane/internal/bootstrap/application/assemble_roles.go#L94-L97)）：将 `identity/status` 迁入 `identity` 路由后整包删除 `internal/transport/httpapi/roleim/`。
4. **旧单渠道兼容字段与 `RoleBotID` 残余**：删除 [types.go](../../../components/control-plane/internal/agents/autopilot/types.go#L150-L152) 的 `IMEnabled / IMProvider / IMBotName` 及各处 `RoleBotID` 历史拒绝桩。

### 8.2 梯队 2：随 Phase 1 / Phase 2 落地替代并退役的模块
1. **`internal/bot/governance`（无写接口的遗留群白名单包与表）**：由 `fusion_group_agents` 显式管理员绑定全面替代。
2. **Lark `ChatBinding` 接口与表（`/api/v1/lark/chat-binding-*`）**：将 Automation Flow `ListDeliveryTargets`（[lark_delivery_targets.go](../../../components/control-plane/internal/bootstrap/application/lark_delivery_targets.go#L52)）切至已激活 `GroupChat` 后彻底退役。

### 8.3 梯队 3：职责正交、必须完整保留的模块
- **平台级 IM Bot 的私聊与群聊双场景能力**（`larkPlatformChannel`、`larkPlatformBackend`、`groupChatIM`、`AuthLinkNotifier`、`platformIMNotifications`）。
- **`SkybotSchedule`（个人云端沙箱定时任务）** 与 **Web 端 `roleAutoRuntime` 协作内核**。

---

## 9. 分阶段实施路线与验证矩阵

### 9.1 分阶段实施路线

| 阶段 | 核心交付范围 |
| --- | --- |
| **Phase 1：P0 记忆隐私闭环 + 历史死代码清理 + 飞书群归并 & 双通道群定时闭环** | **封堵 `managed_e2b.go` 与 `platformcli` 的 `Personal Base` 旁路并完成四域记忆隔离（含 `shared/workspace` `Owner` 归一与单聊 `KeepPerUserHistory` 修复）**；清理梯队 1 死代码与 `RoleBotID` 正名；扩展 `groupchat`（`bound_workspace_id`、`Collect` 主采集及纯附件占位、Agent `history_from` 系统读、多轮增量记忆刷新）；补齐飞书普通群引用回复 `RootMessageID/ParentMessageID` 路由、`P2MessageRecalledV1` 消息撤回失效联动、`@提及` 姓名还原、联营群外部访客围栏与 `autopilotim` `GroupLifecycle`；新建 `internal/groupschedule`（`ManagedAgentAdapter` + `PlatformBotAdapter`、`thread` 忙时退避、永久群错误熔断）与 `/internal/v1/group-runtime/*`；`components/mcp-gateway` `BuiltinURL` + `Bearer v4.` `GroupRuntimeScope` 暴露提案与暂存记忆工具；飞书提案卡片点击者独立 `union_id` 持久化鉴权；Console `Overview / Agents / Schedules` 视图 |
| **Phase 2：全场景附件/产物打通 + 多 Agent 实时协同与受控委派 + 梯队 2 退役** | **打通 Managed Agent 单聊/群聊入站图片与文件物化（`/workspace/session/inbox/`）、跨 Bot `groupmaterials` 群资料共享（消除跨 App `403`）、出站 `/workspace/session/outbox/` 文件回传及应用凭证免 OBO 群云文档发布**；驻群实时 `@` 注入群上下文/Roster、回复回写时间线及 `fusion_group_message_claims` 多 `@` 防抢答；`mcp-gateway` 开放 Roster 查询与异步委派工具 + 子委派独立并发池配额；Console `Delegations` 视图；退役 `botgovernance` 与 `ChatBinding`；扩展 Slack / 企微 / 钉钉显式合群 |
| **Phase 3：按需挂载 Group Sandbox PVC** | `group.Service.AcquireForSchedule`；开启 `shared_sandbox_enabled` 的群支持隔离 `/workspace/runs/<agent_id>/<run_id>` 与共享 `/workspace/shared` 挂载 |

### 9.2 验证与测试矩阵（当前状态：未验证 / 待编码实施后执行）
1. **四域记忆隔离与隐私防火墙测试**：验证群聊与 Managed Agent 单聊在沙箱磁盘快照（`attachMemorySnapshotsToSpec`）、`platformcli`（`skymythos-cli memory`）及首轮/续轮 Prompt 三处均 0 泄露 `Root Personal Base`；验证单聊 `direct_user` 默契记忆跨 `/new` 保留但绝不流入群聊；验证不同成员与定时任务共享同一份 Agent `shared/workspace` 记忆。
2. **全场景资料与撤回联动测试**：验证 Managed Agent 单聊/群聊发图与发 Excel/PDF 可正常物化至 `inbox/`；验证主采集 Bot A 收录的群附件可被未开全量权限的 Managed Agent Bot B 经 `groupmaterials` 正常读取（无飞书 `403`）；验证 `outbox/` 文件回传与免个人 OBO 云文档群只读授权；验证飞书 `P2MessageRecalledV1` 撤回后源消息、`groupmaterials` 与关联群记忆同步失效。
3. **`mcp-gateway` 生产策略与运行时契约测试**：在 `FUSION_MCP_ALLOW_PLAINTEXT=false` 下验证 `BuiltinURL` 内网回源、并发双 Run 的 `Bearer v4.` `GroupRuntimeScope` 不串 `run_id` 且无 PG 连接行增长、定时 Run 将 `ask` 降级为 `deny`，并通过 `scripts/quality/check_runtime_tools.py` 与 `runtime_tool_assembly_matrix_test.go`（`-race`）。
4. **飞书普通群引用续答、提及还原与生命周期测试**：验证普通群（`ThreadId == ""`）引用回复定时消息命中路由、顶层独立 `@Bot` 不串会话、`@队友/@同事` 姓名在 `cleanInboundText` 中保留、外部租户访客被围栏拦截、`GroupLifecycleBotRemoved / Disbanded` 与飞书 `230002` 自动熔断暂停，以及 `thread` 模式 `ErrConflict` 宽限退避。
5. **持久化卡片、数据库约束与委派防死锁测试**：验证软解绑（`status = 'revoked'`）部分唯一索引重绑、群解散写屏障拦截全部 6 张新表、多副本重启下管理员 B 点击管理员 A 提案卡生效、普通群成员点卡拒绝、委派环路/`depth > 2` 拒绝及子委派独立并发池防饥饿死锁。
6. **全量门禁**：`make openapi-generate`、`pnpm run api:generate:web`、`pnpm --dir components/console/web check`、受影响 Vitest + `build:bundle`、`make verify-heavy`。
