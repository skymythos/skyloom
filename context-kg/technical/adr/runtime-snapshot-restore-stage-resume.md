---
type: Architecture Decision
title: Runtime Snapshot、Restore 与 Fusion Resume
description: 定义 Runtime 归档、跨 Runtime 恢复与统一 Fusion Resume 合同。
tags:
- architecture
- runtime
- snapshot
- restore
- resume
- dag
- oss
status: draft
links:
- architecture-overview
- sandbox-local-dag-runtime
- sandbox-provider-plugin-architecture
- knowledge-save-and-chat-capture
- console-workspace-experience
- current-slice-quality-strategy
updated: 2026-09-12
evidence_count: 7
---

# Runtime Snapshot、Restore 与 Fusion Resume

## 状态

已接受，分阶段实现中。本 ADR 是 Runtime 归档、跨 Runtime 恢复和按 Stage 纠正重跑的目标合同；各阶段必须按下文证据边界独立声明，不能把存储核心等同于生产 OSS Restore。

## 背景与当前边界

Fusion 现有“一任务一 Sandbox”运行时把 DAG、Stage Attempt、Session、Artifact 正文与工作目录放在 Agent Runtime 内。Runtime 终止后，控制面只能保留任务级最终快照，无法让用户重新建立同一执行现场；用户也只能对**失败**的 Stage 在原 Runtime 内执行现有 Restart，不能从成功/运行中的任意 Stage 携带纠正材料重新执行。

截至 2026-09-01，以下能力已经实现：

- 成功 Stage Attempt 冻结 Git Revision 到 `refs/fusion/snapshots/<task>/<stage>/<attempt>`，并将 `artifacts.json`、`result.md` 与声明 Artifact 原子复制为 Runtime 内只读 Stage 快照；Git Object ID 和 Artifact SHA-256 用于浏览完整性校验。
- Control Plane 的历史 `stage.restart` 只保留为兼容拼写，并在服务端归一化为不带 Directive 的 `stage.resume`；产品与 Console 不再维护独立 Restart 生命周期。
- `remotetask.Manager` 在终态记录本地保留截止时间，周期性扫描并在超过 Runtime `MaxRetentionSeconds` 后归档最终任务快照、删除 Sandbox；Provider 可收到不含 Secret 的保留标记。Sandbox 删除只有 Task 删除与该生命周期到期两个合法触发源，Task/Stage/Agent 失败本身不触发删除。
- Task 的控制面路由和终态快照可持久化；但 Runner 的 DAG/SQLite、Session、工作区、事件正文和 Artifact 仍在 Sandbox 生命周期内。Sandbox/Pod 丢失时任务被标记为失败，而不是在另一 Runtime 恢复。

本轮已经实现在线 Resume、Runtime Snapshot 与 Restore 的纵向切片：Execution Generation、运行中单写屏障、ResumeDirective、下游失效和 `superseded` Attempt；Runner 普通文件 tar 导出/安全导入、Git bundle、Snapshot ID 与 Generation 绑定的 Restore Preflight；S3 兼容内容寻址 Blob/Catalog、Ready 复验、软删除、终态 Capture 与失败关闭删除；控制面重新解析 Model/Git/Knowledge/Capability/Runtime、重新签发 Lease、创建新 Sandbox、导入后原子切换 Runtime Generation；Control Plane 兼容 RPC 及 Console Snapshot 选择和 Restore 入口。

真实 Ministack 已验证 S3 Capture→Verify→List→Restore→SoftDelete，以及 Production Coordinator 的 Runner tar→S3→目标 Runner 导入。真实浏览器 Fixture 已验证 Restore 入口、Radix RadioGroup、Escape、提交和 720px 响应式布局；Fixture 证据不等同于认证生产数据链。以下能力**仍未实现或未做真实环境验收**：终态重试告警后台、引用计数物理 GC、Provider paused/restore bootstrap、真实 Kubernetes Sandbox 销毁后重建的端到端 Restore，以及真实认证用户/对象存储/Runtime 的浏览器链路。

## 决策摘要

