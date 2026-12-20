---
type: Technical Research
title: 所有 Chat 入口统一 assistant-ui 的可行性评估
description: 对照 Fusion Chat 入口和 assistant-ui 官方接口，评估统一呈现层的收益、业务适配限制、迁移成本及试点验收条件。
tags: [chat, assistant-ui, console, external-store, migration]
status: stable
updated: 2026-10-24
sources:
  - id: fusion-main-chat
    resource: ../../../components/console/web/src/pages/workspace-chat-page.tsx
    title: 主 Chat、助手与项目 Thread 的当前实现
  - id: fusion-task-chat
    resource: ../../../components/console/web/src/components/session-timeline.tsx
    title: Task Session 事件时间线与会话输入
  - id: fusion-group-chat
    resource: ../../../components/console/web/src/pages/groupchat/groupchat-page.tsx
    title: 多参与者群聊与执行入口
  - id: external-store
    resource: https://www.assistant-ui.com/docs/runtimes/custom/external-store
    title: ExternalStoreRuntime 官方文档
  - id: primitives
    resource: https://www.assistant-ui.com/docs/primitives/message
    title: 消息 Parts 与自定义呈现
  - id: upstream-package
    resource: https://github.com/assistant-ui/assistant-ui/blob/1bd6954eb65347f490eecba70f507b06fb2c7353/packages/react/package.json
    title: assistant-ui 固定提交的 React 包清单
---

# 判断与证据边界

2026-10-24 用户已确认采用路线 B，四类正式入口已完成消息与输入适配；当前决策和边界见 [Console Chat assistant-ui ADR](../adr/console-chat-assistant-ui.md)。下文保留迁移前的评估与预算，代码行号也是评估时快照；25–40 人日不是当前剩余工作量。验证结果与缺口以本轮任务 Review 为准。

**所有 Console Chat 入口共用 assistant-ui 的消息、输入和交互原语，在架构上可行；建议先验证 ExternalStoreRuntime，保留 Fusion 的后台状态与业务控制。全量迁移的经济收益目前未被证明，适合先做有退出条件的试点。**

这里的“统一”是共享呈现与交互实现，仍允许各入口保留不同能力、布局、生命周期和适配器。若进一步要求所有入口改成相同会话模型、统一客户端执行循环或采用 Assistant Cloud，则会扩大到后台与协议迁移，不属于本次建议。

评估阶段证据截至 2026-10-24：读取仓库、现有测试代码、官方文档和固定上游源码；当时没有安装 assistant-ui、实现 PoC 或执行模型请求、浏览器验收。以下人日与收益为迁移前工程判断，不是集成测量；后续实施不改变这份估算的证据等级。

