---
type: Operations Guide
title: IM 角色 Bot 渠道接入与验收
description: 说明 Slack Events API、企业微信智能机器人与钉钉 Stream 的凭据、接收覆盖、工作选择和投递回执边界。
tags: [im, slack, wecom, dingtalk, role-bot, websocket, stream]
status: draft
updated: 2026-11-17
sources:
  - resource: /libraries/plugins/im/registry.go
    title: 编译期渠道与能力注册
  - resource: /components/control-plane/internal/channel/rolebot/credential.go
    title: 凭据的独立命名空间与加密封装
  - resource: /libraries/imgateway/role_setup_text.go
    title: 无原生选择器渠道的文本工作选择
  - resource: /components/control-plane/internal/channel/groupchat/delivery.go
    title: 群投递检查点、真实消息定位与受理回执
  - resource: https://docs.slack.dev/reference/events/message.channels/
    title: Slack 频道消息订阅及权限
  - resource: https://docs.slack.dev/reference/methods/chat.update/
    title: Slack 更新同一 Bot 消息
  - resource: https://docs.slack.dev/changelog/2018-05-file-threads-soon-tread/
    title: Slack Events API 文件分享消息
  - resource: https://developer.work.weixin.qq.com/document/path/101463
    title: 企业微信智能机器人长连接
  - resource: https://github.com/WecomTeam/aibot-node-sdk/blob/main/README.md
    title: 企业微信官方智能机器人 SDK 的模板卡与语音转写
  - resource: https://opensource.dingtalk.com/developerpedia/docs/learn/stream/protocol/
    title: 钉钉 Stream 协议
  - resource: https://opensource.dingtalk.com/developerpedia/docs/learn/bot/message/
    title: 钉钉聊天机器人入站消息类型
  - resource: https://open.dingtalk.com/document/development/robot-message-type
    title: 钉钉机器人发送和接收消息类型
---

# IM 角色 Bot 渠道接入与验收

本页描述独立角色 Bot 的代码能力及真实租户验收范围。共享群、本人执行、固定快照和受众授权以[群协作 ADR](../adr/im-group-collaboration-work-and-delivery.md)为准，报告目标及限制见[报告交付合同](../im-group-work-report-delivery-contracts.md)。飞书与 Lark 共用协议实现，Provider 配置、身份、回调和群白名单分别保存。

## 配置与连接

| 渠道 | 角色连接凭据 | 接入方式 | 需要核对的前提 |
| --- | --- | --- | --- |
| Slack | `slack.appId`、`slack.botToken`、`slack.signingSecret` | HTTP Events API，沿用角色连接回调地址 | Bot Token 需属于配置的 App 和 Team；配置消息事件订阅及对应频道读取权限，只有 `app_mention` 时无法收到普通讨论 |
| 企业微信 | `wecom.botId`、`wecom.secret` | 智能机器人 API WebSocket，`wss://openws.work.weixin.qq.com` | 使用智能机器人凭据，群 Webhook 不能代替；同 Bot 新订阅会替换旧有效连接，切换前协调存量部署 |
| 钉钉 | `dingtalk.appKey`、`dingtalk.appSecret`、`dingtalk.robotCode` | 企业内部应用机器人 Stream，订阅 `/v1.0/im/bot/messages/get` | App Token 验证不能证明任意 RobotCode；需核对机器人归属及可信回调，单聊主动发送目标需可用的真实 staffId |

角色连接仍需组织允许 IM、角色使用权和原发起人的 Fusion 账号关联。接入 IM 不等于启用该平台的企业登录、通讯录同步、个人 OAuth 或文档连接。秘密字段只用于加密保存和供应商调用，不在列表、日志或校验结果中回显。

