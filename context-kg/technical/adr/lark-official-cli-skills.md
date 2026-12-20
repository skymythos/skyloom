---
type: Architecture Decision
title: Lark 业务操作复用官方 CLI 与 Skills
description: 采用官方 CLI 承载 Lark 业务能力，Fusion 保留本人授权、执行隔离及协作交付边界。
tags: [lark, cli, skills, authorization]
status: stable
updated: 2026-10-21
---

# Lark 业务操作复用官方 CLI 与 Skills

2026-10-21 用户重新确认：Agent 的 Lark 业务操作使用官方 CLI 与 Skills，在 main 实现。此前选择服务端逐项 SDK/OpenAPI 工具的方案不再适用。

官方 CLI 已提供业务命令与配套 Skills，继续逐项重写工具会重复维护参数、输出和供应商变更。采用固定官方版本，通过其公开扩展接入企业受管应用和本人授权；不 fork 业务代码，不增加独立 Lark MCP 服务，不建立完整的 Fusion 命令白名单。

Fusion 仍拥有用户与执行绑定、凭据加密刷新、撤权、原群受众和可靠交付。OAuth 授权决定个人资源访问上限，不能自动证明群成员都有权接收读到的材料。CLI 只拿本轮短租约，真实用户 Token 留在控制面；已有 Bot 的事件接收和卡片通道继续复用。

代价是 CLI/Skills 成为明确运行依赖，需要固定版本与来源、分发到所有执行路径，并验证真实子进程和授权代理。内置无 shell 的 Assistant 使用有界命令入口；共享群仅开放可以证明属于原群的读取。完整企业业务能力覆盖以官方 CLI、实际授权和供应商许可为准，不能因命令存在就宣称业务验收完成。

未选择共享机器上切换全局 CLI 登录态：并发用户和跨 Turn 进程复用无法据此可靠隔离。也不把用户 UAT 或 Refresh Token 直接放入长驻 Agent 环境。

具体运行合同见[当前接入说明](../lark-cli-integration-design.md)。
