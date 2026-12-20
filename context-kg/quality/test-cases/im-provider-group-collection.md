---
type: Test Case
title: IM 群共享收录、覆盖与受理回执
description: 覆盖五渠道的原作者共享收录、订阅缺口、快照压缩与供应商回执和真实消息定位隔离。
tags: [im, groupchat, slack, wecom, dingtalk, regression]
status: stable
updated: 2026-11-03
---

# IM 群共享收录、覆盖与受理回执

需求：[群协作 ADR](/technical/adr/im-group-collaboration-work-and-delivery.md)；[接入与验收](/technical/operations/im-provider-connections.md)。适用范围为可信供应商入口、群共享日志、固定快照和群 outbox。

前置条件：隔离 PostgreSQL、临时正文存储、fake HTTP/WebSocket、假凭据；禁止访问真实供应商租户。作者不预先拥有 Fusion 成员身份；发起执行的人另有明确授权。

| Case ID | 输入或步骤 | 预期结果与边界 | 自动化映射 |
| --- | --- | --- | --- |
| IM-COLLECT-01 | lark/feishu/slack/wecom/dingtalk 收到普通成员消息，重投同一消息 | 共享记录仅一条，保留原 Provider/应用/作者，不创建 Fusion 成员或启动执行；未知 Provider、作者 Provider 不匹配拒绝 | `channel/groupchat/collection_test.go`、`collection_provider_test.go`；`application/groupchat_collection_test.go` |
| IM-COLLECT-02 | Slack 带空附件数组的同一签名回调重复投递 | JSON `omitempty` 的空数组与 nil 不改变去重结果，第二次仍 ACK；不同正文/附件或同 App 伪造作者仍冲突 | `application/groupchat_role_im_test.go`；`channel/groupchat/collection_test.go` |
| IM-COVERAGE-01 | 仅 @、订阅送达和未知范围消息位于 70 条讨论的最前面，之后生成快照 | 正文压缩后仍保留确定顺序的覆盖限制；限制改变导致 SnapshotDigest 改变，不能声称完整群历史 | `channel/groupchat/coverage_test.go` |
| IM-RECEIPT-01 | 企微/钉钉只返回成功受理回执，没有真实消息 ID | 有效发送租约和持久检查点后允许完成；`provider_message_id` 保持空，回执独立保存；旧 token 和无 ACK 无法完成 | `channel/groupchat/delivery_receipt_test.go` |
| IM-RECEIPT-02 | Slack 仅提供非定位回执或调用方伪造完成 | 仍要求真实外部消息定位，不能通过企微/钉钉的回执路径完成；未知结果不重发 | 同上；`channel/groupchat/service_test.go` |
| IM-AUTH-01 | 群治理拒绝、旧代次事件、角色连接变更或本人权限撤销 | 普通消息不进入受禁日志；显式调用保留可处理的拒绝提示；失效连接不收录、不执行、不外发 | `application/groupchat_role_im_test.go`、`groupchat_collection_test.go` |
| IM-MATERIAL-01 | Slack 群附件进入 Work 材料审核，供应商返回文件归属和消息来源链接 | 走 Slack `files.info`、`chat.getPermalink` 与受限下载；不能调用飞书 API。非原消息附件、其他 App 凭据和撤权发起人拒绝，凭据错误或撤权不得访问供应商 | `application/work_material_slack_test.go::TestSlackWorkMaterialUsesVerifiedFileAndPermalink`；`groupchat_slack_materials_test.go` |

本地覆盖：上述共享群与治理回归已用临时 PostgreSQL 运行竞态检查通过，签名 Slack 入口及修订出站使用 fake HTTP。协议单包测试与群业务测试分开证明各层，不以其中一层代替真实企业权限和群送达。

人工待验收：真实消息订阅/权限、企微替换连接、钉钉机器人发布、实际群受众可读性、真实 Sandbox 与模型执行。尚未执行，不能标为业务 E2E 通过。
