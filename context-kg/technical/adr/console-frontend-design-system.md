---
type: Architecture Decision
title: SkyMythos Console 前端设计规范
description: 以 React、Tailwind CSS v4 与 shadcn/Radix 三层协作约束 Console 令牌、控件、布局和验收边界。
tags:
- architecture
- console
- design-system
- frontend
- ux
status: stable
links:
- role-aware-console-capability-map
- console-workspace-experience
- current-slice-quality-strategy
- lessons
updated: 2026-11-04
sources:
- id: ui-redesign-demo
  resource: /output/ui-redesign/index.html
  title: SkyMythos Console Redesign Demo
  sha256: 0e916f01c2fef7035cf0f49624852f71ac557d97ce8cea6c9162a151cedf7a05
- id: apple-system-fonts
  resource: https://developer.apple.com/fonts/system-fonts/
  title: Apple system fonts
- id: windows-typography
  resource: https://learn.microsoft.com/en-us/windows/apps/design/signature-experiences/typography
  title: Typography in Windows
- id: jetbrains-mono-2.304
  resource: https://github.com/JetBrains/JetBrainsMono/releases/tag/v2.304
  title: JetBrains Mono 2.304
verified:
- by: codex
  at: 2026-08-23T15:50:17+08:00
- by: codex
  at: 2026-08-24T01:49:00+08:00
- by: codex
  at: 2026-08-29T23:54:41+08:00
- by: codex
  at: 2026-09-01T15:21:00+08:00
- by: codex
  at: 2026-09-03T15:52:00+08:00
---

# SkyMythos Console 前端设计规范

## 专业数字员工页面与交互（2026-10-02 设计基线）

- 已确认页面与实施合同见 [专业数字员工最终技术方案，第 14–16 节](employee-current-configuration.md)。本节更新设计要求，不表示新增正式页面/API 已实现或验收。
- 左下“我的 AI”统一进入我的员工/关于我；员工详情仅工作记录/记忆与经验，积累固定开启。没有 AI 工作偏好、协作要求、第一项职责、工作安排、员工设置或经验总开关。
- 员工列表及详情填满 ProductShell 可用工作面，页头紧凑；禁止 max-width 居中造成左右大留白，不叠加大标题、副标题、返回及第二层对象标题。表格/证据局部滚动，低频技术元信息按需展开。
- Chat 保持已认可具名多 Bot 气泡、WebChat Composer 与原 Tasks 流程。运行实况浮卡不推开聊天；Skills/MCP/后台进程实际出现后展示，同会话继续保留累计记录，配置可用不代表实际使用。不恢复原生子 Agent 控制说明或底部“全部开发机/全部任务”。
- 共享 GroupChat 复用 Chat 外壳，IM/Web 同一群消息流，具名区分真人与 Agent。发送对象、本人执行上下文、聊天同步与 IM 投递分别表达；运行实况仍是本人资源，不展示虚构“全员已同步”。新增设计详见最终方案第 14.3 节，未作新增 UI 实现验收。
- IM Bot 管理仅为有维护权限的 Public/Workspace Fusion 托管角色顶部入口，不放个人员工页或普通详情页签。React、Tailwind v4、shadcn/Radix 三层、桌面视口与生产构建门禁继续有效。

## Task 普通聊天与 Fusion Resume（2026-09-29）

