---
type: Architecture Decision
title: 平台 Bot 命令复用 Automation 事件
description: 固定平台 Bot 为唯一 IM 命令来源，复用事件准入与 Bot 持久回执，按发言者权限执行流程。
tags: [automation, connector, im, lark, commands]
status: stable
updated: 2026-11-03
sources:
  - resource: ../../../components/control-plane/internal/bootstrap/application/platform_bot_events.go
    title: 平台消息配置派生事件来源
  - resource: ../../../components/control-plane/internal/agents/platform_commands.go
    title: 命令入站、发布事务与身份校验
  - resource: ../../../components/control-plane/internal/bootstrap/application/lark_platform_automation.go
    title: 持久命令执行与运行回执
  - resource: ../../../components/console/web/src/pages/fusion-agents/event-trigger-fields.tsx
    title: Connector 事件配置
---

# 平台 Bot 命令复用 Automation 事件

## 背景

用户要求以 `/automation <子命令> <用户内容>` 触发已发布 Flow，并明确只允许平台 Bot。平台 Bot 的长连接由组织消息配置驱动；角色 Bot 绑定、个人资料授权和外发通知连接分别管理，不能按同一 provider 名称混作命令来源。

## 决策

- 从实际平台消息配置派生稳定来源，身份覆盖组织、provider、租户、应用和 API 区域；凭据轮换不换来源。Console 在“何时运行 → Connector 事件”显示 Lark IM，仅配置子命令，不展示固定事件类型或参数映射，沿用原接入设置管理凭据。
- 复用平台 Bot 持久收件箱。群中显式 @ 的命令在共享聊天执行前分流；仅拆出子命令，正文保留内部空白、换行、引号和反斜杠。先保存冻结请求，再由已有操作任务写入事件。
- 命令正文冻结到 Run，派发和恢复都携带同一正文；Agent 模板渲染完成后原样追加到每个节点的任务 Prompt，不改写已发布定义和摘要。正文进入执行请求的幂等摘要；列表和仪表盘不返回正文。旧版有效参数映射保留兼容，新配置无需映射或模板占位符。
- 内部使用固定命令事件类型、精确 subject 和现有事件队列。工作区、来源和发言者身份均由可信入口决定，外部 HTTP 不接受执行身份，也不能占用平台来源。该来源不需要 Webhook 签名密钥。
- 每个工作区、实际平台来源和子命令只有一个启用订阅。子命令占用与发布修订在同一 PostgreSQL 事务完成，唯一索引裁决并发冲突；失败不留下已发布修订。
- 平台命令 Flow 按请求者执行，运行的创建者和执行者一致；从 Console 或 API 显式运行这种 Flow 也使用请求者。其它流程保留既有发布主体语义。准入、运行授权、下载和恢复均复核实际执行者的当前权限及冻结计划。
- 回执复用 Bot 的持久轮询与发件箱，关联事件和 Run，冻结原聊天与话题。投递失败不重建 Run；换应用、停用或撤权后不投递旧回执。Flow 的固定结果去向和外发通知继续各自工作流。

## 取舍与验证

不新增事件总线、监听进程、Bot 凭据副本或角色 Bot 接入。代价是平台命令需要在既有 Bot 操作和事件准入之间携带冻结请求，并区分这种流程的执行身份。

PostgreSQL 竞态回归覆盖重复消息、同键冲突、并发发布回滚、发言者撤权、应用切换与任务重载。真实 Flow 编辑页组件的生产构建已在隔离数据下检查三档桌面布局、命令保存和键盘操作。真实 Lark 收发、真实模型执行和部署仍未验证。
