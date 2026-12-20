---
type: Technical Proposal
title: Fusion Console TDesign 与 assistant-ui 统一前端技术方案
description: 统一全站 TDesign 控件并保留 assistant-ui，定义生成式 UI、主题、迁移批次和验收回滚合同。
tags: [console, tdesign, agent-chat, frontend, migration]
status: draft
updated: 2026-10-28
sources:
  - id: feasibility
    resource: ../research/tdesign-react-feasibility.md
    title: 固定发布包与现有实现可行性调查
  - id: frontend-standard
    resource: ../standards/console-frontend.md
    title: 当前前端工程与验收约束
  - id: thread-adapter
    resource: ../../../components/console/web/src/components/assistant-ui/assistant-thread.tsx
    title: 现有消息呈现与身份适配
  - id: composer-adapter
    resource: ../../../components/console/web/src/components/assistant-ui/assistant-composer.tsx
    title: 现有外部草稿权威与发送保护
  - id: event-projection
    resource: ../../../components/console/web/src/lib/chat-event-projection.ts
    title: 当前事件游标与快照合并
  - id: react-portal
    resource: https://react.dev/reference/react-dom/createPortal
    title: React Portal 的上下文语义
  - id: chat-decision
    resource: ../adr/console-chat-assistant-ui.md
    title: 现有 assistant-ui 统一呈现决策
  - id: generative-design
    resource: assistant-ui-generative-ui.md
    title: 生成式 UI 详细接口与失败合同
---

# 1. 目标、状态与边界

2026-10-29续作：实施现状及剩余边界见[main续作验收](../research/tdesign-main-completion.md)。本提案中的目标批次不代表全部已执行；固定版本的选择器/浮层继续保留Radix行为权威，按现行前端规范执行，不能再按旧候选表格机械替换。

本方案建议将 Fusion 自有 Console 的通用设计体系迁移到 `tdesign-react`，Agent 对话保留 `@assistant-ui/react`，领域卡与输入操作采用 TDesign 控件。全站统一控件、状态反馈、主题、密度及通用交互；保留产品的导航结构、业务概念和专业工作台能力。目标是形成一套有明确合同的基础 UI 和聊天组件，而不是在页面长期混用两套基础控件。

用户已确认“TDesign基础控件＋保留assistant-ui＋生成式UI”的路线。本次交付为完整设计，具体接口仍属待实施提案；不代表代码迁移、构建、浏览器验收或部署已经完成。当前正式规范仍有效；实施首批需限定迁移边界并同步对应规范，最终以短 ADR 记录真正落地的选择。

范围覆盖登录与引导、ProductShell、列表/详情/设置、管理配置、Agent 与群聊、Thread/Sidecar/Task 时间线、编辑器外围操作和通用反馈。嵌入的 code-server/noVNC 是独立应用，其内部 UI 不属于 React 库替换范围。

继续使用 React、React Router、TanStack Query、Zustand 与 Tailwind CSS v4。Monaco、Plate、XYFlow、xterm、avatar 等专业组件保留，通过主题和外壳适配统一体验。Streamdown 先保留，依据 Markdown 等价验证决定是否替换。lucide-react 先统一保留，避免同批更换图标造成无关返工。

通用UI迁移与已知工具卡不要求后端协议迁移。生成式UI的首批Envelope是既有持久内容的展示投影；若现有载体无法保存spec/目录版本，G2生产接入停在明确缺口，另行评审最小协议扩展。不得在UI适配中隐含扩大数据库、ACP或运行时迁移。

# 2. 已核实基础与待验证项