建立两个不混用的用户动作：

- **Resume**：只有当前 Agent Runtime 存在且可访问时，从用户选定的 Stage 创建新的 Execution Generation。它可以针对终态 Task，也可以针对仍在运行的 Task；后者必须先建立一致性屏障，绝不允许两个 Generation 同时写同一工作区。
- **Restore**：当前 Runtime 已销毁后，从 OSS 的 Ready Snapshot 创建新的 Runtime Generation。Restore 只恢复逻辑上等价、能够继续工作的 Runtime，不恢复旧进程内存、Socket、网络连接或 Secret；新 Runtime 通过完整 Preflight 后才可 Resume。

Task 身份保持不变；历史 Runtime、Execution、Attempt、Session、Artifact、Git Revision 与 Snapshot 均不可变保留。顶层 Task 状态只投影最新 Execution Generation，Console 必须明确展示“第 N 次执行”和所用 Runtime Generation，不能把历史完成记录倒改为运行中。

### Fusion Resume 统一入口

`stage.resume` 是唯一产品动作，Fusion Resume 是其统一交互与 Agent 语义：失败后的 Restart、带 Prompt 的手动 Resume、完成后继续对话，以及 Gate WorkNode 判定上游无法在当前 Attempt 内修复后的语义返工，最终都提交同一个 `ResumeDirective` 并由 Runner 创建新 Execution Generation。

- Sandbox Runtime 可用时，完成或失败 WorkNode 的 composer 保持可输入；发送内容会打开带该 Prompt 的 Fusion Resume 确认表单，不会把消息追加到不可变的旧 Attempt。
- 手动入口可以在表单内选择任一已开始的 `running`、`completed` 或 `failed` WorkNode；`pending` 和 `superseded` WorkNode 不可作为目标。
- 自动入口只接受声明严格 Gate Decision Artifact 的 WorkNode。`fusion-resume` Skill 必须输出 `decision: rework`、实际产出问题证据的 `targetStageId`、原因与阻塞发现；普通 Prompt、模型自由文本或 Console 本地状态不能直接触发 Resume。
- Control Plane 历史 `stage.restart` RPC 仅为旧客户端兼容，服务端立即归一化到空 Directive 的 Resume；Runner 仍是预算、DAG 下游闭包、Generation fencing、凭据刷新和外部副作用门禁的唯一权威。
- Runtime 不可用时，composer 明确只读并要求先 Restore；Restore Ready 后仍通过相同 Fusion Resume 入口继续。

## 目标与非目标

### 目标

- 在 Task 进入 `completed`、`failed` 或 `stopped` 后立即异步创建可验证的 Runtime Snapshot；Runtime 即将销毁前再验证 Snapshot 已 Ready。
- 用白名单、内容寻址和 Manifest 归档足以恢复逻辑执行状态的内容，并以重新签发的短期凭据重建 Runtime。
- 支持用户从已开始过或已完成的 Stage 发起 Resume，并附带内联文字、Markdown 文件或两者。
- 使 Stage 及其真正依赖下游形成新的 Attempt/Execution 证据，无关已完成分支继续复用。
- 对上传、校验、停止或 Preflight 失败采取失败关闭，避免静默丢失现场或产生并发写入。

### 非目标

- 不做进程内存、TCP/WebSocket 连接、容器 PID、Socket 或完整文件系统镜像恢复。
- 不把 Secret、长效 Token、模型/Git/MCP 凭据、私钥或明文环境变量写入 OSS、Manifest、事件或审计记录。
- 不自动撤销已执行的 Push、PR/MR、发布或任何外部副作用，也不把不能安全幂等的副作用伪装成可无人值守重跑。
- 不把尚未开始的 `pending` Stage 称为 Resume；这类场景是“纠正后继续”，Directive 绑定到该 Stage，原 Execution 可以运行到它。

## 术语与身份

