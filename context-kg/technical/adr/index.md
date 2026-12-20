# Architecture Decisions

* [全链路 Durable Execution 与跨休眠恢复架构](platform-durable-execution.md) - 覆盖五大原生 ACP 运行时、本机连接器、Project Thread、成员协作、Automation `RunJournal` v2 外部长等待与 OAuth 缺授权自动唤醒的三段式 `DurableWait` 原语、状态权威与安全不变量。

* [SkyBot 聊天采用浏览器本地优先副本与持久发件箱](console-local-first-chat-sync.md) - 个人云电脑仍为消息唯一权威，浏览器侧采用有界尾窗只读副本与两段式发件箱并结合控制面增量目录兜底，消除休眠态白屏与输入阻断并保证热路径零写盘。

* [Managed Agents 与标准 E2B 沙箱架构](managed-agents-e2b-architecture.md) - 控制面原生 Agent-Out-of-Sandbox 编排、Task Flow 与 Automations 统一收口标准 E2B 多集群池、ModelProxy 零信任密钥隔离、S3 zstd Transcript 归档与 `external`/`agent-sandbox` 任务模式退役。

* [Embedding 由平台统一管理](platform-managed-embedding.md) - 平台管理模型及凭据，Workspace 无模型配置合同，历史索引保留原绑定与内部读取兼容。

* [生成式 UI 作为正式消息正文](chat-structured-message-content.md) - 生产端维护有序正文、归属与版本，统一持久化、实时更新和聊天呈现，旧工具结果仅在服务端读取边界转换。

* [Skybot 结构化决策采用 A2UI](skybot-a2ui-structured-decisions.md) - 在现有问题与回答生命周期内接入可编辑决策界面，保留原有授权、执行、草稿与历史回放边界。

* [SkyBot 项目派发由 Runner 本地协调](skybot-runner-project-dispatch.md) - 本地派发账本、依赖调度、执行恢复与停止义务，平台审批与授权准备，以及整个作用域的存量兼容；尚未部署。

* [Skybot 在同一可视浏览器中执行受控操作](sandbox-visible-browser-control.md) - 当前会话的显式控制、真实点击标记、人工接管与运行租约，保留独立自动化与正式文件写入边界；部署另行验收。

* [Sandbox 项目本地协调与中心元数据收敛](sandbox-local-project-coordination.md) - 项目文件、Thread、清理与克隆队列由本地协调，中心短事务收敛平台索引，历史任务安全转交；尚未部署。

* [IM 默认执行按用户与群划分 Sandbox](im-user-group-sandbox-execution.md) - 默认私聊使用 User Sandbox、共享群使用 Group Sandbox；资源归属、管理权和个人模型凭据分开，明确解散才销毁；存量迁移与真实渠道、模型及集群验收待完成。

* [编排节点执行模式与环境实际值](agent-orchestration-modes-and-environment-values.md) - Automation、Task Node 与 Task Flow 默认直接配置（Prompt/Skill/MCP/Model）并与按需雇佣 Employee 严格互斥；环境只维护名称和实际值，保持个人与工作区隔离。

* [项目主会话持续输入与独立停止](project-main-continuous-input.md) - 持久普通输入交给同一原生执行、冻结来源与回复分段，以及主协调轮和后台Thread的独立生命周期；尚未部署。

* [Projects 协调与执行的运行时边界](projects-coordination-runtime.md) - 权威协调身份、持久工作级异步、有界召回与基于业务证据的进展监督。

* [平台内置能力始终可用，不设开关](platform-builtin-capabilities.md) - 平台知识、任务与项目能力通过直连工具与内置 CLI 始终可用、不设启停开关，市场与 Gateway 保留官方远端服务独立企业策略。

* [Workspace 看板按权威来源组合指标](workspace-dashboard-source-projections.md) - 工作、Run、员工贡献证据与 MR 各自的授权、时间和缺失语义，以及有界 MR 缓存对账。

* [Sandbox 作为 Agent 执行边界](sandbox-agent-execution-boundary.md) - 移除内部 writer/Bubblewrap 和专用 seccomp，保留现有 Sandbox、任务与文件 API 行为；部署另行验收。

* [自动化通知复用个人 OAuth 与 IM 消息构造](automation-notification-oauth-and-messages.md) - 共享应用定义、执行者本人授权、目标 origin 与定义版本绑定，以及既有队列中的原生文本模板。

* [Connector 事件与 tracker Connector](connector-events-and-tracker-connectors.md) - 平台全局 Webhook、独立回调端口、按工作区精确过滤扇出，以及 Linear/Jira tracker Connector 的认证与升级边界。

