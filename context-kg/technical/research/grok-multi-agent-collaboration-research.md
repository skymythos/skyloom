---
type: Technical Research
title: xAI Grok 多 Agent、群聊与人类协作边界调研
description: 以 xAI/Grok 一手公开资料区分 Grok 4 Heavy 并行推理、API 多 Agent、Grok Build、Grok Bot 与 Business/Enterprise 的协作模型。
tags: [xai, grok, grok-bot, multi-agent, collaboration, enterprise]
status: stable
generated: { by: codex, at: 2026-09-02T00:00:00+08:00 }
verified:
  - by: codex
    at: 2026-09-02T00:00:00+08:00
sources:
  - id: grok-4
    resource: https://x.ai/news/grok-4
    title: Grok 4（xAI 产品发布）
  - id: multi-agent-api
    resource: https://docs.x.ai/developers/model-capabilities/text/multi-agent
    title: Multi Agent（xAI API 文档）
  - id: build-workflows
    resource: https://x.ai/news/workflows
    title: Workflows in Grok Build（xAI 产品发布）
  - id: build-dashboard
    resource: https://x.ai/news/agent-dashboard
    title: Agent Dashboard in Grok Build（xAI 产品发布）
  - id: bot-collaboration
    resource: https://docs.x.ai/grok-bot/chat-and-collaboration
    title: Message and collaborate（Grok Bot 官方文档）
  - id: bot-approvals
    resource: https://docs.x.ai/grok-bot/approvals-security-and-privacy
    title: Approvals, security, and privacy（Grok Bot 官方文档）
  - id: bot-enterprise
    resource: https://docs.x.ai/grok-bot/teams-and-enterprises
    title: Grok Bot for teams and enterprises（Grok Bot 官方文档）
  - id: business-release
    resource: https://x.ai/news/grok-business
    title: Introducing Grok Business and Grok Enterprise（xAI 产品发布）
  - id: business-guide
    resource: https://docs.x.ai/grok/user-guide
    title: Grok.com User Guide（Grok Business/Enterprise 官方文档）
  - id: business-management
    resource: https://docs.x.ai/grok/management
    title: License & User Management（Grok Business/Enterprise 官方文档）
---

# 结论

截至 **2026-09-02**，xAI 公开材料中至少有四种不能混为一谈的“多 Agent / 协作”机制：

