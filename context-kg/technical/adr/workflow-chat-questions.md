---
type: Architecture Decision
title: Fusion Bot 与 Workflow 执行及提问联动
description: 规定 Chat 与 Tasks 的同一 Task/WorkNode 导航、持久提问、执行代次校验、回答回执与紧凑展示合同。
tags: [workflow, fusion-bot, worknode, user-question, runtime]
status: stable
updated: 2026-09-26
sources:
  - resource: ../../../contracts/userquestion/v1/contract.go
    title: 问题状态与 TaskScope 共享合同
  - resource: ../../../contracts/proto/fusion/runner/v1/runner.proto
    title: Runner 问题投影、回答命令与更新事件
  - resource: ../../../components/agent-runner/internal/execution/state/questions.go
    title: 持久化与原执行尝试校验
  - resource: ../../../components/control-plane/internal/transport/httpapi/taskruntime/task_question.go
    title: Workspace 鉴权与回答 API
  - resource: ../../../components/console/web/src/components/task-user-questions.tsx
    title: 两个入口共用的问题状态与提交组件
---

# Fusion Bot 与 Workflow 执行及提问联动

## 归属与展示

Fusion Bot 只通过当前 Conversation 的 `task.create` proposal 的成功结果 `resourceKind=task`、`resourceId` 关联 Task，不从 Workspace 活跃任务中猜测来源。Chat 紧凑卡打开执行概览；进入 Tasks 可跟随当前执行，指定 WorkNode 使用既有 `stage` 查询参数定位，产品文案统一称 WorkNode。手动查看历史节点时不因其他节点推进而抢回选择。

普通结构化提问与审批是不同状态。问题可以在 Fusion Bot 或 Tasks 回答，两处使用相同服务端问题与查询键；答案保存后收起成问题胶囊，展开可查看原问题、答案及 WorkNode 入口。概览以待办、当前执行和整体进度为主，避免重复完整表单。设备范围沿用[Console 前端设计规范](console-frontend-design-system.md)。

## 问题权威与执行生命周期

Task 问题由 Runner SQLite `task_questions` 持久化。每条问题绑定 Workspace、Task、WorkNode、attempt、execution generation；Task 问题不伪造 Conversation/Turn，不复用会话的补发新 Turn 逻辑。

当前问题随完整执行投影传输，每个 Task 最多保留 64 个问题；累计问题 JSON 预算为 2 MiB 减 128 KiB 回执余量，超限明确拒绝，不截断历史。更长任务需要先引入分页与独立内容引用，再提高此上限。

ACP session 支持 HTTP MCP 时，Runner 注入本次 attempt 的环回 `fusion_ask_user__v2` 工具。工具不接受模型指定 Task 或用户身份，绑定由执行上下文提供；端点以独立随机令牌鉴权。adapter 不宣告 HTTP MCP 能力时保留既有执行，并发出能力不可用事件，不能宣称结构化问答已支持。

等待人工回答暂停本 WorkNode 的执行时间预算；其他不依赖它的分支继续执行。父任务取消仍向下传播。答案只返回原等待调用，不通过创建新 Task 或重启节点来模拟继续。

问题不设墙钟有效期。工具连接、节点停止、进程退出可能结束等待；此时记录 `interrupted`。Runner 重启清理不存在的等待，保留历史记录；不自动将旧问题投递给新 attempt。运行时归档包含问题历史，Control Plane 终态快照保留问题，Runner 释放后可只读查看。

## API、并发与真实回执

- `GET /api/v1/task/question-list`：Workspace/Task 范围读取；活跃 Runner 不可达返回失败，不伪造空列表。
- `POST /api/v1/task/question-respond`：携带问题 ID、expected revision、WorkNode、attempt、expected execution generation 与 `Idempotency-Key`。
- 认证主体由 Control Plane 注入，回答者写入 `answeredByUserId`。权限遵守现有 Task 的 Workspace 授权，不将浏览器提供的身份作为权威。
- 回答经正式 Runner gRPC `respond_question` 命令进入同一 SQLite 事务，校验问题版本、等待状态和运行代次。相同幂等意图可重试；同键不同内容、旧版本或失效执行返回冲突。
- `task.question.updated` 事件携带问题投影，Chat/Tasks 按问题 revision 合并；Task 终态或节点进度单调规则不能丢弃独立的问题更新。

协议新增 `QUESTION_UPDATED=11`；旧 Control Plane 会拒绝未知事件。后续部署须先升级支持该事件的 Control Plane，再启用新 Runner，不能仅替换 Runner 镜像。

`answered` 表示答案已保存；`waitState=returned` 与 `deliveryState=accepted` 表示原 Runner 等待调用已接收。它们不等同于后续节点完成，也不能作为 Agent 已成功完成后续动作的证明。待接收、中断或不确定状态必须如实显示，前端不自行标记“已恢复执行”。问题冲突后重读服务端状态并保留用户草稿。

节点是否等待只从当前 attempt/generation 且 `waitState=waiting` 的问题推导；答案已保存但未返回时显示“待接收”。旧代次、已取消或已中断的问题保留自身说明，不覆盖节点后续真实执行状态。异步列表返回时必须读取当时的最新缓存再按 revision 合并，防止提交前的旧查询把已回答覆盖回待回答。

## 验证边界

自动化测试覆盖真实 SQLite、Supervisor/DAG、gRPC 回答命令与 ACP 子进程/MCP 协议：并行节点继续、人工等待不消耗执行预算、原调用接收答案、停止后拒绝晚答、版本与代次冲突、幂等、重启和归档历史。Control Plane 另覆盖 Workspace 授权、可信回答者、错误区分、投影与归档读取。

前端 production build 配合模拟 API 验证 UI 与导航；该证据不等同真实登录账号、云端机器和外部模型 Provider 联调。codex/claude 的能力注入验证为 ACP 协议测试，是否可用仍取决于实际部署 adapter 的能力声明。本次实现未包含部署或真实 Provider 认证 E2E；具体执行结果记录于[任务计划与 Review](../../tasks/todo.md)。
