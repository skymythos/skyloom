---
type: Architecture Decision
title: Sandbox 内 DAG 与 Stage 运行时
description: 保留首版 Sandbox DAG、Artifact 与安全执行边界，并标记已替代的运行时部分。
tags:
- architecture
- sandbox
- dag
- agent
- artifact
status: stable
links:
- agent-execution-manifest-yaml
- agent-generated-flow-lifecycle
- architecture-overview
- product-strategy-and-domain-model
- knowledge-save-and-chat-capture
- current-slice-quality-strategy
- sandbox-provider-plugin-architecture
- sandbox-direct-egress-boundary
- system-skill-source-and-sandbox-injection
- todo
- lessons
updated: 2026-09-12
evidence_count: 42
---

# Sandbox 内 DAG 与 Stage 运行时

> 2026-08-14 更新：本文中的 OpenCode 单运行时、每 Task OpenCode Server和“Runner 尚无 SQLite 恢复”属于历史实现记录，已由 [ACP Stage Agent Runtime 与 Runner 持久执行态](/technical/adr/acp-stage-agent-runtime-and-runner-state.md) 的逐 Stage ACP adapter、Codex/Claude 固定兼容矩阵与 `execution.db` 决策取代。本文其余 Sandbox、Artifact、安全和跨 Sandbox 恢复边界继续有效。

## 状态

已接受，作为首版实现边界。本文覆盖早期规划中“控制面持久化节点级 DAG、跨 Sandbox 恢复、独立 Command Stage”等建议。

### 2026-08-29：动态智能编排合同（控制面已实现）

产品正式术语为 **WorkNode**；历史代码、数据库、Proto、文件路径或执行日志中的 `Stage` 是同一个领域对象的兼容拼写，`Stage == WorkNode`，不建立转换层或第二种节点类型。除稳定兼容字段外，新的产品、API 与编排文档使用 WorkNode。

此后 Task 的控制面输入来自用户授权范围内的动态规划，而非固定阶段角色、固定 Catalog Agent、固定 Flow 或固定 Skill/MCP。模型仅可使用 `flow/worknode/skill/mcp` 各自的 `search/get` 只读工具；工具以可信 Principal 和 Workspace 过滤实时权限。查询时将 `latest` 解析为精确版本和 digest，Proposal 立即携带精确引用；Preflight 对相同用户和 Workspace 重新授权、校验与冻结，再创建 Sandbox。

控制面现已以 `planningasset.Discovery`、八工具 `RuntimeSession` 和 `flowplanner.RuntimeAgent` 实现该合同；旧确定性 Catalog Agent 与 Runner/Provisioner 的默认资产注入已删除。`Snapshot.AuthorizedAssets` 将查询会话实际返回的 `kind + name + version + digest` 纳入规范摘要，Capability Provisioner 在创建 Sandbox 前按同一 Principal 做精确摘要 CAS。Capability Registry 与 Marketplace Asset 的 PostgreSQL `kind + name` 全 Scope 唯一索引均已进入迁移；生产迁移前仍需确认历史数据不存在同 Kind 重名。

Planner 的最终 Proposal 必须通过 Runtime 协议层的严格 JSON Schema 生成，并由 Agent Bot gRPC 原样传递到 OpenAI Responses `text.format=json_schema`；提示词中的“只输出 JSON”不是输出合同。Schema 只开放模型负责的图编排字段：来源、解释、置信度、风险和核心 WorkNode；生成 Flow 不得虚构 Release 引用，Release Flow 必须携带查询会话返回的精确身份。模型不负责底层执行策略或运行配置，这些字段由已授权的 WorkNode 与控制面策略派生。严格结构化输出不能替代本地 `decodeProposal`、DAG、资产授权与 Preflight 校验，后者继续作为独立的失败关闭边界。

Flow 和 WorkNode 可以是 Task-scoped 生成结果；Skill 和 MCP 必须是已发布且经当前用户授权的 Release。缺失必需能力返回 `capability_gap`，Tool Loop 失败返回 `planning_failed`，均不得创建 Sandbox 或回退到源码内置资产。冻结后的 Task 保持锁定 Release，Tag 移动、Deprecated 或后续目录撤权不改变其可复现性；Yank 仅阻止新选择，紧急安全撤销另行治理。

本节是已确认的架构决策，不是对下方“当前实现进度”或既有固定默认 Provisioner 行为的完成声明。

### 当前实现进度（2026-08-10）

首个 Kubernetes Task-owned Runtime tracer bullet 已落地，但尚未等同于本文完整 Supervisor：