| 类别 | 事实或当前判断 | 证据边界 |
| --- | --- | --- |
| 基线 | Fusion commit `236c1e026ac11fa5ecb1213fb32352d4d5098b46`，分支 `codex/tdesign-feasibility` | 主目录未提交原型/代码未复制；实施前再对照最新集成基线 |
| 依赖 | 候选基础库 `tdesign-react 1.18.5`；聊天保留现有 `@assistant-ui/react 0.15.31` | 已读取 npm 发布包和许可；未与项目共同编译 |
| React | 当前 React 19.2.8；assistant-ui 0.15.31 peer 声明支持 React 18/19 | 声明兼容不等于运行验收 |
| Chat 组成 | 保留现有 AssistantThread/Composer，增加 Tool/Data/GenerativeUI Part 渲染 | 固定0.15.31导出已核对，未运行接入 PoC |
| 现有复用 | `AssistantThread` 5 个生产入口；共享 UI 37 个、pages 196 个非测试 TSX 文件 | 文件数量不是页面数量，完整路由/控件清单需在实施 P0 生成 |
| 业务状态 | 消息/执行/队列/审批/恢复已经由 Fusion 管理 | 不能再次启用独立引擎复制权威状态 |
| 许可 | 两个直接包为 MIT | 实施时生成实际锁文件对应的传递依赖许可清单 |
| 高风险 | 浮层组合、生成内容校验、工具动作回传、长历史 | 尚未做新组件接入 PoC，以下是解决设计及退出条件 |

本 worktree 没有本地 `context-kg/tasks/lessons.md`。已有研究中核对的门禁、草稿和语音边界继续适用；实施时若主目录有新增纠正，按迁移关键词读取再更新验收矩阵。

# 3. 目标分层与依赖方向

```mermaid
flowchart TD
  Page[页面与产品工作台] --> Product[PageFrame / 领域组件 / ChatSurface]
  Product --> UI[components/ui 稳定语义接口]
  UI --> TD[tdesign-react]
  Product --> Chat[assistant-ui 消息呈现与生成式 UI]
  Chat --> Catalog[受控工具卡 / JSON组件目录]
  Page --> State[既有 Query / 草稿 / 权限与门禁]
  State --> API[既有 Fusion HTTP / SSE / 命令]
  State --> Projection[消息与事件投影]
  Projection --> Chat
  Product --> Specialist[Monaco / Plate / XYFlow / xterm]
```

基础 UI 不读取 workspace、不请求业务 API、不接管路由。领域组件接收明确数据与操作回调；页面组织权限和状态。外部库类型和事件集中在 adapter 出现；领域消息模型不直接 import TDesign 类型。

最终通用交互由 TDesign 提供，Tailwind v4 管业务布局、语义 utility 和有限组合。不能用大量覆盖 TDesign 私有 DOM 的 CSS 重造当前 shadcn 外观；优先采用库的 token、公开 props 和组合能力。

# 4. 文件与模块设计

以下为目标职责与候选文件位置，尚未实现。首批原位扩展 `components/assistant-ui`、`AssistantThread/Composer` 和既有renderer；只有出现真实复用缺口才抽取下表chat模块，不预先搬迁整个目录或创建第二套Runtime。沿用现有 `components/ui` 和 `components/product`。

| 路径 | 职责 |
| --- | --- |
| `src/components/ui/*` | 当前基础入口逐族替换实现；保持有收益的受控接口，移除 Radix 特有 API 的直接泄露 |
| `src/components/ui/tdesign-provider.tsx` | 官方配置、语言与主题的应用级适配；实际 props 以固定包声明为准 |
| `src/components/ui/overlay-layer-context.tsx（候选扩展入口）` | 统一浮层容器与层级语义；实现前核对当前实际文件名与合同 |
| `src/components/product/page.tsx` | PageFrame/Header/Section 等产品结构，继续复用 |
| `src/components/chat/chat-surface.tsx` | 统一消息容器、运行状态、操作、插槽和输入区域 |
| `src/components/chat/chat-message-view.tsx` | 具名作者、文本块、assistant-ui Parts 及 TDesign 领域卡组合 |
| `src/components/chat/assistant-message-adapter.ts` | 自有消息到 assistant-ui Parts 的纯转换 |
| `src/components/chat/chat-composer.tsx` | 输入壳、附件/引用、排队/发送操作；富编辑内核独立 |
| `src/components/chat/chat-contract.ts` | 五个入口共享的呈现类型和操作接口 |
| `src/styles.css` | 当前主题权威入口，增加经过审查的 token 桥接；不新建页面 CSS |
| `fixtures/tdesign-migration/` | 引用真实组件的固定数据、网络替身和浏览器验收入口 |
| `fixtures/tdesign-migration/migration-manifest.json` | 路由/共享控件/聊天入口迁移清单和证据索引 |

