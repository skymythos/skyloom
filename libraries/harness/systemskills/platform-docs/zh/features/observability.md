# 可观测性与用量

> 查看运行摘要、Token 用量和模型费用估算，了解企业版的采集状态、执行追踪与内容审计。

> 官方文档：https://skymythos.ai/zh/docs/observability/

两个版本均支持查看运行摘要、统计 Token 用量、估算模型费用和接入 OpenTelemetry。排查问题时，可以先从执行记录复制 Trace ID，再到自己的追踪系统查询。

## 观测视图与 Autopilot 用量

在 **观测** 中查看各类运行记录，或到 **托管代理 → 观测 → 用量** 比较智能体和自动化任务的消耗。

| 视图名称 | 路由参数 | 核心用途 |
| --- | --- | --- |
| 总览（Overview） | `observability` | 聚合展示近期执行活跃度、成功与失败分布、耗时趋势及快捷下钻入口 |
| 执行记录（Executions） | `?scope=runs` | 按业务类型查找执行摘要，复制 Trace ID |
| 用量与成本（Usage & Cost） | `?scope=cost` | 按模型、时间与执行入口查看 Token 输入/输出/缓存读写及已知费用明细 |
| <Enterprise /> 采集状态（Collection） | `?scope=collection` | 检查 OpenTelemetry Collector 与 GreptimeDB 等遥测数据管道的采集连通与落库状态 |
| Autopilot 用量 | `cowork/dashboard` | 查看智能体用量分布和[高消耗会话](zh/features/autopilot-suite/managed-sessions.md) |

## 从业务对象下钻到 Trace 与 Span

<Enterprise /> **执行详情与内容审计**。在控制台打开会话瀑布图，定位耗时的模型请求和工具调用。只有开启内容采集且当前角色有权查看时，才能审计已采集的执行内容。

### 从原始业务入口定位记录

先确认你要排查的工作属于 **SkyBot Turn**、**Managed Agent Session**、**研发 Task（WorkNode Attempt）** 还是 **Autopilot Automation Run**，并在执行列表中找到对应业务记录，不要把不同入口的运行 ID 混为一谈。

### 查看上下文装配与阶段事实

进入下钻详情后，可分别查看本次执行实际装配的上下文（Context）、知识召回引用记录以及各阶段状态变化。

### 展开 Trace 与 Span 调用树

基于 OpenTelemetry 关联的 `Trace`（单次完整执行证据）与 `Span`（具体的一次模型推理、工具调用或门禁命令），逐层查看精确起止时间、输入输出摘要与报错堆栈，需要深度诊断时再核对底层运行时 Session ID。

## 解读 Token 用量、成本与常见诊断信号

排查运行异常时，可以从以下几项入手。

- **上下文膨胀信号**：如果某个节点连续多轮出现输入 Token 急剧攀升但输出很少，通常说明 Prompt 绑定了过宽的原始资料或上游全量历史，建议收窄具名输入绑定或改用知识库按需检索。
- **门禁循环信号**：当某个研发 WorkNode 出现多次 `Attempt` 重试且失败原因集中在同一测试报错，建议人工介入查看具体 Span 日志并补充清晰约束，而不是无限制自动重试。
- **费用缺失**时先核对模型计价配置。费用未知不代表免费。
- <Enterprise /> **采集状态**可用于排查 OpenTelemetry Collector 和 GreptimeDB 的连接或写入异常。

> **数据边界与隐私说明**
> 成员只能查看有权访问的运行记录。企业版可通过角色分别授予指标、Trace 和运行原文等权限。有关成员用量和成本分析，参阅[团队设置](zh/features/administration.md)与[角色与权限](zh/features/roles-permissions.md)。
