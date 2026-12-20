---
type: Architecture Decision
title: AgentBot 个人项目与多会话并行
description: 定义个人 Project 的固定目录、共享项目记忆、独立会话运行及并发冲突边界。
tags: [agentbot, project, conversation, memory, concurrency]
status: stable
updated: 2026-11-04
sources:
  - id: conversation-directory
    resource: /components/control-plane/internal/bot/workspace/service.go
    title: 会话与项目工作目录解析
  - id: project-identity
    resource: /contracts/agentconversation/v1/projects.go
    title: 个人 Project 与项目记忆合同
  - id: agent-learning
    resource: /components/agent-runner/internal/agentlearning/store.go
    title: 现有 Workspace 经验与 Agent 通用 Skill 存储
  - id: skybot-run-request
    resource: /components/control-plane/internal/bot/chat/local_request_preparer.go
    title: SkyBot 无整轮期限的本地执行请求
  - id: thread-supervision
    resource: /components/agent-runner/internal/agentconversation/thread_supervision.go
    title: 长时 Thread 的主会话检查回执与人工提醒
---

# AgentBot 个人项目与多会话并行

2026-09-18 用户确认：个人 Agent 会话支持当前 Workspace 下的个人 Project，在固定文件夹内创建多个会话，共享项目文件与记忆，多个会话必须能同时执行。用户认可共享实际目录、独立会话运行，以及文件冲突与记忆并发更新分别处理的方案。此前产品材料称这块体验为 Cowork；2026-09-29 统一按 AgentBot 与 Agent Session 表达。本文记录已确认设计和实现合同；`stable` 表示决策稳定，部署状态与真实模型验证单独记录。Runner 能力归属见 [Agent Runner 模块归属](/technical/adr/agent-runner-module-boundaries.md)。

## 领域与归属

Project 是 User 在当前 Workspace 下的长期工作对象，拥有固定目录、项目说明、共享项目记忆和会话集合。首版仅该用户的会话共享，不自动向 Workspace 其他用户开放。Project 不要求 Git 仓库，也可承载文档与研究资料。

| 对象 | 所有内容 | 边界 |
| --- | --- | --- |
| Project | 目录绑定、项目说明、项目记忆、会话关联 | 归属 User 与 Workspace，使用稳定 ID；路径和名称不是授权凭据 |
| Conversation | 聊天历史、Agent/模型配置、原生会话上下文 | 同项目会话仍相互独立；共享项目不继承另一会话的审批或执行权限 |
| Turn / 执行 | 输入、状态、审批、事件和执行生命周期 | 各会话独立启动、取消与恢复；沿用同会话内部顺序合同 |
| 项目记忆 | 带来源与版本的项目事实、决策、有效经验及问题线索 | 不等于完整聊天记录、个人通用偏好或 Agent 通用 Skill |

会话引用所属 Project；服务端验证 User、Workspace 与目录环境绑定。既有权限边界继续有效，加入项目不能扩大文件或工具授权。

## 文件与运行目录

普通 Project 会话默认在同一个项目实际目录工作，不自动复制目录，也不强制创建 worktree。主 Agent 派发的持久 Thread 是单独的工作模式：每个 Thread 持有独立目录和所选仓库 worktree，创建时冻结项目资料、约定与记忆；后续同目标补充和返工复用该 Thread。普通共享目录会话写入文件后，同目录的其他普通会话下一次读取可见实际内容；独立 Thread 沿自己的工作区读取。已经进入模型上下文的旧内容不会因文件变化自动更新，修改前需要重新读取相关内容。

原生 Session ID、CLI 私有状态、审批和恢复元数据仍按会话保存，不能因 cwd 相同而复用同一原生上下文。目录绑定需要同时识别执行环境和规范路径，单独一个路径字符串不能区分不同机器上的同名目录。独立 Thread 的文件修改不会自动出现在项目共享目录，也不会自动集成到其他 Thread。worktree 隔离不消除共享接口、端口、缓存及外部资源冲突；代码集成与发布仍分别遵守授权。详见 [Projects 自动协作设计](/technical/adr/projects-agent-threads-kanban.md)。

文件浏览、上传、仓库操作与执行 cwd 必须通过一致的项目目录解析结果访问，避免界面展示项目文件而 Agent 仍写入旧会话目录。

## 并行与冲突

首版必须允许同项目两个或更多会话真实重叠运行。不得因同目录已有运行中的会话而把整个项目串行化；一个会话等待审批、用户输入或被取消，不阻塞或取消其他会话。此要求不意味着无限并发，运行容量限制应显式呈现，不能用隐藏的同目录互斥实现功能。

受控编辑使用读取时的基准内容或版本校验；发现内容变化时返回冲突，重新读取并合并后再提交。校验与受控提交须保护自身并发窗口，不能把无同步的“先比较再写入”称为原子冲突保护。