不要先重构全部大页面。先让已有消息 renderer 可在 ChatSurface 使用，再按页面族收敛真正重复的组合；每个代码文件和函数遵守当前质量门禁。

# 5. 基础组件适配合同

## 5.1 接口策略

优先保留现有上层语义，如 `value/onValueChange`、`open/onOpenChange`、`disabled`、`invalid`、`size`。TDesign 的值、change context、关闭来源和 HTMLElement ref 由 adapter 转换。禁止以 `any` 广泛兼容或把 DOM ref 强转为错误的控件实例。

适配有明确规则：`undefined` 表示未提供可选值，空选项/空文本按既有业务合同处理；不能将空字符串转换成第一个选项。库内部 mount、筛选和接收新 props 不得触发业务保存。业务层只使用标准动作；需要检查原始事件时由明确类型的 context 提供。

Radix 的 `asChild`、Trigger/Content 组合、`onOpenAutoFocus` 等不做虚假的一比一别名。先列出调用点，改写为 TDesign 能表达的受控组件组合；链接按钮继续渲染真实 Link/anchor，动作按钮保留 button 语义。

## 5.2 按家族迁移

| 家族 | 目标与适配要点 | 必须保留的合同 |
| --- | --- | --- |
| Button/Input/Textarea | 统一 variant/size/loading/disabled、受控值及 ref | 连续输入、表单 submit、图标名称、请求中重复点击保护 |
| Checkbox/Radio/Switch/Slider | 标准 value/checked 回调 | false、0、空值语义不被默认值覆盖 |
| Select/Combobox/MultiSelect | 由 TDesign Select/AutoComplete/SelectInput 等公开能力组合 | 搜索与允许任意输入分开；多选不误清空；选择后原位焦点 |
| Tabs/Disclosure | 稳定 value 与渲染策略 | 切换不丢草稿，不因隐藏误触发提交/查询 |
| Dialog/Drawer/Popup/Menu | 统一 open、关闭原因、容器、回焦 | 内层 Escape 不关外层，受控拒绝关闭，关闭后锁正确释放 |
| Tooltip | TDesign Tooltip，按当前可访问合同组合 | disabled 触发、键盘可达、辅助文本不取代动作名称 |
| Table/Pagination | 迁移期旧语义表格入口保留；数据型列表逐页转 TDesign Table | 稳定 rowKey，筛选/排序/分页唯一权威，选择不漂移 |
| Form | 保留页面草稿；Form 承担布局/校验呈现，接入受控 fields | 内嵌配置不新增保存；校验失败关联字段并保留输入 |
| Alert/Empty/Loading/Skeleton | 对应反馈组件 | 页面范围和可恢复动作明确，不把错误清成空列表 |
| Toast/Notification | 最终统一 TDesign 反馈服务，替代 sonner | 国际化/主题上下文、去重键、跳转和销毁生命周期 |
| Upload/FileUpload | 文件选择与展示适配 | 上传传输、限额、取消、权限及引用依然走现有业务层 |

Table 不是仅改 HTML 的机械任务。迁移到数据驱动 Table 时单独映射 columns、排序和固定列；服务端分页不叠加本地分页。表格交互行按钮必须阻止意外触发行选择；覆盖刷新后选中资源和批量操作的归属。

# 6. 主题、密度与样式

采用 TDesign 组件视觉与交互基线，映射现有品牌/状态语义。继续保留当前紧凑/标准偏好、主题切换和桌面产品结构，避免组件迁移同时改变用户导航习惯。

