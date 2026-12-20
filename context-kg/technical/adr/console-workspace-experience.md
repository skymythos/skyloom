---
type: Architecture Decision
title: Fusion 桌面工作台体验
description: 定义 Workspace Console 的桌面信息架构与任务工作台交互边界。
tags:
- architecture
- console
- workspace
- ux
status: stable
links:
- agent-generated-flow-lifecycle
- architecture-overview
- console-frontend-design-system
- product-strategy-and-domain-model
- role-aware-console-capability-map
- knowledge-save-and-chat-capture
- sandbox-local-dag-runtime
- current-slice-quality-strategy
- todo
- lessons
updated: 2026-09-05
evidence_count: 22
---

# Fusion 桌面工作台体验

## 决策

Fusion Web Console 采用“顶部主能力 + 左侧当前能力上下文 + 主内容”的三层桌面工作台。Workspace 是与代码仓库无关的逻辑组织；Project 在 Workspace 内组织 Repository、Task、Knowledge 与 Decision。Workspace、搜索、通知和账号入口位于产品外壳顶部；左侧导航只展示当前主能力的二级上下文，不再把所有资源堆成全局树。

Member 的顶部能力为 Chat、开发机、AI Workflow、Serverless、Knowledge、Marketplace 与 Connectors；TL 在此基础上增加 Team，Ops 增加 Platform，同时具备两类权限的 Admin 显示二者并集。Chat 左侧使用“智能助手 / Agent 会话”两个可深链 Tab 分离历史、新建入口和能力面；角色视角只能在真实 Membership 允许的集合内切换，且所有页面写操作继续由 Control Plane 鉴权。完整能力与权威映射见 [SkyMythos 角色化 Console 能力地图](/business/role-aware-console-capability-map.md)。

Agent 会话的新建入口采用单向准备流程：`选择 Workspace -> 选择 AgentBot -> 准备个人开发机 -> 建立并物化 Conversation Workspace -> 直接开聊`。开发机是 User 级单例，不在该流程中重复选择；若尚未创建或处于停止状态，界面只呈现确定性的创建/启动准备状态。Composer 在 Conversation Workspace `ready` 前不可发送消息，准备失败必须显示具体失败输入与重试入口，不能让用户进入一个实际工作目录仍是共享 `/workspace` 的伪就绪会话。智能助手会话直接进入平台问答，不经过 AgentBot 或开发机准备流程。

进入 Agent 会话后，Session Files 默认作为可展开工作面存在，并用 `资料 / 代码 / 产物` 三个 Tabs 分别映射 `inputs/`、`repositories/`、`artifacts/`。每个 Tab 是一个真实目录根和独立文件树，不使用混合“全部文件”树，也不展示内部 `.fusion/`。桌面端文件区可与 Chat 并列展开；移动端使用保留同一 Tabs 与完整能力的 Drawer，不能通过隐藏目录或改成紧凑 Popover 删除信息结构。智能助手会话不显示文件入口、运行实况或个人开发机状态。

顶部 `LOCAL` 只能作为当前构建的环境标签，不能解释为 OrbStack、Provider 或 Runtime 健康。Provider、Sandbox、实例和平台遥测事实分别进入 Platform 的 Provider、Sandbox 与资源大盘页面。Project 仍是 Knowledge 内的长期作用域，不使用一级 `Projects` 作为发现 Knowledge 的前置入口。

普通桌面页面使用居中的 72rem 内容轨道，宽数据页面最多 90rem，Chat、Task、Terminal 等工作台使用全画布；超宽显示器上不能把表单、说明和空态拉成整屏横条。所有页面按 [SkyMythos Console 前端设计规范](/technical/adr/console-frontend-design-system.md) 自动覆盖手机、平板、窄桌面和宽桌面。Session 主表面和右侧证据栏按可用空间自适应；桌面右栏在窄屏重表达为 Drawer，不删除原有信息架构。

### Workspace 管理员创建账户（2026-09-14）

