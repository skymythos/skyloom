# Managed Agents 托管智能体

> 在自己的环境中用 Autopilot 构建、发布并运行 7×24 在线的 Managed Agents，管理有状态多轮 Sessions、MCP 工具门禁（Allow/Ask/Deny）、企业 IM 运行时与兼容 OpenAPI 接入。

> 官方文档：https://skymythos.ai/zh/docs/autopilot/

**Autopilot** 将企业级 **7×24 托管智能体服务（Managed Agents）**、**有状态多轮会话（Sessions）** 与 **自动化编排（Automations）** 提供为相互关联的工作面，并配合统一用量看板与共享沙箱环境资源。

从一级栏进入 **托管代理**（`agents/managed`）或 **自动化**（`agents/flows`）；二级导航共享以下四个分组：

| 分组名称 | 包含页面与路由 | 核心职责 |
| --- | --- | --- |
| **Managed Agents** | `Managed Agents`（`agents/managed`）、`Sessions`（`agents/sessions`） | 定义、发布与托管长期在线的智能体，承载多轮有状态会话、审批挂起恢复与对外渠道接入 |
| **Automation** | `Automations`（`agents/flows`）、`轨迹`（`agents/runs`） | 面向定时/事件触发的单/多 Agent 自动化流程、内联试运行工作台与运行轨迹 |
| **观测** | `用量`（`cowork/dashboard`） | 统一观测 Autopilot 下 Managed Agents 与 Automations 的模型消耗、Session 活跃度与耗时 |
| **共享资源** | `环境`（`agents/environments`）、`Webhooks`（`agents/connections`） | 管理显式绑定运行时镜像（`runtimeImageId`）的共享沙箱环境与结果通知连接 |

> **界面说明**：Managed Agents 控制台：统一管理托管智能体、发布版本、7 天会话活跃度与多渠道接入
> - 1. **托管代理与会话**：从二级栏进入 Managed Agents 或 Sessions。
> - 2. **新建 Managed Agent 入口**：点击新建 Managed Agent 开始配置。
> - 3. **托管智能体、会话与用量**：查看版本、通道、近 7 天会话数及 Token 用量。

## 两阶段创建与三步配置向导

点击 **新建 Managed Agent**（`agents/managed/new`）后，系统采用统一的两阶段创建流：

1. **阶段一（智能体起草或手工进入）**：用自然语言描述服务职责、合规边界与接入目标，由 Platform Assistant 生成结构化草案，也可选择**表单自己创建**手动填写。
2. **阶段二（三步配置向导）**：
   - **步骤 1 · 定义智能体（Define）**：填写名称、职责和工作指令，选择模型与关联 Skills。需要复用现有员工配置时，点击**从员工导入**。
   - **步骤 2 · 接入系统与 MCP 门禁（MCP）**：挂载 Marketplace MCP 服务，配置凭据模式和工具级 `Allow` / `Ask` / `Deny` 门禁。被标为 `Ask` 的工具调用会在会话中挂起并等待人工确认。
   - **步骤 3 · 托管与接入**。在这里选择运行环境和固定的镜像版本（`runtimeImageId`），设置会话记忆策略，并按需配置 OpenAPI 和可用的企业 IM 通道。

导入员工时，核对预览中的当前值、来源值和不可用项，勾选要应用的字段。新建代理时必须勾选名称。常规创建入口会在应用后创建代理草稿并进入配置页。已有草稿如有未保存修改，请先保存。员工配置后续变更时，可点击**更新员工来源**重新预览并应用，再按需发布。如果来源在操作期间发生变化，请刷新预览后重试。当前发布态不支持挂载知识库，发布预检提示知识库不可用时需移除该配置。

OAuth 或企业连接器类型的 MCP 必须使用 **OBO 个人委托凭据**。支持工作区共享凭据的 MCP 需要选择工作区运行环境并补齐要求的环境变量。发布预检会列出缺失项，按提示修正后重试。包含 OBO MCP 的版本可发布用于 OpenAPI 对话。IM 中只有飞书和 Lark 支持个人 OBO 身份映射，调用者还需完成绑定和授权。群聊定时及委派等无人值守执行不支持 OBO，该版本也不能用于 Automation 流程。详见[定时与事件编排](zh/features/autopilot-suite/automations.md)。

> **界面说明**：选择 MCP 服务后，先核对凭据模式，再选择“配置工具”设置每个工具的权限。

## 管理已有代理

