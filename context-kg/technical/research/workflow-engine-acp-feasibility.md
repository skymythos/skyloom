---
type: Technical Research
title: 用户 Flow Template 与 WorkNode 接入动态 Workflow 和 ACP 的可行性
description: 评估 Pi 脚本作为 Flow 唯一执行定义、Marketplace 资产发现与绑定及 Fusion ACP 接入，并比较 DeepSeek Harness。
tags: [workflow, worknode, acp, pi, deepseek-harness]
status: draft
updated: 2026-11-04
sources:
  - id: dsh-source
    resource: https://github.com/deepseek-ai/deepseek-harness/tree/477b4f420553e8a52c2fbccc464d7561b239c443
    title: DeepSeek Harness 官方源码固定提交
  - id: pi-dynamic-source
    resource: https://github.com/milanglacier/pi-dynamic-workflow/tree/ae9846e14e9e5d070f9e6f565cee07edc8963325
    title: pi-dynamic-workflow 官方源码固定提交
---

# 用户 Flow Template 与 WorkNode 接入动态 Workflow 和 ACP 的可行性

2026-11-02 补充：若目的是让 DeepSeek Harness 与 Pi / Codex 等并列成为 ACP 执行后端，参见 [DeepSeek Harness ACP 运行时接入](deepseek-harness-acp-integration.md)。该研究重新核验了恢复、模型、权限和受管配置差异，与本文的 Workflow 编排内核选型范围不同。

最新决定：不引入 Pi dynamic workflow/Pi SDK，参考其生成思想改进 Fusion 自有流程，当前方案见 [Fusion Workflow 生成可靠性](/technical/adr/fusion-workflow-generation-reliability.md)。本文仅保留固定版本源码证据与选型比较，不再代表引擎接入计划；已撤回的 Pi 脚本 Workflow ADR 按项目规范删除，讨论沿革由 Git 历史追溯。早期 API 示例不是最终字段合同。

生成侧候选研究：曾核对由 Pi 在 Control Plane 内生成而不调用目标 CLI；SDK 具备 Node 内嵌接口，但用户随后选择不引入。具体固定来源与未验证边界见 [Pi SDK 控制面创作研究](pi-sdk-control-plane-authoring.md)，不据此新增依赖或 worker。

