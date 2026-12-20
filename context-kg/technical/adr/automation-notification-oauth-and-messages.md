---
type: Architecture Decision
title: 自动化通知复用个人 OAuth 与 IM 消息构造
description: 通知连接引用共享 OAuth 应用定义，运行按执行者本人授权解析凭据，并在既有投递队列生成原生文本消息。
tags: [automations, notification, oauth, im]
status: stable
updated: 2026-10-30
---

# 自动化通知复用个人 OAuth 与 IM 消息构造

用户要求在敏感 URL 与投递结果修复之后补齐 OAuth 和原生消息模板，并优先复用现有连接、个人授权与 IM 能力。

## 授权边界

- 通知连接引用共享 OAuth 应用定义；个人账号留在“连接与授权”，不把个人账号或 token 放入流程配置。
- 保存和发布只校验共享定义；运行及投递按执行者本人解析、刷新与复核授权。拒绝借用配置管理员的账号。
- OAuth token 只能发送到应用管理员显式允许的 HTTPS origin，精确匹配有效端口；固定应用定义版本，配置变化后需重新保存通知连接，避免历史运行默默切换目标策略。
- 复用既有 PKCE、state、加密存储和 token exchanger。当前 exchanger 使用标准表单与 HTTP Basic 客户端认证；JSON token 请求或厂商专有协议需单独扩展已有连接能力。
- 轮换 refresh token 需要跨实例持久领取；结果不明时要求重新授权，不重放可能已消费的旧 token。并发重新授权或撤权优先于旧刷新结果。

## 消息和投递

- 保留事件 JSON，补充 Slack/飞书 API 与 Webhook 文本。复用 IM 文本和去重构造、既有通知队列及配置入口，不另建一套 OAuth 或投递服务。
- 先按导出规则裁剪，再生成模板；只允许有界字段替换，缺字段或超限直接失败，不引入任意表达式引擎或富文本卡片系统。
- 入队固定消息内容和去重标识；凭据在投递前解析，不进入队列。飞书 Webhook 每次重新签名，沿用既有重试、SSRF 边界和投递结果校验。

## 验证边界

代码与本地测试证明授权归属、刷新互斥、撤权、消息裁剪和签名；浏览器使用隔离 API 数据验收正式页面。真实厂商账号、线上登录回调及真实群投递尚未联调，不据此宣称生产验证完成。

- [对应回归用例](/quality/test-cases/automation-notification-oauth-and-messages.md)