* [平台 Bot 命令复用 Automation 事件](platform-bot-automation-command-events.md) - `/automation` 精确子命令、实际平台来源、发言者执行身份和持久原消息回执。

* [Console 状态变化以 SSE 通知并按需 Pull](console-state-notifications.md) - SkyBot 共享状态流、持久版本恢复、开发机权威及生产者能力门槛；本地实现与正式部署证据分开。
* [Console Chat 统一采用 assistant-ui](console-chat-assistant-ui.md) - 四类正式 Chat 的消息与 Composer 原语统一；Fusion 保留后台状态、持久队列、权限和业务组件。

* [Console 通用基础控件采用 TDesign、对话保留 assistant-ui](console-tdesign-base-ui.md) - tdesign-react 1.18.5 落位、CSS 分层与 token 桥接、主题双属性、原生元素加类名配方；因 TDesign 无 ARIA/focus trap，交互型浮层与选择器保留 Radix 行为、TDesign 只提供视觉基线。

* [原生 CLI 运行时的上下文观测数据来源与采集合同](native-runtime-context-observation.md) - 草案：Claude/Codex/Pi 的分层取数、能力声明、归一化记录与内容治理；未实施。

* [Projects 主 Agent 自动协作、Thread 工作台与 Kanban](projects-agent-threads-kanban.md) - 可靠派发、主会话常驻工作台和版本化证据验收的 Proposed 设计依据。

* [IM 群协作讨论、调研任务与报告交付](im-group-collaboration-work-and-delivery.md) - 全员讨论收录、发起人执行、统一任务列表、群工作卡和版本化原生文档。

* [群附件任务先受理与独立材料版本](im-material-analysis-lifecycle.md) - 群请求先受理、材料后台处理、独立版本和来源清理责任。

* [员工直接维护当前配置](employee-current-configuration.md) - 独立当前配置、模板复制、稳定员工身份及执行启动快照；不提供员工绑定版本与升级。

* [Fusion Bot 主导的 Web 与 IM 自动角色协作](fusion-bot-led-web-im-collaboration.md) - 固定 RootBot、个人角色配置、会话与 Work 上下文路由、双端同步、人为分享、成员生命周期和版本化交付的完整技术方案。

* [Agent Hub 当前只托管 Fusion 角色](agent-hub-managed-roles-only.md) - 当前目录与新接入只开放托管角色，关闭 A2A 新推荐并保留历史资产、推荐与会话执行。

* [智能助手与 IM 待处理及交付技术详设](assistant-im-interaction-technical-design.md) - 待实施技术合同：Web/IM 平等交互与通知；按架构、数据、来源、API、执行恢复、渠道接入、迁移及验收组织。

* [Web Bot 与 IM Bot 一致的待处理及交付体验](notification-im-attention-and-delivery.md) - Web 复用智能助手的设计草案：明确事项范围、面板交互、证据、跨端状态、恢复及分阶段验收。

* [Fusion Dynamic Workflow 最终设计与实施方案](fusion-workflow-generation-reliability.md) - 单一设计基线：Spec、可靠生成、独立 worktree 最终集成、Task 闭环与评测验收。

* [Control Plane 按现行产品能力组织模块](control-plane-product-module-boundaries.md) - 当前产品分层已推进至混合仓库、访问HTTP、共享执行、资产权威与启动装配拆分；补充 Agents 取消意图与真实终态，记录旧助手实存消费者和恢复边界。

* [Flow Template 与 WorkNode 创作协议](fusion-flow-worknode-design.md) - 当前生成可靠性、资产发布与助手编辑边界，统一指向 Fusion 最终实施合同。

* [Pi 原生运行时](pi-native-runtime.md) - Pi 1.4.0 原生 CLI、ACP 桥与平台隔离配置。

* [System Skill 源码权威与动态物化](system-skill-source-and-sandbox-injection.md) - 默认技能分发、CodeGraph 平台指令、显式 Release 等价归并、原生配置与验证边界。

* [Fusion Bot 与 Workflow 执行及提问联动](workflow-chat-questions.md) - Task/WorkNode 深链、同一持久问题、执行代次与幂等回答、回执及紧凑展示。
* [开发机 Agent CLI 平台 Profile 与安全物化](development-agent-cli-profile-and-materialization.md) - 模型与 Adapter 支持协议交集选择、平台配置、凭据解析与不可变 Plan。

