---
type: Architecture Decision
title: Sandbox Gateway Task 路由与 Pod IP 代理
description: 定义统一 Sandbox Gateway 的 Web、WebSocket、Runner gRPC 接入与路由合同，当前不支持原生 SSH。
tags:
- architecture
- sandbox
- gateway
- runner
- agent
- terminal
- websocket
status: stable
links:
- component-first-monorepo-architecture
- sandbox-provider-plugin-architecture
- sandbox-local-dag-runtime
- sandbox-direct-egress-boundary
updated: 2026-09-30
evidence_count: 24
---

# Sandbox Gateway Task 路由与 Pod IP 代理

> 部署路径已切换至 [Kubernetes Helm 三环境部署](kubernetes-helm-environments.md)。本文引用的 `deploy/kubernetes` 文件属于当时实现证据；当前前置安装位于 `deploy/prerequisites/agent-sandbox/`，应用安装位于 `deploy/helm/`。

> 2026-08-23 更新：`ttyd + tmux` 已由 Sandbox-local PTY Broker 取代。Console 使用共享 xterm.js 客户端和 `fusion.terminal.v1` WebSocket 协议；Grant 只允许一个 App，并密封 `runtimeGeneration + target`。Gateway 负责一次性交换、精确 Cookie Path、可信 Origin、Terminal 子协议和租约到期/Generation 变化断连；Broker 负责非 root PTY、单连接写租约、窗口调整、有界输出重放与断线续接。下文出现的 ttyd/tmux 内容仅是历史实现记录，不再是当前规范。

## 决策

### 统一接入与当前协议范围

2026-09-28 用户确认，Sandbox 接入能力统一归属 Sandbox Gateway，按协议划分实现。当前集中完善现有 HTTP/WebSocket 和内部 Runner gRPC Relay，不引入通用协议框架，也不把 Warpgate 简单搬入同一目录。

- 用户通过页面 Terminal 访问 Sandbox。Terminal 使用 WebSocket 与 Runner 内 PTY Broker，不依赖 SSH/sshd。
- 当前不支持本地 terminal 原生 SSH、SFTP 或 VS Code Remote-SSH 到 Sandbox；移除独立 SSH Gateway、在线授权/投影、运行器 sshd、连接配置入口及部署接线。
- 2026-09-29 继续移除账户 SSH 公钥管理页面、CRUD API、领域对象，以及开发机请求/响应中的 SSH 字段。用户随后确认彻底删除：删除 SSH 专用表、环境公钥列及建表定义，提供幂等删除迁移；移除旧配置过滤、占位空值和禁用开关。不保留 SSH 数据或旧版 Runner 兼容，不回退到 NodePort 直连。
- Control Plane 继续拥有身份、资源权限和 Runtime 路由权威；Sandbox Gateway 负责协议代理、凭据边界与访问失效检查；Runner 管理终端进程。
- 新源码不改变已运行旧 Pod。停用旧部署中的 SSH 必须发布对应控制面和 Runner、升级运行环境并移除旧 Gateway 部署；本次源码清理不构成线上停用验收。

现有链路保留：`浏览器 → 同源入口 → Sandbox Gateway → Runner Web/PTY`；Runner 控制链路仍为 `Control Plane → Sandbox Gateway Runner Relay → Runner gRPC`。个人环境页面 Terminal 的既有授权代理保持，统一协议归属不等于本次重写全部访问拓扑。

