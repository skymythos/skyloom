---
type: Research
status: draft
title: Agent 与 LLM 可观测界面一手资料对照
description: 对照 Langfuse、LangSmith 与 Arize Phoenix 的执行检索、轨迹阅读、成本归因和反馈闭环，提炼 Fusion Console 的界面建议与数据前提。
tags: [agent, llm, observability, console, trace, evaluation, primary-source]
updated: 2026-11-04
---

# Agent 与 LLM 可观测界面一手资料对照

## 范围与证据口径

核对日期：2026-09-29。本文以三家官方文档、官方更新日志、Langfuse 官方静态截图和当前 Fusion 工作区源码为证据；「建议」属于设计推导。已查看 Langfuse 官方 Trace 界面截图，公开交互示例加载超时，未完成实例交互实测。静态截图不能证明当前登录态的响应速度、权限或数据完整度。Arize **Phoenix** 与商业产品 Arize AX 分开，不借 AX 界面宣称 Phoenix 能力。源码核对不证明 Fusion 运行态已完整采集正文、工具结果、成本或评价数据。

本轮范围：校准产品术语、对照交互、核对关键数据契约并给出验收条件；不改业务代码，不迁移历史 ID，不提交或部署。工作区存在并行修改，下面源码结论是本轮读取时的快照。

## 核心判断

当前问题同时存在于产品对象、阅读顺序和数据可信度。OTel 的 Trace/Span 是执行证据结构，不能独自说明用户发起的工作、Agent 的动作和结果。页面要让用户依次回答：**做了什么、结果怎样、卡在哪里、代价归谁、能拿什么证据核对**。不能用更多图表替代这些问题。