| 术语 | 定义 |
| --- | --- |
| `taskId` | 用户可见的稳定任务身份；Restore 与 Resume 都不新建 Task。 |
| Runtime | 一个可访问的 Agent Sandbox 实例及其中的 Runner、工作区、DAG/SQLite 和 Session。 |
| `runtimeGeneration` / `runtimeId` | 同一 `taskId` 下的 Runtime 实例世代和 Provider Handle；Restore 必须分配新值。 |
| Execution Generation | 一次 DAG 执行世代，包含一组 Stage Attempt、状态和依赖解析；其历史不可覆盖。 |
| Attempt | 某 Stage 在某 Execution Generation 内的单次执行证据，包含 Session、代码 Revision、Artifact 和结果。 |
| Snapshot | 针对一个 Runtime Generation 的、状态为 Ready 的 OSS 恢复点；不是控制面 `task.getSnapshot` 的轻量展示快照。 |
| Manifest | 描述 Snapshot 白名单对象、SHA-256、大小、类型、恢复路径、版本兼容性和完整性状态的不可变清单。 |
| ResumeDirective | 用户本次重跑的不可变纠正材料，包含内联指令和/或 Markdown 附件的内容引用、作者、时间、目标 Stage 与来源 Execution。 |
| 一致性屏障 | 运行中 Resume 前暂停调度、停止所有当前 Attempt、冻结可校验检查点的协议。 |

身份关系如下：

```text
Task (taskId)
  ├─ RuntimeGeneration 1 (runtimeId A)
  │   ├─ ExecutionGeneration 1
  │   │   └─ StageAttempt / Session / Artifact / Git Revision
  │   └─ Snapshot S1, S2
  └─ RuntimeGeneration 2 (runtimeId B, 由 Restore 创建)
      └─ ExecutionGeneration 2..N
          └─ ResumeDirective → 新 StageAttempt
```

`runtimeGeneration` 与 `executionGeneration` 分别递增；二者不可互相替代。一个 Restore 创建新的 Runtime Generation，但不自动创建 Resume；一次 Resume 创建新的 Execution Generation，但不创建 Runtime。

## 生命周期与状态机

### Runtime 与 Snapshot

```mermaid
stateDiagram-v2
    [*] --> provisioning
    provisioning --> ready: Runner 与 Preflight 成功
    ready --> retention_pending: Task 终态且 Snapshot job 已创建
    retention_pending --> snapshotting
    snapshotting --> retention_pending: Manifest Ready
    snapshotting --> snapshot_failed: 上传或校验失败
    snapshot_failed --> snapshotting: 退避重试
    retention_pending --> destroy_requested: 保留期到且至少一个兼容 Ready Snapshot
    destroy_requested --> destroyed
    destroyed --> restoring: 用户选择 Ready Snapshot
    restoring --> ready: 新 Runtime Generation Preflight 成功
    restoring --> restore_failed: 校验或 Preflight 失败
    restore_failed --> restoring: 修复后重试
```

达到保留期时若没有兼容的 Ready Snapshot，Runtime **不得销毁**：保持 `snapshot_failed`，重试并告警。产品不提供脱离 Task 删除或生命周期到期的 Runtime 手工销毁入口；管理员需要放弃 Task 与现场时必须走可审计的 Task 删除语义。

Snapshot 有独立状态 `pending → uploading → ready` 或 `failed`。只有所有对象上传完成、逐对象摘要校验通过、Manifest 自身摘要固定并在持久目录事务中标记 `ready` 后，才是可选择的恢复点。`uploading`、`failed`、已过期、已软删除或不兼容 Snapshot 不可 Restore。

### Execution 与 Resume

```mermaid
stateDiagram-v2
    [*] --> running
    running --> completed
    running --> failed
    running --> stopped
    running --> resume_preparing: 用户选择已开始或已完成 Stage
    completed --> resume_preparing: 用户 Resume
    failed --> resume_preparing: 用户 Resume
    stopped --> resume_preparing: 用户 Resume
    resume_preparing --> resume_blocked: 一致性屏障失败
    resume_preparing --> superseded: 旧运行中 Execution 已收敛
    resume_preparing --> completed: 原 Execution 已完成，历史保持不变
    resume_preparing --> failed: 原 Execution 已失败，历史保持不变
    resume_preparing --> stopped: 原 Execution 已停止，历史保持不变
    superseded --> [*]
    completed --> [*]
    failed --> [*]
    stopped --> [*]
```

