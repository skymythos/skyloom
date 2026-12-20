---
type: Test Case
title: 企微与钉钉的正式连接认证和退出屏障
description: 校验候选身份与正式连接证据分开，连接轮换必须等待旧 worker 实际退出，不能用租约超时替代。
tags: [im, wecom, dingtalk, role-bot, connection, regression]
status: stable
updated: 2026-11-03
---

# 企微与钉钉的正式连接认证和退出屏障

需求：[角色 Bot 绑定合同](/technical/adr/global-role-im-bot-collaboration.md#2026-11-03-企微与钉钉的待连接认证)；配置和恢复限制见[接入与验收](/technical/operations/im-provider-connections.md)。

前置条件：隔离 PostgreSQL、fake HTTP/WebSocket、角色管理权与当前组织 IM 配置、假凭据。不打开真实机器人连接，不发送真实 IM 测试消息。

| Case ID | 输入或步骤 | 预期结果与边界 | 自动化映射 |
| --- | --- | --- | --- |
| IM-BIND-01 | 企微/钉钉 Validate 后提交绑定；尚无正式握手或机器人回调 | `verificationPending=true`，只有实际格式检查；提交保存 `health=pending`，`verifiedAt` 为空。界面显示候选标识与待连接验证，不表示身份、收发均已验证 | `rolebot/pending_binding_test.go`、`providerverify/pending_test.go`；`httpapi/roleim/verification_pending_test.go`；Console `marketplace-agent-role-im-tab.test.tsx` |
| IM-BIND-02 | 其他 Provider 伪造 pending，或修改候选 App、Scope、Bot、检查项 | 拒绝，不能绕过飞书/Lark/Slack 的只读身份验证；校验记录仍受原人、代次、唯一占用和有效期约束 | `rolebot/pending_binding_test.go`、`providerverify/pending_test.go` |
| IM-BIND-03 | 正式连接认证成功后上报 ready；随后同应用轮换凭据 | 成功握手才记录验证时间；轮换重新进入 pending 并清空新版本验证时间，不能继承旧认证结论 | `rolebot/pending_binding_test.go` |
| IM-HOLDER-01 | 旧 holder 未退出，租约已过期，新实例取得新 token 后尝试打开连接 | 企微/钉钉仍拒绝登记新 holder；旧 Start/Pump 真正退出并持久确认后才放行；两个存储实例不能各自认定可启动 | `roleworker/pending_lease_test.go`；`roleworker/lease_postgres_test.go` |
| IM-WIRE-01 | 钉钉正式 Stream 首条可信用户消息；错 robotCode、缺 senderStaffId 或 Bot 回声 | 正确消息照常持久受理后才 ACK；错误身份不能激活执行。私聊主动地址使用原可信 staffId，不能借用 senderId 或临时 sessionWebhook | `libraries/plugins/im/dingtalk/inbound_test.go`、`ack_wire_test.go`、`reply_wire_test.go` |

覆盖状态：内存领域、fake 协议及隔离 PostgreSQL 竞态回归已通过。真实数据库覆盖两个渠道的 Validate→Commit、验证时间从 NULL 到正式 ready 写入、轮换后再次清空，以及两个存储实例的旧 holder 超时不放行、确认退出后放行。共享应用占用表的旧约束迁移也已回归。Console 的组织激活与候选确认有 1024/1440/1920 三档 production dist 浏览器证据，网络使用替身。真实企业租户、应用发布状态、部署平台的进程死亡证明与人工恢复流程仍需部署验收。
