---
type: Runtime Contract
title: Projects 持续输入、协调与进展监督
description: 定义主会话持续输入、真实处理状态与来源、独立停止、注意力隔离及工作协调边界。
tags: [projects, main-input, steering, coordination, attention, thread, loop, recall, supervision, runtime]
status: stable
updated: 2026-11-25
sources:
  - resource: ../../components/control-plane/internal/bot/chat/project_thread_tools.go
    title: 项目协调工具与执行交接
  - resource: ../../components/control-plane/internal/bot/chat/project_coordinator_tools.go
    title: 主会话协调角色白名单与路由提示
  - resource: ../../components/control-plane/internal/bot/chat/project_runtime_catalog.go
    title: 项目运行器与兼容模型只读目录
  - resource: ../../components/control-plane/internal/bot/chat/project_work_recall.go
    title: 工作目录召回
  - resource: ../../components/agent-runner/internal/agentconversation/thread_supervision.go
    title: Runner 进展监督
  - resource: ../../components/agent-runner/internal/agentsession/thread_pass.go
    title: 原生 Thread 同 Turn 有界推进
  - resource: ../../components/control-plane/internal/bot/chat/native_thread_loop.go
    title: 开发机直连的可信能力装配
  - resource: ../../components/control-plane/internal/bot/chat/main_input.go
    title: 权威主会话持续输入与专用停止
  - resource: ../../contracts/agentconversation/v1/main_input.go
    title: 持久输入回执与六种状态
  - resource: ../../components/agent-runner/internal/agentconversation/main_input.go
    title: 输入原子登记与活动执行配置校验
  - resource: ../../components/agent-runner/internal/agentconversation/main_input_segments.go
    title: 原生消费边界与助手分段消息
  - resource: ../../components/control-plane/internal/bot/chat/main_input_source.go
    title: 已消费输入的权威来源选择
  - resource: ../../components/console/web/src/pages/workspace-chat-page.tsx
    title: 主会话发送、状态与历史恢复交互
---

# Projects 持续输入、协调与进展监督

2026-11-02 新增的持续输入、分段来源及主会话专用停止已在本地分支实现并完成分层验证，尚未部署。本文不表示既有个人 Runtime 已升级；真实外部模型业务效果与发布后验收仍需单独记录。

## 职责与运行边界

项目固定主会话、执行 Thread 与专职 Employee / `Task Flow` 构成三层协同模型：
- **项目固定主会话（Orchestrator/Router）**：负责目标理解、轻量侦察直答、分歧澄清、单/多 Thread DAG 编排、依据证据把关验收与综合收口汇报。允许使用只读工具（`ls/find/grep/read`、项目记忆、`project_work_recall__v1`、`project_runtime_catalog__v1`）做有界快速探针以当场回答评估或轻量疑问，允许路由工作区匹配的专职 Employee（`fusion_role_*` / `role_agent_*` / `agent_hub_recommend`）异步协同把关，但仍禁止主会话直接执行命令、写入文件、启动 `Task Flow`（`prepare_workflow__v1`）或呼叫 `@平台助手` 排查当前项目的派发状态。协调角色根据当前用户、项目和主会话的权威绑定推导，客户端字段或提示词不能把普通会话提升为主会话。
- **执行 Thread（二级规划与分支协作）**：在独立工作目录与 Git worktree 内承担深入调研、代码实现、测试、发布前准备与交付证据；收敛任务直接交付，复杂多阶段工程可先调查代码事实后再使用已装配的 `prepare_workflow__v1` / `start_workflow__v1` / `get_workflow__v1` 规划推进 `Task Flow`，需要专项把关时可在当前分支 worktree 内协同专职 Employee，吸收意见后再向主会话返回交付。
- **原生与平台隔离**：原生运行配置收紧主会话的命令及文件写工具；角色参与进程复用指纹，恢复既有会话时也适用。平台工具保留查询、项目调度、记忆、专职 Employee 委派及必要的人机决策动作，不允许经同步执行工具绕回主会话。普通 Quick Chat、讨论与执行 Thread 延续原执行能力，原授权和动作模式不变。

Control Plane、Runner 与 Pi 适配器需要同步升级。已有旧运行镜像不能因控制面已经更新就被视为具备原生工具隔离能力。

