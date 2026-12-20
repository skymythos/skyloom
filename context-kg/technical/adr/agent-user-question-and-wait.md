---
type: Architecture Decision
title: Agent 通用结构化提问与执行等待
description: 记录已确认的提问行为、ACP 与注入工具接入差距、问题和等待分离的设计及验收条件。
tags: [agent, acp, user-input, persistence, runtime]
status: stable
updated: 2026-11-04
sources:
  - resource: https://agentclientprotocol.com/rfds/elicitation
    title: ACP 结构化用户输入协议设计
  - resource: ../../../components/control-plane/internal/bot/chat/native_interactions.go
    title: 既有提问工具与事件
  - resource: ../../../components/control-plane/internal/bot/chat/local_native.go
    title: 开发机平台工具注入
  - resource: ../../../components/agent-runner/internal/agentconversation/execution.go
    title: 本地会话执行和中断恢复
  - resource: ../../../components/agent-runner/internal/agentsession/manager.go
    title: 原生 ACP 会话管理
---

# Agent 通用结构化提问与执行等待

## 状态与结论

用户已确认以下产品行为。当前执行范围为云 Sandbox 内的 AgentBot 托管会话与绑定成员的原生 ACP，个人机器接入已退役。历史验收结果与发布状态见文末，不作为当前部署证明。Workflow 的独立执行库和调度接入仍不在本次实现范围，不能将 AgentBot 的验证外推为 Workflow 支持。

可复用现有 ACP/MCP 接入、SQLite 会话存储、事件游标和 Console 消息流。核心改造是从“提问后结束本轮、用户新发一轮”升级到“原调用等待结构化结果后继续”，不能只扩展问题卡或 permission schema。

## 已确认的产品合同

1. 覆盖原生 ACP 与可注入工具的 CLI；不承诺仅有终端文本输出的 CLI 零改造接入。
2. 首版包括单选、多选、自由文本、多字段表单。
3. 提问时当前 Agent 等待回答，独立任务可以继续；不采用后台提问后继续推进当前 Agent 的模式。
4. 用户问题没有业务超时，直到用户明确回答、拒绝或取消。连接 deadline 与执行租约只中断等待；缺少必填答案不得擅自用默认值执行依赖步骤。
5. CLI 退出或承载等待的服务重启：问题保留，原等待结束。用户仍可回答，恢复会话后显式交付答案及原调用已中断的说明；不恢复旧 goroutine、不重放旧工具调用。
6. 正常提交回答立即回送原等待调用，不另要求用户点击“继续”，也不创建新的正常对话 Turn。仅已中断调用使用后续交付路径。

## 实施前的源码事实与差距（2026-09-15）

