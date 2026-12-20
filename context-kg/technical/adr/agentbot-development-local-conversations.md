---
type: Architecture Decision
title: AgentBot 开发机会话存储与 Assistant 分责
description: 确立个人 AgentBot 的开发机本地持久化与 gRPC 执行边界，并标明新增 GroupChat 共享聊天权威的设计范围。
tags:
- architecture
- agentbot
- persistence
status: stable
links:
- workspace-agent-chat-orchestration-and-memory
- agent-hub-a2a-role-agent-collaboration
- personal-development-environment-persistence
- sandbox-direct-egress-boundary
updated: 2026-11-10
sources:
- id: personal-agent-git-credentials
  resource: /components/control-plane/internal/connector/git/agent_credentials.go
  title: 当前 User 的 HTTPS Git 凭据解析
- id: native-agent-git-runtime
  resource: /components/agent-runner/internal/agentsession/git_credentials.go
  title: 原生 Agent 的受限 Git credential helper
- id: native-agent-git-verification
  resource: /components/agent-runner/internal/agentsession/git_credentials_integration_test.go
  title: 真实 Codex shell 的凭据与提交身份验证
- id: local-conversation-store
  resource: /components/agent-runner/internal/agentconversation/store.go
  title: 开发机 SQLite 会话事务
- id: local-conversation-routing
  resource: /components/control-plane/internal/bot/chat/local_conversations.go
  title: Assistant 与 AgentBot 存储路由
- id: local-conversation-contract
  resource: /contracts/agentconversation/v1/contract.go
  title: gRPC 会话契约
---

# AgentBot 开发机会话存储与 Assistant 分责

## GroupChat 聊天共享增量（2026-10-02 设计）

私人 AgentBot 会话、原生 CLI 历史、工具中间过程和执行队列继续遵守下文 User Sandbox 本地持久化；事务权威与 SQLite 投影按[统一日志决策](agent-conversation-journal-and-projection.md)执行。多人群聊天使用独立的共享 GroupChat 消息权威，IM/Web 读取同一受权消息流；群执行进入对应 Group Sandbox，其 Runner 保存群执行记录和受权本地投影，在执行前按水位补齐。群历史读取不依赖某一个人的开发机在线，不上传或镜像全部私人历史。

共享群聊天消息和群执行位置按 [IM Sandbox 执行决策](im-user-group-sandbox-execution.md) 划分，不改变私人执行存储，也不设计跨 Sandbox 的代码/仓库/工作目录同步。正文/索引、权限、ACK、恢复及 UI 合同见 [IM Sandbox 执行决策](im-user-group-sandbox-execution.md)；下文既有测试与发布证据不能证明新群执行链已完成真实 IM、模型及集群验收。

## 数据归属

默认 IM Bot 的新私聊使用 User Sandbox 内的原生 AgentSession；已有 Assistant 的 Conversation、Message、Turn 和队列继续保存在 PostgreSQL，仅用于原回合恢复，不因新路径重放。私人 AgentBot 的会话列表、消息、Turn、事件、幂等请求、协作成员、推荐、审批记录及仓库克隆状态保存在 User Sandbox；群执行记录保存在 Group Sandbox。控制面不为新 AgentBot 会话双写 PG 聊天记录，不维护离线历史镜像。

平台身份、Workspace 权限、Agent Hub 资产与 Release、模型配置和凭据等控制数据保持原领域归属。Hub Agent 身份由平台管理，加入会话后形成的成员及执行绑定由开发机会话存储管理。原生 CLI 的内部上下文格式不作为 Console 数据接口。

## 本地持久化

开发机固定存储目录为 `/workspace/.fusion/agent-conversations/`，位于用户持久卷：

- `session.journal` 保存 Fusion 会话事务的权威事实；`conversations.sqlite` 是可按日志代次和水位重建的查询投影。编码、持久确认、迁移和恢复合同见[统一日志决策](agent-conversation-journal-and-projection.md)。
- `events.ndjson` 从已提交 SQLite 投影重建，在恢复和回合收尾时刷新。它是可重建导出，执行中可能滞后，不是第二套独立权威。
- 原生 Manager 的会话元数据和各 CLI 私有 HOME 保持原目录；接入会话日志的主会话不再重复写逐轮正文 NDJSON，独立成员与兼容路径保留原日志。主 CLI 与独立成员分别恢复自己的原生上下文。

打开存储时核对持久所有者，拒绝其他用户接管及不安全符号链接。备份应使用一致的持久卷快照，保留权威日志、SQLite 投影与原生会话目录；不能只复制活跃数据库主文件而遗漏 WAL，也不能仅备份 `events.ndjson`。升级前备份和旧版本回退限制按统一日志决策执行。

## 请求与执行

Console 保持现有 HTTP/SSE 接口。Control Plane 恢复当前 Principal 并验证权限，通过受管开发机现有端口调用 `fusion.agentconversation.v1.AgentConversations` gRPC 服务；没有新增外部数据库端口。服务校验用户及 runtime generation，所有记录按 Workspace 和会话绑定访问。

queued Turn 的事务事实持久写入统一日志并提交查询投影后确认接收，由开发机服务持有执行生命周期。浏览器请求断开不会取消已接收任务。同一 Conversation 按顺序执行；排队文本编辑、取消、清空上下文和分叉均使用本地状态。开始执行前应用排队期间收紧的审批模式。