- 已固定并校验 OpenCode `1.18.15` Server 契约，实现 Session 创建、异步 Prompt、SSE、Abort、同 Session 强制介入与 WebSocket Event 映射；
- 已实现 GitWorktree Provider、Task `baseBranch` 到具体 Commit 的解析、`fusion/{task_id}` 交付分支、每 Attempt 独立的 `fusion-attempts/...` 分支与代码 WorkDir，以及结构化 Unit Gate 和 Artifact Contract；
- 已通过真实 OpenCode 单 Stage 冒烟生成声明产物与两个控制产物，并通过 Task 级冒烟实际完成 `Task → Git Sandbox → OpenCode 1.18.15 Server → native Session`；Session 只放行当前 Task Runtime 的外部目录访问；
- Runner 镜像已同时提供 Go 1.26、Node 24/OpenCode 与 Python 3.13，使 Go、Node 和 Python 仓库可以在 Sandbox 内执行原生验证；Python 从独立的官方 Alpine 构建阶段复制，运行期间不通过公网安装解释器；
- Runner 已把冻结 Task Context 引用与上游 Artifact 的路径、生产 Stage、摘要按 Invocation Input 顺序装配给下游 Session；Connector 对 PRD/Jira 正文的拉取尚未接入；
- 普通用户消息已按 idle 边界排队且不 Abort；显式强制介入可抢占当前 Turn，已排队普通消息保留到强制 Turn 之后；Stage 超时、控制面退出取消和待介入错误完成已有回归测试；
- 控制面已新增静态 Bootstrap Principal/RBAC 与持久 Gateway Registry；只有平台管理员能写 Gateway，普通成员只能读取可用逻辑模型。Registry 使用平台主密钥加密保存管理员提交的 API Key；Task 启动时冻结 Gateway revision 与 Provider/Model，并将 Key 复制到该 Task 私有 Kubernetes Secret，由 Sandbox Supervisor 组装 OpenCode 配置；
- `managed-opencode` 模式为每个 Task 启动独立受认证 OpenCode Server，并使用 Task 私有 XDG 目录；终态失败 Task 保留 Runtime 与主 Worktree 以支持 Stage Restart，Attempt worktree 仍在每次尝试后释放；Task Sandbox 销毁时统一关闭 Server 并释放仓库；
- OrbStack Kubernetes 模式由控制面为每个 Task 创建私有 Secret、裸 Pod 与 ClusterIP Service；initContainer 按冻结仓库 URL/branch 克隆真实代码，Pod 内 `runner-controller` 持有 DAG、Session、Artifact 和 OpenCode，控制面只代理 JSON-RPC/WebSocket/LLM。Task 路由写入 PVC，控制面重启可幂等恢复；Pod 消失后再重启控制面，Task 仍保持失败；
- Runner 到控制面的事件 Envelope 固定为有界元数据：消息正文超过 16 KiB 时，Supervisor 将完整 UTF-8 文本按 SHA-256 内容寻址保存在 Task 所属 Sandbox，只在事件中携带预览和不可变 ContentRef。控制面通过 Task-scoped RPC 每次最多读取 64 KiB，不复制正文到 PostgreSQL；256 KiB WebSocket 限额只是异常 Envelope 的协议防护，不再决定 Agent 输出可见性；
- 每个成功 Stage Attempt 都冻结自己的 Git Revision 到 `refs/fusion/snapshots/<task>/<stage>/<attempt>`；Worktree 和临时分支释放后，Runner 仍能按该 Revision 列出并分页读取代码。`artifacts.json`、`result.md` 与声明 Artifact 同时原子复制到 Agent `RuntimeDir` 权限之外的只读 Stage 快照；文件正文每页最多 64 KiB，代码使用 Git Object ID、产物使用 SHA-256 校验；
- Stage Snapshot Ref 是 Worktree 释放后的代码浏览权威，不能依赖 Attempt Worktree 长期存在。此能力上线前完成的旧 Task 可能只保留 `fusion/<task-id>` 最终任务分支而没有每 Stage Ref；最终分支只能作为显式标注的兼容视图，不能回填或推断各 Stage 当时的精确 Revision；
- 历史实现曾让 Gateway Key 仅存在于控制面，并以任务级 CONNECT 代理限制模型与 Git；该网络要求已由 [Sandbox 模型与 Git 直接出站边界](/technical/adr/sandbox-direct-egress-boundary.md) 取代。当前合同由 Control Plane 将冻结 Gateway 地址/API Key 与用户 Git 凭据仅在运行期注入，Task Pod 主动直连模型与 Git 目标；Secret 不进入镜像、仓库、TaskSpec、日志或事件；
- 当前 Runner 未实现 SQLite 进程恢复，因此 Pod 使用 `restartPolicy: Never`，不把容器重启伪装成可恢复；Gateway Registry 使用控制面 PVC，Task 执行数据仍只随 Sandbox `emptyDir` 生命周期存在；
- Connector 正文装配、permission/question 的 `waiting_for_input` 状态机、同 Session Unit Gate 修复循环、成功 checkpoint/Integration/MR、Sandbox SQLite 恢复、Flow 冻结编译、Cube Provider、归档与 OTel 尚未实现。

实现证据：`internal/identity`、`internal/llmgateway`、`internal/kubesandbox`、`internal/remotetask`、`internal/runnerclient`、`internal/runnerapi`、`internal/taskruntime`、`internal/opencodeclient`、`internal/codingdriver/opencode.go`、`internal/opencodeserver`、`internal/sandboxprovider/git_worktree.go`、`internal/dagrun/runner.go`、`cmd/control-plane/main.go`、`cmd/runner-controller/main.go` 及对应测试。

## 决策摘要

Fusion 采用“一任务一 Sandbox”。一个 Sandbox 内只有一个 Agent Supervisor 作为 DAG 状态与调度权威，但允许并行运行多个独立 Stage Agent Session。控制面不持久化节点级状态；Sandbox 消失即任务失败。

## 控制面边界

控制面负责：

- 校验 Flow 引用的 Skill、模型、MCP、Coding Driver 和基础资源是否存在；
- 创建、观察和清理 Sandbox；
- 代理 Web Console 到 Sandbox Agent 的 WebSocket；
- 持久化任务级生命周期与最终交付引用；
- 判断 Sandbox 已终止、丢失或超过失联宽限期后的任务失败；
- 向 MR Stage 提供受控的 Git push 与 MR 工具。

PostgreSQL 只保存：

- `task_id`、任务级 `status` 与租户/创建人；
- 仓库、基线 Commit、任务分支与冻结的 Flow 版本；
- `sandbox_id`、创建/启动/完成时间和任务级失败原因；
- 最终 Artifact Archive、Git Commit、远端分支和 MR 引用。

PostgreSQL 不保存 Stage、Attempt、Rework、Session、消息或 DAG checkpoint。

Agent 短暂失联不立即改变任务结果。控制面可展示瞬时 `unreachable` 健康状态；只有 Sandbox Provider 确认实例丢失或超过宽限期后，任务才进入 `failed`。

### Task Provisioning 与 OpenCode 配置目标契约

`task.create` 是持久化后的异步操作。控制面先以幂等键写入 Task 记录并返回 `task_id`，随后进入用户可见的 `validating` / `Preflight`。Preflight 在任何 Sandbox 资源创建之前，以当前用户和 Workspace 对 Planning Proposal 中的精确 Flow、WorkNode、Skill、MCP 引用再次授权，确定性校验 Repository/Branch、DAG、Schema、兼容性、预算和风险，并冻结不可变 TaskSpec。它不注入名称或版本固定的能力。只有 Preflight 成功才进入 `provisioning`、创建 Sandbox，再依次经过 `cloning_repository`、`materializing_requirement`、`preparing_runtime`、`starting_agent` 和 `running`；失败 Task 保留结构化检查结果与修复入口，但不得创建 Pod、Service 或 Task Secret。TaskSpec 只保存创建人、Workspace、仓库引用、初始 Flow Snapshot、精确 WorkNode/模型/Runtime/能力版本、成员 Credential Revision、输入引用和内容摘要，不保存任何 Secret。Agent 编排与市场固化合同见 [Agent 动态编排与 Flow 市场固化生命周期](/technical/adr/agent-generated-flow-lifecycle.md)。

Console 的 Stage Agent 配置只消费 Task Snapshot 中的非敏感 `stage.agent` 投影。该投影与 Runner 启动共用同一份不可变 `AgentExecutionManifest` 解析结果，记录 Provider/Model、模型协议、实际 Agent Runtime 与版本、ACP Adapter/协议版本，以及逐 Stage 精确 Skill/MCP Release；不包含 Gateway 地址、凭据引用、Prompt 或 MCP 传输认证。Runner 的执行状态 Snapshot 不重复声明这份控制面冻结身份，Control Plane 在聚合状态时按 Stage ID 回填，避免执行状态覆盖配置事实。历史记录无法从冻结数据可靠重建时，字段保持未记录，Console 不得回退到 fixture、Catalog 展示名或 `FakeDriver`。

