---
type: Architecture Decision
title: Workspace Agent 对话编排、Assistant 与开发机 ACP Runtime 边界
description: 定义平台 Assistant、开发机原生 Agent 会话、异步 Turn、平台工具审批与 Memory 边界。
tags:
- architecture
- agent
- chat
- memory
- orchestration
- eino
status: stable
links:
- product-strategy-and-domain-model
- architecture-overview
- console-workspace-experience
- personal-development-environment-persistence
- knowledge-save-and-chat-capture
- agent-generated-flow-lifecycle
- task-agent-observability
updated: 2026-09-21
sources:
- id: codex-model-catalog
  resource: /components/agent-runner/internal/agentsession/model_catalog.go
  title: Codex 受管第三方模型元数据目录
- id: codex-model-catalog-integration
  resource: /components/agent-runner/internal/agentsession/codex_gateway_integration_test.go
  title: 真实 Codex 模型目录与请求能力回归
- id: agent-model-protocol-selection
  resource: /components/control-plane/internal/model/gateway/agent_protocol.go
  title: AgentBot 显式协议能力选择
- id: agent-model-lock
  resource: /components/control-plane/internal/bot/chat/model_policy.go
  title: 每轮模型与协议冻结
- id: workspace-chat-current
  resource: /components/control-plane/internal/workspaceexperience/service.go
  title: 当前 Workspace Chat 服务
- id: flow-planner-seam
  resource: /components/control-plane/internal/bot/planning/service.go
  title: Flow Planner Agent 与冻结合同
- id: personal-memory-service
  resource: /components/control-plane/internal/memory/personal/service.go
  title: Personal Memory 与 Snapshot 服务
- id: acp-stage-context
  resource: /components/agent-runner/internal/driver/acp/driver.go
  title: ACP Stage Prompt 与私有上下文物化
- id: conversation-workspace-service
  resource: /components/control-plane/internal/bot/workspace/service.go
  title: Conversation Workspace 授权与运行时客户端
- id: development-session-workspace
  resource: /components/agent-runner/cmd/development-environment/session_workspace.go
  title: 个人开发机 Session Workspace 文件服务
- id: eino
  resource: https://github.com/cloudwego/eino
  title: CloudWeGo Eino
---

# Workspace Agent 对话编排、Assistant 与开发机 ACP Runtime 边界

> 2026-09-11 用户确认采用本文末尾的「开发机 ACP 会话决策」。它取代此前 Agent Session 留在控制面 Eino 循环的决策；历史设计与验证记录保留供追溯。Assistant 的原服务和运行时继续保留。

## 决策

SkyMythos Chat 共享一套消息、Turn、权限和审计底座，但明确区分两种创建后不可变的会话类型：`assistant_chat` 是用户与部署级 Platform Assistant 的平台问答会话；`agent_session` 是用户与所选 AgentBot 的工作会话。历史数据迁移为 `agent_session`，同一 Conversation 不允许在两种类型之间切换。

Platform Assistant 可以在当前 Workspace 上下文中理解用户意图、组装受控上下文、解释平台、调用只读工具、形成行动提案并跟踪平台资源；它不归 Workspace 所有，也不取代 AgentBot、Flow Planner、Task Orchestration、Sandbox Runner、Agent Run/Session 或 Stage Agent。Platform Assistant Chat 不绑定 Personal Development Environment、AgentBot Selection 或 Conversation Workspace，也不展示 Session Files 与运行实况。

进入 Agent Session 的产品顺序固定为：先选择 Workspace，再选择 AgentBot，然后复用当前 User 全部署唯一的 Personal Development Environment。平台为新 Agent Session 建立独立 Conversation Workspace，完成所需资料物化后直接进入 Chat；用户不需要也不能为不同 Workspace 再选择或创建另一台开发机。Agent Session 创建时冻结 Workspace、AgentBot 身份/revision 与目录身份，后续切换 Workspace 或 AgentBot 必须新建 Agent Session。Platform Assistant Chat 在 Workspace 上下文中直接开聊，不经过上述开发机准备链路。

Platform Assistant 的领域权威、Turn Worker 与平台工具执行留在 Go Control Plane；模型与 Tool Loop 通过稳定 Runtime seam 使用 Agent Bot。Agent Bot 可以嵌入 Control Plane 进程，也可以由独立 Agent Bot Server 承载，并支持与 Control Plane 组成多容器单 Pod。两种部署形态使用同一执行合同，不改变 Conversation、Turn、授权、审批或资源权威。Agent Bot 使用固定精确版本的 Eino `v0.9.x` 作为可替换的模型、流式 Tool Loop 与回调运行库；Eino 类型只能存在于 `internal/workspaceagent/runtime/eino` Adapter，不得进入公开 RPC、持久化 schema 或领域接口。

AgentBot 按目标模型在当前 LLM Gateway 明确配置的协议能力选择 `anthropic-messages`、`openai-responses` 或 `openai-chat-completions`。Workspace Agent 模型调用必须通过现有 LLM Gateway、Workspace Policy 与平台托管凭据解析，不要求普通成员提供个人 API Key，也不建立绕过平台凭据和价格治理的独立客户端。Task 等明确采用 BYOK 的执行路径继续使用用户凭据，二者不能隐式 fallback。


### 模型协议能力与每轮选择（2026-09-10）

- Gateway Model 的 `protocol` 保留既有默认协议语义，供其他执行路径使用；`supportedProtocols` 表示该端点明确支持的协议集合，必须包含默认协议。旧单协议数据读取时归一为仅支持该协议，不因模型名称或 Provider 名自动扩展能力。Gateway 顶层 `protocols` 从全部模型能力集合派生。
- 用户确认：Messages 与 Responses 同时可用时，优先 Messages，即使前一轮使用 Responses。本次工程默认以 Chat Completions 作为两者均不可用时的回退，即 `Messages > Responses > Chat Completions`；完整顺序中的 Chat 位置是实施默认，不是此前示例给出的用户规则。
- 模型发现接口当前只读取 `/v1/models` 中的模型 ID，不据此推断协议；管理员在模型配置中明确勾选能力。对于不同协议使用不同路径的上游，需要通过具有统一协议入口的网关或分别配置模型端点，本字段不执行接口探测。
- `chat.send` 在接受新 Turn 前解析目标模型能力，选择并冻结实际协议、模型和凭据 revision；切换模型只影响后续 Turn。Worker 与远程 Agent Bot 消费冻结值，不在同一 Turn 的执行或 Worker 自动重试期间读取最新目录重新选择协议。既有排队或已执行 Turn 保持原快照；用户主动重试创建新 Turn，按下文重新冻结当前允许的配置。
- embedded 与 sidecar 使用同一多协议 Runtime，共用工具授权、MCP 调用、参数/输出校验、问题等待、预算和超时循环。历史通过中立消息合同转换，错误后不跨协议重放。Responses 的 `store=false` 约束保留；新增适配的结构化输出与用量必须在协议边界验证。
- Anthropic 工具参数需在协议边界还原 Eino Claude 的空对象表示：当前适配器把 `input: {}` 映射为空字符串，Fusion 将其恢复为 `{}` 并同步到后续模型消息，再进入既有工具绑定和 Schema 校验。此规则仅适用于该适配器，不放宽其他协议的 JSON 校验，不补造缺失的必填字段，也不执行无效工具参数。
- 工具参数失败保留稳定分类 `invalid_tool_arguments`，另以可选 `toolArgumentFailure` 记录 `empty`、`too_large`、`invalid_json`、`schema_mismatch`，贯通 Runtime、gRPC、持久化事件与 Console 回放。仅记录已注册工具名、参数字节数和可用的 JSON 错误字节偏移；不保存参数正文、字段值、原始错误或其摘要。未知工具先按 `tool_unavailable` 拒绝，不记录模型生成的任意名称。旧事件没有此字段时继续兼容展示；诊断不触发自动重发或放宽校验。
- 当前状态：三协议适配、Turn 冻结、Gateway/HTTP 能力往返已实现；隔离 PostgreSQL、Runtime/remote race、相关后端与前端测试、production build，以及受控浏览器四档 Drawer 验证通过。Messages 与 Chat 使用固定官方 Eino claude v0.1.25、openai v0.1.13，Eino 保持 v0.9.15。未部署、未执行真实上游调用或登录态业务 E2E；具体证据见[任务 Review](/tasks/todo.md)。

### 模型最大输出能力与协议参数（2026-09-12）

用户确认平台先不设置固定 token 上限。Gateway 模型新增 `maxOutputTokens` 表示供应商声明的最大输出能力，和 `contextWindowTokens` 独立；0 或缺失表示未知，不表示无限。不得按模型名称猜测、从上下文容量推导或用另一固定值代替。