连接启停、凭据轮换、回调和出站复用 worker 租约与连接代次围栏。企微与钉钉在保存前显示“待连接验证”（`verificationPending=true`），仅表示凭据格式已检查，不能当成应用 Token 或 Bot 身份验证成功。保存并取得应用唯一占用后，由唯一正式 worker 完成企微订阅认证或钉钉可信 `robotCode` 回调核验；第一条业务消息照常持久受理，不另开临时验证连接。规则及取舍见[绑定合同](../adr/global-role-im-bot-collaboration.md#2026-11-03-企微与钉钉的待连接认证)。

旧 worker 实际退出后才能释放其凭据持有；这两个渠道切换到新连接前也必须核实旧持有者退出，租约到期不能当成退出证据。不要同时在独立进程启动相同企微 Bot 的验证连接。

异常退出限制：如果进程崩溃前没有写入持有者退出回执，新实例将保持暂停，不能自动清理 `role_im_credential_holders.exited_at IS NULL` 的记录。应先通过部署平台核实并终止旧实例、确认其连接和执行循环已消失，再按有审计的运维流程核对原连接、租约代次、凭据版本和退出事实。当前没有可仅凭超时安全完成此核对的自动恢复入口；不得批量清空持有者记录或直接把租约超时写成退出时间。

## 消息覆盖与工作选择

- 一个可信群对应共享 GroupChat；普通已收到的群发言不要求作者关联 Fusion，也不触发执行。显式调用才恢复发起人自己的权限、Workspace 和 Sandbox。
- 企微及钉钉按仅 @ 接收处理；Slack 与飞书/Lark 按实际订阅送达处理。快照保留 `coverageGaps`，摘要压缩不会抹去限制。没有收到的发言和历史不能补写成已知上下文。
- 普通回复进入主消息流；Slack、飞书/Lark 的真实话题才保留话题位置。企微、钉钉不因复用消息锚点而创建虚构 thread。
- 多 Workspace 或显式项目任务继续使用持久工作选择。Slack、飞书/Lark 使用原生选择器。企微角色私聊在选项适配模板卡时显示原生按钮，最多六项，长名称和超量选项保留完整的文本命令。钉钉采用 `/fusion-setup <token> <value>`，需在原聊天提交。所有选择都检查原人、连接、聊天、代次、有效期及服务端选项，然后恢复原任务。
- 企微可处理已有供应商转写的语音。钉钉处理单聊语音转写和纯文本富文本。无法完整解释的混合媒体保持未支持状态，语音转写按普通正文处理。
- Slack 的共享群运行可用 `chat.update` 连续更新一条进度消息，并用同一位置显示最终答复。进度发送结果未知时，终答仍可使用独立消息送达。群主流保留主流，真实 thread 保留原 thread。

## 文件、报告与交付结果

Slack 的普通文件消息及 `file_share` 回调可收录为群资料。通过 `files.info` 核对频道及消息归属后才下载，要求 `files:read` 等实际权限。外部文件、无归属证据、重定向和超限文件失败关闭。群材料使用当前角色连接的凭据。

飞书/Lark 保留本人用户授权的原生文档、原群阅读权限复核及链接交付。Slack、企微和钉钉使用固定群消息，钉钉按 Markdown 投递正文。固定报告超出容量时整条拒绝。Slack Canvas、企微及钉钉的附件解析、钉钉 AI 卡片及交互、企微流式回复仍需单独接入。

企业身份另有独立能力。Slack 支持企业登录、自动开户及个人授权读取指定文件。共享平台 Bot、飞书/Lark 原生文档授权和群权限复核有独立的接入链路。企微和钉钉目前开放角色 IM。

供应商受理、真实消息定位和群成员已读是不同证据：Slack 的 `ts` 可定位消息；企微成功 ACK 的 `req_id` 和钉钉 `processQueryKey` 记录在 `DeliveryReceiptID`，不写入 `ExternalMessageID`，也不能用于任意更新旧消息。缺失成功码、断线或发送超时保留未知结果，先对账，不盲重发、不重跑工作。

## 本地与真实租户验收

本地使用 fake HTTP/WebSocket 及临时 PostgreSQL 覆盖协议帧、ACK 时机、验真、去重、连接围栏、凭据轮换、工作选择和冻结群受众，不向真实 IM 发送消息。全仓质量门禁为 `lefthook run pre-push`；真实企业的权限、应用发布状态、网络可达性及实际送达另行验收。

真实租户验收至少包含：错误凭据拒绝、旧代次回调拒绝、单聊与群聊、群 @、订阅缺口、未绑定作者收录但不执行、本人选择及原任务恢复、并发工作不串线、断线恢复、长任务主动回复、受理回执与消息定位区分、报告失败重试和原群范围。只有收到消息不能证明全员讨论覆盖，只有成功 API 响应不能证明每位群成员实际可读。