每个 Task 对应一个 Sandbox Pod。Pod 内运行一个 Supervisor 和一个 OpenCode Server；每个 Stage Attempt 使用独立 OpenCode Session 与 Git worktree。Pod 使用 `restartPolicy: Never`，Sandbox 丢失直接令 Task 失败，不在替代 Pod 恢复 DAG。

控制面为 Task 创建最小化私有 Kubernetes Secret，承载当前任务需要的成员 LLM Key 与受控 Connector 凭据。Git 服务的 Provider、地址、CA 与网络策略来自全局 Git Connector；Git Token 始终来自 Task 创建者在该 Connector 下的 User Git Credential，不来自 Workspace、Project 或部署级共享 Token。Supervisor 将 OpenCode 实际配置写入独立 XDG 目录下的 `/var/lib/fusion/opencode/config/opencode.json`，权限 `0600`；配置只使用 `{env:...}` 引用 Key，明文不写入 JSON、TaskSpec、事件或日志。配置校验与 OpenCode Ready 完成后发送 `runtime.configured` 事件，控制面随后删除 Task Secret。普通 Key 轮换只影响新任务；紧急撤销通过终止受影响 Sandbox 生效。

### Sandbox Provider 插件边界

`libraries/sandbox-lifecycle.Provider` 是 Fusion 核心唯一依赖的 Sandbox 生命周期接口。内置 Kubernetes Provider 采用 `agent-sandbox`；RuntimeClass 由部署策略冻结，OrbStack 内置 Kubernetes 默认省略 `runtimeClassName`，独立 Kind 隔离验证才选择 gVisor；外部多集群云沙箱通过控制面标准 E2B 协议（[Managed Agents 与标准 E2B 沙箱架构](/technical/adr/managed-agents-e2b-architecture.md)）接入。边界详见 [Sandbox Provider 进程隔离与同仓治理](/technical/adr/sandbox-provider-plugin-architecture.md)：

- 任务、Flow、DAG、Supervisor、Web Console 和公共 RPC 不得暴露底层云沙箱/Kubernetes 专有类型；
- Provider 通过显式装配和能力声明接入，控制面在任务创建时校验所需能力；
- 任务冻结 `provider_id`、Runtime Profile 引用、镜像 digest 和能力摘要，运行中不热切换 Provider；
- 核心通过 `libraries/sandbox-lifecycle` 的窄接口与语义约束驱动内置与标准 E2B 沙箱生命周期。

### Capability Registry 与发布边界

Fusion Local Registry 是 Sandbox 可执行能力的唯一权威来源。Control Plane 以 PostgreSQL 保存 Asset、Release、Scope、权限、审计元数据及受限大小的内容寻址能力包；Runtime Snapshot、Artifact Archive 等大型对象仍进入专用对象存储。本地开发不得以文件 Blob Store 作为生产 fallback。外部 Marketplace 通过 `RegistryProvider` 接入，但只能把内容导入、校验并冻结到 Local Registry，不能让 Sandbox 直接执行外部 Git、npm、PyPI 或 Registry 的浮动内容。

资产可见性及存量授权见[资源保存与可见性](/business/resource-lifecycle.md)。同一 `kind + name` 全局唯一，不同 Kind 可以同名。用户保存当前定义，内部 Release 与 SHA-256 保持不可变，`latest` 仅指向当前版本。Planning Tools 只返回当前 Principal 在目标 Workspace 中有权引用的候选，Proposal 使用 `kind + asset_id + scope + version + digest` 精确绑定。已被 Task 引用的 Release 继续保留供历史执行使用。

Skill Release 是包含 `manifest.yaml`、`SKILL.md` 及可选 `scripts/`、`references/`、`assets/` 的受检 Bundle。MCP Release 分为受控配置模板形式的 Remote MCP，以及不可变 OCI 镜像形式的 Local MCP；后者由 Sandbox Provider 作为 Task 内 Sidecar 启动，stdio 实现通过镜像内 Bridge 暴露 localhost Streamable HTTP。Sandbox 禁止在启动时通过 `npx -y`、`pip install` 等方式从公网获取能力代码。

Task 创建时，Preflight 只处理 Planning Proposal 或显式 Flow 选择中已经精确化的引用，并以相同 Principal/Workspace 重新授权、校验兼容性后写入不可变 CapabilityLock。它不重新解析浮动 Tag、按 Scope 替换候选或添加任何内置能力；普通 Session、Retry、Rework、Restart 和 Restore 都不重新解析版本。

Skill 由 `capability-materializer` Init Container 使用 Task-scoped 读取能力从 Local Registry 下载、校验并解压到只读共享卷。Local MCP 由 Sandbox Provider 按 OCI image digest 预装配为 Sidecar；Remote MCP 只装配配置模板和 Connector 引用。首版不建立跨 Task 共享可写缓存，任何缓存命中也不能跳过内容摘要校验。

Supervisor 为每个 WorkNode 生成独立 Agent Profile，只放行该 WorkNode 锁定的 Skill 与 MCP 工具。Task 只有在全部必需 Skill 已物化、Local MCP Sidecar Ready、Remote MCP Connector 完整、Runtime 配置与 WorkNode Profile 校验成功且 Server Ready 后才进入 `running`；必需能力失败必须在 Sandbox 创建前表现为 `capability_gap`，运行期物化失败则以结构化失败结束。

TaskSpec 与初始 CapabilityLock 永不修改。Retry、Rework、Restart 和 Restore 始终使用同一份锁；Task 运行中不得以任何浮动引用刷新 Skill、MCP、Flow 或 WorkNode。MCP 参与 Pod 拓扑，亦不支持运行中刷新。

Capability Manifest 使用 `fusion.io/v1alpha1`，统一声明 Kind、命名空间、名称、版本、Owner、OpenCode/Sandbox 兼容性。Skill 声明入口与文件清单；MCP 声明 Remote/Local 形态、固定 OCI digest、端口、健康检查、Connector slots 和逻辑 `networkIntents`。Manifest 不得包含 Secret，也不得申请 privileged、hostPath、宿主 PID/Network 等越权能力。

MCP Release 只声明逻辑 Connector slot，StageTemplate 声明自身需要的 slot，Task 创建时再由用户绑定当前 Workspace 中的具体 Connector。TaskSpec 仅冻结 `connector_id + revision`。Secret 使用最小接收者注入：成员 LLM Key 只给 Runner/Supervisor，Local MCP Credential 只给对应 Sidecar，Remote MCP Credential 只给 Proxy Sidecar；OpenCode 主进程不直接持有 MCP Credential。所有 Sidecar 与 OpenCode Ready 后删除 Task Kubernetes Secret。