成员管理主入口为“创建账户”：管理员填写登录邮箱、显示名称和目标 Workspace 角色，服务端创建可登录的人类账户并立即加入目标 Workspace，不通过邮件或邀请链接完成新成员开户。账号仍是平台 User 身份，Workspace 仅持有成员关系；管理目标与当前会话 Workspace 保持区分。

服务端随机生成初始密码，用户、组织成员与 Workspace 成员关系在同一事务写入。任何已存在邮箱均拒绝重复开户，绝不覆盖已有密码或隐式修改既有账户授权。权限继续由服务端执行，前端入口可见性不能代替鉴权。历史邀请保留接受和撤销能力，主界面只在确有历史待接受邀请时显示。

创建结果显示登录地址、账号和初始密码，管理员通过“复制登录信息”手动转交。密码仅保留在当前抽屉内存，不进入 React Query 缓存、浏览器持久存储或日志；关闭或管理目标变化即清空。复制失败明确提示手动复制。创建过程锁定输入、提交和关闭，失败保留输入并显示原因。

源码入口：[成员管理页面及其账户创建表单](../../../components/console/web/src/pages/workspace-members-settings-page.tsx)、[成员访问传输](../../../components/console/web/src/lib/workspace-access.ts)。验证及部署边界见 [任务 Review](/tasks/todo.md)。

### 账号、Team 与 Platform

账号菜单提供个人信息、企业信息、个人用量、偏好、Memory 与退出；语言、主题、时区、通知偏好和个人资料通过 Account Profile Revision CAS 跨浏览器持久化。Workspace 选择器只展示真实 Membership，不允许用前端静态列表授予访问。

Team 页面使用 Membership、Development Environment、Observability Run 与模型目录聚合总览、成员用量、成本和模型配额；缺少数据时显示真实空态，不能用 Demo 指标。Platform 页面管理 Workspace 生命周期、Provider/Sandbox、企业 IM、LLM Gateway、Git、Marketplace 与 Connector 暴露策略；非管理员即使构造深链也必须得到授权拒绝，而不是只靠隐藏导航。

Platform 左侧导航采用始终展开的父子目录，不把父级做成需要点击进入后才出现的第二栏，也不使用手风琴折叠。父级固定为 `Workspace`、`运行环境`、`模型与网关`、`企业集成`；子级分别承载 Workspace 列表/成员/LLM API Key/Sandbox/Provider 集群，运行实例/Provider 集群/Sandbox 配置，LLM Gateway/Embedding Gateway，以及企业 IM/Git 服务/连接器提供方。父级只承担分组语义，当前页选中态落在可深链的子级。

Workspace 目录中的配置页必须显式区分“当前会话 Workspace”和“管理目标 Workspace”。从 Workspace 列表进入成员、LLM Key、Sandbox 或 Provider 管理只改变 `targetWorkspace`，不得切换产品外壳当前 Workspace。Workspace LLM Key 允许为空并继承平台 Key；Sandbox 与 Provider 策略可覆盖平台默认分配。Embedding、Provider 基础接入、Sandbox 平台目录和企业集成仍属于平台基础设施；Knowledge 只选择一个平台默认 Embedding 模型，不建立独立的对话、Rerank、视觉模型目录。

企业 IM 的 Provider 凭据与访问策略使用独立可深链页面，并提供明确返回入口；不得继续放在遮挡主页面的长表单 Dialog 中。Provider 集群与 Sandbox 计算规格应按资源身份、CPU、内存和操作分组，在窄屏纵向退化，避免依赖超宽单行表单。

## 页面层次

### Chat 与 Conversation Workspace

Chat 主表面保持消息流与 Composer 的连续高度链。已有 Agent 会话默认在桌面右侧展开“会话文件”，窄屏通过头部文件入口打开 Drawer；两种形态共享相同的文件树、预览、下载和状态反馈，不维护独立移动页面。智能助手会话保持纯对话工作面，不渲染空的 Session Files 占位。

“资料 / 代码 / 产物”使用 shadcn/Radix Tabs，并一一映射个人开发机 Session 目录的 `inputs/`、`repositories/`、`artifacts/`。当前 Tab 进入 URL 查询参数以支持刷新恢复；`.fusion` 不出现在文件树。个人开发机停止或不可达时，面板显示可行动的真实失败状态并链接开发机页面，不使用浏览器 Fixture 冒充文件。