## 代码变更与 PR/MR 交付

代码变更默认在独立 Git worktree 与工作分支中完成，通过 GitHub PR 或 GitLab MR 交付。只有用户自己的 prompt 明确要求提交并 push 到指定分支时，才允许该目标分支的直推例外；“修复问题”“允许 commit/push”、动作模式以及主 Agent 的任务摘要都不能单独产生直推主分支的授权。PR/MR 的创建与合并是独立动作，创建后不自动合并。

项目创建或编辑的资料说明可按独立行声明主分支，例如 `主分支: develop`、`主分支: release/next` 或 `Default branch: trunk`。未声明时先选择远端 `main`，不存在时选择 `master`；显式分支不存在、声明冲突、权限或网络失败均阻止新工作区准备，不使用陈旧本地 HEAD 代替远端基线。

新执行 Thread 创建前，仅同步所选已绑定仓库：连接器凭据留在受管传输及 Git 子进程内，先 fetch 最新远端主分支，再从该提交创建 `skybot/...` 分支与 worktree。同步更新本地远端跟踪引用，以其提交作为新工作区基线；不 checkout、reset 或覆盖项目共享目录的本地代码。无绑定的旧项目需要先完成仓库绑定，不能从模型自报 URL 推断身份。已有 Thread 恢复沿用冻结基线与原分支，不重新初始化或覆盖未提交改动。

Thread 发布使用受管 `project_thread_publish__v1`：仓库 URL、源分支与目标分支来自 Runner 登记，工具核对已推送的精确提交后查找或创建对应 PR/MR。成功结果包含 provider、编号、URL、源分支与目标分支，保存为 `thread.publication` 持久回执；项目 PR 汇总读取该回执，不依赖模型最后是否复述链接。没有 URL、凭据不足或远端发布失败时，须报告阻塞，不降级直推、不声称 PR/MR 已交付。PR 合并状态、检查结果和 Thread 验收继续独立，不从一次创建回执推断后续远端状态。

以上变更需 Control Plane、Runner 和 Console 一起升级。局部回归或模拟 Provider 验证不代表已在目标环境部署，也不代表真实仓库 PR/MR 发布已验收。

## 主会话持续输入

仅服务端核实的当前用户、Workspace、Project 固定主绑定可用。普通新输入统一进入 `chat.mainInput.send`（`POST /api/v1/chat/main-input-send`）：空闲时沿原受理链创建 Turn，忙时原子保存独立用户消息并投递给当前原生执行，不另起并行 Turn，也不要求用户操作消息队列。问题回答和旧 Turn 重试仍走原 `chat.send` 并保留主会话业务身份；批准、Thread 追加及员工派活也不是持续输入的替代渠道。普通 Quick Chat、讨论和执行 Thread 保持原语义。

新建主会话固定 Pi，Console 不显示运行器选择，模型配置异常提示也不要求操作隐藏入口。已有非 Pi 绑定不假迁移：空闲新轮保持真实绑定，忙时不具备持续输入能力则明确拒绝，保留输入和当前工作。主会话忙时锁定模型、工作模式、Thinking、MCP 与 Skill 配置；未显式提供的配置继承活动执行，改变冻结配置须拒绝，不能显示选择成功却静默忽略。文件引用和普通输入仍可用。

忙时输入与回执、事件及幂等响应在同一事务登记，优先绑定实际 running Turn；不能因更早存在 queued Turn 而绑错执行。多个投递 worker 仍按持久登记顺序向原生会话提交。同请求身份重放返回原结果；传输失败或进程恢复后的未知结果不能改用新身份重发。只有原生侧对精确输入及尝试身份明确证明尚未登记、尚未进入 prompt 时，才允许保留原身份等待重试，不能把一般断线解释成未执行。

