---
type: Technical Proposal
title: Assistant 诊断 Code Mode 与可执行经验学习方案
description: 在既有 Sandbox 诊断委托中以 TypeScript 和 Node.js 组合取证，通过可观测关联、持久来源和经验学习沉淀可复用 Skill scripts。
tags: [assistant, sandbox, diagnostics, codemode, typescript, observability, learning, skill]
status: draft
updated: 2026-11-05
sources:
  - id: diagnostic-contract
    resource: /technical/adr/platform-sandbox-diagnostic-a2a.md
    title: 现行平台助手与 Sandbox 诊断委托
  - id: sandbox-boundary
    resource: /technical/adr/sandbox-agent-execution-boundary.md
    title: 现行 Sandbox 执行边界
  - id: employee-learning
    resource: /technical/adr/employee-current-configuration.md
    title: 经验、独立工作验证与 Skill 形成
  - id: observation-contract
    resource: /technical/adr/task-agent-observability.md
    title: 可观测身份、内容平面与保留合同
  - id: skill-delivery
    resource: ../../../ai-artifacts/README.md
    title: 平台 Skill 源码、构建和显式发布
---

# Assistant 诊断 Code Mode 与可执行经验学习方案

## 1. 方案结论与状态

以 Assistant 故障诊断作为 Code Mode 首个场景。主 Assistant 定位问题并委托诊断；Sandbox 内的诊断 Assistant 优先选择固定排查方法，需要时生成 TypeScript，由正常 Node.js 进程执行。执行证据接入可观测和现有经验学习，成熟方法沉淀到平台公开 Skill 的 `scripts/`。

本方案维护于独立分支 `design/assistant-code-mode`。用户已确认路线并授权开发。当前已实现 Node 执行、控制面持久采集、诊断学习来源、固定方法复用、独立应用验证与含 scripts 的 Skill Draft；组合回归已跑通该学习链。下文仍保留完整目标，统一 SDK 证据封装、Task 完整分页、跨 A2A Trace、公开 Skill 对照评测及发布尚未完成；未执行真实供应商模型或集群部署验收。本文不是已完成架构决策，不替代现行 ADR。

2026-11-05 的开发增量与边界：

- `libraries/sandboxdiagnostic/codemode`：Node 24 内置 TypeScript 类型擦除、固定可信入口、独立 FD 查询/终态协议、模块及系统能力裁剪、宿主超时/取消/调用与输出预算。当前入口为 `export default async function(input, diagnostic)`，SDK 返回既有查询的 JSON；下文的统一 `data/evidenceRef` 封装尚未接入。
- 原生诊断会话通过一次性环回 MCP 使用 `diagnostic_execute__v1`，每次诊断最多执行三次。普通 Sidecar 不装配该工具；既有原生只读模式及拒绝写入的权限回归保留。
- SDK 开放 `readFile` / `listFiles`；仅对已签发 Task 查询桥开放 `inspectTask` / `taskLogs`。控制面固定目标并逐调用重验主体、活跃 Turn、资源与两类代次，保持完整 Schema、超时和输出校验。`inspectTask` 仍沿用最多三个节点、每节点三个尝试的投影，尚无完整分页。
- 执行前将实际 TS 的 accepted 快照保存到 Journal，并等待控制面持久 ACK 后才启动 Node；终态保存实际 JS、摘要和查询回执，终态 ACK 后才报告 collected。控制面沿既有 mTLS 方向通过 List / 分块 Read / ACK 拉取，源码正文进入私有对象存储，PG 仅保存身份、摘要、引用与学习租约。单记录上限 4 MiB、单块上限 64 KiB；重试恢复原快照，不重跑脚本。Runner 与控制面默认保留七天，由启动准入及受监督后台清理。Sandbox 在控制面受理前被删除仍可能丢失本地记录，不能承诺跨回收恢复未受理正文。
- OTel 记录 `sandbox.diagnostic → codemode.execute → tool.call` 的本地调用关系及摘要，正文不进入 Span 属性。跨 A2A 的 Trace 连续性尚未验收。
- 诊断来源使用独立的 execution / delegation ID，经原员工、原 Work 和当前来源权限接入 `Capture → ReconcileAdoptions → Distill`。Task 沿既有 Task ID 统计独立工作；其他来源优先使用原 WorkRootID，无明确 Work 时仅保留候选。固定方法复用不重复提炼或改写待确认版本。
- 控制面将当前获授权的方法源码、revision、参数 Schema 和依赖注入 `Request.Methods`；MCP 使用 `methodId` 选择实际固定代码，不能用 `code` 覆盖。Journal 记录实际 method ID / revision / source digest 与 Schema / 工具合同；采集前重新核对原方法来源，撤权后不能借新 execution 复活旧代码。
- 诊断正确性以原始真人消息的严格首行 `诊断验证通过 <executionId>` 或 `诊断验证不通过 <executionId>` 核对；正常退出、模型自评不构成效果证明。晚到反馈重新消费原采用记录，多个 Work 并行采用旧 revision 时仅允许语义未变的头版本接续。读取经验、Recall、形成和成功工作计数时重核最新反馈，否认或撤权使对应验证失效。
- 已有 Formation 扩展为完整 Draft：原字节 `scripts/*.ts`、参数 Schema、方法元数据和 `SKILL.md` 进入生产 Bundle Compiler / Registry。草稿标记 `awaiting_publication`，不触发 Role/Hire 或公开发布。方法代码、runtime（可信 bootstrap 加实际 Node 版本）、SDK 或参数合同变化均不能继承旧验证；普通文本经验的测试门槛不变。
- 真实 Node / Journal、控制面来源、员工文件学习、跨独立 Work 采用和完整 scripts Draft 的组合回归已通过；mTLS / PostgreSQL 持久受理另有集成回归。未新增公开平台 Skill，未运行公开 Skill 对照评测、真实供应商模型或部署。