### Project 与 Knowledge

`Knowledge` 是 Workspace 的一级产品入口。首页展示 Project 知识空间与最近更新；进入 Project 后，页面内固定使用 `知识库 / Decisions` 同层导航和 Project 选择器。知识库工作台以主题目录、正文和 Revision 上下文为稳定结构，页面深链为 `/w/:workspaceId/knowledge/projects/:projectId/pages/*`，浏览器返回、刷新与直接打开均恢复同一页面。

首个产品切片只交付 Project Knowledge 的查找、阅读、Workspace Admin 创建/编辑与 `expectedRevision` CAS。冲突必须保留本地草稿并同时展示服务器当前 Revision；Workspace Member 在 Proposal 后端交付前只显示真实的只读边界，不能伪造提交成功。`Decisions` 同理只显示未接入治理能力的真实空状态。

Repository Knowledge 来自关联仓库 `.context-kg/`；Project Knowledge 以 Fusion `project_id` 为作用域存储在 PostgreSQL，与具体 Git Repository 无绑定关系。`.fusion/memory/` 只是 Task Knowledge Snapshot 的只读 Markdown 投影。目标形态由 Console 统一查询两类 Knowledge Space，但必须显示权威来源、Revision、Repository Commit 和作用域，不能把搜索结果伪装成无来源事实。当前 Repository 关联和读取接口尚未交付，因此首个页面明确只检索 `Project Knowledge / PostgreSQL authority`，不使用 Fixture 模拟 Repository 命中。详细边界见 [Knowledge 保存与 Agent Memory 边界](/technical/adr/knowledge-save-and-chat-capture.md)。

Task 创建采用资料先行的单向顺序：PRD/TD 原始 Markdown、Lark/Slack 文档和 Git Issue 作为可重复的独立来源行，允许共同组成同一份需求；其后依次是任务名称、Repository 与 Base Branch。来源表单只显示不可推导的最小输入：Markdown 选择文件，Lark/Slack/Git Issue 填写链接；`kind/title/source/version` 等冻结元数据由平台映射，不作为通用表单暴露。任务名称只承担资源识别和列表标题，Task Context 中的任务要求才是 Agent 执行目标；正文与结构化输入经过 RPC、持久化、重建和 Runner 输入链路，不允许只保留在浏览器状态。

任务名称以可编辑默认值减少重复输入：按来源行顺序选择第一个可用标题，Markdown 提取首个不在代码围栏内的 ATX 一级标题，缺失时使用文件名；GitHub/GitLab Issue 通过当前用户已授权的 Git Connector 读取真实标题，失败时保留 `Provider Issue #编号` 并继续创建流程。自动值只在名称尚未人工编辑时随来源替换或异步结果更新；用户输入非空名称后，后续来源变化不得覆盖。从原 Task 重建或浏览器 Draft 恢复出的非空名称一律视为人工确认值。

Flow 默认模式是“智能编排”：用户提交 Task 后由 Preflight 检索、评估并优先复用已有 Release，无法适配时生成 Task 专属 Generated Flow Snapshot。高级用户可切换“使用已有 Flow”，以紧凑 Select 选择当前 Workspace 可见的已发布版本；选择后只展开该 Release `spec.inputs` 中不可推导的动态字段。“创建 Flow”进入独立创作页面，不把长期资产编辑塞进 Task 表单。完整生命周期见 [Agent 动态编排与 Flow 市场固化生命周期](/technical/adr/agent-generated-flow-lifecycle.md)。

来源可见性由当前部署决定，不用静态 Fixture 猜测公司工具栈。Markdown 和 Git Issue 是控制面始终返回的内建来源；Lark、Slack 由部署配置 `FUSION_OPTIONAL_REQUIREMENT_SOURCES` 显式启用，并通过 `requirementSource.listAvailable` 暴露给 Console。配置只接受 `lark`、`slack`，未知值失败关闭。该可用性契约只证明入口已启用；在外部正文拉取 Connector 尚未交付前，Task Context 仍冻结来源 URL 和平台生成的元数据，不冒充已经下载 Lark/Slack 正文。

