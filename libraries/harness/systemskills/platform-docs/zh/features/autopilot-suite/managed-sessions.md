# Sessions 会话与用量

> 在托管代理 → Sessions 与统一用量工作台管理多轮有状态云端会话，处理 idle_warm / idle_cold 恢复、MCP Ask 工具审批放行与企业版 Trace 瀑布图。

> 官方文档：https://skymythos.ai/zh/docs/managed-sessions/

在 **Autopilot** 中，每一个对外提供服务的 **Managed Agent** 都可以承载成百上千条跨调用方、跨渠道并发的多轮有状态会话——即 **Managed Agent Session（`DomainSession`）**。平台将每次对话的状态快照、工具调用流、MCP 审批等待（`waitRevision`）、Token 用量及 OpenTelemetry `Trace` 串联在同一追踪闭环中。

## 什么是 Managed Agent Session

与一次性无状态脚本执行不同，Managed Agent Session 为每个调用方（`callerId`）保留独立的多轮上下文、隔离沙箱与持久化恢复能力，统一承接四大入口：

| 接入通道标识 | 适用入口 | 会话隔离与路由特征 |
| --- | --- | --- |
| `OpenAPI` | 原生 Session API / OpenAI Agents / Anthropic Compat 接口 | 依据 WorkSpace Scope 与调用方凭据创建并推进连续轮次 |
| `IM 机器人（im:<provider>）` | 飞书、Lark、Slack、企业微信、钉钉机器人频道 | 按企业 IM 会话或个人绑定账号隔离历史（`keepPerUserHistory`） |
| `控制台测试（console）` | 在 `托管代理 → Sessions` 或详情页手动点击“发起测试会话” | 直接绑定已发布 Agent 版本与指定环境，方便灰度验收与审批联调 |
| `沙箱（sandbox）` | 沙箱内部或子任务协同调起的托管会话 | 沿用托管环境与统一观测链路 |

## 会话生命周期与状态机

进入 **`托管代理 → Sessions`**（`agents/sessions`），顶部状态胶囊支持按活跃、待审批、休眠和终态快速过滤。每个 Session 在生命周期中清晰处于以下状态之一：

| 状态枚举 | 含义与恢复语义 | 操作指引 |
| --- | --- | --- |
| `queued` | 会话轮次已受理入队，等待沙箱执行槽位 | 无需重复提交，等待自动调度运行 |
| `running` | 智能体正在沙箱内推理、读取知识库或执行允许的工具 | 在详情页可通过 SSE 实时流观看模型与工具事件 |
| `idle_warm` | 本轮回复完成，进入**热休眠待续**（沙箱保活窗口内可秒级续接） | 发送下一轮消息（`user.message`）即可直接继续上下文 |
| `idle_cold` | 长时间无后续输入，已释放热计算资源并落盘为**冷休眠快照** | 发送新轮次消息时控制面按快照自动冷唤醒恢复 |
| `waiting_approval` | 命中工具策略 **`Ask`**（或高敏授权门禁），**已挂起释放算力等待人审** | 责任人在 Sessions 详情页点击**批准放行**或**拒绝调用**后立即续跑 |
| `waiting` | 等待外部异步回调或前置条件就绪 | 保持等待，勿手动重复新建冲突会话 |
| `completed` / `succeeded` / `failed` / `canceled` | 终态（已完成 / 已失败 / 手动终止） | 可回看对话事件与费用明细 |

> **界面说明**：托管代理 → Sessions：统一查看 IM、OpenAPI 与控制台发起的所有多轮有状态会话与审批状态
> - 1. **托管代理 → Sessions**：从托管代理二级栏进入会话列表。
> - 2. **发起测试会话与筛选**：按状态或 Agent 筛选，或发起测试会话。
> - 3. **多通道会话与 Trace**：查看会话状态、轮次和 Token 用量。企业版还可查看调用链。

## 会话详情、工具审批门禁与 Trace 瀑布图

点击任意会话进入 **`托管代理 → Sessions → Session 详情`**（`agents/sessions/:sessionId`）：