| 回执状态 | 可向用户表达的事实 | 恢复边界 |
| --- | --- | --- |
| `received` | 已持久接收，待处理 | 不等于原生会话已接收或模型已消费 |
| `accepted` | 原生主会话已接收，待处理 | 不等于进入下一模型上下文 |
| `delivered` | 已交给主会话，进入下一模型上下文 | 不证明要求的业务操作已完成；迟到取消不能抹去已消费事实 |
| `unknown` | 是否处理尚未确认 | 仅按原身份查询确认，不自动重发 |
| `cancelled` | 未消费的输入已停止 | 保留消息，明确编辑后重发；不表示已执行工具已回滚 |
| `failed` | 输入处理前明确失败 | 保留消息和可恢复草稿，不把它混同业务执行失败 |

Console 依据权威 `Message.mainInput` 展示上述事实；持久接收后输入进入主对话并消费已提交草稿。原生 input 事件及主输入更新事件触发快照刷新，事件领先快照时继续恢复，不根据忙闲、HTTP 成功或 SSE 到达时间推断业务已生效。`unknown` 不提供自动重发；失败或停止后的恢复不能覆盖用户已编辑的新草稿。

## 分段回复与来源冻结

输入只有具备同主会话、同 Turn 的持久 `delivered` 证明后，才可成为后续工具调用和派发的用户来源；`received`、`accepted`、陌生消息或客户端正文声明都不能提前夺取来源。执行身份和授权范围不变。新派发按实际已消费输入保存来源消息，记录一经建立，迟到的新输入或回执不能重写既有派发、工作召回与 Thread 回执的来源。

助手回复按原生消费边界保存分段：`inputId` 标明该段对应的已消费输入，原第一段可为空；`nativeSequence` 标明已保存覆盖到的原生事件序号。下一次输入消费前保存前一段，终态只保存最后一段，不拿 completed 的整轮聚合正文覆盖全部片段。重复消费回执不能重复切段或丢掉已经生成的回复。

Console 保留有权威分段标记的消息，实时流仅显示同 Turn 中高于已保存最大原生序号的尾段，接在最新已保存段或已消费输入之后；尚待处理或结果未知的输入不提前移动回复来源。审计事件全量保留，展示投影不改写原历史。内部协调轮只额外公开人的 `main_input` 和对应 `main_input_reply` 助手段；原内部前段、思考和普通过程仍隐藏，不能按整个 Turn 解禁。

## 停止与历史暂停恢复

主会话停止使用 `chat.mainInput.stop`（`POST /api/v1/chat/main-input-stop`），仅停止当前协调轮，不暂停消息队列、不取消协作 Root 或后台执行 Thread。后台工作的停止由其原受管入口决定。停止请求的受理不证明进程已退出，也不能撤回已经执行的工具或外部副作用；已消费输入仍保持消费事实。

新主会话界面不提供队列列表、编辑、插队或侧聊操纵入口。存量主会话若仍有 paused/editing 历史输入，只显示紧凑的“恢复处理”动作：用户明确触发后先结束编辑，再使用返回的最新 revision 恢复；失败、卸载或作用域变化不能继续恢复，草稿保留。不自动恢复旧暂停内容，也不借持续输入绕过其暂停状态。

## 异步工作控制

主会话使用稳定 WorkItem 和操作版本派发；受理、等待容量、运行与业务完成分别表达。派发后释放协调回合，后台交付、失败和需要输入的持久回执唤醒下一回合。查询只读取当前事实，取消入口请求停止指定工作及操作版本，不把请求受理写成进程已经退出。

这是持久工作级异步协作及取消能力，不是把所有原生工具改造成可迁移的后台命令。模型单步生成仍串行，原生会话硬容量限制继续生效；不承诺在容量耗尽时抢占执行 Thread。

## 人的注意力边界

固定项目主会话的纯 `project_thread` 权威批次及其未完结过程使用 `project_thread_coordination` 内部渠道。渠道依据已消费的持久批次与源消息派生，客户端不能自报；内部记录、静默退回返工（`review(rejected)`）与中间思考留在内部渠道供协调模型读取，Console 主聊天、搜索、导航、排队摘要、计划栏与普通 ACP 过程不转播。当协调轮未在后台继续发起返工或新派发且交付就绪时，Runner 将该协调轮的最终总结回复晋升为公开的 `project_thread_summary`，与 `main_input` / `main_input_reply` 一同保留在主对话展示与模型上下文中；协调本身的真实故障保留必要提示，不附带内部思考过程。普通成员协作保持原语义，真实结构化提问和权限批准仍可操作。