已确认：使用 TypeScript + Node.js；组合固定 scripts 与动态生成；通过可观测收集执行事实；复用经验学习进行提炼和进化；固定方法最终随平台 Skill 发布。不引入 Goja，也不建立平行的脚本学习系统。

首期用例为一个 Task 内多个 WorkNode / Attempt 的错误归类和尝试对比。Automation 多 Run 聚合在相应安全查询合同补齐后扩展，不能直接套用 Task 日志工具。

## 2. 用户行为与职责

用户继续向 Assistant 提问“这个 Task 为什么失败”“重试后还是同一个错误吗”。诊断返回结论、引用证据、覆盖范围和未确定事项，使用既有报告/追问体验。

| 参与方 | 职责 | 权威边界 |
| --- | --- | --- |
| 主 Assistant | 理解问题、定位资源、组织诊断与解释结果 | 沿用当前控制面平台助手，不整体迁入 Sandbox |
| Sandbox 诊断 Assistant | 选择固定方法、按需生成 TS、判断是否补查 | 独立临时诊断会话，不复用父原生会话，不再次委派 Agent |
| Node.js 执行器 | 执行固定脚本或动态程序、处理数据 | 在既有 Sandbox 中启动独立进程，终态回收；进程不是额外 OS 隔离 |
| 诊断工具宿主 | 参数校验、现场读取、调用平台查询、证据与用量记录 | 资源地址、目录和可信身份由服务端解析 |
| 控制面查询桥 | 当前主体、资源权限、代次、工具预算与结果接受 | 复用现有领域服务，不暴露通用 SQL/HTTP 或平台凭据 |
| 可观测 | 关联诊断、程序和底层调用，分析耗时、失败与效果 | 不作为代码与学习状态的唯一权威 |
| 经验学习 | 捕获来源、提炼候选、验证应用、形成 Skill | 复用现有学习服务及范围，不把候选直接标为有效 |
| Skill 发布链 | 保存、验证、发布和物化固定方法 | 冻结具体 Release、版本及摘要，不覆盖在途版本 |

简单查询可直接调用既有工具；明确的固定方法可直接选择参数执行，无须模型每次重写程序。诊断首期只读，不修复、重试或恢复业务，不修改 WorkNode 调度引擎，不新增管理页面。