Task Pod 当前允许主动出站以直连已冻结的模型与 Git 目标；不以 Control Plane 或 Egress Proxy 为强制传输跳点。`networkIntents` 不得自行授予未冻结的模型、Git、Connector 或平台工具身份，也不改变入站 Gateway、Runner 控制 Relay 与最小凭据注入边界。细粒度出口策略和代理治理留待后续安全设计；本轮规则以 [Sandbox 模型与 Git 直接出站边界](/technical/adr/sandbox-direct-egress-boundary.md) 为准。Public 与 Workspace Private Release 继续经过相同的路径、符号链接、Secret、Schema、摘要、OCI 漏洞和 SBOM 检查，并由 Local Registry 安装级密钥签名；Critical 漏洞默认阻止发布，High 告警可由企业策略提升为阻止。

Deprecated Release 仍可用于新 Task，但创建时必须警告；Yanked Release 禁止新 Task 解析，已运行及历史 Task 不受影响。`latest` 只指向正常 Published Release，Yank 后移动到最新非 Yanked 版本。Publish、Yank、latest 移动、Task 解析、Sandbox 物化、MCP Ready 与 Rework 刷新进入安全审计，Secret、完整 Prompt 与 Session 正文不得进入审计。

## DAG 编译与状态

Task 可以冻结 Marketplace Flow Release，也可以冻结 Preflight 生成的 Generated Flow Snapshot；两者都使用相同的规范化定义、确定性编译器和内容摘要。共享编译器在 Preflight 中先验证并生成冻结 DAG，Sandbox Runner 启动后按相同输入重验摘要，不重新解释自然语言或解析浮动引用。StageTemplate 只提供 Agent 能力定义，不隐式产生依赖边。

初始 TaskSpec 永不修改。运行中需要重规划时创建新的 Generated Flow Revision，并把旧新拓扑、原因、风险、审批和兼容性结果追加到 `ExecutionPlanJournal`；当前生效 Revision 由 Journal 明确指向，不覆盖初始 Snapshot。已完成 Stage 只有在 Invocation、输入、上游 Artifact、StageTemplate 和 Capability 摘要全部兼容时才可复用，否则显式失效并重跑。

编译器至少检查：

- 每个必需 Input 有且只有一个合法来源；
- 不存在循环依赖、重复 Stage ID 或非法 Rework 目标；
- Artifact 类型和格式契约兼容；
- Input 使用 `stage_id.output_name` 限定引用。

Artifact 身份由 `stage_id + output_name + attempt_id + content_hash` 构成。运行时额外 Artifact 可以满足已声明的可选或集合输入，但不能新增依赖边。

Agent Supervisor 使用 Sandbox 内 SQLite 保存 DAG、Stage、Attempt、Retry/Rework 计数、Artifact 引用、Session 引用和 UI 事件序号。Artifact 正文存文件系统，代码版本由 Git 管理。

Supervisor 进程重启时从原 Sandbox 的 SQLite 恢复；整个 Sandbox 消失时不做跨 Sandbox 恢复，任务失败。

## Stage 与 Session

每个 Stage 都是独立 Agent Session。不存在独立的 Command Stage 或 Builtin Stage：

- Skill 挂载和 Prompt 约束 Stage 职责；
- 确定性构建、测试、Lint 和扫描由用户填写 Stage `unitGate` Shell 命令，例如 `mvn test`、`make verify` 或 Lint；Runner 只在 Attempt Worktree 执行并以退出码判断结果；
- MR Stage 仍是 Agent Session；首版不引入按 Stage 的 SideEffect 授权矩阵，Git 操作由 Sandbox 内部命令使用 Task-scoped Credential 完成。

Coding CLI 只负责单次 Turn 内的模型—工具循环。Agent Supervisor 还负责两层外循环：

- DAG 驱动循环：持续选择依赖已满足的 Stage，受配额约束并行执行，并处理等待、失败、Rework、取消与完成；
- Stage 收敛循环：在同一个 Session 内持续推进当前 Attempt，直到声明 Artifact、`artifacts.json`、`result.md` 与 Unit Gate 全部满足，或达到 wall time、token/cost、外层 continuation 等明确上限。

只要 Driver 仍报告 Turn 正在执行，Stage 就保持 `running`；普通用户消息进入 Pending 队列，只有显式强行插入才触发 steer 或 interrupt/resume。

### AgentExecutionManifest 与 Stage 高级设置

完整目标合同、注释版 YAML Demo 与 Stage Workspace Layout 见 [AgentExecutionManifest YAML 合同与完整示例](/technical/adr/agent-execution-manifest-yaml.md)。

StageTemplate、Flow、Agent Runtime Profile 与 Hook Release 仍是独立可复用资产；Preflight 从 Flow Invocation 的 Stage 引用解析唯一 Stage Release，并与 Flow 的 DAG 契约组合，为每个 Task 生成一份无 Secret、摘要固定的 `AgentExecutionManifest`。这是 Task 唯一的执行配置 YAML，必须完整包含仓库地址与 Base Branch、全部需求 Source 定位信息、Flow Policy，以及每个 Stage 的最终 Prompt、Skill、MCP、Subagent、主 Agent 模型与 Agent Runtime 配置；TaskSpec 只携带其内容引用和摘要，Sandbox 只读挂载后由 Runner 重验。`requirement.sources[]` 允许同一 Task 同时携带 Markdown、Git Issue、Lark Doc 与 Slack Message：Markdown 使用标准完整 `s3://bucket/key` URI，其他来源把 Connector 地址、认证方式、Header 和类型化定位字段全部写入同一 YAML。唯一配置不等于内联所有外部正文：Agent Runner 按全部 Source 定位信息把需求物化到 Task 本地后供各 Stage 使用，Skill/Hook/Runtime 文件按 YAML 配置物化，Sandbox 预注入凭据环境变量；这些载荷都不能形成第二份平行执行配置或要求 Runner 补算领域配置。

Control Plane 聚合 Task Snapshot 时，从同一冻结 Manifest 投影每个 Stage 的非 Secret Agent 证据：主 Agent 模型与 Runtime、Stage User Prompt、Subagent 名称/说明/Prompt/继承关系，以及精确 Skill/MCP 版本。Gateway 地址、凭据引用、MCP 认证与平台 System Prompt 不进入 Snapshot；Console 对 System Prompt 显示明确的私有执行层说明，不从 Session 文本、Catalog 或 fixture 反推。

全部需求 Source 固定为每个 Task 各物化一次，Runner 保留来源身份并生成统一需求索引，Retry、Rework 和全部 Stage 复用同一 Task 本地结果；该行为是平台不变量，不在 Manifest 暴露 `refreshPolicy`。需要刷新外部需求时创建新的 Task 或显式的新 Execution Revision，而不是让普通 Stage 在运行中读取浮动正文。

StageTemplate 的可配置 Interface 固定为：