- Eino Runtime 的 OpenAI Responses / Chat Completions 请求省略 `max_output_tokens`、`max_completion_tokens`、`max_tokens`。Anthropic Messages 协议强制要求 `max_tokens`，使用模型冻结的 `maxOutputTokens`；未知时在发出请求前返回 `runtime_setup/model_output_capacity_unknown`，提示补充模型配置。
- 默认模型解析、模型锁、PostgreSQL Turn、FrozenModel、RuntimeRequest 与 Agent Bot gRPC 贯通该能力。已接受 Turn 不随目录更新改变；旧记录迁移为 0 并保持可读，不篡改旧锁或在执行中跨协议回退。模型/工具次数、总超时、输出完整性检查继续有效。
- Gateway 的“查询模型”可以导入上游明确声明的输出能力；管理员保存后生效。现有 ApiGo 目录的具体映射见[模型发现合同](/technical/adr/apigo-model-discovery.md)。平台不自动改写已保存配置；升级包含 Anthropic 存量模型时，应先通过正常发现与 CAS 保存补齐能力，再开始新调用。上游不提供该元数据时需管理员从供应商资料填写。
- 三协议的 `max_tokens` / `length` / `incomplete_details.reason=max_output_tokens` 均识别为 `model_response/output_token_limit`；不得执行被截断的工具调用或将不完整 JSON 送入规划成功路径。安全失败分类贯通 Planner，保留原有脱敏边界。

本切片只调整上述 Eino 平台模型执行路径，不改变原生 Agent CLI 自身的输出参数策略。源码、真实模型分析与生产 fixture 验证见[任务记录](/tasks/todo.md)；不能据此声称完整线上 Task 已恢复。

## Composer 交互与模型选择（2026-09-09）

本节记录用户确认的产品合同，覆盖此前将所有 Chat 都固定到同一模型的描述：

- `agent_session` 允许用户在输入框底部选择平台可用模型；平台模型目录、凭据与协议治理仍归平台，Workspace 只提供当前访问范围。选择影响之后提交的 Turn，不修改已执行或已排队 Turn 的冻结模型。
- `assistant_chat` 使用平台配置的固定模型。界面只读展示，服务端禁止通过用户 `modelRef` 覆盖；不能只隐藏按钮却保留覆盖入口。
- 每个 Turn 冻结所用 Gateway、逻辑模型及凭据 revision，重试不能通过复用幂等键偷偷换模型。会话恢复使用已接受 Turn 的模型；不可用的历史选择不能静默换成另一个模型。
- Context 用输入框底部的紧凑环形入口表达最近一次模型请求的上下文占用。点击或键盘 Enter 打开详情 Popover，展示已用/剩余比例与 used/capacity tokens；运行时提供分段明细时追加分类占用（见“2026-09-29 上下文占用分段明细”）。未知容量不显示虚假百分比，也不将累计账单 token 当作上下文占用。
- `/` 命令与 Skill 使用正文光标处的补全列表，在输入框上方临时显示名称、说明与来源。选择 Skill 只替换当前补全片段并建立版本引用，保留其他草稿；选择清理命令仅填入 `/clean`，明确提交后才执行。移除独立常驻 `/clean` 按钮和 `/skill` 下拉栏。

实现与验证结果见[本次任务记录](/tasks/todo.md)。上述合同不代表已通过真实 Provider 或部署验收。


## AgentBot 原生 Plan 与 Ask User（2026-09-09）

用户确认保留 Eino 模型与工具循环，不为此迁移到 ACP CLI；模型协议按上文多协议规则选择。只有 `agent_session` 的 Worker 注册原生工具；`assistant_chat` 保留原平台问答能力。原生展示协议与 Workflow ACP Plan 接入独立，不声明 ACP initialize 能力。

- `fusion_plan_update__v1` 发布 `plan.updated`，entries 是本 Turn 的完整当前快照，最多 40 项。2026-09-11 起，Agent Session 激活计划后进入下文的执行闭环；计划不授予工具权限，也不改变 Workflow Task 状态。未完成步骤保留稳定 id，不能通过删除、替换或清空绕过完成门禁。
- `fusion_ask_user__v1` 发布 `question.requested`，服务端生成问题 ID，只接收一个非敏感问题及最多 6 条建议答案。用户始终可输入自由文本；建议项不自动提交。工具不是权限申请，不可收集密码、Token 或私钥等秘密。
- 提问持久化成功后，Eino 立即结束模型/工具循环，包括同批次尚未执行的后续工具。本轮 Turn 成功仅表示本次推理完成，不表示用户已回答或整体任务完成；问题等待状态由持久事件投影。等待期间不保留模型请求、进程栈或活动租约。
- 回答通过原 `chat.send` 的 `questionResponse`（turnId、questionId、accept/decline/cancel、可选 answer）进入下一轮。accept 必须有非空答案；拒绝/取消也作为明确用户消息反馈给模型。服务端校验来源 Conversation、User、Workspace、Turn 终态与最新问题；幂等重试返回首次接受结果，不重复创建继续执行。
- 普通后续消息保持可用；一旦新 Turn 接受，旧问题失效，不能在新话题后补交过时答案。前端刷新从事件恢复问题和最新计划，不能仅用 React 内存保存等待状态。
- Design Change 与原生展示工具共用同一受租约约束的事件序列，避免两个工具各自持有旧 revision 导致终态写入失败。远程 Agent Bot 仍只调用受控工具，实际事件持久化留在 Control Plane。

验证边界：受控模型、持久化和浏览器测试分别记录；不将上述原生功能称为各 ACP CLI 的兼容认证。


## 失败执行重试与消息身份（2026-09-10）

- 用户消息表示一次提交的内容，Turn 表示一次执行尝试。失败后点击「重试」必须复用原 Message，创建关联 `retrySourceTurnId` 的新 Turn；不重复追加用户气泡。普通发送和「编辑后重新发送」仍创建新消息，不能按文本相同推断为重试。
- `chat.send` 可选 `retryTurnId` 明确来源，正文与 Skill 引用必须匹配原消息。服务端在接受事务内校验同 User、Workspace、Conversation、最新失败轮次、最后一条用户消息、无活动轮次及未跨越上下文清理边界。并发重试同一来源最多接受一次。
- 用户主动重试采用新幂等键，并冻结当前允许的模型选择、凭据和执行模式；原 Turn 快照保持不变。同一次请求因网络失败重发则沿用同一键，返回首次接受结果。
- Worker 组装重试历史时不重复输入原消息，也不混入该消息此前失败尝试的输出。历史消息和失败轮次保留审计，不以隐藏气泡代替持久化修复。
- 重试请求失败不把原消息恢复到 Composer，也不覆盖已有草稿。旧数据若没有来源标识，不执行按正文猜测的合并或删除。

## 统一语言

| 术语 | 定义 | 不应称为 |
|---|---|---|
| Platform Assistant | Fusion 部署级、面向获授权 User 的对话级协调者，只能在平台授权查询、提案和桥接边界内工作 | Workspace-owned Agent、Task Agent、Stage Agent、超级 Agent |
| Agent Bot Server | 可独立扩缩容或与 Control Plane 同 Pod 部署的 Platform Assistant Runtime；只运行模型与 Tool Loop，不拥有平台业务状态或实际工作执行 | 第二个 Control Plane、Task Worker、Sandbox Runner |
| Conversation | 用户隔离且属于一个 Workspace 的连续对话容器；类型固定为 `assistant_chat` 或 `agent_session` | 长期 Memory、Task、可热切换类型的容器 |
| Platform Assistant Chat | `assistant_chat` 类型的平台问答、页面解释和行动建议会话，不拥有开发机或会话文件 | Agent 工作会话、Conversation Workspace |
| Agent Session | `agent_session` 类型的用户与所选 AgentBot 工作会话，拥有独立 Conversation Workspace | Platform Assistant Chat、Task Stage Session |
| Conversation Workspace | Agent Session 在用户唯一个人开发机中的持久工作目录；规范根路径为 `/workspace/sessions/<workspace-id>/<conversation-id>/` | 第二台开发机、Workspace 所有的 PVC、Platform Assistant Chat 文件区、Stage Session 工作目录 |
| AgentBot Selection | Agent Session 创建时冻结的受治理 AgentBot 身份与 revision | Agent Bot Server Pod、副本或可在同一 Conversation 内热切换的模型参数 |
| User Message | 用户一次提交的正文与引用；重试执行复用其身份 | 一次执行尝试 |
| Agent Turn | Conversation 中一次持久化、可恢复且有固定预算的 Agent 处理过程；多个重试 Turn 可关联同一用户消息 | 一条同步 HTTP 请求、Stage Attempt |
| Agent Event | Agent Turn 的追加式事实，承载文本、工具、审批、资源、用量与终态 | 仅供前端显示的临时 chunk |
| ContextAssembler | 按身份、预算和优先级构造本 Turn 冻结上下文的应用服务 | Eino Memory、Prompt 拼接工具 |
| PersonalContext | 一个 Turn 或 Task 实际消费的用户级 Agent Profile 与 Personal Memory 不可变投影 | Project Knowledge、Session Archive |
| ActionProposal | Agent 依据当前上下文提出、尚未产生业务副作用的结构化行动 | 已执行命令、TaskSpec |
| Action Form | 模型准备、用户可编辑并显式提交的确定性平台请求；模型不能提交或执行 | Command Tool、自然语言执行结果 |
| Action Receipt | Console 完成确定性平台 API 调用后，由 Control Plane 校验真实资源并生成的规范化回执 | 客户端自报成功、模型回复 |
| Planner Agent | 为一个确定 Task 提议 Flow，并由 Planner Service 校验和冻结的受限 Agent | Platform Assistant |
| Execution Agent | 在冻结 Stage Attempt 与 Sandbox 中通过 Codex 或 Claude Runtime 执行工作的 Agent | Platform Assistant、Planner Agent |

## 当前事实与目标边界