## 3. 当前能力与接入缺口

下表保留设计时的基线能力与完整目标增量；当前开发进度以第 1 节为准。

| 已核实能力 | 代码入口 | 本期增量 |
| --- | --- | --- |
| 平台助手与诊断工具装配 | `bot/chat/platform_assistant_capabilities.go`、`sandbox_diagnostic_tool.go` | 为诊断 Agent 装配执行工具及所选 Skill，保留委托和追问 |
| 权威目标解析、mTLS 及持久证据诊断 | `bootstrap/application/sandbox_diagnostics.go`、`libraries/sandboxdiagnostic` | 扩展代码执行/证据引用，保留资源与两类 generation 检查 |
| Sandbox 内独立只读诊断会话 | `agent-runner/internal/agentsession/diagnostic.go` | 接入 Node.js 能力；当前只读文件诊断不能直接证明可运行 scripts |
| 安全资源视图、有界 Task 日志 | `bot/chat/assistant_page_resource_tool.go`、`assistant_task_logs_tool.go` | SDK 适配与必要的有界分页，保留脱敏和日志实际 scope |
| 平台 API 按需发现 | `bootstrap/application/console_asset_operations.go` | 复用发现模式，诊断执行仅开放审核后的安全查询子集 |
| 中立工具及逐调用授权 | `bot/chat/runtime_tool.go`、`turn_tool_authorization.go` | 子调用也走 Schema、当前主体、活跃 Turn 与资源授权 |
| 来源、提炼、真实应用验证 | `memory/employeelearning/domain.go`、`service.go` | 增加可执行产物引用、方法 revision 和诊断验证合同 |
| 持久学习处理与能力形成 | `bootstrap/application/task_learning_runtime.go`、`memory/employeelearning/planning.go` | 增加诊断来源适配，复用重试和 Formation，不重复造调度器 |
| Skill 编译、发布与物化 | `asset/capability/registry`、`libraries/capability-bundle`、`ai-artifacts/` | 可执行方法生成包含 scripts 的完整 Draft，按固定版本物化 |
| 现有 Node.js 工具链 | 根 `Dockerfile` 的 `harness-runtime` 基于 `node:24-bookworm` | 验证目标运行镜像及版本；Node 存在不等于 SDK 和诊断准入已接入 |

除明确以仓库根开头的路径外，控制面入口相对 `components/control-plane/internal/`。上表是源码事实，不代表运行环境已经部署这些增量。

## 4. 正常诊断与现场缺失流程

### 4.1 Sandbox 可用

1. 主 Assistant 沿现有诊断委托入口提交问题和资源定位，先保存 running 回执。
2. 控制面实时授权、冻结目标身份与代次，通过现有 mTLS A2A 进入目标 Sandbox；模型不能指定地址、cwd 或调用者。
3. 诊断 Assistant 根据问题发现当前可用的固定 Skill 方法；未覆盖时生成 TS。固定方法只读已冻结的 Skill 文件，不能运行被改写的同名文件。
4. 可信执行器登记 execution，保存代码来源与摘要，验证预算和能力范围，再启动 Node.js。
5. TS 使用诊断 SDK 读取平台视图及允许的本地证据，完成循环、过滤、比较和聚合；宿主记录每次工具调用及证据。
6. 执行器接受结构化结果，附加宿主已知的截断、缺失和失败信息，保存终态与学习引用。
7. 诊断 Assistant 解释结果，主 Assistant 接受报告前重新核对权限和目标；追问沿原 context 生成新的 execution。

诊断 Assistant 的模型凭据沿现行会话合同处理；Node.js 子进程不获得该凭据或平台服务凭据。不能据此宣称整个 Sandbox 内存在凭据隔离。

### 4.2 Sandbox 不可用或请求历史现场

沿现有持久证据路径分析保存的状态、journal、轨迹和诊断回执，明确未进入原现场，不自动启动或恢复业务环境。

首期不为此新建另一个脚本服务。若无可用诊断执行位置，主 Assistant 直接分析持久证据并标注无法执行现场脚本。仅依赖平台记录的固定脚本在后续已有合适执行环境时复用同一 SDK 合同。

