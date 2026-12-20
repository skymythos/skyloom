---
type: Architecture Decision
title: Projects 主 Agent 自动协作、Thread 工作台与 Kanban
description: Projects 自动协作的设计依据，规定可靠派发、独立工作台和证据验收边界。
tags: [projects, threads, kanban, dispatch, review]
status: draft
updated: 2026-10-20
---

# Projects 主 Agent 自动协作、Thread 工作台与 Kanban

> 用户提供的最终评审稿，状态 Proposed；作为本次实施依据。实现进度与证据见[任务记录](/tasks/todo.md)，不得以本文替代运行验收。

- 状态：Proposed，最终评审稿，尚未实施
- 日期：2026-10-20
- 项目：fusion-harness / SkyMythos
- 建议文档位置：context-kg/technical/adr/projects-agent-threads-kanban.md
- 仓库：fusion-harness
- 核对基线：ebc967e92fce 及核对时的未提交改动；实施前必须核对最新代码
1. 背景与问题
Projects 当前已经具备主 Agent 创建、发送、查询和验收子 Thread 的基础能力，但尚未形成完整的协作工作台。
已核实的基础能力：
- 主会话已接入 project_thread_create、send、list、get、review。
- 子 Thread 具有独立上下文、执行配置和多仓库 worktree。
- 子执行完成、失败、待输入后可生成持久回执。
- 主会话空闲时，回执可触发新一轮处理。
- 前端已有可调整宽度并记忆尺寸的 ChatWorkspaceLayout。
主要问题：
1. 依赖用户明确说“创建 Thread、派发任务”，暴露了内部调度机制。
2. create 与 send 分离，模型可能只创建 Thread，未投递首条任务。
3. Threads 使用浮层，查看子 Thread 会替换主会话，不适合持续协调。
4. 列表状态不完整，未启动、失败、取消可能混入“进行中”。
5. 验收主要是状态与备注，未完整绑定交付版本和验证证据。
6. 工具调用级幂等不足以识别跨轮次恢复中的同一业务任务。
7. 仓库子集选择与部分后端创建路径的实际行为不一致。
2. 决策摘要
将 Projects 定位为“主 Agent 驱动的项目协作工作台”。
采用以下决策：
1. 用户只表达自然目标，由主 Agent 判断直接回应、澄清、复用 Thread 或新建 Thread。
2. 增加可靠 dispatch 应用服务，组合现有创建与投递能力，不要求模型自行保证两步闭环。
3. 保留主会话，使用右侧常驻 Threads 面板；窄栏为分组列表，展开后为 Kanban。
4. Kanban 采用待开始、推进中、等待/受阻、待验收、已完成五列。
5. 看板是服务端真实状态的投影，不是另一套可手工改写的状态机。
6. 验收绑定任务要求、执行代次和交付证据；接受、集成、发布分开表达。
7. 复用现有 Thread、Turn、Workflow、Artifact、回执、权限和布局基础，不重做执行引擎。
3. 目标与非目标
3.1 目标
- 不要求用户学习 Thread 或使用固定派发措辞。
- 长任务执行期间，主 Agent 仍能持续交流。
- 用户能够快速知道每项工作在做什么、推进到哪里、为什么受阻、下一步由谁处理。
- 派发在超时、重试、断线和重启后能够恢复，不静默重复创建或执行。
- 任务完成具有可检查的交付与验收依据。
- 明确复用现有能力与新增实现边界。
3.2 非目标
- 任意递归子 Agent 与无限任务拆分。
- 替换现有 Workflow/DAG 或引入新的通用脚本引擎。
- 自动扩大用户权限、自动切换执行环境。
- 所有执行器通用的暂停/恢复。
- 默认自动 push、创建 PR、merge 或部署。
- 用模型自述、心跳或推测百分比证明完成。
4. 核心概念与职责
Project
长期项目边界，管理仓库、资料、约定、权限、主会话和工作项。
主 Agent
负责理解目标、必要澄清、调度、协调依赖、处理结果、验收与汇报。主 Agent 不应被子任务的同步等待占用。
WorkItem
新增的稳定业务工作身份，用于表达一个明确目标。保存目标、范围、验收标准及其版本，关联负责执行的 Thread。
默认一个独立目标对应一个 WorkItem 和一个 Thread。按 2026-11-01 的补充要求，该目标的补充与返工只复用仍 Open 的 Thread，正在执行时先持久排队；业务关闭或不存在匹配工作时新建 WorkItem/Thread 并引用旧工作，保留旧执行与历史。关闭页面标签不等于业务关闭。独立的新目标仍创建新的 WorkItem，避免一个 Thread 无限承载无关工作；当前合同以 [Projects 协作运行时](../projects-coordination-runtime.md) 为准。
Thread
持续工作的独立上下文与工作空间，可以包含多个 Turn、Attempt 和交付版本。Thread 不等于一次模型调用，也不等于一个 DAG 节点。
Turn / Workflow
Thread 内的具体执行。简单工作使用普通 Turn；复杂工程工作按需复用现有 Workflow、冻结 DAG、阶段验收和 Artifact。
Delivery / Review
Delivery 是版本化交付；Review 是对指定交付、指定验收标准的决定。二者不能仅由 Thread 的最新一条消息替代。
5. 自然语言调度策略
主 Agent 每轮基于目标、上下文、现有工作和权限选择动作。
5.1 直接回应
解释概念、读取已有结果、短小澄清和低成本查询，优先直接处理，不因“查一下”三个字就创建 Thread。
5.2 复用 Thread
用户续问、补充范围、要求修正或继续同一目标时，优先复用关联 WorkItem/Thread。
不能只靠标题相同判断复用。应核对项目、目标、仓库、当前状态和用户指代；存在多个合理候选时，只询问必要的歧义。
5.3 新建 Thread
具有独立交付、需要持续执行、上下文隔离或工作空间隔离的任务，自动派发。典型场景包括跨文件实现、持续排障、测试验证和可独立交付的研究。
任务拆分必须有收益。只有能够独立推进且边界清楚时才并行；共享接口、同一区域修改或资源冲突需要先协调。
5.4 派发上下文
主 Agent 自动整理：
- 目标与范围。
- 相关背景、项目约定和必要资料引用。
- 仓库范围、执行环境和配置。
- 明确的禁止事项和权限边界。
- 预期交付与验收标准。
- 依赖与结果返回要求。
不自动复制全部主聊天历史。外部资料和子 Thread 输出必须保留来源，不能升级为用户授权。
5.5 权限模式
- Plan：只生成计划和拟议分工，不创建执行工作空间或启动执行。
- confirm_each：生成待批准派发提案，展示范围、仓库、执行配置和副作用边界；批准后执行同一内容版本。
- 自动模式：仅在既有授权范围内自动派发，不能因此扩大权限。
批准通过受管服务端命令记录，绑定提案 revision 与内容摘要，不能仅相信模型声称“用户已同意”。
5.6 自然交互示例
用户：“把 Messages 到 Responses 的兼容做好，并补流式测试。”
主 Agent：“我先检查转换链路，再补实现和测试。有接口行为需要你决定时再问。”
系统创建 WorkItem 并可靠派发，右栏出现 Thread。用户不需要说“委派”。
只有取得执行受理证据后，才显示排队；实际开始后才显示运行。创建成功不等于正在执行。
6. 可靠派发设计
新增 project_thread_dispatch，底层复用 create、SubmitTurn、既有准入和执行登记。
6.1 请求合同
包含：
- workItemId、operationRevision。
- objective、context、acceptanceCriteria。
- repositoryIds、executionProfileRef。
- 可选 existingThreadId。
- expectedRevision、requestId。
用户、租户、Workspace、Project 和父会话身份从可信上下文解析，不由模型自由指定。
6.2 业务幂等
业务唯一键为：作用域身份 + workItemId + operationRevision。
- 同键同请求摘要：返回既有结果。
- 同键不同摘要：返回冲突，不静默覆盖。
- SourceCallID：保留用于调用追踪与单次重试，但不承担跨轮次业务身份。
- 文本或标题相似：只能辅助匹配，不能直接作为去重依据。
6.3 持久状态
建议 DispatchOperation 阶段：
awaiting_approval → pending_capacity → preparing_thread → thread_ready → submitting → accepted → settled
异常分支：admission_unknown、blocked、retryable_failure、cancel_requested、cancelled。
accepted 仅表示执行请求已受理；settled 表示该派发操作关联的执行结果已收敛，不等于业务验收完成。
6.4 一致性与恢复
- 控制面在自身事务中保存派发意图与 outbox。
- Runner 在自身事务中保存 Thread、Turn 和回执。
- 使用可重试投递、接收方去重和后台 reconciliation。
- 对协调任务使用租约、fence 和 revision CAS。
- 不宣称跨系统原子事务或 exactly-once 执行。
必须满足：
1. 创建成功、首条投递失败：向原 Thread 恢复投递，不新建。
2. 超时且受理结果未知：先按稳定身份查询，确认未受理才重试。
3. 派发重试：复用同一业务身份。
4. 取消与受理竞争：关闭后续准入，核查实际 Turn，再取消正确执行。
5. 新一轮返工：递增 operationRevision 和 executionGeneration。
6. 迟到、重复回执：写入历史但不覆盖当前代次，不重复唤醒。
7. 不明确是否完成的外部副作用：不能自动重放。
保留“仅创建空 Thread”功能，但自然语言执行任务默认走 dispatch。
7. 工作台布局与路由
7.1 页面结构
- 左侧：现有 Project/Repository 导航。
- 中间：主 Agent 会话及输入区。
- 右侧：常驻 Threads 面板。
Threads 面板不使用遮挡主聊天的大浮层。关闭面板不停止任务。
7.2 列表与 Kanban
- 窄面板：按看板状态分组的紧凑列表。
- 展宽面板：五列 Kanban，主会话可以缩窄但不丢失。
- 小屏：列表、详情、主会话之间切换，保留返回状态。
首次派发可自动展开一次；之后尊重用户关闭偏好，不因每次状态更新抢占界面。
7.3 Thread 详情
点击卡片只切换右栏，展示目标、活动、阻塞、交付/验收、聊天、文件与 diff。
“完整打开工作空间”是独立动作，才切换到子 Thread 工作页面。
普通查看不发送消息，不改变执行状态。
7.4 路由与状态保留
主 conversation 参数保持主会话身份。新增展示参数：panel、thread、threadView、threadsView。
保留主会话草稿、滚动位置、面板宽度、列表筛选与看板位置。主聊天与子详情必须拥有独立会话 scope 和流连接，不能共享会导致错误投递的输入状态。
复用 ChatWorkspaceLayout；不要在右栏嵌套依赖全局 conversation 的完整 WorkspaceChatPage。
8. 状态模型与 Kanban 投影
8.1 分离三种状态
- executionState：idle、queued、running、waiting_input、cancel_requested、succeeded、failed、cancelled、unknown。
- reviewState：none、pending、accepted、changes_requested。
- lifecycleState：复用现有准备、活动、清理等状态，独立增加逻辑归档语义。
另保存结构化 blocker、当前 executionGeneration、最新交付及任务要求 revision。
上述枚举为建议合同，应映射现有字段，不能未经核对直接替换既有协议。
8.2 五列定义
待开始：
- 已形成工作但尚未实际执行。
- 包括准备工作空间、等待容量、queued 和空 Thread。
- 卡片明确区分未启动、准备中和已排队。
推进中：
- 当前代次已确认实际运行，包括返工。
- cancel_requested 在确认停止前显示“正在停止”，不能提前标为已取消。
等待/受阻：
- 待批准、待用户输入、依赖未满足、环境不可用。
- 执行失败待处理、受理或停止结果未知、返工待安排。
- 每项必须有原因、责任方、下一动作和 waitingSince。
待验收：
- 当前要求版本的交付已产生，必需执行已收敛。
- 验收 pending，展示验收人、证据和缺项。
已完成：
- 当前目标的有效交付已通过所需验收。
- 没有尚未收敛的必需执行或待决策项。
已取消：独立终止区，默认折叠，不计入已完成。
已归档：生命周期筛选，保留原执行与验收事实，不等于成功。
8.3 投影规则
投影只使用当前任务 revision、当前 generation 和有效交付。
- 状态矛盾或结果未知：进入等待/受阻并触发对账，不猜测成功。
- 已确认取消：进入取消区。
- 明确阻塞：进入等待/受阻。
- 实际运行或尚未确认停止：进入推进中。
- 已排队或尚未启动：进入待开始。
- 有效交付待审：进入待验收。
- 有效交付已接受且必需工作收敛：进入已完成。
同一 Thread 只能出现在一个列。归档记录从默认视图隐藏，但仍保留底层状态。
不得用“最后一个 Turn 成功”直接判断整个 Thread 完成。多个执行并存时必须聚合所有必需执行。
8.4 返工与版本
新交付或验收标准变化后，旧验收保留历史，但不覆盖新版本。
返工待安排进入受阻列；投递后进入待开始；实际运行后进入推进中。
旧 generation 的成功、失败、取消或验收事件不能覆盖新代次。
9. 卡片与进度设计
卡片必须一眼回答：在做什么、做到哪里、卡在哪里、下一步谁处理。
主要字段：
- 具体任务标题。
- 当前步骤与执行标签。
- 最近可信业务进展。
- 阻塞原因、责任方、下一动作。
- 最后进展时间。
辅助字段：仓库、执行器、模型、耗时、费用、交付入口、验收结果。
进度规则：
- 有明确、版本化步骤清单时可显示已验证 3/5。
- 没有真实分母则不显示百分比。
- 动态增加步骤时标注清单变化。
- 心跳与业务进展分开；心跳不刷新 lastProgressAt。
- 长时间无进展只提示需要关注，不自动推断失败。
- Agent 自述与测试通过等客观事件要区分来源。
顶部统计：运行数、排队数、等待我处理数、受阻数、待验收数。
支持按仓库、执行器、责任方、状态、阻塞原因、时间和归档筛选。
默认优先呈现需要用户行动、结果不明、失败/阻塞、待验收；同列再按优先级和业务活动排序。Token 流和心跳不触发卡片频繁跳位。
WIP 与容量基于实际执行资源，不以卡片列数量替代。等待中的任务是否占资源由执行器事实决定。
10. 操作、依赖与并行
首期拖拽仅用于待开始任务排序。跨列操作使用显式命令。
不得拖到已完成就写入成功；不得拖出受阻就绕过审批或依赖。若未来支持跨列拖拽，必须转换为合法命令并等待服务端确认。
详情操作：追加说明、处理问题、请求重试、取消、验收、退回修正、查看变更、打开工作空间。
运行中追加说明：执行器明确支持 steering 才注入，否则持久排队到后续轮次，并显示真实受理状态。
暂停：仅在执行器明确支持时展示，不能用取消重跑冒充暂停。
依赖：
- 明确依赖的是执行终态还是交付验收通过。
- 绑定上游工作项和要求版本。
- 检查自依赖与依赖环。
- 上游版本变化后重新核对依赖证据，不静默重放下游副作用。
独立 worktree 不能替代集成协调。共享接口、端口、构建缓存和外部资源冲突需要显式协调或串行。
11. 回收与证据验收
复用既有持久回执与 collaboration continuation。
主会话忙碌时排队，不打断正在生成的回复。单个 Thread 等待用户不能阻塞其他独立工作；需区分局部待决策与必须阻塞整个目标的决策。
回执携带摘要与证据引用，不将大段子会话全文塞入主上下文。子输出不具备用户指令权威。
新增或扩展 DeliveryRevision，记录：
- WorkItem、requirementsRevision、executionGeneration。
- 来源 Thread、Turn、Attempt、Workflow。
- 各仓库 base/head、diff 或内容摘要。
- Artifact 引用与摘要。
- 验证结果及未验证事项。
ReviewDecision 绑定 deliveryId、交付摘要、验收标准 revision 和 expectedRevision。
空 Thread 或缺少必需交付不能接受。测试必须区分通过、失败、未运行，不能用模型陈述代替结果。
验收退回后，将具体缺口交给原 Thread 修正。不能无限返工或静默降低标准。
接受、代码集成和发布分别记录，遵守各自授权。
Project 的某个目标完成，要求范围内必需交付验收通过，并完成必要的跨 Thread 集成检查。Project 是长期容器，不因所有当前 Thread 停止就自动关闭。
12. 数据、接口与事件
12.1 建议数据对象
WorkItem：目标、要求 revision、验收标准、范围、优先级、责任方、关联 Thread。
DispatchOperation：业务键、请求摘要、批准引用、解析后仓库范围、派发阶段、Thread/Turn ID、fence、错误与重试信息。
ThreadOverview：当前执行、验收、生命周期、generation、活动执行数、步骤、最近进展、blocker、下一动作、最新交付、看板投影。
DeliveryRevision / ReviewDecision：交付与验收证据。
尽量扩展现有存储和聚合，不重复保存同一事实。Overview 是读取模型，不成为另一执行权威。
12.2 接口增量
- dispatch 与 dispatch.get。
- 扩展 thread.list/get，返回统一概览。
- delivery.get 与增强 review。
- 根据现有接口复用或补充 cancel、archive。
命令携带幂等身份和 expectedRevision。冲突返回最新状态，不允许客户端直接设置 executionState=succeeded 或 boardColumn=done。
归档不能隐式停止运行，清理工作空间也不等于归档。执行未收敛时拒绝归档或清理，并提示先处理活动执行。
12.3 事件与同步
事件至少包含 eventId、作用域、projectSequence、threadRevision、executionGeneration、workItemId、threadId、来源执行、occurredAt、causationId。
覆盖派发受理、执行开始、进展、阻塞、交付、失败、取消确认、验收和生命周期变化。
项目序号由服务端统一分配；不同执行器的原始序号不能直接比较。
初次读取快照及 watermark，再订阅增量。重复事件丢弃，断档或未知 schema 重新取快照。断线重连按游标恢复，超出保留窗口时全量同步。
首期可复用轮询，后续接入事件；两种方式共用同一读取合同。页面是否打开不得影响执行、回收和对账。
12.4 安全与权限
查询、订阅、命令均校验用户、租户、Workspace、Project、父会话与执行范围。后台重新准入时检查当前权限，不能复用过期批准。
概览不广播密钥、原始敏感参数或无权限的子会话内容。失权后停止订阅并清除对应敏感缓存。
13. 代码落点
以下路径相对仓库根目录，实施前确认最新符号与职责。
- components/control-plane/internal/bot/chat/project_thread_tools.go：工具注册与权限边界。
- components/control-plane/internal/bot/chat/project_thread_commands.go：派发、补充与返工入口。
- components/control-plane/internal/bot/chat/project_thread_queries.go：统一概览输出。
- components/agent-runner/internal/agentconversation/thread_create.go：创建与仓库范围。
- components/agent-runner/internal/agentconversation/thread_receipts.go：结果回执。
- components/control-plane/internal/bot/chat/collaboration_continuation.go：主会话异步回收。
- components/agent-runner/internal/agentconversation/thread_lifecycle.go：交付绑定验收。
- components/console/web/src/components/project-threads-board.tsx：抽取面板与卡片。
- components/console/web/src/components/chat-workspace-layout.tsx：分栏容器复用。
- components/console/web/src/pages/workspace-chat-page.tsx：主会话与右侧详情独立状态。
建议前端模块：ProjectThreadsPanel、ThreadKanban、ThreadCard、ThreadDetailPane、ThreadAttentionSummary、统一概览查询 hook。
同步修订 Project ADR，明确普通共享目录会话与独立 Thread worktree 的差异。
14. 实施顺序
阶段 A：统一状态合同和工作台。
修复概览、状态分组和仓库范围，接入常驻右栏、列表与基础五列 Kanban。保证主会话不被替换。
阶段 B：可靠自然语言派发。
实现 WorkItem、DispatchOperation、outbox/reconciliation、幂等、待批准提案和调度策略。
阶段 C：交付验收闭环。
交付版本化、验收绑定、回执代次校验、返工、取消竞争与项目级集成检查。
阶段 D：规模与体验优化。
事件恢复、WIP、注意力排序、依赖展示、费用与周期分析。
A/B/C 共同构成可发布核心版本。不能只有看板就宣称自动协作完成。
15. 验收标准
必须覆盖：
1. 用户不提 Thread，明确独立执行目标仍能正确派发。
2. 简单解释不产生多余 Thread。
3. 续问复用原任务，歧义才澄清。
4. Plan 不执行，confirm_each 批准前不派发。
5. 创建成功、投递失败后恢复至同一 Thread。
6. unknown 先核对，刷新和重试不重复受理。
7. 主会话忙碌时回执不丢、不重复汇报。
8. 一个 Thread 待输入不阻塞其他独立工作。
9. 取消与完成竞争有明确结果和证据。
10. 返工后的旧回执、旧验收不覆盖新代次。
11. 空 Thread 不能验收通过。
12. 新交付或标准变化使旧验收对新版本失效。
13. 仓库选择与实际工作空间范围一致。
14. 独立 worktree 成功不被当成集成成功。
15. 断线后快照/事件正确恢复，旧状态不倒灌。
16. 列表、看板、主 Agent 工具返回一致状态。
17. 关闭面板不停止任务，查看详情不改变主会话。
18. 草稿、滚动、返回和刷新状态正确保留。
19. 拖拽不能伪造完成或解除权限限制。
20. 失权、归档和清理符合数据与执行边界。
自然语言调度使用人工审核样本和真实模型重复测试，不仅测试工具 schema。分别报告单元、集成、UI、真实 CLI/模型 E2E 的验证结果；未执行的检查明确标注。
指标：调度正确率、多余派发率、重复受理率、首投递闭环率、unknown 数量与持续时间、状态展示延迟、回收延迟、阻塞/待验收时长、证据覆盖率、已验收交付总成本。先采基线，再设目标。
16. 未采用的方案
- 要求用户固定说“委派 Thread”：把系统调度责任转嫁给用户。
- 所有消息都创建 Thread：上下文碎片化，增加成本。
- 仅加提示词保证 create 后 send：不能解决崩溃、超时和未知受理。
- 用浮层作为主要 Threads 工作台：遮挡主会话，无法持续观察。
- 用单一 status 同时表示运行、验收、归档：容易误报完成。
- 手工拖动即修改执行结果：破坏状态可信性。
- 重做 Workflow 引擎：与本需求无关，无法优先解决现有断点。
17. 实施会话要求
请先阅读仓库 AGENTS.md、相关 .agents/skills 和最新代码，核对本 ADR 的基线差异；保护现有未提交改动，不覆盖无关工作。
先给出与现有代码对齐的变更清单、数据迁移和兼容策略，再按阶段实施。新增字段和事件需考虑旧记录、旧客户端与灰度回滚。证据缺失的历史记录不能被回填成已验证通过。
不得通过关闭权限检查、扩大执行器权限或绕过审批来完成自动派发。不得重做无关执行引擎，不自动提交、推送、合并或部署。
完成后提供：修改文件、设计差异、测试证据、未验证事项和剩余风险。前端需验证分栏、列表/看板、详情返回、刷新、断线和重复操作场景。
先将本 ADR 作为设计依据核对；如当前代码与基线存在实质差异，明确指出并调整实现计划，不机械照抄旧结论。diff --git a/contracts/agentconversation/v1/collaboration.go b/contracts/agentconversation/v1/collaboration.go