屏障通过后创建新的 `ExecutionGeneration(running)`。对于已经终态的旧 Generation，原来的 `completed`、`failed` 或 `stopped` 状态保持不变；对于仍在运行的旧 Generation，完成中止和冻结后标为 `superseded`。Task 当前状态随最新 Generation 变为 `running`，历史状态只读。

`resume_blocked` 是失败关闭状态：Runtime 保留，新的 Generation 不启动。用户可以重试；只有显式选择“强制截断”时，系统才可以从最后一个一致检查点继续，并必须标记可能丢失的未冻结改动。

## Runtime Snapshot 与 Restore

### Snapshot 内容与排除规则

Snapshot 是白名单归档，不是 Runtime 根目录或容器层的盲目打包。Manifest 至少包含：

- 冻结的 Task/Flow/Stage/Runtime 规格、CapabilityLock、模型与工具版本摘要，以及 `taskId`、Runtime/Execution Generation、Schema 版本和兼容性范围；
- DAG SQLite、事件序号、Stage/Attempt 状态、依赖解析、Session Manifest 与事件正文的内容引用；
- 主工作区（含未提交改动）、Git refs、每 Stage Attempt 的 Git Snapshot Revision；
- `artifacts.json`、`result.md`、声明 Artifact、Artifact 摘要，以及已冻结的 Stage 文件快照；
- ResumeDirective、恢复需要的明确允许工具持久状态，以及对象之间的恢复顺序和目标路径。

以下内容必须排除：缓存、临时目录、可重建索引、进程内存、PID、Socket、连接、运行日志噪声、Secret、私钥、长效 Token、模型/Git/MCP 凭据和任何明文环境变量。已有的 Task-scoped Secret Lease 不能被序列化；Restore 只能重新经过授权与短期 Lease 签发。

### 内容寻址 Manifest

每个文件对象以其 SHA-256 作为身份并写入租户隔离的对象命名空间；同一摘要只保留一个不可变 Blob。Manifest 为每个条目记录 `digest`、`size`、媒体/逻辑类型、逻辑路径、Unix mode 的白名单表示、来源 Runtime/Attempt、恢复规则和可选的父目录关系。Manifest 自身同样内容寻址，并记录 Snapshot 元数据、对象清单摘要、创建者、时间、加密策略标识和兼容性信息。

控制面持久化 Snapshot Catalog（Task、Runtime Generation、Manifest Digest、状态、保留策略、引用计数和审计元数据）；OSS 保存 Blob 与 Manifest 正文。Catalog 的 `ready` 转换必须在确认所有对象可读并和 Manifest 摘要一致后发生。对象写入使用临时上传键，验证后才提升为不可变内容键，避免半成品被 Restore 读取。

对象按 Workspace/Task 授权隔离，并使用平台认可的对象存储加密策略；加密不改变“Secret 不进入对象”的边界。删除 Task 时先软删除 Catalog 引用；物理回收只能在软删除期结束、对象无其他 Manifest 引用且审计保留条件满足后执行。

### Snapshot 时机与失败处理

Task 进入 `completed`、`failed` 或 `stopped` 后立即异步创建 Snapshot，不把大对象上传压到 Runtime 销毁窗口。到达销毁前，Retention Controller 重新读取 Manifest、对象存在性、摘要和兼容性；只有验证成功才请求 Provider 删除 Runtime。

上传、校验、Catalog 提交或保留前复验失败时，系统设置 `snapshot_failed`，保留 Runtime、按退避策略重试并发出告警。失败原因、重试次数和下一次时间必须在 Console/审计中可见；控制面重启后任务也必须继续重试，而不是遗忘 Job。

