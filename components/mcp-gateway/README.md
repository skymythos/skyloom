# MCP Gateway

独立 Go 组件，为 Fusion MCP 市场提供远端工具发现、工具范围控制、个人 OAuth，以及 OpenAPI 工具定义和 HTTP 执行映射。设计参考 [FastMCP 的 OpenAPI provider](https://github.com/PrefectHQ/fastmcp/tree/main/fastmcp_slim/fastmcp/server/providers/openapi) 和代理模式；运行时使用官方 MCP Go SDK，无 Python 依赖。

Fusion 继续负责资产、发布版本、用户、Workspace 和环境权限。Gateway 不拥有市场或用户系统，只接受控制面的授权绑定投影。

```mermaid
flowchart LR
  Market["MCP 市场 / 个人连接"] --> CP["Fusion 控制面"]
  CP -->|"内部管理 API"| GW["独立 MCP Gateway"]
  Agent["Agent"] -->|"localhost MCP"| Proxy["MCP sidecar"]
  Proxy -->|"绑定凭据"| GW
  GW -->|"个人 OAuth / Header / No auth"| Remote["远端 MCP"]
  GW -->|"工具参数 → HTTP 请求"| API["OpenAPI 服务"]
  GW --> PG["加密 PostgreSQL 投影"]
```

## 支持范围

- 远端 MCP：Streamable HTTP 与旧版 HTTP+SSE，分页 `tools/list`、`tools/call`，保留标准调用结果；工具白名单同时作用于发现和执行。市场可选择自动识别、Streamable HTTP 或 SSE。
- 认证：`none`、`header`、`oauth`。OpenAPI 的 Header API Key、Bearer 和 Cookie API Key 使用 `header` 模式，Cookie 由个人连接的可信 `Cookie` 请求头注入，不进入模型参数。OAuth 支持授权元数据发现、预注册客户端或服务端支持的动态注册、PKCE、一次性 state、token 刷新、撤销和跨副本 CAS。OpenAPI OAuth 可显式填写授权与 token 地址。
- OpenAPI：3.0 / 3.1，JSON / YAML；市场页面支持文件上传、粘贴、文档 URL。文档最大 2MiB，最多 1000 个 operation。URL 文档读取不携带 API 凭据，首次准备时冻结其内容。
- 每个 operation 产生可调用工具。工具名优先取 `operationId`，缺失或冲突时生成稳定名称。输入按 `path`、`query`、`headers`、`body` 分组；调用前按 JSON Schema 校验，再构造 method、URL、参数、请求头和 JSON body。
- 支持本地 `$ref`、递归 schema、OpenAPI 3.0 `nullable`、path/header `simple`、query `form` / `deepObject`、JSON 请求体。API 地址可覆盖；留空时使用首个顶层 `servers`，展开变量默认值；相对地址要求文档 URL。
- API 非 2xx 返回 MCP `isError`，结果含 `{status, body}`。网络失败或读取超限不重试，避免重复写入。

首版明确拒绝外部 `$ref`、path/operation 级 `servers`、非 JSON 请求体、cookie 参数和未支持的序列化方式、组合 AND security 与未支持的认证方案。远端不支持 stdio，也不转发 resources、prompts、tasks、sampling 或 elicitation。它是 tools 网关，不宣称完整代理所有 MCP 能力。

### Fusion 自身 OpenAPI 转 MCP

Fusion 自身的 JSON API 可以复用同一转换链路。接入时先将 `api/openapi/openapi.yaml` bundle 为单文件（`pnpm api:bundle`），再保留需要开放的 operation 及其本地引用；源码合同的跨文件 `$ref` 不能直接上传。API 地址填写 Gateway 可达的控制面 origin，例如 `https://fusion.example.com`，避免与合同中的 `/api/v1/...` 重复。部署关闭内网访问时，应使用符合平台地址策略的 HTTPS 公网地址。

业务 API 当前使用 `sessionCookie`，通用 Bearer Token 不能代替浏览器会话。MCP 定义使用 `auth.type: "header"`，声明 `headers.Cookie: "{{artifact.SESSION_COOKIE}}"`；实际 `SESSION_COOKIE` 在个人连接配置中填写完整的 `fusion_session=<会话值>`，不写入共享资产。Gateway 保存上游 Cookie，运行时只取得绑定专属 Bearer。会话过期或注销后，上游返回 401，MCP 返回 `isError: true`；连接需要重新配置有效会话。这个接入方式不提供自动登录或 Cookie 刷新。

`TestFusionOpenAPIThroughGateway` 从仓库正式 bundle 中选取 `systemHealthGet`、`authMeGet` 和 `adminWorkspaceList`，保留其安全声明与 Schema；使用生产控制面装配、真实 PostgreSQL、真实密码登录和独立 Gateway，通过标准 MCP Streamable HTTP 发现并调用这三个工具。它检查登录用户身份、分页参数、列表 `total`、凭据不进入工具 Schema，以及注销后旧 MCP 连接的调用被拒绝。测试准备在隔离数据库发布带凭据占位符的 Workspace 私有 MCP 资产；未使用的 Sandbox/S3 沿用装配冒烟替身，不调用模型。

先构建 Gateway，并按上文配置其独立测试数据库、加密密钥、管理 token 和监听地址。Gateway 的 `FUSION_MCP_BUILTIN_URL` 必须指向本次测试控制面的 `http://<本机非回环IP>:18080/internal/v1/builtin-mcp-policy`，以执行真实企业策略回查；`FUSION_MCP_ALLOW_PLAINTEXT=true` 仅用于这个 HTTP 本地测试。然后在仓库根目录运行：

```sh
FUSION_TEST_DATABASE_URL='<可创建隔离数据库的测试 PostgreSQL DSN>' \
FUSION_MCP_GATEWAY_URL='http://127.0.0.1:18093' \
FUSION_MCP_GATEWAY_TOKEN='<本地 Gateway 的测试管理 token>' \
FUSION_SELF_OPENAPI_TEST=1 \
FUSION_SELF_OPENAPI_LISTEN='<本机非回环IP>:18080' \
go test -race -p 2 ./components/control-plane/internal/bootstrap/application \
  -run '^TestFusionOpenAPIThroughGateway$' -count=1 -v -timeout=4m
```

未显式启用此项时测试跳过；启用后必须配置 PostgreSQL 和 Gateway。该用例验证所选只读 API，不代表全量合同中的文件上传、流式响应或所有管理命令都适合直接转换为 MCP。

### Context7 预配置

控制面启动时将 Context7 `1.0.0` 注册到既有公共只读市场目录，不写入或覆盖用户资产。此版本号表示 Fusion 的预配置版本，不是上游服务版本。连接页选择环境后即可发现工具，无需导入定义、发布或填写密钥；未配置 Gateway 时沿用现有不可用错误，不直连上游。

定义固定使用官方 `https://mcp.context7.com/mcp`、Streamable HTTP 和无密钥模式，只允许 `resolve-library-id` 与 `query-docs`。个人工具范围可继续收窄，运行时仍使用绑定专属的 Gateway 地址和短期凭据。公共额度受 Context7 限制，API Key/OAuth 增强配置不在这版预配置内。查询内容会发往 Context7，勿包含私密代码或凭据。上游合同见 [Context7 官方说明](https://github.com/upstash/context7)。

Chrome 全流程测试复用生产控制面装配和真实 PostgreSQL、独立 Gateway，直接调用 Context7；未使用的 Sandbox/S3 使用既有冒烟替身，不代表真实 Agent 执行。先构建 Console、启动使用隔离数据库和测试密钥的 Gateway，再从 `components/control-plane` 运行：

```sh
FUSION_TEST_DATABASE_URL='postgres://postgres@127.0.0.1:55433/postgres?sslmode=disable' \
FUSION_MCP_GATEWAY_URL='http://localhost:18093' \
FUSION_MCP_GATEWAY_TOKEN='<本地 Gateway 的测试管理 token>' \
FUSION_CONTEXT7_CHROME=1 \
FUSION_CHROME='<本机 Chrome 可执行文件>' \
FUSION_PLAYWRIGHT_MODULE='<playwright-core/index.mjs 的绝对路径>' \
FUSION_CONTEXT7_EVIDENCE_DIR='/tmp/context7-chrome' \
go test -race ./internal/bootstrap/application -run '^TestContext7ChromeEndToEnd$' -count=1 -v -timeout=7m
```

测试从真实浏览器登录开始，覆盖市场发现、连接页、1024/1440/1920 桌面、两个官方工具的运行时调用、工具范围保存/刷新/恢复、旧凭据实时受限与匿名拒绝；输出截图、工具结果和 `evidence.json`。默认测试不访问 Context7，只有显式启用此项时消耗公共额度。

真实 Agent 验收使用已部署的独立环境、真实 Sandbox、PostgreSQL 和已配置密钥的模型；不是上述浏览器测试中的直接 MCP 调用。在仓库根目录按 Runtime 运行：

```sh
python3 scripts/local-verify/accept/context7_agent.py \
  --credentials /tmp/context7-private/credentials.json \
  --out /tmp/context7-agent-evidence/claude --runtime claude --model apigo::claude-sonnet-5
python3 scripts/local-verify/accept/context7_agent.py \
  --credentials /tmp/context7-private/credentials.json \
  --out /tmp/context7-agent-evidence/codex --runtime codex --model apigo::gpt-5.6-luna
python3 scripts/local-verify/accept/context7_agent.py \
  --credentials /tmp/context7-private/credentials.json \
  --out /tmp/context7-agent-evidence/pi --runtime pi --model apigo::gpt-5.6-luna-chat
python3 -m unittest discover -s scripts/local-verify/accept -p 'context7_agent_test.py'
```

凭据文件仅在本地保存 `baseURL`、`email`、`password`、`workspaceId`，使用专用管理员账号和测试工作区。脚本发布测试 Hub Agent 和环境，通过正式 Run 接口执行任务，核对模型用量、先解析库再查询文档、引用 URL 确实存在于工具正文。它还检查运行中关闭 `query-docs` 后缓存目录的调用被拒绝，以及新任务不再获得该工具；结束时恢复测试环境的策略。模型和 Context7 均不替换响应，会消耗真实模型额度和 Context7 公共额度。输出包含 Run、工具正文和结果，应作为本地验收数据保管。

Runtime 必须包含仓库固定的 CLI/ACP 版本与用量补丁；Pi 还需固定的受管 SoL-Pi。上述模型名来自 `deploy/tests/agents_e2e/models.json`，对应 Claude Messages、Codex Responses 和 Pi Chat Completions，不使用跨协议回退。

### MCP 传输方式

远端源可设置 `transport: "streamable-http"` 或 `transport: "sse"`。省略或填写 `"auto"` 时，按 [MCP 兼容流程](https://modelcontextprotocol.io/specification/2025-11-25/basic/transports#backwards-compatibility) 先尝试 Streamable HTTP，仅在连接协商的 POST 都返回 400、404 或 405 时尝试 SSE。鉴权失败、网络错误和服务端故障不会触发回退；工具调用失败不重试，也不切换传输重放。OpenAPI 源不接受 `transport`。

```json
{"mcpServers":{"example":{"type":"remote_mcp","transport":"sse","url":"https://tools.example.com/sse","auth":{"type":"none"}}}}
```

SSE 上游的 `endpoint` 事件必须指向同 origin 的消息地址；Gateway 不向其他 origin 发送上游凭据。两种传输使用相同的鉴权、地址策略、工具范围和请求预算。

Gateway 对外同时提供 `/mcp/{connectionId}`（Streamable HTTP）与 `/sse/{connectionId}`（旧版 SSE），均使用准备绑定时返回的 `Authorization`。准备接口及 Fusion 运行时仍默认使用 Streamable HTTP；需要 SSE 的客户端将返回地址的 `/mcp/` 替换为 `/sse/`。

SSE 的首个 `endpoint` 事件给出该会话专用的 POST 地址。每次 GET、POST 都校验绑定凭据；现有会话列举工具和调用时仍检查最新策略及 OAuth 状态。每个进程最多保留 1024 个活跃 SSE 会话，单次 GET 最长一小时，断开后清除消息路由，客户端可重新连接。会话只在当前进程内存中，不提供断点续传；多副本必须保持 GET 与 POST 的路由亲和，Chart 已为 Gateway Service 配置 `ClientIP` 亲和。外部代理或负载均衡也需保留该路由关系，副本重启后应重新连接。

## 绑定与凭据

普通连接身份固定为用户、Workspace、环境、资产和发布版本。可信内部消费者的执行变体可用 `purpose` 隔离，例如报表的区域适配，不与市场原始定义共用连接。

相同绑定不允许修改目标 URL、传输方式、文档、OAuth 元数据或发布工具范围；定义变化应发布新版本。缺省传输与 `auto` 视为相同定义。Header 值和 OAuth client secret 可轮换。控制面的凭据 revision 向量在 Gateway 的 CAS 中检查，拒绝旧任务和乱序请求覆盖更高版本密钥。

OAuth 配置一致的发布版本共享同一授权记录；用户、Workspace、环境、资产和 `purpose` 仍隔离。复用比较上游类型/URL、OAuth 端点、client ID/secret 与 scopes，不共享各版本的地址、Gateway 凭据或工具策略。从任一兼容版本撤权后，其他兼容版本和新版本立即读取同一撤权墓碑，迟到回调或刷新不能恢复授权；显式重新授权可以恢复。

共享授权直接使用主体和 OAuth 配置派生的独立存储键，不经发布版本的授权键转发。共享记录尚不存在时，可通过 CAS 从当前版本接纳匹配的旧授权或撤权墓碑；共享记录一旦存在就不再回退旧令牌，避免撤权后被历史版本复活。不会扫描或合并所有历史授权；升级后可先访问已授权旧版本，或在新版本重新授权。旧授权正在刷新时暂缓迁移。所有 Gateway 副本应完成升级后再使用跨版本复用，旧副本仍按版本读取授权。

Gateway 的 PostgreSQL 记录使用 AES-GCM 加密，AAD 绑定记录键和 revision。生产入口必须配置数据库和密钥，内存存储仅供测试。数据库和加密密钥需要一起备份；目前不提供在线加密密钥迁移工具。

运行时只得到 Gateway URL 和绑定专用的 24 小时签名凭据。上游密钥不进入 Agent。Workflow 的 Gateway 凭据由 MCP sidecar 持有；原生 CLI 配置只使用该短期 Gateway 凭据。任务重建重新准备凭据，超过 lease 时长的连续任务需要重建连接。每次工具调用重新读取当前禁用、白名单和 OAuth 状态。OAuth client secret 变化要求重新授权。

Gateway 对 URL 和解析出的所有 IP 执行平台 MCP 地址策略，阻止 loopback、link-local、元数据地址及 DNS 重绑定；不使用环境 HTTP 代理，不跟随重定向。目录、请求和响应有体积及超时边界。

## 配置和运行

在仓库根目录执行：

```sh
go build -o bin/mcp-gateway ./components/mcp-gateway/cmd/mcp-gateway
bin/mcp-gateway serve --listen :8093
```

| 环境变量 | 使用方 | 内容 |
| --- | --- | --- |
| `FUSION_MCP_GATEWAY_URL` | 控制面、Gateway | 控制面和 Runner 可达的 Gateway 根 origin，不含路径 |
| `FUSION_MCP_GATEWAY_TOKEN` | 控制面、Gateway | 相同的内部管理 token，至少 32 字符 |
| `FUSION_MCP_GATEWAY_DATABASE_URL` | Gateway | PostgreSQL DSN，账号需要创建和读写网关表 |
| `FUSION_MCP_GATEWAY_ENCRYPTION_KEY` | Gateway | 32 字节随机密钥的 64 位 hex 编码 |
| `FUSION_MCP_ALLOW_PLAINTEXT` | 控制面、Gateway、sidecar | 现有平台 MCP 地址策略开关 |
| `FUSION_PUBLIC_BASE_URL` | 控制面 | 浏览器可达的 HTTPS origin，用于 OAuth 回调 |

浏览器 OAuth 回调是 `/api/v1/marketplace/mcp-oauth-callback`。控制面使用 `Secure`、`HttpOnly`、`SameSite=Lax` 的短期 `__Host-` cookie 将 state 绑定到发起浏览器；仅转发授权链接不能把其他浏览器的授权写入发起者连接。OAuth 服务商需接受这一 HTTPS 回调地址。本地联调 OAuth 同样需要配置 HTTPS 公共入口。

未配置 Gateway 时，已有旧格式远端 MCP 可继续直连。新格式、OpenAPI 和 OAuth 要求 Gateway；已经配置 Gateway 时，故障不会降级为直连上游。

Dockerfile 使用仓库根作为构建上下文：

```sh
docker build -f components/mcp-gateway/Dockerfile -t fusion-mcp-gateway:local .
```

Helm 默认关闭 Gateway。启用时设置 `mcpGateway.enabled=true`、镜像和 `mcpGateway.existingSecret`。该 Secret 必须提供 `management-token`、`encryption-key`。数据库默认使用平台 PostgreSQL Secret 的 `database-url`；独立数据库可通过 `mcpGateway.databaseExistingSecret` 指定。Chart 同时注入控制面地址和 token，并允许 Gateway 访问内置 PostgreSQL；外部数据库权限与集群网络仍需在目标环境验收。

## 内部接口

`/v1/*` 仅接受管理 token；不得向公网暴露管理凭据。

| 方法和路径 | 用途 |
| --- | --- |
| `POST /v1/bindings` | 准备或轮换绑定，返回 URL、绑定凭据、授权状态 |
| `POST /v1/discover` | 发现经过策略过滤的工具 |
| `POST /v1/call` | 按绑定执行工具，返回标准 MCP 调用结果 |
| `POST /v1/oauth/begin` | 开始个人 OAuth |
| `POST /v1/oauth/complete` | 消耗 OAuth state 并交换 token |
| `POST /v1/oauth/revoke` | 撤销 Gateway 中的授权材料 |
| `POST /v1/policy` | 启停连接、收窄工具范围 |
| `/mcp/{connectionId}` | 标准 Streamable HTTP MCP，使用绑定凭据 |
| `GET /sse/{connectionId}` | 旧版 SSE MCP，使用相同绑定凭据 |
| `POST /sse/{connectionId}/{session}` | SSE 首个事件给出的消息地址，保留事件中的 query 并携带绑定凭据 |
| `GET /healthz`、`GET /readyz` | 进程存活、数据库就绪 |

合同见 `contracts/mcpgateway/v1`。`allowedTools: null` 表示允许全部，`[]` 表示禁止全部。运行策略只收窄发布工具范围，不能扩大。标准错误码不返回上游响应正文或凭据。

## 验证

```sh
cd components/mcp-gateway
GOWORK=off go test -race ./... -coverprofile=coverage.out
GOWORK=off golangci-lint run ./...
GOWORK=off go mod tidy -diff
```

真实 PostgreSQL 加密/CAS、启动/就绪/退出测试读取 `FUSION_MCP_GATEWAY_TEST_DATABASE_URL`，也兼容 CI 的 `FUSION_TEST_DATABASE_URL`。未配置测试库时这些用例明确跳过；完整验收应提供隔离测试库。其余测试使用本地 MCP/HTTP/OAuth fixture，不依赖生产密钥。