1. **Grok 4 Heavy** 是模型推理时的并行 test-time compute：同时考察多个假设。发布页虽然把进度画作 `Agent 1/2/3`，但没有公开主 Agent、子 Agent 角色、上下文协议，或让用户在普通 Grok Chat 中与这些 Agent 分别交谈的界面；它**不能被表述成可见的 Agent 群聊**。[Grok 4](https://x.ai/news/grok-4)
2. **`grok-4.20-multi-agent` API** 是另一项 Beta 能力：多 Agent 实时协作研究，官方明确存在一个负责整合并向用户返回结果的 leader Agent。默认只返回 leader 的工具调用和最终答案；xAI SDK 在 `use_encrypted_content=True` 时可带回加密的子 Agent 状态。它仍不是多 Agent 可见聊天房间。[Multi Agent](https://docs.x.ai/developers/model-capabilities/text/multi-agent)
3. **Grok Build 与 Grok Bot** 才有可见的多 Agent 工作面：Build 可调度并观察并行会话/子 Agent；Grok Bot 支持 2–6 个 Bot 的群聊、Bot 间异步交接、线程内上下文以及人类审批、停止、重定向和接管电脑。[Grok Build 工作流](https://x.ai/news/workflows) [Grok Bot 协作](https://docs.x.ai/grok-bot/chat-and-collaboration)
4. **Grok Business/Enterprise** 公开确认的是工作区、受控会话/Project/Skill 分享、成员邀请、权限和企业数据隔离；没有一手材料确认多个人类可在同一个普通 Grok Chat/Chat Room 实时共同发言、共同编辑或共同操纵同一上下文。该能力必须记为**公开资料未知**，不能由“分享链接”外推。[Business 用户指南](https://docs.x.ai/grok/user-guide) [权限与分享策略](https://docs.x.ai/grok/management)

下图表示产品层次，而非实现调用链：

```text
Grok 4 Heavy
  └─ 隐藏的并行推理／多假设（不是 Chat Room）

API: grok-4.20-multi-agent (Beta)
  └─ 多 Agent 讨论 ──> leader 汇总 ──> 默认仅 leader 输出（可选加密子状态）

Grok Build
  └─ 工作流：阶段 / 子 Agent / 汇总 / Dashboard 的暂停、回复、接管

Grok Bot
  └─ 人类 + 2–6 Bots 的可见 Bot 群聊；Bot 间交接；每位成员自己的 Bot 共享其云电脑

Grok Business / Enterprise
  └─ 多人获得工作区与受控分享；未公开证明多人同聊或共享执行现场
```

## 按问题逐项核对

| 问题 | 已公开确认 | 严格边界 / 未知 |
| --- | --- | --- |
| 是否有主 Agent | `grok-4.20-multi-agent` API 有指定 **leader Agent**，负责整合讨论并向用户呈现最终答案。Grok Bot 的发布说明只举出“一个 Bot 管理其他 Bot / chief of staff”的产品用法，不公开固定的系统主从调度协议。 | Grok 4 Heavy 的发布材料没有说明 master/leader Agent；其页面中 `Agent 1/2/3` 不能据此认定主从结构。 |
| 是否有并行 Agent | Grok 4 Heavy：并行 test-time compute、同时考虑多个假设。API：多 Agent 并行深度研究，可设置 Agent 数量；Build：一个工作流可扇出数百 Agent；Bot：可让多个 Bot 并行工作。 | 这些能力的产品入口、可观察性和上下文模型不同，不能互相外推。 |
| 是否有 Agent 群聊 / Chat Room | **有，但限定为 Grok Bot**：官方文档要求选择 2–6 个 Bot 建群，人类可 `@Bot` / `@everyone`，Bot 可发消息、交接任务，且交接在对话中可见。 | 该文档没有称普通 Grok Chat 或 Grok 4 Heavy 推理界面为群聊；也未说明可以在 Bot 群聊中添加第二位人类成员。 |
| 多个人类参与 | Business/Enterprise 可邀请多个成员；成员可向已授权同事分享会话，资源分享策略可覆盖 Team、Organization（会话还可 Public）。 | 这是访问/分享与团队管理。未找到第一方资料证明多人实时共同发言、协同编辑一个 Chat transcript，或多人共同操纵同一 Bot 群聊。 |
| 共享上下文 | API multi-agent 会协作同一查询，支持用 `previous_response_id` 延续研究上下文；默认返回 leader 输出，但 xAI SDK 在 `use_encrypted_content=True` 时可以保留加密子 Agent 状态。Bot 群聊中 Bot 可在同一线程交接。对于同一成员，其全部 Bot 共用一台云电脑，因此文件、浏览器登录会话和命令行凭据跨该成员的 Bot roster 可用。 | 公开 API 没有提供由人类逐一参与子 Agent 对话的 Chat Room；加密状态的可读性、角色权限与内部协议不应自行推断。Bot 云电脑是**每位成员一台**，不是跨团队成员共享电脑；不要把不同 Bot 当作安全隔离。Business 分享链接也不等于多个用户共享实时模型上下文。 |
| 任务执行 | Build workflow 有阶段、验证与汇总；Bot 可在云电脑及已授权工具中完成多步骤任务，且 Bot-to-Bot 可以异步唤醒和交接。 | Business 发布文中“advanced/customizable agents”“improved collaboration”是当时的后续路线，不是已交付的人类协作 Chat 承诺。 |
| 人工接管与治理 | Build Dashboard 可查看/回复运行会话、处理审批问题，并打开任意 session 接管完整对话。Bot 可用新消息重定向、`Stop now` 停止后续工作；高风险操作会显示审批卡，用户可批准或拒绝。密码、passkey、2FA、CAPTCHA 与支付确认要求人类接管 Agent Computer 后再交还控制。 | `Stop now` 不会回滚已经完成的行动；审批也不回滚既成操作。普通 Grok Chat / Grok 4 Heavy 的同等接管 UI 未在本轮一手资料中确认。 |

## 分层证据

### 1. Grok 4 Heavy：并行推理，不是公开协作产品面

xAI 在 2025-07-09 的发布页把 Grok 4 Heavy 定义为 `parallel test-time compute`，即让 Grok 同时考虑多个假设。该页展示 `Agent 1`、`Agent 2`、`Agent 3` 的处理进度和最终长思考，但正文没有为它们定义可操作的独立身份或人机/Agent 群聊语义。[Grok 4](https://x.ai/news/grok-4)

因此可确定“并行推理”，但不能确定：

- 是否有一个内部主 Agent；
- 各推理分支是否共享完整上下文、如何互相通信；
- 用户能否向任一分支发送消息、接管、保存或分享其会话；
- 图中 Agent 是否等同于 Grok Bot、Build session 或 API Agent。

这些均为 **xAI 未在该发布材料中公开的实现/产品合同**。

### 2. API multi-agent：公开的 leader 汇总模式，但仍不是群聊

`grok-4.20-multi-agent`（Beta）是 xAI 明确给出的 API 多 Agent 模型。文档说明多个 Agent 会讨论、协作并给出各自的推理与发现；一个指定的 leader Agent 负责综合并向用户输出最终答案。支持 4、16 等 Agent 数示例，也可用 `previous_response_id` 做多轮研究。[Multi Agent](https://docs.x.ai/developers/model-capabilities/text/multi-agent)

关键的默认可见性边界是：官方写明**只有 leader 的 tool calls 和最终响应**返回给用户。SDK 选择 `use_encrypted_content=True` 时，响应会含加密的子 Agent 中间推理、工具调用和输出，以便保存多 Agent 上下文继续多轮；这仍不是按 Agent 列出的可交互聊天记录。故它有主 Agent 和内部多 Agent 协作，却不是用户可主持的多人/多 Agent Chat Room；由人类分别与子 Agent 对话或接管，在公开 API 合同中未知。

### 3. Grok Build：面向工程任务的并行调度与会话接管

Grok Build 的 workflow 会由 Grok 生成小脚本，包含阶段、每阶段 Agent 与结果回流方式；每个 Agent 从独立、聚焦的上下文开始。一次运行可用 128 个 Agent，大任务最多 1,024 个；进度会保存，支持暂停/恢复。保存到项目 `.grok/workflows/` 的工作流可与团队共享。[Workflows in Grok Build](https://x.ai/news/workflows)

Agent Dashboard 是这个工作面的人类监督层：它显示多会话状态和输入阻塞，允许从列表回复、分派新会话；子 Agent 会归到发起它的 session 下。用户还可以打开任意 session 接管完整对话，关闭 Dashboard 后会话仍继续执行。[Agent Dashboard](https://x.ai/news/agent-dashboard)

这构成了**可见任务队列 + 人类接管**，但官方材料没有把它命名为多人类 Chat Room，也没有承诺多个用户同步操作同一 Dashboard session。

### 4. Grok Bot：真正公开的 Bot 群聊、交接与人工控制

Grok Bot 官方文档把群聊明确为让多 Bot 达成“一个共享结果”的入口：用户创建群时选择 2–6 个 Bot，群成员名单可后续编辑；人类消息可定向至一个或多个 Bot，Bot 也可在群中自行发帖、交接和分配所有权。[Message and collaborate](https://docs.x.ai/grok-bot/chat-and-collaboration)

- Bot 可以异步给另一 Bot 发消息；接收 Bot 被唤醒后处理请求，交接会显示在对话中。
- 正在执行时，人类直接新消息优先，可改变当前回合；`Stop now` 立即终止后续工作，但不撤销已完成动作。
- transcript 会显示工具活动、电脑使用、创建的文件、提问和审批请求，因而这是有可见执行轨迹的交互面。
- 同一成员的 Bot 共用一个分配给该成员的云电脑；它们共用文件、浏览器 session 与命令行凭据。这解释了 Bot 之间可用的工作上下文，也意味着 Bot 不是隔离边界。[Approvals, security, and privacy](https://docs.x.ai/grok-bot/approvals-security-and-privacy)

人类控制不是仅靠文字约定：敏感动作可按 Allow once / Deny 审批，Auto Review 可以把特定动作强制停在审批点；密码、passkey、2FA、CAPTCHA 与支付确认要由人类在 Agent Computer 中 Take control，完成后再让 Bot 继续。[Approvals, security, and privacy](https://docs.x.ai/grok-bot/approvals-security-and-privacy)

在团队/企业部署中，每个成员各有一台专属 Linux 云电脑，而该成员的所有 Bot 才共享此电脑和身份会话；团队策略、MCP 策略和规则可作用到 Bot。当前官方写的是 enterprise rollout 中，不应假设所有 Enterprise 租户已经获得相同能力。[Grok Bot for teams and enterprises](https://docs.x.ai/grok-bot/teams-and-enterprises)

### 5. Business/Enterprise：团队分享与权限，不等同于共同会话执行

Business 给个人与 Team Workspace；Team Workspace 仅允许有有效许可的成员访问。会话分享需要选择团队成员并生成安全链接，未获许可者无法打开；管理员可邀请成员、发放/撤销 license，并为 conversations、projects、skills 设置从 Private 到 Team、Organization（会话还可 Public）的分享上限。[Business 用户指南](https://docs.x.ai/grok/user-guide) [License & User Management](https://docs.x.ai/grok/management)

产品发布还确认可以分享会话、协作 Project，并且公司知识访问尊重源系统权限（例如 Google Drive 中未共享给该用户的文件不会在 Grok 中展示）。Enterprise 额外给出 SSO、SCIM、审计/安全控制，以及 Vault 的专属 data plane 和客户托管密钥等边界。[Introducing Grok Business and Grok Enterprise](https://x.ai/news/grok-business)

这些材料没有给出“多人同时向同一个 Grok Chat 发言”“多人共同编辑同一会话”“把人加入 Grok Bot 群聊”的产品步骤或 API。因此，产品方案应把它描述为**受控分享/协作入口**，而不能声称已有多个人类实时 Agent Room。

## 设计借鉴（仅从已公开能力推导）

- 产品信息架构应把 **隐藏推理多样性**、**后台 Agent 编排**、**可见 Bot 协作** 和 **人类权限/分享** 分为不同对象和界面；不要用“多 Agent”一个词同时覆盖四者。
- 当需要可审计协作时，采用“一个可见汇总入口 + 可查看的 Agent 状态/交接 + 明确单一责任人”的结构。这个判断综合自 API leader 输出、Build 的 session roll-up 和 Bot 的单一 owner 建议，是研究者推导，不是 xAI 的原话。
- 共享运行环境应明确边界：Grok Bot 的同成员共享云电脑提高交接效率，却公开警告它不是安全隔离；跨人协作应改用 RBAC、资源分享策略、审计与可撤销授权，而不是默认共享执行会话。
- 高风险动作需要阻断式审批与真正的人工接管；并且 UI 必须明确“不回滚既有动作”的语义。

## 资料范围、未知项与复核方式

- 仅采用 `x.ai` 与 `docs.x.ai` 的公开页面；没有采用媒体报道、第三方演示、论坛或推测。各链接均在 **2026-09-02** 访问。
- 该领域产品滚动快；`grok-4.20-multi-agent` 官方标为 Beta，API 与行为可能变更。购买、集成或安全承诺前，应以当日 API 文档与合同再次核对。
- “未找到公开资料”是本轮限定来源与访问日下的研究结果，不是对产品不存在的绝对断言。尤其不要把 Grok Bot 的已经公开能力回填到 Grok 4 Heavy，或反向把 Grok 4 Heavy 的推理图误当成 Bot 群聊。

## 来源清单

| ID | 一手来源 | 发布 / 最后更新 | 访问日 | 本文用途 |
| --- | --- | --- | --- | --- |
| `grok-4` | [Grok 4](https://x.ai/news/grok-4) | 2025-07-09 | 2026-09-02 | Heavy 的 parallel test-time compute 与 Agent 进度示意。 |
| `multi-agent-api` | [Multi Agent](https://docs.x.ai/developers/model-capabilities/text/multi-agent) | Beta；页面未见发布日期 | 2026-09-02 | leader、输出可见性、API Agent 与多轮上下文。 |
| `build-workflows` | [Workflows in Grok Build](https://x.ai/news/workflows) | 2026-07-23 | 2026-09-02 | 工作流分阶段、扇出、汇总、暂停/恢复、团队共享。 |
| `build-dashboard` | [Agent Dashboard in Grok Build](https://x.ai/news/agent-dashboard) | 2026-06-15 | 2026-09-02 | 并行 session、回复、审批处理与接管。 |
| `bot-collaboration` | [Message and collaborate](https://docs.x.ai/grok-bot/chat-and-collaboration) | 2026-08-11 | 2026-09-02 | 2–6 Bot 群聊、@、可见交接、重定向、停止。 |
| `bot-approvals` | [Approvals, security, and privacy](https://docs.x.ai/grok-bot/approvals-security-and-privacy) | 2026-08-22 | 2026-09-02 | 审批、Auto Review、人工接管、共享云电脑边界。 |
| `bot-enterprise` | [Grok Bot for teams and enterprises](https://docs.x.ai/grok-bot/teams-and-enterprises) | 2026-08-20 | 2026-09-02 | 每成员云电脑、团队策略、企业 rollout。 |
| `business-release` | [Introducing Grok Business and Grok Enterprise](https://x.ai/news/grok-business) | 2025-12-30 | 2026-09-02 | 会话/Project 分享、企业数据与路线边界。 |
| `business-guide` | [Grok.com User Guide](https://docs.x.ai/grok/user-guide) | 2026-02-04 | 2026-09-02 | Personal/Team Workspace、会话选择成员与链接分享。 |
| `business-management` | [License & User Management](https://docs.x.ai/grok/management) | 页面未见发布日期 | 2026-09-02 | 邀请、授权、会话/Project/Skill 分享级别。 |