当前控制面以独立环境变量接入 S3 兼容对象存储：`FUSION_RUNTIME_SNAPSHOT_S3_ENDPOINT`、`_BUCKET`、`_PREFIX`、`_REGION`、`_ACCESS_KEY`、`_SECRET_KEY` 和可选 `_SESSION_TOKEN`。启用后使用 path-style 请求；Bucket 必须由管理员预先创建，启动时不会因拼写错误自动创建新 Bucket。未配置 Endpoint 时不启用生产 Snapshot Coordinator，并沿用原有无 OSS 的保留删除行为。

### Restore 协议

用户默认选择最近的兼容 Ready Snapshot，也可以从高级入口选择历史 Ready Snapshot。Restore 不创建新 Task：

1. 授权并锁定选定 Snapshot，校验 Manifest、Schema、Runner/CLI、Flow/CapabilityLock 和 Provider 兼容性；不兼容时失败关闭。
2. 创建新的 `runtimeGeneration` 和 `runtimeId`，由 Provider 启动新的 Sandbox；只把 Manifest 白名单对象物化到指定路径。
3. Runner 校验 DAG SQLite、工作区、Git refs、Artifact/Session 摘要和恢复顺序，启动前不调度任何 Stage。
4. 控制面重新执行 Preflight：身份与 Workspace 授权、Git/模型/Knowledge/MCP/Connector 必需能力、短期凭据和 Secret Lease 必须重新解析与签发。
5. 只有 Runner/Agent CLI Ready、工作区与 DAG 恢复成功、冻结版本兼容且全部必要凭据可用时，Runtime 才变为 `ready` 并允许 Resume。

Restore 失败不得破坏原 Snapshot 或历史 Runtime 记录；新 Runtime 标记为失败并保留，不得因为 Restore/Task 失败立即调用 Provider 删除，只能在 Task 删除或其生命周期到期后回收。Pod Ready、容器存活或文件已下载都不足以宣布 Restore 可 Resume。

## Resume 与 ResumeDirective

### 可用性与运行中一致性屏障

Resume 的唯一硬门禁是：Task 当前 Runtime 存在、归属当前 `runtimeGeneration`、Provider/Runner 可访问，且该 Runtime 已通过 Ready 检查。Restore 后创建的新 Runtime 也是可用 Runtime，因此同一 Task 可以遵循 `Snapshot → Restore → Runtime Ready → Resume`。

运行中 Resume 使用以下原子协议：

1. Task 进入 `resume_preparing`，Supervisor 停止调度新的 Stage。
2. 请求全部运行中的 Stage Attempt 优雅中止，等待其写入截断 Session、工作区与取消证据。
3. 到达上限后强制终止未退出的 Agent 进程，但不删除 Runtime；Runner 对工作区、DAG 和事件正文建立一致检查点并校验摘要。
4. 若检查点通过，正在运行的目标 Attempt 标记 `superseded`，创建新的 Execution Generation 与目标 Stage 新 Attempt；若不通过，进入 `resume_blocked`。

同一 Runtime 同时只允许一个可写 Execution Generation。控制面需要持久化且有租约/fencing 的 Resume 锁；Runner 也必须拒绝过期 Generation 的写入或调度请求，不能只依赖 Console 禁用按钮。

用户可以选定已开始过或已完成的 Stage。选中的 Stage 正在运行时，其旧 Attempt 归档为 `superseded`，不是 `failed`。尚未开始的 Stage 不触发此协议，而是在原 Execution 的“纠正后继续”入口接收 Directive。

### DAG 失效与外部副作用

从 Stage `S` Resume 时，`S` 必须创建新 Attempt。DAG Compiler 根据冻结 Input/Output 绑定、实际 Artifact 来源和代码状态，计算直接或间接消费 `S` 旧输出、旧 Artifact 或旧代码 Revision 的下游闭包：这些 Stage 的当前结果标记为 `superseded`，在新 Execution Generation 中重跑；没有依赖关系的已完成分支保留复用。

旧 Generation、Attempt、Artifact、Session、Git Revision 和外部结果永不覆盖。新 Generation 的 Attempt 只能消费本 Generation 重新生成的上游结果或明确标记为复用的无关分支证据；禁止按“最新文件”隐式混用旧新结果。