原生 CLI、终端命令及外部进程可绕过受控编辑接口直接写文件。仅给文件编辑工具加锁无法保证这些写入不覆盖；共享目录模式不承诺任意并发写入无冲突。共享 Git 分支、index、reset、构建输出与应用端口同样可能相互影响。需显示其他运行会话和近期变化，并对可观测的冲突作明确反馈；只能对可确认的操作记录来源，文件监听本身不能证明修改来自哪个会话。

## 项目记忆

项目说明提供长期目标与约束；项目记忆按相关性加载，不将项目所有历史聊天全部注入。会话历史独立保存，同项目相关历史可按需检索，并携带来源且作为参考材料。正在运行的一次模型调用不原地替换上下文，后续轮次装配时纳入适用的新记忆。

自动提炼保留来源会话、轮次与版本，区分已有事实、决策和未验证线索；支持编辑、停用与删除。记忆采用独立条目并发新增，修改通过版本检查及事务提交；冲突结论保留来源与冲突状态，不按最后写入者静默覆盖，也不让多个会话重写同一整份摘要。重复提炼不得生成重复条目，后台重试不得复活已删除或停用的记忆。

项目内容按 User、Workspace、Project 过滤。既有按 Workspace 保存的经验不能无来源依据自动归入任一 Project；引入项目后，不能继续把同 Workspace 的其他项目经验当作本项目经验。个人通用偏好、Agent 通用 Skill 与发布版 Skill 延续各自合同，具体项目经验不自动晋升为通用内容。

## 产品交互与生命周期

2026-11-02 用户确认：SkyBot 主会话与子 Thread 不设置固定整轮执行时长上限。执行可以持续到完成、真实故障或用户明确停止；运行过久本身不能成为自动取消、判失败或重跑的理由。此决定替代旧 Agent 会话默认 30 分钟的墙钟期限，不改变 Task / Flow 独立预算或单次模型、网络、工具调用的超时合同。实现以 `RunRequest.TimeoutSeconds=0` 表达无整轮期限；人工取消、权限撤销与服务关闭的生命周期仍有效。

受管执行 Thread 长期没有可信进展时，监督同时向主会话投递内部检查回执和简短的可见提醒，保留对应 Thread 入口并明确仍在运行，由人检查和决定是否中断。复用现有 15 分钟进展门槛、同证据去重及单代次最多 3 次、间隔 30 分钟的提醒节流；这些是通知条件，不是执行期限。活跃 Turn 的模型和工具授权随状态核对续接，结束或撤权时释放；持续无法确认活动状态的授权按连接故障回收，不以业务进展或任务总时长作为续接条件。

AgentBot 工作台左侧在项目下组织会话并提供新建会话；项目展示运行会话数，会话分别展示运行状态。会话顶部显示项目与目录；右侧文件面板展示共享文件、近期变化及可确认的来源。项目设置管理名称、说明、Git 仓库与归档；项目记忆不在项目设置中配置调整，已有记忆引用通过独立记忆视图定位。

创建项目可选择已有目录或新建目录，绑定选定执行环境。目录不可用时明确报错，不能静默切换其他目录继续执行。删除会话保留项目文件与已经沉淀的项目记忆；原始来源删除后应标明来源不可访问，避免悬空链接冒充可复核证据。移除项目默认保留磁盘文件，文件清理是独立明确动作。

## 一个 Project 内批量添加 Git 仓库（2026-09-26）

用户确认一个 Project 可以包含多个 Git 仓库，批量添加不等于批量创建独立 Project。仓库位于该 Project 的 `repositories/<directory>`，同项目会话共享实际目录和上下文边界。Project 没有会话时也应允许仓库操作，不为管理仓库创建空会话。

项目设置提供已添加仓库与后台克隆状态；添加弹窗支持个人已授权连接下的多选仓库，以及每行一个 HTTP(S)/SSH URL。每项可指定分支和目录名，提交前检查地址、同批目录冲突和已知现有目录，服务端继续负责最终校验与禁止覆盖。

每个仓库拥有独立克隆请求身份与执行结果。部分成功时保留成功项、失败项及输入；重试只提交未确认项，同一内容复用原请求身份。排队或任务已接受不表示仓库已克隆完成，设置中展示真实后台状态。归档项目禁止新增仓库。

后台克隆命令由控制面 PostgreSQL 持久化，Project 元数据与目录仍以用户运行环境为权威，不迁移或复制项目。任务保存机器身份；执行时重新校验用户、Workspace、Project 和归档状态，再路由到原机器。旧会话克隆沿用既有运行环境队列，新 Project worker 不接管历史会话任务。

项目记忆编辑从设置移出，不删除项目记忆或改变自动召回/沉淀合同；旧 `project` + `memoryId` 引用由独立记忆弹窗承接。原实现与验证记录位于历史任务 Review；该本地任务目录已退出版本化知识库，当前合同以上述代码来源及本页为准。

## 实现归属与兼容边界

