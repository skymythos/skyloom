# 案例 9：通过 OpenAPI 与兼容协议集成 Managed Agents

> 使用工作区 OpenAPI 密钥对接原生 Autopilot 会话接口或 OpenAI / Anthropic 兼容协议，配置 callerId 记忆隔离、消费 SSE 事件流、处理 Wait Revision 审批并在用量工作台核算成本。

> 官方文档：https://skymythos.ai/zh/docs/practice-managed-agents-openapi/

以工单门户为例，业务后端可以创建智能体会话、接收实时事件，并把工具审批交给有权限的用户。请求字段和可复制的命令见 [Harness OpenAPI](zh/openapi/index.md)。

## 协议入口选型

在代理详情的**概览 → 接入通道 → OpenAPI** 中点击**配置**，启用并发布后，同一个发布版 Managed Agent 可同时通过三条接口路线被外部系统调用（详见 [Managed Agents 托管智能体](zh/features/autopilot-suite/autopilot.md)）：

| 接口方案 | 请求端点 | 适用场景与权衡 |
| --- | --- | --- |
| **原生 Autopilot 会话 API** | `POST /api/v1/autopilot/agents/{slug}/sessions` | 完整支持 SkyMythos 的 `callerId` 传递、`waiting_approval` 状态回调与 `Wait Revision` 审批接口，推荐自研业务系统优先使用 |
| **OpenAI 兼容协议** | `POST /api/autopilot/compat/openai/v1/agents/sessions` | 已有调用方使用 OpenAI Agents / 聊天风格 SDK 时，可直接按兼容格式创建会话与流式续聊 |
| **Anthropic 兼容协议** | `POST /api/autopilot/compat/anthropic/v1/sessions` | 现有工具链已适配 Anthropic Sessions / Events 协议时，平滑接入并共享沙箱与观测链路 |

## 集成落地分步指南

### 1. 按系统隔离签发最小权限 OpenAPI 密钥

  进入 **团队 → OpenAPI 密钥**（参考 [OpenAPI 密钥](zh/features/openapi-keys.md)），为“测试环境”和“生产环境”各自创建独立的 OpenAPI Key：
  - 仅勾选调用 Autopilot 会话与读取结果所需的最小权限域，避免长期使用全权工作区管理员密钥；
  - 通过后端服务或网关注入请求头，严禁将密钥硬编码进浏览器前端代码；
  - 为密钥设置可审计的命名（如 `prod-ticket-triage-gateway`）与轮换记录。

> **界面说明**：在 OpenAPI 密钥面板为每个外部系统签发独立 Key 与最小权限域
> - 1. **团队 → OpenAPI 密钥**：在团队导航中进入密钥管理。
> - 2. **新建密钥**：按需要的权限域与资源创建密钥。
> - 3. **密钥台账**：查看密钥权限、状态、使用与到期信息。

### 2. 使用 `callerId` 严格隔离调用方会话与记忆

创建原生会话时，由后端填入稳定的 **`callerId`**（如包含租户标识的用户 ID），将返回的 `data.id` 绑定到当前用户和工单。续聊时先验证归属，再将会话 ID 放入[事件接口路径](zh/openapi/index.md)。
- 开启 `keepPerUserHistory` 后，按调用方区分个人记忆。仍需在业务后端控制谁能查看会话、读取事件和提交审批。
- **审慎评估 `extractSharedInsights`**：仅在明确允许提炼共性排查经验的内部研发/运维场景，经过数据规范评估后再启用跨会话共享洞察；面向外部客户或多租户业务保持关闭。

### 3. 消费 SSE 事件流并接入人工审批（`expectedWaitRevision`）

推进会话后通过服务端 SSE 接收实时推理与工具事件：
- 若会话进入 `idle_warm` 或 `idle_cold`，下次只要沿同一 `sessionId` 发送下一轮消息，控制面会自动唤醒上下文，无需应用侧重复拼接全部历史；
- 若业务涉及 `Ask` 门禁触发 `waiting_approval`，可在自有系统 UI 展示待审批工具名、参数与当前 `waitRevision`，由审批人确认后调用审批接口并传入 **`expectedWaitRevision`**——若同时有另一名管理员已处理该次审批，并发校验会直接拦截重复放行。

### 4. 在 Autopilot 用量看板做分 Agent 成本治理与排障

  集成上线后，定期在 **`托管代理 → 观测 → 用量`**（`cowork/dashboard`）切换 **`Managed Agents`** 视角核查运行表现：
  - 对比各 `Slug` 在 `24h` / `7d` / `30d` 内的总 Tokens、估算模型成本及待审批积压情况；
  - 打开高消耗会话，核对 Token 与耗时摘要。点击“返回用量”保留筛选条件。
  - <Enterprise /> 在 Trace 瀑布图中检查是否有重复的 MCP 调用或耗时过长的模型请求。

> **界面说明**：托管代理 → 用量：按 Managed Agent 跟踪 OpenAPI 接入的总 Tokens、估算成本与高消耗会话
> - 1. **工作负载与时间筛选**：切换全部 Autopilot、Managed Agents 或 Automations，并选择时间范围。
> - 2. **统一用量指标**：查看总 Tokens、估算成本、Sessions 与运行数。
> - 3. **高消耗会话与智能体分布**：查看会话与用量。企业版可进一步查看 Trace 瀑布图。

## 生产集成检查表

- [ ] **密钥托管与轮换**：每个调用方系统使用独立 OpenAPI Key 并存放在后端密钥管理服务，不出现在前端打包产物中。
- [ ] 用两个用户分别创建会话，确认工单门户会拒绝用户访问对方的会话和审批请求。
- [ ] **版本发布策略**：生产集成绑定固定发布版本（`pinned`），新提示词或新 MCP 先在独立测试 Slug 或测试版本号验证通过后再切流量。
- [ ] 保存会话 ID。如果详情中有 `data.session.traceId`，一并记录以便排查。