如果受影响闭包内包含 Push、PR/MR、部署、发布或其他外部副作用 Stage，Resume Preflight 必须列出影响、要求用户确认，并阻止自动执行。确认后的新 Attempt 只能通过受控的幂等更新语义操作，例如更新原交付分支/PR/MR 并记录新 Revision；不能证明幂等性的发布操作默认停在人工审批前。历史副作用不会自动撤销。

### ResumeDirective

每次 Resume 生成不可变 `ResumeDirective`，可以同时包含：

- 一段内联文字，作为本次执行指令；
- 一个 Markdown 文件，作为详细上下文；
- 两者的内容摘要、内容寻址引用、作者、创建时间、目标 Stage、来源/目标 Execution Generation 和审计关联。

完整 Directive 默认只注入目标 Stage 的新 Session。下游 Stage 默认只获得新的上游输出以及“存在人工纠正”的结构化摘要，不自动继承完整 Prompt，避免指令跨职责污染。Flow 可以显式声明某个字段需要下游继承；继承规则及实际注入摘要必须记录在 Session Manifest。

Directive 不修改原 Task Context、Flow 或历史 Attempt。其正文遵循 Snapshot 的敏感信息检查与权限边界；如果 Markdown 含 Secret 或被策略拒绝，Resume Preflight 失败关闭，而不是把内容写入 Session 或 OSS。

## 分层合同

| 层 | 目标责任 | 明确不承担 |
| --- | --- | --- |
| 控制面/持久化 | 维护 Task、Runtime/Execution Generation、Snapshot Catalog、Resume 锁、Directive 元数据、保留与审计；授权并编排 Preflight。 | 不保存完整 Session/Artifact 正文，不替 Runner 推断 DAG。 |
| OSS/Object Store | 保存内容寻址 Blob、Manifest 和生命周期元数据所引用的不可变对象。 | 不作为权限决策、调度状态或 Secret 存储。 |
| Sandbox Provider | 创建/观察 Runtime，仅接受 Task 删除或已到期生命周期驱动的删除请求；接受经校验的恢复 BootstrapPlan，提供 provider instance fencing。 | 不理解 Flow、Stage、Prompt 或正文恢复细节，不把执行失败解释为删除授权。 |
| Runner/Supervisor | 形成一致检查点，生成/校验 Manifest 白名单，恢复 SQLite/工作区/refs，执行 Generation fencing、DAG 失效、Attempt 与 Directive 注入。 | 不自行签发长期凭据、不直接选择对象存储或绕过控制面授权。 |
| 凭据/能力解析 | 在 Restore/Resume Preflight 重新解析并短期签发 Git、模型、Knowledge、MCP 和 Connector Lease。 | 不从 Snapshot 回放旧 Secret。 |
| JSON-RPC/API | 暴露可审计的 Snapshot 列表/选择、Restore、Resume 规划/确认/执行、状态与错误码；所有 mutating 调用绑定 Workspace、Task、Generation 和幂等键。 | 不接受客户端提交 Runtime 路径、Manifest、未验证 Blob 摘要或任意旧 Secret。 |
| Console | 展示 Runtime/Execution 历史、Snapshot Ready/失败、Restore 入口、Stage 影响图、Directive 编辑与附件、外部副作用确认、阻塞/强制截断警告。 | 不把本地 UI 状态视为锁或绕过后端 Preflight。 |

当前公开 Restore RPC 为 `task.runtimeSnapshots.list` 与 `task.restore`，在线 Fusion Resume 为 `stage.resume`；`stage.restart` 仅是归一化到同一 Manager 路径的兼容入口。长期仍可拆分为 `task.resume.plan/execute` 和受独立授权保护的 `task.resume.forceTruncate`；`resume.plan` 返回目标 WorkNode、受影响 DAG 闭包、可复用分支、外部副作用、所需确认、当前 Runtime/Execution Generation 和 Preflight 结果，`resume.execute` 必须提交该计划摘要/版本。

## 数据与安全约束