| 能力 | 当前事实 | 本 ADR 目标 |
|---|---|---|
| Chat | `chat.send` 持久化不可变 `conversation_type`、User Message、Agent Turn/Job 与首个 Event；`chat.conversation.list` 按类型过滤；`chat.subscribe` 按持久 Cursor 回放/增量；Console 以 WebSocket 为主、轮询恢复，并可取消 Active Turn | 后续补文本 delta 与更细粒度工具进度事件 |
| Flow 规划 | `flowplanner.Agent` 返回不可信 Proposal，Service 校验策略、DAG、风险并冻结摘要 | 作为 `propose_task_flow` Proposal Tool 复用，不被 Eino 接管 |
| Personal Memory | 已有用户隔离、加密 revision、Candidate/Confirmed、Profile、Pause 与不可变 Snapshot | 同时服务 Chat Turn 与 Task，按消费方保存冻结引用 |
| Task Memory 消费 | Snapshot 已进入 Task/Runner 元数据，ACP 已把冻结 Profile、目标与条目投影为私有只读 Stage Context | 与 Workspace Agent 统一裁剪预算、来源与隐私生命周期 |
| 模型与凭据 | System Admin 在 LLM Gateway 加密托管平台凭据并选择部署级 Assistant 模型；Agent Session 可选择平台可用模型，Worker 仅解析平台凭据，Workspace 只提供资源作用域和 RBAC | 后续每 Turn 持久冻结 Gateway/Credential/Pricing revision；Secret 始终不进入 Event 或 Prompt |
| 运行期写操作 | Workspace Agent 持久化 Action Form、拒绝与审计事件；模型不能批准或执行，用户提交表单后由 Console 直接调用现有确定性平台 API | 逐步扩展 Development Environment、Workflow、Serverless 等 Capability 与表单覆盖 |
| Conversation 文件 | Control Plane 按 Principal、Workspace 与 Conversation 复验后代理到个人开发机；仅暴露 `inputs/`、`repositories/`、`artifacts/`，支持文件树、分块读取和浏览器下载 | 后续接入受治理的资料/仓库物化和 Agent 执行 cwd |

当前模型只能自动执行版本化 Query Tool 或创建 Action Form；Command 不进入 Runtime Tool 类型。用户点击表单后，Console 才能直接调用确定性平台 API；Control Plane 必须复验身份、Workspace、幂等和真实资源，再写入 Action Receipt。文档、测试、部署 Smoke 或 Eino 依赖存在都不能替代认证业务 E2E。

每个 Conversation Workspace 固定包含 `inputs/`、`repositories/`、`artifacts/` 与隐藏的 `.fusion/session.json`。Console 将前三者分别表达为“资料 / 代码 / 产物”Tabs，不提供混合的“全部文件”虚拟根；桌面端使用 Chat 右侧常驻面板，移动端使用同一信息架构的 Drawer。运行时文件服务基于受限根目录访问，拒绝目录穿越、业务根软链接逃逸、非普通文件读取和隐藏元数据泄露。

## 当前实现状态（2026-09-03）

`components/control-plane/internal/workspaceagent` 已实现不暴露 Eino 类型的领域 Port、PostgreSQL Conversation/Turn/Event/Job/ActionProposal、原子接受、单 Active Turn、幂等、租约 fencing、后台 Worker、Personal Memory Snapshot 冻结/校验以及按当前 Principal 重新授权。OpenAI Responses Adapter 固定使用 Eino `v0.9.15` 与 `agenticopenai v0.2.2`，强制 `store=false`、120 秒、最多 12 次模型/16 次工具调用的硬上限、Schema、超时、输出上限与脱敏错误；具体消费方可以在硬上限内采用更小预算。

现有 `chat.send` RPC 已渐进切换到 Workspace Agent Application，Conversation/Message 旧表继续作为兼容投影；Conversation 以 `assistant_chat / agent_session` 不可变类型持久化，旧行默认迁移为 `agent_session`，列表 API 支持类型过滤。Console 左侧使用可深链类型 Tabs，Platform Assistant Chat 隐藏文件与运行时入口，Agent Session 保留完整工作面；Session Files API 读取 Conversation 后对非 `agent_session` 返回稳定的能力不可用错误。`chat.subscribe` 提供用户隔离的 backlog/follow，Console 增量恢复并保留轮询回退。取消会原子终结 Turn/Job、追加 `turn.canceled`、fence 旧 lease，Worker 复验 lease 并中断 Provider Context。Task ACP 已实际消费既有冻结 Personal Memory Snapshot，而不是只展示元数据。

Workspace Agent 专用模型用途由独立 selection 表以 CAS 单选，Console「模型与配额」提供 Workspace 管理员选择器；通用 model-policy 不能写保留前缀。Platform「LLM Gateway」由系统管理员设置、轮换或删除平台凭据，Gateway Registry 以信封加密和 revision CAS 保存当前态及历史 revision；Worker 只解析平台凭据，普通成员无需个人 Key。Secret 不进入 Turn、Event、Prompt、RPC 响应或日志。

生产注册 `workspace_tasks__v1`、`knowledge_recall__v1` 与 `development_environments_list__v1` 只读工具；Knowledge 继续通过 SkyMythos Knowledge Service/授权 Release Search，不直连 LightRAG。`prepare_development_environment_create__v1` 只持久化可编辑表单；用户点击后 Console 以 Proposal ID 作为幂等 Action ID 调用 `developmentEnvironment.create`，再由 Control Plane 校验该 ID 派生的真实开发机、Owner 与 Workspace，生成规范化 Action Receipt。旧 Task Proposal 不再允许直接批准执行。该历史切片未覆盖全部平台 Capability、Personal Memory Candidate Proposal、价格 revision 冻结、文本 delta、真实 Provider 与登录态业务 E2E；模型适配进展以上文多协议小节为准，本 ADR 的 GA 完成标准仍不能仅凭适配器测试认定全部满足。

Agent Bot 已形成版本化双向 gRPC 合同、独立二进制和 Control Plane Remote Runtime Adapter。Control Plane 在认证流上承载官方 MCP JSON-RPC Server，独立进程以 MCP Client 完成 `initialize`、`tools/list` 与 `tools/call`；独立进程只接收单 Turn 冻结模型上下文及无实现句柄的 Tool Definition。每个 Conversation 在创建时绑定唯一 Workspace，后续 Turn 不允许切换；Control Plane 从可信 Conversation/Turn 注入每次 Tool Call 的 `workspaceId`，拒绝模型篡改并重新授权。远程形态要求 TLS 与独立 Bearer Token，支持私有 CA；本地多容器单 Pod 仅通过 loopback 明文连接。腾讯云清单提供 2 副本独立 Deployment、HPA、Service 与仅允许 Control Plane 入站的 NetworkPolicy，Agent Bot Pod 不挂载数据库、平台加密主密钥或 ServiceAccount Token。当前 CPU HPA 是基础策略，后续应在观测指标稳定后切换为 Active Turn、排队时间和 Provider 延迟联合扩缩容。

Control Plane 镜像同时提供只读 `fusion-agent-bot-smoke`。它从既有加密 Registry 解析当前 Platform Agent Model，经配置的 sidecar/remote Agent Bot Endpoint 执行固定哨兵调用，只输出非敏感 revision 与用量；失败诊断可额外核对 Responses 状态、模型目录状态和所选模型是否存在，不回显 Secret、Provider 正文或模型回复。该 Smoke 证明单次 Provider 调用，不替代 embedded Runtime、Tool、审批、持久 Turn 或登录态业务 E2E。执行方式见 [Agent Bot 真实 Gateway Smoke](/technical/operations/agent-bot-smoke.md)。

Agent Session Conversation Workspace 的目录初始化、授权文件列表、分块读取与 Console 文件视图已形成生产纵向切片；个人开发机未就绪时接口以 `chat.session_files_unavailable` 失败关闭，Platform Assistant Chat 请求文件时以 `chat.session_files_not_supported` 失败关闭。当前 AgentBot Runtime 仍在 Control Plane/Agent Bot Server 执行模型 Tool Loop，尚未把 Conversation Workspace 路径注入为 Agent 进程 `cwd`，也尚未实现 Workspace 资料与仓库的自动下载物化；因此本切片不能被表述为“Agent 已在个人开发机中直接执行代码”。

## 组件与依赖方向

```text
Workspace Chat RPC / WebSocket
  → WorkspaceAgent Application
      → Conversation / Turn Repository
      → ContextAssembler
          → Personal Memory Service
          → Knowledge Recall BFF
          → Task / Project / Resource read models
      → PlatformAssistant Runtime Port
          → Embedded Eino Adapter
          → Remote Agent Bot Adapter
              → Agent Bot Server / Eino
                  → LLM Gateway
                  ↔ current-turn Tool projection（回到 Control Plane 执行）
      → AgentEvent Repository
      → ActionProposal Repository
      → Action Form Receipt Verifier
      → Conversation Workspace Service
          → Personal Development Environment runtime file API
              → /workspace/sessions/<workspace-id>/<conversation-id>/

Console Action Form（仅用户点击）
  → existing deterministic platform API
      → Task / Development Environment / Serverless / Connector
  → Control Plane receipt verification
```