上游核查时 `@assistant-ui/react` npm latest 为 `0.15.31`；GitHub `main` 为 `1bd6954eb65347f490eecba70f507b06fb2c7353`，其包版本同为 `0.15.31`、React peer 支持 `^18 || ^19`。官网持续更新，不能把官网所有 API 都视为已对该 npm tarball 验证；试点须锁 exact version 并实际 typecheck。[固定 package.json](https://github.com/assistant-ui/assistant-ui/blob/1bd6954eb65347f490eecba70f507b06fb2c7353/packages/react/package.json)

# 入口盘点：复用页面与独立适配族

范围为正式 Console React 界面。IM 卡片、Agent CLI、code-server/IDE 内的原生聊天不属于 React UI 替换范围；已有 Web/IM 同步合同仍是迁移必须保留的行为。

| 入口 | 当前实现与复用 | 接入难度与重点 |
| --- | --- | --- |
| 主 Chat：Agent Session 与 Assistant Chat | `WorkspaceChatPage` / `WorkspaceChatContent`；持久类型分别为 `agent_session`、`assistant_chat`，共用页面但能力不同 | 高：模型/Runtime、Skill/MCP、文件引用、ACP、队列、重试、提问与审批；类型及权限不能因 UI 统一而合并 |
| 全局助手、页面创作助手 | `GlobalAssistant` 嵌入同一 `WorkspaceChatPage`，另持有页上下文、草稿、历史、停靠面板 | 中：主 Chat 迁移后复用；验证嵌入容器、浮层焦点、上下文和草稿，不另算一套消息实现 |
| 项目主会话、项目 Thread 与员工对话上下文 | 项目/Employee 进入主 Chat；`ThreadChatPane` 创建独立 `WorkspaceChatContent` 实例，`ChatThreadWorkspace` 组合工作空间 | 高：双会话同时挂载、独立订阅/草稿/错误、只读和深链；Fusion 的 Thread 不能直接等同 assistant-ui 的 thread |
| Task / WorkNode Session | `SessionTimeline` + `TaskChatComposer`；按 Session、Attempt、execution/runtime generation 定位；已有 TanStack 虚拟化 | 高：事件转录、运行中干预、队列、恢复及工作区引用；不是普通 Message 数组 |
| 临时 Sidecar | `SidecarChat` 自持内存消息和 AbortController，调用 sidecar API 并携带父会话/消息锚点 | 低至中：适合视觉适配试点；成功响应后才写本地历史、失败保草稿、关闭取消与清空均要保持 |
| GroupChat | 独立 `GroupChatPage`，有群/Topic、generation、audience、同步日志与独立执行 Composer | 高：保留作者、修订、消息来源和权限，区分“群发言”与“发起个人执行”；最终阶段再接入 |
| 历史/观察入口 | 助手历史列表选择现有 Chat；Task 旧 Attempt 复用时间线；Observability 有自己的观察页面 | 复用相应 renderer；历史选择不等于一套新 Chat，观察页不必强行挂可发送 Runtime。按真实能力禁用操作 |

因此按主要消息/状态适配族计，重点是 **Main Chat、Task Session、Sidecar、GroupChat 四族**。路由数量不能直接用于估算独立迁移量；全局助手和项目 Thread 已共享主实现。

代码入口：[路由](../../../components/console/web/src/app.tsx)（`ChatEntry` 237）、[主 Chat](../../../components/console/web/src/pages/workspace-chat-page.tsx)（308–353、597–610、1164–1242、1437–1483）、[全局助手](../../../components/console/web/src/components/global-assistant.tsx)（152）、[Task 时间线](../../../components/console/web/src/components/session-timeline.tsx)（48–127）、[Sidecar](../../../components/console/web/src/components/sidecar-chat.tsx)（33–103）、[GroupChat](../../../components/console/web/src/pages/groupchat/groupchat-page.tsx)。行号是本次快照，链接文件为持续入口。

# 当前方案已拥有的能力与剩余复杂度

- `ConversationComposer` 已统一部分输入外壳；`ChatPromptInput` 处理 slash、mention、IME 和能力引用；`ChatMessageQueue` 已被主 Chat 与 Task 使用。并非所有入口各写一套基础控件。[共享 Composer](../../../components/console/web/src/components/ui/conversation-composer.tsx)、[富输入](../../../components/console/web/src/components/chat-prompt-input.tsx)
- 主 Chat 的 SSE cursor、快照合并、断线轮询回补属于数据一致性实现。它们必须继续存在；UI Runtime 不会替 Fusion 证明事件无重放或丢失。[事件投影](../../../components/console/web/src/lib/chat-event-projection.ts)、[HTTP/SSE](../../../components/console/web/src/lib/http-api.ts)
- 当前展示过滤尚未投递的排队消息、按 Turn 插入 ACP/提问/Workflow 卡片，并避免 ACP 正文与最终消息重复；不能把 `messages.map()` 当完整迁移方案。[主 Chat](../../../components/console/web/src/pages/workspace-chat-page.tsx)（1164–1228）
- 本次计数主 Chat 文件 3,167 行、输入组件 768 行、Task 时间线 434 行。它们包含大量领域编排；这些行数只说明调查范围，不能换算成可删除代码或节省百分比。Task 时间线已经虚拟化，替换后不能把原有能力计为新增收益。

# 与当前自有组件相比

| 维度 | 当前方案 | assistant-ui 定制后的预期变化 | 收益判断 |
| --- | --- | --- | --- |
| 标准 Chat 行为 | 内部维护消息、输入、状态与动作组合 | 使用统一 Thread/Message/Composer 原语及运行状态接口 | 中高；可将通用行为集中，但须实际替换旧路径 |
| 入口一致性 | 主 Chat/助手已复用；Task、Sidecar、群聊仍有差异 | 四族共享 renderer、动作展示与输入壳，能力由入口声明 | 中；继续完善自有共享组件也能获得部分收益 |
| Tool / 多模态 / 交互消息 | 自有 Markdown、ACP 与业务卡片 | Parts 与 Tool UI 提供统一扩展点；已有卡片仍可复用 | 中高，尤其未来持续扩展内容类型时；格式映射与权限仍自有 |
| 键盘、焦点与滚动 | 已有内部控件及测试 | 可采用库的通用行为，仍需与 Fusion Radix 浮层和富输入组合验收 | 中；依赖库不能替代中文输入及嵌套面板测试 |
| 长会话性能 | 主 Chat 自有滚动；Task 已用虚拟化 | 可用历史分页和 TanStack 虚拟化组合 | 条件收益；需测量转换成本、流更新和滚动，当前没有性能对比 |
| 业务可靠性 | 服务端 Message/Turn、队列 CAS、幂等及审批 | 继续使用同一后台；增加 UI 适配层 | 无直接增益；迁移期间存在状态映射回归风险 |
| 维护与升级 | 全部行为由内部维护，依赖较少 | 通用行为跟进上游，自己维护 adapter、copied UI 与版本合同 | 长期可能减少通用维护，同时增加依赖升级成本 |
| 近期功能与视觉 | 当前产品已可用 | 可保持现有视觉；需要设计/交互工作才能改善体验 | 不会自动变好；过渡期成本先发生 |

官方对应依据：[Message Parts](https://www.assistant-ui.com/docs/primitives/message)、[Composer](https://www.assistant-ui.com/docs/primitives/composer)、[Tool UI](https://www.assistant-ui.com/docs/tools/tool-ui)、[虚拟化](https://www.assistant-ui.com/docs/guides/virtualization)。上表的收益强弱是结合当前仓库的判断，未测量维护工时、性能或缺陷率。

# 关键限制与必须保留的业务合同

1. **状态权威。** `ExternalStoreRuntime` 允许宿主提供消息、运行状态和动作回调，适合已有 TanStack Query；推荐继续让服务器拥有历史和生命周期。不要同时用 LocalRuntime 的独立历史或 Cloud history 保存另一份权威记录。[ExternalStore](https://www.assistant-ui.com/docs/runtimes/custom/external-store)、[Runtime 选择](https://www.assistant-ui.com/docs/runtimes/custom/overview)
2. **排队。** 官方已有 queue adapter / `createMessageQueue`，并有 steer 与普通消息两条 lane；这与 Fusion 服务端带 revision 的持久队列不是直接等价关系。保留后端 pause/insert/edit/remove 的 CAS、锁与回执；接入 UI 队列时由 adapter 投影它，避免再自动投递一遍。HTTP 发送返回“已受理”不能当作执行结束，busy/idle 需跟权威 Turn 生命周期。[ExternalStore 队列章节](https://www.assistant-ui.com/docs/runtimes/custom/external-store)
3. **Message 与 Turn。** Fusion 的重试保留原 Message、增加执行 Turn；官方 regenerate/edit/branch 的交互要通过回调映射到这个合同。未获产品授权时关闭不适用的编辑/分支动作。`isRunning` 也不能概括排队、等待提问、等待审批、暂停、断连和恢复全部状态。[编辑](https://www.assistant-ui.com/docs/guides/editing)
4. **群聊和协作身份。** `user/assistant/system` 角色不足以表达参与者、来源和 audience；作者与业务关联须保存在类型化投影/metadata 中。使用消息转换 helper 时显式核对 `joinStrategy: "none"`，保留相邻 assistant 的独立身份和稳定锚点，避免默认合并多个成员消息。[消息转换](https://www.assistant-ui.com/docs/runtimes/custom/external-store)、[消息模型](../../../components/console/web/src/lib/types.ts)（1629–1680）
5. **ACP 与审批。** 工具调用可以映射 tool part，计划、Workflow、问题和交付可用具名 data part 或既有 renderer。要保留 event/turn/question/request ID、revision 和生命周期；只有真实工具调用才映射 tool-call。工具 UI 支持审批和用户输入，但后端授权、过期、一次性消费、跨 Web/IM 回应与恢复仍由 Fusion 实现。优先采用后端工具的 render-only 模式，避免重复执行。[Tool UI](https://www.assistant-ui.com/docs/tools/tool-ui)、[ACP 时间线](../../../components/console/web/src/components/agent-acp-timeline.tsx)
6. **富输入和引用。** 官方已有 mention/slash trigger，标准 textarea 支持 `asChild`；自持 contentEditable 则有 headless hook。Fusion 的 inline chip、能力引用、文件版本、MCP 预检、光标与 IME 不会随更换 Composer 自动迁移。试点优先保留 `ChatPromptInput`，建立一个草稿权威，避免双方各持有一份文本。[Composer](https://www.assistant-ui.com/docs/primitives/composer)、[headless hook](https://www.assistant-ui.com/docs/api-reference/hooks/primitives)
7. **历史与虚拟化。** 官方有向前分页和 Row + TanStack 的组合指南，明确没有开箱即用的虚拟化 Thread；该组合自管滚动容器，不能直接沿用 `ThreadPrimitive.Viewport` 的自动滚动。稳定消息/Part ID、内容折叠、动态高度、定位深链及流中分页仍要测试；DOM 卸载也可能让正在回答的表单丢失局部草稿，需将草稿提升到作用域 store。[虚拟化](https://www.assistant-ui.com/docs/guides/virtualization)
8. **样式和版本。** React 19 peer 匹配使基础接入有希望；现有 Tailwind v4 令牌、紧凑密度、Radix Portal、桌面分栏仍须定制。`unstable_` API 可在 patch release 变化，富输入等相关调用应集中封装并锁版本。不能在尚未 typecheck npm 包时承诺官网所有新能力可用。[稳定性](https://www.assistant-ui.com/docs/runtimes/concepts/stability)、[Console 规范](../standards/console-frontend.md)

开源 UI 仓库采用 MIT，需保留相应许可声明；使用自有后台可不接 Assistant Cloud。托管 Cloud、自有基础设施部署 Cloud 的产品条款与 UI 库是两个范围；本建议只引入 UI 包和必要 adapter。[固定 LICENSE](https://github.com/assistant-ui/assistant-ui/blob/1bd6954eb65347f490eecba70f507b06fb2c7353/LICENSE)、[自有持久化](https://www.assistant-ui.com/docs/integrations/persistence/custom-adapter)

# 推荐接入结构与替代方案

```mermaid
flowchart TD
  S[Fusion API / SSE / 权威快照] --> C[各入口数据与命令控制器]
  C --> A[Main / Task / Sidecar / Group 适配器]
  A --> R[按会话作用域隔离的 ExternalStoreRuntime]
  R --> U[共享 Fusion Chat UI：assistant-ui primitives]
  U --> V[现有 Tailwind / Radix / Streamdown / 业务卡片]
  U -->|发送、取消、回答、队列操作| C
```

初步职责划分如下，命名为候选设计，未新增这些模块：

- **控制器**：保留 API/SSE、快照合并、鉴权结果、作用域、业务错误与重试策略。
- **适配器**：将领域消息/事件转为稳定 ID 的 message/parts；将 UI 动作转为现有业务命令。Main、Task、Sidecar、Group 分别实现，避免一个巨型万能 adapter。
- **共享 UI**：集中 Thread/Message/Composer、动作、错误与 renderer 注册，使用现有 Button/Popover 等原语。Streamdown 可保留为文本 renderer，不必同时替换 Markdown。
- **作用域隔离**：主会话、Thread、助手、Sidecar 各自拥有 Runtime；Task 需包含 Attempt 和 execution/runtime generation，群聊包含 Topic、generation/audience。草稿、订阅、abort 和 pending 状态随作用域隔离；清理旧实例时不得取消其他实例的服务端执行。
- **能力声明**：按入口开放发送、模型、附件、工具、编辑、重试、队列、持久化及上下文。统一渲染不开放原来禁止的功能；assistant_chat 继续不拥有 Agent Session 文件与开发机能力。

| 候选路线 | 适用条件 | 成本与判断 |
| --- | --- | --- |
| A：继续完善自有共享层 | 近期主要处理现有体验与业务能力，标准 Chat 新需求较少 | 转换成本最低；仍维护通用行为。它是实际可行的基线，不应假设没有复用 |
| B：assistant-ui 呈现/交互层 + Fusion 控制器 | 希望长期统一入口并持续增加内容/工具交互 | 本次建议试点；能保留后台，长期收益取决于真正替换的通用代码和复杂度 |
| C：一并改为 LocalRuntime/AssistantTransport/Cloud 的会话链路 | 另外决定重构后台状态或协议，且已有明确产品收益 | 属于新项目；AssistantTransport 要遵循其状态/命令协议，LocalRuntime 持有内部消息状态，Cloud 又引入持久化选择。本次不估算此范围，也不将其作为 UI 迁移前提 |

Runtime 区分依据：[官方架构](https://www.assistant-ui.com/docs/runtimes/concepts/architecture)、[Custom Runtime](https://www.assistant-ui.com/docs/runtimes/custom/overview)。路线 B 的成功标准是通用实现集中、领域逻辑清楚；若只是给所有旧组件再套一层 Provider，维护量可能增加。

# 迁移成本：方案 B 的预算估算

假设一名熟悉 Fusion 的前端工程师承担实现与自动化回归，其他协作者提供业务/设计验收；后台协议保持不变、现有业务 renderer 和 Markdown 继续使用。以下为累计工作量分解，**未做 PoC，不能当排期承诺**；生产部署、额外后台缺口、真实 IM/模型环境等待和新功能另计。

| 阶段 | 交付范围 | 估算人日 |
| --- | --- | --- |
| 0：适配试点 | 锁版本；Sidecar 简单接入，加主 Chat 复杂事件 fixture 验证；记录退出判断 | 3–5 |
| 1：共享基础 | 消息映射、renderer、主题/密度、受控输入桥接、作用域与错误合同 | 4–6 |
| 2：主 Chat 族 | Agent/Assistant、GlobalAssistant、项目/Thread、Employee 上下文、ACP、队列、提问与重试 | 6–10 |
| 3：Task Session | 转录/虚拟化、Attempt/generation、干预/暂停/恢复、文件版本引用 | 4–7 |
| 4：群聊 | 作者/Topic/audience、消息修订、同步日志与个人执行两个动作边界 | 3–5 |
| 5：收敛与验收 | 真实组合回归、四族旧通用路径删除、生产构建、桌面视口与性能比较 | 5–7 |
| **累计** | **包含试点，完整覆盖上述 Console 入口** | **25–40 人日** |

按单人每周五个工作日约 5–8 周；这只是上述假设下的预算量级。若要求同步重写富输入、替换所有业务卡片、迁移服务端协议或重建群聊模型，须重新估算。仅临时 Sidecar 的成功不代表主 Chat/群聊迁移成本已验证。

没有足够证据给出维护成本下降比例、删除代码比例、性能提升或回本周期。可用试点实际数据决定继续采用 B，或回到 A。

# 试点验收、迁移顺序与退出条件

建议顺序：**Sidecar + 主 Chat 复杂合同试点 → 共享层 → 主 Chat/全局助手/Thread → Task Session → GroupChat → 删除被替代的旧通用路径**。同一时刻一个入口只由一套实现发命令，过渡开关只选择 renderer/runtime；历史和后台 schema 保持，回退不要求数据迁移。

试点需产出以下可重复证据；这份清单是验收建议，不代表测试已执行：

1. **版本合同**：固定 npm 版本实际 typecheck 和 production build；列出所有 `unstable_` 依赖及隔离点。
2. **主 Chat 事件合同**：重放 ACP 正文、工具、计划、问题、终态和快照交错；只呈现一份正文，稳定 message/turn/part 锚点；保留 cursor 去重与断线恢复。
3. **队列与重试**：发送返回 accepted 后继续显示运行；pending 队列不冒充已投递消息；两端并发/CAS 冲突、暂停、编辑、插入和取消不重复执行；同一 Message 重试只增加 Turn。
4. **独立实例**：主会话与 Thread 同时输入/发送，切换 A→B→A 后草稿、订阅、提问与错误不串；只读即时生效；Sidecar 关闭取消本地请求并忽略迟到结果。
5. **输入与内容**：中文 IME、Shift+Enter、slash/mention、chip、MCP 预检失败、文件版本引用均保留；输入和 Runtime 只有一个草稿权威；业务 parts 未识别时有明确降级，不静默丢失卡片。
6. **高风险补充**：群聊连续不同作者的 assistant 消息不合并；服务器已解决的审批不能在刷新后再次操作；跨 Web/IM 已回答的问题显示一致状态。后两项完整业务验收需后端/真实渠道环境。
7. **性能与布局**：同一数据 fixture 比较现有与候选的 typing、流更新、React commit、长历史 DOM 和 bundle；建议覆盖长历史和大量工具 parts，不预设必然更快。按现行规范验收 1024/1440/1920，超宽追加 2300，另测短窗口与主/Thread/侧聊组合；分页和折叠不抢历史阅读位置。

现有可复用回归入口：[事件投影测试](../../../components/console/web/src/lib/chat-event-projection.test.ts)、[SSE 测试](../../../components/console/web/src/lib/http-api-chat-stream.test.ts)、[输入测试](../../../components/console/web/src/components/chat-prompt-input.test.tsx)、[Task Composer 测试](../../../components/console/web/src/components/task-chat-composer.test.tsx)、[Sidecar 测试](../../../components/console/web/src/components/sidecar-chat.test.tsx)、[滚动测试](../../../components/console/web/src/components/chat-message-stream.test.tsx)、[Thread 测试](../../../components/console/web/src/components/chat-thread-workspace.test.tsx)。本次只读取这些合同，没有执行测试。

**继续条件**：关键业务合同通过；至少一组原通用实现能被实际替换；适配层职责局部且单一，性能/体积开销在试点事先约定的预算内。**退出条件**：需要更改 Message/Turn 或队列权威才能接入、多个状态源无法消除、富输入/深链/群身份有无法合理控制的退化，或 adapter 与兼容代码比被替代的通用行为更难维护。出现这些情况时选择路线 A，并保留试点证据。

# 调查与知识状态

CodeGraph 索引同步为 `complete`，但全景查询未完整覆盖依赖字符串和各页面组合；对 Console 入口、导入与状态实现用 `rg` 和行号读取补齐。采用现行 Console 工程规范及与源码相符的经验：Assistant/Agent 分型、Message/Turn 分离、排队不等于投递、Sidecar 临时作用域。历史经验中的旧移动端验收要求不覆盖现行仅桌面规范。

本研究已完成并由上方 ADR 承接采用决定。评估阶段没有实现或运行证据；后续验证仅覆盖实际使用的 npm API 和产品合同，不能推广为 npm 全 API、性能、部署或认证模型/IM 业务均已通过。