- 所有 Runtime/Execution/Snapshot/Directive 查询和动作均按 Workspace、Task 创建者/授权角色和对象归属检查；Snapshot Digest 不是可猜测的授权凭据。
- Manifest 与 Blob 的摘要校验、路径清理、文件大小/数量上限、解压炸弹防护、符号链接/特殊文件拒绝和恢复根目录约束属于 Runner 必经校验。
- 恢复时只允许 Manifest 声明的普通文件与经过审查的目录元数据；拒绝 `..`、绝对路径、设备、FIFO、Socket、setuid/setgid 位及未声明链接。
- 审计记录身份、Task、Runtime/Execution Generation、Snapshot/Directive 摘要、确认动作、强制截断和副作用决策；不记录 Prompt/Session 正文、Artifact 正文或 Secret。
- Task 删除使用软删除期与引用计数；不能因为某个 Task 删除而物理删除仍被其他 Snapshot/Manifest 共享的 Blob。

## 与现有架构的关系

本 ADR 取代 [Sandbox 内 DAG 与 Stage 运行时](/technical/adr/sandbox-local-dag-runtime.md) 中“整个 Sandbox 消失时不做跨 Sandbox 恢复，任务失败”的长期限制，但不否定当前实现事实。现有 Stage Git Snapshot、Artifact 快照和历史 Restart 兼容协议是本设计的输入证据，不是 OSS Runtime Snapshot 或 Fusion Resume 的替代品。

Restore 使用 [Sandbox Provider 外部插件与 Contrib 架构](/technical/adr/sandbox-provider-plugin-architecture.md) 的 Provider-neutral 生命周期与 BootstrapPlan/RunnerAccess 边界：Provider 只提供新的 Runtime，控制面和 Runner 负责归档内容、恢复语义及凭据重新签发。Restore/Resume 必须为原 Task 身份重新签发 Knowledge Access Policy；之后的 Recall 仍实时读取最新 `ready` 内容并重新检查当前 Scope 与 Grant，不能恢复或绕过已经撤销的权限。

Console 的任务详情必须沿用 [Fusion 桌面工作台体验](/technical/adr/console-workspace-experience.md) 的任务/Stage 结构，新增清晰的“执行历史”“Snapshot 与恢复”“从此 Stage 重跑”入口，而不是在单一页面堆叠难以理解的状态。质量验收遵循 [当前纵向切片质量策略与验证边界](/quality/current-slice-quality-strategy.md)：静态/契约、Provider/Runner 集成和真实对象存储/Runtime 证据必须明确分层。

## 分阶段交付

### Phase 0：模型、合同与防护栏

定义 Runtime/Execution Generation、Snapshot Catalog、Manifest schema、ResumeDirective、状态/错误码、fencing/幂等键和权限模型；补齐 Schema migration、JSON-RPC 兼容 Adapter、纯领域状态机与负向安全测试。正式跨组件类型归入 Proto，不再维护 OpenRPC 镜像。此阶段不宣称 Restore 可用。

### Phase 1：Runner Snapshot 与 Restore Preflight

实现白名单收集、内容寻址对象写入、Manifest 提交、校验/重试和 Ready Snapshot 列表；实现从本地 MinIO/兼容 OSS 恢复到新 Runtime Generation 的 Runner/Provider BootstrapPlan，以及完整 Preflight。验收必须覆盖未提交工作区改动、Git Stage Ref、Artifact、SQLite、Session 引用和重新签发凭据。

### Phase 2：终态归档与保留回收

在终态自动排队 Snapshot；将 Retention Controller 改为“至少一个兼容 Ready Snapshot 才可销毁”，实现失败关闭、告警、历史 Snapshot 选择、软删除、引用计数 GC 和恢复审计。验收必须包含上传失败时 Runtime 未被删除。

### Phase 3：终态 Resume 与 Directive

实现 `resume.plan/execute`、新 Execution Generation、目标 Attempt、新旧证据浏览、DAG 依赖闭包失效、无关分支复用、Markdown/内联 Directive 和副作用确认。验收必须证明已完成 Task 的历史 Generation 保持 `completed`，而当前 Task 投影为新 Generation 的 `running`。