| Fusion 语义 | TDesign 候选 token | 实施约束 |
| --- | --- | --- |
| 主动作/焦点 | `--td-brand-color` 及对应状态色阶 | 色阶完整，覆盖 hover/active/disabled；不只改一个颜色 |
| 正文/次要/禁用 | `--td-text-color-primary/secondary/disabled` | Portal 与消息组件实际 computed style 一致 |
| 页面/容器/弹层 | `--td-bg-color-page/container` 等固定版本 token | 对照真实样式选择，不猜 token 名 |
| 边框/错误/成功/警告 | 固定版本 border/status token | 值映射集中维护，保留语义差异 |
| 控件高度/字号/圆角 | 固定版本 size/font/radius token | 紧凑正文约13px、普通控件约32px为现有基线；逐组件验证，不用 zoom |

token 名仅有已在固定包确认的才可落地；表中其余候选需 P0 从 CSS 导出清单。单一主题配置同时驱动 Tailwind `@theme` 与 TDesign token，避免双向递归引用。当前Fusion的`data-theme`继续为偏好入口，适配层同步固定基础库使用的`theme-mode`属性；同一次主题更新完成，不让两个偏好源独立变化。主题属性设置在 document 根，确保 body Portal 能继承；局部主题容器另传合法 overlay container。

CSS 顺序在真实 Vite production build 决定：Tailwind reset/base → 官方 TDesign 样式 → 集中的语义 token/允许的主题桥接 → 业务布局 utility。需要处理 cascade layer 与第三方未分层 CSS 的优先级，不能只依赖 import 先后推断。官方样式通过唯一入口导入，避免多次注入；禁止深度穿透 shadow DOM 或依赖 `.t-*` 私有层级的补丁。

聊天沿用普通 React 组件树，主题通过共享语义 token 应用于 assistant-ui 与 TDesign 卡片。代码高亮、Mermaid、数学和富编辑器的主题桥接单独验收。错误/选中/焦点在深浅主题和两种密度都可辨识。

# 7. 统一浮层与过渡期策略

新浮层只经共享 UI 入口；overlay context 明确容器、父层、模态和回焦目标。库负责自身 focus trap/滚动锁，Fusion 只适配上下文，不手写另一套全局锁或强制清空 body 样式。

**按完整交互子树切换**：Drawer → Dialog → Select/Popup 作为同一迁移工作包。不能仅迁移子 Select、继续放入未验证的 Radix 模态祖先。确有跨库组合时必须专项通过浏览器测试后才能作为临时例外。

库的 z-index 映射到统一层级；不把数值逐页调大。嵌套浮层检查视觉层、命中层与键盘层一致；内容过高在自身滚动容器内处理，底部动作可达。受控 close 被业务拒绝时仍保持父子一致，不由副作用强制关闭。

# 8. Agent Chat 与生成式 UI

对话沿用[现有assistant-ui决策](../adr/console-chat-assistant-ui.md)，其中“主Chat/Task/Sidecar/GroupChat”四个业务家族对应当前五个AssistantThread调用点，二者计数口径不同。对话生命周期、ExternalStore、AssistantThread/AssistantComposer 和 ChatPromptInput 延续现有设计。TDesign 负责输入操作、表单、按钮和领域卡视觉，不引入 TDesign Chat 或另建 ChatEngine。

完整接口、组件目录、Go后端边界与试点见[assistant-ui 生成式 UI 方案](assistant-ui-generative-ui.md)，该页为聊天专项的唯一详细方案。

推荐三步：已知工具用 Tool UI/Data UI 映射既有卡片；后端结构化展示结果用原生 GenerativeUI Part；确需模型自主组合时再评估独立 present 目录工具。原生嵌套 spec 和 present spec 不是同一种格式，需显式选择并版本化。

