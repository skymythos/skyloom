---
type: Architecture Decision
title: Agent Runner 能力归属、运行生命周期与 Automation 命名
description: 定义 Runner 的 Cobra 入口、启动装配、类型化会话接口、Automation 执行应用层、唯一 journal 与存量升级边界。
tags: [architecture, agent-runner, automation, lifecycle, naming]
status: stable
updated: 2026-09-29
sources:
  - resource: ../../../components/agent-runner/internal/bootstrap/workflow/main.go
    title: Workflow 启动装配
  - resource: ../../../components/agent-runner/internal/bootstrap/development/main.go
    title: 开发环境启动装配
  - resource: ../../../components/agent-runner/internal/agentsession/manager.go
    title: 类型化原生会话用例
  - resource: ../../../components/agent-runner/internal/execution/automation/service.go
    title: Automation 执行应用层
  - resource: ../../../contracts/automation/v1/model.go
    title: Automation 版本化语义合同
  - resource: ../../../scripts/check-component-boundaries.sh
    title: 能力依赖与命名门禁
---

# Agent Runner 能力归属、运行生命周期与 Automation 命名

## 决策与范围

沿用 [Control Plane 能力分层](control-plane-product-module-boundaries.md)：规则、状态与资源有明确所有者；入口和传输层调用这些能力；组合根负责依赖选择与生命周期。用户于 2026-09-28 再次确认旧 `cowork` 术语已退出，不得因为现有目录名称而把它写回目标架构。

本次覆盖 `components/agent-runner`、共享 Automation 合同及直接调用它的 Control Plane/Helm 接线。没有新增 Go Module、部署单元、调度器或状态数据库。Control Plane 产品能力仍为 `agents`；Runner 的自动化执行模式为 `automation`；Bot 运行身份不等于 Marketplace Agent 资产或人类 User。

## 当前归属

| 所有者 | 职责与接口 |
| --- | --- |
| `cmd/*` | 进程入口与最终退出码 |
| `internal/command/*` | Cobra 命令树、参数解析、帮助、参数错误及用例调用 |
| `bootstrap/development` | 开发环境依赖装配、服务注册、启动与停止 |
| `bootstrap/workflow` | Workflow/Automation 运行模式、配置注入、监听和资源回收 |
| `bootstrap/servergroup` | 两个组合根共用的 HTTP listener 准入、失败传播、关闭与 Serve 回收 |
| `workdir/project` | 项目和会话工作目录、Git 克隆、进度、代理与目录策略 |
| `ide/project` | 项目 IDE 的启动、复用、扩展与进程生命周期；不合并 Attempt IDE 的不同规则 |
| `execution/managed` | 成员执行与托管执行用例、输入冻结、回执及学习集成 |
| `agentmemory` | 受身份与代次约束的记忆追加、幂等和读取；HTTP 与本地消费者共用用例 |
| `artifactinstall` | 制品安装及相应版本/路径校验 |
| `agentconversation` | Conversation/Turn SQLite 权威、请求幂等、项目绑定与事件 |
| `agentsession` | 原生会话 Run/Permission、会话锁、审批、事件与运行时所有权；`http.go` 只作协议映射 |
| `execution/automation` | 自动化运行 Start/Get/Cancel/Recover、worker、fence、恢复回执和终态落盘 |
| `transport/automation` | Bearer 校验、请求解码、错误到 HTTP 状态映射、Agent Session 外部流转发 |
| `execution/supervisor` | Workflow 任务协调；`eventStream` 管理已提交事件的内存投影、订阅与关闭 |
| `execution/engine` | 两类执行入口共享的依赖推进、有界并发、取消与完成接收 |
| `execution/state` | 既有 `execution.db` 的 Run/Attempt、事件、投影和命令回执原子写入 |

分组不是建空 package 的要求。没有为迁移保留旧路径 type alias 或纯转发服务。`machineagent` 仍拥有本机运行宿主装配，`localcli` 仍适配具体 CLI 协议；两者不是同义能力。

## 调用与状态不变量

- 本地 Conversation 和成员执行直接调用 `agentsession.Manager.Run/Permission`，不再构造 HTTP 请求、调用本进程 `ServeHTTP` 并解析 NDJSON。身份和运行代次检查在 typed 用例入口执行；HTTP 适配不能成为这些不变量的唯一实现。
- Memory Append 直接调用同一用例，保留 Invocation ID 幂等。外部 HTTP Session 转发仍有真实的路由、凭据过滤和流响应职责，不能机械删除。
- `execution/automation.Service` 拥有准入、恢复代次、取消和持久化；transport 不再开数据库、扫描旧文件或决定重启恢复。输入与返回快照隔离，调用方修改 map/slice 不能改变运行中的计划。
- Workflow DAG 与 Automation 继续直接使用同一个 `engine.Run`。Workflow 的批次屏障和选择性恢复、Automation 的逐完成补位与显式恢复策略保持各自语义。
- 运行中取消先提交 `canceling`，worker 退出后再提交实际终态。落盘失败返回不可用，不能把内存完成伪装为可恢复完成；丢失退出证据时保持 unknown/no-replay。
- `Service.Close` 先阻断 Start/Recover，再取消并等待 worker，重试待提交终态，最后关闭 journal；并发关闭复用同一次结果。父 context 取消不能代替调用 Close。
- `ExecutionGeneration`、`RuntimeGeneration`、`WriterEpoch` 继续分别约束恢复代次、环境代次和写者。Run/Attempt/事件/产品投影事务不拆开。

