---
type: Test Case
title: Projects 协调与持续推进运行时
description: 定义主持续输入、六状态与分段来源、独立停止、注意力隔离及协调恢复的分层验收。
tags: [projects, main-input, steering, coordination, attention, thread, loop, recall, supervision, regression]
status: stable
updated: 2026-11-08
sources:
  - resource: ../../technical/projects-coordination-runtime.md
    title: Projects 协作运行合同
---

# Projects 协调与持续推进运行时

## 范围与前置条件

同一用户准备项目固定主会话、普通 Quick Chat、讨论及执行 Thread，并准备另一个用户和项目作为负例。执行侧使用隔离 SQLite，控制面 continuation 使用一次性 PostgreSQL；原生协议替身只替代厂商进程，不替换业务身份、持久派发和回执路径。

持续输入的原生层另使用实际 Pi CLI 与本地模型替身，前端使用正式 production 页面及全拦截 HTTP/SSE 夹具。两层分别证明原生消费与页面投影，不能互相代替。下述 `verified` 仅指列出的本地层级及 2026-11-02 已执行范围；当前分支尚未部署，外部真实模型业务质量及发布后验收不在这些结论内。

## 场景

| ID | 输入与步骤 | 预期结果 | 覆盖状态 |
| --- | --- | --- | --- |
| PROJECT-MAIN-INPUT-01 | 权威主会话分别空闲和忙中发送；跨用户/Workspace/项目、普通讨论/Thread、自报main及问题/旧轮重试渠道作负例 | 服务端复验固定主绑定；空闲走原受理，忙中只登记输入；其他渠道不能冒充持续输入或扩大授权 | verified（CP/Runner/HTTP 定向） |
| PROJECT-MAIN-INPUT-02 | 并发发送、重放同请求、较早queued与running并存；故意让后登记worker先调度 | 输入事务幂等，同一活动Turn不增生；优先真实running；原生按登记顺序接收，不能因worker先后倒序 | verified（隔离SQLite、调度竞争与race） |
| PROJECT-MAIN-INPUT-03 | received/accepted/delivered/unknown/cancelled/failed逐态回读；断线、进程恢复、迟到取消及原生prompt未就绪 | 状态只表达持久/原生消费事实；unknown仅查原身份不重发；已消费证明不被迟到取消降级；未提交重试必须有精确原生证明 | verified（Store、Manager、适配器与Console组合） |
| PROJECT-MAIN-INPUT-04 | 忙时尝试改变模型、工作模式、Thinking、MCP/Skill；在途MCP预检后转为忙状态，另引用普通文件 | 当前轮配置不变；未提供的配置继承，显式冲突拒绝并保留输入；配置控件禁用且晚到预检不写入，文件引用仍可用 | verified（后端冻结校验与控件/页面组合） |
| PROJECT-MAIN-INPUT-05 | 未消费输入、陌生/伪造回执尝试成为派发来源；消费A并派发后再消费B、接收迟到结果及召回 | 只有同主Turn持久delivered消息可成为新来源；原执行授权不变；已有派发、Thread回执及工作召回保留冻结的A来源 | verified（CP与Runner来源正反例） |
| PROJECT-MAIN-INPUT-06 | 连续消费多条输入，普通轮与内部协调轮分别产生分段；重放消费、终态聚合及实时尾段 | inputId关联消费输入，nativeSequence截断已保存前段；分段不重复、不被整轮正文盖回，尾段不越过未消费输入；内部前段隐藏而人的公开回复可见 | verified（持久Store、投影及production浏览器夹具） |
| PROJECT-MAIN-INPUT-07 | 主会话忙时停止，后台Root/Thread同时执行；并发消费和取消，普通取消作对照 | 只走main专用停止，不暂停队列或取消Root/Thread；未消费输入保留停止事实；停止不回滚已执行副作用，消费证明优先 | verified（SQLite/native夹具、CP/HTTP与前端请求范围；PG后端定向） |
| PROJECT-MAIN-INPUT-08 | 存量main分别paused、editing及两者并存；显式恢复后制造revision失败、卸载和作用域变化 | 平时无队列列表/编辑/插队/侧聊；仅存量状态提供恢复，先end_edit再按返回最新revision resume；不自动恢复旧内容、不覆盖草稿、不在失效作用域继续 | verified（Console页面组合及production夹具） |
| PROJECT-MAIN-INPUT-09 | 新main准备、已有非Pi忙/闲对照、模型加载/错误/不可用；切主子标签保留草稿并检查四宽与短窗 | 新建固定Pi且无运行器选择；旧绑定不假迁移，拒绝忙中补充时保留草稿；异常提示不要求隐藏入口；1024/1440/1920/2300及400/600短窗发送停止可达 | verified（准备helper、控件/页面及production HTTP/SSE夹具） |
| PROJECT-MAIN-INPUT-10 | 实际Pi CLI执行中投递补充、重复查询，再让未消费补充被abort；分别运行源码与production JS适配器 | 补充恰好一次进入下一次受控模型请求；queryOnly不入队，未消费abort有真实回执；协议受理不冒充外部业务完成 | verified（真实native Pi、本地模型替身；未调用外部模型） |
| PROJECT-MAIN-INPUT-11 | 普通main失败Turn点击原重试；问答携带main业务身份作HTTP对照 | 只有纯普通新输入进入mainInput；旧轮重试与问题回答仍走原send且保留身份，不能被新入口的渠道拒绝误伤 | verified（HTTP真实URL与页面传参定向红绿；完整Console门禁另记） |
| PROJECT-COORD-01 | 主会话及普通会话分别启动、恢复，尝试原生命令和写操作 | 仅权威绑定主会话受协调约束；普通及执行会话能力保留，角色变化不复用旧宽工具进程 | verified（本地定向，见映射） |
| PROJECT-COORD-02 | 主会话解析平台 MCP，再尝试同步命令或文件写入口 | 协调查询及派发可用，同步执行旁路不可用；权限在实际调用时复验 | verified（本地定向，见映射） |
| PROJECT-COORD-03 | 派发后查询并请求取消，重复原命令且与受理竞争 | 复用原工作身份，只记录取消请求，后台核查实际执行；重复不新建执行、不提前宣称停止 | verified（本地定向，见映射） |
| PROJECT-COORD-04 | 交付后启动真实后台驱动；分别注入续轮未受理超时、已受理丢响应及取消未受理续轮 | 原批次、幂等身份、目标代次和当前 fence 下恢复；已受理只对账不重提；取消须先关闭批次准入并复验未执行，随后收敛 Root；未知、忙、权限或代次失配保留义务 | verified（2026-11-08 独立 PostgreSQL、HTTP、Runner 与 race；部署现场待验） |
| PROJECT-COORD-05 | 正常授权下制造过期版本、缺失派发及对受管 Thread 直接 send；对照撤权、伪造错误文本和未知受理 | 原生 MCP 错误保留固定业务类别与只读恢复指引，不自动重试写操作；普通异常继续脱敏，不扩大权限或取得可信终止能力；Eino 保持原终止行为 | verified（2026-11-08 真实 MCP、Pi 执行桥及 Eino 定向回归；真实模型与部署待验） |
| PROJECT-RECALL-01 | 查找同名旧工作、归档工作和未创建 Thread 的派发；翻页后更新状态 | 返回稳定身份和正确下一跳，分页有界；不按标题猜复用，不跨项目或用户 | verified（本地定向，见映射） |
| PROJECT-RECALL-02 | 展开工作来源、交付和依赖；连续读取历史及多段中文长消息 | 有来源、版本、明确截断和可执行续读参数，无遗漏重复；陌生消息锚点拒绝 | verified（本地定向，见映射） |
| PROJECT-RECALL-03 | 更换查询、项目或主会话重用游标；来源缺失或读取失败 | 拒绝错域游标；如实表达来源缺失与读取失败，不把错误当作空结果 | verified（本地定向，见映射） |
| PROJECT-SUPERVISE-01 | 保持运行，仅产生 token/心跳，推进可控时间到阈值 | 生成诊断回执，原执行仍运行；不把心跳视为业务进展或时间视为失败 | verified（本地定向，见映射） |
| PROJECT-SUPERVISE-02 | 重启后再扫同证据，新增进展并反复跨阈值 | 同证据不重复提醒，同代最多三条且满足冷却时间，预算不因重启重置 | verified（本地定向，见映射） |
| PROJECT-SUPERVISE-03 | 等待用户或审批、取消、归档、需求/代次变化、父上下文清理 | 不唤醒无效或等待人工工作的主会话；积压旧信号在投递前抑制 | verified（本地定向，见映射） |
| PROJECT-SUPERVISE-04 | 同批次混入完成回执与过期监督信号，经真实 continuation 接纳 | 仅当前有效回执进入主会话；重复不多次接纳，原执行不被重启 | verified（本地定向，见映射） |
| PROJECT-SUPERVISE-05 | 停止旧工作后保留失败回执，再在同主会话开始新工作并产生监督信号 | 跨来源分组，旧终态结果精确确认且不启动模型；新工作继续；暂停、取消中或归属不符不清理 | verified（本地定向，见映射） |
| PROJECT-ATTENTION-01 | 正常长任务触发诊断，主 Agent 私下检查；内部协调分别排队、执行、成功及失败，并产生 ACP、计划和最终回复 | 纯内部回执、排队摘要、计划、思考与最终复述不进主聊天/搜索/导航；允许受节流的简短仍运行提醒、真实故障提示及明确标记的人类输入公开段；原执行和Thread全文保留，非Thread成员不受影响 | verified（本地定向与真实页面组合，含排队、计划及失败思考反向验证） |
| PROJECT-ATTENTION-02 | 确认执行失败、重放终态并重启；真实交付通过或退回验收 | 确认失败仅一条紧凑事件，准确单 Thread 入口；completed 不冒充验收，接受验收一条结论；内部退回不广播；事件失败使原事务回滚 | verified（本地定向） |
| PROJECT-ATTENTION-03 | 内部协调提出结构化决策或 ACP 权限请求，夹杂普通过程输出 | 人必须处理的表单与权限可操作，不泄漏内部执行提示或诊断长解释；原批准与回答流程不变 | verified（本地定向与真实页面组合） |
| PROJECT-OPEN-01 | Open Thread 执行中或受理未知时登记版本2、3；收敛前序，再取消未启动后续 | 同 Thread 持久排队，前序未终态不能绑定新代次或提交；严格串行，不重复副作用；取消后续不停止前序 | verified（Memory；PostgreSQL 待配置） |
| PROJECT-OPEN-02 | 业务关闭后追加同目标工作；仅关闭页面标签；登记后、执行前再归档 | 业务关闭不复用，新 WorkItem/Thread 引用旧历史且不覆盖；仅关标签不改变 Open；准入重查归档 | verified（Memory 定向，PostgreSQL 与现场待验） |
| PROJECT-LOOP-01 | Thread 一次原生输出明确要求继续纠错，再完成；阻塞、上限、取消、计划与伪造角色对照；分别经过 Runner claim 和开发机直连 | 同 Turn/Session 最多 3 个 pass，保留权限、原始用量审计与停止语义；能力只从原始 kind 和权威父子绑定派生，旧能力缺失关闭、错域或读取失败不猜测；最终交付仅取最后 pass，完成不冒充验收 | verified（受控 ACP、真实装配与持久 Store；真实模型待验） |