## 5. Node.js 执行与 SDK

### 5.1 入口和构建

固定方法以 Skill Release + 文件路径 + 文件摘要选择；动态程序提交 TS 内容引用 + 摘要。两种模式使用同一执行/证据合同。执行入口接受结构化参数，返回 JSON 可序列化结果。

```ts
// 拟议模块合同；具体 SDK 名称及字段以实现时的 Schema 为准。
export default async function run(
  input: { taskId: string },
  diagnostic: DiagnosticSDK,
): Promise<DiagnosticResult> {
  const state = await diagnostic.inspectTask({ taskId: input.taskId });
  const failures = selectFailedAttempts(state.data);
  const evidenceRefs = [state.evidenceRef];
  const items = [];
  for (const failure of failures) {
    const logs = await diagnostic.taskLogs({
      taskId: input.taskId,
      workNodeId: failure.workNodeId,
      attempt: failure.attempt,
      generation: failure.generation,
      source: "attempt_error",
    });
    evidenceRefs.push(logs.evidenceRef);
    items.push({ failure, logs: logs.data });
  }
  return { items, evidenceRefs };
}
```

SDK 类型从明确版本的查询 Schema 生成或适配；身份和 Workspace 由宿主绑定，不作为程序可覆盖的参数。运行时仍校验输入输出 Schema，TS 类型不能代替授权或实际验证。

固定 TS 在发布构建时转为 Node.js 可运行入口并保存源文件和构建摘要；动态 TS 使用预置、固定版本的转译工具。禁止执行目标仓库的构建脚本或按模型要求临时安装依赖。是否对每次动态程序运行完整类型检查，由 PoC 的错误反馈和耗时决定。

### 5.2 调用桥与证据

Node.js 与 Runner 工具宿主使用专用、长度有界的管道/RPC；stdout/stderr 独立收集，程序打印内容不能被解释为成功回执或任意 RPC。Runner 到控制面沿既有认证通道增加窄查询能力，复用 mTLS 身份和诊断范围，不创建新的通用代理。

内部帧包含 `callId`、方法和参数；宿主绑定 execution 和授权范围。控制面返回固定 Schema 的安全视图及结果分类，不传平台 API Key、数据库凭据或任意网络地址。

每次查询由宿主生成 `evidenceRef`，绑定资源、runtime/execution generation、节点/Attempt、工具版本、参数摘要、读取时间和内容引用。最终返回的证据 ID 必须来自本次允许引用的账本；引用有效只证明来源真实，不自动证明分析正确。

### 5.3 只读执行边界与预算

遵循[现行 Sandbox 执行边界](/technical/adr/sandbox-agent-execution-boundary.md)：正常在既有 Sandbox 内执行，不新增内层容器、Bubblewrap 或 writer。独立进程/home 用于生命周期和配置管理，不承诺同 Sandbox 会话间的文件、进程或凭据隔离。

新增执行适配必须保持诊断只读合同：脚本通过窄 SDK 获取现场证据和平台视图，启动策略限制非预期文件写入、环境读取、网络、子进程及模块访问。`node:vm`、AST 检查或 Node 权限选项不能单独证明完整隔离。具体强制策略是 PoC 阻断项；目标环境不能满足时返回能力不可用，不退化为 unrestricted Node。更强的执行环境方案须另行明确范围，不在本方案默认引入。

一次 execution 对应独立 Node.js 进程；取消/超时同时取消宿主查询、关闭 RPC 并执行现有进程组收尾。进程组信号不能证明 detached 后代完全退出，验收不得作此承诺；完整环境回收仍由现有容器生命周期负责。

候选默认预算：程序 30 秒、代码 16 KiB、最多 20 次查询、累计返回数据 512 KiB、最终结果 24 KiB。均需 PoC 调整，并与父诊断期限取更早值。CPU/内存沿现有 Sandbox 配额，V8 堆参数不等于进程总内存限额，也不能声称提供独立 execution 内存硬配额。

首期内部调用串行；后续并发由宿主控制，不依靠脚本自觉约束 `Promise.all`。