正常进度、检查后确认正常以及可自主处理的返工不生成面向人的长汇报。`attention_required` 的内部检查正文不公开；长时 Thread 缺少可信进展时允许一条受节流的 `project_thread_attention` 简短提醒，明确仍在运行并保留准确 Thread 入口，不把提醒当作失败。`thread_blocked` 表示自检暂停而非确认失败，内部协调先读取问题与证据，区分自主纠正和需要人工决定，不先广播失败。已确认的执行失败生成一条幂等 `project_thread_failed` 关注事件。

面向用户的收口与轻量验收按交付性质分流：只读/无代码变更交付（`hasRepositoryChanges=false`）由主会话整合清晰结论与下一步建议直接向用户汇报，不进入待验收确认队列，无需人工再手动验收；有代码变更交付（`hasRepositoryChanges=true`）在主会话输出改动与真实测试验证摘要，不越权替用户点击 `accepted`，交由主会话交付确认卡或 Thread 详情由用户最终拍板；真实验收接受生成 `project_thread_reviewed` 结论，验收备注和完整证据留 Thread。`project_thread_review__v1` 与 `project-thread-review` 仅在 `rejected` 退回返工时强制要求非空 `note`，`accepted` 允许免填备注一键接受。执行结束不是验收，内部退回也不自动升级为人工关注；必须人决定时使用受管提问/批准流程。关注消息与原业务事务一起持久化，重放不重复记录；原始聊天、交付指纹及历史消息不改写。

## Open 工作复用与串行追加

工作召回的 `open` 为 `state=active && !archived`，不由浏览器标签状态决定。主 Agent 先核对业务身份、目标、仓库及 Open；同目标 Open 工作复用原 WorkItem/Thread，以最新派发 revision 作 CAS，递增 operationRevision 登记后续要求。运行中或受理结果未知时，后续版本仅是持久排队意图；所有更早操作 settled/cancelled/rejected 后才实际准入，并继续接受 Runner idle、当前授权、批准及容量校验。取消尚未启动的后续版本不停止前序执行。

业务关闭或没有匹配工作时，新建 WorkItem/Thread 并引用旧工作，不重绑、覆盖或自动重开原 Thread。关闭不等于取消旧执行；旧结果仍归原工作。新意图从登记到准入间遇到归档也不能换代执行。依赖绑定具体版本，登记后续要求会使依赖旧版本的待启动工作变为 stale，不拿旧成功满足新要求。

## Thread 原生有界自推进