用户已确认当前没有独立的 Agent Session 产品概念。因此不照搬任何竞品的 Session/Thread 作为 Fusion 一级对象；也不把 LangSmith 的 Run（单个执行操作，近似 span）等同于 Fusion 的观测 Run 或 Automation Run。[LangSmith 对象定义](https://docs.langchain.com/langsmith/observability-concepts)

## Langfuse：从异常行进入单次执行，再回到会话

**找执行。** v4 的 Observations 表把 LLM、工具、检索等操作各作一行；官方建议按名称、类型、模型筛选并保存视图，典型入口包括昂贵 generation、特定用户的 ERROR、某 session 中最慢操作。符合版本条件且无已保存表状态时，表默认从根 Observation 开始；因此不能假设每次打开都显示完整叶子列表。[Observations 表工作方式](https://langfuse.com/faq/all/explore-observations-in-v4) 文档还描述筛选输入支持 `level:ERROR type:TOOL latency:>2`、输入/输出全文词搜索、分数筛选及 `-has:endTime` 空值检查；搜索条与侧栏编辑同一筛选状态，查询可编码进 URL。该搜索条依赖 v4 数据模型，不能当作所有旧部署现状。[Filter Search Bar](https://langfuse.com/docs/observability/features/filter-search-bar)

**读执行。** 一个 trace 聚合一次请求的嵌套 observations，session 可再聚合多次 trace。官方建议 Agent 循环的每次模型调用分别记为 generation，并与 tool 调用交错；若整段循环只有一个 generation，用户只见最终输出与汇总费用，无法定位哪轮决策或工具结果导致问题。[数据模型](https://langfuse.com/docs/observability/data-model)、[良好 Trace 的形状](https://langfuse.com/docs/observability/best-practices) Trace 详情的树与时间线分别回答「谁包含谁」和「何时发生」；官方更新日志称两者均可看指标与分数，并支持按类型、ID、名称在 trace 内找节点。[New Trace View](https://langfuse.com/changelog/2025-03-19-new-trace-view) 根 observation 的输入输出用于列表预览、评估和实验比较；模型消息若按标准 role/content 结构送入，可读成对话，合约内的 tool_calls 才会成为工具卡片。空字段可能是埋点或根节点投影问题，不能由 UI 推断为用户没有输入。[良好 Trace 的形状](https://langfuse.com/docs/observability/best-practices)

**看 Agent 与费用。** Agent Graph 的 Aggregated 默认按步骤名合并重复调用并显示次数，适合把握结构；Expanded 把每次调用独立展开，适合追单次执行。自动图可由 observation 的时序与嵌套推断，因此图上的连线不应当作独立证实的业务因果或授权链。[Agent Graphs](https://langfuse.com/docs/observability/features/agent-graphs) generation/embedding 的 token 与费用可采集，也可按模型定价推算，采集值优先；模型匹配失败就不能自动算成本。会话页可重放跨 trace 交互并添加 session score，指标可按模型、用户、标签、时间等维度分析，但前提是这些属性确实被采集。[Token & Cost Tracking](https://langfuse.com/docs/observability/features/token-and-cost-tracking)、[Sessions](https://langfuse.com/docs/observability/features/sessions)、[Metrics](https://langfuse.com/docs/metrics/overview)

## LangSmith：会话轨迹定位，再钻到 Run

**找执行。** tracing project 的 Threads、Traces、Runs 三种范围可以切换；筛选支持属性、输入/输出内容、结构化键值和保存视图。大型 trace 的 Details 内还可筛出匹配 run，并在「只看匹配」「显示全部」「最相关」间切换，以免排障时失去父子上下文。官方同时说明全文索引最多取 250 字符，不能把它当作任意长正文的完备搜索。[Filter traces](https://docs.langchain.com/langsmith/filter-traces-in-application)

**读执行。** 2026-09-24 官方发布的 Trajectories 是 thread 上跨 trace 的阅读投影：将人、模型、工具、子 Agent 的消息和动作按首次出现顺序各呈现一次，帮助先找行为偏离，再跳到底层 trace 核对输入、输出、重试与嵌套细节；完整 trace 才是执行细节的依据。该功能发布说明称目前在美国区所有计划开放，不能推断其他区域可用。[Trajectories 发布说明](https://www.langchain.com/blog/langsmith-trajectories-tracing) View traces 文档把 Trajectory 定义为阅读会话的入口：每轮串起模型回复、工具调用和结果，子 Agent 作为单独动作进入嵌套视图；同轮并发工具可折叠为一组。Turns 给每轮输入输出摘要，Details 则看具体 run 的输入、输出、耗时、token、错误和 metadata。从轨迹中的消息或工具卡可直接跳对应 run。这是「先理解行为，再找故障节点」的明确工作流，而非仅展示一棵技术树。[View traces](https://docs.langchain.com/langsmith/view-traces) Threads/Turns 依赖 `thread_id` 元数据；没有就只能按独立 trace 看。文档又要求所有 child runs 传播 `thread_id` 或 `session_id`，否则 thread 筛选、token 和费用汇总不全。[Configure threads](https://docs.langchain.com/langsmith/threads)

**看费用与评价。** trace tree 展示整条 trace 总费用、父 run 聚合与子 run 明细；项目统计和 dashboard 看跨执行趋势。费用分输入、输出和 Other，后者可容纳工具或检索等手动上报成本。自动推算需 token、model/provider 与价格，故缺失时不能把空费用读成零花费。[Cost tracking](https://docs.langchain.com/langsmith/cost-tracking) 官方支持在 trace/run 内直接人工反馈、送入 annotation queue，以及以单 run 或多轮 thread 为评价对象；这些是后续质量判断，不等同于执行状态码。[Inline annotation](https://docs.langchain.com/langsmith/annotate-traces-inline)、[Online evaluators](https://docs.langchain.com/langsmith/online-evaluations-llm-as-judge)

## Arize Phoenix：按跨度检索，并把质量标注附回执行

**找执行。** Phoenix 的 SpanKind 包含 AGENT、TOOL、LLM、RETRIEVER 等；trace 由根 span 和嵌套子 span 组成。官方 Filter Expressions 说明 UI 的 spans、traces、sessions 表分别有筛选条：可查 `span_kind == 'RETRIEVER'`、`error_count > 0`、`total_cost > 0.25`，也可按整个会话中的错误 turn、工具次数及 annotation 过滤。`is None` 用于真正的缺失值；对缺失属性直接写 `!=` 不会匹配，错误排查不能混淆「没有记录」与「不等于某值」。session 筛选标注为 Phoenix 19.18.0+。[Trace 模型](https://arize.com/docs/phoenix/learn/tracing)、[Filter Expressions](https://arize.com/docs/phoenix/tracing/how-to-tracing/filter-expressions)

**读执行与评价。** 官方 tracing 教程以分类→检索或工具→生成的客服 Agent 为例，要求能从一个请求钻到 LLM、tool、retrieval 的父子 span，再把多轮归入 session；这是教程所描述的工作流，本次未运行教程。[Tracing Tutorial](https://arize.com/docs/phoenix/tracing) Annotation 可落在 span、检索文档等不同对象上；UI 人工标注与模型评估结果均可附着并被筛选。检索相关性、模型答案质量和用户反馈应保留各自对象与来源，而非合成一个「成功」标签。[Annotations Concepts](https://arize.com/docs/phoenix/tracing/concepts-tracing/concepts-annotations)、[Evaluation](https://arize.com/docs/phoenix/evaluation/evals)

**看费用。** Phoenix 官方文档要求 LLM span 提供 token 与 model/provider 等 OpenInference 属性，内置或自定义价格据此计算，费用可卷到 trace、session、project；详情可看 span 的输入/输出 token 成本。文档把项目「成本趋势」「最贵模型」标为 coming-soon，不能据此宣称当前 Phoenix 界面已有两项图表。[Cost Tracking](https://arize.com/docs/phoenix/tracing/how-to-tracing/cost-tracking)

## 跨产品比较：界面回答的问题与数据前提

| 用户问题 | 文档可证实的界面办法 | 对 Fusion 的数据前提与边界 |
| --- | --- | --- |
| 哪次执行值得看？ | Langfuse 保存异常/高费用 Observation 视图；LangSmith 在 Threads/Traces/Runs 间切换并查子 run；Phoenix 按 span/trace/session 条件、评价和缺失值过滤。[Langfuse](https://langfuse.com/faq/all/explore-observations-in-v4)、[LangSmith](https://docs.langchain.com/langsmith/filter-traces-in-application)、[Phoenix](https://arize.com/docs/phoenix/tracing/how-to-tracing/filter-expressions) | 稳定的任务/会话/执行 ID、时间、状态、类型、筛选字段；无数据与筛选无结果须区分。 |
| 错在何处、先后如何？ | Langfuse 树/时间线及汇总/展开图；LangSmith Trajectory→Details；Phoenix 根/子 span。前者的自动图只是推断结构。[Langfuse](https://langfuse.com/docs/observability/features/agent-graphs)、[LangSmith](https://docs.langchain.com/langsmith/view-traces)、[Phoenix](https://arize.com/docs/phoenix/learn/tracing) | 明确 parent、起止、状态、重试和 Agent 身份；树表示包含，时间线表示重叠，业务交接需独立事件证据。 |
| 模型/工具实际读写了什么？ | 三者均把输入输出放进具体 observation/run/span 详情；LangSmith 的会话轨迹还就地呈现工具结果。[Langfuse](https://langfuse.com/docs/observability/best-practices)、[LangSmith](https://docs.langchain.com/langsmith/view-traces)、[Phoenix](https://arize.com/docs/phoenix/tracing) | 只展示已授权、已采集、已脱敏的数据；缺失、截断、隐藏及未采集要有不同标记。 |
| 费用和质量属于谁？ | Langfuse 与 Phoenix 费用从模型调用向上汇总；LangSmith 还可单列手动成本；反馈/评估可附到不同层级。[Langfuse](https://langfuse.com/docs/observability/features/token-and-cost-tracking)、[LangSmith](https://docs.langchain.com/langsmith/cost-tracking)、[Phoenix](https://arize.com/docs/phoenix/tracing/how-to-tracing/cost-tracking) | 保留价格来源、币种、token 明细、归属 ID、估算标志和评价对象；未知成本不可算零，执行成功不可等同答案正确。 |

## 静态界面证据：Langfuse 如何组织阅读

已查看[官方 Trace 界面截图](https://langfuse.com/images/docs/tracing-overview.png)，来源为[Observability Overview](https://langfuse.com/docs/observability/overview)。截图中，执行表提供搜索、筛选和视图入口；打开执行后用嵌套树保留上下文，选中操作的 Preview 展示结构化 Input/Output，Scores、Log View 与标注入口围绕同一操作组织。

对截图的设计推导：列表负责发现值得看的执行，树负责定位，详情负责证据。UUID 可以复制，但不应占据每行最显眼的说明位置。这一组合比平铺 `tool.call / llm.call` 更能解释工作。官方截图与新版文档可能对应不同版本，本文没有将它们拼成一个已实测版本。

## 当前 Fusion 的产品对象与观测边界

以下产品入口已从 `components/console/web/src/components/product-shell.tsx`、`app.tsx` 核对；领域边界结合[Automation 编排 ADR](/technical/adr/automation-task-orchestration.md)、[Bot 与 Workflow 编排 ADR](/technical/adr/bot-chat-workflow-orchestration.md)和 `contracts/automation/v1/model.go` 核对。用户确认的术语边界已同步至[产品领域模型](/business/product-strategy-and-domain-model.md#当前工作面与观测术语校准2026-09-29)。

| 当前入口 | 用户已有对象 | 建议的观测组织 | 不能混淆的边界 |
| --- | --- | --- | --- |
| Fusion Bot | 对话、消息、项目、参与协作的 Agent | 对话中的某次处理 → Agent 动作、模型与工具调用；必要时跨轮阅读 | Conversation 是容器；Turn 是一次处理；消息不等于模型调用；内部原生 Session 不是新产品入口 |
| Tasks | 研发任务、Workflow、WorkNode、执行尝试 | Task → WorkNode → Attempt → 具体调用 | DAG 依赖和产物交接来自 Workflow 事实；Span 父子关系不自动等于 DAG 依赖 |
| Fusion Agents | 自动化定义、发布版本、运行记录、节点尝试 | Automation Run → 节点与尝试 → 具体调用；可回到定义/版本 | 现行 Automation 独立于 BotConversation 和普通研发 Task，不强制属于某段对话 |
| Agent Sandbox | 运行环境 | 作为执行环境筛选和诊断上下文 | 环境状态不等于业务执行状态；不能靠 Pod/Session ID 替代业务归属 |

Bot 发起 Task 时，用持久化 ActionProposal/ActionResult 回执建立关联并交叉跳转。发起 Turn 结束不意味着后台 Task 结束，不能把两段执行直接合成一个根节点。多 Agent 交接同样需要可证实的委派/调用关系；相邻时间和相同名字不能证明因果。

需要后续迁移的存量术语包括：观测导航的 `Agent Sessions`、`ObservabilitySessionPage` 页面文案、筛选项的「开发机 Agent / Serverless Agent Bot / 助手会话」，以及旧领域文档中独立 Agent Session 工作面的描述。`agent_session`、`agent_cowork`、`cowork/*` 等兼容字段和 URL 应按消费者与持久身份逐项处理，不做全库字符串替换。现有观测 workload 枚举也不能直接当成新产品分类，尤其不能仅凭 `all` 入口就宣称独立 Automation 已完整接入。

## 当前页面与数据契约核对

| 发现 | 当前证据 | 对设计的约束 |
| --- | --- | --- |
| Run 预览仍平铺 Span | `components/console/web/src/pages/observability-runs-page.tsx` 的 `spans.map` 直接渲染；虽有时间条和 inspector，但父 ID 作为副标题，未恢复树。Task 观测页已有 `orderTraceSpans` 与折叠逻辑 | 共用显示结构，保持来源适配独立；不是给现有每行增加一根色条就完成层次设计 |
| LLM 的 `0ms` 有缺失时间的来源 | `libraries/telemetry/otel.go` 与 `projector.go` 将缺失或无效 `ModelCallStartedAt` 回退到事件结束时刻 | 不能把这些零值解释为模型瞬时完成；需时间来源/完整性标记。截图本身不足以确认每条零值根因 |
| Token 合计声明不一致 | `libraries/telemetry/model.go` 的 `TokenUsage.Total()` 将 input 定义为不含 cache；前端 `lib/observability-tokens.ts` 声称 cache 包含于 input，合计不再加 cache | 先结合 adapter 和真实 payload 核对统一口径；Reasoning 为 Output 子集。不能把截图大数字当已验证账单 |
| 有 Span 层次和基本归因字段 | `libraries/telemetry/model.go` 的 Span 包含 ParentID、WorkNodeID、Attempt、ToolCallID、Summary、起止、Tokens、Cost、序列区间 | 可以设计树、节点摘要和成本下钻；字段存在不代表每个来源都填充完整 |
| 正文已有独立平面，但逐调用关联仍需核验 | 同文件 ContentRecord 有 MessageID、WorkNodeID、SessionID、Sequence、正文来源与截断标记；没有显式 SpanID/ModelCallID/ToolCallID 字段 | 不应把整个 Turn 内容当某次模型的精确输入输出；要证明序列关联正确或补充明确关联契约。遵守现有正文授权与脱敏边界 |
| 部分图表和筛选只使用列表当前页 | `observability-runs-page.tsx` 总览请求 5 条，其他 Run 列表请求 50 条，LatencyDistribution 使用该批数据，文本/可用性筛选也在该批数据上做 | 只能标记为当前页样本，或改为服务端完整时间窗聚合；不能包装成全量分布/全局搜索 |
| 图表钻取未完整传递时间桶 | 同文件 `drillBucket` 只写 from，未写所点击桶的 to；星期/时段聚合还有维度语义 | 钻取必须复现原桶的起止、时区和维度，不能点一个桶查出另一段集合 |
| 汇总不等于完整明细 | `components/control-plane/internal/observability/run/query.go` 标明 `postgresql_run_index` 与 `detailEvidence: not_queried`；workload 枚举仍有旧类别 | 分开显示索引可用、Trace 可用、正文可用和数据新鲜度；后端在线不能证明每条执行采集成功 |

正文只应声称展示 Runner 实际可证实的内容。现有 `ContentBoundaryWarning` 已明确供应商内部隐式 system prompt 与最终 wire envelope 不可见，不应以「完整 Prompt」或隐藏推理回放误导用户。费用需保留可用性、估算来源和覆盖率；「有一条可计费调用」不等于整个运行费用完整。

## Fusion 界面建议

1. **入口先回答问题。** 以「失败执行」「异常耗时」「高费用」「低评价」等保存筛选进入执行列表；打开后保持筛选条件与上一行/下一行。列表至少能看当前产品已有的任务/执行标识、Agent、时间、状态、耗时，以及有数据时的 token/费用。此建议来自三家的检索工作流，不代表 Fusion 现成支持这些字段。
2. **单次执行用三层阅读。** 顶部给结果与异常摘要，中间用可折叠的 Agent/模型/工具树和时间轴定位节点，右侧详情解释该节点的输入输出、状态、耗时与费用。若当前产品的某个现有业务对象确实包含连续多轮，再在其详情里增加按时间阅读的投影；不为模仿竞品而新增「Agent Session」用户入口或强制 Session→Run 层级。并行、重试与跨 Agent 交接要显式标记，不能让推断出的图线承担因果证明。
3. **数据不完整也能排障。** 区分「0」「未知」「未采集」「无权限」「已脱敏」「尚在运行」「采集延迟」；分别给可操作说明。用户可从汇总费用下钻到每次模型调用及价格来源，从评价下钻到判分对象、方法和人工意见；没有这些底层证据时先展示状态，不造指标。
4. **将反馈闭环留在原上下文。** 允许对单节点、单次执行和整段会话分别记录人工评价；把不良样本引到评估/回归集合时保留源执行链接。评价是否自动计算、可否重跑，需由 Fusion 的真实能力另行确定。

### 页面组织与默认阅读顺序

建议观测默认进入「执行记录」，提供 Fusion Bot / Tasks / Fusion Agents 来源筛选；运行环境是筛选维度。保留成本分析与采集诊断，总览围绕失败、慢调用和高费用提供可钻取入口。删除独立 Agent Sessions 导航的设计定位；需要跨轮时，在既有 Bot 对话上下文呈现。

详情顶部显示业务标题、执行来源、结果、起止、耗时、已知费用及采集覆盖，再提供返回对话/Task/Automation Run 的入口。不要让 87 spans 或重复 UUID 代替业务标题，也不把 `success` 自动写成「任务达成」或「回答正确」。

主体建议有「执行过程」「时间线」两种阅读方式，并共用选中调用的详情面板：

- **执行过程**：Bot 按用户轮次和可证实的 Agent 动作阅读；Tasks 按 WorkNode/Attempt；Fusion Agents 按运行节点/Attempt。模型和工具有不同图标与类型，但主要标题应是已采集的动作摘要，如工具名及命令摘要。重复调用可聚合显示次数、总量和异常，能展开每一次；缺少摘要就诚实显示工具名，不生成未经证实的目的。
- **时间线**：共享时间轴显示实际开始、结束、并行、等待和重试；根运行耗时按墙钟时间，不能直接加总子 Span。等待原因、关键路径和耗时占比必须有对应事件/依赖证据；未知时间的调用不绘制成已知的零耗时。
- **调用详情**：按类型展示模型消息、工具参数/返回值、错误、用量/费用。原始属性和各种 ID 放进诊断区域；正文关联未证实时标记可见内容范围。节点选择同步到 URL，保留筛选、滚动位置及父级上下文。

默认展开失败或用户选中的路径，支持只看异常、模型、工具和节点内搜索。过滤时保留必要祖先，避免匹配结果失去所属 WorkNode/Agent。普通 Bot 单轮不强制显示 DAG；Workflow 已有 DAG 可作为另一投影。聚合视图、树、时间线和业务 DAG 分别表达重复、包含、时间、依赖，不应使用同一种连线暗示同一种关系。

### 改造顺序与验收

| 阶段 | 交付范围 | 验收条件 |
| --- | --- | --- |
| P0 可信数据与术语 | 当前产品来源映射、时间完整性、Token 口径、费用覆盖、正文关联和查询范围 | 每个数字有范围与来源；未知不填零；旧 ID 不丢失；无证据的归属明确未知 |
| P1 执行阅读 | 三种来源适配、树/时间线/详情共用显示、业务返回入口、异常定位、准确钻取 | 使用真实脱敏样本证明用户能找到具体步骤及输入输出证据，不能只验静态布局 |
| P2 分析与质量 | 保存视图、跨运行比较、人工评价、回归样本闭环 | 评价对象/方法/版本可追溯；需要的新采集字段与存储先完成，不造空图表 |

建议用以下情境验收，而非以「新增了几个图」验收：

1. **大量调用**：对用户截图同类的 87 Span 样本，用户无需逐行滚动即可定位所属执行、异常调用及重复工具；展开后可核对每次真实调用。摘要聚合不得隐藏失败。
2. **缺失时间与正文**：缺失模型开始时间显示时间未知；正文未采集、权限不足、截断与已脱敏分别标记。不能仅凭工具成功和空 Output 判定没有输出。
3. **并行与重试**：并发调用条可重叠，墙钟总耗时不重复累计；失败尝试和最终成功各自保留，能判断错误是否被恢复。
4. **费用归因**：运行总量可下钻到模型调用；缓存与 Reasoning 无重复计数；部分缺失的成本显示覆盖范围，使用单次增量而非累加多轮累计 usage。
5. **跨业务关联**：Bot 发起 Task 后分别显示两者状态；独立 Automation 可直接进入自己的运行分析，不依赖对话；同一环境中的无关执行不被归并。
6. **检索和钻取**：超过一页的数据仍能搜索与筛选；图表钻取结果与原时间桶一致，URL 可复现；索引有记录但 Trace 过期/延迟时给出具体状态。

后续实现须遵守现有 Console 设计规范：React 组织领域与受控状态、Tailwind v4 处理布局、shadcn/Radix 提供交互。桌面 1024/1440/1920px 验收，超宽场景增加 2300px；详情收放后核心动作可达，代码和宽时间线局部滚动。以上为后续验收标准，本轮未实施或运行这些浏览器验收。

## 交互评审修订：整体工作台与 Trace 身份

用户进一步指出：只有单次执行详情不构成完整可观测交互；缺少 Trace ID、Span ID 和依赖关系也不能作为合格的 Trace 视图。业务过程与技术证据应可相互定位，不能以业务摘要替代 Trace。

2026-09-29 的临时原型曾展示总览、执行记录、用量与成本、采集状态，以及 Trace ID、Span ID / Parent Span ID、父子树、跨 Trace Links 和业务依赖；UI 聚合组不制造 Span。原 `output/observability-v2-demo/` HTML 与说明已不在当前工作区，不再作为可访问的样例或验证入口。持久设计与证据边界见 [可观测性技术方案](../adr/task-agent-observability.md)和[页面设计要求](../../business/observability-page-design-requirements.md)。

用户进一步确认合并「执行记录」与「Trace 检索」：列表统一支持业务标题、执行 ID、Trace ID、Span ID；同一详情以「执行概览 / Trace 调用链 / 用量与成本」切换投影。唯一匹配的 Span ID 直接定位具体调用，返回列表保留筛选；跨 Trace Links 跳到关联执行的调用链。当时样例一条执行对应一个 Trace，不因此把这两个概念定义成永久一对一；将来确有跨执行技术检索需求时，再评估高级检索视图。

用户进一步指出事件应直接关联在 Trace 中，不应再独立为执行级页签。当时原型的 Span Events 在调用树上显示数量，从对应 Span 直接打开事件明细，并保留时间、内容、严重程度和所属 ID。移除全局事件入口及执行级事件页签；父 Span 不重复聚合子事件。遥测信号类型不同不是新增导航或页签的充分理由，页面层次应服从用户定位一次执行问题的路径。

上述内容记录当时固定数据原型的交互设计及检查，原型现已缺失，本次无法复核其浏览器结果；不能据此宣称正式采集或业务代码已经改造。

## 产品能力补全对照（2026-09-29）

本次重新核对 Langfuse 官方文档与当前 Fusion 源码。下表的「当前」区分固定数据 Demo 与正式实现，优先级为设计建议，不是已批准的实现排期。保留统一执行入口，事件留在 Span，沿用 Fusion Bot / Tasks / Fusion Agents；不按遥测类型继续拆顶层导航。

| 优先级 / 能力 | Langfuse 官方能力 | Fusion 当前边界 | 建议交互与用户价值 |
| --- | --- | --- | --- |
| P0 组合检索与保存视图 | 结构化条件、输入输出全文、保存视图、URL 查询；[筛选文档](https://langfuse.com/docs/observability/features/filter-search-bar)、[保存视图](https://langfuse.com/faq/all/explore-observations-in-v4) | Demo 有标题/ID/来源/状态和排序；正式 Query 主要支持范围、来源、模型、状态与分页，正文搜索及数值阈值未在该契约体现 | 执行列表组合 Agent、模型、工具、耗时、成本、错误、版本与正文词；保存「工具失败」「高费用」「长时间无进展」。匹配子 Span 时显示匹配原因并直达；同一查询驱动总量、图表和结果页 |
| P0 按调用类型展示证据 | 逐次 generation 的消息、模型与用量，结构化 role/content 和 tool_calls；[良好 Trace](https://langfuse.com/docs/observability/best-practices) | Demo 输入输出主要是字符串；正式已有独立正文平面，但 ContentRecord 没有显式 SpanID/ModelCallID，序列精确映射需证实 | 同一个 Span 详情按类型展示：模型消息与参数、工具参数与返回、检索 query 与命中文档及引用。保持来源、截断与正文授权状态，避免把整段对话当成一次模型请求 |
| P0 性能定位 | 树/时间线、节点指标；筛选支持 TTFT、tokens/s；[Trace View](https://langfuse.com/changelog/2025-03-19-new-trace-view)、[筛选字段](https://langfuse.com/docs/observability/features/filter-search-bar) | Demo 有共享时间轴但无首 Token、生成速率及等待分解；正式相关页面明确 TTFT 需补采 | 从「慢」下钻到具体调用，区分模型等待/生成、工具、重试和有证据的排队/审批等待；展示首 Token 延迟。父子耗时不能直接相加，关键路径需实际调度依赖 |
| P0 成本可解释 | 分用量类型的费用、采集/推算来源、自定义模型价格；[费用文档](https://langfuse.com/docs/observability/features/token-and-cost-tracking) | Demo 只有总 Token 与示例费用；正式已有细分 Token、费用 Breakdown、价格 ReleaseID 和推算来源 | 在模型 Span 展示 Input/Output/Cache/Reasoning 与价格依据、完整性；执行成本可定位最贵调用、重复调用与重试开销。解释「贵在哪里」，未知费用不填零 |
| P1 版本归因与比较 | release/version 关联、按维度分析；[版本](https://langfuse.com/docs/observability/features/releases-and-versioning)、[指标](https://langfuse.com/docs/metrics/overview) | 当前 Demo 无版本筛选、基线或比较；价格 ReleaseID 不等于 Prompt/Agent/Workflow 版本 | 保留 Agent、Workflow、Prompt、模型配置、代码 revision 的实际快照；列表选两个可比执行，比较输入输出、步骤、费用、耗时、评价。不同输入的生产样本只说明相关性，受控实验才用于验证改动效果 |
| P1 质量反馈与协作 | score、人工/自动评价、注释；[评价概览](https://langfuse.com/docs/evaluation/overview) | Demo 未有评价；知识模块已有人工检索相关性/答案正确性评价和 Trace/Span 关联字段，尚非通用执行质量闭环 | 在执行或具体 Span 就地标记问题、备注与预期结果；保留评价者、方法、对象和版本；分享受权限控制的定位链接。运行完成与答案正确分开表达 |
| P2 问题样本到回归 | 从生产样本建立数据集，运行实验并比较结果；[评价概览](https://langfuse.com/docs/evaluation/overview) | Demo 未有样本收藏到回归的动作；不能以知识评价中的 DatasetVersion 字段宣称已有通用实验平台 | 选中问题执行或模型调用→保存样本与预期输出→选择候选配置→运行评估→对照基线。每个样本和实验结果可回溯原始执行，工具有写入副作用时必须隔离回放 |
| P1/P2 趋势与告警 | 多维质量/成本/时延统计、可定制图表、阈值告警；[指标](https://langfuse.com/docs/metrics/overview)、[Dashboard](https://langfuse.com/docs/metrics/features/custom-dashboards) | Demo 固定五条数据；正式已有服务端全窗口汇总，但页面部分耗时分布/文本筛选只使用当前页 | 总览先支持按 Agent/版本查看错误率、P50/P95、费用和评价覆盖，再配置阈值告警；点击异常必须进入相同范围的执行列表，而非另建日志入口 |

建议第一轮优先演示四条完整路径：组合条件找执行→模型/工具/检索详情理解证据→定位耗时与成本→标记问题并与另一执行对照。质量回归和告警作为后续能力；无需先建一组空页面。

### 正式实现的基础约束

- 检索链路：`ObservabilityFilter → runs-list handler → observabilityrun.Query → PostgresRepository.Query`。证据：[前端过滤契约](../../../components/console/web/src/lib/observability-api.ts)、[查询与全窗口汇总](../../../components/control-plane/internal/observability/run/query.go)、[持久查询](../../../components/control-plane/internal/observability/run/postgres.go)。CodeGraph 本次 sync 成功、索引 complete；同名 Query 在多模块产生噪声，已读取明确文件核对，未把图上的同名关系视为业务调用证明。
- [正式 Span/Content 契约](../../../libraries/telemetry/model.go)已有层次、Attempt、模型、费用和序列，当前可见 Span 结构没有显式 Events/Links 字段。Demo 中的 Span Events/Links 是固定夹具能力，正式落地需核对 OTel 采集、持久化和查询映射，不能直接声称现有 API 已交付。
- [计价](../../../libraries/llm-pricing/cost.go)已有来源和不可变价格快照；[后端 Token Total](../../../libraries/telemetry/model.go)与[前端 Token Total](../../../components/console/web/src/lib/observability-tokens.ts)的 Cache 包含关系声明不一致。补齐成本 UI 前需核对归一化 payload，不能仅根据注释选一种算法。
- [知识质量模型](../../../libraries/knowledgequality/model.go)已有 TraceID/SpanID、命中、Helpfulness、Evaluation；[EvaluateQuality](../../../components/control-plane/internal/knowledge/quality.go)提供人工评价。应复用实际证据，不把局部能力说成完全缺失，也不把它等同于全产品统一评分。
- [当前 Run 页面](../../../components/console/web/src/pages/observability-runs-page.tsx)请求概览 5 条/列表 50 条，部分本地筛选和 LatencyDistribution 依赖该页；而 Workspace 汇总使用服务端完整窗口。实现中应明确样本范围并统一钻取，不能混为同一统计集合。
- 本次仅调研与更新设计记录，未改变 Demo 或正式产品；未实测 Langfuse 登录态功能或 Fusion 生产数据。

## 云控制台交互一致性（2026-09-29）

用户要求沿用此前其他页面的云厂商控制台优化。当前 Demo 对齐 [Console 设计 ADR](../adr/console-frontend-design-system.md) 中的 Agent Sandbox 云主机控制台布局，以及正式 `development-environments-page.tsx` 的属性行、服务表格和共享控件组合；外部参照为 [Cloudscape 表格模式](https://cloudscape.design/patterns/resource-management/view/table-view/) 与 [上下文分栏](https://cloudscape.design/patterns/resource-management/view/split-view/)。不引入外部 UI 库，不改变已确认领域入口。

已实现紧凑执行资源表、密度切换、横向滚动时固定身份和操作列、底部就地摘要及完整详情钻取；详情的身份、状态和关键属性集中，Trace ID 和 Span 证据面板压缩重复留白，主体局部滚动。保留黑白灰、系统字体、无卡片工作面，以及共享 Button/Select/Table/Tabs/Dialog。修改仅限固定数据 HTML 原型。

验证：原有 120 项浏览器场景通过；新增 48 项云控制台检查通过（1024/1440/1920/2300px，900px 高度），包括摘要选择、关闭回焦、过滤失配、密度、固定列、ID 复制和生产 computed style。TypeScript、production build、39 项共享 UI 测试通过。在用浏览器标签页已刷新并展示执行摘要；未提交、推送或部署正式业务。

## Agent Tasks 指标补全（用户补充，2026-09-29）

用户要求覆盖任务成功率、工具调用总数、各 WorkNode 耗时、上下文利用率、Subagent 数量及各自上下文/Token 消耗。当时 HTML 原型按以下归属演示交互；原型已缺失，以下不作为当前实现证明：

- 列表与总览按当前范围显示 Task 成功率及样本分母、工具尝试总数、总 Token、Subagent 实例数。该次迭代固定示例只有一条 Task，不以百分比掩盖样本大小；正式统计必须覆盖完整查询窗口，不能以当前分页作为分母。
- Task 概览展示整体调用和用量指标、WorkNode 明细、主 Agent / Subagent 消耗归属。Task 总量只累计叶子调用；WorkNode 包含其 Subagent 消耗；Agent 明细只计直接调用，两个切面不可重复相加。缓存输入属于输入子集。
- 上下文按逐请求实际占用量 / 有效容量计算，每个 Agent 独立展示快照与峰值，不用累计 Token 代替。未知、无模型调用与有效零值分别表达。上下文快照可定位模型 Span，再沿父关系回到 Subagent / WorkNode。
- 示例补充独立 Subagent Span、请求 Token 分项及自定义 `fusion.context.*` 投影字段。不是新增生产采集能力，也不将这些自定义字段声明为 OTel 标准。未采集的上下文压缩、等待时长与质量评分没有填入假值。

本轮验证：TypeScript、production build、39 项共享 UI 测试、指标守恒与 Trace 合同检查通过；列表与 Task 概览在 1024/1440/1920/2300px 下无页面横向溢出，宽表局部滚动；已验证键盘选择、焦点、筛选联动和指标到 Span 的跳转。截图与浏览器记录见 `output/playwright/observability-task-metrics/`。此前 120/48 项是上一版验证，本轮未全量重跑。正式 API、采集与业务页面未修改。

## 渐进披露修正（2026-09-29）

用户指出上一版全部展开造成认知负担。指标能力不删除，默认展示规则调整为：任务结果 + 四项摘要 + WorkNode 列表 → 单个 WorkNode → 单个 Agent → 上下文请求证据。WorkNode 与 Agent 同级互斥；更多任务指标默认折叠，并与节点明细互斥。Trace 快捷入口保留，失败节点提供直达失败调用，避免逐级展开成为排障障碍。移除 Task 概览页签右侧重复摘要。

修正规则：指标定义必须配套默认可见层级、触发与返回方式，不将采集能力清单等同首屏信息。首屏回答结果、主要消耗和异常节点，底层调用证据在明确操作后展示。共享 Radix Disclosure 负责展开语义和键盘行为，不增加独立分析页或事件页签。

验证：1024/1440/1920/2300px 默认与证据展开、键盘操作、单项展开、上下文默认隐藏及重置、更多指标互斥、模型/失败工具 Span 下钻通过；TypeScript、production build、39 项共享原语和数据合同通过。截图与 15 条记录在 `output/playwright/observability-progressive/`。本修正覆盖上一版全展开截图，仍仅为固定数据原型。

## WorkNode 子页面决定（2026-09-29，覆盖内联节点折叠）

用户确认 WorkNode 应点击进入子页面，子页面内支持 Task、WorkNode 选择切换。原型新增独立 `page=worknode` 路由，由 run / node 参数定位，Task 概览不再承载内联节点明细。子页面提供面包屑、Task / WorkNode 选择器、前后节点切换及返回所属 Task；Agent 用量与上下文证据维持按需展开。

切换 Task 默认选第一个有效 WorkNode，清空下层选择，保留选择器键盘焦点。节点/Task 状态由 URL 恢复；无效组合不静默回退。进入 Trace 保留来源节点并提供返回入口。新增第二条成功 Task 演示跨任务切换，当前固定集合为 6 条执行、2 条 Task；历史单样本数据不再代表当前 Demo。

TypeScript、production build、39 项共享原语、数据合同和 19 条浏览器记录通过；记录包含 1024/1440/1920/2300px 默认及展开布局、选择器、边界、刷新/历史、Trace 返回、下层状态清除与错误路由。证据位于 `output/playwright/observability-worknode-page/`。正式业务与采集仍未改动。

## 尚未验证（真实系统与采集链路）

- 未亲自操作 Langfuse、LangSmith、Phoenix 实例；以上 UI 操作均为官方文档/更新日志所述，不能视为本次实测。Langfuse v4、LangSmith 不同项目存储/版本、Phoenix 19.18.0+ 的界面可能不同。
- 已核对上述 Fusion 页面和关键契约源码；未取当前部署的认证请求、完整脱敏 Trace 样本或账单交叉核对。截图中每个数字、各来源实际覆盖率、精确逐调用正文关联和价格口径仍需运行态验证。
- 三种来源的适配、页面改造、评价闭环、旧路由兼容迁移均未实施。产品术语校准已记录；具体页面方案为 draft。
