---
type: Architecture Decision
title: Lark 文档同步、扫码登录与 Agent Session 通道
description: 定义 Lark 多文档根同步、扫码 LoginChallenge、长连接消息通道和 Thread 到 Agent Session 的本地权威边界。
tags:
- agent-session
- connector
- identity
- knowledge
- lark
status: stable
links:
- enterprise-identity-document-connectors
- knowledge-save-and-chat-capture
- workspace-agent-chat-orchestration-and-memory
- personal-development-environment-persistence
updated: 2026-09-12
evidence_count: 21
---

# Lark 文档同步、扫码登录与 Agent Session 通道

## 决策

Lark 是外部交互通道，不是 Fusion 的身份、会话、权限或执行状态权威。平台继续以 PostgreSQL 中的 User、Workspace Membership、Conversation、Turn 和连接器记录为权威；LightRAG 只承载 Knowledge 数据面；个人开发机与 Conversation Workspace 继续遵守每 User 唯一环境以及 `/workspace/sessions/<workspace-id>/<conversation-id>/` 路径合同。

登录 Grant、内容 Grant 与 Bot 通道凭据是三个独立安全域。扫码登录复用现有 Lark OAuth 和自动开户逻辑，但通过一次性 `LoginChallenge` 把手机授权结果安全转移到发起扫码的原浏览器：浏览器只持有随机 nonce，服务端只保存 nonce 与 OAuth state 的摘要，手机回调不签发浏览器 Cookie；原浏览器以 nonce 完成 challenge 后才获得 HttpOnly Session。Challenge 十分钟过期、只能完成一次，取消、过期、重复完成和错误 nonce 均失败关闭。

内容授权仍归当前 User，并受目标 Workspace 实时权限约束。一个 Workspace 可以配置多个 `SourceRoot`，每个 Root 明确冻结内容连接、Provider、Project、外部根和轮询周期。Scheduler 使用持久 lease 防止重入，按 Provider cursor 分页遍历子树，以外部文档稳定 ID 和 revision 幂等导入现有 Project Knowledge。重叠 Root 由归一化外部 ID 去重；文档连续两个完整扫描周期缺失后才归档，避免分页失败或临时权限错误造成误删。失权时 Root 进入可诊断失败态，不使用其他用户连接回退。

Bot 入站采用 Lark 官方 Go SDK 的长连接，不要求公网 webhook。SDK Adapter 只做事件规范化和消息发送；`larkchannel` 深模块拥有 receipt、ChatBinding、ThreadBinding、MessageBinding 与 outbox 状态机。私聊 Chat 必须先由已登录用户绑定到其 User、Workspace 与 AgentBot 标识；群聊首期失败关闭。收到私聊消息时重新解析精确的 `(organization, connection, provider, tenant, issuer, subject)` IdentityLink 并重验 Workspace 权限，不能以 chat ID、thread ID 或 open ID 直接授权。

每个 Lark thread 只映射一个不可变的 `agent_session` Conversation。首条消息通过现有 Workspace Agent `SubmitTurn` 创建 Conversation，后续消息复用同一 Conversation；同一进程内的并发首消息按 thread 串行化，消息幂等键和数据库唯一约束负责重试收敛。Agent 最终回复先进入持久 outbox，再由发送 Adapter 回复到原 chat/thread；进程重启不丢失待发消息，超过重试上限进入 dead letter。

通道选择不能直接成为 Agent 授权。ChatBinding 保存时必须经 Workspace Agent 的 `AgentSessionResolver` 校验；首期只发布平台内建 `assistant@1`。创建 Conversation 前先准备个人开发环境，再将 `AgentBotID`、AgentBot revision 与 Environment generation 作为不可变执行快照同 Conversation 原子落库；后续 Thread 消息只能复用相同 AgentBot ID。Role Agent 仍遵守平台的显式加入生命周期，Lark Chat ID 或消息正文不能隐式加入、授权或切换 Role Agent。环境 generation 变化时不得静默改写旧 Conversation 快照。

文档根与 ChatBinding 的 Console 管理协议使用 OpenAPI-first Query/Command：一个 GET list 与四个 POST command，统一成功/失败 envelope、operationId、生成的 Go/TypeScript 合同和前端 operation map；不得保留按 Workspace path parameter 手写 fetch 的第二套协议。扫码 challenge 属于 OAuth/登录传输流程，继续位于 `/auth`，不混入已认证业务 Query/Command。

企业连接配置页把第三方后台字段翻译成可执行的四步流程：创建企业自建应用、复制应用凭据、填写租户校验值与平台外部访问地址、登记自动生成的登录/内容授权回调。App ID、App Secret、Tenant Key 和外部访问地址必须有常驻短说明、键盘可达帮助和对应 Provider 官方入口；占位符不能替代字段来源说明。平台外部访问地址是扫码设备与第三方服务可访问的 Fusion 根地址，不是飞书/Lark 域名，也不包含回调路径。

Tenant Key 继续作为 OAuth 身份与消息通道的精确租户校验值，但不再由管理员手动填写。控制面用 App ID 与 App Secret 换取 `tenant_access_token` 并查询 `/open-apis/tenant/v2/tenant/query`，同时完成凭据校验与租户发现：`enterpriseConnectorVerifyCredentials` 是只读命令，只向已认证 Organization Admin 返回租户名称与 Tenant Key；`enterpriseConnectorSave` 在 App ID 变化、提供新 Secret 或尚无租户时由服务端重新发现并以 CAS 写入，客户端提交的 `externalTenantId` 对 Lark/飞书不构成权威（Slack 继续使用管理员填写的 Workspace ID）。凭据被拒绝返回 `enterprise_connector.credentials_rejected`，开放平台不可达返回 `enterprise_connector.provider_unavailable`，两者不写配置。环境变量引导同样经过发现流程：`FUSION_LARK_TENANT_ID` 可留空，填写时只用于与发现结果比对；发现失败只记录日志，不终止进程，改由 Console 配置。匿名首次登录或普通 OAuth 回调不得写入 Organization 的租户绑定，否则错误应用或攻击者可以抢占身份源。

