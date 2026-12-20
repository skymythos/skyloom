---
type: Technical Research
title: DeepSeek Harness 作为 Fusion ACP 运行时的接入可行性
description: 固定官方源码核对 DSH 原生 ACP 与 Fusion 的恢复、模型、权限及配置差异，提出可选运行时的接入范围和验证门槛。
tags: [deepseek-harness, dsh, acp, agent-runtime, gateway]
status: draft
updated: 2026-11-02
sources:
  - resource: https://github.com/deepseek-ai/deepseek-harness/tree/ce7073d51254c26cd63b22a60835b8f948deb447
    title: DeepSeek Harness 调研源码快照
  - resource: https://agentclientprotocol.com/protocol/v1/session-setup
    title: ACP v1 会话创建、加载与恢复
  - resource: ../../../contracts/runner/v1/agent_runtime_catalog.go
    title: Fusion ACP 运行时目录
  - resource: ../../../components/agent-runner/internal/agentsession/manager.go
    title: Fusion 交互会话启动、模型与审批配置
  - resource: ../../../components/agent-runner/internal/driver/acp/automation_session.go
    title: Fusion Automation ACP 节点执行
---

# DeepSeek Harness 作为 Fusion ACP 运行时的接入可行性

**可以接入，建议新增可选的 `deepseek-harness` Agent Runtime，复用 Fusion 的 ACP 客户端和执行链。当前不能仅登记启动命令就开放使用，需要补齐恢复、模型选择、权限策略及受管配置。** 本文是技术研究和候选建议，尚未实施或成为默认运行时决策。

“ACP 模式”在这里指与 Pi、Codex、Claude 并列的执行后端。DSH 自身的 Workflow 编排能力不在本次引入范围。此前[动态 Workflow 研究](workflow-engine-acp-feasibility.md)讨论的是编排内核，不能用其历史选型结论代替本次 Agent Runtime 接入判断。

## 证据基线

- 调研日期：2026-11-02。Fusion HEAD：`1768ca5a852647e67de6481c1d322567cfa9e3ae`；保留已有 Console 未提交改动。
- 上游：DeepSeek 官方 `deepseek-ai/deepseek-harness`，固定提交 `ce7073d51254c26cd63b22a60835b8f948deb447`。外部能力以下述固定源码为准；不能将 master 的行为无条件归于 npm latest。
- 验证层级：官方文档、源码与本地调用路径交叉核对；没有安装或运行 DSH，没有真实网关、模型、权限、MCP 或恢复 E2E。