- 唯一精确模型与 reasoning 档位；模型 fallback 完全属于 LLM Gateway 内部能力，不进入 Flow、Stage 或 Manifest；
- 平台无关 `AgentRuntimeProfile` 和语义化 Agent Runtime Hook Release；
- Prompt、按名称和版本引用的 Skill、MCP 连接信息与 Subagent；
- 单 Attempt 的 `timeout`、`maxTurns`、`maxTokens` 与 `maxCost`；
- 人机交互默认值，分别描述提问与普通审批；Template Flow Invocation 不覆盖这些执行配置，Workspace/Deployment 强制策略仍可在 Preflight 收紧；
- 用户自定义 `unitGate` Shell 命令；
- 绝对 Task/Stage Workspace、Repository Clone Base、非敏感环境变量、Sandbox `systemEnv` 引用，以及逻辑 Cache Profile 引用。

Flow Invocation 固定精确 StageTemplate Release，或通过省略 `version` / 显式填写 `latest` 固定同一种 latest 别名策略，并继续固定 Input/Output、Artifact 与依赖。Template Invocation 不复制 Prompt、Model、Skill、MCP、Runtime 或高级执行配置；精确引用和 latest 引用都在 Task Preflight 从不可变 Stage Release 完整装配，`latest` 只解析一次，最终 Manifest 只携带精确版本与摘要。普通环境变量由 Stage Release 进入 Manifest，凭据不建立 Manifest 内的 Secret Binding 对象，只通过 `systemEnv` 名称引用 Sandbox 已注入的机器环境变量。Stage 只能引用版本化 Cache Profile，不能提交宿主机路径、Volume 或物理缓存目录；Task-local Cache 随 Sandbox 生命周期，Workspace Shared Cache 的隔离、容量、淘汰和并发写入由 Cache Profile 与 Sandbox Provider 实现。

Stage 不配置 `observabilityPolicy` 或 `contextPolicy`：平台固定使用 `full` Observability；Session Context 由 Flow Input、TaskSpec、上游 Artifact、系统 Knowledge/Memory 与平台预算确定性装配。首版不建设 `sideEffects` 请求/授权矩阵；Git Credential 作为 Task-scoped Secret 下发到 Sandbox，由内部 Git 命令使用，但不得进入 Manifest、TaskSpec、事件或日志。

每个 Task 只消费一份 Manifest；每个 Stage 的 `agent` 板块把主 Agent 模型候选与 Control Plane 已计算的精确 Agent Runtime 路由冻结在一起，不能依赖 Sandbox 按模型再次推断 Runtime，也不存在脱离 Stage 的顶层 Runtime 选择。Runtime Adapter 从该 Stage 配置生成 Claude Code、Codex CLI、Qwen Code、Gemini CLI 或 OpenCode 的原生配置。平台 YAML 不出现任何厂商事件名或原生配置片段。Agent Runtime Hook 使用方案 C：Stage/Flow 只引用 `AgentRuntimeProfile` 与语义化 Hook Release，Hook Release 内提供各 Runtime 的不可变原生变体；目标 Runtime 缺少兼容变体时 Preflight 失败关闭。产品不开放用户自定义 Fusion `beforeFlow/afterStage/beforeAttempt` Shell Hook；业务工作使用显式 Stage，Knowledge Consolidation、Artifact Archive 与 Trace Flush 保持平台系统行为。

模型资源与 Runtime Profile 仍可分别治理，但执行路由不是任意笛卡尔组合：Control Plane 根据每个 Stage 的唯一主 Agent 模型、管理员 Runtime 映射和可用 Runtime 计算 `model + agentRuntime` 路由并写回同一 Stage；Sandbox 不再选择模型或 Runtime。Manifest 不表达模型 fallback，Gateway 内部高可用与降级对 Flow 保持透明。实际 Runtime、模型、Hook、Token 与成本进入平台 `full` Trace。

WorkNode 的 `skills` 只能引用 Planning Tools 已返回的已发布授权 Release；查询若带 `latest`，在选择时解析后 Proposal 与 CapabilityLock 只保存精确版本和 digest，Agent Runner 只下载锁内版本，不自行追踪 Tag。不存在默认 Skill 集合、专用别名或按名称/版本注入的 Knowledge、CodeGraph 或其他能力。源码、Release、Sandbox 物化和 CLI 工具链契约见 [System Skill 源码权威与动态物化](/technical/adr/system-skill-source-and-sandbox-injection.md)。WorkNode 的 MCP 只描述锁定 Release 的工具合同、地址、传输、认证方式和必要 Header；认证值统一通过 `systemEnv` 引用 Sandbox 已注入的机器环境变量，不出现 Secret 名称、明文或控制面凭据对象。

Manifest 的 Sandbox 文件系统 Interface 只冻结三个外部可见路径：绝对 Task `workspace` 根目录、Repository `cloneBasePath`，以及每个 Stage 的绝对 `workspace`；Stage 另带平台渲染的版本化 `workspaceLayout`。Agent Runner 在 Stage Workspace 内如何组织 Skills、Attempts、Git Worktree、Runtime、Artifacts 和实际进程工作目录属于该 Layout 的实现，不逐项进入 Manifest，也不暴露 `${attemptId}` 路径模板。三个公开路径必须规范化，Repository 与 Stage Workspace 必须位于 Task Workspace 内；不同 Stage Workspace 不得相同或重叠，并拒绝 `..` 和符号链接逃逸。

Manifest 不包含 Control Plane 预解析的 `resolvedBaseRevision`。Repository 配置只声明 `cloneUrl + baseBranch`；Runner clone/fetch 时使用当时的分支 HEAD，并在完成 checkout 后把实际 Commit 记录到运行状态、Attempt 证据和 Trace。该 Commit 是执行事实而非执行前配置，不能回写或修改原 Manifest。当前实现中已有的 Control Plane `baseBranch` 到 Commit 解析属于现状兼容行为，不再作为目标 Manifest Interface。

Flow 只配置 Task 总预算以及 `maxAttemptsPerStage`、`maxRetriesPerAttempt`、`maxReworksPerTarget`、`maxTotalReworks`、`maxGateRepairsPerAttempt`。这些上限编译为 Manifest 中的具体值，Stage 不可覆盖。Flow 不配置并发或通用调度旋钮；DAG 依赖自然决定 Stage 可并行度，Subagent 与 Agent Runtime 决定 Stage 内并行，Supervisor 只依据 Sandbox CPU/Memory、模型配额与部署策略施加运行时背压。失败 Stage 的下游停止，无依赖的独立分支继续执行。

### Coding Driver 边界