消息长连接由已保存的 Provider 配置驱动，而不是仅由启动环境驱动。`ProviderConfig.MessageEnabled` 持久化在 PostgreSQL；控制面内的 larkchannel Controller 在启动时从数据库读取消息通道配置并启动官方 SDK Adapter、outbox 投递 Worker 与回复 Relay，配置保存后通过进程内通知重新对账：revision 变化即重启会话，关闭开关即停止会话，配置不可读时停止会话而不是沿用缓存凭据。`FUSION_LARK_LONG_CONNECTION_ENABLED` 只是为引导配置设置 `MessageEnabled=true` 的另一种方式。连接状态通过 `enterpriseConnectorMessageStatus` 查询暴露（disabled、connecting、connected、reconnecting、disconnected、connection_failed、configuration_unavailable，`lastError` 经脱敏），Console 每 5 秒轮询。当前控制器是单副本进程内对账：多副本部署需要先加主控锁，否则每个副本都会各自建立长连接。

## 状态与限制

当前切片已经实现多 Root Repository/Coordinator/Scheduler、Lark Drive/Wiki Tree Adapter、Knowledge 导入与归档、LoginChallenge、官方 SDK 长连接、收件去重、Thread/Conversation 绑定、Workspace Agent 提交、最终回复 outbox、OpenAPI-first 管理入口和 Console 管理入口。

消息通道现已从 Console 配置：企业连接页不再有 Tenant Key 输入框，管理员填写 App ID 与 App Secret 后点击“验证凭据”，页面显示识别到的租户名称与只读 Tenant Key，App ID 或 Secret 变化后必须重新验证才能保存；“消息长连接”开关随配置保存，服务端状态每 5 秒轮询。本地部署不再需要 `kubectl` 修补 `FUSION_LARK_*` Secret，这些环境变量保留为可选引导。Controller 为单副本进程内对账，状态只描述当前副本；多副本主控锁、真实飞书租户下的长连接与 Console 业务 E2E 仍需独立证据。

Conversation 已持久化受验证的内建 Assistant selection revision 与个人开发环境 generation，但当前 Worker 仍使用平台 Workspace Agent/Assistant Runtime，尚未按该快照调度任意 Agent Hub Role Agent Runtime，也尚未把 generation 校验接入每次 Worker 执行和所有 Conversation Workspace 工具。因此它不能被描述为已经完成任意 AgentBot/Role Agent 运行时切换。群聊、富文本/卡片/附件、消息编辑/撤回、人工审批卡回传和跨实例 thread 首消息的数据库级互斥不属于本切片。

新增 PostgreSQL migration 已在一次性隔离 pgvector/PostgreSQL 16 实例中与 Workspace Agent、文档同步、LoginChallenge Repository 测试共同通过；测试实例随后删除。真实 Lark 租户 OAuth、长连接、Drive/Wiki 分页、LightRAG、登录态 Console 业务 E2E、部署与故障恢复演练仍需独立证据；单元测试、race、构建和隔离数据库验证不能代替这些证据。

## 验收合同

- 同一 event/message 重试不得创建第二个 Turn，同一 thread 的并发首消息不得创建两个 Conversation。
- 群聊、未知 ChatBinding、错误 Tenant、未绑定 Subject、禁用 User 和失去 Workspace 权限必须在提交 Turn 前失败关闭。
- 手机扫码回调不得设置 Session Cookie；只有持有原浏览器 nonce 的完成请求可以签发 Cookie。
- 文档扫描中断必须保留 cursor/checkpoint；只有连续两个完整扫描均缺失的文档可以归档。
- 外部文档归档必须同步删除当前 LightRAG 文档版本；重新出现时允许创建新的后端文档并恢复 Knowledge 当前态。
- Bot 回复必须通过持久 outbox 去重、租约、退避和 dead-letter，不把 SDK 长连接当作消息状态权威。
- ChatBinding 只能保存已验证的 Agent Session selection；Conversation 一旦创建，AgentBot ID/revision 与 Environment generation 不得被外部 Thread 或后续消息改写。
- 文档根和 ChatBinding 管理调用必须存在于 OpenAPI operation map，Console 不得用手写 URL 绕开请求合同检查。
- 连接配置页必须常驻展示字段来源和官方入口；帮助图标支持键盘焦点，390px 下回调文本只能在自身布局中换行，页面不得横向溢出。

## 官方配置入口

- [Lark 开发者后台](https://open.larksuite.com/app) / [飞书开发者后台](https://open.feishu.cn/app)
- [Lark 自建应用访问凭据说明](https://open.larksuite.com/document/server-docs/authentication-management/access-token/tenant_access_token_internal) / [飞书自建应用访问凭据说明](https://open.feishu.cn/document/server-docs/authentication-management/access-token/tenant_access_token_internal)
- [Lark Web 应用登录说明](https://open.larksuite.com/document/common-capabilities/sso/web-application-sso/web-app-overview) / [飞书网页应用登录说明](https://www.feishu.cn/content/7317091221654224898)

## 相关决策

- [企业身份与文档连接器边界](enterprise-identity-document-connectors.md)
- [Knowledge 保存与 Agent Memory 边界](knowledge-save-and-chat-capture.md)
- [Workspace Agent 对话编排、Eino Runtime 与 Memory 边界](workspace-agent-chat-orchestration-and-memory.md)
- [个人开发机唯一身份、持久化工作区与空闲生命周期](personal-development-environment-persistence.md)
