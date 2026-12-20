---
type: System Architecture
title: Fusion 系统架构与技术决策地图
description: 汇总 Control Plane、Runner、Sandbox Provider、Gateway 与持久化权威的当前模块归属和验证边界。
tags: [architecture, control-plane, agent-runner, sandbox, persistence]
status: stable
updated: 2026-11-27
sources:
  - resource: ../../components/control-plane/internal/bootstrap/application/main.go
    title: Control Plane 组合根
  - resource: ../../components/agent-runner/internal/bootstrap/workflow/main.go
    title: Workflow Runner 组合根
  - resource: ../../components/agent-runner/internal/bootstrap/development/main.go
    title: 开发环境组合根
  - resource: ../../scripts/check-component-boundaries.sh
    title: 组件与能力依赖门禁
---

# Fusion 系统架构与技术决策地图

## 当前组件与状态权威

| 组件 | 归属与当前实现 |
| --- | --- |
| Control Plane | `components/control-plane`；产品用例为 `bot`、`agents`、`knowledge`、`marketplace`；共享能力按 asset、sandbox、execution、identity、model、memory、connector、channel、observability 等明确归属 |
| Agent Runner | `components/agent-runner`；执行获授代次内的 Node/Attempt、原生 Agent Session 与事件；Cobra 命令、bootstrap、能力与 transport 分开 |
| Sandbox Provider | `components/sandbox/agent-sandbox` 内置 Kubernetes Go module 仅服务个人云电脑与群沙箱；Task Flow 与 Automations 统一走控制面标准 E2B 池（`libraries/e2bclient` + `internal/sandbox/e2bpool`）；拥有运行环境创建、观察、绑定与清理；环境 Ready 不代表业务完成 |
| Sandbox Gateway | `components/sandbox-gateway`；统一 Web/WebSocket、页面 Terminal 与 Runner gRPC 接入；当前协议范围不包含独立 SSH Gateway |
| Console | `components/console/web`；组合产品 API 和受控交互，不持有运行或授权的第二权威；桌面端验收遵循前端 ADR |
| Contracts | `contracts`；Proto 和版本化语义合同，跨组件不导入对方 internal；Automation 使用 `contracts/automation/v1`，共同 Run/Attempt 使用 `contracts/execution/run/v1` |
| Libraries | `libraries`；可独立复用的基础能力，不能反向依赖部署组件 |

Control Plane 通过 `bootstrap/application` 组装依赖；`cmd` 是进程入口，transport 是协议适配。完整模块树与数据库归属见 [Control Plane 能力分层](adr/control-plane-product-module-boundaries.md)，组件边界见 [Component-first Monorepo](adr/component-first-monorepo-architecture.md)。

## 三类调度与 Runner

- 何时产生运行：Bot/Agents 产品用例持有用户意图、触发、冻结和结果交付规则。
- 运行放在哪里：Control Plane execution/dispatch 与 sandbox 完成授权后的环境选择、连接、派发和失联核对。
- 哪个节点可以推进：Runner execution/engine 处理依赖、有界并发、取消和完成；Workflow 与 Automation 共享机制，保留各自恢复策略。

Runner `bootstrap/development` 组装项目目录、IDE、Conversation、原生会话、记忆与托管执行；`bootstrap/workflow` 组装 Workflow 或 Automation 执行服务。`execution/automation.Service` 拥有准入、取消、恢复和终态，HTTP transport 不再管理 journal。Conversation/成员执行和 Memory 的本地调用使用 typed 接口。

`agentsession` 拥有原生会话状态与审批；`agentconversation` 拥有持久 Conversation/Turn；`workdir/project` 拥有文件/Git/克隆；`ide/project` 拥有项目 IDE；`execution/managed` 拥有托管成员执行。详见 [Runner 能力边界与命名](adr/agent-runner-module-boundaries.md)。

## 持久化与恢复

- PostgreSQL 是 Control Plane 结构化业务状态的权威。产品投影消费 Runner 已确认事实，不独立推进第二套 Node 状态机。
- Runner 既有 SQLite journal 原子保存 Run/Attempt、事件、投影与恢复命令回执；Conversation、学习等各有自己的业务存储，不能因为都使用 SQLite 而合并权威。
- 执行代次、环境代次、写者 epoch 独立。取消受理、进程退出、持久终态和业务成功是不同事实；缺少退出证据的副作用保持 unknown，不自动重放。
- Git 保存源码事实；Runtime Snapshot、冻结需求和 Capability Blob 等大对象按各自合同进入对象存储。Knowledge 的授权/项目控制与其检索数据面分别由既有能力负责，详见 [知识架构](adr/single-organization-lightrag-runtime-and-model-operations.md)。
- 个人开发环境的 User 身份、PVC、恢复和凭据归属见 [持久化 ADR](adr/personal-development-environment-persistence.md)；执行模式见 [云 Sandbox 唯一执行模式](adr/cloud-sandbox-only-execution.md)。

## 命名与存量合同

现行产品为 Fusion Bot 和 Fusion Agents；不恢复旧助手产品域。Runner 当前模式、包、路由和环境变量使用 Automation。旧运行 ID、冻结摘要和原生会话绝对路径需要显式历史读取，不能为名称整齐创建空数据库、重分配 ID 或破坏恢复。

Control Plane 仍在用的历史客户端字段、URL 和 SQL 迁移记录是受迁移约束的数据合同，不是目标模块名。本次 Runner 升级须同步 Control Plane、Runner 与 Helm 配置，并显式复用原卷；不支持旧新运行协议混跑。见 [Runner 升级边界](adr/agent-runner-module-boundaries.md#当前命名与升级)。

## 进一步读取与证据

- [规划与执行状态边界](adr/control-plane-product-module-boundaries.md#共享执行内核的边界)
- [Workflow 生成可靠性](adr/fusion-workflow-generation-reliability.md)
- [Sandbox Provider](adr/sandbox-provider-plugin-architecture.md)
- [Gateway 当前接入](adr/sandbox-gateway-task-routing.md)
- [前端设计与桌面验收](adr/console-frontend-design-system.md)
- [Runner 本轮验证](../quality/agent-runner-refactor.md)
- [质量证据阶梯](../quality/current-slice-quality-strategy.md)

源码与本地门禁证明实现和检查状态；历史 OrbStack 部署、镜像就绪和模型调用记录不自动证明当前 checkout 已部署。运行环境和认证业务 E2E 须按具体交付另行验收。