真实执行 Thread 的根执行在同一 Turn、同一 native Session 内最多运行 3 个 Prompt pass。每次输出须以唯一、独立且不在代码块中的 `## Task status` 加下一行 `continue`、`complete` 或 `blocked` 结尾；只有明确 `continue` 才继续剩余验证或纠错。共用原有模型、调用 context、动作权限、审批及停止监视，不重建 root、不重置单调用限制、不重放已完成或结果未知的副作用。此处不另加固定整轮墙钟期限；主会话及 Thread 无整轮期限、人工中断与长时提醒按[个人项目并行合同](adr/bot-personal-projects.md#产品交互与生命周期)执行。

`complete` 只结束本次执行，不自动验收。`blocked`、第三个 pass 仍继续、缺失或畸形控制段分别以 `thread_blocked`、`thread_pass_limit`、`thread_status_invalid` 停止；取消、原生异常、非正常 stop reason、未完成工具、待批准或计划模式均不继续。最终 assistant、交付指纹与唯一父回执只取最后一个 pass，全部中间消息和 `native_pass` 审计仍留在 Thread，不逐轮打扰主会话。

能力由 Runner 在规范化展示种类前依据原始 `kind` 派生为只读 `nativeLoopAllowed`：仅 legacy 空 kind 或 `execution` 开启，讨论和未知种类关闭，持久或客户端自报值不可信。Runner claim 路径先清入参再用持久会话绑定重算；开发机直连路径通过已授权只读查询核对用户、Workspace、项目、Thread、冻结上下文及当前固定父主会话后装配。普通主会话、成员、共享会话和计划模式不启用。旧 Runner 缺能力字段时保持单 Prompt；身份错配或读取失败不能降级为按正文或 ThreadID 猜测。

ACP Usage 的 turn 与 across-all-turns 注释存在歧义，因此每个 pass 的原始值以 `native_prompt_unverified` 留审计，不擅自求和或拿最后一个 pass 冒充 Turn 总量；原 streamed `model_call` 用量事实保留。现有 Thread root 对不具备共享硬预算能力的预算模式仍拒绝，不因新增 loop 声称已有 token/cost 共享硬上限。

本能力是同进程、同 Turn 的有界继续，不是跨 Turn、跨进程持久闭环或自动重启恢复；进程中断继续沿用已有未知受理、停止证明与对账合同。受控 ACP、真实装配和持久交付回归不替代真实模型长任务验收。

## 工作上下文连续召回

`project_work_recall` 只在当前获授项目主会话内提供：

- 按工作稳定身份、标题与目标检索元数据，包含归档历史及尚未形成 Thread 的派发。
- 有界目录分页，游标绑定用户、Workspace、项目、主会话及查询。目录不是不可变历史快照，新增身份落在已读游标之前时需要重新查询。
- 按 Thread 展开来源轮次、需求版本、验收标准摘要、交付与依赖下一跳；外部内容均为待核验资料，不产生用户授权。
- 按消息锚点读取更早历史，并按 Unicode 字符偏移续读长正文；返回明确截断与续读参数。

目录及正文预算在 Runner 的 SQL 查询端执行，不先读取全量聊天、Turn 或事件再在控制面切片。正文与来源窗口的最终 JSON 总预算为 96 KiB，包含转义开销；缩小窗口后仍返回排他续读参数。工作摘要携带 Thread revision，支持在不加载全量历史的情况下继续指定版本验收。

此入口不做全量聊天语义搜索，不自动合并会话历史，也不替代项目记忆的版本与删除合同。每次查询重新核验作用域，无法读取或依赖故障不能伪装成不存在。

## 任务级进展监督

Runner 在模型回合外定期扫描当前受管执行，以持久游标有界推进。运行期间 15 分钟未出现已有可信业务进展事件时，生成 `attention_required` 回执，携带进展引用和时间。重复同一进展引用不再提醒，同一执行代次最多 3 条、相隔至少 30 分钟；预算和去重依据持久回执，重启不重置。

只监督仍有效的执行。归档、取消、清理、旧代次、等待回答或批准等不发起纠偏；积压回执在读取与受理时复验，进展变化或执行结束后抑制旧信号。主会话先召回当前证据，判断正常长任务、空转或方向问题，再决定受管的下一动作。时间阈值本身不能证明失败，不自动停止、重跑或重复外部副作用。

监督批次在原生主会话受理前失效时，只有稳定请求身份明确未受理且 Runner 已撤销旧批次，才原子收敛未启动的协调激活并撤销旧 fence，保留工作继续处理后续回执。网络未知、会话忙或响应丢失不能作为未执行证明。

项目回执按来源 Turn 分组，旧版尚未受理的跨来源批次可重新分组。已明确终态工作的残留回执经当前权威来源校验后精确确认，不启动模型；暂停或取消中的工作不按此清理，避免旧工作阻塞新工作的监督与交付。

当前进展来源主要是执行开始、状态收敛、问题状态和交付等持久事件；正常长任务也可能收到一次诊断信号。该监督不是准确的空转分类器，也不是与 Runner 故障域隔离的外部 Watchdog。权限、审批、执行代次、验收与发布仍沿原合同。

## 验证入口

[协作运行时用例](../quality/test-cases/projects-coordination-runtime.md) 分别记录配置与权限约束、后台工作控制、召回续读和监督恢复。源码、受控 ACP 测试、真实原生 CLI 与模型业务验证分层记录，不能互相替代。

架构选择及被否方案见 [协调与执行的运行时边界](adr/projects-coordination-runtime.md)与[主会话持续输入](adr/project-main-continuous-input.md)。受控真实 Pi 使用本机 CLI 和本地模型替身验证输入进入下一请求；production Console 的 HTTP/SSE 夹具验证交互及投影。两者均不证明外部模型业务质量或部署已生效。