服务端消息、Turn、审批 revision、队列为权威；Query副本、事件cursor与外部受控草稿继续沿用。UI卡片不能自动执行工具，浏览器渲染不是后台执行确认。流式、恢复、重试保留原Message/Turn身份，群聊不合并作者，虚拟化和深链由宿主列表管理。

五入口为 Workspace Chat、GroupChat、Project Thread、Sidecar、SessionTimeline，各自保留真实能力、scope与权限。全入口共同门禁、双栏草稿、附件引用、IME、语音capability和显式Resume均属不可退化合同。

| 调用点 | 保留与验证重点 |
| --- | --- |
| `pages/workspace-chat-page.tsx` | 持久队列、流式恢复、主草稿、引用/附件、环境门禁、语音capability |
| `pages/groupchat/groupchat-page.tsx` | 具名作者、来源、audience、Topic/generation；不因加卡片新增群发言或执行权限 |
| `components/project-thread-detail.tsx` | 原Thread身份和环境；独立详情的只读历史不新增发送能力 |
| `components/sidecar-chat.tsx` | 独立scope/草稿/预算与权限、窄容器、主辅面板拖拽比例 |
| `components/session-timeline.tsx` | 虚拟化、历史深链、Attempt/代次；普通续聊不隐式触发Resume/DAG重跑 |

需要的能力由各入口显式声明，并同时反映在可见控件和命令回调上；卡片库不提升权限。

保留 assistant-ui 后无需承担 TDesign Chat 的 Web Components/slot迁移；其自身Radix传递依赖允许作为库内部必要依赖存在，最终清理目标为业务层已被替代的直接使用。

# 9. 全站迁移与兼容路径

P0 生成 manifest：每条记录 route/component、页面族、调用点、依赖家族、状态/动作、迁移批次、验收证据、旧实现归零状态。不以文件数作为完成率；路由入口、弹层和业务动作都需盘点，登录/错误/空状态也纳入。

共享低风险控件采用全局代码批次原位替换，回滚粒度是完整前端构建；路由开关不能恢复这些共享控件。高风险浮层、编辑器和消息卡呈现按完整子树保留过渡实现并在初始化选择，子树打开期间冻结。过渡使用构建期或初始化时确定的本地迁移配置，默认旧实现、按明确路由/页面族开启；不新增后端平台设置。正式全量完成后删除配置及旧 renderer。

运行中有未提交草稿或打开的浮层时不热切 renderer。切换点在进入页面/刷新，草稿继续由既有持久层恢复；切换实现不重放发送、审批或工具 handler。缓存 key、URL、深链、本地偏好和请求格式不改变。

# 10. 工作包、依赖与交付物

| 阶段 | 修改范围与交付物 | 通过条件 / 失败处理 |
| --- | --- | --- |
| P0 基线与组合验证 | 依赖锁、manifest、production fixture、主题和 Context/浮层/生成式 UI/历史探针 | 编译成功；找到可靠 assistant-ui Part/卡片组合路径；完整浮层链可用。失败回到适配设计，不启动全站替换 |
| P1 主题与基础 UI | 官方 provider、token、Button/Input/反馈、页面骨架 | 浅深主题×两种密度，真实列表/表单一致；无 reset 污染 |
| P2 选择器与浮层 | Select/Combobox/MultiSelect、Dialog/Drawer/Menu、架构合同 | 单层和嵌套键盘/滚轮/回焦矩阵通过；跨库组合例外有记录 |
| P3 真实聊天切片 | ChatSurface、消息投影、工具/审批卡、TDesign 输入壳；保留编辑内核 | Workspace Chat 全流程，Context、不重复发送、草稿和恢复通过 |
| P4 页面族批次 | 资源列表/详情 → 设置与管理 → Agent/Flow/工作台外围 → 登录引导与零散入口 | 每批真实组合、权限/空/错态通过；manifest 消除遗漏 |
| P5 五入口统一 | 群聊/Thread/Sidecar/Task 迁移，生成式 UI Parts 与受控卡片目录 | 五入口行为一致且能力独立；虚拟化/深链/多作者不退化 |
| P6 收敛与清理 | 移除已归零 Radix/cmdk/sonner 的业务直接依赖，保留 assistant-ui；删除迁移开关和已失效旧样式 | 直接使用归零、全量回归/构建/浏览器证据齐全，专业依赖保留清单明确 |