## 证据边界

本地定向验证已执行，完整模块门禁由本轮任务记录单列。自动化映射：

- PROJECT-MAIN-INPUT-01/02/03：[CP权威准入与配置](../../../components/control-plane/internal/bot/chat/main_input_test.go)、[HTTP渠道与专用停止](../../../components/control-plane/internal/transport/httpapi/taskruntime/chat_main_input_test.go)、[原子持久与幂等](../../../components/agent-runner/internal/agentconversation/main_input_test.go)、[服务接线与查询恢复](../../../components/agent-runner/internal/agentconversation/main_input_server_test.go)、[running优先与worker FIFO](../../../components/agent-runner/internal/agentconversation/main_input_scheduling_test.go)。
- PROJECT-MAIN-INPUT-03/10：[Manager当前会话、未知身份与prompt未就绪证明](../../../components/agent-runner/internal/agentsession/steering_test.go)、[Pi原生受控模型请求](../../../libraries/agentruntime/npm/pi-acp/test/steering-native.integration.test.ts)、[输入日志与重启恢复](../../../libraries/agentruntime/npm/pi-acp/test/steering-inbox.test.ts)。实际Pi使用临时HOME和本地模型替身，不读取生产凭据；通过native CLI不代表外部供应商或长业务任务已验收。
- PROJECT-MAIN-INPUT-04：[冻结执行配置](../../../components/control-plane/internal/bot/chat/main_input_test.go)、[MCP在途预检](../../../components/console/web/src/components/composer-capabilities.test.tsx)、[Skill与文件入口](../../../components/console/web/src/components/chat-prompt-input.test.tsx)、[模型/Thinking禁用](../../../components/console/web/src/components/native-model-picker.test.tsx)。
- PROJECT-MAIN-INPUT-05：[已消费来源与召回](../../../components/control-plane/internal/bot/chat/main_input_source_test.go)、[Runner持久来源与伪造反例](../../../components/agent-runner/internal/agentconversation/main_input_source_test.go)。
- PROJECT-MAIN-INPUT-06：[持久分段与内部前段](../../../components/agent-runner/internal/agentconversation/main_input_boundaries_test.go)、[前端投影](../../../components/console/web/src/lib/project-thread-attention.test.ts)、[顺序、去重与公开段页面组合](../../../components/console/web/src/pages/workspace-chat-page.test.tsx)。
- PROJECT-MAIN-INPUT-07/08/09：[主停止保留Thread回执与普通取消对照](../../../components/agent-runner/internal/agentconversation/main_stop_receipt_test.go)、[主输入与停止HTTP边界](../../../components/console/web/src/lib/http-api-session-creation.test.ts)、[主会话固定运行器](../../../components/console/web/src/components/use-project-main-conversation.test.tsx)、[固定主会话异常提示](../../../components/console/web/src/components/agent-environment-onboarding.test.tsx)、[停止、历史恢复与草稿组合](../../../components/console/web/src/pages/workspace-chat-page.test.tsx)。浏览器使用最终production构建、全拦截HTTP/SSE和合成身份，不向真实后端或模型写入。
- PROJECT-MAIN-INPUT-11：[main重试/问答的真实HTTP URL](../../../components/console/web/src/lib/http-api-session-creation.test.ts)、[普通主会话失败Turn重试组合](../../../components/console/web/src/pages/workspace-chat-page.test.tsx)。2026-11-02 先验证旧helper误路由的两条HTTP红回归，再验证修复后旧send、原身份及来源保留；不能用QuickChat失败重试测试替代此交叉用例。
- PROJECT-COORD-01/02：[Runner 角色权威](../../../components/agent-runner/internal/agentconversation/project_coordinator_test.go)、[新建/恢复与角色切换](../../../components/agent-runner/internal/agentsession/project_coordinator_test.go)、[真实 MCP 装配](../../../components/control-plane/internal/bot/chat/project_coordinator_capabilities_test.go)。
- PROJECT-COORD-03：[持久取消工具](../../../components/control-plane/internal/bot/chat/project_thread_stop_tool_test.go)，保留原派发恢复与停止竞争回归。
- PROJECT-COORD-04：[真实后台驱动](../../../components/control-plane/internal/bootstrap/application/project_thread_continuation_background_test.go)、[未受理重试与丢响应对账](../../../components/control-plane/internal/bootstrap/application/role_auto_native_retry_test.go)、[取消未受理续轮](../../../components/control-plane/internal/bootstrap/application/role_auto_native_cancel_pending_test.go)、[撤销权限与未知状态边界](../../../components/control-plane/internal/bot/workspace/execution_reclamation_admission_test.go)、[PostgreSQL 取消结算与回执查询](../../../components/control-plane/internal/bot/collaborationrun/native_cancellation_test.go)、[Runner 精确回执集合](../../../components/agent-runner/internal/agentconversation/collaboration_ack_identity_test.go)。测试启动正式派发、回执及角色后台循环，不以直接调用内部续轮函数替代装配验证；2026-11-08 迁入主线后相关 38 个顶层竞态测试通过、无跳过，其中新增 17 个。
- PROJECT-COORD-05：[Projects 正式 MCP 拒绝](../../../components/control-plane/internal/bot/chat/project_thread_recovery_test.go)、[错误身份与脱敏](../../../components/control-plane/internal/agentruntime/runtime_tool_recovery_test.go)、[MCP 失败通道](../../../components/control-plane/internal/agentruntime/platformmcp/recovery_test.go)、[Pi 桥与扩展](../../../libraries/agentruntime/npm/pi-acp/test/mcp-recovery.test.ts)、[Eino 原终止边界](../../../components/control-plane/internal/agentruntime/eino/runtime_tool_recovery_test.go)。2026-11-08 适配当前 Pi 库目录后，控制面 14 个顶层用例及 44 个子用例、Pi 20 个含子用例的测试通过，无跳过；Pi 类型检查与控制面增量 lint 通过。未知错误不从正文推断可重试或权限，受管 Thread 须走原 dispatch 入口。上述结果只证明本地协议、业务与执行桥边界，不代表外部模型已经按提示完成任务。
- PROJECT-RECALL-01/02/03：[工作目录](../../../components/control-plane/internal/bot/chat/project_work_recall_test.go)、[历史/来源及字节预算](../../../components/control-plane/internal/bot/chat/project_work_recall_context_test.go)、[超过 RPC 上限的真实历史](../../../components/agent-runner/internal/agentconversation/project_recall_test.go)、[主回合结束后可靠派发来源](../../../components/control-plane/internal/bootstrap/application/project_recall_runner_integration_test.go)。
- PROJECT-RECALL-03 异常边界：[控制面跨域、损坏响应与来源故障](../../../components/control-plane/internal/bot/chat/project_work_recall_rpc_boundaries_test.go)、[Runner 权威范围、存储故障与消息锚点](../../../components/agent-runner/internal/agentconversation/project_recall_boundaries_test.go)。
- PROJECT-SUPERVISE-01/02/03：[监督、状态和持久去重](../../../components/agent-runner/internal/agentconversation/thread_supervision_test.go)、[预算](../../../components/agent-runner/internal/agentconversation/thread_supervision_budget_test.go)、[生命周期](../../../components/agent-runner/internal/agentconversation/thread_supervision_lifecycle_test.go)。
- PROJECT-SUPERVISE-04：[迟到旧批次事务拒绝](../../../components/agent-runner/internal/agentconversation/thread_supervision_late_test.go)、[协调激活恢复](../../../components/control-plane/internal/bootstrap/application/role_auto_native_obsolete_test.go)、[恢复边界](../../../components/control-plane/internal/bootstrap/application/role_auto_native_obsolete_boundaries_test.go)。
- PROJECT-SUPERVISE-05：[来源分组与旧批次恢复](../../../components/agent-runner/internal/agentconversation/thread_receipt_sources_test.go)、[终态确认与新工作继续](../../../components/control-plane/internal/bootstrap/application/role_auto_thread_terminal_receipts_test.go)。
- PROJECT-ATTENTION-01/02/03：[Runner 受信渠道、幂等事件与事务原子性](../../../components/agent-runner/internal/agentconversation/project_thread_attention_test.go)、[前端渠道投影](../../../components/console/web/src/lib/project-thread-attention.test.ts)、[真实页面与必要交互组合](../../../components/console/web/src/pages/workspace-chat-page.test.tsx)。
- PROJECT-OPEN-01/02：[派发排队、收敛后准入、取消隔离、关闭后新身份及排队召回](../../../components/control-plane/internal/bot/chat/project_thread_dispatch_queue_test.go)。Memory 定向回归通过；同用例 PostgreSQL 分支因没有 `FUSION_TEST_DATABASE_URL` 跳过，不能记作数据库验证通过。
- PROJECT-LOOP-01：[有界自检、停止、审批保留、原始 Usage 和最终 pass](../../../components/agent-runner/internal/agentsession/thread_pass_test.go)、[可信 claim、原始种类投影和真实交付回执](../../../components/agent-runner/internal/agentconversation/thread_summary_test.go)、[开发机真实 Worker 装配、旧能力与读取失败](../../../components/control-plane/internal/bot/chat/native_thread_loop_test.go)。2026-11-01 本地竞态与覆盖率测试通过；同 Turn 有界继续不代表跨进程持久恢复。
- 2026-11-01～2026-11-02 对旧派发仓储约束、缺少前序准入 gate、旧归档复用、旧回执可见/缺少关注事件，以及旧单 Prompt、原始能力投影和开发机直连装配分别做 Go overlay 反向验证，新回归均能识别原违例。前端另在内存恢复未隔离的排队、计划与失败思考投影，四种状态的真实页面回归均出现断言失败，不修改源码。真实模型、浏览器现场与部署仍未验证；本地浏览器连接返回不可用，旧标签布局的浏览器证据不用于本次注意力行为。

真实厂商 CLI 探针使用本机已有镜像与受控模型替身：Codex 0.147.0、Claude ACP 0.84.0 的实际模型请求不含执行/写工具，且均实际调用一次平台派发；[探针](../../../components/agent-runner/internal/agentsession/project_coordinator_integration_test.go) 需显式设置 `FUSION_TEST_NATIVE_ACP_IMAGE`。Pi 的工具暴露、恢复及执行桥由适配器测试覆盖。

真实模型长任务的质量与部署验收尚未执行；受控协议与存储测试不能替代这两层证据。