所查源码版本为 `0.2.2-alpha.2`，CLI 要求 Node.js `>=24.9.0`，项目采用 MIT；镜像构建须固定具体 Node 版本并保留许可证声明。[CLI 包清单](https://github.com/deepseek-ai/deepseek-harness/blob/ce7073d51254c26cd63b22a60835b8f948deb447/apps/cli/package.json)、[LICENSE](https://github.com/deepseek-ai/deepseek-harness/blob/ce7073d51254c26cd63b22a60835b8f948deb447/LICENSE) npm 查询时 CLI 的 latest / next 为 `0.2.1-rc.5`，alpha 为 `0.2.2-alpha.2`，实施时须再核对发布包与所验证源码的一致性。[CLI registry](https://registry.npmjs.org/@deepseek-ai/dsh)

## 上游已经提供什么

官方提供 `@deepseek-ai/dsh-acp`，通过 `dsh --profile acp` 启动 ACP v1 JSON-RPC stdio 服务；stdout 留给协议。它可以创建、列举、恢复、关闭持久会话，接收文本及符合条件的图片，连接 stdio / Streamable HTTP MCP，并通过 `session/set_config_option` 选择模型和推理强度。会话持久化与 MCP 装配由现成 profile 提供，无需另写 Agent 循环。[ACP profile](https://github.com/deepseek-ai/deepseek-harness/blob/ce7073d51254c26cd63b22a60835b8f948deb447/packages/bundle/acp-app/README.md)

能力有明确边界：不支持 `session/load`、历史消息重放、ACP fork、modes、Plan、commands、terminals、客户端文件系统调用及 elicitation。输出为已提交消息、思考和通用工具生命周期；不是原始模型 token delta。工具内容能经 ACP 返回，并不意味着 DSH 内部展示能力都可透传。[ACP 能力合同](https://github.com/deepseek-ai/deepseek-harness/blob/ce7073d51254c26cd63b22a60835b8f948deb447/packages/acp/acp/README.md)

## 已确认的接入差异

| 边界 | 当前 Fusion 与 DSH 的差异 | 建议处理 |
| --- | --- | --- |
| 会话恢复 | Fusion 聊天和旧 Stage continuation 检查 `loadSession` 并调用 `session/load`；DSH 仅声明 `sessionCapabilities.resume` | 支持按协商能力选择 load / resume；resume 时使用 Fusion 自有历史展示，不等待上游历史重放 |
| 模型身份 | Fusion 按 `candidate.Value == ModelID` 匹配；DSH value 是序列化的 `[provider, model]` | 分开保存平台模型身份与 ACP 不透明选项值，在 runtime adapter 中映射并读回确认 |
| 审批模式 | Fusion 聊天每轮要求 mode 配置；DSH 没有 mode，只提供一次允许 / 拒绝的权限请求 | 增加 runtime 权限策略，复用现有权限回调；不能简单跳过错误或模拟 DSH 不存在的 mode |
| 网关凭据 | Fusion 部分执行链发送私有 `authenticate(gateway, _meta)`；DSH authenticate 不消费配置、直接成功 | 在受管启动配置中投影 provider、endpoint、model 和密钥环境引用，验证真实请求路由 |
| 安装与目录 | Catalog、配置物化、镜像及 API 仍登记现有三种 CLI | 注册新 runtime，锁定包及依赖，增加私有 DSH 配置和持久目录，并同步 API 生成产物 |

### 恢复可以复用 SDK，但需要改调用策略

DSH `initialize` 仅声明 list / resume / close，`resumeSession` 校验持久会话与规范化 cwd，并重连本次传入的 MCP；没有 `loadSession` handler。[服务端实现](https://github.com/deepseek-ai/deepseek-harness/blob/ce7073d51254c26cd63b22a60835b8f948deb447/packages/acp/acp/src/index.ts#L164-L274)

Fusion [Manager.start](../../../components/agent-runner/internal/agentsession/manager.go#L789) 和 [Driver.Execute](../../../components/agent-runner/internal/driver/acp/driver.go#L365) 当前会拒绝此恢复方式。[本地 ACP SDK](../../../third_party/acp-go-sdk/client_gen.go#L279) 已包含 `ResumeSession`，不需要为此另建传输桥。还须检查 [prepareWorkspaceEdit](../../../components/agent-runner/internal/agentsession/session_lifecycle.go#L9) 等以 LoadSession 判断恢复能力的调用方，覆盖闲置进程回收和文件编辑后的重连。

ACP 官方区分 load 的历史重放与 resume 的无重放恢复；两者不是可以任意改名的同一调用。[规范](https://agentclientprotocol.com/protocol/v1/session-setup)

### 模型与网关必须验证实际生效

Fusion [selectModel](../../../components/agent-runner/internal/agentsession/manager.go#L1202) 和 [selectSessionModel](../../../components/agent-runner/internal/driver/acp/driver.go#L868) 已支持 configOptions，差异主要在选项身份。[DSH model-control](https://github.com/deepseek-ai/deepseek-harness/blob/ce7073d51254c26cd63b22a60835b8f948deb447/packages/acp/acp/src/model-control.ts) 将 provider 和 model 合成不透明 value。建议仍向 Console 展示平台模型，选择时转换成原始 ACP value；同名模型处于不同 provider 时不能混用。恢复后也要复验受管路由，不能只看菜单名称。

Fusion 的 [Automation authenticate](../../../components/agent-runner/internal/driver/acp/automation_session.go#L221) 和 [Stage authenticate](../../../components/agent-runner/internal/driver/acp/driver.go#L327) 依赖私有 gateway 元数据；DSH 的成功响应只表示无需协议认证，不能证明平台网关配置已传入。聊天链的 [nativeProcessEnvironment](../../../components/agent-runner/internal/agentsession/manager.go#L885) 也需要显式 DSH 分支，避免新 runtime 落入 Codex 配置回退。

建议通过 `dsh --profile acp --patch <absolute-yaml>` 选择 DSH 的兼容 provider，投影 Fusion 冻结的协议、URL、模型及 key 环境引用。其 `llm-pi-ai` 支持 providers 字典中的 `api`、`baseURL`、`apiKeyEnv`、`models`；Fusion 的 `openai-chat-completions` 对应这里的 `openai-completions`。[配置文档](https://github.com/deepseek-ai/deepseek-harness/blob/ce7073d51254c26cd63b22a60835b8f948deb447/packages/llm/llm-pi-ai/README.md)、[CLI patch 入口](https://github.com/deepseek-ai/deepseek-harness/blob/ce7073d51254c26cd63b22a60835b8f948deb447/apps/cli/README.md)

首期仅声明真实通过的协议。当前 `deepseek-official` 的 API key 路由使用 Messages / x-api-key；不能仅设置 `DEEPSEEK_BASE_URL` 就认定接入了普通 Chat Completions 网关。[DeepSeek 原生路由](https://github.com/deepseek-ai/deepseek-harness/blob/ce7073d51254c26cd63b22a60835b8f948deb447/packages/llm/llm-deepseek-api-key/README.md)

### 权限与入口必须按真实能力开放

Fusion [manager_run](../../../components/agent-runner/internal/agentsession/manager_run.go#L356) 每轮调用 selectActionMode；[该函数](../../../components/agent-runner/internal/agentsession/manager.go#L1270) 在没有 mode 时返回错误。因此即使模型、命令都登记正确，新聊天也不能直接运行。

DSH 权限请求只附 toolCallId 和一次允许 / 拒绝选项，不能假定有完整 kind 或命令详情。[权限发出实现](https://github.com/deepseek-ai/deepseek-harness/blob/ce7073d51254c26cd63b22a60835b8f948deb447/packages/acp/acp/src/index.ts#L142-L162) Fusion 的[权限回调](../../../components/agent-runner/internal/agentsession/manager.go#L1652) 在项目协调角色下依赖 execute / edit kind 做拒绝；新增 runtime 必须明确配置原生工具边界，不能让缺失 kind 绕过角色限制。首期建议不开放项目主协调会话，待工具限制验收后再开放。

[侧聊入口](../../../components/agent-runner/internal/agentsession/sidecar.go#L125) 还要求 confirm_each 和 plan，故也不能随主聊天登记自动开放。普通聊天首期只显示“执行”工作模式；没有 Plan 事件时不伪造计划。DSH 不支持 elicitation，但可单独验证通过现有 HTTP MCP 接入 Fusion Ask User；不能把权限审批当成提问。

## 推荐接入方式

建议运行链路：`Console / Task → Fusion Runner ACP 客户端 → 固定版本 dsh --profile acp → 受管模型网关与授权 MCP`。

使用一个薄的启动与配置适配层，负责路径、profile patch、模型选项和能力策略；DSH 原生处理 ACP 协议、Agent 循环与工具。恢复能力选择属于通用 ACP 客户端职责。首期不写第二套 JSON-RPC 桥、不 fork DSH 内核，也不为新增一个 runtime 先全面重构全部 CLI。

具体改动面：

1. **注册与安装**：[Runtime Catalog](../../../contracts/runner/v1/agent_runtime_catalog.go)、[DefaultAdapters / Config](../../../components/agent-runner/internal/driver/acp/driver.go#L110)、[ACPConfig](../../../components/agent-runner/internal/execution/runtime/acp.go#L39)、[CLI Adapter Registry](../../../libraries/agentcli/adapter.go#L45)、镜像及本机 CLI 识别。同步 [task-runtime schema](../../../api/openapi/schemas/task-runtime.yaml) 等 runtime 枚举。新增 `deepseek-harness` 不能通过 Catalog 的排序改变现有默认 runtime。
2. **配置物化**：聊天、[Automation](../../../components/agent-runner/internal/driver/acp/automation_session.go#L93) 与[旧 Stage](../../../components/agent-runner/internal/execution/runtime/native_config.go#L61) 各自补齐受管配置。按会话 / WorkNode 隔离 DSH_HOME、DSH_AGENTS_HOME，投影平台指令和 Skills；保留 DSH 会话数据，避免从宿主拾取其他凭据。
3. **协议与策略**：模型身份映射、load / resume 能力选择、权限策略与 close 生命周期；未验证能力不显示入口。恢复要固定工作目录、配置和模型身份。
4. **观测与展示**：复用现有 ACP 正文和工具渲染；接受 committed-message 粒度。DSH 当前工具 kind 固定为 `other`，usage_update 仅投影上下文使用量与容量，不能据此声称现有 model-call token / cost 观测全部兼容。[更新投影源码](https://github.com/deepseek-ai/deepseek-harness/blob/ce7073d51254c26cd63b22a60835b8f948deb447/packages/acp/acp/src/updates.ts)

DSH 默认持久化根为 `$DSH_HOME/sessions`，instructions 可读取 `$DSH_HOME/AGENTS.md`、`$DSH_AGENTS_HOME/AGENTS.md` 及项目指令；Skills 有独立默认发现路径和 custom roots，需要显式装配。[base profile](https://github.com/deepseek-ai/deepseek-harness/blob/ce7073d51254c26cd63b22a60835b8f948deb447/packages/bundle/base/cordis.patch.yml#L138)、[instructions](https://github.com/deepseek-ai/deepseek-harness/blob/ce7073d51254c26cd63b22a60835b8f948deb447/packages/context/agent-instructions/README.md)、[Skills](https://github.com/deepseek-ai/deepseek-harness/blob/ce7073d51254c26cd63b22a60835b8f948deb447/packages/skill/skill-filesystem/README.md) 受管 DSH_HOME 还用于避免凭据文件优先级覆盖本轮环境注入。[凭据来源](https://github.com/deepseek-ai/deepseek-harness/blob/ce7073d51254c26cd63b22a60835b8f948deb447/packages/credentials/credentials-local/README.md)

如果目的仅是使用 DeepSeek 模型，可继续通过 Pi 等现有后端调用平台 DeepSeek 路由；引入 DSH 的独立价值在于运行其 Agent、工具和上下文管理实现。效果和成本优劣需要同模型、同任务实验，当前没有比较数据。

## 建议实施顺序及验收

先打通固定版本的单次 ACP 调用与受管网关，再验证普通聊天，最后接入 Task / WorkNode、项目角色和其他交互入口。每一步均可独立判断是否开放。

- **无 key 控制面验证**：真实启动 DSH，核对 stdout 纯协议、initialize、新建、配置发现、关闭、跨进程 resume；使用临时受管目录，不读宿主凭据。
- **网关和模型验证**：真实请求到指定 Fusion URL，协议、model、租约 key 与冻结配置一致；同名模型不同 provider、模型切换、推理强度以及恢复后配置分别验证。密钥不进入输出或持久日志。
- **权限和工具验证**：真实文件编辑、shell 和授权 MCP；覆盖一次允许、拒绝、等待期间取消、凭据隔离；协调角色明确禁止的工具不能执行。Ask User 单独验证 MCP 链路。
- **会话生命周期**：两轮对话、闲置进程回收、断开 / 重启后恢复同一 session、重新连接 MCP、cwd 不匹配拒绝；UI 历史不重复，不能悄悄改为新会话。
- **终态与观测**：模型错误、工具失败、取消、子 Agent 未完成、持久化失败都不能提前标成功；正文、工具和 usage 的实际内容与顺序可回读。恢复、取消与后续异步工作分别检查。
- **产品与发布**：能力菜单与真实声明一致；Workflow 保留冻结配置、产物验收与状态合同。镜像锁版本及依赖摘要，已有开发机通过正式升级路径获得新 runtime，不能把控制面升级当成已有实例已安装。

## CodeGraph 与未验证边界

本机 CodeGraph 执行 sync 成功，索引 state=complete，8193 files。已定位 `AgentRuntimeCatalog → DefaultAdapters → Driver.Execute`；交互入口另经 `Manager.start → selectModel → selectActionMode → selectWorkMode`；Automation 经 `launch → start → openSession → authenticate / enforceSessionModel`。语义查询未覆盖全部会话和配置文件，后续以限定范围 rg 和源码读取补足。

研究结论是“可接入，存在明确兼容差异”；尚无 DSH / Fusion 原型或真实模型 E2E，不承诺接入工期、性能、成本优势或全部入口可用。上游仍处快速迭代阶段，实施时必须重新锁定发布物并运行上述验收。