首批验收代表页面为能力市场列表、工作区设置表单和Workspace Chat，分别覆盖列表/表单/对话真实组合，不新造脱离产品的首页。P0 后 P1/P2 为 P3 提供完整交互基础；P4 页面族可在成熟的基础家族上推进，P5 不等待无关管理页完成。共享接口和 token 由根代理统一；已明确方案的机械替换可分文件委派，领域和浮层由工程判断任务负责；独立复核检查实际 diff 和运行证据。

本阶段不承诺日历工期。P0 完成后依据 manifest 调用点、适配缺口和每批实测吞吐给出排期；不能从37/196文件直接推导工作日。

# 11. 验收矩阵与证据要求

下表全部为计划用例，当前尚未执行；实施后将对应场景落实为独立 Test Case，并链接实际自动化或人工记录。

| ID | 前提/操作与边界 | 预期结果 |
| --- | --- | --- |
| TD-BASE-01 | 各类受控值：空/false/0/disabled，更新候选并重复输入 | 不自动改值、不失焦、回调不多发、校验关联准确 |
| TD-OVERLAY-01 | Drawer内Dialog内选择器，滚轮/Tab/Escape/关闭/重开 | 仅顶层响应，列表实际滚动，合法回焦，无残留锁 |
| TD-THEME-01 | 主题×密度，页面/Portal/Chat内部、短高度 | computed style 符合 token，焦点与状态可辨，底部动作可达 |
| TD-FORM-01 | 真实父设置页与内嵌表单，失败、导航拦截、重试 | 同一正文/作用域一处保存，草稿保留，旧响应不覆盖 |
| TD-CHAT-01 | 两个相邻Agent、同消息流式更新、展开工具卡 | 身份/消息数/ID稳定，卡片局部状态保留 |
| TD-CHAT-02 | 真审批卡语言切换、导航、查询失效、弹窗、卸载 | 父树Context可用，同实例cache更新，无幽灵订阅 |
| TD-CHAT-03 | 发送连点、超时、失败、重试、在途继续输入 | 不重复命令，失败草稿可恢复，晚到文本不被清空 |
| TD-CHAT-04 | 重连/事件重放/HTTP旧快照、快速切scope | 不重复/回退正文，不串会话，终态可恢复 |
| TD-CHAT-05 | 取消原Turn；审批过期/跨端已回应/409/403 | 目标固定，冲突刷新，UI不冒充成功，不触发二次工具执行 |
| TD-INPUT-01 | IME Enter、slash/mention、chip选区/粘贴/撤销 | 不误发送，原位光标/格式与引用身份保持 |
| TD-GATE-01 | 未ready→ready、切会话/Thread/文件区、双栏草稿 | 全入口共同阻塞，草稿/附件/URL/编辑态保留，无自动发送 |
| TD-HISTORY-01 | 分页前插、离底阅读、动态卡片、目标深链 | 视口稳定，不强滚，目标唯一且表单草稿跨虚拟卸载恢复 |
| TD-VOICE-01 | 无配置/禁用/启用/中途撤销、断开 | capability控制入口，释放本地音频；真实音频另验 |
| TD-GUI-01 | 合法/非法spec、超限/未知组件、重复revision、旧目录版本 | 合法可回放，非法局部降级，无Agent自动重试 |
| TD-GUI-02 | Agent输出结构化摘要，关闭浏览器后执行再打开 | 原持久结果可重建，无需前端返回结果才能完成 |
| TD-SITE-01 | manifest全部路由、权限/加载/空/错误、批量部分失败 | 入口和能力齐全，请求/目标归属正确，可恢复 |

