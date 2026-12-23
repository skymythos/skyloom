# Harness OpenAPI

> 用工作区密钥创建托管智能体会话、触发自动化流程，或检索已发布的知识文档。

> 官方文档：https://skymythos.ai/zh/docs/openapi/

<a href="/openapi/harness.yaml" download="harness.yaml">下载 Harness OpenAPI 3.1 YAML</a>，可直接导入 API 客户端。文件收录 15 个支持工作区密钥的原生操作，响应模型列出主要字段。导入后请将示例地址换成自己的 Harness 实例，并核对部署版本。另有 7 个[兼容协议操作](#compatibility)在下文单列。

## 地址与授权

请工作区管理员在**团队 → [OpenAPI 密钥](zh/features/openapi-keys.md)** 中为调用服务选择操作权限（Scope）和目标资源。比如，只想查询某个智能体的会话时，给该智能体 ID 授予 `autopilot:sessions:read` 即可。创建会话还需要对同一智能体授予 `autopilot:sessions:invoke`。

在服务端设置 `HARNESS_URL`（如 `https://harness.example.com`，不带末尾斜杠或 `/api/v1`），通过密钥管理服务注入 `HARNESS_KEY`。请求使用 `Authorization: Bearer <key>`。请勿把密钥放入网页、URL 或日志。直接调用模型请使用 [Lyra 网关及其独立凭据](https://skymythos.ai/zh/docs/lyra/openapi)。

## 创建并读取会话

先[发布托管智能体](zh/features/autopilot-suite/autopilot.md)，配置 OpenAPI 接入。调用 `POST /api/v1/autopilot/agents/{slug}/sessions` 时，将 `AGENT_SLUG` 设为该智能体的 slug。以下示例为工单 4821 创建会话，使用 `jq` 保存返回的会话 ID。创建会话可能产生模型费用。

```bash
SESSION_ID=$(curl -sS --fail-with-body \
  "$HARNESS_URL/api/v1/autopilot/agents/$AGENT_SLUG/sessions" \
  -H "Authorization: Bearer $HARNESS_KEY" \
  -H "Content-Type: application/json" \
  -d '{
    "callerId": "portal-user-73",
    "initialMessage": "Summarize ticket 4821: export times out.",
    "idempotencyKey": "ticket-4821-start"
  }' | jq -er '.data.id // empty')

curl -sS --fail-with-body \
  "$HARNESS_URL/api/v1/autopilot/sessions/${SESSION_ID:?}" \
  -H "Authorization: Bearer $HARNESS_KEY"
```

创建成功返回 HTTP `201`，从 `data.id` 取会话 ID。详情请求返回 HTTP `200`，从 `data.session.status` 看进度，从 `data.events` 读取历史。工作区默认取自密钥。若显式传入 `workspaceId`，必须与密钥所属工作区一致。

- 在创建时用 `callerId` 指定经后端核实的业务用户。保存用户和会话 ID 的对应关系，每次读取或续聊前都要校验归属。密钥的资源授权以智能体为单位。
- 创建响应丢失时，用同一密钥和相同请求体重试。`idempotencyKey` 最长 200 个字符，每个新会话换一个值。即使更换了 `callerId`，也不要复用其他用户的幂等键。

### 续聊、审批与事件流

以下路径相对于 `/api/v1/autopilot`。读取操作使用 `autopilot:sessions:read`，发送事件使用 `autopilot:sessions:invoke`。

| 操作 | 调用方法 |
| --- | --- |
| `GET /sessions` | 列出已授权的会话，可按 `agentId` 筛选。 |
| `GET /sessions/{sessionId}` | 获取会话和历史，检查 `pendingApproval` 与 `waitRevision`。 |
| `GET /sessions/{sessionId}/stream` | 订阅 SSE。首条 `snapshot` 的 ID 为 `0`，重连时在 `Last-Event-ID` 中传入上次处理的事件序号。 |
| `POST /sessions/{sessionId}/events` | 发送一条 JSON 事件，成功时 `data` 为更新后的会话。 |

当[会话状态](zh/features/autopilot-suite/managed-sessions.md)为 `idle_warm` 或 `idle_cold` 时，沿用原会话发送下一条消息。

```bash
curl -sS --fail-with-body \
  "$HARNESS_URL/api/v1/autopilot/sessions/${SESSION_ID:?}/events" \
  -H "Authorization: Bearer $HARNESS_KEY" \
  -H "Content-Type: application/json" \
  -d '{"type":"user.message","text":"Draft a reply to the customer."}'
```

遇到 `waiting_approval` 时，从 `data.session.pendingApproval` 读取 `approvalId`、`toolName` 和可选的 `argumentsJson`，让审批人核对工具及参数。收到决定后，发送 `type: "tool.approval"`，传入本次的 `approvalId`、布尔值 `approved`，并将 `expectedWaitRevision` 设为审批时的 `data.session.waitRevision`。

若需终止会话，发送 `type: "session.terminate"`，可附 `reason`。事件请求超时后先核对历史，避免重复发送。

## 兼容协议

这两组会话接口用于接入已有客户端。创建和续聊使用上述调用权限，查询和订阅使用读取权限。创建成功均返回 HTTP `201`，会话 ID 位于响应顶层的 `id`。需要 `callerId` 或工具审批时，使用[原生接口](#sessions)。

**OpenAI 风格**的会话根路径为 `/api/autopilot/compat/openai/v1/agents/sessions`。

- 向根路径发送 `POST`，请求体包含 `agent_id` 和可选的 `input`。
- 在根路径后追加 `/{sessionId}`。用 `GET` 查状态，或用 `POST` 发送 `{"input":"Continue","stream":true}` 接收 SSE。

**Anthropic 风格**的会话根路径为 `/api/autopilot/compat/anthropic/v1/sessions`，也可单独使用 `x-api-key` 请求头。

- 向根路径发送 `POST`，请求体包含 `agent` 和可选的 `initial_message`。用 `GET /{sessionId}` 获取详情。
- 用 `POST /{sessionId}/events` 发送 `{"events":[{"type":"user.message","content":[{"type":"text","text":"Continue"}]}]}`。用 `GET /{sessionId}/events/stream` 订阅事件。

## 触发自动化并查结果

为[已发布且未暂停的流程](zh/features/autopilot-suite/automations.md)授予 `automation:runs:create`。将示例中的工作区和流程 ID 换成实际值。若流程要求输入参数，请按定义填写 `inputs`。可用 `revision` 指定发布版本，省略时使用最新发布版。

```bash
curl -sS --fail-with-body "$HARNESS_URL/api/v1/agent-flows/run-create" \
  -H "Authorization: Bearer $HARNESS_KEY" \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: ticket-4821-review" \
  -d '{"workspaceId":"ws-1","definitionId":"flow-1","inputs":{}}'
```

HTTP `202` 表示请求已受理。下面是一份尚未分配运行 ID 的示例回执。

```json
{
  "code": "ok",
  "info": "",
  "data": {
    "requestId": "ticket-4821-review",
    "workspaceId": "ws-1",
    "definitionId": "flow-1",
    "revision": 1,
    "trigger": "api",
    "status": "accepted",
    "reason": "",
    "runId": "",
    "receiptUrl": "/api/v1/agent-flows/run-receipt?workspaceId=ws-1&requestId=ticket-4821-review"
  }
}
```

1. 用同一密钥向实例上的 `data.receiptUrl` 发起 `GET`。也可用 `workspaceId` 和 `requestId` 查询 `GET /api/v1/agent-flows/run-receipt`。若请求被拒绝或跳过，检查 `status` 和 `reason`。
2. 拿到非空 `runId` 后，用 `automation:runs:read` 调用 `GET /api/v1/cowork/run-get`，传入 `workspaceId` 和 `runId`，查看运行状态和节点输出。
3. 批量查询使用 `GET /api/v1/cowork/run-list`，必传 `workspaceId`，可按 `definitionId` 和 `status` 筛选。将上一页的 `nextCursor` 作为下一页的 `before`。

流程触发必须在请求头中传入 `Idempotency-Key`（建议使用 1 至 200 个 ASCII 字符）。响应丢失时，保持密钥、幂等键和输入不变再试。重放回执带有 `Idempotency-Replayed: true`。

## 检索与同步知识

以 `knowledge:bases:search` 调用 `GET /api/v1/knowledge-base/list-workspace?workspaceId=ws-1`，取得授权范围内的知识库。以下查询在当前工作区获授权的自有库中检索已发布知识。若要限定一个库，在请求体中加入 `knowledgeBaseId`。

```bash
curl -sS --fail-with-body "$HARNESS_URL/api/v1/knowledge-base/search" \
  -H "Authorization: Bearer $HARNESS_KEY" \
  -H "Content-Type: application/json" \
  -d '{"query":"export timeout","page":1,"size":5}'
```

查询结果在 `data` 数组中。读取文档还需为目标库授予 `knowledge:documents:read`。个人库、跨工作区共享库和未发布草稿均不可访问。

| 操作 | 查询参数与结果 |
| --- | --- |
| `GET /api/v1/knowledge-document/list` | 传 `knowledgeBaseId`，可用 `page`、`size` 分页。 |
| `GET /api/v1/knowledge-document/get` | 传 `knowledgeBaseId`、`documentId`，读取已发布版本的详情。文本正文在 `data.content` 中。 |
| `GET /api/v1/knowledge-document/content` | 使用相同参数下载非文本原件，按返回的 `Content-Type` 处理。文本文件会返回 `404`。若传 `revisionId`，须匹配当前已发布版本。 |

<Enterprise /> 推送外部文档前，先在[知识同步](zh/features/knowledge-suite/knowledge-sync.md)中配置 API 类型的同步任务，为**任务 ID** 授予 `knowledge:sync:import`。调用 `POST /api/v1/knowledge-sync/import`，在请求头传入 `Idempotency-Key`（1 至 128 个字符）。JSON 必填 `workspaceId`、`taskId`、`externalDocumentId`、`title` 和 `content`，可指定 `contentType` 为 `text/markdown` 或 `text/plain`。检查 `data.status` 和 `data.items` 确认导入结果。

## 排查请求失败

原生 JSON 接口返回 `code`、`info` 和 `data`。先检查 HTTP 状态，再根据业务错误码判断下一步。

| HTTP 状态 | 处理方式 |
| --- | --- |
| `400` | 核对路径、必填字段和输入类型。若为 `agent_flows.invalid_inputs`，检查 `data.errors` 或带追踪 ID 时的 `data.details.errors`。 |
| `401` | 检查 Bearer 格式、密钥有效期及吊销状态。无效的 Authorization 不会回退到浏览器会话。 |
| `403` | 核对接口是否开放、Scope、资源范围和工作区。若为 `openapikey.owner_inactive`，请管理员重新绑定委托人。 |
| `404` | 检查智能体是否发布、会话或回执 ID 是否正确、文档是否有对应的已发布版本。 |
| `409` | 核对幂等键与原始输入、流程暂停状态或当前审批版本。审批冲突时重新读取会话，确认待办后再决定是否提交。 |

完整的业务接入步骤见[托管智能体集成案例](zh/practice-cases/practice-managed-agents-openapi.md)。