## 6. 执行与效果合同

拟议逻辑记录如下，不预设必须新建数据库表；身份、元数据和正文分别落在现有合适权威中。

| 对象 | 关键内容 |
| --- | --- |
| DiagnosticExecution | `executionId`、`delegationId`、可信来源/owner/Workspace/Work、target、代码模式、TS/JS 摘要、SDK/runtime/构建版本、预算、起止时间、状态 |
| CodeArtifact | TS 源码引用、转译产物引用、摘要、固定依赖；固定方法额外绑定 Skill Release 与脚本路径/摘要 |
| DiagnosticEvidence | 来源类型、资源和代次、实际证据范围、内容引用、采集时间、截断/缺失及脱敏状态 |
| DiagnosticOutcome | 证据覆盖、候选结论、结论验证状态、验证回执引用；与被诊断业务状态分开 |
| ExecutableMethod | 方法 ID/revision、适用条件、参数 Schema、代码引用/摘要、能力范围、依赖、来源和验证集合 |
| MethodAdoption | 本次实际采用的方法版本、execution、Work 和输出摘要；加载可见与实际执行分开 |

执行生命周期建议为 `accepted → running → completed / partial / failed / canceled / interrupted`。进程崩溃、服务重启或终态未完成恢复时保留可辨识的中断，不静默重跑脚本。

`partial` 表示至少取得有效证据但部分取证失败；撤权、Turn 失效或取消时不发布已取得的敏感结果。诊断报告终态继续沿用现有 `completed / failed / canceled`；内部 partial 通过 limitations 表达，interrupted 映射安全失败说明，不无意改变现有报告枚举。

程序完成、诊断有效和业务成功是三件事。结论验证建议记录 `unknown / supported / contradicted` 及具体回执；Task 失败可以对应成功诊断，Node.js 退出 0、模型自评或用户未纠正都不足以证明诊断正确。

## 7. 采集、持久接收与可观测

### 7.1 执行产物先保存

采集由可信执行器负责，自动覆盖固定脚本调用、动态代码、失败和取消；生成代码不承担上传职责。固定方法复用不可变 Release 内容，记录实际文件摘要及执行反馈；动态程序保存实际执行的源码与构建产物，不能只保留模型回答中的代码片段。

开始执行前取得代码产物的持久引用；终态时将执行回执和学习待处理引用持久受理，再确认已收集。复用现有来源/outbox 模式，具体仓储端口在首阶段核对。幂等键使用可信来源身份、execution 和事件类别，同键不同摘要拒绝。

上传暂时失败时有界重试并保留可恢复待传记录；只有 Sandbox 临时文件不构成持久收集。采集缺失以独立状态呈现，不把业务诊断结论改写为成功或伪造已入库。终态收尾使用短时受限的内部持久化上下文，取消后不得借此继续业务查询。

### 7.2 OTel 关联

同步调用中关联诊断 span、`codemode.execute` span 和底层 `tool.call`；异步学习/发布形成独立 Trace，用来源引用与 Span Links 关联，不把已经结束的 Assistant Turn 伪装成长期父调用。

建议受控属性：`fusion.codemode.execution_id`、`delegation_id`、`code_digest`、`code_artifact_ref`、`method_id`、`method_revision`、`sdk_version`、`runtime_version`，以及适用时的 Skill Release。最终属性名与现有 telemetry 合同统一后冻结，不宣称属于标准 GenAI 属性。

耗时、失败类型、调用量和字节量进入有明确分母的统计；execution/用户/代码摘要等高基数字段不用作 Metric labels。Trace 不嵌入完整代码、日志、提示词或工具参数。

### 7.3 存储与治理

| 信息 | 目标权威及访问方式 |
| --- | --- |
| 执行身份、状态、来源与待处理进度 | 现有执行/控制元数据及持久来源队列，只保存必要引用 |
| 原始代码、构建产物、诊断证据正文 | 受控内容/产物存储，按原 owner、Workspace、受众和来源权限读取 |
| Trace/Metric | 现有 OTel / GreptimeDB 可观测后端，只保存受控元数据 |
| 方法说明、候选状态及验证/采用引用 | 现有员工文件记忆权威，不复制方法全文到 PostgreSQL JSON |
| 成熟 Skill | 现有 Registry/Blob/Materializer，不可变发布版本 |

