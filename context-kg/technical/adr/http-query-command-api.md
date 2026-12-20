---
type: Architecture Decision
title: Console HTTP Query/Command API 与 JSON-RPC 原子退役
description: 规定 Console 控制面以 OpenAPI-first 的 GET Query、POST Command、统一响应 envelope 与 SSE 全量替换 JSON-RPC。
tags: [architecture, http, openapi, console, control-plane, sse]
status: stable
updated: 2026-09-01
sources:
  - id: control-plane-openapi
    resource: /api/openapi/openapi.yaml
    title: Control Plane HTTP API 权威合同
  - id: console-http-client
    resource: /components/console/web/src/lib/http-api.ts
    title: Console HTTP Query Command Client
  - id: http-operation-observability
    resource: /components/control-plane/internal/transport/httpapi/operation/middleware.go
    title: OpenAPI operationId 可观测性绑定
  - id: control-plane-composition-root
    resource: /components/control-plane/internal/bootstrap/application/main.go
    title: Control Plane HTTP Composition Root
---

# Console HTTP Query/Command API 与 JSON-RPC 原子退役

## 决策

Console 与 Control Plane 的浏览器业务传输统一改为 OpenAPI 3.1 权威的 HTTP Query/Command API。查询使用 `GET /api/v1/{domain}/{operation}` 和 query 参数，命令使用 `POST /api/v1/{domain}/{operation}` 和 JSON body；复杂只读搜索允许使用 POST。该接口不采用 REST 资源路径，不使用 PUT、PATCH、DELETE、JSON-RPC envelope 或 body 内 method dispatch。

最终切换必须原子删除 `/rpc/v1`、`/rpc/v1/ws`、服务端 JSON-RPC Handler、Console `callRPC`、`RPCClientError` 与所有运行时兼容开关。开发期间可以按领域分块实现和验证，但生产接口不保留双轨；回滚依靠完整应用版本，数据库必须继续兼容前一个应用版本。

## 合同

### 请求

- Workspace、Organization 和资源 ID 由 query 或 body 显式传递；服务端始终从认证 Principal 实时授权，不能信任客户端提交的 actor、角色或 Scope。
- JSON body 严格拒绝未知字段、尾随 JSON、错误 Content-Type 和超限请求；query 严格拒绝未声明参数、重复标量与非法分页值。
- `page` 从 1 开始且默认 1；`size` 默认 20、最大 100；列表使用稳定排序并以不可变 ID 作为最终排序键。
- 单资源更新可使用 `If-Match`；多资源或多 revision 命令在 body 中保留显式 `expectedRevision`、`expectedTagRevision`。创建与不可重复命令使用 `Idempotency-Key`。
- 部分更新使用 operation 专属 DTO 与 `updateMask`；禁止把 Console Draft 直接展开或通用 merge 到领域输入。

### 响应

成功、失败都使用统一 JSON envelope：

```json
{"code":"ok","info":"","data":{}}
```

列表额外返回顶层精确 `total`：

```json
{"code":"ok","info":"","data":[],"total":0}
```

HTTP status 表达 2xx、400、401、403、404、409、422、429、500 等标准类别；稳定、分域的字符串 `code` 表达精确业务原因。`info` 只提供安全的人类可读说明，客户端禁止解析它做逻辑分支；Console 根据 `code` 本地化。字段错误放入 `data.errors` 并使用 JSON Pointer。响应不得包含 Secret、SQL、调用栈或内部错误文本。

无数据命令返回带空对象的 200，不使用 204；创建可返回 201，异步接受返回 202。异步命令返回稳定 Operation ID，并通过 `GET /api/v1/operations/get` 查询。普通认证业务 GET 默认 `Cache-Control: private, no-store`；只有明确安全的目录接口可以单独开放缓存。

## 模块与生成 seam

OpenAPI 3.1 是唯一 transport 合同源，按领域拆分后 bundle，并生成 Go transport 类型与 TypeScript Fetch client。生成代码禁止手改，也不能进入领域 Module 的 Interface。手写 HTTP Adapter 只承担认证上下文、严格输入映射、领域调用、错误映射和统一响应；Task、Knowledge、Workflow、Chat 等继续复用既有领域 Interface。

共享 transport 建立四个深 Module：

- `response` 隐藏 envelope、状态码、业务 code、`total`、trace 与安全序列化；
- `decode` 隐藏严格 JSON/query 解码、请求上限和分页规则；
- `authz` 从可信 context 读取 Principal 并提供访问断言；
- `sse` 隐藏事件 framing、flush、心跳与断线 cursor。

不得把旧 `rpc.Handler` 改名、包裹或藏在新 HTTP Adapter 后继续运行；每个领域静态注册自己的 endpoint，并只依赖该领域需要的窄接口。

## 实时事件与通道例外

Task 和 Chat 的单向业务事件改为 SSE，并携带 `eventId`、`type`、`resourceId`、`revision` 与必要 payload。客户端以事件 ID 断线续传；发现历史缺口时重新 GET 权威状态。SSE 不是持久化事实的唯一来源。

Terminal、Shell、IDE 代理等真正双向通道继续使用 WebSocket；OAuth callback、登录、内部组件协议与跨 Component gRPC 不因本决策改造成业务 Query/Command endpoint。

## 稳定身份、安全与可观测性

- 资源使用服务端生成的稳定 opaque ID；标题是可变元数据，内部存储路径不是产品字段，重命名不得删除重建。
- Secret 只写不读；查询只返回 configured、revision、更新时间和脱敏元数据。OpenAPI、客户端、日志、Problem 映射和审计共同执行敏感值禁止回显。
- 每个 OpenAPI operation 使用稳定 `operationId`，作为 tracing span、HTTP 指标、结构化日志和审计动作名称；workspaceId、taskId 等高基数字段不得成为指标 label。
- 不提供通用 batch endpoint。真实批量业务使用明确命令，并固定原子或逐项结果语义，不能由客户端动态选择事务模型。

## 完成条件

迁移矩阵必须覆盖当前全部普通 RPC、两个订阅 method 和既有 `/api/v1` 业务 route；每项明确映射到新 endpoint、合并合同或废弃原因。完成证据分别记录 OpenAPI 生成漂移、Go/Console 合同测试、严格输入、RBAC 负向、并发/幂等、SSE 续传、production build、真实登录业务 E2E、基础设施 smoke 与版本回滚边界。

## 相关决策

- [Component-first Monorepo 与统一 Proto Contract](/technical/adr/component-first-monorepo-architecture.md)
- [Fusion 桌面工作台体验](/technical/adr/console-workspace-experience.md)
- [Workspace Agent 对话编排、Eino Runtime 与 Memory 边界](/technical/adr/workspace-agent-chat-orchestration-and-memory.md)