| 范围 | 源码事实 | 对新需求的影响 |
| --- | --- | --- |
| 旧提问工具 | `native_interactions.go:83-119` 的 `fusion_ask_user__v1` 只收 message 与最多六个字符串建议项，落 `question.requested` 后立即返回 `awaiting_user` | 没有同调用等待，也没有字段级结构化答案 |
| 托管工具装配 | `local_native.go:93-100,195-248` 注入该工具，提问后拒绝同 Turn 后续平台工具，提示 CLI 自行结束 | 该屏障不能等同原生 CLI 已暂停；需要按问题状态释放，不能保留永久 asked 标记 |
| 旧回答 | `question_response.go:17-24,72-97` 与 `application.go:401` 将答案转换成新 Turn 文本；校验源 Turn 必须是最近 succeeded Turn | 不能回答仍 running 的原调用，也不适合跨中断持久问题 |
| 旧题卡 | `components/console/web/src/components/chat-native-interactions.tsx:53-88` 仅在原 Turn succeeded 且无运行任务时允许回答；`workspace-chat-page.tsx:1983-2004` 发 chat.send | 改为专用回答命令；输入可用性取决于问题状态，不取决于整个会话是否 running |
| ACP 权限 | `agentsession/manager.go:1780-1885` 内存 channel 等待 permission；automatic 模式自动选择 allow_once | 可参考回传通道，不可复用权限语义或自动批准规则 |
| ACP 提问 | `agentsession/manager.go:987-991` 仅声明 sessionFailure 扩展，没有 elicitation handler/capability | 增加明确的 form 能力与 handler；没有后端持久服务时不得声明支持 |
| 会话持久化 | `agentconversation/store.go:70-86` 保存会话、Turn、事件、幂等命令；`execution.go:190-222` 重启终止旧执行，不重放 | 新问题与答案应跟随同一执行环境 SQLite 权威，而非另建 PG 聊天镜像 |
| 工具等待预算 | `native_interactions.go:84` 当前工具超时 10 秒；`runtime_tool.go:21,270` 上限 2 分钟；`runtime/platformmcp/session.go:79-83` 实际应用 deadline | 不能直接在旧工具 handler 里无限等待，也不能统一放大所有工具超时 |
| 整轮与授权寿命 | `local_native.go:40` 默认 1800 秒；`agentconversation/server.go:121,177` 最大 3600 秒及整轮 deadline；`conversationworkspace/agent_conversations.go:97` 授权寿命为整轮加 30 秒 | 需要统一考虑提问、整轮、MCP 连接与授权撤销，不只修改一处 timeout |

以上相对源码路径，未注明组件根的 `workspaceagent` 位于 `components/control-plane/internal/`，`agentconversation`、`agentsession` 位于 `components/agent-runner/internal/`。

### 协议与版本边界