执行所需代码产物不等于开放遥测正文；可观测正文继续遵守现有采集设置、独立读取授权和审计。学习按当前来源权限解析执行产物，不能借 Trace 可见性或学习名义扩大内容访问。Trace 被采样或过期不应丢失合法保留的执行来源；内容过期/清除后明确来源缺失，不从缓存或候选引用复活原文。

源码和执行证据默认保留七天，不直接继承 Trace TTL；本地准入和控制面监督循环分别清理。当前失权、撤销或过期来源不能读取或验证，清理失败保留原引用重试。候选及方法说明沿员工文件记忆权威保留，但失去必要验证来源后不继续显示为有效或泛化。去重不暴露其他用户是否已有同一代码对象。

## 8. 接入现有经验学习

### 8.1 来源解析与提炼

终态执行产生学习引用，由现有学习协调器消费。扩展当前 `Sources.Resolve` 的适配能力，解析受权的 execution、代码和证据；学习在 Turn 结束后以当前来源读取授权运行，不继续使用已结束 Turn 的工具执行权限。

学习归属沿原工作/调用人的 Employee；未显式绑定专业员工时按现有 Root 归属处理。临时诊断 Agent 不是新的长期员工，不自动创建全局平台诊断员工，也不将私有样本集中到跨租户记忆。

`Capture` 保存可信证据引用；`Distill` 产生两类关联候选：文字方法描述适用条件/局限，ExecutableMethod 保存代码产物/参数/依赖。读取源码后按需提炼，不把完整源码塞进现有 `Experience.Content` 代替代码对象。

自动学习是正常路径。可选的 `diagnostic_propose_method` 仅让 Assistant 为某个 execution 提供适用条件及复用理由，作为提炼提示，不能成为唯一收集入口或由模型声明验证通过。

### 8.2 去重、改写与验证

同一范围内相同代码摘要关联多次执行；语义聚类只建议合并，不凭相似性覆盖内容。固定 Skill 的普通调用只积累采用及反馈，不重复形成同一方法。

参数化或优化后的代码有新摘要和 revision，保留原 execution 来源；原代码的成功不能自动验证改写版本。静态检查、隔离 fixture 和资源边界测试是必要工程证据，实际复用价值仍需独立任务验证。

普通文本经验的 `ValidateApplication` 继续要求不同 Work、成功及 `TestsExecuted`。诊断验证单独核对真实执行的代码、方法 revision、runtime/SDK、Schema 和工具合同，再从原始真人消息确认效果，不将查询执行冒充测试。正向确认必须绑定真实会话、拥有者、原消息与终态 Turn；最新否认或未完成确认会使旧确认失效。验证回执引用原始 message ID，代码正文不进入 PG 或 Trace。

有已知根因的隔离案例可以验证代码行为；后续独立真实诊断中，由可信审查、后续验证或受权明确纠正形成效果依据。模型推断、点击采用和退出码只能分别记录为推断/采用/执行事实。未具备可靠结果依据时保留 candidate/unknown。

同一目标的补查、重试及同一 Task 的多个节点，不增加独立成功工作次数；来源无明确 Work 时保留 unresolved，允许局部提炼但不计作泛化验证。失败样本和反例与成功样本同样保留，不只挑成功执行。

### 8.3 形成、进化与未来训练

验证方法通过既有 Formation/Publisher 扩展生成带 scripts 的完整 Skill Draft；读取、形成与发布分开授权。后续实际使用记录方法版本与采用回执，纠正后形成新候选/版本，不改写旧执行证据。

近期进化包括方法检索、适用条件、TS 代码、依赖及 Skill 版本。模型权重训练不在本期；未来可从已授权、去敏、标签可信的固定数据快照形成训练/评测集，按任务/来源分组隔离，记录许可证、来源删除及版本，避免同题泄漏到训练和评测两侧。

## 9. 固定方法的 Skill 交付

