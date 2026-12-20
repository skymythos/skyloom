---
type: Operational Runbook
title: 原生 Agent 知识库写入与确认等待排障
description: 区分 Pi 确认等待超时、平台与工作区模型凭据及知识服务失败，按持久回执核实创建与保存结果。
tags: [operations, knowledge, mcp, pi, approval, embedding, credentials, minikube, 知识库, 排障]
status: stable
updated: 2026-11-15
sources:
  - resource: ../../../libraries/agentruntime/npm/pi-acp/src/cli-extension.ts
    title: Pi CLI 到本地桥的 HTTP 调用
  - resource: ../../../libraries/agentruntime/npm/pi-acp/src/bridge.ts
    title: 工具等待、响应发送与取消传递
  - resource: ../../../libraries/agentruntime/npm/pi-acp/src/mcp.ts
    title: MCP 交互预算与错误归并
  - resource: ../../../components/control-plane/internal/bootstrap/application/lark_native_platform_tools.go
    title: 平台写操作先确认再执行
  - resource: ../../../components/control-plane/internal/bot/chat/local_native.go
    title: 同轮交互与待回答问题屏障
  - resource: ../../../components/agent-runner/internal/agentconversation/store.go
    title: 原生会话、事件与问题的持久存储
  - resource: ../../../components/control-plane/internal/knowledge/workspace_embedding.go
    title: 平台默认模型绑定与历史索引读取
  - resource: ../../../components/control-plane/internal/knowledge/document_workspace.go
    title: 正式文档保存、版本与异步索引
---

# 原生 Agent 知识库写入与确认等待排障

## 判断入口

先核对目标安装点、Workspace、会话类型和原生 CLI。`mode=agent` 对应的 `agent_session` 历史可能由个人开发机 Runner 保存；控制面聊天表没有该 ID，不能据此判断会话丢失。当前开发机入口使用 `/workspace/.fusion/agent-conversations/conversations.sqlite` 保存会话、轮次、工具事件和问题；运维取证限定目标会话，以 SQLite `mode=ro`、`query_only=ON` 读取，不更改批准状态。

将“创建知识库”“保存文档”“索引可检索”分别核实。LightRAG Ready 只能证明基础状态；配置与业务验收入口见 [LightRAG 与 BGE-M3 交付验收](embedding-runtime-delivery.md)。保存及索引的职责见 [Knowledge 保存即发布与聊天主动沉淀](../adr/knowledge-save-and-chat-capture.md)。

| 观测 | 核查重点 |
| --- | --- |
| `knowledge.runtime_not_configured`、`knowledge.backend_unavailable` | 组织 Runtime、凭据、LightRAG 与模型依赖；保留实际错误。 |
| 旧版本显式传 `embedding` 后立即 502 | 对照旧部署核实凭据来源；现行创建合同不接受该字段，配置归属见 [Embedding 由平台统一管理](../adr/platform-managed-embedding.md)。 |
| 创建调用已产生问题，问题仍为 `pending` | 创建停在确认阶段，不能把工具请求开始当作业务 API 已执行。 |
| Pi 等待约五分钟后返回原始 `fetch failed` | 同时核对本地 HTTP 桥的响应头预算与 MCP 预算。 |
| 同轮其余工具陆续返回 `mcp_tool_failed` | 检查未结束的交互和当前 Turn 的 `pending` 问题屏障，不能直接宣称全平台故障。 |
| 保存成功但 `indexStatus=failed`、`searchable=false` | 核实已保存正文和版本；按索引恢复流程处理，不能重复创建替代文档。 |

## 2026-11-15 Minikube 案例

目标为 `minikube-ubuntu / fusion`、Workspace `72fd831a-fa2e-4a91-a9d4-581eeb288c0e` 中的会话 `chat-prepared-fa689c766b0dd240557d398b47caeaf4`。原请求为创建工作区级 `AWS` 知识库并保存上一轮 AWS Spot 指引。会话使用 `pi`、个人 `assistant`；本轮实际调用了通用平台操作工具，不能解释为“Agent 没有创建能力”。

