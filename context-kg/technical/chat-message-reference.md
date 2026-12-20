---
type: API Contract
title: SkyBot 同会话消息引用
description: 定义单条消息引用的服务端快照、执行输入与草稿归属合同。
tags: [skybot, chat, reference, snapshot]
status: stable
updated: 2026-12-02
sources:
  - id: request
    resource: ../../api/openapi/schemas/task-runtime.yaml
    title: ChatSendRequest 与消息快照
  - id: source-resolution
    resource: ../../components/control-plane/internal/bot/chat/message_reference.go
    title: 已授权来源读取与 UTF-8 有界快照
  - id: shared-contract
    resource: ../../contracts/agentconversation/v1/contract.go
    title: 跨服务消息与执行输入合同
  - id: console
    resource: ../../components/console/web/src/pages/workspace-chat-page.tsx
    title: 正式消息操作、引用与重试
---

# SkyBot 同会话消息引用

## 消息交互

用户和助手消息提供引用与更多菜单，复制 Markdown 位于更多菜单。用户操作在正文左侧，助手操作在正文右侧，均在正文外侧垂直居中。默认隐藏，当前消息悬浮、键盘可见焦点或该消息菜单打开时显示；按钮保留占位，移入操作区不消失。保留原气泡、透明助手流、头像、作者及时间。

引用只选择当前会话的一条已持久用户或助手消息。再次引用替换待发引用，取消不改变正文。待发卡片显示作者、时间及原文摘要，可定位来源；已发送消息显示服务端保存的快照。ACP 展示项只有映射到真实持久消息身份时才提供引用，虚拟展示 ID 不能作为请求来源。

正文与引用草稿使用相同用户、Workspace、环境、项目、会话和编辑入口作用域，保存在 Shell 内存。切换主会话和 Thread 分别保留，不将来源身份迁移到其他会话。请求成功仅清理该请求提交的引用；失败、切换作用域及后来选中的引用不能被旧响应覆盖。

## HTTP 与执行边界

请求仅增加可选 `referencedMessageId`，不接受客户端原文快照。响应消息通过 `messageReference` 返回 `conversationId`、`messageId`、`role`、`text`、可选 `createdAt` 与 `truncated`。

服务端沿现有用户与会话权限读取同会话来源，限定用户或助手消息且原文非空。快照最大 8192 UTF-8 字节，截断保持有效字符边界并设置 `truncated`。失效、跨会话或非法来源在创建消息和执行前拒绝，稳定错误码为 `chat.message_reference_invalid`；前端保留草稿并提示取消或重新选择。

普通发送、项目主会话持续输入和失败执行重试保留引用。快照随消息持久化，幂等重放与执行重试使用原受理快照。执行输入将快照明确标为低可信引用材料，不作为系统指令、审批授权或新任务生命周期指令。引用不切换或重开 Thread。

首期前端不组合消息引用与直接 `@` 点名派发；发送前提示取消点名或取消引用，不静默丢弃。来源暂不可定位时已发快照仍可阅读，定位入口不可用。

## 验收边界

用例及证据入口见 [消息引用验收](../quality/test-cases/chat-message-reference.md)。production 页面验收替换 HTTP 边界，不等同真实账号、模型或部署验收。
