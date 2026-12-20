---
type: Technical Reference
title: Lark 官方 CLI 与用户授权接入
description: 官方 CLI 和 Skills 承载业务操作，Fusion 仅绑定当前用户执行、代理凭据与群受众，复用现有授权刷新及 Bot 交付。
tags: [lark, feishu, cli, skills, oauth, authorization]
status: stable
updated: 2026-10-29
sources:
  - id: decision
    resource: adr/lark-official-cli-skills.md
    title: 官方 CLI 与 Skills 决策
  - id: cli
    resource: ../../components/lark-cli/main.go
    title: 官方 CLI 薄发行入口
  - id: authority
    resource: ../../components/control-plane/internal/connector/enterprise/lark_cli_authority.go
    title: 当前用户内容授权与刷新复用
  - id: proxy
    resource: ../../libraries/plugins/im/lark/cliproxy/client.go
    title: 原生 HTTP 代理与原群边界
  - id: upstream
    resource: https://github.com/larksuite/cli/tree/v1.0.98
    title: 固定官方版本
---

# Lark 官方 CLI 与用户授权接入

当前代码采用官方 `larksuite/cli v1.0.98`，固定来源 `ac81f5056ab88f37d581d25916f3dab85abfca76`。28 个官方 Skill（551 个原始文件）随系统技能完整分发，保留 MIT 许可；升级 CLI 与 Skills 必须同步。此前逐项实现的消息搜索、线程和文档 MCP 工具及 SDK 适配已移除。群消息接收、卡片回调、原生报告和可靠投递仍归原 Bot 通道。

## 使用入口

组织管理员配置一个企业受管 App，开启个人内容授权及“允许 Agent 使用 Lark CLI”，填写实际申请的 OAuth scopes。成员在当前 Workspace 的个人连接入口授权，无需安装个人 CLI 或创建 App。scopes 是 OAuth 申请清单，不是 Fusion 维护的命令白名单；命令能否执行由实际用户授权、供应商资源权限及下述执行范围共同决定。缺少权限时补授权，不改用应用身份或别人的连接。

Automation 的个人账号授权统一在当前 Workspace 的个人“连接与授权”入口管理。新流程和节点不保存个人连接选择；控制面在派发和恢复时按运行主体的当前权限发现可用连接，没有授权则不提供飞书能力。多连接时只向 Agent 提供不含密钥的账号标识，由官方 CLI 显式选择。存量发布节点已经冻结的明确连接仍按原选择执行，连接失效时拒绝，不回退到其他账号；重新编辑保存的新定义使用个人授权模式。

任务创建页和抽屉也不再选择个人飞书账号，新草稿、恢复草稿和重新创建均不写入个人连接 ID。每个 Stage 或原生会话消息按任务原创建者的当前身份换取个人连接集合；无连接时不注入 CLI，多个连接不隐式选择默认账号。历史任务显式绑定仍严格校验原账号；租约保持 Runner、实例、执行代次、Attempt 和当前消息范围的复验。

CLI 默认关闭。迁移保留旧连接、密文与旧数据库列，不把旧只读配置自动升级为完整 CLI 权限。已有满足当前 scopes/主体来源的用户连接可继续使用；缺少真实 App/tenant/open_id 来源的历史授权需要重新授权。关闭内容授权会停止 CLI，但保存的 CLI 配置保留。

## 执行与凭据

原生 Web Agent、个人原生执行与托管角色使用 shell 调用 `lark-cli`。有本轮连接时，官方 Skills 仅物化到实际所用 Codex、Claude 或 Pi 的标准发现目录；没有连接的会话只安装原有 Fusion Skills。内置 Assistant 没有 shell，单独使用通用 `cli_execute__v1` 参数入口执行同一固定二进制；该入口不投影到原生 Agent 的 Session MCP，也不维护业务 API schema。

每个 Turn/Invocation 获得独立短租约 URL/Token，只绑定当前用户、Workspace、连接与执行；它不是供应商 UAT。CLI 薄发行版通过官方 credential/transport 扩展选择本人身份，将原生 OpenAPI 请求交给签发租约的控制面副本。控制面逐请求复验执行和连接，沿既有加密凭据状态机续期后注入 UAT，访问固定区域 HTTPS origin。UAT、Refresh Token、App Secret 不下发 Runner，租约不进入执行账本。

原生进程指纹包含租约，相关执行结束回收该进程，避免同会话下一位发起者继承环境。多连接时 Agent 只能选择当前授权摘要中的 connection ID，通过 `FUSION_LARK_CLI_CONNECTION_ID` 指定；全局 profile、CLI 自行登录、bot 身份及凭据端点不开放。无连接也可离线查看官方 help/version/skills。

Control Plane 与 Runner 的 CLI 合同为严格私有协议，升级应同步 Console、Control Plane 和 Runner；旧版本不应静默忽略新租约字段。控制面短租约使用既有集群内部端口与网络隔离；不注册新的公网入口或独立 MCP 服务。

## 群受众与执行限额

个人执行使用本人实际授予的 CLI 能力。共享群保留原群只读边界：仅读取经证明属于原群的消息/线程，私人文档、其他群及写命令被拒；没有原群证明不能退化为私人执行。搜索首先限定原群，再额外 mget 全部命中以逐条核对原群与完整 ID 集，不能用搜索过滤条件代替资源证据。官方 CLI 使用的 user_info 只返回 open_id/tenant_key，邮箱、手机号等资料不进入群。

代理请求与响应各上限 16 MiB，拒绝供应商重定向、凭据接口及非固定域名。供应商 HTTP 上限 30 秒；内置 Assistant 的 CLI 进程上限 60 秒、stdin 64 KiB、JSON 结果 1 MiB，工作目录和 HOME 每次独立。取消关闭租约；撤权/禁用在返回前复核，已发出的供应商副作用不能由本地取消撤回。写操作按官方 Skill 核对用户意图，结果未知不自动重放。

## UAT 自动续期

继续使用原 ContentConnection、加密封装、Provider.RefreshContentGrant、数据库级刷新租约与 credential generation。正常 Token 轮换不改变授权 revision，scope 缩减推进授权 revision；跨副本并发由同一数据库围栏协调。临时未发送失败保留密文并退避，RT 已失效或结果未知时要求重授权，不重放可能已消费的 RT。撤权或 App/config 变化后，迟到结果不能复活授权。

## 验收边界

代码检查包含官方固定 CLI 真实进程 → HTTP 短租约 → 控制面代理 → 供应商 HTTP fixture，以及真实隔离 PostgreSQL 的迁移、刷新和撤权竞态；共享群真实 CLI 搜索、私密文档拒绝与个人资料裁剪亦有回归。Console 真实页面组件使用生产构建和本地 HTTP fixture，在三档桌面视口验收。

这些结果不代表真实 Lark/飞书租户 OAuth、真实供应商写入或真实模型业务 E2E 已通过。本次只修改 main 工作区，不提交、推送或部署，不使用本地 OrbStack 的业务数据完成测试。完整镜像构建和部署验收应在发布时独立执行。
