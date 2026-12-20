---
type: Architecture Decision
title: ACP Stage Agent Runtime 与 Runner 持久执行态
description: 冻结 ACP Runtime、模型协议与 SQLite Runner 恢复合同。
tags:
- architecture
- acp
- agent-runtime
- model-protocol
- runner
- sqlite
- stage
status: stable
links:
- architecture-overview
- sandbox-local-dag-runtime
- sandbox-direct-egress-boundary
- current-slice-quality-strategy
updated: 2026-09-29
evidence_count: 29
---

# ACP Stage Agent Runtime 与 Runner 持久执行态

> 部署路径已切换至 [Kubernetes Helm 三环境部署](kubernetes-helm-environments.md)。本文中 `deploy/kubernetes` 的固定版本与回归入口是形成该决策时的历史证据，不能作为当前安装命令。

## 状态

已接受并完成 Phase 1、Phase 2。本文取代 [Sandbox 内 DAG 与 Stage 运行时](/technical/adr/sandbox-local-dag-runtime.md) 中 OpenCode 作为唯一第一方运行时、每 Task OpenCode Server，以及 Runner 尚无 SQLite 恢复的旧实现描述；该旧文仍保留更广的 Sandbox、Artifact 和安全边界。

Phase 3（完整交互审批/提问产品化）和 Phase 4（远程 Runtime、动态插件市场或跨 Sandbox 恢复）不在本次范围。

## 决策

Control Plane 继续负责把 Workflow 编译为不可变 Executable DAG。每个 `ExecutableStage` 必须冻结完整 `ModelLock`、`AgentRuntimeLock` 和 `max_attempts`；Runner 只校验并执行这些锁，不在运行时重新选择模型、Provider 或 Agent CLI。

第一方运行时统一走 Agent Client Protocol（ACP）。唯一的共享 Runtime Catalog 同时供 Console、Workflow 编译器与 Runner 使用，固定兼容矩阵为：

| runtime | adapter package / ACP version | 关联 Agent 实现 | 模型协议 | transport |
|---|---|---|---|---|
| `codex` | `@agentclientprotocol/codex-acp@1.2.0` / v1 | `Codex CLI 0.147.0` | `openai-responses` | stdio JSON-RPC |
| `claude` | `@agentclientprotocol/claude-agent-acp@0.84.0` / v1 | `Claude Agent SDK 0.3.284` | `anthropic-messages` | stdio JSON-RPC |

这里分别展示 ACP adapter 版本、平台 ACP protocol 版本和 adapter 实际捆绑的 Agent 实现版本；Claude adapter 当前可验证的是 Claude Agent SDK 版本，不把它伪装成一个未安装、无法证明的独立 Claude Code CLI 版本。镜像构建会断言两个传递依赖的精确版本，阻止 npm 解析漂移后目录仍显示旧数据。

## Plan 与 Ask User 能力边界（2026-09-09）

ACP 定义消息不等于所有 CLI 都发送或所有客户端都渲染。兼容性分别由 Agent adapter 的实际消息、Client 的实现以及双方协议版本决定；Runtime Catalog 的协议版本匹配不能证明 Plan 或 Ask User 支持。

- Agent Workflow 本轮只增强 Plan 展示。`session/update: plan` 是完整快照，新的 entries 整体替换同一 WorkNode、Attempt、Session 的旧计划；空数组清空。没有 Plan 时仍按原执行链运行，不要求计划、不增加计划审批。
- `initialize` 没有用于确认 Agent 一定发送 Plan 的标准能力位；不能伪造 `supportsPlan`，也不能把普通文本或内部 Todo 自动当作结构化 ACP Plan。
- `elicitation/create` 与 `session/request_permission` 语义独立。只有 Client 实现并声明的 form/url 模式才可接收；未实现的模式不声明，不能以权限选项替代普通问题。
- 当前 Workflow Runner 未声明 elicitation，不在本轮增加 Ask User；当前 AgentBot 的模型链路是 Eino / OpenAI Responses，不能声称已有 ACP initialize。用户已确认保留原生运行时，详见 [AgentBot 原生 Plan 与 Ask User](/technical/adr/workspace-agent-chat-orchestration-and-memory.md)。

