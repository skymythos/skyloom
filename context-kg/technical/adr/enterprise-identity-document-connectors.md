---
type: Architecture Decision
title: 企业身份与文档连接器边界
description: 划分企业登录、内容授权、连接器同步与 Sandbox 委派凭据边界。
tags:
- architecture
- connector
- identity
- knowledge
- oauth
status: stable
links:
- architecture-overview
- console-workspace-experience
- knowledge-save-and-chat-capture
- single-organization-lightrag-runtime-and-model-operations
updated: 2026-11-14
evidence_count: 28
---

# 企业身份与文档连接器边界

## 决策

企业登录与企业内容访问是两个独立授权域。登录只解析外部身份并签发 Fusion Session；内容 Grant 由当前成员单独授权、加密保存并绑定 Workspace，不能被当作登录凭据。公共模块按调用方意图暴露 `Begin/FinishLogin`、`Begin/FinishContentGrant`、连接查询/吊销和 `SyncURL`，OAuth 状态机、Token、Provider URL、CAS Revision 与外部 API 细节留在模块内部。

Organization 是连接器与身份绑定的唯一企业边界。一套部署只有一个 Org，可以保存多份 IM 配置，但只有 `activeIMProvider` 能发起登录、内容授权和同步。外部登录只按 `(org, provider, externalTenant, issuer, subject)` 的显式 `IdentityLink` 解析账户；活跃绑定在 `(org,user)` 与外部身份两侧均为 1:1。同邮箱只是 Profile 数据，绝不自动绑定已有本地或外部账户。显式开启 auto-provision 时，只在该 Org 创建成员、加入其 Public Workspace 并签发 HttpOnly Session；关闭时未知 Subject 失败关闭。

Provider 切换不能物理删除旧绑定。已有活跃绑定时激活另一 Provider 必须失败并要求显式 rebind；完成 rebind 后旧 Link 进入 inactive 历史，新 Link 才成为该 Org 的唯一活跃企业身份。Organization 归档后，登录、授权、同步和配置写入全部失败关闭，Knowledge、连接与审计记录保留。

## 文档进入 Knowledge 的链路

2026-11-14 新增[知识库同步任务](/business/knowledge-sync-tasks.md)，作为目录和周期同步的现行入口：知识库只管理任务，复用个人授权，来源联动 Connector 文档能力、工作区开放和独立的平台同步许可；新增 GitHub Wiki 与业务 API 来源。目标为当前工作区所属的 Knowledge Base 及目录，使用现有知识库正文存储、不可变版本和索引发布服务。旧自动根暂停迁移、待管理员确认；旧根写入口退役，不新增独立连接管理。新任务在来源消失或删除任务时保留知识，覆盖下文旧周期扫描的自动归档行为。单 URL 主动沉淀的既有兼容链路保持独立。

```text
用户内容授权
  → 加密 ContentConnection/Credential
  → Workspace Admin 输入一个明确 URL
  → Provider Adapter 解析可信 host 并拉取 Markdown
  → (provider, tenant, externalDocumentId) 稳定 Source
  → 同事务写 Source Revision + Knowledge Page/Revision + Index Job
  → 既有 Snapshot 保持不可变，后续 Snapshot 才能消费新 Revision
```

URL 只是定位器，不是外部文档主键。受管页面采用稳定 `external/<provider>/<document>.md` 路径；相同外部版本与内容幂等，相同内容的新外部版本只推进 provenance，不创建多余 Knowledge Revision。页面若被手工改写，后续同步以 Revision Conflict 失败，不静默覆盖人的修改。

## Sandbox MCP 与凭据代理

Task 需求资料的默认读取入口是 Sandbox 内置的 `enterprise-docs` MCP，而不是 Control Plane 在创建 Task 时替 Agent 直接拉取。TaskSpec 冻结资料类型、URL、Organization、外部 Tenant 与 Content Grant revision；Sandbox 只获得面向 Connector Broker、短期且 Task-scoped 的 SkyMythos Delegation Token。MCP 调用 Broker 后，Broker 校验 User、Task、Org、Workspace、声明资料 allowlist 与 Grant revision，在服务端解密或刷新真实 SaaS Token，并通过 Lark/飞书/Slack Adapter 请求外部系统。真实 SaaS Token 永不返回 Sandbox，也不进入 Skill、Prompt、Artifact、日志或环境变量。

Delegation Token 不是浏览器 Session Token，必须绑定 `audience + task + user + organization + workspace + capabilities + expiry + jti`，并随 Task 结束、用户移出 Org、Grant 撤销或 revision 变化而失败关闭。Skill 只描述何时调用 MCP，不直接感知任何凭据；所有需要凭据的内置 Skill 都必须通过受控 MCP 工具产生外部请求。

首次成功读取后，Broker 冻结 Source Snapshot、外部版本、内容摘要、Grant revision 与审计 Actor；后续 Stage、Retry 和 Rework 默认只读取冻结结果。主动刷新生成新 revision。`SyncURL → Project Knowledge` 继续作为 Workspace Admin 主动沉淀长期 Knowledge 的独立链路，不承担 Task 需求资料的默认拉取。

## 安全与权限