个人开发机的 `agentconversation.Store` 保留项目元数据与会话绑定的 SQLite 权威；项目记忆由控制面接入 Mem0，正文、向量及历史复用 PostgreSQL；Runner 使用经用户授权的 HTTP 后端，旧记忆不迁移、不作为运行回退。控制面复用已认证的 gRPC 项目代理并重新校验 User/Workspace；记忆的持久化与人工修订以[Mem0 记忆运行合同](/technical/memory-runtime-contract.md)为准。现有平台 `project.Project` 不双写这些数据。项目创建调用运行时目录解析器，成功准备目录后再提交元数据；项目以稳定 ID 定位，变更携带幂等键，设置和记忆编辑使用期望版本。查询实时投影运行 Turn 数和记忆来源可访问性，不相信客户端提交的投影。

HTTP 提供项目列表、创建、设置更新、记忆列表、新增编辑和删除；OpenAPI 同步生成 Go 和 Console 客户端。归档通过设置更新完成：现有运行不中断，禁止新增项目会话，已有关联与文件保留；恢复归档后可再创建会话。根目录创建后不可直接修改，旧会话不能通过更改 projectId 迁移。

首版项目入口使用个人开发机，默认目录 `/workspace/projects/<workspaceId>/<projectId>`；显式指定的目录必须已存在，并限定在该 Workspace 的 projects 根下，目录中的符号链接不用于扩大授权。执行时目录缺失明确失败，不能重新创建空目录伪装恢复。CLI HOME、原生 Session 与成员状态留在各会话私有目录。文件面板的 project 范围对应实际项目根，其余资料/仓库/产物子目录仍兼容。

主会话通过下一 Turn 的上下文装配读取项目说明和有效记忆；引用内容有预算、ID、版本和来源。`project_memory_recall` 与 `project_memory_remember` 固定当前用户、项目、会话和 Turn，工具每次执行继续检查当前授权。自动记忆使用稳定内容身份，重复轮次不能绕开同条记忆的版本或删除墓碑；不同结论各自保留，不静默覆盖。此能力由 Agent 在任务执行中调用，不引入后台全文聊天蒸馏器。

协作成员的项目经验按 User/Workspace/Project 隔离；旧空 ProjectID 的 Workspace 经验不自动进入项目，同 Agent 的通用 Skill 延续独立共享合同。无项目旧会话维持原目录、历史与学习范围。删除来源会话保留项目记忆，并将来源投影为不可访问；移除或归档项目不删除磁盘文件。

本机 Connector 已移除按目录锁住整轮执行的互斥，并验证同根会话并行。但本次 Projects CRUD 和目录选择尚未接入 Connector 设备，不能把 Connector 并发测试等同完整本机 Projects 交付。持久 Thread 已复用独立 Git worktree，与普通共享目录会话分别建模；旧会话历史迁入、跨会话全文历史搜索、文件修改来源自动归因与多命令 Git 协调仍为独立能力。

## 验收合同

1. 同项目两个会话在真实 Runtime 中运行时间重叠，且原生 Session ID 与上下文独立；等待审批或取消其中一个不影响另一个。
2. 会话 A 新建/修改文件后，B 下一次读取取得实际内容；Console 文件操作与两个执行 cwd 指向同一目录。
3. 两个受控编辑基于同一旧版本修改，后提交者收到冲突且不会静默覆盖。原生命令覆盖的限制另行验证与披露，不用工具接口测试替代。
4. 记忆并发新增不丢失、并发修改不静默覆盖；重复提炼幂等；停用与删除后重试不复活；后续轮次采用有效新版本。
5. 同用户跨 Project、跨 Workspace 以及跨用户无法召回本项目私有记忆或越权访问文件；通用 Skill 的独立复用规则不受破坏。
6. 重启后项目关联、文件、记忆与独立原生上下文可恢复；恢复失败明确呈现，不自动重放已可能产生副作用的执行。
7. 无项目旧会话仍保持原目录与历史；删除会话不误删项目文件；移除项目默认不删除磁盘文件。
8. 前端执行共享组件合同、相关页面测试、TypeScript 和 production build，并按当前桌面规范在 1024/1440/1920px 验证项目导航、并行状态、共享文件及冲突反馈；涉及超宽布局时追加 2300px。

2026-09-26 实现曾完成定向测试和生产页面夹具验收；原任务 Review 已转为本地工作资产，不再作为知识库入链。本次未部署共享环境，受控运行夹具不等同真实模型业务 E2E。

## 相关决策

- [产品策略与领域模型](/business/product-strategy-and-domain-model.md)
- [Agent 会话、Assistant 与 Memory 边界](/technical/adr/workspace-agent-chat-orchestration-and-memory.md)
- [Agent 身份与通用学习 Skill](/technical/adr/agent-hub-a2a-role-agent-collaboration.md)
- [Knowledge 保存与 Agent Memory 边界](/technical/adr/knowledge-save-and-chat-capture.md)
- [云 Sandbox 唯一执行模式](/technical/adr/cloud-sandbox-only-execution.md)
