---
type: Technical Research
title: TDesign React 与 Agent Chat 迁移可行性
description: 基于 Fusion 当前前端与固定 npm 发布包，评估统一 TDesign 的覆盖范围、聊天适配边界和验收条件。
tags: [console, tdesign, chat, frontend, migration]
status: draft
updated: 2026-10-28
sources:
  - id: fusion-dependencies
    resource: ../../../components/console/web/package.json
    title: 当前 Console 依赖
  - id: fusion-thread
    resource: ../../../components/console/web/src/components/assistant-ui/assistant-thread.tsx
    title: 当前受控消息呈现适配
  - id: tdesign-base
    resource: https://www.npmjs.com/package/tdesign-react/v/1.18.5
    title: TDesign React 1.18.5 发布包
  - id: tdesign-chat
    resource: https://www.npmjs.com/package/@tdesign-react/chat/v/1.1.0
    title: TDesign React Chat 1.1.0 发布包
---

# 判断与范围

**后续方向调整**：用户提出聊天保留现有 assistant-ui，详见[生成式 UI 方案](../proposals/assistant-ui-generative-ui.md)。下文 TDesign Chat 为候选调查证据，不再是当前推荐迁移目标。

后续目标架构、详细接口与迁移验收统一见[完整技术方案](../proposals/tdesign-console-migration.md)；本页保留发布包和当前实现的调研依据。

可以把 Fusion 自有 Console 的基础设计体系统一到 `tdesign-react`；`@tdesign-react/chat` 可以承担聊天呈现，但不能直接代替 Fusion 的 Agent 业务状态和执行协议。推荐分层迁移，先做真实页面切片，再决定全面替换。这里是候选评估，不是已采纳 ADR，也不是已完成迁移。

“全部切换”应定义为导航、通用交互、表单、列表和消息视觉统一；Monaco、Plate、XYFlow、xterm、avatar 等专业组件继续存在，统一其容器、主题和交互边界。外部 code-server/noVNC 等嵌入应用也不能通过安装 React 库整体换肤。

调查基线为 Fusion `236c1e026ac11fa5ecb1213fb32352d4d5098b46`。独立分支 `codex/tdesign-feasibility` 从当前 HEAD 创建，没有复制主工作区的 dirty/untracked；尤其主目录未提交的会话原型不在本次源码基线内。使用 Codex 托管 worktree 路径以支持聊天附件和恢复，这是对默认 `.worktree/` 路径的工具管理例外。

# 已核对证据

- 2026-10-28 查询 npm：`tdesign-react` 最新为 `1.18.5`，`@tdesign-react/chat` 为 `1.1.0`。网页搜索曾返回基础库 1.18.4，版本以本次 npm registry 查询为准。
- 下载并解包上述固定版本，读取 `package.json`、`LICENSE`、导出声明和聊天 React 包装源码。两包为 MIT，分发应保留声明；未完成整个传递依赖的许可证清单审计。
- 两包 peer 声明 React/ReactDOM `>=16.13.1`；聊天 README 要求 React >=18，且包装源码调用 `react-dom/client`。Fusion 为 React 19.2.8，在声明范围内，但这不是实际编译和运行成功证据。
- Chat 1.1.0 依赖 `tdesign-react ^1.16.4` 和 `@tdesign/web-components-chat ^1.3.3`；必须锁定实际解析版本，不依赖宽松范围自动升级。
- CodeGraph init 完成，索引状态 complete，随后 explore 核对 `AssistantThread` 调用链；静态图不能证明动态运行正确。文件计数使用限定目录的文件枚举补充，排除 `*.test.tsx`：`components/ui` 37 个 TSX，`pages` 196 个 TSX。这不是页面或组件实例总数，也不能换算为迁移完成百分比。

# 全站迁移映射

| 当前范围 | TDesign 方向 | 自有职责与主要验收 |
| --- | --- | --- |
| Button、Input、Select、Switch、Checkbox、Tabs | 基础库对应组件 | 在 `components/ui` 适配受控值、事件签名、ref、disabled 和可访问名称；非一对一改 import |
| Dialog、Drawer、Popover、Dropdown、Tooltip | Dialog、Drawer、Popup、Dropdown、Tooltip | Portal 容器、嵌套层级、滚动锁、Escape、焦点恢复；旧 Radix `asChild` 组合不能机械照搬 |
| Table、分页、搜索、表单 | Table、Pagination、Input、Form 等 | API 查询、筛选、批量动作和外层保存归属仍由页面负责；不建立第二套表单草稿 |
| Shell、PageFrame、PageHeader、PageSection | 保留产品框架，内部采用 TDesign | 导航和权限、240px 侧栏下限、紧凑密度、窗口与 sidecar 容器适配 |
| 颜色、字号、间距、主题 | TDesign token 与当前语义 token 建立映射 | Tailwind v4 继续负责业务布局；官方 CSS 隔离；检验 reset、CSS 顺序、浮层和暗色/密度 |
| 编辑器、终端、流程图、富文档 | 保留专业库 | 主题桥接、局部滚动、焦点、编辑状态；不能承诺被 TDesign 全部替代 |

现行[前端规范](../standards/console-frontend.md)和[设计 ADR](../adr/console-frontend-design-system.md)要求 shadcn/Radix。用户明确提出 TDesign 评估，因此本轮允许调查替代路线；没有修改现行正式标准。采纳实施后应同步规范、选择器架构合同与 Skill 组件地图，不能一边迁移一边仍要求全部调用 Radix。

# Agent Chat 是否满足