## 当前命名与升级

| 表面 | 当前名称 |
| --- | --- |
| 语义合同 | `contracts/automation/v1`，新发布版本 `automation.fusion.io/v1alpha1` |
| 执行/传输包 | `internal/execution/automation`、`internal/transport/automation` |
| 命令模式 | `fusion-harness workflow --execution-engine=automation` |
| Runner 路由 | `/automation/healthz`、`/automation/runs`、`/automation/runs/{id}/recover`、`/automation/agent-sessions/*` |
| 环境变量 | `FUSION_AUTOMATION_*`；Control Plane 连接映射为 `FUSION_AUTOMATION_RUNNERS_JSON` |
| Helm 配置 | `automation.*`，Runner Service/Deployment 和新 PVC 使用 automation 名称 |
| 新运行身份 | `automation-<32位十六进制>` |

旧包、命令模式、Runner HTTP 路由和环境变量不提供兼容 alias；Control Plane、Runner、Helm 必须作为同一版本切换。部署前停止旧 Runner，迁移 Secret 键引用和配置，确认使用原持久卷。已有 PVC 通过 `automation.persistence.existingClaim` 显式挂载，不能因资源改名创建空卷替代历史。

存量数据不是新产品术语：

1. 已持久化 Run ID 不重分配，`MatchRunID` 同时识别历史 ID；旧值只在显式历史识别器与回归 fixture 中出现。
2. 已发布冻结版本必须按原 Schema 和原 Digest 验证。新 Freeze 只生成当前版本；`legacy_revision.go` 验证旧版本内容，不能通过改 Schema 绕过摘要，也不能批量重写存量摘要。
3. 原生会话保存绝对 HOME 与工作目录。`legacy_runtime.go` 为旧安装选择唯一存量目录，新安装使用 `<runtime-dir>/automation`。不移动或重写原生 CLI 内部文件；新旧目录同时存在或目录是符号链接时拒绝启动，避免另起一份空状态。
4. Control Plane 历史 SQL、对外产品 API 和序列化身份键中仍有历史名称。这些是本次 Runner 迁移之外的数据/客户端合同，不是目标模块或允许新增的命名。后续退出须有独立的消费者和存量迁移；本次未声称全仓历史字串清零。

## 生命周期修复

- `sessiongateway.PrepareClaude` 在同一所有权锁内先查重再创建 socket；重复或并发 Prepare 不再移除存活会话的 socket。
- `agentconversation.Open` 对已存在数据库先只读核对 owner，再执行迁移；错误 owner 不得建表或创建 WAL。
- Workflow 服务先绑定全部端口。任一端口或 Serve 失败关闭整个服务组，并以错误传播到命令退出码；Web 端口冲突不再被误报为正常取消。
- Supervisor 事件流拥有订阅集合、序列和关闭，持久事件仍先由 `state.Store` 提交。提交后在同一锁内发布任务快照与全部事件投影，终态订阅不会提前关闭而漏掉最后事件；观测回调在锁外执行。其余进程/运行时资源保持原有所有权，不宣称此次已经拆完所有 Manager 职责。

## 防回归与证据

依赖门禁禁止 Runner 能力反向导入 command/bootstrap/transport、公共 engine 依赖具体执行适配器、Automation transport 持有 journal，以及执行应用层使用 HTTP。生产 Runner 的旧术语仅允许出现在明确 `legacy_*.go` 升级读取文件。Cobra、标准 flag、内部进程退出约束继续生效。违规 fixture 同时验证 rg 与 grep 回退会非零退出。

命令构造和 `--help` 不初始化运行目录；新增及触达的 Go CLI 统一 Cobra。验收包含 typed 身份/代次/审批/重放、取消与恢复幂等、持久化失败、并发 Close、旧冻结版本与目录定位、owner 与 socket 回归。

最终命令结果和未验证范围见 [Runner 重构验证记录](../../quality/agent-runner-refactor.md)。代码实现、测试、部署和真实业务 E2E 分开记录，不把历史部署验收当成本轮证据。

## 纠正规则

复用旧模块前先核对已确认的产品术语和 ADR；旧路径存在只证明迁移输入，不证明它应保留为目标架构。持久合同的历史读取要显式隔离，不能反过来让业务包继续使用过期术语。验证以当前包/import/config/route 扫描及存量回归共同完成。