原 [Warpgate 集成方案](https://github.com/SkyMythos-ai/fusion-harness/blob/3ddacd6f5089c71ee4e541810ee6019273b6612e/context-kg/technical/adr/warpgate-platform-ssh-integration.md) 已标记为历史方案；未来恢复 SSH 需要另行确认协议合同与验收，不属于当前承诺。

Fusion 使用单一 `sandbox-gateway` Origin 承载浏览器到 Task Sandbox 私有 Web Runtime 的受控访问，不为每个动态 Sandbox 创建公网域名、Ingress、Gateway Route 或 Kubernetes Service。

公开路径固定为：

```text
/sandboxes/{workspaceId}/{taskId}/agent/*
/sandboxes/{workspaceId}/{taskId}/terminal/*
```

- `agent/*` 代理 code-server 与 Claude/Codex 等 Extension 工作界面。
- `terminal/*` 代理 Runner 内的平台原生 PTY Broker；Attempt 终端使用 `session-terminal/{target}/*`，两者共享帧协议但不共享业务会话身份。
- `workspaceId + taskId` 是 Sandbox 路由身份；`runtimeGeneration` 是生命周期栅栏。
- `grantId` 只是一张短期浏览器访问票据的标识；Agent Runtime 的 `agentSessionId` 只用于会话恢复，二者都不参与 Sandbox 寻址。

公开入口、路由身份和内部 Endpoint 是三个不同 Interface，不能用一个 `sessionId` 或 URL 同时表达。

## 权威与 Module

### Control Plane

Control Plane 是 Task、Workspace 授权、Sandbox Handle 和 Runtime Generation 的权威。它负责：

1. 校验用户仍可访问 Workspace 与 Task。
2. 以 `taskId` 找到持久化 Sandbox Handle。
3. 向创建该 Sandbox 的 Provider 查询实时 Runner Access。
4. 校验 Sandbox Ready、未删除、未归档、未回收且 Generation 一致。
5. 向 Sandbox Gateway 返回短期 Route Lease 与 audience 限定的内部凭据。

Control Plane 不长期缓存 Pod IP，也不让浏览器提交目标 URL、IP 或端口。它不会直接连接 Runner Pod；Health、StartExecution、Get/Watch、Command 与 Runtime Archive 等 Runner V1 调用统一连接 Sandbox Gateway 的内部 gRPC relay。Provider 返回的 Direct Endpoint 在这里仅是实时观测，不是 Control Plane 的网络授权。

本文只规定浏览器入站与 Control Plane 到 Runner 的控制 Relay，不规定模型或 Git 的主动出站。Task Sandbox 与个人开发机对冻结模型和 Git 目标的直连，及其凭据卫生，见 [Sandbox 模型与 Git 直接出站边界](/technical/adr/sandbox-direct-egress-boundary.md)。

### Agent Sandbox Provider

Agent Sandbox 是 singleton Pod-backed workload。与 Gateway 同集群时，Provider 从 `Sandbox.status.podIPs[]` 选择可达 IP，并结合固定的 Agent Runner 端口返回 Direct Runner Access：

```text
taskId
  -> Sandbox Handle
  -> AgentSandboxProvider.Get(handle)
  -> status.podIPs[]
  -> Pod IP + Runner port
```

默认不设置 `spec.service: true`，避免为大量短生命周期 Sandbox 创建 Service、DNS 和 kube-proxy 状态。Service FQDN 只属于 Provider 明确选择 Service 的模式或迁移期兼容回退，不能把 Pod IP 称为 FQDN。

Provider 只负责 Sandbox 生命周期和网络状态，不理解 Runner RPC、code-server、ttyd、tmux、Extension 或浏览器路径，也不替 Control Plane 执行 Runner 调用。

### Sandbox Gateway

Sandbox Gateway 是浏览器访问控制与反向代理 Module。它负责：

- 解封并校验短期 Grant。
- 校验 URL 中的 Workspace、Task 和 App 与 Grant 完全一致。
- 每次新 HTTP/WebSocket 连接向 Control Plane 解析当前 Route Lease。
- 删除浏览器提交的 Cookie、Authorization 和 `X-Forwarded-*`，注入内部凭据。
- 转发 HTTP、静态资源与 WebSocket Upgrade；WebSocket 子协议必须先向上游协商，再把上游实际选择的协议返回浏览器，不能把 `Sec-WebSocket-Protocol` 丢在代理边界。
- 在授权、Generation、Pod Endpoint 或 Lease 变化时失败关闭。
- 在独立内部 `8084` gRPC listener 上承载完整 Runner V1 relay；按 opaque Sandbox route ID 向 Control Plane 动态解析当前 upstream、bearer 与 generation，校验调用方 Task bearer 后替换上游认证。

Gateway 不预先连接所有 Sandbox，也不拥有 Task 到 Pod 的持久化注册表。

### Agent Runner

Agent Runner 通过两个独立监听面降低 Interface 耦合：

- Control Port：Control Plane 使用原生 gRPC/HTTP2。
- Web Port：Sandbox Gateway 使用 HTTP/1.1 与 WebSocket Upgrade。

Web Router 把 `agent/*` 转发到 Pod loopback 上的 code-server，把 `terminal/*` 转发到 Pod loopback 上的 ttyd。AgentExecutionManifest 冻结两个 loopback 监听端口与 Task Workspace；子进程启动、探活、重连与停止仍是 Agent Runner Implementation，不进入 Provider 或 Sandbox Access Contract。

## Grant 与 Cookie

`SandboxAccessGrant` 至少绑定：

```text
grantId
subjectId
workspaceId
taskId
runtimeGeneration
allowedApps: AGENT | TERMINAL
issuedAt
expiresAt
```

Grant 通过 URL fragment 进入一次性 `/_auth`，交换为：

```text
Name:     fusion_sandbox_access
Path:     /sandboxes/{workspaceId}/{taskId}/
HttpOnly: true
Secure:   true
SameSite: Strict
TTL:      5–15 minutes
```

Task-scoped Cookie 允许一个浏览器同时打开多个 Task，且同一 Task 的 Agent 与 Terminal 可以共享授权。Cookie、HTML、前端日志和浏览器网络响应不得包含 Pod IP 或 Runner Bearer。

## Contract

Protocol Buffers 是跨 Component 唯一 IDL。Sandbox Access V1 Contract 包含：

- `SandboxAccessGrant`
- `SandboxApp`
- `ResolveRouteRequest`
- `ResolveRouteResponse`
- `ResolveRunnerRouteRequest`
- `ResolveRunnerRouteResponse`

Resolver 请求使用 `workspaceId + taskId + runtimeGeneration + app`。响应包含当前 Provider 解析出的 Gateway Endpoint、Runtime Generation、短期 Gateway Bearer 与 Lease 到期时间。Proto DTO 只存在于传输 Adapter；Control Plane 与 Gateway 分别保留自己的内部模型。

Provider V1 的 Runner Access 继续保留 Direct/Relay 可扩展性。内置 Agent Sandbox Adapter 仍可把 Pod IP 作为实时 Direct 观测返回给服务端解析器，但组合根向 Task Manager 发布的是 Sandbox Gateway Relay；外部 Provider 自带 Relay 时可保持其 Provider Relay。浏览器路径与 Grant 不感知 Provider 模式。

## HTTP 与 WebSocket 生命周期

每个浏览器 WebSocket 对应一个按需连接：

```text
Browser <-> Sandbox Gateway <-> Agent Runner Web Port
```

连接建立前重新解析 Route。连接存活期间周期性重新解析；以下任一事实变化时关闭旧连接，由浏览器重新连接：

- Workspace/Task 授权或 Grant 失效。
- Runtime Generation 改变。
- Pod IP、Runner Access 模式或上游 Endpoint 改变。
- Sandbox 删除、归档或回收。
- Route Lease 到期。

已建立的 WebSocket 不静默迁移到新 Pod。Pod 消失时底层连接自然失败；新连接必须重新经过 Control Plane 和 Provider。

## 独立开发环境访问

“开发环境”不是没有 Flow 的 Task，也不复用 Task/Attempt Manifest。创建操作直接产生 `purpose=development` 的真实 Sandbox，复用 Provider 生命周期，但使用独立于 Workflow/Task Runner 的 digest-pinned Development Environment Image，并跳过 Repository clone、Capability materialization 和 Agent DAG 启动。控制面把环境名、Owner、Workspace、公钥指纹和到期时间绑定到 Provider Handle；列表与删除均从 Provider 的存活资源恢复，不以浏览器 `localStorage` 为权威。每位成员在一个 Workspace 内最多保有五个环境，过期资源在控制面观察时回收。

Development Environment Image 与 Workflow Runner Image 是两个发布单元：前者由 `development-environment-image` 注入，后者仍由 Sandbox Runtime Settings 与 `runner-image` 管理。两者可以复用 `workflow-runtime` 基础层，但必须使用不同 Docker target、镜像仓库和 digest。默认 Workflow 镜像不安装 `sshd`、不包含 `/app/fusion-development-environment`；专用 `development-environment` target 才增加 SSH 服务和开发环境入口。开发环境创建链路不得调用 `sandboxRuntimeService.Resolve`，Workflow Runtime Revision 变化也不得隐式切换既有开发环境制品。

开发环境固定提供两个访问面：

- WebTerminal 在 Pod 内由 `ttyd + tmux` 监听 `17681`。浏览器只打开同源、登录态的 `/api/v1/workspaces/{workspaceId}/development-environments/{environmentId}/terminal/*`；控制面按当前 Principal 重新解析 Owner、Workspace、Sandbox Ready 与 Pod IP 后透明代理 HTTP/WebSocket。浏览器不能提交上游 IP 或端口。
- SSH 在 Pod 内由非 root `sshd` 监听 `2222`，禁用密码、键盘交互、空密码和 root 登录，只把创建请求中的合法 OpenSSH 公钥写入 `fusion` 用户的 `authorized_keys`。平台不生成、接收或返回私钥。Kubernetes 为该环境创建动态 NodePort Service；只有配置 `sandbox-node-host` 后，控制面才把 Node Host + 动态 NodePort 标记为用户可达，未配置时只报告集群内地址，Console 不提供误导性的复制命令。

Pod IP、Terminal 内部端口和 SSH 实际映射端口均来自 Provider 实时状态。Pod IP 是诊断信息，不是浏览器可控的路由输入。Task Sandbox 继续保持零 per-task Service 与 Sandbox Gateway 双入口；开发环境的 SSH Service 是标准 SSH 无法穿越 HTTP Gateway 的显式例外，不能扩散为 Task Runner Control/Web 端口暴露。

## 安全与网络

- NetworkPolicy 拒绝 Control Plane 直连 Sandbox；只允许 Control Plane 访问 Gateway `8084`，并允许 Gateway 访问 Runner Control `8081` 与 Web `8082`。
- code-server 与 ttyd 只绑定 Pod loopback，不直接暴露到 Pod 网络。
- Provider 返回的地址必须是合法可路由 IP；IPv6 使用标准 host-port bracket 处理。
- Gateway 只接受 Control Plane Resolver 返回的 Endpoint，禁止从请求路径、Query 或 Header 拼接目标，避免 SSRF。
- Agent Runner 校验 audience 限定的 Gateway Bearer，不信任仅靠来源 Header 的身份。
- Provider、Runner 和 Control Plane Secret 不进入浏览器 Grant。

## 当前实现状态

截至 2026-08-15，代码切片已经完成：

- `sandboxaccess/v1` 取代旧 `ide/v1`，Grant 使用 `grantId`、`allowedApps` 与 Runtime Generation。
- Cookie 限定在 `/sandboxes/{workspaceId}/{taskId}/`，Agent 与 Terminal 使用同一 Task 授权但独立 App 路径。
- Agent Sandbox Adapter 默认不创建 Service，读取 `status.podIPs[]` 并返回 8081 Control 与 8082 Web 两个 Direct Endpoint。
- Sandbox Gateway 已增加内部 Runner V1 gRPC relay；Control Plane 将内置 Provider 的 Direct 观测包装为 opaque relay route，所有 Runner 控制调用经 Gateway 完成。
- Control Plane 的 `SandboxAccessService.ResolveRoute` 使用原生 gRPC/HTTP2；Gateway 不再调用手写 HTTP Resolver。
- Agent Runner 已分离 Control/Web 监听面；首次接受严格校验的 AgentExecutionManifest 后，按其中的 loopback 端口与 Task Workspace 启动 code-server 和 ttyd + tmux，Web Router 校验独立 `FUSION_SANDBOX_GATEWAY_TOKEN`。
- Gateway WebSocket 隧道已保持浏览器请求的子协议并回传上游协商结果；ttyd 的 `tty` 协议不再在双层代理中丢失，同时继续保留大帧与 Runtime Generation fencing。
- Gateway 的 `frame-ancestors` 始终包含 `'self'` 与逐项校验的 Console HTTP(S) origin：外层 Console iframe 受白名单控制，同源 Extension Host/官方 Agent Webview 的内层 iframe 不会被误拦；code-server 自有 CSP 与 Gateway 嵌入 policy 同时保留。
- Attempt-scoped IDE Host 为固定 Node 22 code-server 注入 `--no-experimental-global-navigator`；构建期再对固定 SHA-256 的 `server-main.js` 做唯一锚点补丁，只允许该精确值穿过远端 Extension Host 环境清洗，避免官方 Codex Extension 触发 VS Code `PendingMigrationError`，其它 `NODE_OPTIONS` 仍删除。该兼容模式不进入 Runner ACP Runtime；固定 code-server 开源发行包缺失 VSDA Web 资源时会降级连接校验，不能由 Gateway 伪造静态文件。
- NetworkPolicy 已按调用方与端口拆分：Control Plane 到 Sandbox 失败关闭，Gateway 才能访问 `8081/8082`；Console 已提供 Agent 与 Terminal 两个入口。
- OpenRPC 镜像权威与旧 IDE Contract/Package 已删除，并由 Component Boundary 门禁阻止回归。
- OrbStack 真实 Agent Sandbox Pod 先通过 Runner V1 接受唯一 AgentExecutionManifest，再由 8082 Web listener 通过 Bearer、code-server、ttyd + tmux 与零 per-task Service smoke；具体当前部署摘要以运维记录为准。
- 开发环境服务从独立 `development-environment-image` 配置创建 Sandbox；本地发布链路分别推送 `fusion-control-plane` 与 `fusion-development-environment` 并向 Control Plane 注入两个 digest。Workflow 默认镜像不再携带 SSH 服务或开发环境启动二进制。

仍未完成的是经公开 Sandbox Gateway 的登录态多 Task Cookie 隔离、Pod 重建换 IP 与完整业务 E2E。HTTP 页面 smoke 不能替代 code-server/ttyd WebSocket 握手验收；后者至少要断言实际应用子协议和双向帧传输。

## 实施顺序

1. 建立 Sandbox Web Access V1 Contract，迁移 Grant、App 与 Resolver DTO。
2. Agent Sandbox Provider 读取 `status.podIPs[]`，默认关闭 per-Sandbox Service。
3. Control Plane 通过 Task -> Sandbox Handle -> Provider Get 解析实时 Pod Route。
4. Sandbox Gateway 实现 Task-scoped 双入口、Cookie、App 授权与 fencing。
5. Agent Runner 实现独立 Web Port、code-server Adapter 与 ttyd/tmux Adapter。
6. 补齐 Contract、Provider、Gateway、Runner、NetworkPolicy、浏览器和 OrbStack 验收。

## 验收标准

- 同一浏览器同时打开多个 Task，不发生 Cookie 或路由串线。
- Agent 与 Terminal 的 HTTP、静态资源和 WebSocket 均通过单域名路径工作。
- ttyd WebSocket 通过公开 Gateway 协商 `tty` 子协议，code-server 保持其请求的协议与大帧，不出现握手成功后立即重连。
- Pod 重建并更换 IP 后，旧连接关闭，新连接解析到新 Pod。
- Sandbox 删除或回收后，既有连接关闭，新请求失败关闭。
- 动态 Task 不创建 per-Sandbox Service。
- 浏览器不可观察 Pod IP、Runner Bearer 或 Provider 凭据。
- 各 Go Module 独立 test/race/build、边界门禁、镜像构建和 OrbStack 真实链路通过。

## 证据

- GitHub Discussion：`https://github.com/SkyMythos-ai/fusion-harness/discussions/3`
- `contracts/proto/fusion/sandboxaccess/v1/access.proto`
- `components/control-plane/internal/sandbox/access/service.go`
- `components/control-plane/internal/bot/task/orchestration/sandbox_route.go`
- `components/sandbox-gateway/internal/gateway/gateway.go`
- `components/sandbox-gateway/internal/gateway/websocket.go`
- `components/sandbox-gateway/internal/gateway/runner_relay.go`
- `components/control-plane/internal/execution/runner/client/grpc_client.go`
- `components/sandbox/agent-sandbox/internal/kubeworkload/workload.go`
- `components/sandbox/agent-sandbox/adapter.go`
- `components/agent-runner/internal/webaccess/runtime.go`
- `components/control-plane/internal/sandbox/development/service.go`
- `components/control-plane/internal/developmentenvironment/service_test.go`
- `Dockerfile`
- `deploy/kubernetes/deploy-local.sh`
- `deploy/kubernetes/providers/agent-sandbox/smoke-web-runtime.sh`

## 相关页面

- [Component-first Monorepo 与统一 Proto Contract](/technical/adr/component-first-monorepo-architecture.md)
- [Sandbox Provider 外部插件与 Contrib 架构](/technical/adr/sandbox-provider-plugin-architecture.md)
- [Sandbox 内 DAG 与 Stage 运行时](/technical/adr/sandbox-local-dag-runtime.md)


## 2026-09-12 个人 Sandbox 镜像内容隔离

`workflow-runtime` 是运行工具链及 Sandbox 组件基础层，不包含平台源码、Console dist、Control Plane、Agent Bot 服务及 smoke、数据库迁移工具或 Sandbox Gateway。`development-environment` 仅在此基础上增加 SSH 与登录 shell；平台程序及 Console 由最终 `release` 阶段复制。所有运行镜像禁止复制整个构建上下文到 `/app/repository-seed`。

个人 Sandbox 保留 harness、Agent bridge、IDE host、Capability materializer、MCP proxy 和 Knowledge CLI，以及语言工具链和 Agent CLI。源码由用户按需克隆到工作目录，不通过平台镜像隐式提供。当前部署的普通 Task Runner 仍使用平台 release 的镜像引用；此次不变更其目录合同或发布配置。

本地开发机 overlay 继承专用开发机基础镜像，并更新全部 Sandbox 二进制和 ACP patch；不得继承 Control Plane 镜像。快速部署在任何集群修改前验证 `io.fusion.runtime-content-version=2` 及镜像角色：旧基础镜像必须完整重建，不能仅删除文件后继续复用含源码的历史层。`FUSION_LOCAL_DEVELOPMENT_BASE_IMAGE` 可指定已合规的开发机基础镜像。

开发机 image smoke 检查源码、平台程序与 Console 不存在，同时检查运行组件可执行及 Workspace API、终端、SSH 服务。镜像修复不会改变已运行的开发机；存量环境须通过后续正常升级切换，不删除持久卷内容。