北京时间的持久事件顺序：

| 时间 | 事实 |
| --- | --- |
| 01:38:49 | `knowledgeBaseListAccessible` 成功返回现有库。 |
| 01:39:30 | `knowledgeBaseCreate` 生成确认问题，状态 `pending / waiting`。 |
| 01:44:30 | 确认问题产生约 300.63 秒后，创建工具返回原始 `fetch failed`。 |
| 01:44:36 起 | 同轮查询及搜索返回 `mcp_tool_failed`。 |
| 01:45:30 | 轮次结束；问题仍 `pending`，等待状态变为 `interrupted`，原因为 `question waiter ended before return`。 |

恢复前的只读取证发现该问题只有 `question-create` 创建幂等记录，没有确认完成的回执；当时该 Workspace 下也没有名为 `AWS` 的知识库。正文仅保存在原会话的 `artifacts/aws-spot-instances.md`（3612 字节），原轮次未调用文档创建或保存操作。轮次状态 `succeeded` 仅表示 Agent 正常结束，不能当作知识库创建成功的回执。

同期 LightRAG、Embedding 与控制面均 Ready，`FUSION_LIGHTRAG_ENABLED=true`，组织 Runtime 与凭据存在；控制面 Pod 在本轮开始前已启动。这些证据不支持漏装数据面或本轮中途重启的判断。此前单次搜索失败、Embedding 管理接口的 403 属于另行观察，不能并入这条因果链。

## 失败机制

1. 通用写操作先创建持久确认问题并等待回答，只有确认通过后才调用实际业务 handler。本案例没有确认回执，创建没有进入 Knowledge 后端。
2. Pi 的 CLI 扩展以裸 `fetch` 请求本机 `/tool`；`CliBridge` 等待完整 `tool.execute` 返回后才发送 HTTP 响应头。等待用户期间，这条连接没有响应头。
3. 实际 Runner 的 Node `v24.22.2` / Undici `7.30.1` 内置默认 `headersTimeout` 与 `bodyTimeout` 均为 `300000ms`。已部署的 CLI 扩展没有覆盖此预算；MCP 层延长人工交互超时没有覆盖外层 HTTP 请求。
4. 五分钟后的原始 `fetch failed` 与本地桥响应头超时吻合。独立缩时探针使用真实 `CliBridge` 与本机 Node fetch，复现 `UND_ERR_HEADERS_TIMEOUT` 及下游取消；原线上事件没有保留该底层异常码，因此异常归属依据时间、已部署代码与复现机制交叉判断，并非线上抓到了完整错误栈。
5. 当前轮次的交互锁及持久 `pending` 问题会拒绝后续平台工具；通用调用拒绝又被 Pi 映射为 `mcp_tool_failed`。该错误没有证明 Knowledge API、数据库或所有平台服务不可用。

## 显式模型引用与平台默认的凭据边界（改造前）

本节对应案例取证时的部署版本，早于平台统一改造；保留这些事实用于旧版本排障，不作为现行配置指引。

随后按用户明确授权，通过目标 Workspace 现有管理员账号正常登录并执行原创建参数，正式 API 立即返回 `502 knowledge.backend_unavailable`。这是独立于原确认等待的第二个问题：原轮次没有执行到此阶段。

案例版本的 `CreateKnowledgeBaseRequest.embedding` 非空时，`freezeKnowledgeEmbedding` 选择 **Workspace 自有模型凭据**；省略该字段时，选择平台默认 Embedding。复制已有库的 `gatewayId/model` 不能保留原绑定的 `credentialSource=platform`，也不表示能够沿用平台凭据。

本次只读状态接口 `GET /api/v1/workspace-embedding-credential/status?workspaceId=…&gatewayId=builtin-embedding` 返回 `configured=false / revision=0`；数据库中平台同网关凭据已配置，平台默认为 `BAAI/bge-m3 / 1024`。显式模型引用在冻结阶段被拒绝，早于 LightRAG 建库，随后被归并为通用 502。不能仅凭这一错误诊断数据面故障。

