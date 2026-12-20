---
type: Architecture Decision
title: Console 状态变化以 SSE 通知并按需 Pull
description: 用可恢复的状态失效通知替代 SkyBot 固定轮询，保留领域日志的完整续传和原有命令权威。
tags: [console, skybot, sse, notification, query, lifecycle]
status: stable
updated: 2026-10-26
sources:
  - id: implementation-contract
    resource: ../proposals/skybot-state-notification-pull.md
    title: 通知协议与实现说明
  - id: acceptance
    resource: ../../quality/test-cases/console-state-notifications.md
    title: 通知恢复与请求收敛验收
---

# Console 状态变化以 SSE 通知并按需 Pull

## 背景

SkyBot 的环境、项目、会话、角色及资源目录由多个组件独立轮询；共享资源还存在缓存键不一致。聊天已经有 SSE，但正文事件源内部仍有高频读取。仅调大间隔会增加状态延迟，逐页面补订阅则会重复连接并留下恢复空窗。

## 决策

采用 Shell 共享 SSE 状态通知与现有 Query Pull。通知表示授权范围内哪些读取结果已变化，业务正文和写入仍由原领域 API 决定；高频聊天增量继续走原领域日志流，不能每个 token 拉取整个会话。

控制面以事务触发器共同提交业务变化和持久版本，用每实例共享的数据库通知唤醒订阅。开发机保留 SQLite 权威，在提交后唤醒内部等待请求；完整持久版本基线经控制面持久投影后才开放相应通知能力。选择最新状态对账而非全量通用消息日志，因为失效提示允许合并；必须逐条保留的正文事件继续使用原游标。

前端统一失效、读取并发与尾部补拉；通知期间发起的旧读取不能覆盖后续变更，撤权和切身份后的旧回调也不能恢复缓存。只有生产者完整且外部基线可用时才停轮询；来源失联、模式撤销和版本恢复均有明确退路。

## 后果与取舍

- SSE 符合单向状态提示与既有 HTTP 权限体系。WebSocket 保留给真正双向的 Terminal、IDE 和音频，不再承担另一套业务写协议。
- 可恢复性来自权威状态与持久版本；数据库通知、进程内唤醒和连接存活本身都不能证明同步完整。
- 新增事务触发与显式生产者门槛，代价是迁移和覆盖验证必须随数据来源演进。后台生命周期、健康检查及任务摘要协调仍有必要，不以“浏览器零轮询”宣称系统不存在周期任务。
- 首期按受权 topic 粗失效，优先正确覆盖；精确资源提示只有能证明覆盖完整时才能采用。
- 有界连接授权使后端回滚可等待存量能力失效；正常轮换比较版本，无变化不触发业务读取。回滚先撤销共享能力，再停止生产者，保留新增表和业务数据。

## 生效与验证边界

代码实现及本地恢复验证见[实现说明](../proposals/skybot-state-notification-pull.md)和[验收用例](../../quality/test-cases/console-state-notifications.md)。本决策不表示已经部署，也不证明正式环境负载、真实模型、IM 或完整权限业务验收通过。