每条需求来源使用统一的两段式交互：第一段的 Markdown、Git Issue、Lark、Slack 选择器只负责切换该行类型，不在选择来源时触发文件选择器或其他副作用；第二段只展开当前行的输入面板。Markdown 面板先显示文件上传空态，读取后收敛为文件名、大小、字符数以及替换/移除操作，正文只作为冻结载荷保存，不默认展开为可编辑大文本；在线来源面板只显示一个带来源语义的 URL 输入和清除动作。重复选择当前来源必须保留已有输入，切换该行类型才清空该行原有数据；新增、删除或调整其他来源行不得串改本行内容。

### Task 首页

Task 首页使用紧凑表格承载搜索、筛选、排序和状态扫描。行内展示状态、名称、Flow、当前 Stage、DAG 进度、代码仓库、目标分支、创建人、运行时间和更新时间。运行中、`waiting_for_input` 与失败任务必须具备清晰但克制的状态表达。

创建 Task 最多使用 2–3 个主步骤，不把每个表单分区拆成独立页面。默认表单只收集需求来源、任务名称、Repository 和 Base Branch；显式选择已有 Flow 时才追加该 Flow 的动态输入。模型、Knowledge、Capability 和智能编排细节都不是普通用户的必填配置。提交后先创建 Task 记录并进入可见的 `Preflight`，展示 Flow 检索、生成、风险与冻结进度；只有授权、Git、Flow/Stage、逐 Stage 模型、系统 Skill 和其他必需能力全部解析通过，控制面才创建 Sandbox。高风险或低置信度编排进入 `waiting_for_approval`，失败时保留结构化修复入口且不产生 Sandbox。

Task 创建页不要求用户选择或理解 Knowledge。控制面按 Task Subject、Organization 与 Workspace 签发最小 Knowledge Access Policy，并强制把系统 `knowledge-recall` Skill 注入全部 Stage；Flow 与 Stage Library 不显示也不能移除该系统 Skill。Task 详情在 Preflight 和 Task Context 中显示 Policy 标识与实时授权语义。运行期间每次 Recall 都读取最新 `ready` 内容并重验 Scope 与 Grant；撤权后下一次调用立即拒绝。

### Task Session

Task 详情不再使用“任务列表 + Stage 拓扑 + Session + Inspector”四栏布局，也不把 DAG 与 Stage 详情上下压缩在同一右栏。顶部只承载 Task 定位、状态和任务级控制；下方保持左侧 OpenCode Session 与右侧证据栏的稳定两栏关系。

右侧证据栏采用单层状态机。默认状态完整展示 DAG；点击节点后，整栏替换为该 Stage 的 `Overview`，再在 `Code`、`Artifacts`、`Trace` 与 `Agent` 间切换。详情顶部必须提供明确的“返回流程”，返回后恢复完整 DAG。拓扑与详情不同时出现，因此文件阅读器可以使用整个右栏高度；详情状态允许右栏适度加宽，左侧 Session 仍持续可见。

Stage 详情覆盖 `Overview`、`Code`、`Artifacts`、`Trace`、`Agent`：

- `Overview` 先展示可扫读的执行结论，再展示 Input/Output 契约、任务上下文、冻结代码与产物证据；只有 Task Snapshot 已提供的 Attempt、耗时或 Rework 事实才允许出现，前端不得用演示常量补齐；
- `Code` 展示该 Attempt 完成时冻结的 Git Revision 与完整代码树，不读取最终 Task Branch；
- `Artifacts` 展示冻结的 `result.md`、`artifacts.json` 与声明交接产物，不开放任意 Runtime 文件；
- `Trace` 展示 Stage 调用摘要并深链 Task 全宽 Observability 页面；当前 Runtime 事件投影必须显示 `partial`，只有 Collector/GreptimeDB 持久化查询经过验证后才能称为完整 OTel Trace；
- `Agent` 展示 OpenCode、模型、Skill/MCP 及其版本和锁定信息。