当前第一方主链通过 ACP 为每个 Stage Attempt 启动独立的 Codex CLI 或 Claude Code adapter 进程；Provider、Model、协议、Runtime、Driver 与能力身份来自同一份冻结 `AgentExecutionManifest`。Supervisor、ACP Adapter 与 CLI 分别记录版本，CLI 及配置由 Sandbox Template/Image 固定。旧 OpenCodeDriver 只作为历史实现或兼容路径记录，不能代表当前默认 Runtime。

新增 Runtime 只增加 Adapter 与 Hook Release 原生变体，不能扩大平台 Manifest Interface；Qwen Code、Gemini CLI 与 OpenCode 等尚未进入当前固定兼容矩阵的 Adapter 不得表述为可用。企业自研 Runtime 仍必须通过版本化 Adapter 合同接入，不能让 Console 或 Flow 直接依赖厂商事件。

### Coding CLI 原生 Session 体验

Web Console 平台外壳保持统一，包括任务列表、Stage 拓扑、任务状态和 Artifact；中央 Session Surface 先消费平台统一 Event Envelope，再保留 ACP 原始更新和 Runtime 专有展示：

- Renderer 必须覆盖 Codex/Claude ACP 提供的 Agent 文本、推理摘要、工具调用、命令输出、Patch/Diff、审批、问题、错误、上下文/Token 状态、Resume 和用户输入语义；
- Driver 同时输出平台统一 Envelope 与 ACP/CLI 原始事件。统一字段只供 Supervisor 状态机、审计索引和跨 Driver 能力判断；专属 Renderer 优先使用原始事件恢复原生体验；
- Driver 能力声明包含 `renderer_id`、Renderer/Event Schema 版本和 `structured`、`terminal` 或 `hybrid` 呈现模式。结构化事件足够时使用原生风格组件；只有 CLI 必须依赖 TTY/ANSI 时才通过受控 PTY 终端面呈现；
- Codex/Claude CLI、ACP Adapter 和 Renderer 维护固定兼容矩阵与视觉回归。无法支持某个原生交互时必须明确降级，不能静默伪装为已支持；
- 原始会话事件与终端正文仍只随 Sandbox 生命周期存在，不因为专属 Renderer 而进入 PostgreSQL、Artifact Archive 或 OTel 正文。

Fake Driver 只用于测试平台 Event 与 Renderer 契约，不定义正式产品视觉；它必须显式声明 fixture 身份，历史字段缺失时也不能被前端推断为真实 Driver。

所有 Stage Agent 共享相同 Sandbox 内文件、命令和网络权限。Prompt 与 Skill 不是安全边界；Task-scoped Git Credential 在 Sandbox 内供内部 Git 命令使用，不得写入 Manifest、Prompt、事件或日志。

Flow Release 固定精确 StageTemplate 版本或 latest 别名策略（`version` 缺省与 `latest` 同义）、Invocation Input/Output 绑定与 DAG；StageTemplate Release 固定 Unit Gate 和 Agent 能力定义。每个 Session 记录 Task Preflight 已解析的 Prompt、Skill、模型、CLI 和关键配置版本及摘要。当前执行合同支持：

- `pinned`：显式固定版本；
- `latest_at_task_preflight`：Task 创建 Preflight 解析一次并冻结。

Retry、Rework、Restart 与新 Session 都沿用 Task 首次冻结的版本；当前不开放 Session 或 Rework 时刷新 Skill，避免同一 Task 内漂移。

## Attempt 与成功协议

每次 Stage 执行使用独立、不可变的 Attempt 目录：

```text
.fusion/
  state.db
  stages/<stage-id>/attempt-<n>/
    artifacts.json
    result.md
    outputs/
  worktrees/
```

Stage 成功的核心条件是：

- Flow 声明的所有必需业务 Artifact 均已生成；
- `artifacts.json` 存在、非空且能枚举实际 Artifact；
- `result.md` 存在且包含有效内容；
- Unit Gate 全部通过。

Flow 的 `outputs` 是必需契约，`artifacts.json` 报告实际结果。额外 Artifact 必须登记，并只能转交给 DAG 中已经存在的合法下游。Supervisor 校验路径、文件存在性、大小、格式与摘要后冻结 Attempt；下游不能修改上游产物。

`result.md` 是每个成功 Stage 唯一的用户可见 Summary 权威，不再是任意自由文本。新 Attempt 必须按固定顺序包含 `# Stage Summary`，以及结果、文件、链接、验证、风险与后续五个中英双语二级标题；每节必须非空，没有链接或风险时显式写 `无 / None`。文件章节必须逐一包含 `artifacts.json` 经 Runner 校验后的相对路径，避免 Agent 自报结果与冻结 Artifact 脱节；链接只记录本 Stage 实际创建或发现的外部地址，不把相对 Artifact 路径伪装成 Web URL。Stage Agent 写入文件后还应把同一份完整 Markdown 作为 Session 最终回复，保证实时会话和完成详情表达一致；持久化权威仍是 Runner 校验并冻结的 `result.md`。

Summary 格式属于平台默认执行策略，不属于每个 Stage 的用户消息正文。Runner 在 Task 私有 Agent Home 中按实际 Runtime 写入 `CODEX_HOME/AGENTS.md` 或 `CLAUDE_CONFIG_DIR/CLAUDE.md`，由 Codex/Claude 原生指令发现机制在 Session 启动时加载；每个 Attempt 再生成独立的 `.fusion-stage-context.md`，通过 `FUSION_STAGE_CONTEXT_FILE` 绑定冻结 Stage 身份、Worktree、声明 Output、`artifacts.json` 内容和 `result.md` 位置。两类文件权限均为 `0600`，不写入 Repository Worktree、Artifact 或 Task Snapshot；Attempt 独立上下文避免并行 Stage 互相覆盖。ACP `session.user_message` 只携带 Stage 业务 Prompt，不展示平台完成声明、动态路径、固定 Summary 模板、标题或最终回复约束；Console 只展示 Agent 实际生成并经校验冻结的 Summary，不展示平台指令文件或私有执行上下文。该指令层用于引导 Runtime 行为，不被当作安全边界：Runner 仍在 Artifact 校验后、只读冻结前强制校验 Summary，格式或文件覆盖不完整时 Stage 失败，项目自身指令或模型偏差不能绕过完成合同。历史 Snapshot 中旧格式 `result` 继续只读展示，不做追溯改写。

`artifacts.json` 的规范格式是 `{"artifacts":[...]}` 对象，Attempt 私有执行上下文必须给出完整对象内容。Runner 同时兼容历史 Agent 可能生成的顶层数组，但两种格式进入同一字段、路径、文件存在性和摘要校验，不把兼容解析降级为宽松验收。

## Unit Gate、Retry 与 Rework

Unit Gate 失败时，Supervisor 先把 Shell 命令、退出码和受控输出送回当前 Agent Session，在同一 Attempt 内执行有限次数的“修复—重跑”；次数使用 Flow Manifest 中显式冻结的 `maxGateRepairsPerAttempt`。