发布包导出 `ChatMessage`、`ChatSender`、`ChatMarkdown`、`ChatThinking`、`ChatActionbar`、附件/文件卡、`ChatBot` 和 `ChatEngine/useChat`，具备标准 AI 对话的组件基础。引擎支持自定义解析与 AG-UI，另有工具调用和 Activity/生成式 UI 扩展；这些能力不等于原生理解 Fusion/ACP 事件。

| 需求 | 判断 | 接入边界 |
| --- | --- | --- |
| 消息、Markdown、思考、附件、操作栏 | 有现成组件 | 验证现有 Markdown、代码、Mermaid/数学内容是否等价；必要时保留现有 renderer |
| 工具进度、工具结果、交互 UI | 有扩展接口 | `ToolcallComponentProps` 有 status/args/result/respond；需要 Fusion 数据投影和显式回调 |
| 审批、提问、Workflow/交付卡 | 需要业务适配 | 保留 request/question/turn ID、revision、权限、过期与一次性响应；不能将前端 respond 当后端审批成功 |
| 流式、取消、恢复、队列 | 有通用引擎，合同不等价 | 沿用 Fusion SSE cursor、快照合并、补偿轮询、持久队列及精确取消目标 |
| 多人/多 Agent 群聊 | 需要扩展投影 | 保留具名作者、来源、audience 和独立消息 ID，不合并相邻 assistant |
| slash、mention、inline chip、文件引用、IME | 不能认定直接等价 | 首轮保留 ChatPromptInput，后续单独替换并验证选区、粘贴与中文输入 |
| Sandbox 阻塞、workspace/Thread 草稿、语音 | Fusion 自有 | 门禁阻塞保留上下文且不自动发送；语音入口取真实 capability，provider 成功另行验证 |
| 长历史、动态高度、消息深链、sidecar | 未验证 | 保留已有虚拟化/滚动责任；不能把 ChatList 当作自动满足性能和定位要求 |

当前统一入口是 [AssistantThread](../../../components/console/web/src/components/assistant-ui/assistant-thread.tsx)。它只投影外部消息，禁止内部发送，并通过稳定 ID、`joinStrategy: none` 防身份混并。五个生产调用点为 Workspace Chat、GroupChat、Project Thread、Sidecar 和 SessionTimeline。

[AssistantComposer](../../../components/console/web/src/components/assistant-ui/assistant-composer.tsx) 以外部 `value` 为权威，库内仅保留镜像，并处理提交与失败后的同步。新组件必须继续遵守这个单一权威，不能在 `useChat` 再维护一份可独立发送/落库的历史和草稿。

# 需要优先验证的技术风险

Chat 1.1.0 的 `ChatMessage/ChatSender` 是 Web Components 的 React 包装，不能完全按普通 React 组件评估。发布包 `es/_util/reactify.js` 的 `renderReactNodeToSlot` 用 `createRoot(container)` 渲染 React slot，而非父树 Portal。根据 React 独立 root 语义推断，slot 中业务组件不会自动继承外层 Router、i18n、QueryClient 或 Overlay Context；尚未做运行时复现。

建议优先使用可保留父 React 树的 children 组合，或者让 slot 接受已解析数据及回调；必须注入 provider 时显式桥接同一上下文实例。不要直接把依赖上下文的现有审批卡塞入 slot 并假定可用。Web Component 的 CustomEvent、ref、shadow DOM/样式边界、卸载清理、测试选择器也需要专项验证。

第一阶段不使用 `ChatBot` 自动接管网络，也不把 Fusion 协议整体改成 AG-UI。推荐结构：Fusion HTTP/SSE 与 Query/草稿 store → 稳定 ID 的消息视图适配 → TDesign Chat 展示/现有领域卡；操作回调回到既有命令。初期可保留 assistant-ui runtime 作为过渡，验收后再决定去除；长期避免两套消息生命周期并存。

# 建议实施顺序和完成标准

1. **代表性切片**：选择能力市场列表、工作区设置表单、Workspace Chat 三类真实入口；覆盖一个 Dialog → Select/Popup 组合。基础 UI adapter、主题与聊天呈现分别验收。
2. **聊天专项**：先替换消息/思考/附件等展示，保留富输入和现有网络；验证工具卡 React Context、群聊身份、失败重试、流式中断及断线重连。
3. **基础层与页面族迁移**：按输入/选择/浮层/表格批次迁移；保持产品页面框架，避免逐页复制 TDesign 细节。同步规范和测试合同。
4. **五个聊天入口统一**：在相同 adapter 上迁移 Thread、Sidecar、Task 时间线和群聊；最后评估 ChatSender 能否完全承接富输入。
5. **清理**：调用点归零、同等验收通过后移除 Radix/assistant-ui 等被替代依赖；统计真实产物体积和渲染性能，而非预估节省百分比。

每个实施切片执行相关组件/页面测试、`pnpm check`、`pnpm build`；生产构建浏览器覆盖 1024/1440/1920（超宽加 2300）、短高度和窄 sidecar。关键用例：中文组合 Enter 不发送；slash/mention 原位焦点；连续多选；逐层 Escape/回焦/滚动；发送失败保草稿；切会话/门禁阻塞不丢附件；断线重放不重复消息；重试保留 Message 并新增 Turn；审批过期/双端回应；虚拟列表定位与流中滚动。语音和真实服务端 E2E 单独记录。

# 本轮验证边界

完成官方发布包静态核对、当前源码和调用链盘点、研究文档与链接检查。没有修改 Console 依赖或业务页面，没有执行 TDesign 接入的类型检查、生产构建或浏览器 PoC；桌面布局、React Context 实际组合、长会话性能和真实 Agent E2E 均未验证。结论是“值得推进有界试点”，不是“可直接全量切换上线”。