`Code` 与 `Artifacts` 共用整宽文件工作区、筛选、原始文件阅读器和下载动作。文件树提供至少约 240px 可用宽度，文件名、元数据和正文使用 11–14px 阅读尺度，不能通过 7–9px 小字把内容硬塞进侧栏。阅读器必须显示原始路径、字节大小、媒体类型及 Git Object ID 或 SHA-256；文本按 64 KiB 分页读取并保持 UTF-8 边界，二进制只提供原文件下载。旧 Task 没有冻结 Revision 时明确显示兼容说明，不能把 Runner 方法错误或空白面板暴露给用户。

Stage 详情遵循“结论 → 契约 → 证据 → 原文”的渐进披露顺序。`result.md` 默认只显示从冻结正文提取的短摘要，用户显式展开后才加载完整 Markdown；代码和原始产物以显示 Revision 与数量的证据入口进入各自文件浏览器。DAG 节点只保留顺序、标题和状态，不在每个节点重复固定的 `Attempt 1`。Stage 编号与执行队列必须由冻结依赖做确定性拓扑排序，不能使用 Manifest 规范化数组下标；画布只隐藏可由其它路径推导的传递边，并以箭头保留真实依赖方向，不能把独立分支串行化。

Rework 创建新 Attempt，旧 Session、Artifact 和 Trace 保留可见。达到默认三次上限后停止自动推进并等待人工处理。完成 Task 仍停留在同一只读工作台，通过 Delivery Summary 聚合最终结果、测试和 MR。

Task 执行状态与 WebSocket 物理连接状态必须分离。Running Task 才展示 `Live / Reconnecting / Offline / Active`；Completed 或 Failed Task 使用稳定的终态、只读和最终 DAG 语义。历史 Backlog 只补齐 Session 记录，不能把 HTTP 当前快照回退到旧 Stage 状态；终态订阅回放完成后停止重连。

Task 头部采用“任务定位与标题主线、状态/进度/分支副线、任务操作区”三层信息层级，而不是让标题、状态和操作占据相互竞争的列。长目标只能在弹性内容区单行截断并通过 Task Context 查看全文；生命周期 Badge 固定水平且不可收缩。运行中任务的暂停、取消必须通过 Runner 协作中断并落为 `paused/canceled`；Resume/Retry 产生新的执行代次并保留旧 Attempt。终态隐藏不可执行控制，只保留 Task Context、冻结证据与交付操作。

Delivery Summary 表达产物验证结果，不重复生命周期状态。Stage Diff 只读取冻结 base commit 到冻结 Stage snapshot ref；前端不能读取控制面工作目录或接受任意 repo/ref。创建 PR/MR 是交付 WorkNode 的 Runner 受控完成步骤；该 WorkNode 输出必须明确显示 GitHub `PR #N` 或 GitLab `MR #N`、发布分支和可点击 URL，发布失败则 WorkNode 与 Task 失败。Console 不提供 Task 完成后的“创建 PR/MR”补偿按钮。Task 列表的 Operation 固定为“查看 / 重建 / 删除”，PR/MR 链接留在 Repository 交付元数据。重建读取原 Task 业务输入并以当前操作者身份创建新 Task，重新冻结模型/Git 凭据、能力锁和 Runtime，同时重新签发当前 Knowledge Access Policy；旧 Task 保留。删除必须二次确认，并同时清理 Sandbox、路由与持久化记录。

## Session Renderer

平台通过 ACP 接入 Codex CLI 与 Claude Code，并以 Web 原生组件呈现统一的消息、工具调用、Diff、命令输出、执行状态和输入体验；ACP 原始事件与 Terminal 保留 Runtime 特有语义并用于排障。Fake Driver 只允许用于明确标记的测试或 Demo，不得作为生产页面默认事实，也不能从旧 Task 缺失字段反推 Provider、Model、Runtime 或 Driver。

Agent 忙时普通消息进入 Pending 队列；显式强制介入才允许 steer 或 interrupt/resume。输入区始终显示目标 Stage、Attempt 和 Session，Pending 消息在送达前允许编辑或撤回。