执行层 Retry 与语义层 Rework 分开计数：

- Retry 处理模型网关超时、CLI 崩溃、命令超时和 Stage 协议缺失等执行故障；上限使用 Flow Manifest 中显式冻结的 `maxRetriesPerAttempt`。Retry 优先恢复原 Session，无法可靠恢复时创建新 Session。
- Rework 处理下游确认的上游 Artifact 语义缺陷。Rework 始终创建新 Session、Attempt 和 Artifact 版本。

### 失败 Stage 人工 Restart

终态失败 Task 允许用户仅重新执行一个失败 Stage。Restart 不改写失败记录，而是将当前 Attempt 追加到历史后创建 `attempt-N+1`；已完成上游的 Artifact 和代码 Revision 按冻结证据复用，不重跑。目标 Stage 成功后，Runner 继续执行尚未运行且依赖已满足的下游节点。

Restart RPC 只接收 `workspace_id + task_id + stage_id`。控制面按 Task 创建者和 Repository authority 重新解析当前全局 Git Connector 及个人 Credential 最新 revision，再通过已认证的 Runner 内部 RPC 刷新 Sandbox Supervisor 内存的 Git/MR 发布配置。Token 不进入 Agent、Prompt、TaskSpec、Snapshot 或 route JSON；Task 顶层 Git Selection 保留创建时快照，每个 Attempt 单独记录本次解析的非 Secret revision。

模型连续返回无文本、无工具活动且输入/输出 Token 均为 0 时，Driver 将其分类为 `empty model response`，按 3/7/15 秒退避启动有限 Recovery Session；耗尽后保留明确的 Stage Failure，供用户更新模型或 Connector 后单 Stage Restart，不将空响应伪装为完成。

Coding Driver 将原始错误归一为 `transient`、`driver_crashed`、`timeout`、`contract_violation`、`auth_failed`、`permission_denied`、`budget_exceeded`、`cancelled` 和 `semantic_failure` 等平台类型。Supervisor 不解析 CLI 自然语言错误来决定状态迁移。

下游无法自行修复语义问题时返回结构化 `StageFailure`。Supervisor 校验目标和配额后生成规范化 `stage_failure.md`，其 YAML Front Matter 至少包含失败 Stage、`rework_target`、Artifact 身份与版本、失败代码和可重试性，正文描述问题及期望修复。

`rework_target` 必须是相关 Artifact 的合法生产 Stage，不能按执行顺序机械选择“上一个 Stage”。上游生成新版 Artifact 后，Supervisor 沿依赖关系使所有消费旧版本的派生 Stage 失效，并仅重跑受影响子图。

Rework 同时受 Flow Manifest 中显式冻结的 `maxAttemptsPerStage`、`maxReworksPerTarget` 与 `maxTotalReworks` 约束。Retry 不创建新 Attempt；Rework、人工 Restart 和带纠正指令的 Resume 创建新 Attempt，但只有下游确认上游 Artifact 语义缺陷才增加 Rework 计数。任一上限触发后任务失败。

## 并行与 Git

单个 Supervisor 自动运行依赖已满足的 Stage Attempt，并按 Sandbox CPU、内存和模型配额施加背压；Flow 作者不配置并发度。

每个 Coding Attempt 使用独立 Git worktree，不直接修改共享工作区。成功 Attempt 由 Supervisor 以固定身份 `fusion-bot <no-reply@skymythos.ai>` 创建 checkpoint Commit，Author 与 Committer 均不继承用户或仓库配置，供后续 worktree 和依赖失效计算使用。

### Stage 文件证据

Stage 完成协议同时冻结两类可审查证据：

- 代码证据绑定 `task_id + stage_id + attempt_id + Git revision`。调用方只能提交规范化相对路径；Provider 从冻结 Ref 解析 Blob，不允许提交 Revision、Object ID 或物理仓库路径，也不能用最终 Task Branch 冒充历史 Stage 状态。
- 产物证据仅包含 `artifacts.json`、`result.md` 与契约声明的 `outputs/*`。Supervisor 在 Artifact Contract 校验后把它们原子复制到 Task 的 `snapshots/stages/...`，该目录位于 Agent 可写 `RuntimeDir` 之外；后续 Stage 修改运行目录不会改变已冻结内容，未声明临时文件不可通过 API 读取。

列表只返回路径、大小、媒体类型与摘要元数据；正文使用 Base64 字节分页，每页最大 64 KiB，支持任意大小的文本或二进制文件，不依赖扩大 WebSocket/JSON Envelope。Runner V1 以向后兼容的可选字段跨进程传递 Revision、摘要算法、Media Type 与文本标记；Control Plane 对未携带这些字段的历史 Runner 按统一的路径/有界内容探测合同补齐，不能把空字段默认解释为二进制。文件与快照仍属于 Sandbox 生命周期数据，不进入 PostgreSQL；Sandbox 消失后的历史归档继续由 Artifact Archive 独立负责。

并行 Coding Stage 的 Commit 由显式 Integration Stage 在独立 worktree 中合并。Integration Stage 处理代码语义和冲突；Supervisor 只提供机制。无法解决的冲突通过定向 Rework 返回相关 Coding Stage。

任务开始时确定分支名，默认 `fusion/{{ task_id }}`。交付 WorkNode 的 Artifact Contract 与全部上游门禁通过后，该 WorkNode 进入 Runner 受控完成步骤：Runner 临时取得 Task-scoped Git 凭据，推送最终 checkpoint 分支，并按 `task_id` 幂等创建或解析既有 MR；真实 provider、编号、分支和 URL 写入该 WorkNode 结果后它才 completed，Agent Session、Prompt、工具环境与产物始终不可见该凭据：

- 同名分支/MR 带有同一任务标记时接管并更新；
- 同名分支缺少相同任务标记时拒绝覆盖；
- MR 创建响应丢失后，重试必须查询原 MR，不能重复创建。

## WebSocket 与人机交互

Web Console 通过控制面代理连接 Sandbox Agent，不直接暴露 Sandbox 网络入口。

Session 事件流不得承载无界工具结果或 Agent 正文。正文不超过 16 KiB 时可以内联；超过后由 Sandbox 写入 `session-content/` 的 Task 隔离、内容寻址文件，事件只包含 UTF-8 安全预览、字节数和 SHA-256。Console 展开大输出时通过 `workspace_id + task_id + content_id + offset + limit` 分页读取，每页不超过 64 KiB；服务端只接受 64 位十六进制内容 ID，并在 Task 目录内自行构造路径，调用方不能提交文件路径。Sandbox 消失后正文随之消失，除非未来启用独立 Session Archive。

