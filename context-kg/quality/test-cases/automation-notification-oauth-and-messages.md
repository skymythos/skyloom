---
type: Test Case
title: 自动化通知 OAuth 与原生文本消息
description: 覆盖本人授权、定义与目标绑定、并发续期、撤权、导出裁剪、原生消息及配置页面。
tags: [automations, notification, oauth, im, regression]
status: stable
updated: 2026-10-30
---

# 自动化通知 OAuth 与原生文本消息

目标与需求：[通知 OAuth 与消息合同](/technical/adr/automation-notification-oauth-and-messages.md)。适用范围为控制面通知连接、自定义 OAuth、持久投递队列与 Console 配置入口。

前置条件：独立 PostgreSQL 测试库、测试加密器、模拟 OAuth provider 和 HTTP transport。浏览器使用正式构建与隔离 API 数据，不使用生产凭据。

| Case ID | 输入或步骤 | 预期结果 | 自动化映射 |
| --- | --- | --- | --- |
| NOTIFY-OAUTH-01 | 仅管理员授权，另一执行者保存/发布配置后尝试运行和投递 | 配置不要求个人授权；运行拒绝借用管理员授权；HTTP 提示去“连接与授权” | `notificationconnection/oauth_test.go`、`agents/notification_native_test.go`、`httpapi/cowork/notification_authorization_test.go` |
| NOTIFY-OAUTH-02 | origin 为空、后缀仿冒、不同端口或应用定义更新 | 拒绝不匹配目标与失效的固定定义，默认 443 等价；不发送 token | `connector/custom/notification_test.go`、`notificationconnection/oauth_test.go` |
| NOTIFY-OAUTH-03 | 两请求续期同一轮换 token，包含数据库双 Repository 领取 | 仅一个刷新请求取得领取；撤权或重新授权不会被旧结果覆盖 | `connector/custom/refresh_claim_test.go`、`postgres_integration_test.go` |
| NOTIFY-OAUTH-04 | 刷新结果不明、领取失联或投递前撤权 | 不重放可能已消费的 refresh token；要求重新授权，撤权后不再发送 | 同上及 `agents/notification_native_test.go` |
| NOTIFY-OAUTH-05 | 撤权前打开登录页；回调消费 state 后换 token 期间撤权或更改应用 | 撤权原子作废本人的未消费 state；已消费回调固定授权 CAS 版本，不能重新激活账号；其他账号和显式新授权仍可用 | `connector/custom/callback_race_test.go`、`postgres_integration_test.go` |
| NOTIFY-OAUTH-06 | token 解析后、最终定义检查期间撤权或重新授权 | 最后比较个人授权版本，不返回旧 token | `notificationconnection/oauth_test.go` |
| NOTIFY-OAUTH-07 | provider 省略 scope/refresh token；单连接池提交过期版本撤权 | 保留可省略字段语义，空 scope 按数组持久化；CAS 冲突及时返回，不嵌套领取连接 | `connector/custom/refresh_claim_test.go`、`postgres_integration_test.go` |
| NOTIFY-MSG-01 | Slack/飞书 API 与 Webhook，包含引号、换行、缺字段及超大值 | 生成正确原生 JSON；稳定 UUID；非法/缺失/超限直接失败 | `notificationconnection/message_test.go` |
| NOTIFY-MSG-02 | 事件含未导出的敏感字段，导出 result 并生成模板 | 队列与消息只包含已导出的值，不保存 access/refresh token；OAuth 投递自动刷新 | `agents/notification_native_test.go` |
| NOTIFY-MSG-03 | 飞书 Webhook 签名模式投递 | 原生 content、当前时间戳与官方签名算法匹配 | `agents/notification_native_test.go` |
| NOTIFY-MSG-04 | 凭据解析期间禁用连接、收窄导出或停用执行者 | 解析后复核政策及身份，不发生外发 | `agents/notification_policy_race_test.go` |
| NOTIFY-MSG-05 | 对模板失败、缺导出字段或超限的固定消息手动重试 | 拒绝将错误记录的占位事件 JSON 当作可投递消息；传输失败仍可重试 | `agents/notification_policy_race_test.go`、`notifications_test.go` |
| NOTIFY-NET-01 | 共享地址段、保留网段、地址转换后的私网目标 | 复用严格公网 IP 规则拒绝；公网和明确批准的私网规则仍可用 | `agents/events_test.go`、`libraries/mcpendpoint/endpoint_test.go` |
| NOTIFY-UI-01 | 编辑原通知表单与已有 OAuth 应用，空应用密钥保存 | 新模式合同正确，保留密钥与 CAS revision；平台连接不提供个人 OAuth | `notification-connections-page.test.tsx`、`settings-page.test.tsx` |

本地相关 Go/PostgreSQL 竞态回归、完整 Go workspace 竞态回归及构建、Console 全量 470 文件/4586 项测试均通过；正式构建浏览器验收覆盖 1024/1440/1920 桌面宽度、600/400 短窗口滚动、键盘选择及三次保存，无页面异常。浏览器截图和投递证据分别来自隔离页面与 Go/PostgreSQL 测试。执行日志见 `/tmp/fusion-notify-oauth-*`，浏览器检查记录见 `/tmp/fusion-notify-oauth-browser/result.json`（本机临时证据，非生产验证）。

安全复审新增复现证据：`/tmp/fusion-notify-review-repro-oauth.log` 与 `repro-policy.log` 记录修复前的错误外发/旧 token 返回；修复后的相关包竞态与覆盖率见 `/tmp/fusion-notify-review-final-go.log`，完整控制面竞态回归与构建也通过，新用例使用本轮独立 PostgreSQL，容器已清理。前端与共享 IM 实现本轮未修改，沿用上轮对应输入的通过结果。

未覆盖：真实 Slack/飞书账号登录及真实群消息，富文本卡片模板、厂商专有 token 请求协议；需对应真实账号联调后再标记业务 E2E 已验证。