- OAuth Transaction 只保存 state hash；PKCE verifier 与 access/refresh token 使用平台 Key Provider 的 AEAD envelope 加密，AAD 绑定记录 ID。
- Transaction 具有 10 分钟 TTL 且只能消费一次；ReturnTo 只能是站内绝对路径，拒绝开放重定向。
- 内容连接只能由所有者读取或吊销；发布到 Project Knowledge 还要求该所有者是目标 Workspace Admin，且 Workspace、连接和 Provider 必须属于同一活跃 Org。降权后仍允许所有者撤销。
- 吊销会清除本地密文；Token 到期时使用 refresh token 轮换密文。RPC、事件、Task Snapshot、日志和 Console 不返回明文。
- 首版的“发布到 Project Knowledge”不是原系统 ACL 的等价继承。它表示 Workspace Admin 明确选择把自己可读的外部内容发布为 Workspace 可见的长期知识。

## Provider 演进

首期 Provider 范围是 Lark、飞书与 Slack，三者都使用用户级内容授权。Lark 与飞书共享 OAuth v2、用户信息、内容 Token 刷新和指定 Docx URL Markdown 拉取的适配器代码，但在领域层是两个独立 Provider ID：各自拥有配置记录、区域、回调路径、Identity Link 与 Content Grant 命名空间，不能通过修改同一记录的 region 互相切换。Slack 使用 OIDC 登录、独立的用户 `files:read` 内容授权、Token 刷新与指定文本文件拉取，并严格匹配配置的 Workspace ID。企业微信和钉钉不属于首期范围，不在状态接口、配置页面或类型契约中预占 disabled Provider。

2026-09-04 后续切片新增了用户显式配置的多个 Drive/Wiki 根、cursor/lease 周期扫描和二次完整扫描缺失归档；它不是整个企业空间的无界全量扫描，也不映射原系统 ACL。Webhook 仍不用于文档同步，附件下载和跨用户共享连接仍不支持。真实飞书租户 OAuth、分页扫描与文档 E2E 仍依赖部署方配置有效应用凭据；本地测试只证明 Fusion 自身的控制面、持久化和 UI 链路。详细状态见 [Lark 文档同步、扫码登录与 Agent Session 通道](lark-knowledge-agent-integration.md)。

## 管理员动态配置

企业应用配置属于唯一 Organization，入口固定为 `设置 → 企业连接`；Admin 与 Operations 拥有相同配置权限，Workspace Admin 无权配置，Admin 额外拥有团队成员与 Workspace 分配视角。原先平级的“企业 IM 与 SSO”和“企业内容”合并为一个组织级入口，页面内部按 Lark、飞书、Slack 三个可访问 Tab 切换；每个 Tab 同时呈现该 Provider 的登录、自动开户、内容授权与两类回调，Tab 不裁剪或覆盖其他 Provider 的配置。旧 `identity`、`content`、`enterprise` 查询参数都映射到统一入口，保留历史书签兼容。

App Secret 只写入或轮换，使用平台 Key Provider 加密保存；安全读模型只返回 `secretConfigured`。配置使用 CAS revision，保存成功后原子替换进程内 Provider Runtime，无需重启；登录和内容授权分别启停，并分别驱动 `/o/:slug/login` 与成员 Connectors 入口。激活策略另有独立 revision，保证一个 Org 同时只有一个 active Provider。

`PublicBaseURL` 接受任意有效的 HTTP 或 HTTPS Origin，包括本地和私有部署使用的 `http://fusion.localhost`。Console 与 Control Plane 统一拒绝账号密码、额外路径、Query 和 Fragment，保证登录与内容授权回调可以确定性拼接；传输是否强制 TLS 由部署和 OAuth Provider 配置负责，不在连接器配置保存阶段限制。

Organization 由部署唯一确定，组织级配置页面不再提供 Org 选择器或创建入口。`企业连接` 直接加载该 Organization 的 Provider 编辑器，Secret 与策略表单只处理 Provider 配置；团队成员、角色和 Workspace 分配由 Admin 的团队治理入口负责。

数据库记录一旦存在即为权威来源。环境变量只允许在记录不存在时 create-only bootstrap，不能在重启时覆盖管理员 revision。OAuth Transaction 冻结发起时的 Provider configuration revision；Secret、区域、回调或开关变化后，旧 state 必须失败关闭。停用阻止新登录、授权和同步，但不删除 IdentityLink、Content Connection、Knowledge provenance 或审计记录。

## 证据

- 模块与组合：`internal/enterpriseconnector/`、`cmd/control-plane/enterprise_connector.go`、`cmd/control-plane/main.go`。
- 身份：`internal/identity/service.go`、`internal/identity/migrations/002_external_identity.sql`。
- Knowledge 原子导入：`internal/projectknowledge/postgres.go`、`internal/projectknowledge/migrations/003_external_documents.sql`。
- 兼容传输与 UI：`components/control-plane/internal/transport/rpc`、`components/console/web/src/pages/login-page.tsx`、`connectors-page.tsx`、`knowledge-page.tsx`、`enterprise-connector-settings-page.tsx`；正式跨组件 Contract 归属 `controlplane/v1` Proto。

## 相关页面

- [Fusion 系统架构与技术决策地图](/technical/architecture-overview.md)
- [Fusion 桌面工作台体验](/technical/adr/console-workspace-experience.md)
- [Knowledge 保存与 Agent Memory 边界](/technical/adr/knowledge-save-and-chat-capture.md)
- [单 Organization 的 LightRAG 数据面与模型运维](/technical/adr/single-organization-lightrag-runtime-and-model-operations.md)