依据：[ACP Plan](https://agentclientprotocol.com/protocol/v1/agent-plan)、[ACP Elicitation](https://agentclientprotocol.com/protocol/v1/elicitation)。本节描述客户端约束，不是对各 CLI 版本的兼容性认证。

## Gateway、Model 与 Stage 兼容链

协议归属于具体逻辑 Model，管理员只在 Model 上声明实际协议。Gateway 只维护稳定 ID、显示名、默认 Base URL 与模型目录，不再提供独立的 Endpoint protocol 配置。兼容 API/存储中的 `Gateway.protocols` 暂时保留，但 Registry 保存时忽略客户端汇总值，并始终根据全部 `Model.protocol` 去重排序生成；它是只读派生摘要，不能成为第二权威。旧 Model 缺少协议时，仅在 Provider 明确为 `openai` / `anthropic` 时迁移推断，未知 Provider 不猜测。

同一个 Gateway 提供默认 Base URL，每个 Model 可在同一凭据需要不同协议入口时声明 Base URL override；留空即继承 Gateway 默认地址。因此 DeepSeek 的 Responses 与官方 Anthropic-compatible 入口既可按凭据边界拆成两个 Gateway，也可在同一凭据下用 Model override 指向 `https://api.deepseek.com/anthropic`。无论目录如何组织，Claude Runtime 冻结的实际协议必须为 `anthropic-messages`；Control Plane、Runner、Gateway 或 wrapper 都不得手工转换协议，也不得因为 `providerId=deepseek` 再推断协议。

Stage Draft 必须从 Runtime Catalog 选择 `agentRuntime`。模型引用使用 `gatewayId/logicalName`，或使用 `task-default` 表示继承 Task 冻结模型。Console 按 Runtime 的 `modelProtocols` 过滤模型；RPC 保存再次验证模型存在与协议兼容；任务冻结以用户实际凭据解析出的 Model protocol 做最终校验，并把 protocol、ACP adapter version 和 ACP protocol version 一起写入不可变执行合同。显式 Stage 模型不是第二份 Secret，而是对 Task 级模型的约束；当前一个 Task Sandbox 仍只有一份模型凭据，约束不匹配时 Preflight/编译失败。

`AgentExecutionManifest.spec.flow.stages[].agent.model.protocol` 是执行合同的显式字段。Control Plane 从已解析 Model 冻结它，Agent Runner 原样传给 `ModelSelection`；只有读取缺失该字段的旧 Manifest 时，才保留按 `openai` / `anthropic` Provider 的兼容推断。Runner 不能从 Provider 名称覆盖一个已冻结且合法的 protocol，否则 DeepSeek Anthropic Endpoint 会被误判为 `openai-responses` 并错误拒绝 Claude Runtime。

旧的已发布 Stage Release 没有 `agentRuntime` 时保持不可变；从旧版本创建 Draft 时 Console 要求选择当前目录项，执行旧 Release 时编译器按实际模型协议从共享 Catalog 选择唯一默认 Runtime，不再默认写死 Codex。

每个 Stage Attempt 启动一个独立 adapter 进程，执行 `initialize → authenticate(gateway) → session/new → session/set_config_option（当 adapter 暴露 model option 时）→ session/prompt`。取消走 `session/cancel`。ACP update 被归一化为平台 Event；权限请求经过 Stage 策略判断。模型选择必须与冻结锁完全一致：adapter 暴露模型选项时 Runner 设置并验证返回值；否则使用运行前冻结的非敏感原生模型配置。

ACP `end_turn` 只表示协议调用结束，不单独等于 Stage 成功。Runner 对 `codex-acp@1.2.0` 显式协商 typed `sessionFailure` 能力，并在读取 `result.md`、`artifacts.json` 或执行 Unit Gate 前解析 `_meta.jetbrains.air.sessionFailure`；`phase=active` 时直接以安全 category/message 结束 Attempt，产生 `session.turn.failed`，不得继续发出 `session.completed`。未返回该扩展的 Adapter 保持标准 ACP 行为；Stage 成功仍以 Agent 调用无错误且声明产物通过冻结校验共同成立。

Codex 与 Claude 的自动执行使用 Task 私有 `HOME`，Sandbox Terminal 与 code-server 使用 Sandbox 用户主目录。Runner 在两类 CLI 启动前都从冻结的 Model 与 Pod 注入变量物化原生配置：Responses 协议生成 Codex `config.toml`，固定 `model_provider`、`base_url`、`wire_api=responses` 并用 `env_key` 引用 `FUSION_LLM_GATEWAY_API_KEY`；Anthropic Messages 协议生成 Claude `settings.json`，固定 Base URL、模型和非必要外联开关，并用 `apiKeyHelper` 从同一环境变量读取 Key。配置文件权限为 `0600`，不保存明文 Key，也不依赖个人 OAuth/登录态。

ACP 仍在 `initialize` 中声明 `auth._meta.gateway=true`；Codex adapter 通过 `authenticate` 接收冻结 Gateway，Claude adapter 因其版本会覆盖兼容 Provider Token 而继续使用原生认证路径。TaskSpec、事件、Artifact 与日志都不得包含 Secret。自动 ACP、官方 IDE Extension 和 Terminal 中直接执行的 CLI 必须消费同一个 Task Gateway/Key，不允许只修自动执行而让人工入口退回登录页。

Task Sandbox 以已注入的冻结 Gateway 地址和 Key 直接发起模型出站连接；`authenticate(gateway)` 表示配置/凭据合同，不能解释为 Control Plane 必须代理模型字节。模型、协议、凭据 revision、平台工具授权和入站访问继续冻结并受治理；网络范围以 [Sandbox 模型与 Git 直接出站边界](/technical/adr/sandbox-direct-egress-boundary.md) 为准。

## Runner 状态与重启语义

每个 Task Runtime 根目录只有一个 `execution.db`，启用 WAL、FULL synchronous、foreign keys 和 busy timeout。它包含：

- `executions`：DAG/Stage/Attempt 快照和下一个事件序号；
- `event_outbox`：按单调序号持久化的 Runner 事件；
- `command_inbox`：以 command id 保存请求、处理中状态和终态响应，实现 gRPC 命令幂等。

快照与新事件在同一事务写入。Runner 重启后恢复快照、事件窗口和已完成命令结果。进程中断时无法安全 resume 的原生 ACP Session 不被静默重放，而是确定性 fence 为失败，记录 `runtime.process.recovered` 与 `task.failed`；普通 Stage 失败仍由冻结的 `max_attempts` 驱动 DAG 内重试。

整个 Sandbox 消失仍视为 Task 失败；本决策不引入跨 Sandbox 的分布式恢复。

### 仓库必须按分支拉取（2026-09-29）

用户确认的硬约束：Task 代码以用户选定的 `BaseBranch` 为拉取入口，按远端 `refs/heads/<branch>` fetch，并检出同名本地分支、建立 origin tracking。禁止用 SHA 替代分支拉取、默认 detached HEAD，或在分支缺失时回退到 `HEAD`。本节覆盖此前允许 detached `FETCH_HEAD` 的约定。

`RepositoryPlan` 同时保存 `BaseBranch` 与 `BaseRevision`，Control Plane、Provider v1 和 Kubernetes workload 必须分开传递，不能把 SHA 填进 branch 字段。SHA 记录规划时解析出的基线；拉取分支后核验其提交是否匹配。若分支已前进或不存在，初始化明确失败，重新冻结由正常任务创建流程完成，不静默抓取旧 SHA 或采用新代码。

WorkNode 继续在命名的 Attempt 分支上执行，成功后推进 `fusion/<task-id>`。主仓库保持基线分支，不随 WorkNode 推进。因此发布时从任务分支解析最终提交，与冻结基线核验差异及 `FinalRevision`，推送同一个已校验提交到任务远端分支；不能拿主仓库 `HEAD` 代表最终成果。PR/MR 的目标仍为用户选择的 `BaseBranch`。

适用实现：Kubernetes/Agent Sandbox、OpenSandbox、CubeSandbox 和 native machine 的新建任务初始化。已运行 Pod 不自动改写。历史冻结规格若缺分支字段，不能猜测或静默改变 SpecDigest；未完成创建的重试会明确失败，旧规格迁移需另行处理。旧 detached Sandbox 的恢复也不能通过 HEAD 回退伪造分支。

本地验证包含真实 Git 的具名分支检出、含斜杠分支、分支缺失、tag 不能替代分支、基线漂移，以及主仓库停留基线而任务分支有成果时的本地 bare push 与模拟 PR API。该证据不代表真实远端 Provider 验收或部署完成。

## 结果

- Workflow 层只依赖共享 Catalog 生成的 Agent Runtime 锁，不依赖某个 CLI 的私有 API，也不维护第二份版本常量。
- Model、Stage 保存与任务冻结形成分层协议校验；Gateway 协议摘要由 Model 派生，消除重复配置和相互矛盾状态。
- Codex CLI 与 Claude Code 可作为逐 Stage、可审计、可固定版本的运行时互换。
- 命令结果和事件序号跨 Runner 进程重启保持幂等与单调。
- 原生 Session 的进程级 resume 暂不承诺，避免把不确定的重复执行伪装成恢复成功。

## OrbStack 本地验收

以下 2026-08-14 的未授权出口 smoke 是当时代理式网络策略的历史验收，不能覆盖或限制 2026-09-12 已确认的直接出站合同。

2026-08-14 在 OrbStack Docker 内建立 Kind 集群，安装 Agent Sandbox `v0.5.4`、gVisor `release-20260803.0` 和 `RuntimeClass/gvisor`。最终镜像完成 Control Plane rollout 与 `/healthz`，真实 Sandbox CR 生成的 Pod Ready；NetworkPolicy smoke 同时证明 Sandbox 可访问受信 Control Plane、无法访问未授权外部出口。

同一最终 Runner 镜像使用真实 `codex-acp@1.2.0` 连接本地受控 OpenAI Responses 模拟网关。两个 Attempt 均向 `/responses` 发送 `mock-deepseek` 流式请求，授权 Header 存在且非慢路径；由于测试故意不生成 `result.md`，DAG 按冻结的 `max_attempts=2` 进入预期失败。随后重启 Runner，以同一 `execution.db`、冻结摘要和幂等键回读相同 Task、generation、Attempt 与终态，没有重复模型请求。

2026-08-15 又以独立 `deepseek-anthropic` Gateway、官方 `/anthropic` Endpoint、`providerId=deepseek` 和冻结的 `anthropic-messages` 启动真实 Claude ACP Task。Chrome 中实际执行 Stop、排队 Follow-up、BTW 中断发送；Stage 1/1 完成，产物记录 `HUMAN_BTW_CLAUDE_OK`、直连且无协议转换，并以 `CLAUDE_DEEPSEEK_BTW_OK` 结束。该结果补足此前只有 Claude gateway 握手、没有 Anthropic 推理 E2E 的边界。

## 证据

- 运行时目录：`contracts/runner/v1/agent_runtime_catalog.go`；冻结合同：`contracts/execution/manifest/v1alpha1/model.go`、`components/control-plane/internal/bot/task/orchestration/runner_v1.go`、`components/agent-runner/internal/contract/start.go`。
- Gateway 与 Stage：`components/control-plane/internal/llm/gateway`、`components/control-plane/internal/workflow/stage`、`components/console/web/src/pages/llm-gateway-settings-page.tsx`、`components/console/web/src/pages/worknodes-page.tsx`。
- ACP 与原生配置：`components/agent-runner/internal/driver/acp/driver.go`、`components/agent-runner/internal/driver/acp/driver_test.go`、`components/agent-runner/internal/execution/runtime/acp.go`、`components/agent-runner/internal/execution/runtime/native_config.go`、`components/agent-runner/cmd/runner-controller/main.go`。
- 持久态与 worktree：`components/agent-runner/internal/execution/state`、`components/agent-runner/internal/execution/supervisor`、`components/agent-runner/internal/transport/grpc`、`components/agent-runner/internal/workdir/git_worktree.go`、`components/agent-runner/internal/workdir/git_worktree_test.go`。
- 部署固定版本：`Dockerfile`、`components/sandbox/internal/kubernetes/adapter.go`、`deploy/kubernetes/deploy-local.sh`。
- 回归入口：`make verify`、关键 Runner 包 race test、`deploy/kubernetes/deploy-local.sh` 及上述包内测试。

## 相关页面

- [Fusion 系统架构与技术决策地图](/technical/architecture-overview.md)
- [Sandbox 内 DAG 与 Stage 运行时](/technical/adr/sandbox-local-dag-runtime.md)
- [当前纵向切片质量策略与验证边界](/quality/current-slice-quality-strategy.md)