当前真实 ACP 链路已经验证普通排队、停止、续聊、强制介入和只读观察；Pending 编辑/撤回与原生 Session 进程级恢复仍需独立合同，未实现前必须在 Review 中明确标记。

## Flow 与 Stage

Flow 创作采用 AI 辅助的结构化编辑器，权威字段是 Stage Invocation、Input/Output、Artifact、依赖和策略；自然语言用于生成或修改建议，YAML 是高级模式和可移植表达。DAG 只做编译预览和诊断，不把拖拽大画布作为产品中心。`StageTemplate` 是独立、可复用的一等能力资源，定义默认模型、Prompt、Marketplace Skill/MCP、Subagent 委派策略、Unit Gate 和默认执行参数；部署级 Runtime 只在 Sandbox Runtime Settings 管理，不进入 Stage。Flow 内的 Stage Invocation 可以覆盖该节点实际使用的模型，并负责具体节点 ID、Input 来源、Output 类型、Artifact 路径与必需性。发布 Flow 时必须把 Stage 默认值与 Invocation 覆盖解析成逐 Stage 精确模型锁；Task 创建页不再提供 Task 级模型选择。StageTemplate 身份可以持续演进，但编辑只发生在 Draft；每次发布生成带规范化内容摘要的不可变 SemVer Release，已发布版本不得覆盖或原位修改。

Stage Registry 支持 `latest` 等可移动 Tag 和精确版本选择。`latest` 只是指向某个已发布 Release 的别名，不保证等于数值最大的 SemVer。Flow Draft 可以使用 `stage@latest` 改善编写体验，但确定性编译器必须立即解析为 `stage@x.y.z`；Flow 发布和 Task 创建时再次校验具体版本及摘要，并把解析结果写入冻结锁。Tag 后续移动不得影响已发布 Flow 或运行中的 Task。

控制面以 PostgreSQL `StageRegistry` 作为 Workspace 内版本权威，通过 JSON-RPC 提供列表、Draft 保存/丢弃、发布、移动 Tag 和完整 Stage 删除；Draft Revision 与 Tag Revision 同时作为删除的乐观并发围栏，Pod 重启不再丢失。丢弃只移除 Draft，删除则移除当前 Workspace 的 Definition、Draft、Tag 与 Release；默认资源的删除标记必须阻止后续读取把它自动播种回来。删除 Registry 资源不修改既有 Task 已冻结的 Stage Snapshot。Flow Draft、不可变 Release、Tag 与 Generated Snapshot 同样进入 PostgreSQL。浏览器仍可保留未提交的编辑态，但不得把 localStorage 草稿称为平台权威；确定性编译器根据 Flow Invocation 的显式 `stage_id.output_name` 绑定一次性构建 DAG，并拒绝缺失来源、重复节点、类型不匹配、非法 Artifact 路径和循环依赖。

`Flows` 页面包含 `Flows` 与 `Stage Library` 两个二级入口。前者管理用户 Draft、不可变 Release、Invocation 契约及 Generated Flow Snapshot 的来源固化入口，并同步展示结构化定义、YAML、DAG 和选中节点契约；后者只管理 StageTemplate 的主 Agent、Marketplace 能力、结构化 Subagent 委派、完成策略和版本。Skill/MCP 只能从当前 Workspace 可见 Marketplace 搜索选择；Published 版本沿用 Draft 的信息层级只读回放。Stage Library 属于高频管理表单，分区依赖对齐和细分隔线建立层级，常规控件保持 34–36px，避免用重复大标题、说明、卡片和大段上下留白制造低信息密度。

## Marketplace 与 Connector

Marketplace 是统一一级入口，但 Flow、Skill 与 MCP 使用独立资源类型、列表、详情和发布合同，不能把三者混成无类型目录。Skill/MCP 仍是简单能力目录，不展示 Stage 依赖分析；Flow Marketplace 展示适用场景、Input Schema、Stage 摘要、版本、来源和验证证据。Flow Draft 默认固化为 Workspace Private，Public Release 需要额外安全、质量、许可证和运营审核。Skill/MCP 的真实下载、校验和装配仍发生在 Task Sandbox 预取阶段；Flow 不是 Capability Bundle。