核对日期：2026-09-27。只读检查上游官方源码与本仓库当前源码；未安装、构建或执行第三方 CLI，也未做真实 ACP 互通或业务 E2E。下文“原生”仅表示固定提交有可读源码，不代表满足 Fusion 的发布、权限和恢复合同。DeepSeek Harness（DSH）固定提交为 `477b4f420553e8a52c2fbccc464d7561b239c443`。其 README 明确标为 developer preview、可能有破坏兼容的变更；集成应锁版本。[源码](https://github.com/deepseek-ai/deepseek-harness/blob/477b4f420553e8a52c2fbccc464d7561b239c443/README.md)

## 判断

**用户要求在源码层面可实现；若选择外部脚本编排内核，Pi 是优先验证的候选。** 用户继续自定义、发布和复用 Flow Template / WorkNode；最新方向直接以 Pi workflow 脚本作为 Flow Template 的唯一执行定义，发布该脚本的不可变版本，Pi 实际决定运行中的分支、并行、循环和动态展开；Fusion 的节点执行服务负责按冻结配置通过 ACP 调用不同 CLI，并管理节点产物、审批和状态。这是编排执行层的接入与改造，不是只让 Pi 生成一份静态 DAG，也不是安装原插件即可完成。最新确认范围仅保留 Task 级暂停/恢复，WorkNode 级 Resume 不再纳入本方案；在此范围下建议优先验证 Pi 编排核心，Fusion 保留资产、节点执行和 ACP 适配。此前优先自有 Runner 的建议针对更强的节点控制和现场恢复要求，保留为历史比较，不再作为当前范围的结论。以下建议未成为已接受 ADR，未修改现有运行路径。

DSH **能够作为动态脚本编排加 ACP 子进程的改造基座**：`workflow` 执行 JavaScript 脚本，`agent()` 可动态启动子 Agent；`subagent-acp` 能把任务发送给 ACP CLI。不过当前不能仅将现有 Flow Template 与 WorkNode 序列化后直接交给它，就获得“每节点选择不同 Agent CLI”的受管 Workflow。DSH 的 child backend 对**整个 workflow run 固定**，`agent({provider, model})` 只改 LLM 路由；内置 ACP backend 又拒绝 LLM 路由、结构化输出、工具过滤等选项。要达成目标，必须增加受控节点身份与 runtime 路由、保留 Fusion 的 WorkNode 执行合同，并由 Fusion 持有恢复和副作用协调。此判断来自以下调用链，而非 README 名称推断。[固定 provider 的启动](https://github.com/deepseek-ai/deepseek-harness/blob/477b4f420553e8a52c2fbccc464d7561b239c443/packages/workflow/workflow-ptc/src/index.ts#L133-L166)、[节点分派](https://github.com/deepseek-ai/deepseek-harness/blob/477b4f420553e8a52c2fbccc464d7561b239c443/packages/workflow/workflow-ptc/src/host.ts#L197-L211)、[ACP 能力声明](https://github.com/deepseek-ai/deepseek-harness/blob/477b4f420553e8a52c2fbccc464d7561b239c443/packages/subagent/subagent-acp/src/index.ts#L141-L155)

## Pi 脚本资产与接入范围

本次优先评估 `milanglacier/pi-dynamic-workflow` 单数版，固定提交 `ae9846e14e9e5d070f9e6f565cee07edc8963325`、包版本 `0.2.1`。不把它与 `Michaelliv/pi-dynamic-workflows` 复数版混用；旧研究记录的单数版 `0.1.2` 不能代表本次版本。

| Fusion 对象 | 建议的 Pi 执行定义 | 必须保留的语义 |
| --- | --- | --- |
| Flow Template 发布版本 | 直接保存 saved workflow `.js`，入参经 `args` 传入，使用 JS 分支、循环及 `parallel/pipeline` | 脚本为流程执行语义的唯一权威，Fusion 管理版本、元数据和依赖锁，不再维护 YAML 流程到 JS 的转换。画布为预览/执行投影，不承诺任意 JS 的双向编辑。 |
| WorkNode 发布版本 | 命名 Agent 定义或宿主绑定的节点定义，由 workflow 的 `agent` hook 调用 | 原生 `.md` agentType 只覆盖提示词、工具名和模型；runtime、Skills、MCP、输出合同、Hooks、审批、环境与 Git 推进必须保存在完整冻结节点合同中。 |
| WorkNode 动态实例 | 执行前登记 instance ID，绑定模板版本、输入、依赖和 runtime，再调用节点执行服务 | 同一模板可产生多个实例；实例 ID、Attempt 和 Session 分开记录，不能仅依靠显示 label 定位。 |

表中是设计映射。现成入口证据为 [saved workflow loader](https://github.com/milanglacier/pi-dynamic-workflow/blob/ae9846e14e9e5d070f9e6f565cee07edc8963325/src/registry.ts#L88)、[agentType loader](https://github.com/milanglacier/pi-dynamic-workflow/blob/ae9846e14e9e5d070f9e6f565cee07edc8963325/src/agents.ts#L14)、[脚本 hooks](https://github.com/milanglacier/pi-dynamic-workflow/blob/ae9846e14e9e5d070f9e6f565cee07edc8963325/src/types.ts#L98)。

有明确的执行接入点：`runWorkflowScript(source, hooks)` 将宿主传入的 `agent` 函数注入脚本，因此可以由 Fusion 提供调用节点服务的异步 hook。原生 `createWorkflowTool` 仍直接调用 `runSubagent`，没有现成的逐节点 ACP backend 配置；需要受控 fork 或复用内部执行模块，而非只改 `agentType` 的模型名。[脚本入口](https://github.com/milanglacier/pi-dynamic-workflow/blob/ae9846e14e9e5d070f9e6f565cee07edc8963325/src/sandbox.ts#L63)、[默认调用](https://github.com/milanglacier/pi-dynamic-workflow/blob/ae9846e14e9e5d070f9e6f565cee07edc8963325/src/tool.ts#L309)

原生恢复与失败不能直接当 Fusion 合同：journal 只缓存成功调用，hash 包含 prompt、模型、工具、cwd、schema 和 agentType 等，但没有仓库 revision、输入产物 digest、CLI/adapter 版本和凭据 revision；恢复必须补齐这些执行身份，并处理外部操作已成功但回执丢失的情况。`agent()` 失败返回 `null`，组合器还会吞掉抛出的错误，平台必须独立保存明确失败状态。插件的 200 次 Agent 调用硬上限也不能未经产品决定直接成为 Fusion 默认额度。[journal](https://github.com/milanglacier/pi-dynamic-workflow/blob/ae9846e14e9e5d070f9e6f565cee07edc8963325/src/journal.ts#L71)、[执行结果与上限](https://github.com/milanglacier/pi-dynamic-workflow/blob/ae9846e14e9e5d070f9e6f565cee07edc8963325/src/tool.ts#L335)、[组合器](https://github.com/milanglacier/pi-dynamic-workflow/blob/ae9846e14e9e5d070f9e6f565cee07edc8963325/src/scheduler.ts#L44)

脚本应在任务隔离环境执行，节点调用继续经过当前授权检查；上游明确说明 `node:vm` 不是安全边界。[隔离说明](https://github.com/milanglacier/pi-dynamic-workflow/blob/ae9846e14e9e5d070f9e6f565cee07edc8963325/src/sandbox.ts#L75) 这是保留 Fusion 既有执行边界的集成要求，不是额外的用户审批流程。

## DSH 实际能力与边界

| 事项 | 固定提交中的原生行为 | Fusion 接入缺口 |
| --- | --- | --- |
| 定义与注册 | `dsh-tool-workflow` 向 `ctx.tools` 注册一个 `workflow` 工具；模型调用提交 `script`、`meta`、`args`，可选后台 Job。`meta.phases` 只作展示分组，没有调度语义。`ctx.workflowEngine` 每个 Context 仅有一个引擎，不是已发布 Flow Definition 注册表。[工具源码](https://github.com/deepseek-ai/deepseek-harness/blob/477b4f420553e8a52c2fbccc464d7561b239c443/packages/workflow/tool-workflow/src/index.ts#L315-L375)、[元数据类型](https://github.com/deepseek-ai/deepseek-harness/blob/477b4f420553e8a52c2fbccc464d7561b239c443/packages/workflow/workflow/src/types.ts#L24-L55)、[服务说明](https://github.com/deepseek-ai/deepseek-harness/blob/477b4f420553e8a52c2fbccc464d7561b239c443/docs/subsystems/workflow.md#L1-L12) | Flow Template 的版本、发布、入参、WorkNode ID、边与条件应继续由 Fusion 管；需要编译器或受控调用层生成 `script/meta/args`。 |
| 动态编排 | PTC 引擎解析并运行脚本；提供 `agent`、`parallel`、`pipeline`、`phase`、`log`，限制并发、总调用数、单次 items 和初始同步片段，调用 Session 的文件 sandbox policy。[工具语义](https://github.com/deepseek-ai/deepseek-harness/blob/477b4f420553e8a52c2fbccc464d7561b239c443/packages/workflow/tool-workflow/src/index.ts#L158-L166)、[引擎配置](https://github.com/deepseek-ai/deepseek-harness/blob/477b4f420553e8a52c2fbccc464d7561b239c443/packages/workflow/workflow-ptc/src/index.ts#L31-L43)、[运行](https://github.com/deepseek-ai/deepseek-harness/blob/477b4f420553e8a52c2fbccc464d7561b239c443/packages/workflow/workflow-ptc/src/host.ts#L273-L305) | 须定义从可视化 Flow 到脚本的受控子集。任意 JavaScript 条件、循环和动态节点无法保证无损逆映射到现有 DAG 编辑器。 |
| 子节点执行后端 | `WorkflowStartRequest.subagentProvider` 允许宿主按**整次 run** 指定一个子 Agent provider；脚本 `agent()` 的 `provider/model` 被转为 `agentOptions` 的 LLM provider/model，所有节点仍调用同一个 `this.provider`。[运行请求](https://github.com/deepseek-ai/deepseek-harness/blob/477b4f420553e8a52c2fbccc464d7561b239c443/packages/workflow/workflow/src/runtime-types.ts#L19-L34)、[选项解释](https://github.com/deepseek-ai/deepseek-harness/blob/477b4f420553e8a52c2fbccc464d7561b239c443/packages/workflow/workflow-ptc/src/runtime.ts#L231-L280)、[host 分派](https://github.com/deepseek-ai/deepseek-harness/blob/477b4f420553e8a52c2fbccc464d7561b239c443/packages/workflow/workflow-ptc/src/host.ts#L197-L211) | 增加可信的 `nodeId/runtimeId` 到 child request，再映射冻结的 WorkNode 运行时。不可把 LLM `provider` 字段误用为 CLI backend。 |
| ACP 出站 | `subagent-acp` 注册具名 `SubagentProvider`，实例配置 `command/args/cwd/permission/env`；每次启动新进程，握手 `initialize`、`session/new`（传 `mcpServers: []`）、`session/prompt`，只折叠 assistant 文本作为结果。[配置](https://github.com/deepseek-ai/deepseek-harness/blob/477b4f420553e8a52c2fbccc464d7561b239c443/packages/subagent/subagent-acp/src/index.ts#L26-L75)、[进程与握手](https://github.com/deepseek-ai/deepseek-harness/blob/477b4f420553e8a52c2fbccc464d7561b239c443/packages/subagent/subagent-acp/src/run.ts#L337-L355)、[握手](https://github.com/deepseek-ai/deepseek-harness/blob/477b4f420553e8a52c2fbccc464d7561b239c443/packages/subagent/subagent-acp/src/run.ts#L481-L503)、[结果](https://github.com/deepseek-ai/deepseek-harness/blob/477b4f420553e8a52c2fbccc464d7561b239c443/packages/subagent/subagent-acp/src/run.ts#L561-L578) | 一个配置实例只指向一条命令路线；多实例可用不同 `providerName` 注册，但 workflow 本身无法逐节点选择。也可写 Fusion router provider 调用现有 ACP driver，避免复制其受管策略。 |
| 能力与输出 | 内置 ACP provider 声明 `agentOptions/outputSchema/depthLimit/toolFilter/persona` 均为 `false`；服务在 start 前拒绝不支持的能力。无 schema 的 `agent()` 仅返回文本；普通子 Agent 失败变 `null`，基础 workflow 结果不携带完整 WorkNode 产物合同。[能力声明](https://github.com/deepseek-ai/deepseek-harness/blob/477b4f420553e8a52c2fbccc464d7561b239c443/packages/subagent/subagent-acp/src/index.ts#L141-L155)、[门禁](https://github.com/deepseek-ai/deepseek-harness/blob/477b4f420553e8a52c2fbccc464d7561b239c443/packages/subagent/subagent/src/index.ts#L643-L659)、[结果语义](https://github.com/deepseek-ai/deepseek-harness/blob/477b4f420553e8a52c2fbccc464d7561b239c443/packages/workflow/workflow-ptc/src/runtime.ts#L195-L225) | 结构化验收、artifact、成功判定与失败终态由 Fusion adapter 显式处理；不能将 `null` 自动当业务成功或完整诊断。 |
| 权限与工具 | ACP 子进程权限请求按实例 `allow/reject` 自动回答，无逐 WorkNode 审批；`allow` 选首个 `allow_once/allow_always`，默认 `reject`。child 新会话不附 MCP server，工具集来自 child 自己的配置。[权限策略](https://github.com/deepseek-ai/deepseek-harness/blob/477b4f420553e8a52c2fbccc464d7561b239c443/packages/subagent/subagent-acp/src/run.ts#L431-L452)、[会话创建](https://github.com/deepseek-ai/deepseek-harness/blob/477b4f420553e8a52c2fbccc464d7561b239c443/packages/subagent/subagent-acp/src/run.ts#L481-L493) | 必须沿用 Fusion 已冻结的权限、凭证、工具/MCP 与执行环境合同；不要以 DSH 的全局开关替代。若采用原 backend，需扩展 ACP client 的会话配置和审批转发。 |
| 持久与恢复 | `tool-workflow` 将顶层 run-start、agent-start/end、run-end 记入 Session，记录失败不影响执行；phase/log 不持久。`PtcWorkflowRun` 的脚本进程、child map 和 result 是内存中的 live handle，接口只有 cancel/dispose，没有 resume。ACP **服务端**可 resume 自己的顶层 Agent Session，但出站 backend 每节点均 `session/new` 且完成后清理，二者不能推断为 workflow DAG 恢复。[记录](https://github.com/deepseek-ai/deepseek-harness/blob/477b4f420553e8a52c2fbccc464d7561b239c443/packages/workflow/tool-workflow/src/index.ts#L90-L150)、[live run](https://github.com/deepseek-ai/deepseek-harness/blob/477b4f420553e8a52c2fbccc464d7561b239c443/packages/workflow/workflow-ptc/src/host.ts#L107-L163)、[ACP 服务端 resume](https://github.com/deepseek-ai/deepseek-harness/blob/477b4f420553e8a52c2fbccc464d7561b239c443/packages/acp/acp/src/index.ts#L239-L265) | Fusion 须持久化定义版本、节点身份、依赖、输出、外部副作用和 checkpoint，重启后依一致性规则决定重试、跳过或人工介入。 |

### 可行扩展缝

`ctx.subagents` 是具名 provider 注册表，允许多个**不同名称**的 provider，重复名称会拒绝；`start(name, request)` 在分派前检查能力。[注册表](https://github.com/deepseek-ai/deepseek-harness/blob/477b4f420553e8a52c2fbccc464d7561b239c443/packages/subagent/subagent/src/index.ts#L505-L559)、[能力门禁](https://github.com/deepseek-ai/deepseek-harness/blob/477b4f420553e8a52c2fbccc464d7561b239c443/packages/subagent/subagent/src/index.ts#L643-L659) 因此可按 CLI 注册多份 ACP 配置，或实现一个受管 Fusion provider，把冻结 WorkNode 的 runtime identity 映射到现有 ACP driver。**两种方式都仍需改 workflow child request**：目前它只有 prompt、schema、LLM provider/model，没有不可伪造的节点 ID 或 CLI runtime selector。[请求类型](https://github.com/deepseek-ai/deepseek-harness/blob/477b4f420553e8a52c2fbccc464d7561b239c443/packages/workflow/workflow-ptc/src/types.ts#L37-L47) 推荐由 Fusion 受信宿主传冻结映射，脚本只能引用白名单 nodeId；执行、权限和审计回到 Fusion adapter，而不是让模型任意传命令、cwd、环境或凭证。

### ACP 服务端不是 ACP 出站后端

`packages/acp/acp` 暴露 DSH Agent 给**外部 ACP 客户端**，支持创建、列举、恢复、关闭顶层 session，接入 MCP 和模型选择；它的 `authenticate` 直接成功、`authMethods` 为空，部署授权要由外层解决。`subagent-acp` 则是 DSH 作为**客户端**启动别的 ACP CLI，并明确只给 child 空的 client capabilities 和空 MCP 列表。不能把服务端的 resume/MCP 能力归到 workflow 出站 child。[服务端能力](https://github.com/deepseek-ai/deepseek-harness/blob/477b4f420553e8a52c2fbccc464d7561b239c443/packages/acp/acp/src/index.ts#L175-L213)、[服务端恢复](https://github.com/deepseek-ai/deepseek-harness/blob/477b4f420553e8a52c2fbccc464d7561b239c443/packages/acp/acp/src/index.ts#L239-L265)、[出站握手](https://github.com/deepseek-ai/deepseek-harness/blob/477b4f420553e8a52c2fbccc464d7561b239c443/packages/subagent/subagent-acp/src/run.ts#L481-L493)

## Fusion 接入判断

现有[Pi 运行时研究](/technical/research/pi-sol-pi-runtime-integration.md)和[动态 Workflow 一手研究](/technical/research/dynamic-workflow-primary-sources.md)需按新提交刷新。`pi-dynamic-workflow` 的 `runWorkflowScript(source, hooks)` 已有注入 `agent/parallel/pipeline` 的缝，而其默认 `createWorkflowTool` 仍固定调用 Pi 子 Agent；接 Fusion ACP 需提供自定义 hook/执行 adapter，不能只换配置。[Pi script hooks](https://github.com/milanglacier/pi-dynamic-workflow/blob/ae9846e14e9e5d070f9e6f565cee07edc8963325/src/sandbox.ts#L63)、[默认执行](https://github.com/milanglacier/pi-dynamic-workflow/blob/ae9846e14e9e5d070f9e6f565cee07edc8963325/src/tool.ts#L309) 新版还有 saved `.js` Workflow 与 `.md` agentType 入口，但 agentType 仅能表示部分角色配置，不能取代完整 WorkNode 合同。[registry](https://github.com/milanglacier/pi-dynamic-workflow/blob/ae9846e14e9e5d070f9e6f565cee07edc8963325/src/registry.ts#L88)、[agentType](https://github.com/milanglacier/pi-dynamic-workflow/blob/ae9846e14e9e5d070f9e6f565cee07edc8963325/src/agents.ts#L14-L43) 其声明的 Pi peer 范围为 `>=0.86.0 <=0.100.0`，而既有 Fusion catalog 为 0.84.2；先做版本适配。[package](https://github.com/milanglacier/pi-dynamic-workflow/blob/ae9846e14e9e5d070f9e6f565cee07edc8963325/package.json)

对 Fusion：保留用户的 Flow Template/WorkNode Registry、版本与冻结 Execution Manifest；Pi 脚本实际决定分支、并行与循环，Go 层退为节点执行及持久记录，不能与现有 DAG runner 同时对节点顺序作权威决定。Fusion 现有 runner 已按 WorkNode/model 校验并冻结执行资料，ACP driver 还有 task credential/runtime 同锁规则；因此节点执行服务必须覆盖原 DAG 的输入、产物、门禁、审批及 Git 推进，不能只包装 `driver.Execute`。动态节点身份、逐节点凭据、状态与外部副作用恢复是 Pi 和 DSH 两路线共有工作。[当前 WorkNode 运行](../../../components/control-plane/internal/bot/task/orchestration/runner_v1.go)、[当前 DAG runner](../../../components/agent-runner/internal/execution/dag/runner.go)、[ACP driver](../../../components/agent-runner/internal/driver/acp/driver.go) 此段是设计建议，不是已实现能力。

## 历史范围：完整节点控制与现场恢复（当前方案不要求）

本节保留此前完整控制要求的源码调查与设计推演。用户后续明确只考虑 Task 级暂停/恢复，WorkNode Resume 与原生现场续接不再作为本方案的必需验收项；以下相关“必须”“首期”仅属于历史完整范围。Task 控制、问答、取消和副作用一致性仍需接入，未实施 Pi 控制桥，也未删除当前产品已有 API/UI。

**此前中间方案（已被最新范围覆盖）**：只提供 Task 级暂停/恢复，不增加 WorkNode 独立暂停/继续，但 WorkNode 级 Fusion Resume 保留为“从指定节点创建新执行代次并重跑”的入口；它不要求节点先有 suspended 状态，也不等同恢复旧 CLI 进程。

| 能力 | 当前 Fusion 源码语义 | 接入动态 Workflow 的要求 |
| --- | --- | --- |
| Task 暂停（suspend/pause） | `PauseTask → controlTask` 协作中止当前执行代次，等执行退出并持久化 paused；不是冻结 CLI 进程内存。 | 宿主先关闭新节点准入，再中止/收敛在途节点并等待屏障；未完成不能显示已暂停。Pi 脚本在节点启动和结果提交边界都检查控制代次。WorkNode 独立暂停/继续不在首期范围。 |
| Fusion Resume | `ResumeStageWithConnector` 等旧代次退出后创建新 Execution Generation，从选定节点恢复执行；屏障超时返回 `ErrResumeBlocked`。 | 重建脚本逻辑执行进度，复用仍有效的完成结果，重跑目标和受影响下游。冻结脚本版本、动态分支决策、节点身份与输入证据；不能假设旧 JS Promise、ACP session 或进程内存可恢复。 |
| Restart/带纠正重跑 | Control Plane 的 `RestartStage` 已转发到 `ResumeStage`；旧 Attempt 保留，产品统一为 Fusion Resume。 | 保留兼容入口，复用统一代次与下游失效机制；动态 fan-out 中被上游新结果移除的旧实例也应 supersede，不能继续接受其回调。 |
| Ask user question | 问题持久化并绑定 Task/WorkNode/attempt/generation；答案返回原等待调用，等待不消耗节点执行预算，无关分支继续。 | 节点提问复用现有服务；如编排脚本也要提问，新增受控宿主 `askUser` hook，并绑定明确节点/控制实例。提问和审批仍分开；停止或重启后的旧问题不得自动投递到新 Attempt，答案保存、调用接收、后续执行分别展示。 |
| 停止当前 turn、补充指令 | `StopSession` 只取消当前 Agent turn；`QueueMessage` 在原生 turn 边界投递。 | 保留会话内控制，不能将它们偷换为整个 Task 重启。CLI 有真实 steer 能力才使用；能力缺失时明确排队或停止后继续，不宣称通用实时 steer。 |
| Cancel 与审批 | 当前有 Task cancel 与绑定 Attempt/证据的审批决定。 | 取消传递至编排器、节点执行和问答等待；审批阻止受影响执行，旧审批不能越过代次。保留外部副作用的确认与幂等合同。 |

当前代码证据：[暂停、取消、会话控制](../../../components/agent-runner/internal/execution/supervisor/manager.go)、[问题等待](../../../components/agent-runner/internal/execution/supervisor/questions.go)、[问题代次与持久状态](../../../components/agent-runner/internal/execution/state/questions.go)、[Restart 兼容入口](../../../components/control-plane/internal/bot/task/orchestration/manager.go)。既有语义依据：[Fusion Resume](/technical/adr/runtime-snapshot-restore-stage-resume.md)、[Workflow 提问联动](/technical/adr/workflow-chat-questions.md)。这里核查的是代码与合同，没有重新执行其测试，也不代表所有部署 CLI 均具备相同能力。

控制通道应独立于模型对话：Console/Chat 的控制命令先经 Fusion 鉴权、幂等与执行代次检查，再通知 Pi 编排宿主及节点执行器。Fusion Supervisor 继续拥有控制状态、持久事件和单写屏障；Pi 决定正常流程下一步，并服从这些控制命令。控制与编排分工不会形成两套同时推进节点的调度器。针对动态脚本，跨重启恢复需要记录可回放的节点调用及分支输入；恢复所依赖的外部观察必须受控和持久化，不能承诺任意 JS 的任意指令位置恢复。

新增验收必须覆盖：并行执行中暂停后不再启动节点；暂停请求已受理但旧 CLI 尚未退出时状态准确；Resume 不产生两个可写代次；上游重跑使动态下游失效且保留历史；等待问题时无关分支继续；重复回答幂等、停止后的晚答被拒绝；等待中进程崩溃保留问题历史而不伪造原调用恢复；旧代次迟到的结果/审批不能推进新流程。每种受支持 CLI 分别验证停止、会话继续与提问能力，不能用一个 CLI 的通过结果代表全部。

### Task 恢复与 WorkNode Resume 的实现区分

Task 恢复以暂停检查点为入口，不要求用户选节点；保留已校验的完成结果，对暂停时被中断的节点建立新 Attempt，继续原先未完成的流程。当前公开 Fusion Resume 是选定节点入口，因此 Task 恢复的自动前沿选择属于新桥接需要补齐的能力，不能宣称已有独立 API 可直接复用。人工问答如原调用已中断，仍遵守旧问题不可自动投递新 Attempt 的合同。

WorkNode Resume 的建议处理链如下：

1. 请求绑定 Task、目标节点实例、expected execution generation、幂等 command ID，以及可选 ResumeDirective。只允许当前代次已开始的节点；历史 superseded 实例和未开始节点不能作为恢复目标，模板 ID 不代替动态实例 ID。
2. Task 若仍在执行，先关闭新节点准入，中止并等旧代次全部写入者退出；Task 已暂停或终态时复验屏障。失败保持原状态并返回 resume blocked，不能并行启动新代次。
3. 计算失效集合：目标节点、依赖其数据/代码/控制决策的下游，以及建立屏障时被中断的节点和它们的下游。已完成且无关联、输入和工作区证据仍有效的分支可复用。显式追踪共享代码依赖，不能仅凭图上看起来并列就推断互不影响。
4. 保存不可变 Resume 记录，创建新 execution generation；失效的旧 Attempt 标为 superseded，有执行记录的节点增加 Attempt。刷新需要的凭据，保留原 Flow/WorkNode 发布版本；用户纠正默认仅注入目标节点，后续节点消费新输出。
5. 以同一冻结脚本重建编排：有效节点调用从已验证 journal 返回结果，失效节点调用经 ACP 启动新 Attempt，后续分支据新结果重新计算。这里重放的是编排和记录，不重新执行有效节点的外部操作，也不跳转到任意 JavaScript 行。
6. 对动态展开保存稳定调用位置、业务 item key、循环轮次和节点实例身份，并显式记录输入与控制依赖；不能以并发完成顺序或显示名称识别节点。新分支替代的旧实例保留历史但不再运行，旧代次迟到事件被拒绝。无法追踪的任意脚本依赖不承诺精确局部 Resume，首期采用从受控 Flow 定义生成的脚本。

例如：A 分析后生成 B1/B2 两个修复实例，C 汇总两者。用户 Resume B1 时，复用 A；B1 和 C 重跑；B2 仅在已完成且证据仍有效时复用。若 B2 当时正在执行并被全局屏障中断，它也需要新 Attempt。若 Resume A 导致只剩 B1/B3，则旧 B2 不得被再次调度。Push、PR、部署等已发生的副作用按既有 Preflight/幂等规则处理，历史操作不会自动撤销。

当前可复用基础是 [Runner.Resume](../../../components/agent-runner/internal/execution/dag/runner.go) 和 [applyTransition](../../../components/agent-runner/internal/execution/dag/transition.go)：后者已有代次递增、目标/被中断节点及下游失效、superseded 历史与目标指令注入。动态执行图、稳定实例身份、有效 journal 回放及 Task 自动恢复前沿是新增工作，静态 DAG 的实现不能原样覆盖这些语义。

### WorkNode 上下文现场恢复是独立的必需能力

用户进一步指出：恢复流程位置之外，还必须恢复 WorkNode 原有上下文现场。前述“有效节点结果回放 + 失效节点新 Attempt”只解决编排推进，不能宣称已保留中断节点的对话、工具执行记录和未完成文件修改。

当前源码存在明确缺口：ACP `Driver.Execute` 调用 `client.NewSession`；Git `PrepareAttempt` 从 Task 分支 HEAD 创建新的 Attempt worktree，而非从目标旧 Attempt 的完整现场创建；`materializeStageContext` 注入冻结任务上下文，但不等价于旧原生对话。Pi adapter 自身已有 `loadSession`，能以 `--session <file>` 加载原生 Pi session，Workflow Runner 尚未接入该路径。Runtime archive 中的 `session-content` 是记录内容，不能据此推断所有 CLI 的原生恢复文件已被保存。[Workflow session 创建](../../../components/agent-runner/internal/driver/acp/driver.go)、[Attempt worktree](../../../components/agent-runner/internal/workdir/git_worktree.go)、[Pi 原生 session 加载](../../../libraries/agentruntime/npm/pi-acp/src/agent.ts)、[Runtime 归档](../../../components/agent-runner/internal/execution/supervisor/runtime_archive.go)

建议为每个 WorkNode Attempt 建立版本化的恢复检查点，包含四类关联证据：

| 现场 | 必须保存/恢复的内容 | 边界 |
| --- | --- | --- |
| 定义与输入 | Flow/WorkNode 版本，原始任务与节点指令，上游输入及 digest，模型/runtime/adapter 配置，Skills/MCP 版本 | 使用本次恢复选定的冻结证据；授权与凭据重新校验，不从归档直接恢复旧 Secret。 |
| 工作区 | 基线 revision、当前文件内容、暂存/未暂存修改、需要保留的未跟踪文件及产物 | Git commit 或结果文件不能覆盖全部现场；忽略文件按明确归档策略处理，排除缓存和凭据。恢复到隔离工作区并验证内容。 |
| Agent 会话 | 原生 session ID、持久化文件/索引、有效分支或压缩状态，以及可读取的消息/工具结果记录 | 保留对应 CLI 支持的持久上下文；展示事件和摘要不能冒充原生 session。模型服务端缓存、隐藏状态和进程内存不承诺恢复。 |
| 执行位置 | Attempt/generation、已确认完成的工具结果、待问问题、审批状态、外部副作用回执 | 检查点必须有一致截止位置；取消途中未确认完成的操作记录为未知或中断，先核对结果，不盲目重放。 |

暂停路径先关闭调度与写入，等待原生调用停止/刷盘，再完成文件和会话检查点的关联提交；正常节点边界也保存检查点，避免依赖被强制终止的 Agent 临时生成总结。异常退出只能保证恢复到已提交且校验通过的检查点，不能宣称保住最后一个未落盘 token 或未确认写入。

恢复采用显式模式：

- **原生上下文续接**：同一 CLI、兼容会话格式与工作区条件下，恢复检查点中的文件现场，并加载原生 session；补充本次 ResumeDirective。Fusion 可创建新 Attempt/generation 记录执行，Agent 仍携带原有对话上下文，两种身份不必相同。为保持旧 Attempt 不可变，需使用已验证的会话分叉/导入机制，或保留不可变旧会话快照并记录后续追加段；不能假定复制 session 文件、替换 cwd 就一定有效。
- **上下文重建**：CLI 不支持恢复、原生文件缺失或用户切换 CLI 时，以新 session 加载原始目标、关键决策、相关消息/工具结果、文件修改和已验证进度；全文证据可按需读取。必须显示这是重建模式，不声称完整无损续接；摘要只能作为入口，不能是唯一恢复资产。要求原生续接时，恢复失败应明确阻塞，不能静默从头重跑。

Task 暂停后继续和用户从某 WorkNode 追加纠正，优先尝试从其有效检查点续接；从节点起点重新计算则使用该节点冻结输入基线。若上游输入已改变，旧会话包含过时结论，不能直接作为仍有效上下文续接：需明确标记失效并重建/重算。文件基线和会话必须来自同一恢复点，防止“记得旧文件、实际打开新文件”。

首期真实验收应覆盖：Agent 已修改文件且尚未提交时暂停，再恢复后能准确识别已有修改与已做决策；已完成工具不重复执行；问答和未知副作用不被错误回放；原生 session 缺失时准确报告模式或阻塞；不同 CLI 分别验证加载能力及 cwd/版本约束。Pi 已有 adapter 入口不等于这条完整 Workflow 路径已经实现。

## 历史完整控制范围下的维护成本比较

用户增加了持续接入 DeepSeek、Qwen、Kimi Code 等原生 Agent CLI 的维护目标。对此，编排与 CLI 适配应分别判断；下表为基于已查源码的工程评估，没有工时基准或迁移原型证据。

| 维度 | 保留 Fusion 编排 | Pi 动态工作流作为核心 |
| --- | --- | --- |
| 流程推进 | Go Runner 基于冻结 WorkNode 及依赖推进，状态与控制在现有合同内 | JS 脚本推进，需将执行与控制状态桥接回 Fusion |
| 动态编排 | 当前静态 DAG 需要扩展运行期节点登记、条件/循环等能力 | 可复用脚本分支、parallel/pipeline；需要可恢复的受控调用记录 |
| 模板与节点 | 继续使用原定义和编辑合同 | 增加定义到脚本编译器、版本锁与动态实例映射 |
| 暂停/Resume/问答 | 复用既有实现，但原生 session/完整现场恢复缺口仍要补 | 保留同样的 Fusion 控制合同，还要处理脚本宿主与节点执行器的同步 |
| 增加 CLI | 扩展 runtime adapter 与能力验证，原则上不改调度器 | 同样扩展 runtime adapter；正确分层时也不应修改 Pi 脚本。Pi 本身不减少这部分工作 |
| 后续升级 | 维护自有调度和 CLI 适配，动态能力演进由团队承担 | 同时维护自有控制/恢复、Pi 依赖或 fork、编译和桥接；上游改动可能增加回归范围 |

现有代码已有 `AgentRuntimeCatalog` 和 ACP driver 的 adapter map，但 `ACPConfig` 仍按 Codex/Claude/Pi 固定字段展开，`DefaultAdapters` 和原生配置物化包含具体 CLI 分支。因此新增 CLI 尚不是单纯填一条配置。优先把启动、认证配置、会话加载/检查点、模型选择、MCP/提问能力及退出确认隔离到可注册的 runtime adapter；通用 ACP 传输和节点执行合同复用。能力以运行时协商与固定版本测试共同确认，不能用 CLI 名称推断。相关源码：[Catalog](../../../contracts/runner/v1/agent_runtime_catalog.go)、[ACPConfig](../../../components/agent-runner/internal/execution/runtime/acp.go)、[DefaultAdapters](../../../components/agent-runner/internal/driver/acp/driver.go)、[原生配置](../../../components/agent-runner/internal/execution/runtime/native_config.go)。

2026-09-27 核查官方资料，Qwen Code 提供 `qwen --acp`；Kimi Code CLI 提供 `kimi acp`；DeepSeek Harness 提供 `dsh-acp` server，可通过仓库 launcher 的 `pnpm dsh --profile acp` 启动。它们可作为 Fusion ACP 接入候选，无需先更换 workflow 引擎。这里只确认入口，不代表 Fusion 已完成安装、认证、暂停/恢复或问答 E2E。[Qwen 架构](https://github.com/QwenLM/qwen-code/blob/main/docs/developers/architecture.md)、[Kimi ACP](https://github.com/MoonshotAI/kimi-cli/blob/main/docs/en/reference/kimi-acp.md)、[DSH ACP](https://github.com/deepseek-ai/deepseek-harness/blob/master/packages/acp/acp/README.md)。这些文档链接跟随上游分支，实施时需要重新锁定版本。

ACP 接口一致不代表 session 格式及恢复能力一致。例如 DSH ACP 文档声明可加载会话，但不支持 fork 和 transcript replay；Kimi 文档说明创建/加载 session 前执行认证检查。模型 API 兼容与原生 Agent CLI 兼容是两项工作；用 Pi 调用某厂商模型不等于运行该厂商自己的 CLI。

**此前针对完整节点控制/现场需求的建议为保留 Fusion 编排；该前提已因最新范围收敛而变化，当前建议见下一节。** 若后续明确要求用户直接编写复杂 JS workflow，或原型证明脚本执行能显著降低动态编排维护成本，再引入 Pi 作为可选执行模式；这时仍共享同一节点执行/控制层，每次 run 只有一个正常流程推进权威。该建议是本轮评估结论，尚未获得实施选型确认。

## 当前范围：仅 Task 级暂停/恢复

用户现已明确：只考虑 Task 级暂停/恢复，WorkNode 级 Resume 不再考虑；同时必须保留 Flow Template 与 WorkNode 的自定义、复用、沉淀与 Marketplace 资产化。该范围确认不等于授权删除当前 API/UI，也不等于已批准引擎迁移。

需要同时明确恢复强度：如果取消指定节点回退/纠正重跑，并接受 Task 恢复以“重新执行编排、复用有效完成结果、被中断子任务重新运行”为合同，则精确下游失效、任意节点定位和原生 Agent 无损现场续接可以退出首期范围。在此条件下，Pi 编排核心与原始用户目标更吻合，值得优先验证；此前优先自有 Runner 的建议针对更强的节点控制/现场合同。若只是删除节点 Resume 按钮，仍要求 Task 恢复无损续接每个 CLI 的原生会话，主要适配复杂度仍在，不能据此宣称简化完成。

2026-09-27 重新核对 Claude 官方文档：其 UI 已提供停止/重启选中的运行 Agent，不能说完全没有子 Agent 控制；但停止整个 run 后重启 workflow 时，完成调用回放结果，在途调用从头运行，失败或调用 prompt 变化还会使按启动顺序位于其后的调用重跑。这不同于 Fusion 任意已完成 WorkNode 带 Directive 精确恢复现场的合同。官方同时列明不支持普通运行中用户输入，Fusion 的 ask-user 仍需自行保留接入。[运行控制与恢复](https://code.claude.com/docs/en/workflows#resume-after-a-pause)、[限制](https://code.claude.com/docs/en/workflows#behavior-and-limits)。

Pi 本次核对版本按调用 hash 缓存成功结果，重新运行脚本时复用匹配缓存；它没有现成的任意 Fusion WorkNode 现场恢复。Pi 的匹配缓存策略与 Claude 的启动顺序失效策略也不相同，不能混称同一算法。[Pi journal](https://github.com/milanglacier/pi-dynamic-workflow/blob/ae9846e14e9e5d070f9e6f565cee07edc8963325/src/journal.ts)、[调用回放](https://github.com/milanglacier/pi-dynamic-workflow/blob/ae9846e14e9e5d070f9e6f565cee07edc8963325/src/tool.ts#L250)。

该简化方案建议保留自定义 Flow Template/WorkNode、动态脚本编排、ACP 多 CLI、Task 控制和受管问答；首期暂停可在节点边界收敛：关闭新节点准入，在途节点完成后暂停。需要立即停止时取消在途调用，下一次恢复按重试语义处理。两者必须在状态和交互上区分；节点等待用户时允许回答或取消，不能让暂停机制造成无法解除的等待。即使不恢复原生上下文，部分文件修改和外部副作用仍需核对或隔离，不能从缓存策略推断重复操作安全。

验收重点缩小为模板转换、跨 CLI 调用、关闭节点准入、问答等待、有效结果复用和中断子任务的安全重试。是否比继续扩展自有动态调度器更省维护，需要以这条精简链路的真实原型判断；目前不作已验证工时结论。

## 当前建议：脚本直接作为 Flow 资产，Marketplace 提供可引用依赖

用户进一步否定“Fusion YAML 定义 → 编译为 Pi workflow”的额外转换层，提出直接以 Pi dynamic workflow 脚本为唯一流程定义。该方向可行，更新本研究的建议；此前 YAML 编译方案不再作为当前推荐。此处覆盖的是候选新引擎的创作合同，不代表已迁移存量 YAML、删除 API，或完成引擎选型实施。

### 定义权威与资产形态

- **Flow Template**：唯一执行源为 `workflow.js`，直接运行保存和发布的源码。名称、说明、输入 Schema、所有者、版本和摘要属于资产元数据；平台生成的依赖锁和运行记录属于派生资料，不另存可编辑的流程图或 YAML 控制流。
- **WorkNode**：可复用 Agent 执行定义，经 `agent()` 引用；不必把每个节点都包装成子 workflow。可采用 Pi agentType 的 Markdown 正文与 frontmatter 形式，再由 Fusion 扩展输入输出、Skill/MCP、CLI 能力及完成合同；这是待设计的资产格式，不能声称原生 Pi 已支持全部字段。已有 WorkNode 可先由资产读取器解释，长期只保留一个内容权威，不并行维护可编辑的 YAML 和 Markdown。
- **Skill / MCP**：仍是独立版本化资产。脚本引用其身份，运行时提供原始 Skill 文件与适配后的 MCP 连接；不把 Skill 正文反复复制进脚本或要求作者在脚本中拼装认证配置。

用户已明确不支持画布编辑，以脚本源码和智能助手协作完成创作。这改变 [旧 Flow 创作 ADR](/technical/adr/fusion-flow-worknode-design.md) 的 YAML 权威和 DAG 双向编辑前提；不预留脚本子集的拖拽编辑，也不为画布可逆转换限制编排表达。画布仅为只读运行投影，展示已产生的实例、依赖、状态与产物；不承诺静态分析提前还原任意 JS 全部拓扑。Marketplace 和版本管理仍由 Fusion 管理，不要求另造编排 DSL。

建议复用现有右侧智能助手与 Design Session：绑定当前 Flow Draft 和 revision，按用户意图检索资产、读取精确定义并形成脚本修改；展示源码差异、变更说明及校验结果。助手与人工编辑同一份脚本，通过 revision CAS 防止覆盖并行修改，保留撤销和历史。语法、资产依赖、输入输出与运行时兼容性校验不能冒充真实试运行；试运行绑定具体草稿 revision，保存不自动发布，发布生成不可变版本，在途 Task 不跟随草稿变化。WorkNode 可由同一协作方式编辑其独立定义。以上编辑集成尚未实施。

### 生成时发现，执行时装配

生成 Agent 按任务需求先查询可见的已发布 Flow，适合则复用其脚本；否则查询 WorkNode、Skill、MCP，并读取候选的精确版本完整合同，再选择资产和生成脚本。判断依据包括用途、输入输出、CLI/模型能力、工具协议与执行环境，不凭名称决定。现有 `planningasset.ToolProjection` 已提供四类资产各自的 Search/Get 共八个入口，可复用发现边界；当前 Flow 返回结构化内容，需增加脚本内容读取和版本类型，不能宣称现有 Planner 已可生成这种脚本。[工具投影](../../../components/control-plane/internal/bot/planning/assettools/tool_projection.go)、[资产读取](../../../components/control-plane/internal/bot/planning/assettools/service.go)

生成器拿到资产的真实身份、版本和摘要后，把引用写进脚本中的静态资产表或受控调用参数。发布/执行准备阶段解析这些引用、递归解析 WorkNode 的 Skill/MCP 依赖，生成与源码 digest 绑定的不可变依赖锁；不是把脚本转换成另一种流程定义。任意 JS 的依赖无法靠扫描穷尽，首期要求资产引用可静态枚举，运行时 hook 仍检查每次请求属于锁定集合。动态数据可以决定使用哪个已锁定 WorkNode，但不能拼接任意名称读取新的未锁定资产。未来如需要运行中检索新资产，须作为显式能力扩展并追加锁定记录；Task 恢复复用已记录选择，不能重新检索 latest 改变现场。

在执行 `agent()` 时，Fusion 宿主读取 WorkNode、校验输入和运行时能力、装配该节点所需 Skill、绑定 MCP 与凭据，然后通过 ACP 调用目标 CLI。节点自带依赖与调用侧追加依赖有明确规则：首期追加允许去重，相同资产不同版本或不兼容设置显式报错；不隐式覆盖已发布节点的完成合同。凭据由当前执行身份绑定，不进入脚本或公开 Release；不同 CLI 的 Skill 安装、MCP 支持仍由 adapter 负责，ACP 不保证这些行为天然一致。

以下仅为拟议 Fusion 扩展接口示意；`agent/parallel/args` 沿用 Pi 形式，`worknode/skills/mcp/runtime/key/input` 是待实现扩展，资产标识为示例，并非 Pi 原生字段或已发布资源：

```javascript
const assets = {
  review: "worknode:module-review@1.2.0",
  style: "skill:project-style@2.0.0",
  docs: "mcp:internal-docs@1.0.0",
};

return await parallel(args.modules.map((module) => () =>
  agent(`审查模块 ${module.name}`, {
    key: `review:${module.id}`,
    worknode: assets.review,
    input: { module },
    skills: [assets.style],
    mcp: [assets.docs],
    runtime: "qwen-code",
  })
));
```

引用在受信解析器中绑定稳定 asset ID、scope、精确版本与 digest。这里的 `runtime` 只是所需 CLI profile，目标环境支持并获授权后才能运行；不接受脚本任意提供系统命令、Secret 或权限提升。`key` 区分循环中的独立调用，重试代次由宿主管理，不能用同 prompt 的缓存 hash 替代实例身份。没有适合的 WorkNode 时仍可使用内联 prompt/schema 和已选 Skill/MCP，不强制先创建节点资产。

### 沉淀、控制与待验证边界

沉淀直接从本次脚本创建 Flow Draft，参数化 Task 特定值，保留规则与精确资产引用；无需将运行图反向转换成模板。单个内联执行定义可提取为 WorkNode Draft，移除闭包中的任务值并显式声明输入；提取不自动改写原 Flow 或发布。成功运行是来源证据，参数化后仍需验证；有失败的脚本也可保存草稿供修正。发布、可见性和权限沿用 Marketplace 合同。

Task 暂停/恢复继续由宿主控制节点准入和在途调用，恢复固定源码、输入、依赖锁与已完成调用结果。脚本中的外部读取、用户问答及副作用应经过可记录的宿主接口；仅固定脚本并不足以保证恢复时作出相同分支选择。首期不提供 WorkNode 独立 Resume。Pi 默认 `node:vm` 不是不可信 Marketplace 脚本的安全隔离边界，仍需任务级进程/环境隔离；这是发布脚本直接执行的必要集成边界。[脚本 hooks 与隔离说明](https://github.com/milanglacier/pi-dynamic-workflow/blob/ae9846e14e9e5d070f9e6f565cee07edc8963325/src/sandbox.ts)

Marketplace 模板通过显式操作加入执行库，详见[Marketplace 与执行库边界](/technical/adr/marketplace-asset-ownership-promotion.md#定义身份与执行库)。需验证真实资产发现 → 精确依赖解析 → 脚本运行 → Skill/MCP 装配 → ACP 跨 CLI → Task 恢复 → 草稿沉淀的完整路径。本文未实现或运行该路径。

## 结论与验证门槛

源码层面可行，尚无原型或 E2E。按当前仅 Task 控制、保留资产复用与动态编排的范围，建议优先验证 Pi 受控 fork 或 `runWorkflowScript` hooks 接 Fusion 节点执行服务及既有 ACP；Marketplace 的保留不要求继续自研整个调度器。Task 恢复推荐采用有效完成结果回放、中断调用重试，不能宣称原生会话无损续接；DSH 可作为备选，但不能因为自带 ACP backend 就推断改造量更小。若采用 DSH，优先做受控节点路由与 Fusion provider，再补定义版本、状态恢复和输出验收；保持现有权限体系为权威。PoC 至少验证两种不同 Agent CLI 的同一 Flow、逐节点权限/工具集、结构化输出与产物、取消和进程崩溃后的副作用处理。本文只有源码分析，没有这些 E2E 证据。

建议最小验收链为用户自定义的「分析 → 按分析结果动态并行修复 → 复核」：三个步骤引用发布的 WorkNode，至少使用两个不同 CLI。验证 Flow/WorkNode 经草稿、发布、Marketplace 精确版本解析、脚本直接加载后真实运行；参数化复用与动态实例展开正确，发布模板后无需重新由模型生成流程即可重跑；不同节点使用各自冻结的配置；动态实例与原模板可追溯；失败、取消、审批和进程中断均能准确回读。先证明这条链路，再评估旧模板迁移与完整 Console 动态视图，不能用纯文本 mock 返回值替代真实 ACP 验收。

Fusion 源码核查基线为 `85019abc1cdc277ed0f1aa9b7ee4643b399b94b2`，工作区另有本任务未修改的 Planner/Eino 测试与实现改动。CodeGraph 索引同步状态 `complete`；关键链路为 `buildExecutionManifest → manifestStageModelRuntime → Runner.run → ACP Driver.Execute/enforceModelLock`。本文是方案研究，不是迁移、部署或跨 CLI 能力已交付的记录。