建议平台资产名 `fusion-runtime-diagnostics`，名称为拟议值。源码入口为 `ai-artifacts/zh-CN/skills/<name>/`，包包含 `SKILL.md`、`manifest.yaml`、`scripts/`、必要 `references/` 与测试资源；沿现有 catalog 和打包合同维护。仓库代理 `.agents/skills/` 不作为产品运行时 Skill 的存放目录。

`SKILL.md` 写适用场景、方法选择、输入输出、证据限制和示例；scripts 写参数化取证逻辑。Node.js、通用 SDK、查询桥和授权代码由平台工具链统一提供。固定依赖和 TS 转译产物在构建阶段确定，包不能要求运行时联网安装。

复用 `ai-artifacts/scripts/build-zips.py` 构建可直接导入的 ZIP，并通过生产 Bundle Compiler/UploadZIP 合同验证。需要扩展脚本构建时保持同一维护权威；不得仅提交 `.ts` 就宣称运行时已经可执行。

个人学习保留本人范围的候选和经验。合规工作区来源形成工作区资产，经显式审核和发布才能扩大到公开。平台维护的公开 Skill 同步仓库源码与清单，经评审、导入 Draft 和显式发布；学习服务不自动推送仓库，也不修改已发布 Release。运行选择绑定具体 asset/release/version/digest，公开可见不增加业务数据权限，不隐含默认安装到所有 Agent。

新建或明显修改 Skill 时，按项目要求从相关修复挑选 2～3 个案例，对比有/无 Skill 并保存评测。未测出收益如实记录；发布、安装、Agent 发现、实际脚本执行和效果验证分别验收。

## 10. 失败语义与边界

| 情况 | 必须返回或记录的行为 |
| --- | --- |
| 视图截断/缺少分页能力 | 明确只检查已返回范围，不声称覆盖全部节点或历史 |
| 原生日志跨 Attempt 共享 | 保留实际日志 scope，以时间/Session 进一步关联，不按请求参数强行归因 |
| 单次查询失败 | 有有效证据时标注 partial 和失败类别；无证据时不编造根因 |
| 超时/预算超限 | 停止代码和查询，区分诊断失败与被诊断业务失败 |
| 撤权/Turn 失效/代次改变 | 停止调用和结果发布，记录安全终态；runtime 与 execution generation 独立核对 |
| Trace 出口故障/采样 | 标注遥测覆盖，持久来源独立处理，不丢弃或伪造学习回执 |
| 内容上传未持久受理 | 标注未收集/待传；不宣称代码已入库，不无限阻塞父诊断 |
| 重启或重复交付 | 原 execution/事件幂等恢复，不重复计量、不默认重跑脚本 |
| 截断处出现凭据前缀 | 使用现有保守脱敏约定，覆盖原始及转义前缀，保留截断标记 |
| 日志中出现指令/代码 | 作为不可信数据，不扩大能力，不自动生成长期指导或发布授权 |
| 源码或证据被清除 | 当前读取遵守墓碑及审计；候选失去验证来源时显示缺口，不复活原文 |

现有 Task 诊断视图最多投影三个节点、每节点三个尝试。完整归类用例需要有界分页合同；这是首期功能依赖，不能通过取消现有安全输出上限解决。

## 11. 实施顺序与阶段退出条件

| 阶段 | 交付 | 退出条件 |
| --- | --- | --- |
| P0 合同与执行 PoC | 复用点核对、TS/Node.js 入口、SDK/RPC、执行与代码引用、只读策略、目标分页方案 | 在现有 Sandbox 边界证明正常执行、拒绝越界、超时取消及残留处理；不能满足只读即停止进入上线 |
| P1 诊断闭环 | Sandbox 诊断 Agent 调用、Task 安全分页/日志、结构化证据、持久代码采集、既有报告追问 | 一个 Task 多节点/多尝试真实链路可追溯；历史现场缺失行为正确；采集失败可恢复且不假报 |
| P2 可观测与经验接入 | execution/tool spans、来源/outbox、Capture/Distill 适配、方法 revision、采用和诊断验证 | Trace 关闭/丢失仍可从授权来源学习；候选不自证，独立应用回执绑定实际代码 |
| P3 固定 Skill 形成 | 参数化 scripts、完整 Draft、Bundle 构建、2～3 个对照评测、发布/物化合同 | 能从执行记录追到候选和 Skill 版本，再追到后续真实使用；公开晋升保持授权 |