- 用户确认普通聊天沿当前 WorkNode 会话继续，允许执行命令和修改代码，并保留历史结果。发送消息不得隐式触发 Fusion Resume、新 Attempt 或 DAG 下游重跑；Resume 通过独立按钮打开既有显式恢复弹窗。
- Task 右上角工具栏复用共享 Button 的 ghost/icon，默认无可见边框和底色，保留 Tooltip、可访问名称、键盘焦点及 aria-pressed。聊天草稿在发送失败、打开或取消 Resume 后保留。
- 终态续聊复用原 native Session ID、Attempt 与现存工作目录，加载期间的历史回放不重复写入时间线。当前会话模型经控制面重新授权，不静默回到 Task 初始模型。历史代码 revision 和独立产物快照不因续聊重新冻结或发布。
- 仍有 DAG 执行、另一个续聊或恢复操作时，拒绝终态节点续聊；运行中节点仍保留原消息队列语义。原会话、工作目录或 CLI 恢复能力缺失时明确失败，不能退化成新会话或 Resume。本轮不承诺 Runtime 销毁或重启后的会话恢复。
- 实现与验收阶段见[任务记录](/tasks/todo.md#2026-09-29-task-会话续聊与-resume-分离)，生产发布与真实模型验证须单独记录。

## 仅桌面端硬性要求（2026-09-26）

用户明确要求 Fusion 项目仅支持桌面端，所有手机适配移除。本节为当前最高优先级的设备范围合同，覆盖本 ADR 历史段落、旧任务记录与通用 Skill 中的移动端默认值；适用于 Console、共享 UI 和维护中的前端原型。

- 页面、外壳与工作区默认使用桌面导航、表格和多面板布局；移除手机/平板专用菜单、抽屉导航、单面板切换、全屏弹窗和按设备宽度改变业务交互的状态分支。
- 桌面窗口缩放、sidecar 拖拽分栏、弹窗与编辑器实际容器变化仍属必须支持的桌面行为。允许基于实际容器宽度折行、局部滚动或显式折叠；业务 Drawer、键盘焦点和无障碍不因取消手机支持而移除。
- 样式以桌面默认值表达，不维护 sm/md/lg 手机优先覆盖链；宽桌面 xl/2xl 与必要的容器查询按业务可用性保留。不能将所有断点机械删除而破坏窄 sidecar。
- 真实浏览器验收宽度为 1024、1440、1920px；超宽工作台追加 2300px。不再运行或要求 390/768px 手机/平板验收，也不把手机问题列为项目交付缺口。
- 共享组件合同阻止移动导航状态与手机断点重新进入生产源码；TypeScript、全量前端测试和 production build 仍是必要门禁。

## Agent Sandbox 云主机控制台布局（2026-09-24）

- 用户确认 C 版云主机控制台方向。Agent Sandbox 采用无卡片白色工作面、细分隔线、紧凑属性行、黑白灰主操作与下划线页签。用户进一步明确：整体保持黑白配色，未明确要求不得自行引入其它颜色；参考云厂商仅借鉴信息组织，不迁移其配色。无卡片结构覆盖本页历史卡片规则，控件直接使用现有共享 shadcn 组件外观。
- 云端一人一台，直接展示实例详情；身份、状态与主要操作同排，默认概览提供三列配置和服务表格。存储与恢复、Skill/MCP 使用独立页签；维护动作收进“更多”，菜单打开弹窗后回焦到稳定触发器。服务健康、实例就绪、升级和恢复状态保持各自真实含义。
- 执行范围遵循 [云 Sandbox 唯一执行模式](cloud-sandbox-only-execution.md)：本机接入、执行位置选择及本地机器页已退役。旧地址重定向到云端环境页，不恢复接入指南、机器表格或本机会话入口；历史绑定不自动迁移。
- 主操作和文字动作使用共享 Button 现有的 `default` / `ghost`，链接通过官方 `asChild` / Radix Slot 组合；移除本轮自定义 `shape` 变体和原型 CloudButton/Tab 包装。选中页签使用现有 `underline`，页面不复制 active/disabled 样式。宽表格在自身可聚焦区域滚动，属性字段在窄屏顺序排列。数据、权限、注册、Key、生命周期及安装仍调用正式 API，不复制原型示例数据。
- 表格采用 [shadcn 官方 Table](https://ui.shadcn.com/docs/components/radix/table)，将官方 new-york-v4 registry 源码补入 `components/ui/table.tsx`，适配 cn 导入路径、已有 border 语义令牌和黑白灰键盘焦点样式；云端服务表直接组合 Table/Header/Body/Row/Head/Cell，选中行使用官方 data-state，滚动由 Table 自带容器负责。页面不再直接写表格或控件样式状态机。
- 实现：[云端页面](../../../components/console/web/src/pages/development-environments-page.tsx)、[旧地址重定向](../../../components/console/web/src/app.tsx)。历史验证和发布阶段见[任务 Review](/tasks/todo.md#2026-09-25-sandbox-页面漏发修复)，不作为当前部署证明。

## 可观测指标语义色（2026-09-29）

- 可观测具体页面的默认状态、切换、图形/异常表达和验收要求统一见[页面设计要求](../../business/observability-page-design-requirements.md)；本节仅维护共享视觉约束。

- 用户明确要求可观测的成功率、失败率与上下文占用使用数字、图形和颜色共同表达。此决定覆盖该范围此前“未明确要求不得引入其它颜色”的默认约束；主体布局、导航、按钮保持中性色，不扩散为全站重新配色。
- 当前 HTML 原型采用成功率 ≥98% 绿、≥95% 且 <98% 黄、<95% 红；失败率 ≤2% 绿、>2% 且 ≤5% 黄、>5% 红。上下文占用采用独立容量压力口径：<70% 绿、≥70% 且 <90% 黄、≥90% 红。阈值为待评审的演示规则，不代表已配置生产告警或 SLO。
- 保留数值、样本分母、图标和文字说明，不以颜色作为唯一信息渠道。缺失为灰色，不能按零值填绿。Token 构成使用可区分的分段及文字图例，缓存输入计入输入，不重复累计。
- 通过 Tailwind v4 `@theme` 映射语义令牌，使用 React 图表组件和 SVG 几何属性；不添加手写业务 CSS。Agent 整行用共享 Disclosure 触发，支持明确的展开/收起提示和键盘操作。
- 首批 Console 页面的历史接入与浏览器验证边界见[可观测技术方案实施状态](task-agent-observability.md#18-2026-09-29-独立-worktree-首批实施状态)。原 `output/observability-v2-demo/` 临时原型已不在当前工作区，不作为当前交付或验证入口。

## 公司 Logo（2026-09-23）

公司视觉使用用户提供的蓝色折角 S 与 `SkyMythos.ai` 字标。图标、字标、横版组合均提供透明 SVG，深色背景使用同几何的白色版本；favicon 使用蓝底白色图标。紧凑导航省略 `AI-NATIVE / AI-INFRA` 口号，桌面紧凑入口保留可访问名称；共享 BrandLogo 按 Console 当前主题选择资源，不依赖系统字体重排字形。此次更新覆盖历史品牌段落中的旧图形、字体与单色标志约定，普通业务界面仍沿用中性色令牌。

资产位于 `components/console/web/public/logo-{mark,wordmark,lockup}*.svg`，字形从用户图片轮廓提取、图标按原图重建；这是截图派生资产，并非原始设计矢量源文件。验证与发布边界见[任务 Review](/tasks/todo.md#2026-09-23-skymythosai-公司-logo-拆分与替换)。


## 成员管理单表与详情（2026-09-23）

- Team 成员管理以一张表展示平台身份与当前 Workspace 成员，按 userId 去重。平台角色、Workspace 角色、账户状态独立展示；未加入当前 Workspace 的平台成员仍可查看，不伪造成当前成员。
- 姓名按钮打开共享 Radix Drawer，详情展示完整身份、平台角色与状态、当前 Workspace 权限和全部归属；角色编辑集中在详情；正式页面的列表末列提供禁用/启用、删除，详情保留相同操作；两处复用账户动作组件并调用同一正式接口。桌面表格保留成员、状态、Workspace 角色及操作，其他信息通过详情可达。
- 平台治理继续受 Team 父路由 Admin 门禁约束，Workspace 设置继续沿用既有平台/企业/Workspace 管理授权。成员均为真实用户，不展示服务用户标签、账户类型或助手托管说明；旧接口机器身份在合并边界排除，列表和计数保持一致。自身平台降权、停用及移除入口禁用。移除确认使用 nested Dialog，失败就地反馈，提交期间禁止重复操作和关闭。
- 平台数据未读取与失败保持未知，不默认 Member；平台目录失败仍展示可读取的 Workspace 成员和重试入口。修改及创建成功同时刷新平台与 Workspace 缓存。
- 禁用使用账户 suspended 状态，可重新启用；删除使用永久墓碑并撤销全部 Workspace 成员关系和会话，不能通过启用恢复。删除不等于移出当前 Workspace；后者只撤销当前归属。两者都确认后执行，提交失败保留原行并反馈；删除触发元素卸载后焦点返回“创建账户”。
- 平台目录读取全部分页，不能把默认第一页当作全部成员。账户写入成功后同步列表/详情缓存，再刷新平台与 Workspace 来源；Workspace 独立设置不提供平台账户删除权限。
- 实现：[成员列表](../../../components/console/web/src/pages/workspace-members-settings-page.tsx)、[成员详情](../../../components/console/web/src/pages/member-details-drawer.tsx)。验证及发布边界见[任务 Review](/tasks/todo.md)。

## Console 当前显示名称（2026-09-21）

品牌为 SkyMythos，一级导航依次为 Fusion Bot、Fusion Agents、Knowledge、Marketplace。Fusion Bot 必须保留单词间空格，导航、侧栏、浏览器标题和可访问名称使用相同拼写。下方历史规则中的 Cowork 入口对应 FusionBot，Agent Orch 入口对应 Fusion Agents；二级 Chat / Workflow 行为及路由保持。详见 [命名 ADR](fusion-naming-and-upgrade.md#console-显示命名更新2026-09-18)。

## Fusion Agents 调度编排（2026-09-21）

- Fusion Agents 默认进入调度编排；不再提供助手入口或重复的 Agent 定义管理。Agent 资产定义由 Agent Hub 负责。旧助手路由转到调度编排，事件回执兼容路由保留。
- 创建流程按执行内容、启动方式、检查并发布展开。执行内容直接定义 Input、Prompt、Output，不要求选择已发布 Agent，不分简单/高级模式。
- 单 Agent 不展示 DAG 与来源绑定，桌面采用等宽的配置和本地调试两栏；窄屏按同一内容顺序上下排列。多 Agent 左侧 DAG、右侧节点配置，选中节点即时编辑；输入来源仅可选择任务参数或依赖可达的上游同类型输出。
- 短字段按语义分配宽度；Input/Output 参数紧凑排列，Prompt 保持可读宽度。Skill/MCP 在节点内通过支持搜索的多选浮层配置。模式切换保留当前会话中两种配置草稿。
- 本地调试仅替换输入变量并显示输出字段声明，不声称调用模型。保存、检查、发布和运行复用真实接口；运行使用冻结版本，环境需求按已发布版本判断。
- 环境页目前只管理环境变量及名称、说明、范围、版本等元信息，不展示 Skill/MCP 或 Instructions。变量保持只写不读与原权限、版本检查；隐藏字段不代表清空旧数据，新节点不默认继承历史环境能力。
- 运行记录展示任务与运行 ID、环境、触发事件、来源、状态与结果，支持搜索、筛选和分页。触发身份在 Run 准入时冻结为可选快照；旧记录不从当前定义反推。当前列表接口限制最近 200 条，搜索范围需在页面明确。没有后端证据的字段不能由当前流程配置推断成历史执行事实。

## FusionBot Tasks 独立资产入口（2026-09-18）

- FusionBot 二级页签为 Chat / Tasks。Tasks 侧栏依次提供任务列表、Flow Template、WorkNode，部署 `workMode=workflow` 等内部协议继续沿用。
- Chat 工具栏、移动入口、会话详情页签、当前会话面板与相关状态提示统一显示 Tasks；内部 workflow 标识及历史消息保持。
- `/flows`、`/flows/:flowId`、`/worknodes`、`/worknodes/:worknodeName` 独立展示并保留 FusionBot Tasks 上下文；不重定向到 Marketplace。列表、详情、编辑、创建后导航和返回均保持入口归属。
- 两个入口直接复用 FlowsPage、FlowDetailPage、WorkNodesPage、WorkNodesDetailPage 及相同 Workspace 注册表接口、权限与发布合同。Marketplace 显式传入 marketplace 上下文，独立路由显式传入 workflow 上下文，显式值优先于遗留 `from=marketplace` 参数；不另建资产或并行 API。
- 本决定覆盖下方旧的“Workflow 侧栏只保留任务列表”和资产入口重定向约定。组件复用不能替代独立页面入口。

## Cowork 与 Agent Orch 导航（2026-09-16）

- 一级导航按顺序展示 Cowork、Agent Orch、Knowledge、Marketplace。Cowork 承载原 AgentBot Chat 与 Agent Workflow，使用侧栏共享 Radix Tabs 做 Chat / Workflow 二级切换；部署既有 workMode 能力开关继续生效。
- Workflow 侧栏只保留任务列表入口，列表和新建任务在主工作区。执行详情继续使用真实 WorkNode Session、执行图、节点 Inspector 与 Changes/Workspace/Trace，不复制 HTML 原型中的演示数据。
- Workflow 卡片以内容决定高度，顶部及右侧保留 12px 间距；可用工作区高度减去上下间距为上限。折叠节点详情时卡片收短，长内容在卡片内部滚动；窄工作区使用现有 Drawer。该规则替代把卡片拉伸填满工作区的旧行为。
- Flow Template、WorkNode 统一在 Marketplace 维护。旧 `/flows`、`/worknodes` 及详情链接重定向到 Marketplace 相应类型和详情，保留编辑等查询参数。资源权限、发布和版本行为保持原有合同。
- Agent Orch 是原 Agent Cowork 顶级入口的新展示名，继续承接助手、流程、运行与事件能力；现有 `/cowork/*` 路由和 API 域名词保持兼容，不把资产 Flow 与此处流程混为一类。
- 模式切换记住当前工作区的会话/任务位置；Chat 未发送文字草稿由 Shell 生命周期内存持有，仍按工作区与会话隔离，全局助手使用独立草稿存储。草稿不持久化到浏览器磁盘，也不构成页面刷新后的恢复保证。
- 实现：[ProductShell](../../../components/console/web/src/components/product-shell.tsx)、[任务详情](../../../components/console/web/src/pages/task-detail-page.tsx)、[兼容路由](../../../components/console/web/src/app.tsx)。验证和发布状态以 [任务 Review](/tasks/todo.md) 为准。

## 共享 Agent 工具执行过程（2026-09-13）

- Workflow、Agent Bot 与 Assistant 共用 `AgentToolActivity`：紧凑动作摘要、真实状态、原位 Radix 展开；调用 ID 与耗时放在详情，长输出只在自身区域滚动并可复制。沿用语义色，不新增主题或业务 CSS。
- 入口保留自己的 WorkNode/Attempt、Turn 与消息顺序。工具生命周期在对应执行作用域合并，更新不卸载已展开组件；成功系统事件收进运行详情，失败保持可见。
- Workflow 保留服务器输出分页，ACP 保留已收到内容和截断提示；不将本地预览当作完整原始输出。未知状态不显示成功。
- Assistant 的 `tool.activity` 只持久化真实观测的 callId、toolName、status、durationMs，在有效租约内单独分配事件序号，不改变执行 revision、检查点或终态。活动写入失败不取消工具或将成功回复改判失败；终态缺少完成回执时显示未知。即使遥测未配置仍可展示；不复制原始输入、输出或异常到会话事件。历史无此事件的调用不回填伪造记录。
- 源码：[共享工具行](../../../components/console/web/src/components/agent-tool-activity.tsx)、[Assistant 适配](../../../components/console/web/src/components/assistant-tool-activity.tsx)、[工具事件持久化](../../../components/control-plane/internal/bot/chat/tool_activity.go)。测试及浏览器、发布证据分别记录在任务 Review。

## 适用范围

本规范约束 SkyMythos Web Console 的工作台外壳、资源列表、详情页、表单、状态反馈和交互动作。它服务于高频工程操作，不覆盖品牌营销站点。生产业务样式统一使用标准 Tailwind CSS v4；React 负责结构与状态，Lucide 提供图标，不再引入并行样式体系。

设计目标按优先级排序：信息可读、操作可发现、跨页面一致、状态可信、键盘可用、自动响应式和宽屏布局稳定。桌面窗口和局部容器的自适应是默认完成条件，设备范围遵守仅桌面端硬性要求。视觉以 `output/ui-redesign/index.html` 展示的 shadcn 风格中性工作面为基准：白色画布、石墨主操作、胶囊动作、分级圆角、克制阴影和语义状态色；亮暗主题必须由同一组语义令牌驱动。

## 现行规范：唯一实施基线

本节是新增页面、页面重构和代码评审的唯一规范入口。后文 V2–V6 记录规范形成过程、页面族差异和已接受的具体决策；与本节冲突时以本节为准。规范性词语使用以下含义：**必须**表示合入前必须满足，**应当**表示默认选择，偏离时需要在 Review 中说明原因。

### Demo 权威与证据边界

- `output/ui-redesign/index.html` 是视觉方向、信息密度、控件形状、页面构图和交互层级的设计基准；每次 Demo 实质变化后，必须重新核对本文，不能继续引用旧截图或旧 V2–V6 结论。
- Demo 不是生产源码或组件库：其中的 React 18 CDN、Babel、Tailwind CDN、内联 Mock 数据、自定义 SVG 图标和局部页面状态不得复制进生产实现。生产框架、路由、数据、权限和可访问结构仍以仓库源码为权威。
- Demo 中出现的 8–9px DAG 微文案、全局移除 Focus outline、仅用视觉模拟的控件或未覆盖状态只说明构图，不构成可访问性合同。生产实现必须遵守本文的最小字号、Focus-visible、语义元素和状态反馈要求。
- Demo 的具体业务数据、角色数量、资源数量、名称、状态和完成度都是场景样例；只能冻结展示结构，不能推断后端事实、权限或默认值。

### Workspace 全局入口（2026-09-11）

- 用户确认 Workspace 切换移至全局顶栏右侧、通知铃铛左侧；AgentBot、Agent Workflow、Agent Cowork、Knowledge、Marketplace 及个人账号页面共用一个入口。侧栏底部保留个人账号与快捷入口，不重复 Workspace 选择器。
- 触发器显示空间图标、当前名称与下拉箭头，使用共享 Button；名称在窄屏截断，完整名称通过可访问名称及 title 提供。浮层向下靠右展开，复用 Popover 与 RadioGroup 的焦点、键盘和受控选中行为；长列表仅在浮层内滚动。
- 切换空间保留有效模块入口及允许的筛选项，丢弃源空间实体 ID、输入种子与待执行动作。返回访问过的 Chat 空间可恢复该空间自己的会话位置；未发送文字按空间及会话隔离，具体验证边界见 [任务 Review](/tasks/todo.md)。

## 设计系统总纲

### 视觉、内容与交互命题

- **视觉命题**：以白色画布与侧栏、近黑文字、石墨主操作和中性灰控件构成克制的桌面工程工作台；层级主要依赖排版、对齐、留白和细分隔线，允许有边界的资源卡片使用极轻阴影，但不依赖彩色装饰或卡片堆叠制造层级。
- **内容命题**：每个页面只有一个主任务。顺序固定为页面身份与范围 → 当前状态或主要工作内容 → 证据与详情 → 次要操作；不产生判断或动作价值的信息应删除或渐进披露。
- **交互命题**：导航与状态切换在原位完成，颜色反馈通常为 150–200ms，页面/浮层进入可使用 200–280ms；Drawer、Dialog、Popover 只用于短期聚焦或补充上下文。动效帮助确认层级与状态，不承担装饰职责。

### 桌面配置工作台补充（2026-09-09）

PC 是项目唯一支持范围；后续任务遵守本文仅桌面端硬性要求。

- 平台侧栏保留父子目录，父级采用紧凑标题，去掉重复介绍与大图标底座。桌面 1024×768、1280×720、1366×768、1440×900、1920×1080 下全部功能入口应可见，不能通过隐藏滚动条或裁切导航达标。
- 页面撑满主内容区域；常驻目录和状态以排版、分隔线表达层级。复杂配置进入右侧 shadcn/Radix Drawer，破坏性确认可保留 Dialog。父页面摘要必须反映已保存数据，编辑草稿不得伪装为已保存配置。
- 表单顺序与 DOM/键盘顺序一致，按身份与目标、连接或资源参数、凭据与权限、确认提交组织；字段应提供必要的格式、继承、影响范围与约束说明。提交期间阻止关闭；取消后秘密输入清空，关闭回到原入口。
- AgentBot 与 Agent Workflow Flow Detail 已有工作台布局保持，不以统一配置页面为由重构它们。
- 原则参考 [Apple HIG 侧栏](https://developer.apple.com/design/human-interface-guidelines/sidebars) 的层次组织；生产实现仍使用本仓 React、Tailwind v4 与 shadcn/Radix，不引入另一套视觉体系。

### 配置入口归属补充（2026-09-09）

- 侧栏已分列 LLM Gateway 与 Embedding Gateway 时，页内直接呈现当前配置，不再重复提供同级 Tabs；保留既有深链与旧 Embedding 路由解析。
- 企业 IM 主页面只列渠道。机器人目录、回调凭据与编辑入口归入对应渠道配置弹窗；Bot 编辑使用共享 `Dialog layer="nested"`，关闭后回到渠道内入口。
- 展示以实际渠道能力为准：当前 Bot 服务仅接受 Lark，飞书和 Slack 不展示 Lark Bot 配置。列表读取失败与空目录保持区分，不能因入口移动掩盖后端故障。

### LLM Gateway C2 紧凑配置（2026-09-11）

- 用户明确选择 C2 并授权实现：宽桌面连接地址、只写 Key 与查询动作同排；已启用模型在上、候选目录在下，底部固定取消和保存。抽屉桌面最大宽度 66rem，窄屏按字段标签重排，不缩小整页。
- 已启用模型以紧凑行显示模型 ID、默认协议、上下文和实际支持协议摘要；通过共享 Radix Disclosure 的编辑入口，默认协议与上下文在原列编辑，支持协议在下方浅层展开。同一时刻编辑一个模型，折叠与搜索不清空草稿。
- 候选只展示未启用模型，桌面双列，搜索只影响候选，首批 16 项并可加载更多。选择后移入已启用区并接续键盘焦点；同一编辑会话内移除再添加保留参数。目录只返回模型 ID，不从名称推断供应商或协议能力，因此本次不渲染图片示例中的供应商过滤器。
- 已启用模型的名称、属性与空白区域仅展示，不得包裹在启用复选框的 label 中。只有明确点击复选框或聚焦后的键盘操作才取消启用；编辑入口只展开配置。取消启用先改变草稿，保存后才生效。
- 协议摘要只显示已配置能力，默认协议不能取消；模型发现与协议能力配置仍分离。Key 不回显、留空复用当前凭据；取消清空 Key、草稿和请求反馈；保存时阻止继续编辑和关闭。保存仍遵循现有 Gateway 与凭据 revision 合同。
- 实现与测试：[LLM Gateway 页面](../../../components/console/web/src/pages/llm-gateway-settings-page.tsx)、[页面回归](../../../components/console/web/src/pages/llm-gateway-settings-page.test.tsx)。验证与交付边界见 [任务 Review](/tasks/todo.md)。

### AgentBot 执行计划与输入区（2026-09-11）

- 当前执行计划在输入框正上方，与输入框同宽，由底部输入区布局占位；消息流独立滚动。截图蓝框仅表示位置，继续使用现有中性语义配色。
- 默认收为进度与当前步骤摘要，通过共享 Radix Disclosure 向上展开；长步骤换行、长列表在高度受限的内部区域滚动，输入框保持可达。完成时自动收起，用户仍可展开回看；自动收起前若焦点位于列表，归还给摘要入口。
- 计划采用最新 Turn 的最新有效快照，空快照隐藏，新 Turn 与新会话重置展开状态；本调整不改变事件持久化、轮次生命周期与提问响应语义。提问表单继续在消息流中，不与计划面板混为同一模式开关。
- 实现：[原生交互与计划面板](../../../components/console/web/src/components/chat-native-interactions.tsx)、[Chat 页面](../../../components/console/web/src/pages/workspace-chat-page.tsx)。验证与交付边界见 [任务 Review](/tasks/todo.md)。

### Agent Chat 执行状态与消息队列（2026-09-13）

- 本轮执行状态与停止操作位于底部输入区，顺序为执行计划、待发送队列、执行状态、输入框；与输入框同宽并由布局占位，消息流独立滚动。
- 发送按钮保留执行中追加排队消息的能力，不替换为停止。停止使用共享 Button，沿用当前活动 Turn 的 ID/revision 取消入口；队列编辑、取消、侧聊、幂等与消费顺序不因布局调整改变。
- 状态文字使用独立 `role="status"`，停止按钮位于播报区域外。实现见 [Chat 页面](../../../components/console/web/src/pages/workspace-chat-page.tsx)，验证边界见 [任务 Review](/tasks/todo.md)。

### 表面层级预算

Console 的层级优先由排版、对齐、留白、背景明度差和单向分隔线表达。完整表面是同时具备独立背景、四边框、圆角或阴影的视觉容器；它意味着内容拥有独立交互或选择边界，因此不得作为默认分组装饰。

- 页面画布不是 Card。页面根、页头以及常驻资源分区不得使用完整表面包裹；分区使用标题、垂直间距和必要的一条横向分隔线。
- 常驻内容从页面到具体信息最多保留一层完整表面。资源项已经使用 Card 时，外层列表工作区必须使用 `flat` 语义；表格或连续列表自身已建立行分隔时，也不得再给每行套 Card。
- Loading、Empty、Error 继承所在分区的边界。父级已经提供分区或列表工作面时，状态只使用排版、图标、文案和适度高度，不再添加圆角虚线框、独立背景或阴影。
- `contained` 只用于内容本身确需独立裁剪、滚动或选择边界的单一工作面；`flat` 用于已经处于页面分区中的常驻资源目录。页面不得通过堆叠 `border + rounded + bg + shadow` 来模拟信息架构。
- Flow、代码、终端、DAG 等固定编辑工作台必须占满标题区以下的可用主视口：从 Product Shell 页面根到工作面内容建立连续的 `h-full/min-h-0` 与 `flex-1` 高度链，工具栏和状态条 `shrink-0`，画布、源码与 Inspector 在各自边界内滚动。不得用固定 `min-height` 让工作面停在首屏中部，也不得用 viewport `fixed` 掩盖高度链缺陷。
- Dialog、Drawer、Popover、菜单和拖拽选择区是临时交互表面，不计入常驻层级预算，但其内部仍不得无理由重复套 Card。
- Drawer 内再打开 Dialog 时，使用共享 `Dialog layer="nested"`，由共享浮层上下文同步提升 Dialog、Select 和 Combobox Portal 的层级；页面不能只提高弹窗而把内部下拉留在父遮罩下面。必须从实际 Drawer 入口验证点击、键盘与返回焦点。

门禁必须动态扫描所有嵌入式资源目录，而不是只登记当前路由：嵌入 `MarketplaceCatalog` 的分区不得成为 Card；包含叶子 Card 的 `ResourceListWorkspace` 必须显式选择 `flat`。真实浏览器验收需检查可见完整边框祖先数量、Empty 状态高度、分区辨识度和各目标视口的横向溢出。

### 规范权威与实现层级

规范与代码发生冲突时，按以下顺序处理：

1. 本文的现行规范决定设计和评审标准；
2. `output/ui-redesign/index.html` 决定目标视觉、形状节奏和页面构图，但不决定生产技术实现；
3. `components/ui` 决定无业务语义控件的结构、尺寸、状态和可访问性，并逐步吸收 Demo 的视觉合同；
4. `components/product` 与共享 Tailwind 组件决定跨页面组合模式；
5. 页面组件决定业务字段、数据、权限和路由，不得重新定义共享控件语言；
6. 历史手写 CSS 只作为待清零的迁移存量，不能被引用为新增设计依据或继续扩展。

## 一、技术框架

当前 Console 是 React 单页应用。版本以 `components/console/web/package.json` 为权威，本文只固定职责与主版本边界。

| 层次 | 当前选择 | 职责 | 使用约束 |
| --- | --- | --- | --- |
| UI 框架 | React 19 + TypeScript 7 | 组件、状态与可访问结构 | 组件必须保持受控状态和明确类型，不把后端事实复制成浏览器假状态 |
| 构建 | Vite 8 | 开发服务与 production bundle | 设计验收必须使用 production build，不能只看开发态 HMR |
| 路由 | React Router 7 | Workspace 深链、详情与查询参数子状态 | 页面状态必须可深链；不能以本地 Tab state 代替需要分享/恢复的 URL 状态 |
| 服务端状态 | TanStack Query 5 | RPC 查询、缓存、失效与并发状态 | 服务端事实由 Query/RPC 权威管理，Zustand 不缓存第二份业务权威 |
| 本地 UI 状态 | Zustand 5 / React state | Drawer、筛选、临时选择与视图偏好 | 只承载可丢弃的界面状态 |
| 样式 | Tailwind CSS v4 | 唯一业务样式实现、语义令牌、布局、状态和响应式变体 | 使用 CSS-first 配置、标准 utility、`@theme`、CVA 和组件抽取；不得新增手写业务选择器 |
| 控件 | 本地 shadcn 源码模式 + Radix UI | Button、Input、Select、Radio、Popover 等交互原语 | shadcn 是仓库内可维护源码，不是另一套运行时主题；重复控件先补 `components/ui` |
| 变体与 class 合并 | CVA + `clsx` + `tailwind-merge` | 控件 variant、size 和安全合并 | 组件 variant 负责视觉状态，页面不拼接相互覆盖的状态类 |
| 图标 | Lucide React | 动作、资源类型与状态辅助 | 默认 14–18px；必须配可见文本或 `aria-label`，不能作为装饰标题 |
| 专用工作台 | Monaco、XYFlow、Dagre、Streamdown | 代码、DAG、图与 Markdown | 只在内容本身需要时使用，不用来装饰常规列表/设置页 |
| 测试 | Vitest + Testing Library + Playwright | 组件合同、交互与真实浏览器视觉 | 单元测试、production build、浏览器布局证据分层记录，不互相替代 |

### 文件语言与格式图标（2026-09-10）

- 用户确认文件树按语言/格式显示图标。文件树、搜索结果及编辑标签共用 `FileTypeIcon`，按完整文件名优先、扩展名其次识别，大小写不敏感；未知文件使用 Lucide File，目录和操作继续使用 Lucide。
- 语言与格式标识允许使用 Material Icon Theme 原始 SVG 子集，作为本地静态资源打包，并保留来源提交与许可证。该约定仅用于文件类型辨识，不扩展到普通操作或状态图标；不增加图标字体、运行时图床或业务 CSS。
- 图标固定为 16px、不参与压缩，文件名仍提供可访问名称，图标 `aria-hidden`；图标识别不改变后端给出的文本/二进制、编辑权限与文件读取语义。

### React + Tailwind CSS v4 + shadcn/Radix 三层协作合同

这是所有后续 Console 设计、开发、重构和评审的强制实现模型，不是 Marketplace 的局部约定，也不是三种可替换技术的并列清单。一个交互只有在三层职责同时成立时才算完成：

| 层次 | 必须负责 | 明确禁止 |
| --- | --- | --- |
| React / TypeScript | 业务数据、权限、路由与查询参数、受控值、异步状态、语义结构和页面组合 | 复制浏览器端业务权威；为共享控件手写键盘/焦点状态机；用条件 class 重新定义共享原语的视觉状态 |
| shadcn 源码组件 / Radix | Button、Input、Tabs、Select、Dialog、Switch 等交互原语；WAI-ARIA、键盘导航、焦点管理和可组合的 `data-state` / `data-slot` 合同 | 页面用裸 Button 或 `div` 模拟已有原语；只导入组件却继续渲染裸控件；为单页引入第二套 UI 框架 |
| Tailwind CSS v4 | `@theme` 语义令牌、布局、间距、颜色、排版、状态 variant、动画和桌面容器布局 | 页面 CSS、CSS Modules、CSS-in-JS、固定视觉 inline style；引用未在 `@theme` 中映射或 production build 未生成的语义 utility |

实施顺序固定如下：

1. 先由 React 确定真实业务状态、URL 深链、权限与语义元素；需要分享或恢复的 Scope、Tab、筛选必须是受控状态并写入 URL。
2. 把交互语义映射到已有 `components/ui` 原语；缺失时先补对应 shadcn/Radix primitive、共享源码和组件合同测试，再由页面使用。
3. 在共享原语中用 CVA、`data-state`、`data-disabled`、`data-slot` 与 Tailwind variant 定义尺寸和状态；页面只补业务布局和有限的组合位置，不复制 active、disabled、pending、focus 或 danger class。
4. 所有语义颜色先进入 Tailwind v4 `@theme inline` 并指向 Console token；production build 必须能生成相关 utility。开发态看似正确、生产构建未生成或 computed style 退化都视为实现失败。
5. 页面通过共享 Input、Button、Tabs、Select、Dialog 等组件完成编排；原生 HTML 仍可作为共享原语内部语义基础，但不能成为页面绕过组件合同的借口。

以下情况直接判定为不符合规范：

- 使用 `<button role="tab">`、多个 Button、普通 `div` 或页面私有状态类模拟 Tabs、RadioGroup、Switch、Disclosure 或 Dialog；
- 已有或已导入 shadcn 组件，但实际 JSX 仍使用裸 `<input>`、`<select>`、`<textarea>` 或自制弹层；文件选择等明确例外除外；
- 页面分别拼接 active/hover/focus/disabled class，导致同一种控件在不同页面产生不同交互语言；
- 使用 `bg-foreground`、`text-background`、`bg-muted` 等语义 utility，却没有对应 `@theme` 映射和 production CSS 证据；
- 只证明 DOM role 或测试通过，没有验证 production computed style、键盘路径和真实断点布局。

三层协作的验收证据必须分层记录：组件测试验证 role、`data-state`、键盘与焦点；页面测试验证 React 受控值、权限和 URL；production build 验证 utility 真实生成；真实浏览器在 1024px、1440px、1920px 验证 computed style、关键交互和无页面级横向溢出。四类证据不能互相替代。

### Tailwind CSS v4 唯一实现合同

- Console 生产业务样式必须通过 Tailwind CSS v4 实现：入口使用 `@import "tailwindcss"`，Vite 使用官方 `@tailwindcss/vite` 插件，主题扩展进入 v4 CSS-first `@theme`，组件变体使用 CVA、`clsx` 与 `tailwind-merge`。
- JSX/TSX 使用标准 utility 和 `sm:`、`md:`、`lg:`、`xl:` 等响应式变体；稳定复用的视觉组合抽取为 React 组件或 CVA variant，不用新的全局选择器、页面私有 CSS、CSS Modules、CSS-in-JS 或内联 `style` 绕开 Tailwind。
- `components/console/web/src/**/*.css` 中既有手写选择器属于迁移债务，不是允许继续使用的先例。修改一个页面或共享组件时，必须把本次触达范围迁移为 Tailwind；任何新增前端功能不得增加手写业务 CSS。全量迁移完成条件是除 Tailwind 入口、`@theme`/必要字体声明和无法控制的第三方库样式入口外，不再保留业务手写选择器。
- 第三方库官方 CSS 可以作为明确隔离的供应商样式导入；若 Tailwind 无法表达且确需例外，必须先获得用户明确批准，并在本 ADR 记录范围、原因和退出计划，不能由实现者自行放宽。
- 运行时几何（例如 DAG 坐标、虚拟列表位移、用户拖拽分栏比例和层级缩进）可以通过受控 inline style 或 CSS custom property 只传递计算值；颜色、排版、间距、响应式和交互状态仍必须由 Tailwind class 表达。允许文件由静态合同测试逐项白名单，普通业务页面不得借此传递视觉样式。
- `!important`、任意固定颜色、复制 Button/Dialog 样式、超长重复 class 串和用高特异性覆盖共享组件均视为违例；应使用语义 `@theme` token、共享组件和 variant 收敛。

### 桌面布局合同

- 默认使用桌面布局；根据桌面窗口和实际容器宽度控制分栏、折行和局部滚动，所有控件均采用共享原语。
- 页面、共享组件、Dialog、Drawer、表格/列表和工作台须覆盖 1024px、1440px 和 1920px 桌面视口；内容型页面追加超宽屏行长检查。
- 页面级横向滚动、操作不可达、文本/控件重叠、依赖 Hover 才能完成核心动作或通过隐藏关键列伪装适配，均属于响应式失败。宽表格、代码、终端和 DAG 可在自身边界内横向滚动，但不能推动整个文档溢出。
- 自动响应式不等于浏览器自动缩放：实现者必须为导航折叠、Grid/Flex 退化、表格/列表重排、Dialog/Drawer 宽高、长文本换行和触控命中区编写明确的 Tailwind 响应式规则，并用真实浏览器验证。

## 二、样式语言

### 表面与层级

- 默认画布、顶栏、侧栏和主内容均为白色；选中导航、搜索和安静控件使用 Neutral 50–100。普通页面不得铺设渐变、玻璃卡片墙或大面积装饰背景。
- 页面身份区、工具栏、表头、数据行和详情分区共享一条水平基线。相关内容优先使用 `border-bottom`、`border-block`、Grid/Flex 对齐和间距分组。
- `Card` 用于独立资源、统计摘要、可选择模板、容量面板或拥有自身状态的工作面，采用白底、约 8% 黑色细边框、16px 圆角和极轻 `card` 阴影。普通说明、字段组和无独立语义的容器默认不是卡片。
- 可点击 Card 可以在 Hover 时提升约 2px 并切换到 `popover` 级阴影；静态 Card 不漂移。Popover、Dialog、Drawer 使用更强的 `popover` 阴影，普通表格行和连续内容区不使用阴影。

### 空间、边框与圆角

| 项目 | 规范 |
| --- | --- |
| 基础间距单位 | 4px |
| 控件内部 gap | 6px |
| 紧密信息间距 | 4–8px |
| 同组元素间距 | 12–16px |
| 页面分区间距 | 20–32px |
| 桌面页面水平 padding | `clamp(20px, 2.6vw, 40px)` |
| 带边界工作面安全 inset | 至少 16px |
| 胶囊 `999px` | Button、顶部一级能力、搜索框、筛选、Badge、Switch 和紧凑分段状态 |
| 8px | 侧栏导航行、菜单项、图标底座、紧凑角色切换 |
| 12px | Flow/Provider 等可选择项、短字段、次级内容块 |
| 16px | 资源 Card、Popover、Dialog、标准 Textarea 与 Empty 图标底座 |
| 18–22px | Chat 消息气泡、Composer、Task Inspector 等高聚焦对话/执行表面 |
| 普通边框 | 1px 语义分隔线 |
| 页面卡片嵌套 | 最多一层；能用连续布局表达时为零层 |

圆角是语义映射，不是大小渐变。Button 的默认形态与 Demo 一致为胶囊；只有纯图标方形按钮、侧栏导航、列表菜单和结构性 Tab 使用 8px。页面不得自行回退到统一 6px，也不得把任意容器都做成 16px Card。

### 动效

- 页面进入：280ms，`opacity + translateY(6px)`，曲线 `cubic-bezier(.32,.72,0,1)`。
- 普通 Hover：只改变背景、文字或边框颜色，150–200ms；只有明确可点击的资源 Card 允许 `translateY(-2px)` 和阴影提升。
- Press：Shell 主导航和关键工具允许 `scale(.98)` 的轻微按压反馈，120ms。
- Drawer/Dialog/Popover：200–280ms，围绕出现位置做透明度与不超过 6px 的短距离位移。
- `prefers-reduced-motion: reduce` 时所有动画和过渡必须接近零时长；`prefers-reduced-transparency: reduce` 时顶栏取消模糊并使用不透明表面。

## 三、颜色系统

默认主题只有一个强调关系：**白色是工作画布，石墨黑是主要信息和主操作**。蓝色不作为日常品牌强调色，只用于键盘焦点、链接或少数系统级选中状态；Emerald、Amber、Red 只表达状态。

### 亮色主题令牌

| 语义 | CSS 令牌 | 当前值 | 用途 |
| --- | --- | --- | --- |
| 主画布/表面 | `--console-canvas` / `--bg` | `#ffffff` | 页面、侧栏、表格、主要工作面 |
| 极弱底色 | `--console-subtle` | `#fafafa` | 次级区块和静态背景 |
| 控件底色 | `--console-control` | `#f5f5f5` | 搜索、选中导航和安静控件 |
| Hover | `--console-control-hover` | `#eeeeee` | 导航、Ghost 与列表 hover |
| 核心 Ink | `--console-ink` | `#0a0a0a` | 选择高亮、图表线与极强信息 |
| 主文字/主操作 | `--console-action` | `#171717` | 标题、正文重点、石墨主按钮 |
| 次级文字 | `--console-secondary` | `#737373` | 说明、标签和值的次层信息 |
| 弱化文字 | `--console-tertiary` | `#a3a3a3` | Placeholder、时间、低优先元数据 |
| 分隔线 | `--console-separator` | `rgb(0 0 0 / 8%)` | 普通分区、Card 和列表行 |
| 弱分隔线 | `--console-separator-soft` | `rgb(0 0 0 / 6%)` | 连续内容内部划分 |
| 焦点 | `--hig-focus` | `#2563eb` | `focus-visible` 轮廓，不作为普通 CTA |
| 成功 | `--success` | Emerald 500 / 700 + Emerald 50 | Ready、Completed、Connected |
| 警告 | `--warn` | Amber 500 / 700 + Amber 50 | Degraded、Pending、需注意 |
| 危险 | `--danger` | Red 500 / 600 + Red 50 | Failed、删除和不可逆动作 |

颜色使用规则：

- 主按钮使用 `#171717 + 白字` 胶囊；次按钮使用白底、8% 分隔线和近黑文字胶囊；Ghost 只在紧凑工具栏、侧栏或行内操作使用。
- 成功、警告、失败必须同时显示文字、图标、形状或位置，禁止只靠绿/橙/红区分。
- 页面代码不得直接新增 `#666`、`#ddd` 等随意灰度；先选语义令牌。专用图表需要额外色阶时，在图表模块内定义并说明可访问性。
- 默认产品验收以亮色主题为主；暗色主题使用同名语义令牌映射，尺寸、层级和组件结构不得变化。

## 四、字体与排版

### 字体族

- 产品 UI：通过 `--font-ui` 使用客户端平台原生 UI 字体。macOS 优先 `system-ui` / San Francisco，简体中文自然回退到 PingFang SC；Windows 优先 Segoe UI Variable / Segoe UI，简体中文回退到 Microsoft YaHei UI；Linux 使用已安装的 system UI，并以 Noto Sans CJK SC / Noto Sans SC 作为命名字体回退。
- 代码、ID、Digest、时间与等宽数字：随应用自托管的 `JetBrains Mono`，通过 `--font-mono` 使用；编辑器、终端和技术标识共享同一等宽栈。
- Console 不分发中文 UI WebFont，也不得在运行时从公网加载字体。系统字体只按客户端已安装名称引用，不复制或重新分发操作系统字体；JetBrains Mono 只打包 Regular 与 SemiBold，许可证和来源随字体资源保留。
- 跨平台一致性约束信息层级、字号、字重、行高和布局，不要求 macOS 与 Windows 的字形和字宽像素级相同。清晰度与平台原生阅读体验优先于同一字体文件强制统一。
- 数值表格、成本、Token、时间与容量使用 `font-variant-numeric: tabular-nums`，保证纵向扫描对齐。

### 字号层级

| 层级 | 字号 / 行高 | 字重 | 使用场景 |
| --- | --- | --- | --- |
| 页面标题 | 22px / 1.25 | 650–700 | 每页唯一 H1 |
| 工作台/详情标题 | 18px / 1.3 | 650 | 资源名称、详情主标题 |
| 分区标题 | 15px / 1.35 | 600–650 | 页面内一级分区 |
| 控件与正文 | 13px / 1.5 | 400–600 | Button、Input、表格主值、正文 |
| 次级说明 | 12px / 1.5–1.6 | 400–500 | 页面描述、Help、状态补充 |
| 标签与元数据 | 11px / 1.4 | 500–600 | 表头、Label、时间和弱信息 |
| 等宽微文案 | 10px / 1.35 | 400–600 | ID、Digest、Revision、运行时标识；这是生产最小字号 |

排版规则：

- 每页只能有一个 H1；页面描述最多一至两行，正文可读行长默认不超过 64–76ch。
- 中文不使用全大写；英文缩写和技术标识保持原始大小写。除极短 Eyebrow 外，不使用大面积 uppercase 与宽字距。
- 标题通过字号、字重和上下留白建立层级，不能用彩色背景、图标方盒或重复卡片标题加重。
- 表格主值单行截断并提供可恢复全文的方式；描述可换两行，不能为填满宽屏无限拉长行长。

## 五、控件规范

### 共享控件清单

| 控件 | 组件/权威 | 尺寸 | 使用规则 |
| --- | --- | --- | --- |
| Button | `components/ui/button.tsx` | 默认 36px，`sm` 32px，`xs` 28px，icon 32×32px | 默认胶囊；`default`、`outline`、`ghost`、`destructive` 四种；一个工作区最多一个 default 主操作 |
| Input | `components/ui/input.tsx` | 36px | 搜索/筛选默认胶囊，结构化表单字段可用 12px；必须有可见 Label 或 `aria-label` |
| Textarea | `components/ui/textarea.tsx` | 按内容，最小高度由业务定义 | 长文本、Prompt、说明；不套用单行控件高度 |
| Select | `components/ui/select.tsx` + Radix | 36px | 有限枚举；选项多或需要搜索时改用 Combobox |
| Combobox | `components/ui/combobox.tsx` + Radix/cmdk | 36px | 可搜索资源选择；打开后焦点进入搜索，关闭清理临时查询 |
| Radio Group | `components/ui/radio-group.tsx` + Radix | 单项至少 32px | 少量互斥且需要并列比较的选择；不能用多个独立 Toggle 伪装单选 |
| Badge | `components/ui/badge.tsx` | 内容驱动，紧凑 | 状态、作用域、版本或计数；不能充当按钮 |
| Disclosure | `components/ui/disclosure.tsx` | Summary 至少 36px | 高级、低频或次级详情；核心状态和主操作不得折叠 |
| Dialog | `components/ui/dialog.tsx` | 默认宽 520px，16px 圆角；Header 64px、Footer 60px | 确认、短表单和高影响动作；必须有焦点陷阱、Esc、焦点回收 |
| Popover | Radix 原语/产品封装 | 16px 圆角，内容自适应，距视口至少 12px | 少量相关信息或选择；复杂流程改用 Drawer/Dialog |
| Tabs | 共享详情 Tab 合同 | 36px | 同一资源同一上下文的互斥视图；导航到不同资源时使用 Link |
| ResourceActions | `components/product` | 32px 行操作 | `Lucide + 短动词`；查看→修改→状态迁移→删除，Danger 固定最后 |
| Table/List | 资源工作台组合 | 行高通常 56–76px | 首列身份、末列操作、`colgroup` 固定外侧列；内部滚动，不允许整页溢出 |
| Drawer | 产品组合层 | 桌面宽度按任务 360–560px | 长表单、Inspector 或跨页上下文；不复制 Modal 遮罩实现 |

### 控件状态

每个交互控件至少定义以下状态：Default、Hover、Focus-visible、Active、Disabled、Pending、Error；可选择控件还要定义 Selected/Open。

- `Disabled` 使用原生属性并说明原因，不只降低透明度；无权限时可以隐藏或禁用，未实现功能不能用 Disabled 伪装完成。
- `Pending` 保持按钮宽度稳定，禁止重复提交，并给出动词状态，如“创建中”“保存中”。
- `Error` 紧邻失败字段或动作展示，保留用户输入；全局 Toast 不能代替表单错误。
- `Danger` 只用于删除、撤销授权或不可逆迁移；普通失败状态不把整个页面染红。
- Link 负责导航，Button 负责动作；不得用带点击事件的 `div` 或 `<a href="#">` 模拟控件。

## 六、响应式排版与页面布局

产品设计和验收仅覆盖桌面浏览器。页面默认使用桌面布局；宽桌面变体与容器查询解决窗口、sidecar、弹窗的空间变化。目标桌面视口不得因 Shell、表格、浮层或固定宽度产生文档级横向滚动。

### Product Shell

| 区域 | 规范 |
| --- | --- |
| 顶栏 | 固定 56px，高度内放品牌、一级能力、搜索、引导与账户；不得换成多行 |
| 上下文侧栏 | 固定 228px、白底，只承载当前一级能力的最多两级导航和底部工具；选中项使用 Neutral 100，不另设深色侧栏 |
| 主工作区 | `minmax(0, 1fr)`，独立滚动，背景为白色画布 |
| 宽度合同 | `html/body/#root/ProductShell` 的 `min-width` 必须为 0；两栏 Shell 在桌面窗口内流式收缩，资源最小宽度由局部容器处理，禁止整页固定最小宽 |
| 页面水平 padding | 常规桌面 32px；窄桌面可在 20–32px 内流式收缩，使用 `--console-page-pad-x` |
| 页面垂直起始 | 常规 28px；标题、工具栏、主体共享左右基线 |

### 页面宽度

| 层级 | 宽度合同 | 典型内容 |
| --- | --- | --- |
| Product Shell 页面根 | `w-full min-w-0 max-w-none` | 所有登录后页面、标题区、工具栏、资源工作面 |
| 页面安全边距 | 桌面 20–32px；局部窄面板可收敛为 16px | 页面根的水平 padding，不得通过居中最大宽度制造额外空白带 |
| 表单内容列 | 通常 ≤ 920px | Provider、Connector、凭据与策略字段组 |
| 长正文 | 64–76ch | 帮助、说明、Markdown 与审计结论 |
| 浮层与局部对象 | 按交互语义限制 | Dialog、Popover、消息气泡、空态说明 |

所有 Product Shell 页面都必须占满扣除上下文侧栏和页面安全边距后的可用主画布。`mx-auto + max-w-*` 只能用于表单字段组、正文、浮层或其它局部可读对象，禁止放在页面根、页面标题、资源目录、数据表、设置工作面或 Observability 主面板上。宽屏增加的是可用于数据、协作分栏和工作面的空间，不得恢复 72rem、90rem 或 1440px 的整页居中上限。

### 标准页面结构

1. 页面标题区：H1、单句范围说明、右侧一个主操作；
2. 页面工具栏：筛选、搜索、数量与作用域；
3. 主要工作面：连续列表、表格、表单、编辑器或协作分栏；
4. 次级内容：属性、审计、帮助或 Inspector；
5. 状态层：Loading、Empty、Error、权限不足必须互斥且可辨识。

搜索必须按语义分层，而不是按位置重复：资源工具栏中的搜索只即时筛选当前资源集合；调用后端检索、生成答案或跨 Release 查询属于独立业务动作，放在主要资源工作面之后，并以明确提交触发。标题区不得再放一个跳转到同一查询框的“搜索”按钮；同一搜索意图只保留一个主入口。相邻 Input、图标前缀与 Button 必须消费同一 36px 高度、13px 字号和胶囊外形，并以运行时矩形确认上下边界一致。

带 leading icon 的输入必须复用共享 `input-with-prefix` 组合，不允许页面仅靠低优先级 `padding-left` 声明自行预留图标。production CSS 下的文字安全起点必须位于图标右缘之后至少 8px；空 placeholder、已有输入、Focus、Disabled 和 Pending 状态都使用同一内部轨道。验收必须读取最终计算样式和 icon/input 的实际矩形，不能用外框宽高、class 名或源码 CSS 声明代替。

### 分栏与表格

- 主从布局使用 `minmax(0, 1fr) + 320–380px` Inspector；辅助栏只显示与当前选择直接相关的信息。
- 两列表单只用于需要并行比较的短字段；普通设置默认单列。字段宽度按内容类型控制，不机械撑满页面。
- 表格必须使用语义 `<table>`；首列承载资源身份，末列承载操作。数据达到最小可读宽度后在列表容器内横向滚动。
- 空状态放在其所属工作面中，保持视觉重心靠近页面标题与工具栏；不能用大面积空白把说明漂到画布中央远处。

## 七、设计与开发验收清单

提交新页面或重构前逐项确认：

- [ ] 使用 React/Tailwind/shadcn 既有层次，没有引入平行 UI 框架或页面私有 Button/Dialog。
- [ ] 只消费语义颜色令牌；白色画布、黑色主操作和语义状态色关系正确。
- [ ] H1、分区标题、正文、Label、Meta 和 Mono 层级符合字号表。
- [ ] 控件高度、圆角、Focus、Disabled、Pending 和 Error 状态来自共享原语。
- [ ] 所有 leading-icon Input 的 icon 右缘与文字起点保留至少 8px，并在空值、输入值和 Focus 状态测量 production 几何。
- [ ] 页面根、标题、工具栏与主工作面占满 Product Shell 可用宽度；局部表单或正文的可读宽度没有反向限制整个页面。
- [ ] 标题、工具栏、表头、内容和操作列共享基线，工作面安全 inset ≥ 16px。
- [ ] 胶囊、8px、12px、16px 与 18–22px 圆角按语义使用；无无意义卡片嵌套、装饰图标、渐变、玻璃拟态或多个竞争主操作。
- [ ] 静态 Card 只使用细边框与 `card` 级轻阴影；只有可点击 Card 在 Hover 时允许约 2px 提升和 `popover` 阴影。
- [ ] 与当前 `output/ui-redesign/index.html` 的代表页面逐区对照；Demo 的 Mock/CDN/内联实现和 8–9px 微文案没有被复制为生产合同。
- [ ] Loading、Empty、Error、权限不足和真实数据状态分别验证。
- [ ] 1024–1180px 窄桌面、1440×900 与 2300px 级超宽桌面已截图检查行长、密度、首屏信息量、视觉重心和局部/整页溢出。
- [ ] 组件测试、TypeScript、production build 与浏览器验证均有证据；fixture 证据未被表述为认证业务 E2E。

## 八、详细规范与页面合同

### Apple HIG 的 Web Console 转译

本产品不复制 macOS 控件皮肤，而是采用 Apple Human Interface Guidelines 的稳定原则，并把它们转成可测试的 Web 工作区合同：

- [Design principles](https://developer.apple.com/design/human-interface-guidelines/design-principles) 的 Purpose、Agency、Flexibility、Simplicity、Craft 与 Delight 转译为“一个主任务、状态可信、动作可撤销、复杂度渐进披露”。
- [Layout](https://developer.apple.com/design/human-interface-guidelines/layout) 要求界面适配不同窗口和上下文；Console 将它转译为共享 Shell、连续主画布、安全 inset、局部滚动和桌面布局，不为任一桌面宽度固定整页最小宽。
- [Sidebars](https://developer.apple.com/design/human-interface-guidelines/sidebars) 把侧栏定义为前导导航并建议保持宽而平的层级；Console 侧栏只承载当前能力上下文，最多两级，窄屏改为可关闭 Drawer。
- [Toolbars](https://developer.apple.com/design/human-interface-guidelines/toolbars) 强调标题、导航与动作的明确选择且避免拥挤；Console 顶栏只保留一级能力、全局搜索和账户入口，页面工具栏只保留搜索、筛选、数量与一个主操作。
- [Color](https://developer.apple.com/design/human-interface-guidelines/color) 要求颜色克制、一致且不重复表达不同含义；默认主题采用白色画布、黑色强调、灰色导航/分隔，语义色只用于状态且必须同时有文本或结构信息。
- [Accessibility](https://developer.apple.com/design/human-interface-guidelines/accessibility) 与 [Motion](https://developer.apple.com/design/human-interface-guidelines/motion) 转译为跳到主内容、原生语义、可见焦点、键盘可操作、非纯色状态反馈、移动触控目标，以及 `prefers-reduced-motion` / `prefers-reduced-transparency` 回退。

实现继续使用 React 组织业务状态和可访问结构，Tailwind CSS v4 统一承担主题、布局、状态和响应式样式，shadcn/Radix 提供交互原语。既有 `apple-hig-layout.css` 仅是待迁移存量，不再承担新增共享组合；相关 Shell、资源工作面、管理报表与 Chat 快捷入口在触达时迁入共享 React/CVA 组件。

### 1. 产品气质与信息优先级

- Console 必须表现为安静、准确、可持续扫描的工程工作台，不使用渐变、玻璃拟态、无语义大图标、泛化 AI 图腾或无差别卡片墙制造“智能感”。
- 一屏只突出一个主任务。页面首先回答用户此刻需要判断或执行什么，再呈现状态、证据和操作；背景介绍、重复标题和无决策价值的说明必须删除或进入帮助层。
- 内容按业务类型聚集：身份与状态、主要工作内容、证据、操作、审计信息分别成组。层级优先由顺序、对齐、字号、留白和分隔线表达，不以边框数量表达。
- Lucide 图标只用于动作、资源类型、运行状态和 Empty State 的轻量定位；图标不能代替可见动作名称，也不能成为标题旁无信息价值的装饰方盒。

### 2. 页面骨架与空间

- Product Shell 与其下所有页面根都必须撑满可用工作区。页面标题、工具栏、资源目录、列表、报表和配置工作面不得设置整页最大宽度；短表单、空态说明和长正文通过内部内容列保持可读宽度，不能把局部约束上移到页面根。
- 页面只允许一个主要工作区域，但该区域可以按 Demo 组合多个同级资源 Card、统计摘要或容量面板。页面身份区属于应用 chrome；同一工作流内部优先使用连续分区，禁止 `页面卡片 → Tab 卡片 → 内容卡片 → 字段卡片` 嵌套。
- 带边界工作面内的文字、图标、控件和操作必须保留安全 inset：桌面至少 16px，窄屏至少 12px。分隔线可以延伸至边界，内容不能贴边。
- 页面外侧留白使用 Tailwind spacing，形成 20–32px 的稳定安全边距；标题、工具栏、表头、数据行和详情分区必须共享左右基线，禁止以居中最大宽度或随机 margin 修补错位。桌面窄容器变化属于同一实现和同一验收任务。
- 左右布局只在两侧内容存在协作关系时使用，例如 DAG 与 Inspector、文件目录与预览、Trace 与 Span detail。辅助区必须有明确职责和稳定宽度；窄屏按主任务优先级退化为单列。

### 3. shadcn 组件与尺寸

`components/ui` 是无业务语义原语层，`components/product` 是跨页面产品组合层，页面只负责编排业务数据、权限和路由。新增交互必须先复用或补齐 shadcn 源码组件，禁止页面直接复制 Button、Select、Tabs、Dialog、Disclosure、Empty State 或资源操作样式。

| 使用场景 | 规范值 |
| --- | --- |
| 普通 Button / 搜索 Input / 筛选 Select | 36px 高，胶囊外形，13px 正文 |
| 结构化表单 Input / Select | 36–40px 高，12px 圆角，12–13px 正文 |
| 表格行操作 / Shell 工具 | 32px 高 |
| Icon Button | 32×32px；高关注表单动作可使用 36×36px |
| 详情 Tabs | 36px 高 |
| 资源工具栏 | 56px 高 |
| Drawer / Dialog 标题栏与底栏 | 64px / 60px |
| Label | 12px、600 weight |
| 紧凑控件内部间距 | 4px 倍数，组合间距 6px |

同一行控件必须按视觉底边或中心线对齐，Select、Badge、Button 不能因内部 padding 形成不同高度。页面 CSS 可以决定宽度和排列，但不得覆盖共享控件的高度、圆角、字号、Focus、Disabled 和 Pending 状态。

### 4. 资源列表与操作列

- Task、Flow、Stage、Marketplace、Knowledge、Connectors、Agent Runtime、Organization 和成员目录共享页面身份、紧凑工具栏、数量/筛选、主操作和状态层；资源主体按任务选择语义表格、连续列表或同级 Card Grid。高密度比较优先表格，目录/连接优先列表，发现、模板、知识包和拥有独立安装/运行状态的资源可以使用 Card。
- 结构化比较数据使用语义表格或等价可访问结构。首列固定承载资源身份，末列固定承载操作，中间列按内容最小宽度弹性分配；HTML table 必须使用 `colgroup` 约束固定列，不能只在 `th/td` 写宽度。
- 末列必须复用 `ResourceActions` 的无边框 `Lucide 图标 + 短动词` 语言。顺序为查看、修改/重建、状态迁移、删除；危险操作固定在最后。动作可以因权限禁用或省略，但不能出现页面私有的方形按钮、纯图标或不同字号。
- 列表内容达到最小可读宽度后，使用列表容器内滚动；禁止整页横向溢出、继续缩小字号或隐藏关键操作。
- Loading、Empty、Error、权限不足必须区分。空状态只保留一句与当前筛选相关的说明和一个必要动作；不使用顶部图标、重复“还没有某资源”标题、快捷键说明和大段教育文案堆叠。

### 5. 表单、设置与连接器

- 普通配置使用单一表单平面，按 Provider、凭据、策略、回调等真实问题分区；区块之间使用标题、说明和分隔线，不为每组字段增加卡片。
- 表单画布可以全宽，字段不能机械全宽。枚举和短标识约 240px，名称和凭据约 320px，较长标识约 560px，URL 等长值最大约 720px；整条配置流通常不超过 920px，并从内容左侧自然开始。
- Label、控件、Help、Error 和 Action 必须形成稳定垂直节奏；帮助文字紧邻所解释的字段。复合字段只有确实需要并行比较时才同排，窄屏必须变为单列。
- 同类 Connector 是可增删的资源集合，使用分组行或列表，行首显示类型图标、名称和状态，行末进入配置 Dialog/Drawer；模型凭据、Git 服务和企业内容连接器遵循同一模式。
- Settings 只承载平台和唯一 Organization 的全局配置。部署已经唯一确定 Organization，页面不得提供 Organization 创建器、选择器或切换器；Provider、Secret 与策略编辑直接作用于该组织，并继续由 Control Plane 鉴权。
- 同一组织资源的身份登录与内容授权不得拆成两个平级 Settings 入口；企业连接器使用一个入口，内部用可访问 Tab 切换 Lark、飞书、Slack 等独立 Provider。Tab 必须映射独立后端资源身份，不能只作为共享配置的视觉别名。

### 6. 详情页与 Stage 信息层级

- 详情页默认顺序是结论/当前状态 → 核心产物或工作内容 → 可核验证据 → 次级执行细节。重复元数据折叠到属性区或 Inspector，不在主内容连续铺卡片。
- Task 的 Stage 详情必须突出本 Stage 真实产出的 Artifacts；Attempt、Rework、开始时间、耗时和 Runner 入口属于外层执行队列。Stage 重跑也是队列行级动作，不放入 Stage 内容概览。执行队列只允许进入已有执行上下文的 Stage：`pending` 行的概览与 Agent Runner 使用原生 disabled 并显示禁用态，running/completed/failed/superseded 仍可查看；不能按展示序号推断未来 Stage，以免破坏并行 DAG。
- Frozen revision 与 Contract files 共用只读文件浏览合同：列表以完整相对路径在 Console 合成可折叠目录树，同级目录优先并自然排序，默认展开顶层目录与当前文件祖先；筛选必须保留命中文件的祖先链，清空后恢复用户原有展开状态。文本使用本地按需加载的 Monaco Editor，按文件名优先、Media Type 兜底选择语法高亮，并明确展示“只读”；不得引入保存或写回 Sandbox 的假编辑语义。首次读取继续遵守 64 KiB 分块合同，大文件由用户显式继续读取；二进制文件不送入编辑器，只提供原始下载。
- 文件浏览器全屏使用浏览器 Fullscreen API 扩展同一工作面，目录、文件元数据、摘要、下载与继续读取必须一起保留；Esc 退出后状态同步，API 不可用或调用失败时就地提示。窄屏把目录与预览重排为上下协作区，不另建 Modal 或复制一套查看器。
- Stage 发布详情使用连续只读表单：标题栏内 Version 与 Published/Draft 状态统一 36px 并对齐；Definition 与 Versions 只用 Tab 分隔。Definition 默认呈现 Stage、Model、Unit gate、Timeout、Skills、MCP 和主 Agent 指令，仅 Subagent 委派等低频内容使用 Disclosure。
- Agent 与 Trace 页面先给出可扫描摘要，再提供完整详情入口。运行时属性、能力、调用统计和 Trace ID 必须按语义分组，不能把不相关字段平铺成一列或多张孤立卡片。

### 7. 交互、主题与可访问性

- 可逆导航直接执行；发布、重跑、删除等高影响动作使用明确确认。Dialog 必须支持焦点陷阱、Escape、遮罩策略、失败就地反馈和关闭后的焦点回收。
- pointer-down 可以使用轻微按压反馈；普通控件 Hover 不做缩放和位移，明确可点击的资源 Card 允许约 2px 提升。颜色状态变化控制在 150–200ms，页面与浮层进入控制在 200–280ms，并尊重 `prefers-reduced-motion`、`prefers-reduced-transparency` 和 `prefers-contrast`。
- 所有操作使用原生 Link/Button 语义，键盘焦点可见；状态不能只靠颜色表达。Disabled、Pending、Error 和 Danger 必须同时具备可理解的文字或结构信息。
- 发布、删除等资源生命周期确认必须复用共享 `Dialog` 与 `Button`，页面不得复制遮罩、弹层表面、关闭按钮或 footer 主次动作。资源行的启用与禁用动作必须消费 `--fg`、`--muted` 等语义令牌，禁止用只适配亮色的固定灰度覆盖主题状态。
- 亮暗主题只切换语义令牌，不改变尺寸与结构。验收必须深入列表、表单、只读/禁用态、Dialog/Drawer、DAG、Inspector、代码和空状态，不能只检查 Shell。

### 8. 合入前验收合同

- 静态：共享组件合同、类型检查、生产构建、相关页面测试与 Context-KG lint 全部通过。
- 浏览器：所有前端改动至少覆盖 1024px、1440px 与 1920px 桌面；内容轨道或全画布布局还要抽查 2300px 级超宽视口。各视口都检查真实点击/键盘路径、焦点回收、Loading/Empty/Error、`documentElement.scrollWidth === clientWidth`、局部容器溢出，以及 Console error/warning；任一档缺失只能明确记为未验证。
- 视觉：检查同排控件高度与基线、leading icon 与 placeholder/输入值的内部安全距离、内容安全 inset、列表首尾列、Operation 语言、卡片层数和主任务层级。仅靠单元测试或构建不能宣称视觉验收完成。
- Inset 必须以运行时矩形验收：桌面量取工作面内首尾可见控件与边框至少 16px，窄屏至少 12px；只检查 CSS 声明、容器 padding 或根节点无溢出不能证明级联后的实际安全距离。
- 证据边界：受控 RPC Fixture 只证明前端结构与交互；真实权限、数据和外部连接器行为必须由控制面测试或认证后的业务 E2E 证明。
- 规范门禁：现有页面实现不能覆盖本规范。资源索引必须通过共享产品组件和枚举整个页面家族的静态契约约束中文产品文案、显式 `colgroup` 列轨道、紧凑 Empty/Loading/Error 以及单一必要动作；禁止用“与旧页面一致”解释规范违例。

## 历史附录（非规范）

本节及其后的 V2–V6、页面家族、Operation 旧基线和迁移说明只保留决策背景，不参与新增页面或代码评审。凡圆角、阴影、颜色、动效、字号、Shell 或资源呈现与上方“现行规范”冲突，均以上方为准。

## V6 已吸收的信息布局命题：连续工作面与稳定外侧列

V6 把“使用可用空间”从盲目拉满升级为信息结构合同。Shell 始终流式，普通内容页在稳定桌面轨道内只为实际工作面保留一层外边界；属于同一工作流的标题、属性、状态、说明和操作用分区标题、对齐、留白与分隔线组织，不再各自包进卡片。卡片只用于可独立点击、具有独立状态或真实浮层层级的对象。Marketplace 使用资源行替代六列卡片墙，Connectors 使用按类型分组的单列连接行，Settings 使用分类导航加单一编辑平面，Memory 与 Observability 的统计项使用连续条带而不是多张指标卡。

所有带边界的表面消费统一安全距离：工作面与表格单元格桌面水平 inset 为 16px，窄屏为 12px；工具栏、设置编辑器、详情分区和 Inspector 不能让文字、图标或控件直接贴边。页面身份区属于应用 chrome，只保留底部分隔线，不再渲染成另一张卡片。

结构化列表使用显式 `colgroup` 建立“稳定外侧列、弹性中间列”：首列固定承载资源身份，末列固定承载操作，中间列平均或按业务最小宽度吸收剩余空间。Task 为 104px 状态列与 220px 操作列，Flow 为 176px ID 与 268px 操作列，Stage 为 320px 标识与 104px 操作列，Runtime 为弹性标识列与 104px 操作列，成员为 300px 身份与 112px 操作列。达到最小可读宽度后只允许列表容器内部滚动或移动端语义重排，禁止整页溢出；固定列宽不能只写在 `th/td` 上，必须由 `colgroup` 约束，避免 table auto 算法在宽屏重新拉伸。

Product Shell 当前按能力视角分区：顶部是 Member 的 Chat、开发机、AI Workflow、Serverless、Knowledge、Marketplace、Connectors，以及按权限增加的 Team/Platform；左栏只呈现当前能力上下文。`LOCAL` 只是构建环境标签，不能冒充 Provider 或实例健康；运行环境、Provider 与 Sandbox 状态在 Platform 对应页面呈现。完整入口见 [SkyMythos 角色化 Console 能力地图](/business/role-aware-console-capability-map.md)。

## V5 历史页面命题：全路由统一与单一主任务

V5 曾把统一范围从资源索引扩大到 `app.tsx` 的全部可达页面；其中“所有页面统一撑满”已重新成为现行宽度合同，而“统一 6–7px 圆角”仍已被分级圆角合同取代。本段只记录迁移背景，宽度以上方“页面宽度”为准。

全宽不是把内容横向拉散。详情页面按任务关系建立主区与上下文侧栏：Task 使用 Session 与 Stage Inspector，Flow 使用 DAG/YAML 与 Contract/Lifecycle，Stage 使用主 Agent 合同与能力/委派，Knowledge 使用目录、正文与 Revision，Skill 使用 Release 证据与 Git 来源，Observability 使用 Trace 与 Span detail，Settings 使用分类导航与配置面板。窄屏按主任务优先顺序退化为单列；长文和代码仍保持局部可读行宽。

控件密度只有一套尺寸层级：表单 Button/Input/Select 为 36px，表格行操作和 Shell 工具为 32px，详情 Tabs 为 36px，资源工具栏为 56px，弹层标题栏/底栏为 64px/60px。Textarea、语义列表行、Trace 行和工作区不套用按钮高度；它们按内容或领域数据保持独立高度。新增交互必须直接使用 `components/ui` 和 Tailwind/CVA variant；触达历史裸控件时必须移除对应手写桥接样式，页面不得重新定义共享控件高度、圆角或焦点状态。

历史上的 `console-standard.css` 曾承担页面结构和控件迁移桥；该职责现已迁入 `components/ui`、`components/product` 与 Tailwind CSS v4 utilities/CVA，并在全量迁移中删除。后续不得恢复该文件、同类兼容层或页面私有替代品。

一屏只突出一个主任务。Flow 详情默认展示可视 DAG 与选中节点合同，YAML 进入次级 Tab；Stage 发布详情默认展示版本、模型、能力计数、Gate、Timeout 和主 Agent 指令，能力明细与 Subagent 委派通过 Disclosure 按需展开。列表页直接进入工具栏与资源主体，不为统一形式重复 PageHeader、说明卡或统计卡。

Stage 发布详情使用连续的只读表单，而不是把 Definition、Versions、发布快照与字段矩阵逐层包装。Version Select 和 Published/Draft 状态在标题栏中按控件底边对齐，统一为 36px；Definition 与 Versions 只由一条 Tab 分隔线区分视图。默认 Definition 依次呈现 Stage、Model、Unit gate、Timeout、Skills、MCP 和主 Agent 指令，字段采用标签在上、值在下的表单语义；发布说明作为普通键值行，只有 Subagent 委派保留 Disclosure。历史版本仍是列表，因为它表达的是可选择的资源集合。

Apple Design 在此只提供交互原则，不提供消费级视觉皮肤：导航与返回保持空间一致；常用内容先显示、高级内容按需展开；pointer-down 立即反馈；焦点可见；主题与视图状态稳定。`prefers-reduced-motion` 禁用位移和缩放，`prefers-reduced-transparency` 使用实色表面，`prefers-contrast` 提高关键边界。暗色验收必须深入 DAG、节点、Inspector、代码与弹层内部，不能只验收 Shell。

## V4 历史交互命题：统一资源工作台与渐进披露

V4 将 Tasks 已验证的资源工作台语言扩展到 Flows、Stage Library、Knowledge、Marketplace、Connectors 和 Workspace Members。统一的是骨架与行为，不是业务列：顶部只承载搜索、筛选/数量和主操作，主体直接进入表格、行列表或紧凑目录；不同资源继续保留自身字段合同。页面不再为维持形式而叠加 eyebrow、大标题、描述、注册表说明和分区标题。

`resource-workbench.css` 是资源索引与详情渐进披露的共享布局层，在基础 shadcn 组件层之后加载。`resource-list-workspace / toolbar / surface / toolbar-actions / count` 约束边界、基线、行反馈、焦点与窄屏重排；页面不能复制这一组样式。Task/Flow/Stage/Member 等结构数据使用语义表格，Knowledge 使用同节奏的资源行，Marketplace/Connectors 使用同节奏的扁平目录，不能为了“统一”破坏资源字段或发现方式。

Task Stage 详情采用结果优先顺序：执行结论 → 真实 Artifact → 完成 Summary → 按需执行细节。默认页先回答“做完了什么、产出了什么、有哪些链接、能否核验”；冻结的 `result.md` 必须直接完整渲染为 Markdown，不能再先截取首句并把其余正文藏在“原始 result.md”折叠项中。Summary 的文件路径用于说明，实际读取继续进入 Artifact 文件浏览器；外部链接由安全 Markdown Renderer 提供可点击交互。输入输出合同、Task Context、代码快照通过共享 `Disclosure` 渐进披露，Agent、Trace 与 Workspace 保留为稳定的二级视图。Stage 重跑和 Agent Runner 属于外层执行队列动作，不回流到详情内容。

交互遵循直接反馈与空间一致性：按下态立即反馈，进入与退出沿相同路径，焦点从触发源进入并回到触发源。普通悬浮不做装饰性缩放；只有 pointer-down 的轻微 `scale(.985)` 表达按压，持续反馈使用 120–160ms 的背景/边框变化。所有位移、旋转和缩放都必须在 `prefers-reduced-motion` 下退化为透明度或颜色反馈；半透明表面在 `prefers-reduced-transparency` 下回退为实色。

## V3 历史视觉命题：基础设施任务工作台

V3 曾先在旧 Product Shell、Tasks 与 Create Task 落地；其深色侧栏、两层顶栏、蓝色强调与移动验收要求均已被文档顶部的白色/黑色角色化桌面规范取代。本节只保留迁移历史，不能作为实现依据。

### Shell 与页面骨架

- 桌面使用 208px 固定深色侧栏和两层顶栏；第一层承载折叠入口、Workspace/环境上下文、语言、主题与账户操作，第二层以底部蓝线标记当前资源。
- `Tasks` 内容区随可用宽度展开，不使用人为 `max-width` 居中。标题、工具栏、表头和数据行共享同一左右基线。
- 页面只有一个主要数据表面。状态筛选进入工具栏且不显示冗余零计数，不再独立铺设 KPI 卡片或统计条；空状态位于数据区域上部居中，并直接提供创建动作和完整快捷键提示。
- 创建入口在当前 Tasks 上下文内打开右侧抽屉，桌面宽度上限 720px，移动端占满视口；`/tasks/new` 保留为可刷新和可分享的深链。

### 语义令牌与主题

亮暗主题只切换语义令牌，组件不得自行维护两套硬编码色值。核心令牌包括 `--canvas`、`--surface`、`--surface-raised`、`--fg`、`--muted`、`--border`、`--border-soft`、`--accent`、`--accent-soft`、`--danger` 与 `--focus-ring`。截图基准的暗色模式使用蓝黑外壳、近黑数据面、低对比边界和单一钴蓝主操作；运行状态使用冷蓝，失败使用红色，状态仍必须同时提供文本或结构差异。

主题首次进入跟随 `prefers-color-scheme`，用户手动选择后写入 `fusion-theme` 并覆盖系统值；语言写入 `fusion-language`，切换时同步更新 `<html lang>` 与页面标题。两项偏好均不依赖服务端账号状态。

旧页面向语义令牌迁移期间，允许使用一个由 `main.tsx` 最后加载的 `dark-mode.css` 兼容层，集中覆盖旧的亮色硬编码；它是迁移边界，不是第二套主题。兼容层只引用 `--surface-subtle`、`--surface-hover`、`--surface-selected`、`--control`、`--code-surface`、软状态与阴影等语义令牌，并按页面族组织。新增或重构组件必须直接在原样式中消费令牌，不得继续向兼容层添加页面私有色值。

暗色验收不能只看 Shell：至少覆盖资源列表、详情、编辑表单、只读/禁用态、空状态、Drawer/Dialog、代码表面和状态徽标；浏览器检查同时确认主题按钮持久化、高亮度残留、低对比文字、视口溢出与 Console 状态。

### Tasks 信息与交互合同

- 固定列为 Status、Task、Flow、Current Stage、Progress、Repository、Updated、Actions；进度即使为零也显示明确的 `0%`。
- 搜索、状态筛选与创建动作位于同一工具栏。空状态提供主动作，`N` 是创建快捷键；输入框或抽屉内不得误触发该快捷键。
- Create Task 使用单页表单，依次呈现任务诉求、任务与仓库、Flow 及其必要参数；不显示步骤导航。“任务诉求”多行文本是首要输入，知识库、Markdown、Git Issue 与已启用的企业文档连接器是可选补充；直接诉求或至少一项资料满足其一即可继续。直接诉求必须作为内联 PRD 进入服务端冻结的 `documents[]`，刷新与从既有 Task 重建时均可恢复，不能只保存在浏览器本地或用任务名称代替。资料通过独立 Dialog 添加多个条目，知识库直接搜索多选，文件或链接按类别填写；确认后以紧凑行列表展示，并可同时冻结多个 `documents[]` 与 `workItems[]`。校验失败时焦点进入首个错误字段；成功后关闭抽屉、刷新列表并显示短时 Toast。
- 抽屉使用 `role=dialog`、`aria-modal=true`、关联标题、焦点陷阱、Escape/遮罩关闭及焦点回收；上传触发器同时支持 Enter 和 Space。

### 历史响应式合同

- `<= 920px` 切换为单层移动顶栏并移除固定侧栏；页面和根节点必须允许缩至视口宽度，禁止遗留全局 `min-width` 造成横向溢出。
- 工具栏在窄屏重排，筛选项等分且标签不互相覆盖；创建抽屉占满视口。
- 任务表在移动端转换为按字段标签展示的键值行，而不是缩小字体、隐藏业务字段或要求整页横向滚动。
- 适配验收至少覆盖 1440px、900px 和 390px，并同时核对 `documentElement.scrollWidth === clientWidth`、抽屉宽度、键盘焦点和 Console error。

## V2 前代视觉命题：工业化工程工作台

SkyMythos 不采用通用 SaaS Dashboard 或“AI 产品”视觉模板。产品气质定义为工业化工程工作台：准确、安静、可持续阅读，强调 Task、执行状态、证据和代码，而不是用卡片、渐变、装饰图标或概念文案展示“智能感”。

### 去模板化原则

- 不再让所有页面复用同一个“全大写 eyebrow + 大标题 + 描述 + 右侧黑色 CTA”骨架。标题区必须服务于页面任务，而不是维持形式统一。
- 不用白色圆角卡片包裹每个信息区块。优先使用页面分区、对齐、留白、分隔线和表格行；只有独立选择对象、浮层或确有层级的内容才使用容器。
- Lucide 只表达动作、资源类型和运行状态，不做段落装饰。删除 Brain、Sparkles 等泛化 AI 图腾、无语义图标方盒和重复状态图标。
- 默认使用中文产品语言；`Task`、`Flow`、`Stage`、`Trace`、`Skill`、`MCP`、`Revision` 等已成为领域词的术语可以保留，但不再堆叠 `Personal context`、`Recently maintained` 一类英文设计标签。
- 一屏只保留一个视觉主任务。次要说明进入帮助、Inspector、展开区或空状态，不用多张说明卡同时争夺注意力。

### 品牌与色彩

SkyMythos 使用石墨中性色作为界面主线，不使用高饱和品牌色支撑普通层级。深石墨用于主操作、链接和选中导航；可访问性焦点环保留独立蓝色，不与品牌或运行状态混用。警告与危险继续使用克制琥珀和红棕。

品牌标志使用标准写法 `SkyMythos`。图形以 8px 网格、45° 切角和直角路径构造 `S` 系统字形，中部负空间像从输入到交付的数据路径，右上空心方格作为固定状态/坐标节点；字标使用 IBM Plex Mono，避免流线曲线和常规星芒形成消费品牌或通用 AI 符号。标志保持近黑 `#171717`、透明背景和深色反相，分别提供 mark、lockup、favicon 和透明 PNG；侧边栏不再使用旧方框压缩图形。正式商用仍以目标市场、类别、文字与图形近似的专业 clearance 为前置条件。

建议语义令牌：

```css
--canvas: #f4f4f1;
--surface: #fbfbf9;
--surface-raised: #ffffff;
--ink: #1d1e1c;
--ink-secondary: #5f625e;
--ink-muted: #7b7e79;
--line: #d9dbd6;
--line-strong: #b9bcb6;
--accent: #343a36;
--accent-soft: #e4e7e3;
--warning: #93671d;
--danger: #a64b45;
--focus-ring: #3156c7;
```

### 字体与密度

- UI 字体使用 `--font-ui` 的平台系统字体栈：macOS 使用系统 UI / PingFang SC，Windows 使用 Segoe UI Variable / Microsoft YaHei UI，Linux 使用本机 system UI / Noto CJK 回退；不随应用打包中文 WebFont，也不得从公网运行时加载字体。代码、ID、版本和数字继续使用随应用打包的 `JetBrains Mono` 与 `--font-mono`。
- 正文、表单值和主要表格内容以 14px 为基线；按钮、辅助字段和 Inspector 内容为 12–13px；真正次要的时间、ID 和表头最低 11px。禁止新增 7–10px 文本。
- 页面标题 22–26px，工作区标题 16–20px，区块标题 14–16px。层级依靠字号、字重与间距，不依靠全大写和过宽字距。
- 资源列表的紧凑来自字段选择、稳定列宽和渐进披露，不来自缩小字体。

### 形状、边界与动效

- 页面主分区和数据表默认不使用圆角；普通控件使用 4px，Popover/Dropdown 使用 6px，Dialog 使用 8px。胶囊只允许用于极短且可枚举的状态。
- 普通内容不使用阴影。阴影仅表达 Popover、Dropdown、Dialog 等真实 Z 轴层级。
- hover、focus 和状态切换使用 120–160ms 的背景、边框或透明度变化；禁止装饰性漂浮、缩放和持续发光。

## 页面家族

### 资源索引

适用于 Tasks、Flows、Stage Library、Marketplace、Connectors。页面由紧凑标题行、工具栏和资源主体组成。Tasks 等强结构数据使用表格；Marketplace 保留可快速扫读的能力目录，但卡面改为扁平目录单元，不叠加阴影、图标方盒和重复说明。

资源索引使用单一 `ResourceListWorkspace` 语法：筛选、搜索、数量与刷新等列表操作进入同一条 56px 工具栏，数据区紧接其后。状态筛选统一使用紧凑 shadcn 分段原语，普通选中态只使用中性 `surface-selected`，不得出现页面私有品牌蓝色填充。侧栏已能唯一定位页面时，工具型列表可以省略重复的 PageHeader；页面标题只在缺少导航上下文或需要呈现关键对象身份时保留。

### 执行工作台

适用于 Task Detail、Observability、Flow Detail 和 Knowledge Project。工作台使用固定上下文栏与稳定分栏，标题融入上下文栏，不重复大型 PageHeader。中央主任务始终占据最大面积；属性、证据和操作进入 Inspector 或次级面板。

### 管理与设置

适用于 Git Services、LLM Gateway、Credentials、Sandbox Runtime 与 Personal Memory。使用左侧分区导航或单列设置组、明确 label/help/value/action 对齐，不使用指标卡片墙。保存、轮换、暂停和删除在对应设置行附近完成。

LLM Gateway 编辑器把 Gateway 连接信息与 Model 目录分成两个层级：Gateway 只显示稳定 ID、名称和默认 Base URL；协议只能与 Logical Name、Provider ID、Model ID 一起在对应 Model 编辑单元内选择，不得再提供 Gateway 级协议复选项。多个 Model 使用扁平、有编号的编辑单元保持扫读关系；Model Base URL override 明确标注为可选并说明继承默认地址，Token 成本与缓存单价收进默认折叠的渐进披露区，避免遮蔽模型配置主路径。

### 编辑器

适用于 Stage Draft、Skill Workspace、Markdown/YAML 编辑。编辑器保持接近开发工具的平直表面、稳定工具栏和清晰的文件/正文/检查区，不把编辑器放进另一张装饰卡片，也不连续嵌套边框容器。

## 基础视觉语言

### 色彩

- 页面工作面使用白色与冷灰层级，边界优先使用 `var(--line)` 和 `var(--line-soft)`。
- 主文字使用近黑和深灰，辅助文字降低明度但必须保持可读；不能用 7-9px 浅灰字制造虚假密度。
- 运行、链接和焦点可使用低饱和冷蓝；Draft/Rework 使用低饱和琥珀；失败和破坏性操作使用克制红色。
- 状态不能只靠颜色表达，必须同时具备文字、图标、边框或结构差异。

### 字体与数字

- 工作台正文和主要操作以 12-14px 为基线；表格动作固定 12px、600 weight，表头使用不低于 11px 的 sentence case 辅助层级。
- Task ID、版本、Revision、Commit 和时间等机器标识使用等宽字体与 tabular numbers。
- 主要标题通过字号、字重和间距建立层级，不混用装饰字体。

### 间距与形状

- 紧凑控件以 4px 或其倍数组织内部间距；页面区块采用更大的稳定节奏，不通过随机 margin 修补布局。
- 表格行高保持 68-76px，允许主值与一行辅助元数据；超过两层的信息进入详情页。
- 紧凑动作和输入圆角为 4px，Popover/Dropdown 为 6px，Dialog 为 8px；页面主分区和数据表默认无圆角。胶囊形只用于短状态，不用于普通动作。
- 阴影只用于 Modal 等真实浮层；表格、设置区和普通分组优先使用边框与留白。

## 页面与资源列表

- 页面从资源索引、执行工作台、管理设置和编辑器四个家族中选择骨架；同一家族保持标题、工具栏和主操作位置稳定，不再让所有页面强制共享 `PageHeader -> Summary -> Content`。
- 资源主标识和名称都可以进入同一个详情；Operation 仍保留明确“查看”，不能用整行点击或无文案图标替代。
- 表格列先满足字段契约，再分配宽度。主字段允许 ellipsis，审计字段保持稳定，不把多个业务字段塞进一个视觉单元。
- 表格达到最小可读宽度后使用容器横向滚动，不继续压缩字号、图标或动作标签。
- Loading、Empty、Error 和权限不足必须有独立状态；不能用空白表格代表所有非成功结果。

## Operation 组件契约

所有资源列表必须使用 `ResourceActions`、`ResourceActionLink` 和 `ResourceActionButton`。这里的“资源列表”按产品语义判定，不按 HTML `<table>` 判定：Capability 目录、Knowledge Project/最近更新、Connector 分组行、待处理邀请等 Grid、Link 或 Button 结构同样受约束。页面只能决定动作集合、路由、权限和业务可用性，不能重新定义动作外观。

凡是表格最后一列或资源行末端承担资源操作，都使用同一套无边框 `Lucide 图标 + 短动词` 语言；操作数量和列宽可以随资源不同，但图标尺寸、文字层级、间距、焦点、危险色和禁用态不得出现页面私有变体。整行可以进入详情时，末端仍提供明确的“查看”；整行存在弹窗配置时，只允许末端动作打开弹窗，避免行点击与按钮点击冲突。仅展示数据、没有资源操作的事实表不为了形式统一而新增空操作列，也不能伪造尚不存在的详情入口。

### 排序与语义

1. 稳定读取动作在最前，例如“查看”。
2. 修改或重新执行动作居中，例如“编辑”“重建”。
3. 状态迁移动作随后，例如“发布”。
4. 破坏性动作固定在最末，例如“删除”。

PR/MR、下载地址和外部证据属于资源元数据，不混入生命周期 Operation；只有动作本身才进入操作列。

### 尺寸与排版

- 容器左对齐，动作间距 3px，不换行。
- 每个动作最小高度 30px，水平 padding 7px，图标与文字间距 5px。
- 操作图标统一使用项目既有 Lucide 家族，视觉尺寸 14px，stroke width 1.8；不能混用 Emoji、手绘 SVG 或不同图标家族，也不能用图标方盒装饰普通标题和说明。
- 可见标签使用短动词，保持单行；`aria-label` 补充具体资源名称，例如“删除 Feature Delivery”。

### 交互状态

- Default：透明背景、中灰文字；hover 使用浅灰背景与更深文字。
- Primary：只用于发布等明确状态推进，保持中性色，不抢占页面主 CTA。
- Danger：红棕文字；hover 使用低饱和浅红背景。Danger 永远位于动作组末尾。
- Disabled：降低文字对比度，使用 `not-allowed`，hover 不改变背景；禁用原因应能由相邻状态或辅助说明理解。
- Pending：业务请求期间禁止重复提交，并在确认对话框中显示进行中文案；不能只依赖旋转图标。
- Focus：`:focus-visible` 使用 2px 高对比轮廓与 2px offset，键盘焦点不能被 hover 样式覆盖。

如果表格行本身可点击，Operation 的 Link/Button 必须阻止事件冒泡，避免用户执行删除或重建时同时进入详情。

## shadcn 交互组件边界

Fusion 使用“shadcn 源码组件进入仓库”的组件模式，不直接依赖一套运行时主题框架。页面新增交互前必须先检查 shadcn 是否已有对应组件；缺失时补齐对应 Radix primitive 与 `components/ui` 源码，不得退回会暴露操作系统皮肤的原生控件，也不得为单个页面引入第二套设计系统。

shadcn 适合作为企业内部工具的组件代码分发方式，也是 SkyMythos 当前唯一的交互组件语言。Radix 负责复杂控件的键盘导航、焦点管理和 WAI-ARIA 行为；仓库内 shadcn 源码负责原生、克制的视觉状态，SkyMythos 只统一语义色和工程工作台密度，不引入另一套运行时 UI 框架。禁止直接复制 shadcn Dashboard Blocks 和示例页面到产品中。

### 紧凑组件基线

`ui-system.css` 在旧样式与暗色兼容层之后加载，是基础组件尺寸和状态的唯一权威。页面 CSS 可以决定栅格、宽度和排列，但不能重写共享控件的高度、圆角、字号、Focus 或 Disabled 状态。

| 组件属性 | 统一值 |
| --- | --- |
| 普通 Input / Select / Button | 36px 高 |
| Small Button / Select item | 32px 高 |
| Icon Button | 36×36px |
| 普通控件圆角 | 6px |
| Select item 圆角 | 4px |
| 控件正文 | 13px |
| 标签正文 | 12px / 600 |
| 控件内水平 padding | 10px |
| 复合控件间距 | 6px |

Button 使用 `default / outline / ghost / destructive` variant 和 `default / sm / icon` size；页面不得通过自定义 class 再造同语义按钮。Input、Textarea、SelectTrigger 和 Button 共享边框、背景、Focus ring 与 Disabled 语义。明暗主题只替换语义色令牌，不改变尺寸。

组件分为三层：

1. `components/ui/*`：Button、Input、Select、Dialog、Tabs、Switch、Tooltip、Popover 等无业务语义原语；负责行为、可访问性和最小视觉契约。
2. `components/product/*`：AppShell、ResourceTable、StatusText、Inspector、PropertyList、CodeViewer、EmptyState 等 Fusion 领域组合；负责跨页面一致性。
3. `pages/*`：只组合业务数据、权限、路由和页面家族，不自行复制控件样式或发明新的 Card 变体。

| 页面语义 | 共享组件 | 页面禁止直接使用 |
| --- | --- | --- |
| 单选下拉 | `Select` / `SelectControl` | `<select>` |
| 单选组选项 | `RadioGroup` / `RadioGroupItem` | `input[type=radio]` |
| 文本、密码、数字输入 | `Input` | 页面裸 `<input>`；文件选择例外见下文 |
| 多行输入与源码编辑 | `Textarea`；代码编辑器可使用专用组件 | 页面裸 `<textarea>` |
| 确认与编辑浮层 | `Dialog` / `AlertDialog` | 手写 backdrop、焦点陷阱和 Escape 状态机 |
| 展开详情 | `Collapsible` / `Accordion` | 页面自行组合 disclosure 状态 |
| Tab 切换 | `Tabs` | 普通 Button 模拟 `role=tab` 状态机 |
| 二值开关 | `Switch` / `Checkbox` | Select 或普通 Button 模拟布尔值 |
| CTA 与普通动作 | `Button` 的明确 variant/size | 页面复制主按钮、危险按钮和图标按钮状态 |

shadcn 的 Input、Textarea 和 Button 内部仍使用原生语义元素；规范限制的是页面直接引用和重复定义视觉状态，不是消灭浏览器语义。`input[type=file]` 最终必须调用操作系统文件选择器，页面应由共享上传组件统一触发器、文件摘要、替换、清除、禁用与错误状态，不能承诺消除系统 picker。

迁移优先级先处理会弹出系统 UI 或需要复杂可访问状态的 Select、RadioGroup、Dialog、Tabs、Switch，再收敛 Input/Textarea 与 Button variants。任何迁移都必须保留键盘顺序、焦点回收、禁用、加载、错误和页面原有业务联动。

## V2 迁移顺序

1. 建立独立 token、字体、focus、surface、radius 和 motion 基线；迁出 `styles.css` 中重复的硬编码视觉值。
2. 重做 Product Shell、Button/Input/Select/Tabs/Dialog 与 Page Title/Toolbar，禁止页面继续复制同类 CSS。
3. 以 Tasks 和 Task Detail 验证资源索引与执行工作台；它们决定日常使用的可读性和信息密度。
4. 以 Marketplace/Stage Library 验证目录与编辑器；保留业务信息架构，不保留通用卡片外观。
5. 将 Knowledge、Observability、Settings、Connectors 和 Personal Memory 映射到已验证页面家族。
6. 删除旧选择器和重复样式，使用视觉回归、真实浏览器键盘/视口检查和 Console 状态完成验收。

## 确认与反馈

- 查看等可逆导航直接执行；重建、发布、删除等高影响动作使用 Modal 确认。
- Modal 标题使用“动作 + 资源类型”，正文说明影响和保留边界，目标区展示资源名称与稳定 ID。
- 删除必须说明不可恢复内容和资源回收范围；重建必须说明会创建新资源且旧记录是否保留。
- 提交期间关闭按钮、取消按钮和确认按钮统一禁用；失败信息在 Modal 内就地展示，不能让用户猜测是否成功。
- 成功后刷新对应列表缓存；新建或重建可进入新详情，删除留在原列表并移除目标行。

## 响应式与可访问性

本节仅记录 V3 历史做法，不再作为设备适配规范。当前仅支持桌面端，同时满足语义元素、键盘焦点、对比度与 reduced motion。

- V3 Tasks 在 920px 以下使用键值行；尚未迁移的复杂资源表在低于自身最小宽度时可以使用容器内横向滚动，但不得造成整页溢出、隐藏 Operation 文字或缩小点击高度。
- 所有可操作元素必须是原生 Link 或 Button，不能用 `div` 模拟；图标只作辅助并保持 `aria-hidden` 的库默认语义。
- 可见动作标签与 `aria-label` 的动词必须一致，确认对话框使用 `role=dialog`、`aria-modal=true` 并关联标题。
- 正文和按钮按 WCAG AA 对比度执行；危险色、禁用色和焦点轮廓需要在实际白色/灰色工作面上验证。
- 动效仅用于 hover、focus、pending 和状态转换反馈，持续时间控制在 120-160ms，并尊重 reduced motion。

## 实现与验收清单

- [ ] 是否复用了共享 ResourceActions 组件，而不是复制 CSS？
- [ ] 动作顺序是否遵循读取、修改、状态迁移、删除？
- [ ] 是否统一使用 14px Lucide 图标、11px 标签和 30px 最小高度？
- [ ] Danger、Disabled、Pending、Hover、Focus 是否都有明确状态？
- [ ] 行级点击与动作点击是否不会同时触发？
- [ ] 键盘是否可以按视觉顺序聚焦并执行所有动作？
- [ ] 窄桌面是否横向滚动而不是压缩或隐藏标签？
- [ ] Modal 是否说明影响、目标、可恢复性并提供失败反馈？
- [ ] 新交互是否先映射到已有 shadcn 组件，页面是否避免直接引用原生 Select/Radio？
- [ ] 是否没有为单个控件引入第二套 UI 框架？
- [ ] 页面测试是否断言共享 class、可访问名称、禁用状态和真实业务结果？
- [ ] OrbStack 构建产物是否回读到共享组件标识与可见动作？

## 证据

- `output/ui-redesign/index.html`（视觉、控件与布局目标；SHA-256 `0e916f01c2fef7035cf0f49624852f71ac557d97ce8cea6c9162a151cedf7a05`）
- `web/src/components/resource-actions.tsx`
- `web/src/components/ui/select.tsx`
- `web/src/components/ui/radio-group.tsx`
- `web/src/components/ui/button.tsx`
- `web/src/ui-system.css`
- `web/src/console-standard.css`
- `web/src/components/product/page-header.tsx`
- `web/src/pages/task-list-page.tsx`
- `web/src/pages/flows-page.tsx`
- `web/src/pages/stage-library-page.tsx`
- `web/src/pages/flows-page.test.tsx`
- `web/src/pages/stage-library-page.test.tsx`
- `web/src/styles.css`
- `web/src/components/product-shell.tsx`
- `web/src/components/console-preferences.tsx`
- `web/src/components/create-task-drawer.tsx`
- `web/src/components/stage-file-browser.tsx`
- `web/src/components/monaco-file-viewer.tsx`
- `web/src/components/stage-file-browser.test.tsx`
- `web/src/tasks-workbench.css`
- `web/src/pages/create-task-page.tsx`
- `web/src/pages/marketplace-page.tsx`
- `web/src/pages/task-observability-page.tsx`
- `web/src/components/product-shell.test.tsx`、`web/src/pages/task-list-page.test.tsx`、`web/src/pages/create-task-page.test.tsx` 与 `web/src/pages/flows-page.test.tsx`
- shadcn/ui 官方 Introduction、Theming 与 Registry 文档
- Radix Primitives 官方 Introduction 与 Accessibility 文档

## 相关页面

- [角色化 Console 能力地图](/business/role-aware-console-capability-map.md)
- [Console Workspace 体验](/technical/adr/console-workspace-experience.md)
- [当前切片质量策略](/quality/current-slice-quality-strategy.md)
- [任务经验](/tasks/lessons.md)


## 聊天输入与场景协作（2026-09-13）

- 保留 Agent 身份、原始目标引导和开发机、Workflow、Session 运行概览；Composer 宽屏左右同排，窄屏换行，权限、模式、CLI 与模型选择常驻。
- 添加上下文菜单同时提供文件与 Skill；菜单 Skill 搜索不改写草稿，保留 `/` 入口、键盘选择及可移除引用。附件为受大小限制的 UTF-8 文本快照，会话文件入口承接服务器文件操作。
- 场景模板解析真实已发布 Agent 版本。选择团队只修改草稿，发送才确认成员；通过幂等 conversation-prepare 创建零消息、零 Turn 的会话，全部成员确认后才发送目标。失败保留草稿和已确认成员，重试不重复添加，不以空目标抢先启动协调者。
- Context 百分比只在首次发送后出现；使用服务端统计，未知用量显示未知，不以固定样例值代替。
- 浏览器组件验证使用正式页面与生产 CSS，并明确区分模拟 API、真实后端和模型调用证据。

## Switch 官方源码与业务接入（2026-09-13）

- 页面只导入 `components/ui/switch`，通过 `checked`、`onCheckedChange`、`disabled` 接入查询和 mutation；不直接导入 Radix Switch，不另造开关样式或状态机，也不为受控属性再增加无意义的 Hook。
- 共享 Switch 对齐 [shadcn new-york-v4 官方源码](https://github.com/shadcn-ui/ui/blob/main/apps/v4/registry/new-york-v4/ui/switch.tsx)。官方内部使用 Radix；保留本仓 `@radix-ui/react-switch` 单包和 ref 兼容不改变此边界。
- 保留官方默认/小尺寸、滑块位置、焦点、禁用及三个基于语义色的暗色状态。仅共享 Switch 允许该官方暗色组合，页面级 dark 补丁仍被合同测试禁止。primary、primary-foreground、input 映射现有明暗主题令牌。

## 全局智能助手（2026-09-16）

- 智能助手是 Workspace 内跨功能的全局入口，默认仅右下角 Logo；点击打开悬浮卡片，可固定为侧栏并挤开桌面主内容。AgentBot 左栏只保留 Agent 会话，不再通过类型切换器进入平台助手。
- 卡片与侧栏复用同一 Chat 运行与消息能力，历史切换不改变当前功能页面 URL；关闭重开和布局切换保留助手草稿。Workspace 切换重置助手视图，避免跨空间复用会话 ID 和草稿。旧 `mode=assistant` 书签仍打开原助手历史并将主区归位 AgentBot。
- 历史默认按最近更新时间排序，提供搜索、全部/当前功能分段与功能下拉。`assistantFeature` 仅随关联页面的助手消息提交，服务端事务性追加到 `assistantFeatures`；仅浏览页面不追加。旧记录不推测标签，仍可在全部历史找到。
- 功能标签仅作历史分类，输入区单独显示下一条消息关联的页面上下文。取消关联不移除既有历史标签，不传当前页面和设计 Session；Flow/WorkNode 编辑继续使用既有设计会话与权限校验。
- 浮层和筛选复用 Radix Dialog、Tabs、Select 及现有 Button，样式只使用 Tailwind v4；悬浮与固定侧栏共用桌面布局。

## 助手与 Chat Agent 头像（2026-09-16；2026-12-18 替换零依赖实现）

全局智能助手统一使用纯平珊瑚红圆角方体（`#e65c5c`），覆盖悬浮入口、面板标题、欢迎页、载入/失败状态与助手回复；Chat 执行 Agent 和具名成员使用纯平黑色圆球体（`#000000`）。两者与 42 种数字员工预设统一由自研零依赖 SVG + CSS 动画组件（`agent-avatar.tsx`、`employee-avatar.tsx`、`styles.css`）渲染，已彻底移除 `@bible-strong/avatar-*`（AGPL-3.0）及外部导出 JSON；默认状态仍为 `idle`，布局、对话和权限不受头像身份影响。

## Cowork 协作状态与会话层级（2026-09-18）

- 右侧协作面板只展示成员身份、运行绑定、真实工作状态和操作，不重复显示任务指令、成员报告或原始失败代码。操作失败仍保留明确反馈。
- 主会话中 Agent Bot 标记为“主会话”；成员执行过程使用默认收起的共享 Radix Disclosure，展示身份、状态和工具数量。最终具名回执使用“成员结果”标题和独立内容边界，默认不同时展开同一份流式过程与结果正文。
- 成员过程可手动展开，实时状态更新不重置用户展开选择；活动 Turn 的待处理权限或结构化提问自动展开，避免展示收敛阻塞工作。未知、失败、停止不标为成功。
- 消息导航以成员最终回执为结果锚点，过程不再追加重复正文导航。以上仅改变展示，不改变事件持久化、权限提交、成员派发和最终回执权威。
- 源码：[成员过程](../../../components/console/web/src/components/chat-member-execution.tsx)、[Chat](../../../components/console/web/src/pages/workspace-chat-page.tsx)、[协作面板](../../../components/console/web/src/components/role-agent-panel.tsx)。验证与发布边界见 [任务 Review](/tasks/todo.md)。
