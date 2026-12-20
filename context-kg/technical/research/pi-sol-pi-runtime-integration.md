---
type: Technical Research
title: 开发机与 Workflow 引入 Pi 及 SoL-Pi 默认模式调研
description: 核对 Pi 和 SoL-Pi 官方源码、Fusion ACP 接入点及默认效率配置的实施门禁。
tags: [pi, sol-pi, development-environment, workflow, acp]
status: draft
updated: 2026-09-13
sources:
  - resource: https://github.com/NVlabs/SoL-Pi/tree/d7ecfc089944f0d04b80122a0a9a6ca0d786f3d0
    title: SoL-Pi 调研源码快照
  - resource: https://github.com/earendil-works/pi/tree/v0.84.2/packages/coding-agent
    title: Pi 0.84.2 官方文档与源码
---

# 开发机与 Workflow 引入 Pi 及 SoL-Pi 默认模式调研

> 历史研究：SoL-Pi 默认方案已被 [Pi 原生运行时决策](/technical/adr/pi-native-runtime.md) 取代，以下建议仅反映当时研究。

## 模型目录导入补充

Pi 支持自定义模型 ID，但不保证任意模型可使用任意协议。依据：[Pi 0.84.2 模型配置](https://github.com/earendil-works/pi/blob/v0.84.2/packages/coding-agent/docs/models.md)、[自定义 Provider](https://github.com/earendil-works/pi/blob/v0.84.2/packages/coding-agent/docs/custom-provider.md)。

| Fusion 协议 | Pi API 标识 |
| --- | --- |
| `anthropic-messages` | `anthropic-messages` |
| `openai-responses` | `openai-responses` |
| `openai-chat-completions` | `openai-completions` |

建议由 Fusion 的 Catalog、Profile 和冻结 ModelLock 自动投影 models.json，或由 SDK 使用同一转换器注册 Provider。投影实际 model ID、生效 Base URL、选定 API，以及有可靠来源的 contextWindow、maxTokens、输入模态、推理和价格能力；不能凭 Pi 缺省值伪造模型能力或引入平台固定额度。Key 使用环境引用，例如 `apiKey: "$FUSION_DEVELOPMENT_AGENT_CLI_PI_API_KEY"`，不写明文。

每个有效 Pi 模型条目只有一个 API 选择，不能直接塞入 supportedProtocols 数组。先取模型支持集合与已验证 Pi 协议集合的交集，再按明确策略或用户选择冻结一种。需要呈现同名模型的多协议路由时，使用独立 Provider 命名空间和平台稳定身份，实际发送的 model ID 保持上游 ID。不按模型名称猜协议，也不在失败后跨协议自动重放。

自定义端点还须验证认证、streaming、工具调用与结果回传、取消、推理参数和错误终态。Pi 内置适配器未覆盖的私有协议需要额外 Provider 扩展实现。SoL-Pi reducer 单独使用同一授权投影机制，不能将 Pi 内置 OAuth Provider 名等同于 Fusion Gateway ID。

## 结论与范围

可以引入。建议新增 `pi` 运行时，以原版 Pi 加载 SoL-Pi 扩展作为默认配置组合。用户已表达这一目标；本报告没有把具体开关、ACP 实现选型或全平台默认运行时切换视为已确认决策。SoL-Pi 不是模型、Workflow 引擎，也不替代 Fusion 的 DAG 编译、权限、产物验收和恢复合同。

本轮仅完成公开资料和当前工作区源码调研，不安装 Pi、不执行第三方安装脚本、不调用真实模型、不提交或部署。Fusion 基线 HEAD 为 `7379915d`，工作区有其他任务未提交改动，以下源码结论以读取时的磁盘内容为准。

## 上游事实

- [SoL-Pi README](https://github.com/NVlabs/SoL-Pi/blob/d7ecfc089944f0d04b80122a0a9a6ca0d786f3d0/README.md)：独立扩展，使用未修改的 Pi；要求 Node.js ≥22.19，主要测试版本为 `@earendil-works/pi-coding-agent@0.84.2`。没有本地 GPU 前置要求；本地模型另有服务资源要求。
- [包清单](https://github.com/NVlabs/SoL-Pi/blob/d7ecfc089944f0d04b80122a0a9a6ca0d786f3d0/package.json)：版本 `0.1.0`、`private: true`，通过 Pi 包接口加载 `src/sol-pi/index.ts`。不能把它当作已经发布的通用 npm 稳定版本。生产镜像应锁定源码 commit、Pi、适配器及依赖摘要，避免启动时拉 main。
- [许可证](https://github.com/NVlabs/SoL-Pi/blob/d7ecfc089944f0d04b80122a0a9a6ca0d786f3d0/LICENSE)：MIT；分发保留许可及第三方声明。
- [Pi 官方说明](https://github.com/earendil-works/pi/blob/v0.84.2/packages/coding-agent/README.md)：支持交互 TUI、print/JSON、RPC 和 SDK；会话使用树形 JSONL。MCP 与权限弹窗不在内核内置能力中，需扩展接入。因此“原版能运行”不等于已满足 Fusion 平台工具和审批合同。

## 默认模式应如何表达

建议在产品中保持一个 Pi 运行时，另存可审计的 SoL-Pi 配置版本；不要把效率配置混进现有 `default/plan` 工作模式。选择 Pi 后默认加载 SoL-Pi，不自动改变既有 Codex/Claude 会话，也不把 Workflow 规划器全部换成 Pi。

| 机制 | 实际作用 | 对 Fusion 的要求 |
| --- | --- | --- |
| Action Fusion | 替换 edit/write，可在同一调用附带 `then_run` 验证命令 | 权限判断必须检查内嵌 shell；文件已改但测试失败须完整呈现，不能只按工具名授予写文件权限 |
| ObservationPack | 大结果投影为句柄，原文保留，支持 `obs_recall` 分页 | 会话 JSONL 与证据目录一起持久化；恢复后句柄仍可用，按 User/Conversation 或 Task/Attempt 隔离 |
| Evidence-Preserving Reducer | 用额外模型精简诊断日志，并校验引用来自原文 | 显式冻结 reducer 模型路由和授权；额外调用纳入 usage/cost/trace，失败回退原日志 |
| Online Context Compact | 在完成计划步骤边界按窗口压力及经济估算触发原生压缩，之后续跑 | 终态等待整个续跑结束；压缩中的 idle 不能触发停机；取消不能恢复执行 |

机制依据：[配置](https://github.com/NVlabs/SoL-Pi/blob/d7ecfc089944f0d04b80122a0a9a6ca0d786f3d0/docs/configuration.md)、[兼容性](https://github.com/NVlabs/SoL-Pi/blob/d7ecfc089944f0d04b80122a0a9a6ca0d786f3d0/docs/compatibility.md)、[安全与归档](https://github.com/NVlabs/SoL-Pi/blob/d7ecfc089944f0d04b80122a0a9a6ca0d786f3d0/SECURITY.md)。

上游普通缺省是四项全关；README 提供仅开前两项的保守配置，而 [受管安装协议](https://github.com/NVlabs/SoL-Pi/blob/d7ecfc089944f0d04b80122a0a9a6ca0d786f3d0/agents-install.md) 提供四项全开的验收流程。两者用途不同。建议将四项全开作为完整目标，但首次接入可先验证前两项，再通过 reducer 与压缩续跑门禁后启用后两项；不能把“安装成功、开关为 true”报告成四项都实际生效。

配置取受信项目 `.pi/sol-pi.json`，否则取 Pi agent directory 下配置，再退回内置缺省；项目文件整份替换全局文件，不合并。受管运行需要校验最终生效文件及摘要，项目配置的覆盖策略需在实施设计时明确。SoL-Pi 无专属环境变量；模型 URL/Key 由 Pi 配置管理，不能放进 sol-pi.json。

`cacheWriteReadRatio=12.5` 是上游缺省的压缩决策参数，不是 Fusion 网关价格，也不是节省比例；它不会随会话换模型自动更新。应依据实际模型缓存成本策略生成。未配置 reducer 路由会使用上游内置 `openai-codex/gpt-5.6-luna`，不能假定它就是主模型或平台最低价模型。依据：[reducer 默认配置源码](https://github.com/NVlabs/SoL-Pi/blob/d7ecfc089944f0d04b80122a0a9a6ca0d786f3d0/src/sol-pi/extensions/evidence-preserving-reducer/config.ts)。同一源码还限制单次 reducer 输入、输出及超时；这属于上游精简器行为，不能宣称全开配置就是全链路无限调用。

## Fusion 当前接入面

| 边界 | 已核对源码 | 需要补齐 |
| --- | --- | --- |
| 开发机终端 CLI | [Adapter Registry](../../../libraries/agentcli/adapter.go)、[现有配置生成](../../../libraries/agentruntime/configure.go) 仅注册 Codex/Claude | pi 配置 Adapter、协议映射、平台 Profile、配置 generation 与凭据环境注入 |
| 镜像 | [Dockerfile](../../../Dockerfile) 的 workflow-runtime 已基于 Node 24 | 固定 Pi/SoL-Pi/适配器版本，构建时验版本和扩展加载，覆盖开发机与 Workflow 镜像 |
| 共享目录 | [Runtime Catalog](../../../contracts/runner/v1/agent_runtime_catalog.go) 只有 codex/claude | 新增 pi；只声明实际验证的模型协议和工作模式；避免靠排序决定新增默认行为 |
| 开发机会话 | [Control Plane 转发](../../../components/control-plane/internal/bot/chat/development_session.go)、[Session Manager](../../../components/agent-runner/internal/agentsession/manager.go) | pi 进程启动、配置、认证、模型锁、会话恢复、MCP、权限和事件映射；当前部分逻辑将非 Claude 视为 Codex，不能只加目录项 |
| Workflow 执行 | [ACP Driver](../../../components/agent-runner/internal/driver/acp/driver.go)、[原生配置](../../../components/agent-runner/internal/execution/runtime/native_config.go) | pi adapter 注册、命令和独立 HOME、完成指令物化、产物 gate；当前原生配置按协议生成 Codex/Claude 文件，不适用于同协议下新增 Pi |
| Flow 规划 | [RuntimeAgent](../../../components/control-plane/internal/bot/planning/runtime_agent.go) | 建议保留既有分阶段规划和冻结边界；本轮目标是让 WorkNode 可选择 Pi 执行 |

现有模型/运行时锁之外，建议冻结 SoL-Pi commit、有效配置摘要和 reducer 模型/凭据 revision。Pi 的内部续跑轮次隶属同一平台 Turn/WorkNode Attempt，不自动创建新的用户请求。上游计划工具也不等于 Fusion 的 DAG，不能相互替代。

与既有 [ACP 运行时合同](../adr/acp-stage-agent-runtime-and-runner-state.md)、[开发机 CLI Profile](../adr/development-agent-cli-profile-and-materialization.md) 保持一致；恢复不能只备份聊天正文而遗漏 SoL-Pi 原文归档。

## ACP 适配路线

优先验证统一 `Fusion ACP → Pi SDK/RPC → SoL-Pi` 适配层，复用现有 Console 与 Runner。建议优先验证 Node/TypeScript SDK 路线，再与 RPC 对照；最终在最小集成验证后决定，研究阶段不自建第二套完整 Agent 内核。

2026-09-26 决策已收敛为统一 Pi CLI RPC，ACP 仅做协议转换；本机使用本机登录与配置，平台保留隔离模型及 SoL-Pi（历史方案），详见 [Pi 运行时 ADR](../adr/pi-native-runtime.md)。上段保留为研究阶段的候选路线，不再作为实施选择。

现成候选并非等价替换：

- [svkozak/pi-acp](https://github.com/svkozak/pi-acp)：通过 `pi --mode rpc` 桥接，作者明确定位 MVP；README 的 Limitations 明确 MCP 参数只保存，未传给 Pi。因此直接采用会使 Fusion 平台 MCP 能力缺失。
- [victor-software-house/pi-acp](https://github.com/victor-software-house/pi-acp)：SDK 嵌入路径、要求 Node 24，是可评估候选；未验证其与 Pi 0.84.2、SoL-Pi 和 Fusion 权限模型的完整组合。
- [regadas/pi-acp](https://github.com/regadas/pi-acp)：独立 RPC fork，调研时说明尚未发布 npm/ACP Registry；不能把同名上游安装结果当作该 fork。

关键时序已由 SoL-Pi 官方文档解释：边界压缩会先停止当前 run，等待 `agent_settled`，压缩成功后通过隐藏消息 `triggerTurn:true` 续跑；settlement barrier 明确覆盖独立 print/JSON 调用。另外，上游使用真实 AgentSession、模拟模型的[测试](https://github.com/NVlabs/SoL-Pi/blob/d7ecfc089944f0d04b80122a0a9a6ca0d786f3d0/tests/online-context-compact-agent-session.test.ts)验证 `await session.prompt()` 等待一次或连续两次压缩后的最终回复，这支持优先试验 SDK 路线，但不是 Fusion ACP 或真实模型 E2E。Pi [RPC 文档](https://github.com/earendil-works/pi/blob/v0.84.2/packages/coding-agent/docs/rpc.md)中的 prompt 成功响应只表示接受请求，结果通过事件异步返回。自定义 SDK/RPC/ACP 桥与其他异步扩展组合仍需集成测试。不能看到第一次 agent_end、idle 或文本输出结束就完成 WorkNode。

## 实施顺序与验收

1. 构建可复现 Pi+SoL-Pi 包，验证终端交互、网关配置、有效开关和归档；保留原版 Pi。
2. 打通统一 ACP adapter：正文、工具、结构化失败、取消、计划、上下文、模型选择、MCP 和权限。主会话、侧聊和每个 WorkNode 的私有状态分别隔离。
3. 接入 Workflow 冻结与产物门禁，再用真实任务覆盖失败、重试、断连/重启、压缩续跑和恢复句柄。
4. 对相同模型、仓库基线和任务分别运行原版 Pi、前两项机制、全开机制；记录成功率、产物正确性、主模型/reducer/压缩总 token 与成本、延迟、召回准确性。无数据前不承诺节省比例。

最低门禁：Action Fusion 的 then_run 审批不会绕过 shell；MCP 调用实际到达平台授权执行器；取消压缩和续跑不会执行后续写入；归档随持久盘恢复；错误不能以正常 end_turn 掩盖；全开 reducer 路由实际可用且可计量；通过产物校验后才成功。涉及 Console 时另按项目要求做四档 production 浏览器验证。

## CodeGraph 摘要与证据边界

- 索引：项目根目录执行 sync 成功，state=complete，2171 files、34135 nodes、110357 edges。
- 场景：开发机会话与 Workflow 原生 Agent CLI ACP 执行链定位。
- 入口：`DefaultRegistry`、`RuntimeAgent.Propose`、`Worker` 的开发机会话调用、`Driver.DefaultAdapters`。
- 关键链路：开发机 Profile → 配置 Adapter → 私有原生配置；会话 Worker → RunAgentSession → ACP；Workflow 冻结 → Runner ACP Driver → 产物 gate。
- CodeGraph 首轮语义结果未完整覆盖 Session Manager、运行时目录和镜像，已用定向 rg 与源码读取补足；没有将静态调用关系作为运行成功证据。
- 未验证：真实 Pi/SoL-Pi/ACP 组合运行、Gateway 协议适配、额外模型计量、MCP/审批、恢复、节省效果及部署。研究完成不等于集成完成。