浏览器检查 production build 的 1024/1440/1920，超宽布局加2300；桌面短高度、窄 sidecar 单独覆盖。宽表格、代码、终端、DAG 只在本地边界滚动；每组记录视口、页面URL、截图、关键 computed style、焦点/滚动和请求证据。复用 `fusion-local-verify` 与现有 fixture 方法，不因示例看起来正常而宣称正式入口通过。

代码切片先相关 Vitest，再 `pnpm check` 和 `pnpm build`；相关测试用 production 真实父子组件，仅替换网络边界。P6/交付前执行完整 Console 测试和质量门禁；提交/推送/合入时按当前质量规范执行，CI不可用需明确写明并提供本地命令与退出码。纯方案文档只做 KG/链接/diff 检查。

# 12. 回滚、依赖与完成定义

每批迁移有独立可回退代码边界。首批 renderer 可由初始化配置恢复旧实现；全面清理之后通过回退完整前端构建恢复，而不是在生产动态切换半套组件。业务写入使用原API，因此回滚不需要逆向改数据库；仍需核对新旧前端对草稿和偏好的读取兼容，禁止顺手升级其存储格式。

根依赖固定直接版本并提交 pnpm lock；记录实际解析的 assistant-ui core、打包入口和完整性。重复 React、重复组件库副本和样式被重复加载作为 P0 检查。依赖升级独立于迁移批次，不能自动追随官网 develop。assistant-ui/基础库许可声明和传递依赖许可清单随最终产物检查。

全站完成同时满足：manifest入口与动作均有验收；目标基础控件归一；五聊天入口使用统一适配且业务合同通过；主题密度和生产桌面布局证据齐全；旧通用库直接使用归零或有具名专业例外；迁移开关和死路径删除；规范/Skill/测试合同同步；构建、测试、发布与真实业务验收分别报告。

# 13. 规范同步与开放事项

实施首批同步 [Console规范](../standards/console-frontend.md) 的底层交互规则及主题例外，保留桌面、语义、草稿、保存归属和真实组合验收要求；现有选择器架构测试应改为约束新的共享入口，行为断言必须保留。更新 fusion-console-ui 的组件地图与参考用法时按代理文档规范及 Skill 评测流程执行。共享 personal-development Skill 保持上游来源，不在本仓直接篡改；记录本迁移采用 TDesign 的项目级例外。

待 P0 消除的问题为固定token与CSS顺序、真实浮层组合、assistant-ui原生Part接线、生成内容校验和长历史性能。均可通过实验调查；默认保留富编辑内核及现有后端协议，先做只读生成式视图。业务操作沿用原授权与revision合同。

可行性证据仍由[调研页](../research/tdesign-react-feasibility.md)维护；本文维护目标结构和实施合同。当前文档完成只证明方案可评审，不证明任何计划用例已经通过。

# 14. 首批实施清单与评审边界

1. 核对最新集成commit与worktree差异，生成路由/控件/动作manifest，保留其他任务dirty/untracked。
2. 固定TDesign1.18.5并保持assistant-ui0.15.31/core0.3.31锁定，生产构建确认CSS层级、主题和依赖副本。
3. 原位扩展共享UI；完成Button/Input及整棵浮层组合，保存TDesign前后真实页面证据。
4. 在既有消息投影增加Tool/Data/GenerativeUI入口；用同一React树的TDesign卡与现有输入，完成G0/G1。
5. 验证既有持久结果可重建spec和目录版本后实施G2；真实审批卡完成G3。
6. 每批产出diff、测试命令/退出码、视口证据、未验证项和回滚点；范围不包含自动提交、推送或部署。

当前可直接开始的工程工作是P0、P1及G0/G1。P0未关闭的风险不包装成已实现能力；G2持久载体缺口不阻止普通列表/表单迁移。官方present、动态写表单、生成代码/网页及后端运行时协议迁移均为后续独立扩展。