Connectors 是成员连接外部服务的统一目录，采用可扫描的列表/卡片入口，并在弹窗中渐进披露个人凭据表单。Git PAT 与模型 API Key 都属于 Connectors；Git Connector 的 Provider、实例地址、API 地址、企业 CA 与网络策略，以及 LLM Gateway 地址和模型目录，仍由系统管理员在单页 Platform Settings 中全局配置。普通用户不能重复创建全局服务，只能在对应连接器下保存、轮换或撤销自己的凭据，并查看本人状态。Task 创建页根据 Repository 地址自动解析 Git Connector；用户无有效 Token 或 Token 无仓库权限时在预检阶段失败，不把 Provider、地址或 Token 重新暴露为 Task 表单字段。

Task 创建页不得继续让用户自由输入 Repository 或 Base branch。控制面先把当前用户配置了个人 Token 的 Git Connector 作为可选 Git 服务，再由 `gitConnector.listRepositories` 使用服务端解密的当前 Token 实时查询 GitHub/GitLab 可访问仓库；选中仓库后由 `gitConnector.listBranches` 查询 Branch，并优先建议 Provider 返回的默认分支。切换 Git 服务或 Repository 必须清空下游选择，远端拒绝 Token、网络失败和空目录分别提供可恢复状态。Issue 标题同样只能由 `gitConnector.getIssue` 在服务端使用当前用户凭据读取，并校验 URL 与已配置 Connector 的 HTTPS Authority 及 Provider 路径合同一致；浏览器不得直连 Provider API。RPC 只返回 Connector ID、Provider、仓库全名、HTTPS Clone/Web URL、默认分支、私有标识、Branch 名称/保护标识，以及 Issue 的 Repository、编号、标题、Web URL 与状态；Access Token、密文和 Secret 引用均不得跨出控制面。

PRD、Issue 与 Remote MCP 等 Enterprise Connector 仍可保持 Workspace 级绑定。Task 创建时按 Flow/Stage 声明解析其最小集合，凭据不写入 Flow YAML、StageDefinition、TaskSpec、Artifact、事件正文或 `capabilities.lock` 明文，并随 Sandbox 销毁。

## 视觉系统

工作台采用面向日本、韩国开发者市场的 OpenCode 式中性色体系：白色工作面、冷灰层级、石墨文字和纯黑主操作，不使用绿色作为品牌、选中或成功色。低饱和冷蓝只表达运行、连接、链接和键盘焦点；失败保留克制红色，Draft/Rework 等注意状态保留低饱和琥珀色。状态主要依靠排版、边框、图标和明暗，不形成彩色卡片墙。正文、按钮、表格和关键元数据以 12–14px 为桌面阅读基线；仅非关键状态标签可以降到 10–11px，不能用 7–9px 小字制造虚假密度。

资源列表、Operation、状态反馈、表格尺寸与可访问性交互的可执行规范见 [SkyMythos Console 前端设计规范](/technical/adr/console-frontend-design-system.md)。

## 相关页面

- [Agent 动态编排与 Flow 市场固化生命周期](/technical/adr/agent-generated-flow-lifecycle.md)
- [Fusion 系统架构与技术决策地图](/technical/architecture-overview.md)
- [SkyMythos Console 前端设计规范](/technical/adr/console-frontend-design-system.md)
- [Fusion 产品策略与领域模型](/business/product-strategy-and-domain-model.md)
- [SkyMythos 角色化 Console 能力地图](/business/role-aware-console-capability-map.md)
- [Knowledge 保存与 Agent Memory 边界](/technical/adr/knowledge-save-and-chat-capture.md)
- [Sandbox 内 DAG 与 Stage 运行时](/technical/adr/sandbox-local-dag-runtime.md)
- [当前纵向切片质量策略与验证边界](/quality/current-slice-quality-strategy.md)
- [企业级 Agent 工程闭环产品推演](/tasks/todo.md)
- [经验记录](/tasks/lessons.md)