* [Fusion Bot 首次使用与个人环境初始化](fusion-bot-first-use-onboarding.md) - 可配置的按需初始化、页面 Terminal、重复创建保护与会话就绪边界。

* [SkyBot 实时语音退役](skybot-realtime-voice-retirement.md) - 实时语音链路、平台设置与专属合同移除，保留历史数据和其他音频能力。

* [飞书会话控制卡与 Agent 交互](lark-conversation-control-cards.md) - 独立控制卡布局，以及模型、协作、上下文、持久提问与恢复投递的实现合同和验收边界。

* [平台 Bot 指令与持续会话](lark-platform-bot-commands.md) - 默认群主消息流、显式单次/全局话题策略、持久指令及 CardKit 流式回复与恢复；群按发言者 Workspace 路由。

* [飞书与 Lark Agent Chat 卡片及权限](lark-agent-chat-cards-and-authorization.md) - 私聊/群聊逐次鉴权、平台助手回答操作与流式卡片，以及保持现有部署的 IM 源码分层。

* [Workspace Agent 与全局助手页面帮助](workspace-agent-chat-orchestration-and-memory.md) - 每轮页面快照、设计绑定、只读资源诊断与开发机 ACP Runtime 边界。

* [采用原生 Go Fusion Agent Memory 并彻底退役 Mem0](fusion-agent-memory.md) - 在控制面同进程内以 PostgreSQL STORED TSVECTOR 与虚文件分层树替代 Mem0 与 pgvector，保持单二进制部署并复用平台模型配置。
* [AgentBot 个人项目与多会话并行](bot-personal-projects.md) - 固定共享目录、独立原生会话、项目记忆版本、人工中断与长时 Thread 检查提醒。

* [FusionBot 项目 IDE 与文件协作](fusionbot-project-ide.md) - 原版 code-server 懒启动、窗口绑定、选区引用及多根 Workspace；预览决策见路径预览 ADR。

* [个人开发机直接运行工具进程](personal-development-direct-processes.md) - Git、IDE、终端和 Agent 工具直接执行，保留外层环境、平台访问与文件冲突边界。


* [Fusion 命名与升级](fusion-naming-and-upgrade.md) - 项目标识、存量升级及当前 Console 显示名称。
* [Console 前端设计规范](console-frontend-design-system.md) - SkyMythos.ai 公司 Logo、当前导航、Sandbox 云主机布局、共享组件、仅桌面端硬约束与桌面验收合同。

* [Sandbox Gateway 接入与路由](sandbox-gateway-task-routing.md) - Web/WebSocket、页面 Terminal 和 Runner gRPC 的统一接入职责，原生 SSH 暂不支持。

* [Component-first 单仓架构](component-first-monorepo-architecture.md) - 按运行责任和依赖边界组织核心组件与独立 Provider Module。
* [Sandbox Provider 进程隔离与同仓治理](sandbox-provider-plugin-architecture.md) - Kubernetes 内置 Agent Sandbox 仅用于个人云电脑与群沙箱；Task/Automation 统一收敛至标准 E2B（见 Managed Agents ADR）；进程外 external/Cube/OpenSandbox 已退役。

* [知识库控制台、使用质量与图谱设计草案](knowledge-console-quality-graph-design.md) - 对照五云提出目录、详情、评估口径与实体证据图谱；分库归因与新增能力保持待实施。

* [Marketplace 定义导入与运行配置边界](marketplace-asset-ownership-promotion.md) - 定义来源、模板执行库、个人凭据和运行配置快照。

* [AgentExecutionManifest 合同](agent-execution-manifest-yaml.md) - 冻结执行定义、用户可选执行时限与 Sandbox 服务边界。

* [ACP Stage Agent Runtime 与 Runner 持久执行态](acp-stage-agent-runtime-and-runner-state.md) - 冻结 ACP Runtime、模型协议、按分支拉取代码与 SQLite Runner 恢复合同。

* [Agent 动态编排与 Flow 市场固化生命周期](agent-generated-flow-lifecycle.md) - 规定 Agent 生成 Flow、Release 固化、Preflight 与任务快照生命周期。

* [Agent Hub、A2A Agent Card 与 Role Agent 协作边界](agent-hub-a2a-role-agent-collaboration.md) - 定义 Agent Hub 身份与自定义显示名称、用户 @ 直接派活、独立 CLI 成员会话、推荐确认、固定 Release、记忆、身份随行学习 Skill 与企业 IM 边界。