依赖只允许从应用层指向领域 Port，再由 Adapter 指向 Eino、Agent Bot Server、Provider SDK 或现有领域服务。Agent Bot Server 不连接 Fusion PostgreSQL、不挂载平台加密主密钥、不直接访问 Kubernetes、LightRAG、Sandbox Provider、Connector Secret 或内部 RPC Handler；Tool Call 必须回到 Control Plane 按当前 Principal 重新授权和执行。

## Agent Turn 与事件权威

发送消息时，Control Plane 在一个接受事务中写入 `UserMessage` 与 `AgentTurnJob`，立即返回 `conversationId` 和 `turnId`。持久 Worker 领取 Turn、解析身份和策略、冻结上下文与模型配置、调用 Runtime，并把增量写成 Agent Event。客户端通过现有认证 WebSocket 订阅回放和增量，不以一条长 HTTP 连接持有执行真相。

同一 Conversation 最多有一个 Active Turn；后续输入默认排队，用户可显式停止当前 Turn。不同 Conversation 可以并发。停止、超时、进程重启或 Provider 失败必须产生结构化终态，不能只丢失流式连接。

首版事件至少包括：

- `user_message`、`assistant_text_delta`、`assistant_message_completed`；
- `tool_proposed`、`tool_started`、`tool_completed`、`tool_failed`；
- `approval_required`、`approval_decided`；
- `action_started`、`action_completed`、`action_failed`；
- `resource_linked`、`usage_recorded`；
- `turn_completed`、`turn_failed`、`turn_canceled`、`turn_budget_exhausted`。

Chat Message 是事件投影，不覆盖原始 Agent Event。事件只保存脱敏后的 Tool 参数和结果摘要；Secret、Gateway API Key、Connector Token、完整外部正文与隐藏推理不得进入事件。

## 模型路由与预算

Workspace Policy 新增 `workspace-agent` 模型用途。System Admin 为全局 Gateway 维护平台 Credential，Workspace Admin 只选择 `gateway:logical-model`，普通成员凭 Workspace 权限使用。Worker 必须使用平台 Credential；个人 LLM Credential 不参与 Workspace Agent 解析，也不能作为缺失平台凭据时的 fallback。

Gateway Registry 为平台 Credential 维护加密当前态、不可变 revision、CAS 轮换和删除墓碑。当前实现可按精确 Credential revision 恢复 Secret，但 Agent Turn 尚未把 Gateway ID/revision、Credential revision、Provider、Model、Protocol 与 Pricing digest 全部持久化到 Turn；这一冻结缺口仍属于 GA 前置项。无平台 Credential 时失败关闭，不能降级为成员 Key。

Chat 首版默认 `AgentBudget` 为最多 8 次模型调用、16 次工具调用、4 个并行只读查询和 120 秒交互时间。Flow Planner 需要覆盖 Flow、WorkNode、Skill、MCP 四类资产各一次 search/get 加一次最终结构化 Proposal 的 9 次正常最坏路径，因此默认最多 12 次模型调用、16 次工具调用和 120 秒；额外 3 次只用于模型修正，不能突破 Runtime 硬上限。Action Form 的用户提交与平台 API 调用不属于模型 Turn，也不占用 Turn 等待时间。达到限制时返回当前结论、未完成行动和明确终态，不静默扩容。

## ContextAssembler 与优先级

ContextAssembler 以确定性分区预算构造上下文，优先级从高到低为：

1. 平台安全、身份、RBAC、工具与审批规则；
2. 当前用户请求和显式附加上下文；
3. 当前 Conversation 的近期消息；
4. Task、Project、Repository 与资源的冻结或当前权威事实；
5. Knowledge Recall 返回的带授权来源片段；
6. Personal Memory 与 Agent Profile；
7. 较早会话的压缩摘要。

裁剪、压缩和遗漏原因进入 Turn Context 元数据。会话摘要只属于 Conversation，不自动晋升为 Personal Memory、Project Knowledge 或 Repository Knowledge。Knowledge 由 Agent 按需调用只读 Recall Tool，并保留 Knowledge Base、文档、片段和授权来源；不得预加载整个知识库，也不得把 LightRAG API Key 交给模型。

## Personal Memory 集成

Personal Memory 是 Workspace Agent 唯一的用户长期 Memory 权威。每个 Turn 通过当前 User Principal 调用同一个 Personal Memory 领域服务，选择 Confirmed、Enabled、未过期条目和 Agent Profile，并保存不可变 PersonalContext Snapshot 或等价冻结投影与 digest。

- Conversation 可选择一个 Profile ID；未选择时使用当前默认 Profile。
- 每个 Turn 冻结所选 Profile 的当前 revision。后续修改只影响下一 Turn，不改写历史回答。
- `paused` 时仍记录可审计的空 Snapshot，不向模型注入 Profile 或条目。
- Agent 推导的长期偏好、经验或目标通过 Memory Tool 创建带 `conversationId/turnId` 来源的个人记忆，校验后自动收纳。
- 个人记忆无需逐条确认，用户在个人记忆页面编辑、停用或删除。模型贡献不获得覆盖、删除已有记忆的权限；语言与存量转换遵循 [个人记忆 ADR](/technical/adr/knowledge-save-and-chat-capture.md)。
- Snapshot 与 Turn/Conversation 生命周期绑定并加密保存；隐私导出包含来源与 revision，删除会话或账号清除时删除正文。审计只保留 digest、类别和删除事实。

Task Preflight 继续独立冻结 Task Personal Memory Snapshot，但 Chat 与 Task 必须消费同一个 `PersonalContext` schema 和优先级合同。Runner 需要把冻结 Profile、目标和条目写入只读的私有 Stage Context；不能只在 Task Snapshot 中展示而不让 Agent Runtime 消费。Sandbox 不获得 Personal Memory 长期写能力。

## Tool Registry 与副作用

平台拥有版本化 `WorkspaceAgentToolRegistry`。每个 Tool 声明稳定名称与版本、JSON Schema 输入输出、Query/Action Form 类型、所需权限、风险、幂等语义、超时、输出上限、脱敏与审计规则。每个 Turn 只向 Eino 投影当前身份被允许使用的工具。

- Query Tool 只读，可以由 Agent 自动调用，例如资源状态、Knowledge Recall 和任务查询。
- Action Form Tool 只生成用户可编辑的确定性请求表单，例如 Task/Flow、开发机、部署或 Memory Candidate 表单。
- 产生业务副作用的平台 API 不投影给模型；只有 Console 收到用户点击后才能调用。

模型不能直接执行 Command Tool，也不能提交 Action Form。Console 必须复用现有领域 API 的身份、RBAC、CAS、幂等、审计和 Secret Lease，不在 Chat 子域复制 Task、Development Environment、Serverless 或 Connector 事务；Action Receipt 必须由 Control Plane 根据真实资源规范化，不能信任客户端 URL 或模型输出。

## Agent 拓扑

首版只有一个 Platform Assistant。Planner Agent 通过 `propose_task_flow` Tool 返回 Flow Proposal；Control Plane 继续执行校验、风险升级、审批与冻结。Codex/Claude Execution Agent 仍在 Workflow 对应的 Task Sandbox Stage Attempt 中运行，Serverless 形态的 Agent Run/Session 仍由 Agent Session Pod 执行。Platform Assistant 不通过 Eino Handoff 创建第二套 Planner、执行器或多 Agent 状态机，也不在 Agent Bot Server 内直接处理用户工作。

只有真实业务证明一个对话 Agent 无法在预算、权限或专业边界内完成协调时，才新增对话级 Handoff。任何后续 Agent 仍必须共享同一 Turn、Event、Tool Registry、ActionProposal 与平台状态权威。

## 选型与替代方案

选择 Eino 的原因是其 Go 原生 Agent/Tool/Streaming 抽象能够减少自研流式 Tool Loop、Provider 消息归一化和回调机制。采用可替换 Adapter 与远程 Agent Bot seam，是为了隔离 `v0.9.x` 的版本演进风险、允许模型执行独立扩缩容，并让嵌入式、独立 Deployment 与多容器单 Pod 共享同一领域合同。

未选择 LangGraph 作为核心，是因为 Python/TypeScript Sidecar 会引入第二运行时，并与现有 Flow DAG、PostgreSQL/CAS、审批和 Runner Event 重复建模。未选择 OpenAI Agents SDK 作为核心，是因为平台要求 Go 内嵌与 Provider-neutral 合同。未选择完全自研 Loop，是因为流式 Tool Call、中断、重试和多 Provider 差异会形成不必要的框架维护面。

## 后果

正向后果：Chat 的产品承诺与真实执行边界一致；现有 Planner、Task、Memory、Knowledge、Gateway 和审批能力得到复用；模型更换或 Eino 替换不改变领域合同；每次行动都可追溯到用户、Turn、上下文、模型、工具、审批和资源。

成本与风险：需要新增 Turn/Event/Proposal 持久化与 Worker；需要建立 Eino Adapter 和 Provider 兼容测试；Personal Memory Snapshot 的保留和隐私删除必须覆盖 Conversation；Task ACP 的 Memory 消费缺口必须同步修复；ContextAssembler 的裁剪会影响行为，需要可观察的预算和回归夹具。

## 实施顺序与完成标准