Control Plane 在执行期间仍提供冻结模型/协议/凭据的解析与运行期注入、平台工具授权；模型请求由开发机直接访问该冻结 Gateway，不经 Control Plane 代理。上述授权和注入不构成 PG 聊天队列。权限撤销会取消执行。开发机服务重启后，将无法证明仍运行的 queued/running Turn 标记为 interrupted，不自动重放工具；后续新一轮可恢复已有原生上下文。网络边界见 [Sandbox 模型与 Git 直接出站边界](/technical/adr/sandbox-direct-egress-boundary.md)。

托管成员的执行回执由开发机本地 reconciler 回写成员结果，Hub 成员经验沿用本地 Agent Memory 命名空间。原生子 Agent 仍由父 CLI 管理；外部 A2A 调用保持既有领域接口和当前权限校验。

## 个人 HTTPS Git 凭据与提交身份

用户已确认：Agent 在个人开发机执行普通 Git HTTPS 命令时，应使用当前 User 的个人 Git Token，无需额外登录 GitHub，也不引入另一套发布 API。Control Plane 在每次新 Turn 接受或托管成员启动时，解析当前 User 已配置且启用的 Git Connector 凭据，通过内部会话合同传给开发机；不读取平台 Git Token，不从浏览器、模型输出或 Workspace 取得个人身份。

范围由 Connector 的 HTTPS BaseURL 决定：精确匹配主机、有效端口与可选路径前缀边界；Git 服务继续校验该 Token 的实际仓库权限。不能宣称主机级 Connector 另有平台维护的逐仓库授权表。原生 CLI 的 credential helper 为普通 fetch/pull/push 提供认证；错误协议、目标或歧义匹配不返回凭据。只读临时侧聊不注入 Git Token。

每次新轮次解析最新个人凭据 revision，启动或恢复时注入。集合、revision 或 secret 变化触发原生进程重启，并加载原 Native Session；凭据删除不复用旧进程环境。已接受的排队/运行 Turn 保持接受时的注入快照，不承诺即时清除所有历史子进程中的 Token；Token 的服务端撤销仍由 Git 提供方决定。同一 invocation 的 Start 网络重试维持原有幂等语义，不因刷新凭据重复执行工具。

Token 只进入运行期内部传输、内存和子进程环境；helper 文件不包含 Token，Fusion 不将它写入 Git remote、Git 配置、提示词、平台事件、SQLite 或导出 journal。原生 Agent 获得该凭据消费能力，因此不能将它描述为对 Agent 本身不可见；平台投影还对原文、URL 编码与 HTTP Basic 编码做脱敏。会话、协作成员和兼容 HTTP 传输均遵守同一边界。

Agent 普通提交及 Runner 自动 checkpoint 的默认 Author 和 Committer 统一为 `fusion-bot <no-reply@skymythos.ai>`，通过运行期 Git 作者/提交者环境覆盖继承配置。该身份是 commit 元数据；推送认证仍使用发起 User 的个人 Token。历史提交不重写，宿主机个人 Git 配置不修改。

源码依据：`connector/git/agent_credentials.go`、`conversationworkspace/agent_conversations.go`、`managed_role_execution.go`、`agentsession/git_credentials.go`、`agentconversation/server.go` 和 `workdir/git_worktree.go`。运行中的开发机需更新 Runner，控制面需部署新的凭据解析/注入实现；源码和测试通过不等于现有实例已生效。

## 离线行为

开发机离线或版本不支持时，AgentBot 会话列表与历史明确返回不可用，不显示伪造空列表，也不回退到过期 PG 镜像。Assistant 仍可通过 PG 读取和处理。Console 提示启动或恢复开发机连接后重试。

## 直接切换与数据重置

用户确认不保留旧 PostgreSQL 会话兼容逻辑。AgentBot 固定使用开发机本地存储，不提供旧 PG 会话导入、读取回退或运行开关。Assistant 保持 PG。存量开发机 SQLite 向统一日志的无损迁移遵循新的存储决策，不沿用下述历史重置操作。

本次 OrbStack 重部署只重置 Fusion 会话和开发机数据。清理前备份，精确删除会话及其从属记录、开发机目录和状态；账号、平台配置、知识库及其他项目保留。新的开发机会话从空状态开始，不将旧上下文自动重放。

## 验证与限制

已通过独立 SQLite 事务、并发、权限和重启测试、真实 gRPC 到实际 Manager 的 ACP fixture 续聊测试，以及独立 PostgreSQL 的新 AgentBot 零聊天记录写入和 Assistant 离线可用测试。Console 测试、类型检查及生产构建通过；共享不可用状态组件四档视口和键盘重试通过。

2026-09-12 已将运行源码 `23a0a9256c48a086cd95d4c58819cfc10b31a445` 合入并推送 main，完成 OrbStack 发布和经用户明确授权的数据重置。完整 make verify 返回 0，Console 为 114 文件、887 项测试。备份校验后清空 13 张会话相关表及开发机卷内数据；12 张受保护表的摘要前后一致，61 份知识库文档保留。开发机及 PVC 身份不变，受管升级至 runtime revision 61。

运行环境实际验证 Control Plane 到开发机 gRPC 空列表、异用户拒绝、SQLite 空状态、两处健康入口十次成功，以及 511 个部署静态文件逐项 SHA256 一致；Sandbox 运行、网络正反路径与原生终端 smoke 通过。使用已验证工具链层重建全部 Fusion 二进制与 Console，不代表重新验证基础工具链下载。详细镜像与验收结果见任务 Review。

尚未进行登录态真实模型业务 E2E。gRPC 当前消息上限 16 MiB，事件按游标分批读取，但完整历史尚未分块；超大历史会明确失败，需要后续分页能力，不能宣称已支持无限历史。