从**托管代理 → Managed Agents** 打开目标代理。详情页提供三个页签。

- 在**概览**的**接入通道**中找到 OpenAPI 或目标 IM 平台，点击**配置**。同一个代理可以绑定多个 IM 平台，绑定、解绑和通道开关立即生效。绑定 IM 时，新建代理或存在未保存修改的代理会先校验并保存草稿，再尝试绑定。绑定失败时请检查草稿和通道状态。各平台的准备步骤见[企业 IM 接入总览](zh/im-integration/index.md)。
- 在**智能体配置**中调整职责、指令、模型和 MCP 工具权限。保存草稿后，检查改动，再按需发布。
- 在**版本历史**中核对已发布版本，确认接入通道使用的版本。

> **发布前检查版本设置**
> IM 版本策略随代理草稿保存，并由该代理的 IM 通道共用。保存策略即可改变后续 IM 消息的目标版本，固定版本的切换不要求重新发布。选择“始终跟随最新发布版本”时，发布新版本会更新目标版本。切换版本时会创建对应版本的新会话，正在运行或等待审批的会话不会立即中断。

如果详情页提示当前发布版本使用旧配置快照，请进入**智能体配置**检查模型、工具和凭据后重新发布，以启用最新工具授权预检与冻结执行规格。

## 有状态 Sessions 与运行环境镜像锁定

- **DomainSession 生命周期**：每个外部调用、IM 对话或控制台测试会话均映射为独立的 `DomainSession`（支持 `idle_warm` 热恢复、`idle_cold` 冷唤醒快照及 MCP `Ask` 工具审批等待挂起），并可在 [Managed Agent Sessions 与统一用量观测](zh/features/autopilot-suite/managed-sessions.md)（`agents/sessions` 与 `cowork/dashboard`）查看事件流、审批记录与用量摘要。

<Enterprise /> 在[会话详情](zh/features/autopilot-suite/managed-sessions.md)中打开 Trace 瀑布图，可分辨耗时来自模型响应还是工具调用。
- **记忆隔离策略**：默认启用按调用方隔离的用户历史（`keepPerUserHistory`），并可按需开关“提炼跨会话共享洞察”（`extractSharedInsights`）。
- **显式运行时镜像绑定**：工作区环境（`agents/environments`）支持直接绑定平台登记的 `runtimeImageId`，控制面严禁静默回退到未声明的默认模板，确保每次托管会话运行在可验证的镜像版本上。
- **周期与事件编排补充**：若任务属于固定 Cron 调度、Webhook 或连接器事件触发的确定性步骤流，请从一级栏切换至 [Autopilot 自动化编排（Flows & Runs）](zh/features/autopilot-suite/automations.md)。

## OpenAPI 与兼容协议接入

开启 `OpenAPI` 接入后，外部系统可通过工作区 [OpenAPI 密钥](zh/features/openapi-keys.md) 调用以下三大入口创建并推进会话：

| 接口类型 | 端点路径 | 适用场景 |
| --- | --- | --- |
| 原生 Autopilot 会话接口 | `POST /api/v1/autopilot/agents/{slug}/sessions` | 依据服务 Slug 创建受控会话并发送多轮事件 |
| OpenAI 兼容协议接口 | `POST /api/autopilot/compat/openai/v1/agents/sessions` | 兼容 OpenAI 风格的会话创建与流式续聊集成 |
| Anthropic 兼容协议接口 | `POST /api/autopilot/compat/anthropic/v1/sessions` | 兼容 Anthropic Sessions/Events 协议的既有工具链接入 |

> **企业 IM 机器人统一收口至 Managed Agent**
> 原有基于单个员工详情页挂载的旧版 Role Bot 链路已下线，统一升级为 **Managed Agent IM 独立运行时**。如需将托管智能体接入飞书、Lark、Slack、企业微信或钉钉，请前往[企业 IM 接入总览](zh/im-integration/index.md)查看各渠道配置步骤。

> **Managed Agents 最佳实践指南**
> 想了解上线配置与灰度方法，可阅读[案例 8：用 Managed Agents 搭建企业 IM 值守助手](zh/practice-cases/practice-managed-agents-im.md)（来源模式、MCP `Allow/Ask/Deny` 分级与版本固定）与[案例 9：通过 OpenAPI 与兼容协议集成 Managed Agents](zh/practice-cases/practice-managed-agents-openapi.md)（密钥权限域、`callerId` 隔离与 SSE 审批处理）。