* [Agent Runner 能力归属、运行生命周期与 Automation 命名](agent-runner-module-boundaries.md) - 定义 Runner 的 Cobra 入口、启动装配、类型化会话接口、Automation 执行应用层、唯一 journal 与存量升级边界。

* [Agent Session 轻量代码工作台](agent-session-code-workbench.md) - 在现有 Agent Bot 中组合文件树、可编辑 Monaco、多标签草稿及文件选区引用，保存写入同一个个人开发机目录。

* [Agent 通用结构化提问与执行等待](agent-user-question-and-wait.md) - 记录已确认的提问行为、ACP 与注入工具接入差距、问题和等待分离的设计及验收条件。

* [Agent 会话统一日志与可重建 SQLite 投影](agent-conversation-journal-and-projection.md) - 有校验的事务文件日志、批量持久化、有界 ACP 排队与迁移恢复合同。

* [AgentBot 开发机会话存储与 Assistant 分责](agentbot-development-local-conversations.md) - 个人 AgentBot 的本地持久化与 gRPC 执行边界；事务权威按统一日志决策，GroupChat 共享权威另行设计。

* [ApiGo 模型目录能力识别](apigo-model-discovery.md) - 按 Gateway 地址解析 ApiGo 容量、协议与明确的 USD 单价，回填可编辑草稿并保留通用目录兼容性。

* [Agent Automation 独立 Agent DAG](automation-task-orchestration.md) - 定义 Agent Automation 的 Definition、Revision、Run、DAG 与 Runner 执行边界，并说明存量协议和数据兼容。

* [Backend TDD 需求到 MR 治理交付合同](backend-tdd-governed-delivery.md) - 定义 Backend TDD 从需求冻结到受控 PR 或 MR 交付的治理合同。

* [AgentBot Chat 与 Workflow 规划执行联动](bot-chat-workflow-orchestration.md) - Chat 负责交付意图与计划确认，已有 Workflow Task 负责受治理的规划执行，并通过持久提案回执关联当前会话。

* [内置 Embedding 网关部署初始化](builtin-embedding-gateway-bootstrap.md) - 部署时复用运行时 Secret，幂等初始化平台网关与加密凭据。

* [Community Edition 可观测性默认交付](community-observability-default-delivery.md) - 规定 Community Edition 可观测性组件、许可边界与默认交付拓扑。

* [Fusion 桌面工作台体验](console-workspace-experience.md) - 定义 Workspace Console 的桌面信息架构与任务工作台交互边界。

* [企业身份与文档连接器边界](enterprise-identity-document-connectors.md) - 划分企业登录、内容授权、连接器同步与 Sandbox 委派凭据边界。

* [Console HTTP Query/Command API 与 JSON-RPC 原子退役](http-query-command-api.md) - 规定 Console 控制面以 OpenAPI-first 的 GET Query、POST Command、统一响应 envelope 与 SSE 全量替换 JSON-RPC。

* [Coding 端到端 Flow 智能编排思想与粒度规范](intelligent-flow-planning-granularity.md) - 以可验收交付和协作收益划分 WorkNode，区分冻结 DAG、节点内自治与未来受治理重规划，并记录 Planner Skill 接入、代码推进保护和验收边界。

* [知识质量 OTel、Skill 完成上报与 Hooks V1](knowledge-quality-otel-hooks.md) - 设计通过标准 OTLP 将知识检索、使用反馈与异步评估接入 GreptimeDB，并贯通可配置的执行阶段与知识优化闭环。

* [Kubernetes Helm 三环境部署与数据库选择](kubernetes-helm-environments.md) - 统一 local、aliyun、aws 的应用交付，明确 PostgreSQL 自动内外部选择、GreptimeDB 持久化、无域名 ACK 验收及可选 Caddy TLS edge 边界。

* [Lark 文档同步、扫码登录与 Agent Session 通道](lark-knowledge-agent-integration.md) - 定义 Lark 多文档根同步、扫码 LoginChallenge、长连接消息通道和 Thread 到 Agent Session 的本地权威边界。

* [个人开发机唯一身份与持久化工作区](personal-development-environment-persistence.md) - 定义单 Organization 部署内每用户唯一开发机、PVC 数据身份、可恢复生命周期和用户确认的受管镜像升级。

* [Knowledge 保存与 Agent Memory 边界](knowledge-save-and-chat-capture.md) - 确立知识文档保存即发布、索引串行与 Bot 聊天主动沉淀的边界。

* [Runtime Snapshot、Restore 与 Fusion Resume](runtime-snapshot-restore-stage-resume.md) - 定义 Runtime 归档、跨 Runtime 恢复与统一 Fusion Resume 合同。