WebSocket 客户端仍保留 256 KiB 单 Envelope 防护，以限制协议异常和内存放大；这个数字不是正文容量上限。回归必须使用超过 1 MiB 的多字节正文，证明事件 Envelope 仍有界、紧随其后的事件可达，而且分页重组与原文一致。仅把读取上限从 32 KiB 调高到 1 MiB 不属于根治。

Agent 为 UI 事件分配单调递增序号并暂存在 SQLite。重连时：

- 客户端携带最后收到的序号；
- 保留窗口内补发缺失事件；
- 无法补发时返回完整 DAG 快照，再继续发送增量；
- 日志正文从 OTel 后端查询，WebSocket 只传状态和引用。

首版同时支持 Agent 主动提问和用户主动消息。Agent 忙时普通消息进入 Pending 队列；显式强行插入优先使用 CLI 原生 steer，否则中断当前 Turn 并 Resume。无法可靠 Resume 的 Driver 必须明确拒绝强行插入。

Agent 提问只把当前 Attempt 标记为 `waiting_for_input`；相关下游等待，无依赖的并行 Stage 继续运行。回复绑定 `stage_id + attempt_id + question_id`，失效 Attempt 的旧问题自动关闭。问题默认等待 24 小时，超时默认失败任务，也可配置继续假设或仅失败 Stage。

用户可取消单个 Attempt 后手动重跑，或取消整个任务。不支持永久跳过必需 Stage 后让 DAG 自动继续。

## 数据生命周期

### Sandbox Runtime Profile 与终态保留

Sandbox 的基础镜像、Pod 计算规格和最长保留时间属于部署级运行策略，不属于 Workspace、Project、Repository 或个人设置。控制面在 PostgreSQL 中保存单例 `SandboxRuntimeProfile`，以 CAS revision 更新，并在 `task.create` 内部解析当前 revision；公开 Task API 不接受客户端提交 image 或 resources。

每个 Task 冻结 revision、Runner image、CPU/Memory requests、CPU/Memory limits 与 `maxRetentionSeconds`，同一 Task 的所有 Stage 和 Restart Attempt 始终沿用该副本。Settings 更新只影响后续 Task，不能原地漂移既有 Pod。Runner image 必须是明确版本 tag 或 `sha256` digest，禁止无 tag 与 `latest`；OrbStack/生产部署优先使用 digest。

Task 首次被控制面观察为 `completed` 或 `failed` 时开始计算保留窗口，并把 `terminal-at` 与 `retain-until` 写入路由记录和 Pod annotation。窗口内 Pod、Service、Stage 文件与 Agent Session 继续可读，失败 Stage 仍可 Restart；失败状态本身不授权删除。只有用户删除 Task，或到期回收器确认生命周期截止时间已到，才可删除 Sandbox 运行资源；控制面恢复、orphan 发现、手工 Runtime 回收与 Restore 失败都不是销毁原因。回收后仍保留最终 Task Snapshot、Stage 结果、Git revision 和 MR 元数据。旧 Task 没有冻结 Runtime Profile 时不由新回收器猜测期限，避免升级后误删历史资源。

首版 chmod/Pod annotation 只提供运行契约与运维可见性，不把同 UID 文件描述成安全不可变；长期 Artifact/Session Archive 仍遵循本节后续边界。

完整 Agent Session、消息正文和 CLI 私有会话目录默认只随 Sandbox 生命周期存在，不写入 PostgreSQL、Project Wiki、Repository `.context-kg/` 或 OTel 正文。企业可以启用独立加密 Session Archive，并按 `0/7/30/90` 天策略保留；Archive 仍只是 Source，不是 Knowledge。

- 日志、Trace、指标：进入企业 OTel 后端；默认只记录会话与工具元数据，不记录完整 Prompt、回复和命令输出正文。
- 源码、Commit、分支与 MR：由 Git 系统保存。
- 声明 Artifact：任务结束前上传 S3/MinIO。

Task 结束时，系统级 Knowledge Consolidation Hook 从 Task 输入、Artifact、代码变更、验证结果和有权限的交互中产生 `KnowledgeDelta`。Knowledge Service 按 [Knowledge 保存与 Agent Memory 边界](/technical/adr/knowledge-save-and-chat-capture.md) 将其综合到 Repository 或 Project Knowledge Space；不能按 Task 目录长期保存摘要，也不能把完整 Session 自动晋升为 Knowledge。

成功任务归档每个成功 Attempt 的 `artifacts.json`、`result.md`、所有声明 Artifact，以及最终 DAG/版本 manifest；不归档源码工作区和未声明临时文件。

失败或取消且 Sandbox 仍可访问时，归档已完成 Stage 的声明 Artifact、最后失败 Attempt、`stage_failure.md` 和诊断 manifest，默认保留 7 天。Sandbox 已消失时接受材料无法补传，只依赖已经进入 OTel 的遥测和控制面任务级失败记录。

归档的最终 manifest 是只读执行报告，不是可恢复的 DAG checkpoint。任务结束后，Web UI 可读取该报告展示历史，但不能据此恢复原 Sandbox 执行。

## 后果

正面影响：

- 首版避免建设跨 Sandbox Durable Orchestrator 和节点状态数据库；
- DAG 状态、Session、Artifact 和 Git worktree 位于同一故障域，模型简单；
- 控制面只维护稳定的任务级接口，Web UI 仍可观察和干预运行；
- Artifact 数据流直接决定调度、Rework 与失效范围。

接受的限制：

- Sandbox 永久丢失会使整个任务失败，无法从节点 checkpoint 恢复；
- 长任务会持续占用 Sandbox，等待用户输入时也不释放；
- 失败时如果 Sandbox 同时消失，尚未归档的 Artifact 无法找回；
- 未来如要求跨 Sandbox 恢复，需要新的 ADR，不能把本地 SQLite 直接提升成分布式状态机。

## 相关页面

- [AgentExecutionManifest YAML 合同与完整示例](/technical/adr/agent-execution-manifest-yaml.md)
- [Agent 动态编排与 Flow 市场固化生命周期](/technical/adr/agent-generated-flow-lifecycle.md)
- [Fusion 系统架构与技术决策地图](/technical/architecture-overview.md)
- [Fusion 产品策略与领域模型](/business/product-strategy-and-domain-model.md)
- [Knowledge 保存与 Agent Memory 边界](/technical/adr/knowledge-save-and-chat-capture.md)
- [当前纵向切片质量策略与验证边界](/quality/current-slice-quality-strategy.md)
- [Sandbox Provider 外部插件与 Contrib 架构](/technical/adr/sandbox-provider-plugin-architecture.md)
- [System Skill 源码权威与动态物化](/technical/adr/system-skill-source-and-sandbox-injection.md)
- [企业级 Agent 工程闭环产品推演](/tasks/todo.md)
- [经验记录](/tasks/lessons.md)
