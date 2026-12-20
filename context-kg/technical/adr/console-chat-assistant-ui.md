---
type: Architecture Decision
title: Console Chat 统一采用 assistant-ui 呈现与交互原语
description: 统一四类正式 Chat 的消息上下文和输入提交，保留 Fusion 后台、队列、权限和领域组件的权威。
tags: [console, chat, assistant-ui, external-store]
status: stable
updated: 2026-10-24
sources:
  - id: runtime-implementation
    resource: ../../../components/console/web/src/components/assistant-ui/assistant-thread.tsx
    title: 受控消息 Runtime 与稳定消息上下文
  - id: composer-implementation
    resource: ../../../components/console/web/src/components/assistant-ui/assistant-composer.tsx
    title: 宿主草稿与库 Composer 的发送适配
  - id: external-store
    resource: https://www.assistant-ui.com/docs/runtimes/custom/external-store
    title: assistant-ui 外部状态适配
---

# 决策

2026-10-24，用户在[可行性评估](../research/assistant-ui-chat-unification-feasibility.md)后确认所有 Console Chat 接入 assistant-ui。采用锁定版本的开源 React 包与 `ExternalStoreRuntime`，由库驱动消息迭代/上下文和 Composer 提交；主 Chat（含全局助手、项目 Thread 和员工上下文）、Task Session、临时 Sidecar、GroupChat 均使用这套原语。

Fusion 继续拥有 API/SSE、持久 Message/Turn、队列 CAS、审批、权限和执行恢复。群聊当前仍只同步展示；接入消息原语不增加发言或执行权限。不引入 Assistant Cloud、LocalRuntime 会话存储或新的后台协议。

# 适配选择与后果

- 消息 Runtime 是只读投影，保留稳定 ID 和原领域对象，明确禁止相邻消息合并。普通列表由库迭代；Task 的可见行由原虚拟列表挂载，再按稳定 ID 绑定库上下文。工具、提问、计划、Workflow 和交付沿用领域 renderer，不伪造客户端可执行工具。
- Thread 正式聊天与独立详情的只读历史共用消息投影；独立详情不增加输入或发送权限。顶部工具通过 React Portal 保留聊天 Runtime 上下文，工具显隐和信息视图不进入会话 scope，避免重挂载消息与草稿。
- Composer 使用独立的最小 Runtime 接收受控草稿并派发宿主发送命令。这样后台排队期间仍可输入/提交，由服务器接纳队列，而不把库的 `isRunning` 或本地队列当成发送权威。库清理内部 composer 不回写宿主草稿；防重复只覆盖调用期间，失败后原文可重试。
- Runtime 按会话和领域作用域隔离；首次发送受理后，后续草稿迁移到正式会话。Task 进一步包含 Attempt 与执行/运行时代次；群聊包含 Topic、generation 和 audience。
- 保留现有富输入、语义令牌、Radix 控件、Streamdown、消息导航和必要虚拟化。共享表单在正式入口采用库 Composer；旧表单分支仅供已有预览/独立组合使用。UI 组件统一不要求业务生命周期相同。
- 版本固定为 `@assistant-ui/react@0.15.31`。虚拟行所需的不稳定 API 集中隔离，升级必须验证流式更新不重挂载、原文重试、作用域和真实组合；不能仅凭类型通过升级。

代价是新增依赖和领域投影；现有特殊交互仍需维护。本轮不声称性能、代码量或长期工时已有改善。

# 未采用方案与验收范围

继续仅扩展自有组件可以避免适配成本，但不满足用户此次统一采用 assistant-ui 的决定。整体迁移后台到 LocalRuntime、AssistantTransport 或 Cloud 会改变状态权威，缺少本次产品需求，故不采用。

实现和测试证据记录在[任务 Review](../../tasks/todo.md)。本地组件/浏览器测试只证明客户端合同；真实模型、跨 Web/IM 业务与部署分别验收，不能从 UI 接入推断。