* [Sandbox 模型与 Git 直接出站边界](sandbox-direct-egress-boundary.md) - 规定 Task Sandbox 与个人开发机直接访问冻结模型和 Git 目标，同时保留平台授权、注入、生命周期及入口控制。

* [Sandbox 内 DAG 与 Stage 运行时](sandbox-local-dag-runtime.md) - 保留首版 Sandbox DAG、Artifact 与安全执行边界，并标记已替代的运行时部分。

* [单 Organization 的 LightRAG 数据面与模型运维](single-organization-lightrag-runtime-and-model-operations.md) - 固定一个 Organization 一个 LightRAG 实例、每知识库独立 Namespace、实时授权和 AI Gateway 模型边界。

* [Skill Marketplace 多来源供应链](skill-marketplace-supply-chain.md) - 定义 Git、ZIP 与平台编辑器的 Skill Bundle 编译、发布和物化供应链。

* [官方 Flow 与 WorkNode YAML 导入合同](system-workflow-yaml-import.md) - 定义官方 Flow 和 WorkNode YAML 导入、Draft、Release 与 latest 解析合同。

* [Fusion 可观测性完整技术方案](task-agent-observability.md) - 统一执行/WorkNode/Agent/Trace 交互、OTel 关联、指标费用、存储权限、完整性与分期验收，并区分实现、原型和待建设能力。

* [三类执行统计统一存入 GreptimeDB](execution-statistics-greptimedb.md) - 统一 Bot、Task、Automation 的统计事实、持久化确认和授权查询边界。

* [冻结任务创建恢复与运行环境退役](task-creation-runtime-recovery.md) - 定义启动凭据失效、受管镜像更新和不确定 Start 响应下的安全恢复边界。

* [Task 内嵌 Agent IDE 与 ACP 会话所有权](task-embedded-agent-ide-and-acp-session-ownership.md) - 记录 Task ACP 会话所有权、安全边界及已替代的内嵌 Webview 历史方案。

* [自动化审批等待复用运行恢复](automation-approval-waits-reuse-recover.md) - 开始前审批在节点边界持久等待，批准后用现有的运行恢复继续，不改共享调度器。
* [自动化运行环境跟随节点，不跟随触发器](automation-environment-follows-node.md) - 定义有默认环境，节点可以覆盖；准入为每个环境冻结快照，删除前检查使用方。
* [停用 Agent Cowork 助手，由 Fusion Bot 替代](agent-cowork-assistants-retired.md) - 助手退出产品；编排自己持有群绑定和定时；Worker 只运行编排 Run，不再承载助手会话。

* [Sandbox 运行配置收敛为平台统一管理](workspace-sandbox-runtime-overrides.md) - 平台运行配置与成员独立管理，Workspace 覆盖写入和解析优先级退役，保留历史记录与隔离。

* [Fusion Bot 路径预览](fusionbot-path-preview.md) - 单一 Console 域名下的 HTML 文件与 Web 端口预览合同及信任边界。

* [云 Sandbox 唯一执行模式](cloud-sandbox-only-execution.md) - 只开放平台管理的云端执行，保留个人环境单例和历史本机资源边界。

* [Projects 工作台恢复与执行资源边界](projects-workbench-recovery-boundary.md) - 定义跨存储持久投影、真实容量和证据统计的实施边界。

* [平台内置业务能力采用内置 CLI 与 System Skill](platform-builtin-cli-and-system-skills.md) - 平台知识、任务与项目能力在沙箱与执行节点统一通过内置 `skymythos` CLI 和 System Skill 提供，撤销 Marketplace `builtin_mcp` 集成。

* [平台助手通过内部 A2A 委托 Sandbox 诊断](platform-sandbox-diagnostic-a2a.md) - 平台与现场分工、权威 IP 直连、内部 mTLS、原生只读诊断和持久证据边界。

* [Lark 官方 CLI 与 Skills](lark-official-cli-skills.md) - 官方业务命令与 Skills，Fusion 保留本人授权、执行隔离和协作交付。

* [Projects 协调与执行的运行时边界](projects-coordination-runtime.md) - 权威主会话角色、有界召回与持久监督。

* [Sandbox 执行边界](sandbox-agent-execution-boundary.md) - 外层 Sandbox 统一承载执行边界，删除重复 writer 隔离。
* [原生 Harness 依赖方向](native-harness-dependency-direction.md) - 业务声明端口，驱动实现原生协议。