1. 建立 Workspace Agent 领域 Port、Turn/Event/ActionProposal schema、PostgreSQL migration 与幂等 Worker。
2. 建立 ContextAssembler、统一 PersonalContext，并先补齐 Task ACP 的实际 Memory 注入。
3. 接入固定版本 Eino 与 OpenAI Responses Adapter，只开放 Query Tool。
4. 接入 Action Form Tool、可编辑确认卡、Console 确定性 API 调用、可信 Action Receipt 和资源状态回流。
5. 接入 Personal Memory Candidate 写回、来源、隐私导出与删除。
6. 建立 Agent Bot 双向执行合同、独立进程与 embedded/sidecar/remote 部署形态，并验证 Tool Call 仍由 Control Plane 授权执行。
7. 完成 Anthropic Messages Adapter、预算治理、恢复测试和认证业务 E2E。

完成必须分别证明：领域/Repository/Worker 测试；Provider 流式与 MCP Tool 兼容测试；Conversation Workspace 不可切换与 Tool 参数篡改拒绝；Memory user scope、paused、revision、digest 和 自动收纳、语言更新与用户编辑删除测试；Action Form 未点击不执行、确定性 API 幂等、RBAC 与可信回执测试；进程重启恢复；Console 事件回放；真实登录态下从 Chat 生成表单、用户编辑并点击、创建资源、查看运行状态和得到最终结果的业务 E2E。单元测试、构建、部署 Smoke 或公开 Demo 都不能单独证明该 ADR 已完整实现。

## 相关页面

- [Fusion 产品策略与领域模型](/business/product-strategy-and-domain-model.md)
- [Fusion 系统架构与技术决策地图](/technical/architecture-overview.md)
- [Fusion 桌面工作台体验](/technical/adr/console-workspace-experience.md)
- [Knowledge 保存与 Agent Memory 边界](/technical/adr/knowledge-save-and-chat-capture.md)
- [Agent 动态编排与 Flow 市场固化生命周期](/technical/adr/agent-generated-flow-lifecycle.md)
- [Task 与 Agent 执行可观测性](/technical/adr/task-agent-observability.md)
- [Agent Bot 真实 Gateway Smoke](/technical/operations/agent-bot-smoke.md)


## 2026-09-09 输入控制、上下文与消息侧聊

- Composer 常驻显示最近一次模型请求的输入 token 与模型窗口百分比。分子来自最后一次 Provider 请求的 prompt usage，不使用 Turn 内多次调用的累计 token；Provider 未返回统计或模型容量未登记时明确显示未知。LLM Gateway 模型可登记 `contextWindowTokens`，接受 Turn 时冻结，修改配置不改变已接受 Turn。
- `/skill` 搜索 Capability Registry 中可访问的已发布 Skill。请求携带 `capabilityId` 与 `releaseVersion`，服务端读取受权 release bundle 的 `SKILL.md` 并冻结正文、名称和摘要；客户端提交的正文不能覆盖发布内容。引用不自动增加工具或执行权限。
- 同 Conversation 的输入持久 FIFO 排队；接受入队与正式交付分开：待发送正文由 Turn 提供，只显示在 Composer 上方的队列，不提前进入公开消息历史或创建正常聊天气泡。前一轮完成全部执行并到达终态后，Worker 才可领取下一条，并原子记录首次交付时间。排队消息可编辑或取消，已领取消息不可编辑。排队顺序独立于时间戳，重试等待及过期 lease 重领不能越过队头；不同 Conversation 可并发。原始接受文本独立保存，编辑不破坏请求幂等身份。
- `/clean` 保留历史消息的展示和个人长期记忆，仅重置后续 Agent Context 的对话历史边界。会话内以横线标识当前有效上下文起点，位置以服务端持久化 `contextStartAt` 为准，重新打开仍保留。清理后第一轮不得携带边界前消息；后续轮次仅累积边界后的对话，不能从完整展示历史重建旧上下文。旧用量统计同样受该边界过滤；系统提示和独立个人记忆仍按既有策略注入。有运行中或排队 Turn 时先完成或取消，避免隐式丢弃用户输入。
- 2026-09-10 用户再次明确：仅保留待发送队列中的侧聊入口；已聊过的历史消息不再提供侧聊入口。入口复用临时侧聊承载区，不创建持久 Conversation Fork；既有 Fork API 和历史数据保留兼容。参见下方临时侧聊合同。
- Worker 将已完成 Turn 的 user/assistant 按 Turn 关联组装；队列中下一条 user 比上一条 assistant 更早入库时，上一轮回答仍必须进入下一轮上下文。远程 Agent Bot 合同携带同一历史结构；历史按明确字符上限裁剪并标记省略，不能声称实现了语义压缩。

实现证据：`workspaceagent/chat_context.go`、`queue_repository.go`、`runtime.go` 与 `worker.go`；HTTP `chat/context/clean`、`chat/conversations/fork`、`chat/queue/message`。部署与认证 E2E 状态以本次任务 Review 为准。


## 2026-09-25 Side chat 工作区呈现

依据用户提供的 Codex 截图，Side chat 改为右侧独立标签工作区，主/侧会话默认近等宽；空态居中，来源收进 Composer 引用 chip。手机区域切换继续保留挂载，显式关闭清空侧聊，主草稿保留。新增 `/side [问题]` 从已有主消息进入侧聊草稿，保留原排队消息入口；无来源时不把命令发送为主任务。该条取代下节仅队列入口的限制，服务端授权、只读、无持久化和沉淀合同保持。

## 2026-09-10 待发送消息的临时侧聊合同

- 入口仅位于待发送队列行；运行中继续输入的操作显示“加入待发送队列”。用户与 Agent 的历史消息下不再放置侧聊图标，开启侧聊不强制打开空文件栏。
- 既有临时侧聊承载区支持双布局：默认左主会话、中临时侧聊、右协作/文件；可切为左主会话、右上协作/文件、右下临时侧聊。侧聊不得替换或遮挡文件和协作工作区。
- 拖动侧聊标题处把手到停靠预览后释放切换布局，布局选择器提供键盘等价操作；分隔线只调整宽高，支持键盘和恢复默认。切换布局只改变同一组区域的排列，不重挂载聊天或编辑器，不取消请求，不清空草稿、选区或协作配置。
- 小屏通过区域标签切换主会话、侧聊和文件协作，隐藏区域继续保留状态；切换区域不是关闭侧聊。只有显式关闭侧聊及下述生命周期边界才丢弃其内容。
- 文件引用使用文件路径和选区摘要，快照渐进展开；不把序列化 JSON 和上下文提示语直接铺满侧聊。此展示变化不重写服务端读取的父消息。
- 从队列消息开始时只引用选中的待发送输入与父会话有效上下文，不引入其它未来排队输入，不自动执行选中的排队请求。服务端从授权父会话读取暂存正文，不要求它已出现在公开消息历史。服务端每次重验父 Conversation 的 User/Workspace 权限和消息身份；浏览器不能提交系统消息或伪造父会话身份。
- 临时侧聊历史仅在组件内存中保留。关闭、刷新、切换 Workspace/主会话或离开页面即丢弃；关闭时取消在途请求，迟到结果不得重建会话。主会话历史不受影响，既有持久侧聊历史不自动删除。
- `POST /api/v1/chat/sidecar/send` 同步执行临时请求，不创建持久 Conversation、Turn、Job、Event、队列或 Memory Candidate，不走长期记忆装配/提炼。请求携带父 Conversation/消息定位与临时 user/assistant 历史；响应只返回回答和可用的用量统计。浏览器 Query 缓存、URL、localStorage 均不保存侧聊内容。
- 模型权限沿用父会话类型：智能助手固定平台模型，Agent Session 从允许的模型目录选择。侧聊复用 Runtime 的模型协议和预算；不自动继承主会话的审批、设计变更或角色执行状态。临时聊天不装配需要持久执行状态的操作工具；可访问能力以服务端实际授权的只读工具为准。
- 失败保留当前草稿，失败轮不加入后续历史；不把主会话的持久 FIFO 行为套到侧聊。当前为同步回答，流式输出与可恢复后台执行不属于此实现。

实现与验证证据记录于[任务 Review](/tasks/todo.md)。外部模型服务自身的数据保留由 Provider 配置约束，本合同保证 Fusion 不保存侧聊正文，不把它扩大为第三方保留策略承诺。

## 消息呈现：公开推理、Markdown 与 trace-id（2026-09-10）

用户确认 Agent Bot Chat 采用接近 ChatGPT / Claude 的简洁阅读样式。正文不套卡片，代码块采用单层浅色底与复制图标，表格用轻量横线；协作侧栏默认收起，显式文件深链接仍打开对应侧栏。消息下方提供 Markdown 复制与 trace-id 复制，桌面和移动端均可访问；侧聊入口按最新合同仅保留在待发送队列。