核实首次失败没有产生知识库后，恢复请求保持名称、Workspace 和 `scope=workspace`，省略 `embedding` 使用已有平台默认配置，创建成功；没有补建工作区密钥或修改全局配置。案例部署版本中的工作区凭据分支属于存量实现，不能当作必须给每个 Workspace 额外配置 Key 的要求。

用户随后确认 Embedding 仅平台管理员感知，Workspace 无需独立配置。仓库实现已收敛设置、API、Agent 合同及运行解析，保留 Workspace 和知识库权限校验，以及存量索引的模型身份、维度和索引版本；当前合同见 [Embedding 由平台统一管理](../adr/platform-managed-embedding.md)。安装点是否升级以实际发布版本和部署验收为准；本节故障事实仍对应改造前的运行版本。

## 正式文档入库入口

Console 文档工作台使用 `POST /api/v1/knowledge-document/save`，新建时传 `knowledgeBaseId/title/content/contentType="text/markdown"/expectedRevision=0`；省略 `documentId` 由服务分配身份。保存即产生版本并提交异步索引，不另调用 publish。`create-manual` 仍走后端手工文档入口，不能用其成功代替工作台文档已存在的证明。

用 `GET /api/v1/knowledge-document/get?knowledgeBaseId=…&documentId=…` 回读同一文档，核对正文、`currentRevisionId` 和索引。等待使用已有 `deploy/tests/agents_e2e/client.py` 的 `poll_until`：失败立即保留正文与回执；成功同时要求 `indexStatus=ready`、`indexing.status=ready`、`indexing.currentRevision=true`，且已发布版本与本次保存版本一致。再限定目标库检索实际内容。

## 恢复与修复验收

先通过正式查询核对同名库和文档是否存在，区分已执行、未执行和结果未知；旧的 `interrupted` 问题不能视为已批准。通过正式取消、重提和确认入口恢复，保持原目标和参数，避免重复创建。随后分别回读知识库、文档正文与版本，以及索引状态；只有当前版本 ready 才报告可检索。

代码修复应使 **Pi 本地桥专用 HTTP 请求** 的等待预算覆盖受管人工交互，并继续传递取消与既有确认有效期；仅增加 MCP timeout 或 `AbortSignal.timeout` 无法解除 Undici 自身的响应头超时。不扩大外部请求预算，不绕过确认和同轮权限屏障。本次通过正式 API 完成创建及保存，没有修改或部署 Pi 桥修复。

已有 `pi-acp/test/mcp.test.ts` 验证 MCP metadata 的超时转换；`mcp-recovery.test.ts`、`mcp-plan.test.ts` 验证即时错误映射；`local_session_interaction_test.go` 验证同轮交互屏障；`lark_native_platform_tools_test.go` 验证确认后写入。这些已有用例未覆盖外层 HTTP 长等待。本次只读核对这些测试，未将其表述为本轮回归通过。

后续修复须增加可缩时的真实 CLI 扩展 → 本地 HTTP 桥 → 确认等待组合回归：跨过默认响应头预算后仍能确认、只执行一次；取消能终止下游；回答后屏障释放；普通工具保持原预算。

## 本次恢复结果

已通过正式业务 API 创建工作区级 `AWS` 库并保存[《AWS Spot 实例开通与中断处理》](https://harness.dev.skymythos.ai/w/72fd831a-fa2e-4a91-a9d4-581eeb288c0e/knowledge/bases/b2281014-6187-4303-a824-32423f2fc45d/documents/e45547be-acb0-452f-8ca1-58c595191403)。正文基于原会话，核对官方来源并修正 Karpenter 字段、中断通知的尽力交付及休眠例外；没有执行 AWS 命令。

5393 字节正文正式接口回读一致；当前版本 `05bc297e-43b3-4065-b345-db0cf2675855` 在北京时间 02:20:46 核实为 `ready`，已发布版本与其一致，`indexing.currentRevision=true`。限定该库的实际检索返回 2 条命中。创建、正文保存、索引及检索均已取得业务回执；这不表示原生 Pi 的长等待缺陷已修复。
