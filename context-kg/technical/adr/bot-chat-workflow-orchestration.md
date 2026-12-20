---
type: Architecture Decision
title: AgentBot Chat 与 Workflow 规划执行联动
description: Chat 负责交付意图与计划确认，已有 Workflow Task 负责受治理的规划执行，并通过持久提案回执关联当前会话。
tags: [agentbot, chat, workflow, planning, authorization]
status: stable
updated: 2026-11-04
sources:
  - resource: intelligent-flow-planning-granularity.md
    title: 既有 Flow 规划与 WorkNode 粒度合同
  - resource: console-frontend-design-system.md
    title: 现有 AgentBot 工作台与共享前端原语
---

# AgentBot Chat 与 Workflow 规划执行联动

本文使用现行 AgentBot Chat 术语。2026-09-18 的原始决策称该入口为 Cowork Chat，产品入口已调整，冻结的提案与 Task 身份不因术语变化而重建。Runner 的执行模块归属见 [Agent Runner 模块归属](/technical/adr/agent-runner-module-boundaries.md)。

## 已确认的产品合同

2026-09-18 用户确认：复杂开发任务从 AgentBot Chat 进入 Workflow 规划与编排；右侧“协作 / 文件”旁增加“Workflow”，展示当前会话关联任务。

`workMode` 与 `actionMode` 独立。规划模式先展示计划，用户明确开始实施后才启动任务；普通执行模式自动规划，启动遵循全自动、智能审批或逐项确认的有效权限策略。全自动不覆盖规划模式，也不越过 Workspace 上限、IAM、组织状态及模型使用约束。

无需把每个普通对话或局部修复强制变成 DAG。需要独立交付、并行、恢复或治理边界时采用 Workflow；节点粒度遵守已有可独立验收交付合同。

Workflow 统一在平台管理的云 Sandbox 执行，不再询问本机或平台。省略执行目标时使用 `sandbox_pool`；旧本机提案拒绝启动，不自动迁移或重跑。模型由当前已授权配置解析，不让用户手填 gatewayId；云端默认目标不替代启动审批。权威边界见 [云 Sandbox 唯一执行模式](cloud-sandbox-only-execution.md)，实现见 [Workflow 提案准入](../../../components/control-plane/internal/bot/chat/workflow_proposal.go)。

## 复用边界

- Chat 原生 Agent 通过当前 Turn 的平台 MCP 工具准备计划或请求启动；不在浏览器解释模型文本并自行创建 Task。
- `ActionProposal` 持有会话、轮次、用户、Workspace 与任务创建载荷；`ActionResult` 持有可信 Task ID 和工作台链接。关联来自持久回执，不能从标题、文本链接或 Workspace 全量活跃任务推测。
- 复用 `TaskActionExecutor` 和 `TaskService.Create`，固定 `FlowID=intelligent`、`FlowVersion=auto` 进入自动 Planner（空 FlowID 会进入发布资产查找并失败）。模型不能填写身份、授权或自选幂等键覆盖服务端绑定；相同提案重试使用稳定任务创建键。
- Task 仍使用已有 Planner：Analyze → Retrieve/Evaluate → Reuse/Generate → 验证并冻结。Chat 计划预览不是冻结 DAG，也不自动发布为 Flow 资产。
- 用户在 Chat 继续询问时，工具读取关联任务的真实状态；不以模型自述、工具提交成功或 Task 已创建作为任务完成证据。

## 状态与失败

待确认提案不启动 Workflow；启动失败保留提案与稳定重试入口。已创建任务继续由 Task 生命周期负责运行、失败、取消和恢复，不能因为 Chat 本轮结束而将后台 Workflow 标记完成或取消。

平台工具逐次校验当前 Principal、会话/轮次绑定、有效权限和执行租约。规划模式的原生工具不能自批提案；右侧明确“开始实施”是用户对该计划的执行授权。修改后的计划必须产生新的可审阅内容，不能重写已批准载荷。

## 前端

Chat 右侧使用现有 Radix Tabs 与 Tailwind v4，展示当前会话的待启动计划、启动结果、真实任务状态和 WorkNode 进度，并链接已有 Workflow 工作台。加载、有效空列表、查询失败与任务尚未可读分别表达。跨会话或 Workspace 切换不保留旧会话任务投影。

当前前端门禁只覆盖桌面浏览器：1024、1440、1920px 验证核心操作可达，长文本在面板内换行或滚动；超宽布局追加 2300px。历史 390/768px 测试结果属于当时的验证记录，不再是当前验收要求。

## 验证边界

实现入口为 `components/control-plane/internal/bot/chat/workflow_proposal.go`，经同目录 `development_capabilities.go` 装配进原生 Agent 的平台 MCP；`internal/bootstrap/application` 配置受治理任务执行器，Console `chat-workflow-panel.tsx` 展示会话提案和 Task 快照。

后端相关包回归、Workflow 定向 race 检查、Go vet、95 项前端组件合同/Chat/布局测试、TypeScript 与 production build 通过。真实浏览器使用受控 API 数据对最终 production build 验证四档视口、计划 Markdown、键盘页签/焦点、503 后幂等重试、状态刷新、工作台跳转和空会话隔离；页面错误为 0。

跨模块回归把 prepare_workflow 的实际载荷交给真实 Task Manager，验证抵达 Flow 输入校验边界；没有创建真实 Kubernetes Task、调用真实模型或执行真实 Git 交付。因此不将该检查或受控浏览器数据声称为真实模型业务 E2E。未提交、推送或部署。

## 个人开发机实际入口（2026-09-18）

本地 Conversation Repository 不经过旧 runDevelopmentSession 的工具装配。个人 Chat 必须在 LocalCapabilities 中，使用已接受 Turn 的冻结用户、Workspace、会话、模型与 workMode 解析同一 WorkflowProposalTools，并加入平台 MCP 和当前轮提示。仅补 developmentToolProfile 不足以让实际 CLI 获得工具。Design Session 沿用独立工具边界；Agent Orch 服务身份的工具白名单不随个人 Chat 能力扩大。

现行装配见 [本地能力装配](../../../components/control-plane/internal/bot/chat/local_native.go)。原任务 Review 已转为本地工作资产，不再作为知识库入链。