锁定的 Eino `v0.9.15` 已提供 `Message.ReasoningContent`；OpenAI Responses 对应 `AgenticMessage.ContentBlocks[].Reasoning.Text`。仅消费模型 API 实际返回的可展示文本或摘要，不读取或保存 `Signature`、`encrypted_content`、redacted thinking 或其它非公开推理数据；不主动开启新的 thinking 预算。[Eino 官方说明](https://www.cloudwego.io/docs/eino/faq/)。

`RuntimePresentation` 与最终 `Text` 分离，通过嵌入式和远程 Runtime 一致返回，并保存在 `turn.succeeded` / `turn.failed` 终态事件的 `presentation` 中。它是受会话访问控制保护的展示元数据，不进入普通 Message 正文或之后的模型 History。它明确允许上述 Provider 公开返回的推理文本；前文禁止秘密和非公开隐藏推理进入事件的约束继续适用。工具循环按顺序聚合，推理最多 32 KB（截断时明确提示），最多 12 个去重 trace IDs，每个最多 256 个可打印字符。

trace-id 来自实际 Gateway HTTP 响应头 `X-Trace-Id`，失败响应同样保留；不把 Conversation ID、Turn ID 或响应正文中的标识伪装为 trace-id。没有 trace-id 的旧轮次不显示复制入口。推理默认折叠，当前随轮次终态展示，未声明逐 token 流式展示。复制 Markdown 只复制最终正文，保留代码围栏、表格、列表和链接；代码复制只复制该代码块内容。剪贴板失败有可访问反馈。


## 失败详情渐进展示（2026-09-11）

失败摘要与错误码保持可见，`Turn.failureMessage` 使用共享 Disclosure 默认收起，按失败 Turn 身份重置展开状态；详情为纯文本，保留换行且长内容只在自身边界内滚动。旧记录缺少详情时不展示空入口；历史已丢失的实际原因不伪造补齐。

运行失败在共享 HTTP transport 保留状态分类，经 `RuntimePresentation.failureReason` 与 AgentBot protobuf `failure_reason` 传递；Worker 将认证、权限、限流、超时、上游不可用和请求拒绝映射为安全中文 `failureMessage`，未知传输或解码失败使用通用运行失败，不能误报配置或权限根因。失败事件保留类别及已有 trace-id，继续受 Conversation 访问控制保护；不直接返回上游原始响应体、URL、错误字符串或凭据。该类别不改变 `runtime_failed` 终态、不重放请求，也不进入模型历史。实现与验证范围见[任务 Review](/tasks/todo.md)。


## AgentBot 计划执行闭环（2026-09-11）

用户确认 AgentBot 应根据计划自主执行并验收，不依赖反复发送“继续”。闭环属于 Control Plane 的 Agent Session Worker；Eino 保持三协议一致的单窗口模型与工具运行时，远程 AgentBot 继续通过已有 RuntimeRequest 和 MCP 回调访问平台工具，不迁移到 ACP 或新增独立调度权威。

### 执行与完成

- 普通问答没有激活计划时保持一次推理的现有语义。多步骤工作由模型建立计划；激活后，普通文本不构成任务完成。
- `fusion_plan_update` 发布完整计划，步骤有稳定 id。省略 id 时按正文生成；更新已有 id 可省略正文，由平台保留原文。禁止未完成 id 消失和激活后清空计划；允许增补、排序以及更新状态。
- 当前计划还有 pending/in_progress 时，Worker 保存执行记录并开启下一窗口。所有步骤完成后进入独立验收窗口；模型发现问题须重新更新计划并修复。
- `fusion_plan_finish` 以 completed 或 blocked 提交结构化结果。completed 要求计划非空且全部完成、已经进入验收轮、非空验收说明；执行过业务工具时，还必须引用验收轮新产生的有效回执。旧回执、不存在的编号和读取计划本身均不能作为新验收证据。纯文本任务允许以实际内容和验收理由完成。
- 回执证明工具按合同返回，不自动证明业务成功。模型必须检查真实退出状态、产物与原始目标，不得把命令返回、测试未运行或审批待处理描述为完成。完成后的同批次工具不再执行。
- Ask User、既有受控工具返回的审批等待、明确阻塞、取消、权限变化与失败均停止推进。Turn succeeded 在等待输入/审批时仅表示该次推理已经结束，不能解释为计划任务完成。

### 窗口、恢复与权限

默认最多 16 个执行窗口、总计 30 分钟；主会话每窗口沿用 120 秒、8 次模型和 16 次工具调用，因此最多允许 128 次模型与 256 次工具调用。每窗前续租；开始时间和已使用窗口持久化到 Job.Checkpoint，Worker 重领不能重置预算。连续三个窗口无计划或业务工具进展则停止。

只有 `runtime_loop/model_budget_exhausted` 且本窗口已完成业务工具、无未确认副作用时，可在总预算内继续。工具预算耗尽、提供方失败、网络/工具超时和取消不作为自动重试入口；模型、协议和凭据仍使用该 Turn 的冻结选择。

外部 Command/Proposal 执行前写入 inFlight，完成并校验输出后清除；崩溃留下未确认状态时拒绝自动回放。Query 中断不被误判为未确认副作用。框架不会自动重放已完成命令；模型读取已确认回执后可明确发起下一次调用，因此修改代码后可以重新运行相同测试。

每窗口和每次工具调用前重新解析身份并核对授权指纹；Workspace 访问、平台角色或成员角色变化时停止，不沿用旧授权继续运行。工具内部的资源授权、Schema、超时和输出限制保持有效。

接受原生问题的答复时，只从正式 QuestionResponse 绑定的相邻源 Turn 恢复可见计划，遵守 ContextStartAt；拒绝、取消、普通新消息及无关会话不继承旧任务。答复形成用户授权的新 Turn，重新采用其冻结配置与预算。当前实现没有承诺从任意自然语言“继续”推断旧计划身份。

### 数据与证据边界

Job.Checkpoint 保存完整计划、窗口、验收状态及工具回执。工具回执只保存参数/输出 SHA-256 和白名单结构化状态、退出码、计数；不持久化命令参数、stdout、文件正文或自由文本工具结果。续跑摘要是最多 8 KB 的合法 JSON 数据，保留全部步骤 id/状态，按需缩短正文预览并保留有限最近回执；通过 `fusion_plan_read` 分页读取完整计划。进度放入有界 Runtime History，原 TrustedContext 的身份 JSON 与 8 KB 限制不变。

`plan.execution` 仅发布窗口、阶段及完成数量，不公开私有 checkpoint。原 `plan.updated` 继续驱动现有计划 UI。失败使用既有详情展示路径给出预算、无进展、权限变化、阻塞或未确认副作用的具体类别。

验证使用真实 Worker、Eino HTTP fixture、三协议与本地/远程运行组合，以及独立 PostgreSQL；证明运行控制与持久化合同，不等同于真实模型能完成任意业务任务，也不等同于已部署。源码与测试入口为 `workspaceagent/plan_execution.go`、`plan_resume.go`、`plan_execution_test.go` 和 `runtime/eino/plan_execution_integration_test.go`。


## Agent 会话开发机执行缺口核查（2026-09-11）

既有 Agent Session 合同不变：使用用户唯一个人开发机中的 Conversation Workspace。当前文件编辑能力已经进入 Application API，但普通 Agent Session 的 Worker 仍未装配文件读写或命令执行工具；两类会话仍共用 Platform Assistant 默认提示词。协作工具和原生计划工具不补足这个执行缺口。

用户进一步确认：Agent Session 的 Agent Runtime 进程和模型/工具循环必须运行在用户个人开发机内，以绑定的 Conversation Workspace 为默认 cwd，直接使用本地文件系统和进程执行能力。不得以服务端 Agent 经 HTTP 文件 API 远程操作开发机替代此合同。Runtime 在开发机运行不表示模型推理服务也必须在开发机，模型请求仍可使用既有 Gateway。

控制面保留身份授权、会话与 Turn 权威、调度、取消、审计和事件持久化。通信通道可承载会话控制与事件流；Console 文件 API 用于浏览、预览和用户编辑，不构成 Agent 的远程文件执行后端。assistant_chat 保持平台助手边界。迁移应保留模型冻结、预算、续跑及权限合同，具体进程管理和传输协议在实现设计中确定。

完成条件同时包含开发机内 Agent 进程、实际 cwd、本地工具执行、文件修改、命令退出状态、测试和 diff 回执。文件面板刷新只作为补充证据。此为确认的目标，当前实现尚未迁移；源码与验证证据见[任务 Review](/tasks/todo.md)，历史截图原 Turn 未重放。

### Assistant 与 AgentBot Server 的职责澄清

用户确认保留 Control Plane 侧 Agent Server 的 Assistant 角色；AgentBot 的会话执行服务部署在个人开发机。不得将 AgentBot Runtime 迁移解释为删除 Assistant Server。平台侧规划能力的归属另按既有助手职责核对，不作为开发机工作会话运行时。

当前讨论的推荐实现是复用 ACP Adapter 和原生 Agent：开发机内会话服务充当 ACP Client，管理 Adapter 与 Agent 进程，固定 Session cwd，在本地处理需要的文件与终端回调；Control Plane 转发会话命令并持久化平台事件，Console 统一展示 ACP 投影。Codex Adapter 驱动 Codex App Server；现有 Claude Adapter 使用 Claude Agent SDK，不能将其实现版本伪称为独立 CLI 版本。

用户已确认运行时选择策略：新建会话时选择 Codex、Claude 等可用运行时，平台提供默认值，创建后固定；模型只能在该运行时支持的范围内选择，不允许用模型切换隐式替换运行时。讨论时尚未实施；后续源码与验收状态见下方开发机 ACP 会话决策及任务 Review。

长期会话必须独立于 Task/Attempt 生命周期，并验证原生会话身份、持久存储、断线回放和运行恢复。ACP 统一协议不承诺所有 Adapter 支持相同能力，恢复须按初始化协商及锁定版本验证。依据：[ACP Session Setup](https://agentclientprotocol.com/protocol/v1/session-setup)、[ACP File System](https://agentclientprotocol.com/protocol/v1/file-system)、[ACP Terminals](https://agentclientprotocol.com/protocol/v1/terminals)；已有工程边界见[ACP Runner ADR](/technical/adr/acp-stage-agent-runtime-and-runner-state.md)。

当前可复用 Adapter 启动、模型兼容校验、事件投影和时间线。现有 Task Driver 每次调用 NewSession，未形成长期会话恢复路径；runnerClient 对权限请求优先自动 allow_once，Codex Gateway 假设 Task 外层隔离并禁用内部审批。因此不能直接将该执行配置搬到持久个人开发机。开发机会话应保持现有审批语义，并建立独立原生会话绑定与恢复合同；cwd 是工作目录，不独自构成权限隔离。

## 开发机 ACP 会话决策（2026-09-11，已确认）

用户认可上述职责划分与运行时选择方案，实施合同如下：

- Control Plane 保留用户与 Workspace 授权、Conversation/Turn 权威、幂等接收、活动租约、取消、审计和事件持久化；原 Agent Server 继续服务 `assistant_chat`。`agent_session` 的模型与工具循环不回退到控制面 Eino。
- 用户个人开发机中的独立会话管理器作为 ACP Client，启动固定版本 Adapter 和原生 Agent。进程默认 cwd 为 `/workspace/sessions/<workspace-id>/<conversation-id>/`，与已有文件工作台指向同一磁盘目录。本地文件读写和终端执行发生在开发机；Console 文件 API 继续供用户浏览与编辑。
- Conversation 创建时冻结 `runtimeId=codex|claude`。新会话优先提供可用 Codex 默认值，无兼容 Responses 模型时可默认 Claude；明确选择不可用运行时时返回错误。每个 Turn 冻结当前运行时兼容模型与凭据 revision，不在执行失败后跨 Runtime 或协议重放。
- 原生 Agent 直接访问 Control Plane 已为该 Turn 解析并注入的冻结 Gateway 地址与 API Key；Control Plane 不转发模型请求或流式响应。模型、协议和凭据 revision 仍由 Control Plane 决定并冻结，运行失败不得跨协议或跨凭据重放。该出站调整不改变平台 MCP、Action Form、RBAC、审批、事件或生命周期权威；入站仍由既有 Gateway/认证链路控制。统一网络边界见 [Sandbox 模型与 Git 直接出站边界](/technical/adr/sandbox-direct-egress-boundary.md)。
- 开发机复用常驻 ACP 进程与原生 Session ID。进程丢失或连接配置变更后，只在 Adapter 支持且实际成功加载原会话时恢复；没有原生恢复能力、加载失败、上轮副作用结果不明都明确失败。平台重连先回放同 Turn 记录，不能把同一个 Turn 当新 Prompt 执行。
- 旧平台会话首次建立原生 Session 时，仅导入经过既有上下文边界与预算裁剪的历史文本作为参考，不重新执行历史请求。用户明确执行「清空上下文」时，新的单调 ContextBoundary 才允许建立全新原生上下文；文件与 Runtime 绑定保留，同一边界重连不能重复清空。临时只读侧聊继续使用平台助手能力，正式 fork 的后续工作 Turn 进入独立开发机会话。
- 原生工具模式由既有 ActionMode 控制：用户于 2026-09-11 追加要求默认 bypass，更新初版 automatic 仅自动单次批准的实现。`automatic` 映射 Codex `agent-full-access` / Claude `bypassPermissions`；`confirm_each` 与 `smart_approval` 保持 Codex `read-only` / Claude `default`，对 Adapter 的权限请求等待用户。原生绕过审批不扩大平台 IAM，不绕过平台工具的强制业务策略。若 Adapter 不声明目标模式，明确失败，不静默替换模式。
- 新 Agent 会话在未保存个人偏好（revision=0）时默认 automatic；已保存偏好、显式请求与已有会话绑定优先，实际执行仍受 Workspace maximum 限制。Assistant 默认智能审批。页面显示「全自动」，准确说明本地工具无需逐次确认；切回确认模式会在下一轮执行前重新配置原生模式。
- 工作目录和私有 HOME 不单独构成会话间隔离。默认 bypass 依赖个人开发机的外层容器边界，可操作当前用户在开发机中有权限访问的文件与命令。容器继续采用非 root、禁止提权、cap-drop ALL 和只读 rootfs；不切换 privileged。
- 锁定 Codex 版本的普通 Linux 沙箱需要 Bubblewrap namespace 条件，初版单次审批探针记录保留。追加 bypass 探针在同类非特权 Docker 容器内证明 Codex 和 Claude 不产生普通权限回调即可实际写文件，避免默认执行依赖 Bubblewrap。模型响应使用 HTTP fixture，目标 Kubernetes 和真实模型业务 E2E 仍需在发布时验证。参考 [Codex 沙箱](https://learn.chatgpt.com/docs/sandboxing) 与 [审批和容器运行说明](https://learn.chatgpt.com/docs/agent-approvals-security)。
- 受治理的平台知识、提案、设计编辑、个人记忆候选与 RoleAgent 协作工具通过当轮 MCP 桥提供。桥绑定当前主体和执行租约；凭据只进入临时 Header，URL 定位签发它的控制面副本。平台 MCP 不提供远程本地文件/终端工具。
- Console 将 ACP 正文、工具、权限与状态投影到现有会话，ACP Plan 继续显示在 Composer 上方的原计划面板。原生 Agent 拥有内部执行循环；ACP `end_turn` 只证明本轮结束，不等于业务验收成功，不以旧 Eino 自动续窗补发 Prompt。
- 个人记忆快照和显式选择的 Skill 文本保持冻结后注入。会话私有 HOME 不复制个人原生凭据或全局配置；全局已安装 Skill/MCP 的自动继承需要另行建立受管投影合同，本实现不声称具备此能力。

实现入口：`workspaceagent/development_session.go`、`runtime/sessionmcp`、`conversationworkspace/agent_session.go`、`agent-runner/internal/agentsession` 与 Console `agent-acp-timeline.tsx`。测试、真实 Adapter 证据和部署状态以[本次任务 Review](/tasks/todo.md)为准；本节不将源码完成等同于已上线。

## 2026-09-12 ACP 会话体验迁移决策

本节是用户确认的目标合同，实现与验证进度见[任务 Review](/tasks/todo.md)。它补充开发机 ACP 运行边界，并替代旧临时侧聊合同中 Agent Session 直接调用 Control Plane Runtime 的路径；Assistant 临时侧聊保持原平台 Runtime。

- 主会话、输入框上方计划面板、临时侧聊与左侧消息轴保留原有布局与交互。ACP Client 消费结构化事件，Console 维护会话投影，不从自然语言猜测计划状态。
- 计划进度来自 ACP `plan` 完整快照，每次替换，不累积旧条目。计划进度与规划工作模式分开：提供进度不代表运行时支持规划模式，规划模式也不保证模型生成计划事件。面板优先跟随正在运行的 Turn，后续排队输入不遮住当前计划；没有运行中 Turn 时取最新 Turn，空快照隐藏，切换轮次不混入旧计划。
- 工作模式与审批偏好分别表达。Codex 锁定适配器提供 `collaboration_mode`；Claude 原生 `mode` 同时承载规划和审批，因此规划阶段使用 `plan`，回到普通工作模式再按已保存审批偏好映射。支持项从原生配置响应投影，不伪造能力或静默降级。退出显式规划须经用户确认，不受 bypass 自动允许逻辑覆盖。
- Agent Session 临时侧聊由个人开发机创建独立临时 ACP 上下文，引用授权父会话和选中的排队输入；不读取其它未来排队输入、不执行排队请求、不自动合并回主会话。它不占用主 ACP Session，允许主会话继续执行。
- 临时侧聊保持只读，不继承主会话 bypass、平台执行工具或 MCP 写权限。仅注入已授权文本上下文和临时模型授权，采用独立工作目录与原生配置目录。临时历史只包含 user/assistant 文本，不把工具结果伪装成用户输入。
- 关闭或取消侧聊时停止在途运行并清理临时进程与文件；浏览器丢弃临时消息，平台不创建持久 Conversation、Turn、Event、Memory。原生 CLI 本地会话记录也纳入清理，不能仅清前端状态。外部模型服务自身保留策略仍由 Provider 配置决定。
- 左侧消息轴基于实际显示的稳定 User/Assistant 锚点。ACP token、工具事件不产生刻度；最终消息与流式消息去重后仍保持 Assistant 锚点，回看时新内容不强制滚底。

协议依据：[ACP Plan](https://agentclientprotocol.com/protocol/v1/agent-plan)、[Session Config Options](https://agentclientprotocol.com/protocol/v1/session-config-options)。适配器实际行为与测试结果由任务 Review 记录，协议定义本身不替代运行时验收。

## 2026-09-12 原生工具能力与 ACP 失败终态

- `supportedProtocols` 只声明模型接口协议，不意味着支持 Codex 的全部托管工具。当前 Gateway 模型合同没有声明托管 WebSearch 能力，开发机 Codex 主会话与临时侧聊显式配置 `web_search=disabled`，不依赖原生 CLI 的默认搜索设置。已有受管 MCP 与普通原生工具保持原合同；未来开放托管搜索应先建模对应能力。
- ACP Client 初始化声明 JetBrains AIR v1 `sessionFailure` 扩展。Prompt 返回 active typed failure 时按结构化类别和脱敏消息发出失败终态，即使 stopReason 为 end_turn 也不能记为成功；cleared 状态和普通助手正文不能被误判为失败。
- Codex 对未知模型的 metadata warning 与 Provider 拒绝分别处理；警告不代表 Responses 协议不可用，也不能当作成功证据。第三方模型仍需实际请求验证其工具兼容性，不按名称伪装为已知 OpenAI 模型。
- 实现：[会话 Manager](../../../components/agent-runner/internal/agentsession/manager.go)、[临时侧聊](../../../components/agent-runner/internal/agentsession/sidecar.go)、[真实 Adapter Gateway 回归](../../../components/agent-runner/internal/agentsession/codex_gateway_integration_test.go)。本地真实 CLI 对模拟 Gateway 的验证不代表 ApiGo 真实推理或已部署，边界见[任务 Review](/tasks/todo.md)。

## 2026-09-12 原生上下文占用投影

- 开发机 ACP Client 将 `usage_update.used/size` 映射为 `agent.acp` 的 `kind=usage`、`contextUsage.usedTokens/capacityTokens`，通过既有有序事件持久化与重连回放链路传递。仅转发数值，不复制 Adapter 任意元数据。
- `latestContextUsage` 同时读取原生 usage 快照和已有平台 Runtime 的成功终态统计。原生使用情况无需等待 Turn 成功，失败终态不抹除之前已观测的占用；清空上下文继续按 `ContextStartAt` 排除旧统计，压缩后采用最新较小值。
- 当前占用与累计计费用量分开。不得将 PromptResponse 累计 input/output 或聊天文本长度充当原生上下文占用；容量采用运行时上报值，不按模型名称硬编码，缺少统计仍保留未知状态。
- 实现依据：`contracts/agentbot/v1/session.go`、`agentsession.client.SessionUpdate`、`workspaceagent.latestContextUsage`；真实 Codex + 本地 Responses 网关回归与投影验收见[任务 Review](/tasks/todo.md)。此验证不等同已部署环境或真实外部 Provider 验收。

## 2026-09-29 上下文占用分段明细

- Pi 运行时在每次模型调用前（扩展 `context` 事件）按来源估算上下文：系统提示词、规则与项目上下文（`<project_context>`）、Skills 清单（`<available_skills>`）、内置工具定义、MCP 工具定义、用户消息、助手回复、工具结果、压缩摘要、扩展注入消息。估算口径与 Pi 压缩一致（字符数 / 4，图片固定计数）。
- 估算经 CLI loopback bridge 交给 pi-acp，在该次调用的 `usage_update` 中按真实 `used` 等比缩放（最大余数法），写入 `_meta["fusion/context"]`（`schemaVersion=1`）。总量始终来自 Provider 实测值，分段只表示占比估算。
- `contextUsage.breakdown` 仅接受 `agentbotv1.ContextUsageCategories` 中的已知分类，分类不重复、各段为正且总和等于 `usedTokens`。Runner 遇到不一致时丢弃明细并保留总量；Control Plane `sessionstream.ValidEvent` 拒绝携带不一致明细的帧。只转发分类和数值，不转发提示词或工具内容。
- Claude 运行时升级到 `claude-agent-acp@0.84.0`（Claude Agent SDK 0.3.284）后，构建补丁在每轮 `result` 的 `usage_update` 前调用 `query.getContextUsage({ detail: "summary" })`，即 `/context` 同源数据；summary 档只用上次响应 usage 与本地估算，不额外调用 token 计数接口。映射为：System prompt→`system_prompt`、System tools→`tools`、MCP tools→`mcp_tools`、Memory files→`rules`、Skills→`skills`、Custom agents→`agents`、Messages→`messages`；deferred 行、Free space 与 (Auto)compact buffer 不计入。结果同样按本轮 `used` 缩放后写入 `fusion/context`。
- SDK 控制请求串行执行，而 Prompt 返回后 Runner 不再接收迟到的 usage，因此该调用在 `result` 分支内同步等待，最长 3 秒；超时或失败只报告总量。每轮因此最多增加该等待时间，真实延迟需在部署环境实测。
- 升级后 Claude 执行锁的 adapter 版本变为 0.84.0；已锁定 0.63.0 的任务在新 Runner 上会因版本不一致而拒绝恢复，与现有不可变执行锁语义一致。overlay 镜像不重装 adapter，基础镜像仍为 0.63.0 时补丁脚本的版本检查会失败，必须重建基础镜像。
- Codex 运行时及任务 WorkNode 会话仍只有总量，Console 在缺少明细时只显示总量。Console 入口改为 Popover：点击或 Enter 打开，Escape 关闭并归还焦点；明细用 SVG 分段条和列表展示，颜色映射到 `@theme` 的 `context-*` 语义令牌。

## 2026-09-12 Codex 受管模型元数据目录

- 模型目录由 Fusion 根据当轮冻结模型生成，不要求用户手写 Codex 配置，也不把 DeepSeek 等第三方模型重命名为 GPT。开发机镜像构建时用同版本 `codex debug models --bundled` 导出内置目录；Runner 加载该只读资产，保留内置模型的完整指令、能力和扩展字段。
- Control Plane 将已解析的 `ContextWindowTokens` 通过主会话、侧聊、协作成员合同传入 Runner。存在平台容量时覆盖选中模型的上下文边界；缺失时不在目录中伪造容量。前端继续显示原生运行时上报的有效容量，例如当前 Codex 对 1000000 token 配置上报 950000 token，不能将两个数值直接判为不一致。
- 未命中内置目录的模型新增真实 slug、显示名称和中性编程指令。当前合同未声明的推理、图像和并行工具能力采用保守策略：文本输入、并行调用关闭、reasoning effort/summary 为 none；已有 `web_search=disabled` 保留。明确的 `none` 档位供 ACP 识别无需推理，空档位列表在当前适配器中会导致发送 summary=auto。
- 模型目录写到会话私有 HOME 的 `.codex/fusion-models.json`，由 Fusion 同时管理该私有目录中的 `config.toml` 启动配置及 ACP `CODEX_CONFIG`。模型目录须在 app-server 启动时读取，单独传 Thread override 无法消除元数据缺失。目录不含 API Key 或 Gateway 地址，配置文件按 0600 原子替换，不沿现有文件链接覆写外部内容。
- Codex 模型 ID 或容量改变时停止旧进程，重新生成目录并加载原 Native Session ID；Runner 恢复和临时侧聊复用同一物化逻辑。新进程启动失败必须产生失败终态并释放占用，不能丢失管理锁或自动重放旧 Prompt。侧聊独立 HOME 随临时执行清理，Claude 的原生切换行为不因该目录改变。
- 该目录说明 Fusion 采用的适配能力，不证明上游完整实现 Responses 或工具调用。真实 Codex/ACP 对本地模拟 Gateway 的主会话、切换、恢复和侧聊验证见[任务 Review](/tasks/todo.md)；发布必须同时更新 Control Plane 合同与包含目录资产的开发机镜像。真实外部 Provider 和运行环境升级另行验收。


## 2026-09-21 全局智能助手页面帮助实现

全局助手按每次发送时的页面关联理解问题，同一 `assistant_chat` 可以从普通问答转到资产设计、取消关联，再切换另一资产。`DesignSession` 属于已授权的 Turn，不能从历史会话反向继承权限；失败重试必须匹配源 Turn 的资产及 revision，并恢复源绑定快照。其它会话继续沿用原资产边界。

页面目录集中在 `components/console/web/src/lib/assistant-page-context.ts`，返回精确页面标识、资源定位、白名单视图参数、使用指引、建议问题和内部导航。前端把快照放入用户消息尾部的 `fusion-assistant-page-context` v1 JSON；沿用现有消息持久化、排队与幂等链路，显示时隐藏元数据，会话标题只使用问题正文。排队编辑只改正文，失败重试沿用原快照。取消关联发送显式 `association=none`，不删除历史，也不改变已经接收的 Turn。

页面语境来自客户端，只能作为使用说明和资源定位，不能代表授权、当前状态或未保存表单。只读工具 `assistant_page_resource__v1` 从可信运行上下文绑定 Workspace，重新检查身份和现有领域权限，只投影资源名称、状态、修订和固定诊断建议；不透传凭据、配置值、Prompt、文档正文、路径或原始错误。已接入任务、Cowork 编排/运行/服务、知识库、Flow、WorkNode、Skill/MCP/Agent、逻辑环境、观测 Run 和用户会话；项目、知识项目与观测 Session 当前明确返回 unsupported，不猜测其他资源作为替代。个人开发环境仍使用既有只读查询工具。

使用说明与真实诊断分开：页面指南直接可读，实时异常需要工具查询证据；查询失败、无权限、未找到与暂不支持分别处理。页面关联不会新增 Cowork 编排等页面的写入设计能力，修改继续使用已有授权设计工具或受控表单。

本地测试、production 构建与模拟身份/API 的浏览器验收见[任务 Review](/tasks/todo.md#2026-09-21-智能助手页面帮助补充实现)。尚无真实账号和模型端到端回答证据，未提交、推送或部署。