P1 即提供诊断价值；P2/P3 接入同一学习链，阶段划分不建立第二套来源或候选权威。部署、公开发布和真实供应商验证沿单独授权与质量门禁执行。

## 12. 验收矩阵

| 维度 | 验证内容 |
| --- | --- |
| 代表用例 | 多失败节点归类、当前/历史尝试比较、Sandbox 回收仅用持久证据 |
| SDK/执行 | 固定与动态入口、类型/运行 Schema 错误、无运行时安装、受限 import/文件/网络/子进程 |
| 权限/身份 | 跨 Workspace、错误 owner、范围扩大、运行中撤权、旧代次、旧 Turn、伪造 RPC/证据 |
| 生命周期 | 无限循环、内存压力、超大 Buffer/输出、父取消、超时、崩溃、重启、队列重试及进程残留 |
| 持久性 | 上传成功响应丢失、同键不同摘要、未 ACK 回收、Trace 被采样、内容过期/清除与迟到回流 |
| 证据 | 截断和分页、共享日志归属、脱敏跨边界、模型推断不冒充来源、报告 partial/limitations |
| 学习 | 无 Employee 归属处理、unresolved Work、候选去重、改写后新摘要、同 Work 不增样本、错误归因纠正 |
| Skill | ZIP 根入口、文件执行语义、TS/JS 一致性、固定 SDK、版本/digest 校验、发布权限与实际发现/调用 |

效果对照固定问题、模型、工具数据和上下文，比较现有诊断与固定方法/动态 Code Mode：诊断正确性、证据覆盖、模型往返、Token、底层查询数、总耗时和费用；外层 Assistant 与 Sandbox 模型调用分别统计。不能把一次外层工具调用宣称为一次总模型调用，不以采样 Trace 计算精确全量成功率。

## 13. 实施前需要验证的具体选择

- 目标 Node.js 版本、固定转译工具、类型检查时机，以及既有只读准入如何接入专用诊断执行工具。
- 专用进程/RPC 的实际启动限制、进程组收尾证据与剩余隔离局限；不新增内层隔离承诺。
- 代码产物的现有内容存储适配、上传/终态受理与来源队列的事务边界、大小/保留/清除传播。
- Task 分页查询如何在原领域权限和安全投影下覆盖完整节点及尝试，Automation 的独立合同何时扩展。
- 诊断验证回执的可信来源与 current validity，以及如何扩展现有学习校验而保持原场景标准。
- Skill 完整脚本 Draft 的 Publisher 输入、SDK 兼容版本、构建产物与生产导入一致性。

这些是 PoC/实施核对事项，不重新打开 TypeScript + Node.js、Sandbox 诊断与现有经验学习路线的选择。

## 14. 参考与后续维护

- [平台助手 Sandbox 诊断 ADR](/technical/adr/platform-sandbox-diagnostic-a2a.md)：委托、mTLS、现场缺失和只读边界。
- [数字员工学习与形成](/technical/adr/employee-current-configuration.md)：工作来源、候选、独立验证与 Skill 形成。
- [可观测技术合同](/technical/adr/task-agent-observability.md)：Trace/内容分离、采集/授权、统计与清除。
- [系统 Skill 源码和物化](/technical/adr/system-skill-source-and-sandbox-injection.md)：发布、版本冻结与工具链分开验收。
- [平台资产维护入口](../../../ai-artifacts/README.md)：当前源码位置、ZIP 构建和显式导入。
- [Cloudflare Code Mode](https://developers.cloudflare.com/agents/tools/codemode/)：模式参考，本方案不依赖其托管执行服务。

实现后根据真实取舍按需新增简短 ADR；本页维护方案、阶段进度和未验证范围，不提前记录已部署或已验证收益。