- **顶部 KPI 与绑定元数据**：展示总 Tokens（含未缓存输入 / 输出 / 缓存读写）、累计轮次、活跃执行耗时、默认模型，以及关联的 `Environment & imageDigest`、`Managed Run ID`、`Trace ID` 与 `Wait Revision`。
- **行内工具门禁审批（MCP `Ask` Policy）**：当智能体尝试调用被标记为 `Ask` 的高敏工具（例如修改外部工单状态或写入配置）时，页面自动呈现**待审批工具门禁**面板，展示工具名称、审批 ID 与调用参数；审批时控制面校验 `expectedWaitRevision` 防并发错乱，点击**批准放行**或**拒绝调用**并附带可选原因后，Session 沿断点恢复执行。
- **会话时间线与多轮续聊**
  1. **对话与工具**：按序号展示 `用户输入`、`工具调用`、`工具结果`、`智能体回复` 与实时 SSE 事件流；非终态会话可直接在底部继续发送下一轮消息（无缝唤醒 `idle_warm` / `idle_cold` 会话）。
  2. <Enterprise /> **Trace 瀑布图**按 `managedRunId` 关联模型与工具调用，可跳至[执行详情](zh/features/observability.md)。社区版和追踪数据尚未到齐的会话显示 Token 与耗时摘要。
  3. **原始事件 JSON**：面向研发联调，查看未经摘要处理的完整事件 Payload。

会话失败时可先查看错误摘要，再展开**查看技术详情**排查工具授权、模型或运行环境。对外分享前请移除凭据和个人信息。如果 IM 对话提示个人授权不足，请按引导完成账号绑定和相应连接授权，再回到对话重新提问。

> **界面说明**：Session 详情页：查看完整元数据绑定、处理 MCP Ask 工具审批门禁并切换 Trace 瀑布图（企业版）
> - 1. **会话与运行环境**：查看 Agent 版本、接入通道、环境与 Trace 标识。
> - 2. **MCP Ask 工具审批**：核对待审批工具及参数后选择放行或拒绝。
> - 3. **会话与排查视图**：在对话与工具、Trace 瀑布图（企业版）和原始 JSON 间切换。

## 统一 Autopilot 用量观测与闭环下钻

进入 **`托管代理 → 观测 → 用量`**（`cowork/dashboard`），即可在同一界面观测整个 Autopilot 工作面下 **Managed Agents** 与 **Automations** 的综合消耗与运行健康度：

1. **工作负载视角切换**：支持在 **`全部 Autopilot`**、**`Managed Agents`** 与 **`Automations`** 三个分段间自由切换，并叠加对象 Agent、模型与时间窗（24 小时 / 7 天 / 30 天）过滤。
2. **统一 KPI 指标带**：实时汇总总 Tokens、估算模型成本、Managed Sessions 活跃/待审批分布与 Automation 运行数及成功率。
3. **高消耗会话**。选择智能体，打开对应的会话详情，核对 Token 用量与耗时。企业版还可查看 Trace 瀑布图。点击“返回用量”可保留原筛选条件（`from=usage`）。

> **界面说明**：托管代理 → 用量（`cowork/dashboard`）：统一观测 Managed Agents 与 Automations 的 Token 成本与会话明细
> - 1. **工作负载与时间筛选**：切换全部 Autopilot、Managed Agents 或 Automations，并选择时间范围。
> - 2. **统一用量指标**：查看总 Tokens、估算成本、Sessions 与运行数。
> - 3. **高消耗会话与智能体分布**：查看会话与用量。企业版可进一步查看 Trace 瀑布图。

关于全平台各业务面的统一 OpenTelemetry 链路配置与费用核算说明，可继续参阅[可观测性与用量](zh/features/observability.md)；若需系统化的上线选型、MCP 分级门禁与 OpenAPI 集成范式，可参阅[案例 8：企业 IM 值守助手](zh/practice-cases/practice-managed-agents-im.md)与[案例 9：OpenAPI 与兼容协议集成](zh/practice-cases/practice-managed-agents-openapi.md)。