### Phase 4：运行中 Resume 与 Console 完整体验

实现调度暂停、优雅中止、超时强制终止、检查点校验、Runner Generation fencing、`resume_blocked`、强制截断审计、外部副作用人工审批和 Console 可视化。验收必须在真实 Runtime 中证明不存在两个可写 Generation，并覆盖刷新、断线重连、浏览器返回、历史版本切换和窄视口。

## 验收标准

- 销毁原 Runtime 后，用户能选择 Ready Snapshot 建立新的 Runtime Generation；完成 Manifest、对象摘要、SQLite、工作区、Git refs、Artifact/Session 引用和所有凭据 Preflight 校验后，Runtime 才显示 Ready。
- Snapshot 对象、Manifest、事件、审计和数据库都不含 Secret 明文；Restore 使用新签发 Lease，撤销或授权缺失时失败关闭。
- 终态 Snapshot 上传/校验失败时，超过保留期不会删除 Runtime；重试和告警可观测。任何放弃 Runtime 的人工动作必须表现为可审计的 Task 删除，不存在 Runtime-only 强制销毁。
- 从任意已开始/完成 Stage Resume 会生成新的 Execution Generation 和目标 Attempt；历史证据不可修改，真正受影响的下游重跑，无关分支可复用。
- 对运行中 Task 的 Resume 能证明停止调度、检查点、旧 Attempt `superseded` 和 Generation fencing；屏障失败不创建新 Generation，强制截断显式暴露风险。
- 受影响外部副作用 Stage 在执行前显示影响并取得确认；没有幂等方案的发布不自动继续。
- 单元/契约测试、Provider/Runner 集成测试、真实兼容 OSS 和真实 Sandbox 恢复测试分别记录；只通过 fake、静态类型或 Pod Ready 不足以声明交付完成。

## 证据

- `components/control-plane/internal/bot/task/orchestration/manager.go`：历史 `RestartStage` 已归一化到 `ResumeStage`，共享凭据刷新、Execution Generation、Directive 与 Runner 门禁。
- `components/agent-runner/internal/execution/dag/runner.go` 与 `transition.go`：Resume 负责运行中屏障、DAG 失效闭包、新 Attempt 与 `semantic_rework` 转移；严格 Gate Decision 是自动 Resume 的唯一语义入口。
- `components/console/web/src/components/session-timeline.tsx` 与 `stage-resume-dialog.tsx`：终态 composer、Prompt 预填、WorkNode 选择和单一 Fusion Resume 交互。
- `ai-artifacts/zh-CN/skills/fusion-resume/`：Gate WorkNode 使用的结构化返工判定协议；官方 Backend Review/E2E WorkNode 显式声明该 Skill。
- `components/control-plane/internal/bot/task/orchestration/runtime_snapshot_service.go` 与 `components/control-plane/internal/execution/snapshot/`：终态 Capture、Ready 校验、Restore 编排和失败关闭保留边界。
- `components/agent-runner/internal/execution/supervisor/runtime_archive.go`：Runtime Snapshot 流式导出、安全导入与 Manifest 校验。
- [Sandbox 内 DAG 与 Stage 运行时](/technical/adr/sandbox-local-dag-runtime.md)：现有 Sandbox 内 DAG、Stage Snapshot、Artifact、Session 和保留边界。

## 相关页面

- [Fusion 系统架构与技术决策地图](/technical/architecture-overview.md)
- [Sandbox 内 DAG 与 Stage 运行时](/technical/adr/sandbox-local-dag-runtime.md)
- [Sandbox Provider 外部插件与 Contrib 架构](/technical/adr/sandbox-provider-plugin-architecture.md)
- [Knowledge 保存与 Agent Memory 边界](/technical/adr/knowledge-save-and-chat-capture.md)
- [Fusion 桌面工作台体验](/technical/adr/console-workspace-experience.md)
- [当前纵向切片质量策略与验证边界](/quality/current-slice-quality-strategy.md)