2026-09-15 读取的 [ACP elicitation RFD](https://agentclientprotocol.com/rfds/elicitation) 标记 Completed，描述 form 模式、受限 JSON Schema、枚举多选和 accept/decline/cancel 三种响应。协议完成不代表所有 CLI 或所锁 SDK 已实现当前版本。

仓库锁定 `github.com/coder/acp-go-sdk v0.13.5`（`components/agent-runner/go.mod:8`），本地 SDK `client_gen.go:30-48` 已分发 `elicitation/create`，但要求 client 实现 `UnstableCreateElicitation`，否则 method-not-found。`types_gen.go:6773` 的旧 form 请求未包含当前 RFD 的 sessionId/requestId/toolCallId；schema properties 是开放数据，并不提供完整业务校验。

原生入口实施前必须解决该版本差距：核验可用 SDK 版本及精确 adapter 组合，或者建立保留并校验原始 scope 的局部协议适配。不得直接丢弃 scope 后仅凭“当前活跃 Turn”接收任意请求。首版定位于已绑定的执行会话；认证前提问和 URL mode 不在本次表单需求内，不能因共享 capabilities helper 被临时侧聊等不支持入口误声明。

平台超时不是 ACP 第四种标准 action。建议内部保留 `timed_out`，ACP 使用标准 cancel 加平台命名空间原因元数据；注入工具返回完整领域结果。元数据被 adapter 传到模型的能力需验证；若 adapter 无法区分超时与取消，必须明确标记差距。只在等待 handler 的父 Context 仍有效时才能把超时结果送回 Agent；整轮取消或进程退出归入等待中断。

### CLI 接入矩阵

| 执行路径 | 已有代码基础 | 新提问入口建议 | 尚需验证 |
| --- | --- | --- | --- |
| 托管 Codex | codex-acp 1.2.0 / Codex CLI 0.147.0，ACP new/load 注入 MCP | 有可靠原生 elicitation 则使用；否则显式注入工具 | 实际发起能力、长等待、字段传递、暂停与取消 |
| 托管 Claude | claude-agent-acp 0.84.0 / Claude Agent SDK 0.3.284，ACP new/load 注入 MCP | 同上 | 内置提问与 MCP 工具行为是否一致，不以 SDK 版本冒充独立 CLI 版本 |
| 托管 Pi | 仓内 fusion-pi-acp 0.1.0 / Pi 0.84.2，`components/agent-runner/adapters/pi-acp/src/mcp.ts:45-55` 转 customTools 并传 abort signal | 可先以注入工具闭环，再增加原生入口 | MCP 默认请求超时、取消释放、并行工具和重复提问 |
| 其他 CLI | 无既有 adapter 证据 | 实现同一能力端口并验收 | 不能仅凭工具可注册就宣布支持同步暂停 |

上述版本是 2026-09-15 分析时的锁定值，不代表当前安装或线上版本；当前定义与安装锁见 [原生 Harness 纳管](../native-harness-unification.md)。

## 建议架构与持久化归属

```text
原生 ACP elicitation ── ACP 适配器 ──┐
                                    ├─ 用户提问服务 ── 执行环境 SQLite
注入 ask_user_question ─ 工具适配器 ─┘        │
                                             ├─ 事件与状态查询 → Console 表单
Console 提交 ─ 当前身份授权 ─ 回答命令 ────────┘
                                             └─ 唤醒仍有效的原等待
```

建议在 contracts 新增独立提问合同，在 Runner 增加专用服务与 SQLite repository adapter，ACP 与 MCP 都调用同一服务。Control Plane 提供授权、路由和工具注册，Console 消费持久状态；工具活动仅是展示。不要同时把 Manager 的 session JSON 和会话 SQLite 作为问题权威。

本轮优先分析 AgentBot 会话路径。Assistant 的 PG 与 Workflow 的 execution.db 是另外的存储所有者：未来接同一提问语义需要各自 adapter，不能为了“通用”将其数据复制到 AgentBot SQLite。Workflow ACP client 位于 `internal/driver/acp/client.go`；Workflow 完整暂停、DAG 事件和 UI 接入需独立验收，不默认视为已覆盖。

### 三类记录

- **Question**：服务端 ID、不可变 schema、schema 版本和摘要、标题/说明、来源、User/Workspace/Conversation/Turn、Member/Agent 身份、创建时间，不设回答期限；状态为 pending/answered/declined/cancelled（timed_out 仅为需恢复的旧状态）。
- **Wait**：Question ID、运行代次、CLI 连接/调用关联、等待服务实例、waiting/returned/interrupted 状态与原因。进程中断只改变 Wait，不将尚待回答的问题自动设为取消。
- **Answer/Delivery**：动作、结构化字段值、回答者、时间、幂等键、原始答案版本、交付目标和证据；区分待交付、传输已返回、后续上下文已接纳和交付不确定。写入 socket 不等于模型已理解答案，不宣称跨进程 exactly-once 执行。

建议 `agent_user_questions`、`agent_user_question_waits`、`agent_user_question_deliveries` 与会话事件在同一 SQLite 事务维护；名称待实现时确定。问题按 Conversation 查询并分页，不依赖截断的历史事件推断所有 pending 问题。标识由可信入口绑定，不接受模型或浏览器自由指定 owner、运行代次或路由地址。

### 正常回答与中断交付

1. 验证 schema、来源和当前执行归属，事务创建 Question + Wait + 事件，提交后才展示/等待；数据库锁不可跨用户等待持有。
2. 回答命令校验当前用户、Workspace、会话所有权、问题版本和字段值。使用幂等键与 CAS，只允许一个有效终态；数据库先提交答案和事件，再通知 waiter。通知丢失可由仍存活的 waiter 回读记录恢复。
3. 原等待有效：将结果回送同一 ACP/MCP 调用。正常回答不调用 `chat.send`、不新增用户 Turn。后续平台工具是否可执行根据最新问题状态决定，替代旧的“曾提问就永久拒绝”判断。
4. 原等待已中断：答案保持待交付，页面明确“已保存，原执行已中断”。用户恢复会话后通过专用 delivery 命令，将带来源说明的答案纳入后续执行；绝不回放原工具。可参考 `collaboration_continuation.go:32-35,86` 经 SubmitTurn 重建当前权限和能力的模式，但不能照搬协作回执的自动触发。
5. 回答与超时竞争由事务裁决；问题已终态不能用晚到答案覆盖。CLI 退出本身只中断等待，所以问题仍 pending 时可以回答。显式停止任务、删除会话、权限撤销分别记录原因；停止后不能因后台答案到达而自动重新启动。
6. 交付失败或不确定不声称完成，也不自动重放。问题保留不等于离线浏览器可提交成功：SQLite 所在环境不可用时明确返回不可用，不增加 PG 离线影子队列。

### 暂停与预算

建议保持现有 Turn 为 running，以独立 `waiting_for_user` 运行子状态展示；否则所有只认可 queued/running 的排队、取消、监控和恢复逻辑都需同步修改。`agentconversation/execution.go:44,100,162` 与 `conversationworkspace/agent_conversations.go:157` 是直接受影响点。

普通工具执行预算与用户回答等待预算分开，增加显式交互工具类型/等待策略，不能按任意工具名称豁免 deadline。用户已确认问题不自动过期；连接等待仍受执行预算和授权限制，二者不能混同。无论策略如何，MCP 客户端超时、Runner deadline、授权寿命和代理超时必须一致。

仅阻塞一个工具函数不一定能暂停整个 CLI：有些 CLI 能并行工具或后台执行。必须验证提问后不再派发新的同 Agent 依赖动作，既有后台动作如何收束；不能把 prompt“请停止”作为硬保证。通用端口之外仍需要各 CLI 的暂停验收。平台可禁止未获答案的相关平台工具，但不能由此声称管住了所有原生 shell 命令。

等待不能占用跨会话全局锁。托管 Manager 按会话管理运行锁，一个会话等待回答不能阻塞其他独立会话；已退役的本机 executor 不再作为待接入路径。

### 表单与 API

建议以受限 JSON Schema 作为唯一输入契约：顶层平铺对象，字段支持文本、数值、布尔、单选和字符串枚举数组多选。字段名/选项值稳定，显示标签独立；支持 required、长度、范围和数量约束；不引入任意嵌套表单。服务端与前端校验一致；未知字段类型保留原始请求并明确拒绝展示为已知控件。

建议新增 query/respond/deliver 业务端口，经现有 owner-scoped AgentConversations RPC 暴露；外部 HTTP 路由按 OpenAPI-first 生成，不直接手改 generated client。回答命令携带 questionId、expectedRevision、idempotencyKey、action 和结构化 answers；不承载 MCP token 或任意执行地址。

Console 从 Question 状态决定输入是否可用，正常运行中的待回答问题必须可操作。共享 `UserQuestionCard` 组合现有 Input/Textarea/Checkbox/RadioGroup/Select 等原语，按实际组件库存补齐；不复用 permission card 的自动授权，也不改 Composer 的普通发送语义。关联 Member/Agent，防止多个成员同时提问时答错对象。已有 v1 问题与新合同明确版本化，历史保留可读，不伪造不存在的原 waiter。Assistant 旧流程不得被全局替换意外改变。

## 建议实施顺序

1. **先完成持久问题与正常等待闭环**：领域合同、SQLite 事务、回答接口、事件和测试；保留独立 Wait 与答案交付状态。
2. **接通托管注入工具与 Console**：替换旧 ask 的立即返回流程，处理特殊等待预算和字段校验；先用可控协议 fixture 验证一次调用确实等到用户回答。
3. **接通原生 ACP**：先解决 SDK scope 差距，声明 form 能力，原生与工具路径共享服务；逐 CLI 验证原生提问支持，避免注册两个重复提问工具。
4. **补齐中断后交付及不同执行入口**：断连竞态、重复提交、恢复后显式交付；成员会话及 Workflow 按各自存储与调度适配，不混淆验收证据。
5. **逐 CLI/模型验收**：固定 adapter/CLI/model/protocol 组合，证明模型能发起结构化调用、原调用暂停、收到结果并继续；代码接入不等于模型行为已验证。

## 验收矩阵

- 单选、多选、文本、多字段往返；必填、重复选项、未知值、超限、错误类型；取消/拒绝无伪造答案，默认值不自动提交。
- automatic 模式仍展示问题；正常提交回原调用一次，不新建 Turn；连续两次提问可用，回答后不会残留旧 asked 屏障。
- 同幂等键重试返回相同记录，异答案冲突；回答/拒绝/取消竞争只能一个问题终态；不同用户、成员或运行代次不能串线。
- 浏览器断开不取消已接纳执行；CLI 退出、Runner 重启、MCP 服务重启分别测试；问题和答案可回读，原等待中断，不静默重放。
- 答案已提交但通知丢失、回传中断、交付确认丢失：分别显示存储/交付证据，显式续交付不重复接纳。
- 原问题所属会话不再是最新 Turn，仍可保留和受控交付；终态事件写入不受 `AppendNative` 仅允许 running 的限制，须有专用 Question 事务。
- 用户等待超过普通工具 10 秒/2 分钟边界不会被误归普通工具失败；问题在整轮 deadline 后仍可回答，授权撤销及时生效。
- 同 Agent 不继续依赖步骤，其他独立会话不被等待锁阻塞；各 CLI 的并行工具行为单独验证。
- Console 390/768/1024/1440、键盘与焦点、提交失败草稿保留、SSE 断线回放及历史问题显示；共享合同、相关页面测试、类型检查、生产构建齐全。

## 分析阶段证据（2026-09-15）

CodeGraph sync complete：2784 文件、42608 节点、138690 边。语义查询定位了 `RequestPermission`、`permissionWait`、`CallAgentConversation`；同名与生成代码噪声处用定向 rg 和源码读取补足。图索引不覆盖实际 adapter 消息行为，外部 SDK 直接读取锁定版本源码。

已运行现有定向回归，全部通过：

```sh
# 工作目录：components/agent-runner
go test ./internal/agentconversation ./internal/agentsession -run 'Test(StoreAtomicAcceptIsolationAndRestart|ConcurrentAcceptAndRecoveryNeverReplay|RPCScopeDetachedExecutionAndSecretRedaction|PermissionWaitsForAllowOnceAndRejectsDuplicate|RestartLoadsSessionAndMarksIncompleteTurnAmbiguous)$' -count=1

# 工作目录：components/control-plane
go test ./internal/workspaceagent -run 'TestLocalCapabilitiesAskUserPersistsQuestionAndFencesFurtherTools$' -count=1
```

这些测试仅证明实施前的存储、权限等待、中断恢复与旧 ask 屏障；新实现证据单独记录如下。

## 实现与证据（2026-09-16）

- `contracts/userquestion/v1` 定义受限 Schema、答案校验和独立问题/等待/交付状态。Runner 所属用户的 SQLite 保存全部记录；事务同时写 `question.updated`，CAS 与幂等键防止重复回答。
- `agentconversation` 暴露 question.create/get/list/respond/returned/interrupt/heartbeat/delivery。会话正常调用必须 running，成员调用校验持久 collaboration 的 executionId 和父 Turn。等待每 5 秒续租，15 秒无续租则中断；进程重启不重放旧调用。
- 原生 ACP 在已绑定持久库的主执行入口声明 form。针对锁定 SDK 缺少 scope 字段的问题，局部 JSON-RPC 入站适配保留请求 id 与完整 params，再校验 sessionId 和当前执行；未支持的 requestId 作用域与 URL 模式拒绝，侧聊不误报支持。
- 托管工具使用 `fusion_ask_user__v2`，正常答案回原 MCP 调用。问题无自动到期时间；单次连接等待预算最大 3600 秒，预算耗尽只中断等待而不终结问题；原 Turn 默认 1800 秒/最大 3600 秒与授权取消仍生效。提问使用独立的 fusion-user-question MCP server；固定版本的 Codex/Claude adapter 仅对该 server 注入 3605 秒传输预算，Pi 按显式 bounded interaction metadata 设置 MCP 客户端预算，普通工具预算不扩大。镜像构建校验 adapter 版本与源码指纹，拒绝静默套用不匹配补丁。
- Schema 上限 8 KiB，答案上限 16 KiB，message 的 JSON 编码上限 4 KiB；超限拒绝而不截断。统一交付编码确保晚答可进入既有 32 KiB Turn，避免答案保存后无法交付。
- Console 使用共享结构化问题卡；运行中直接回答，已中断执行使用显式交付入口。`returned` 表示原工具适配器接纳返回结果，`accepted` 表示恢复 Turn 已接纳；二者都不等价于模型已理解答案，传输最后一刻失联仍可能存在不确定性。
- 原生 ACP 的真实子进程协议 fixture + SQLite + gRPC 测试验证 automatic 仍等待、答案返回同一请求、连续三轮及服务重启后的会话恢复；race 通过。Pi typecheck/build 与 6 项测试通过，2 项依赖外部 SoL-Pi 环境的测试跳过。

代码 `45c87338` 已合 main 并部署 OrbStack，既有开发机维护升级且历史摘要/PVC 保留。Codex/Claude 各通过真实模型等待 70 秒后同 Turn 回答；中断后显式交付去重通过。Pi 真实模型在提问前因既有容量元数据缺失失败，保持未验证状态；不将协议 fixture 外推为真实模型行为。完整结果与镜像摘要见 [任务 Review](/tasks/todo.md)。

## 相关设计

- [开发机会话存储与 Assistant 分责](agentbot-development-local-conversations.md)
- [ACP Runtime 与 Runner 持久态](acp-stage-agent-runtime-and-runner-state.md)
- [Workspace Agent 与开发机 ACP 边界](workspace-agent-chat-orchestration-and-memory.md)
- [云 Sandbox 唯一执行模式](cloud-sandbox-only-execution.md)
- [Console 前端设计规范](console-frontend-design-system.md)
- [本次计划与 Review](/tasks/todo.md)

## 2026-09-16：取消问题业务有效期

- 所有适配器停止设置 `expiresAt`；旧 `timeoutSeconds` / `expiresAt` 输入仅保留兼容，不使问题自动过期。普通工具与执行连接的有界超时保持独立。
- 历史 `pending` 忽略旧截止时间；历史 `timed_out` 转回 `pending` 并标记原等待中断。保留问题身份与 schema，递增版本并记录事件，不恢复 goroutine、不自动生成新 Turn。用户回答后按现有显式交付路径继续。
- `answered`、`declined`、`cancelled` 不改写；重复读取不重复恢复，回答仍执行版本比较与幂等校验。

## 2026-09-16：同轮答案复用与紧凑历史

- 同一 User/Workspace/Conversation/Turn/Member 的完全相同 message 与规范化 JSON schema，在已有 answered + returned + accepted 记录时直接复用已交付答案。新调用幂等键绑定原问题，不创建第二张卡；不接管旧等待所有权。
- pending、拒绝、取消、等待中断或尚未交付记录不自动复用；不同轮次、成员、schema 或文本仍是独立问题。对象字段顺序不影响等价，数组顺序保留。
- 已处理的问题默认一行摘要，展开才显示全文和答案。历史完全相同作用域、问题、schema 与答案的重复已交付记录合并显示；不删除持久审计记录，不隐藏需用户处理的交付与错误。

## 2026-09-16：问题归入发生位置

- 结构化提问属于消息时间线，按首次创建事件与父轮次定位，不在会话底部追加独立历史列表。
- 回答、交付与重复状态事件仅更新原节点；后续正文、工具和新轮次位于原问题之后。已答继续使用单行可展开摘要。
- 创建事件缺失时使用问题创建时间定位；只有问题而无 ACP 正文时仍保留待回答入口。消息与问题使用稳定 key，状态更新不重置展开状态。
