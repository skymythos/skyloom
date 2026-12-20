---
type: Technical Proposal
title: Lark CLI 转独立 lark-mcp Server 与 mcp-gateway 按需启用方案
description: 合并架构决策与详细设计：将 larksuite/cli 拆为独立无状态 lark-mcp 服务，以纯 Go 进程内直调（零子进程）与结构化平铺 MCP Tools 按企业 Lark App 权限自适应暴露，经 mcp-gateway 与 SEP-2640 按需启用，从 control-plane 与 runtime 双镜像移除 lark-cli，结合个人连接 OAuth 单一事实源、localconnector 隧道与多源加密 FileResolver 承载本机及文件能力（草案待评审）。
tags: [lark, mcp, mcp-gateway, oauth, localconnector, sandbox, security, architecture]
status: stable
updated: 2026-12-16
sources:
  - resource: ../adr/lark-official-cli-skills.md
    title: 现行官方 CLI 与 Skills 架构决策
  - resource: ../lark-cli-integration-design.md
    title: 现行 Lark 官方 CLI 与用户授权接入合同
  - resource: ../../../Dockerfile
    title: 平台控制面与运行时镜像构建定义
  - resource: ../../../components/mcp-gateway/Dockerfile
    title: MCP Gateway 纯净 distroless 镜像定义
  - resource: ../../../components/lark-mcp/cmd/lark-mcp/main.go
    title: 官方 CLI 薄发行入口与限制规则
  - resource: ../../../components/mcp-gateway/internal/gateway/skills_extension.go
    title: MCP Gateway SEP-2640 扩展能力
  - resource: ../../../components/control-plane/internal/connector/enterprise/lark_cli_authority.go
    title: 企业连接器个人授权与凭据回调
  - resource: ../../../components/control-plane/internal/connector/enterprise/lark_application_scopes.go
    title: 企业 Lark App 已开通 User Scopes 动态拉取实现
  - resource: ../../../libraries/im/plugins/lark/cliproxy/group.go
    title: 共享群原群只读围栏
  - resource: ../../../components/control-plane/internal/bot/chat/mcp_execute.go
    title: Eino cli_execute__v1 隔离执行与脱敏实现
  - resource: ../../../components/control-plane/internal/bot/chat/selected_mcp.go
    title: 会话级 MCPSelection 继承与校验
  - resource: ../../../components/control-plane/internal/bootstrap/integrations/marketplace_presets.go
    title: Marketplace 官方预配置 MCP 定义
  - resource: ../../../components/mcp-gateway/internal/gateway/execution.go
    title: MCP Gateway 策略过滤与受管调用执行
  - resource: ../../../components/mcp-gateway/internal/oauth/token.go
    title: MCP Gateway OAuth 刷新与 CAS 状态机
  - resource: ../../../components/control-plane/internal/connector/enterprise/lark_refresh.go
    title: 飞书一次性 Refresh Token 防重放与 CAS 刷新
  - resource: ../../../components/control-plane/internal/localconnector/hub.go
    title: 本机连接器 WebSocket 隧道 Hub
  - resource: ../../../libraries/sandbox/e2bclient/files.go
    title: 标准 E2B 单文件流式读写客户端
---

# Lark CLI 转独立 lark-mcp Server 与 mcp-gateway 按需启用方案

> **文档状态：已落地（`stable`），代码与静态/单测/Helm/TLC 门禁已通过，即将部署至 `minikube-ubuntu` 验收**。已完成独立 `components/lark-mcp`（进程内直调 `shortcuts`、平铺工具按 App Scope 自适应暴露与运行时上限裁剪）、`components/mcp-gateway` 内网代理与资源读取透传、控制面策略/授权/多源 `File Bridge`、Built-in Eino 统一 MCP 执行、`localconnector` 回环 MCP 隧道、Helm Chart 与双二进制镜像打包及 `components/helpers/lark-cli` 下线。现行详细契约亦可参见 [Lark 官方 CLI 与用户授权接入](/technical/lark-cli-integration-design.md) 及 [Lark 业务操作复用官方 CLI 与 Skills](/technical/adr/lark-official-cli-skills.md)。

## 1. 背景与现状痛点

当前实现通过向有飞书授权的会话注入 `FUSION_LARK_CLI_CONNECTIONS` 短租约环境变量，并由原生 Agent 通过 Shell 或内置 Eino Assistant 通过 `cli_execute__v1`（已下线，由 [mcp_execute.go](../../../components/control-plane/internal/bot/chat/mcp_execute.go) 替代）调用固定二进制 `fusion-lark-cli`（`larksuite/cli v1.0.98`）。核查现行实现存在四项结构性痛点：

1. **原生 ACP 进程无法跨 Turn 复用**：`LarkCLI` 租约参与连接指纹计算（[fingerprint.go](../../../components/agent-runner/internal/agentsession/acp/fingerprint.go)），一旦 Turn 注入了 `LarkCLI`，[manager_run.go](../../../components/agent-runner/internal/agentsession/manager_run.go) 会在本轮结束触发 `retireTurnRuntime` 销毁原生进程，导致后续对话每次都需要冷启动。
2. **Runner Home 冗余物化 551 个官方 Skill 文件**：[session_lifecycle.go](../../../components/agent-runner/internal/agentsession/session_lifecycle.go) 在 `len(in.LarkCLI) > 0` 时调用 `systemskills.PrepareHomeWithLark`，向对应运行时 Home 写入 28 个官方 Skill（551 个原始文件）。
3. **镜像体量与跨组件耦合**：[Dockerfile](../../../Dockerfile) 必须将 `fusion-lark-cli` 同时打入 `control-plane` 与 `runtime` 两个镜像；`control-plane` 还需要直接起 CLI 子进程并托管代理，本地开发机和云端沙箱均强依赖本地二进制。
4. **缺少按需启用与统一 MCP 治理**：
   - Web Chat、Task、Managed Agent 已有一套完整的 `MCPSelection` / `mcpBindings` 与 Marketplace 预配置选配链路，但飞书能力仍游离在外，只要用户存在个人连接便默认全局注入；
   - 内置 Eino Assistant（[worker.go](../../../components/control-plane/internal/bot/chat/worker.go)）无条件调用 `resolveEinoCLITools`，未消费 `turn.MCPSelection`；
   - 飞书工具调用尚未收口至 `mcp-gateway`，无法复用统一的绑定白名单裁剪、SEP-2640 Skill 分发及 `localconnector` 隧道能力。

本方案将 `lark-cli` 从 `control-plane` 与 `runtime` 中彻底剥离，收拢为一个**独立无状态的 `lark-mcp` Server**，统一经 `mcp-gateway` 对外暴露与按需启用，并构建 `localconnector` 隧道联动与多源安全文件通道。

---

## 2. 核心架构决策与方案取舍

本方案围绕“组件边界纯净、轻量化运行时、全入口按需启用、单一授权事实源、隧道与多源安全文件通道”确立以下 5 项核心决策及备选路线取舍：

| 决策域 | 选定方案 | 放弃的替代方案及原因 |
| --- | --- | --- |
| **1. `lark-mcp` 独立部署、纯 Go 进程内直调与结构化平铺 Tools** | 新建独立无状态组件 `components/lark-mcp`（Helm 可选 Deployment `larkMcp.enabled`），以 `larksuite/cli v1.0.98` 官方 Server Mode（`extension/credential`、`extension/transport`、`extension/fileio` + `cmd.Build`）在进程 Goroutine 内直接调用，**零 `os/exec` 子进程、零 `/tmp` 落盘**；基于 `shortcuts.AllShortcuts()` 自动编译标准 JSON Schema 的结构化平铺 MCP Tools，并按企业 Lark App 已开通的 User Scopes（复用 [lark_application_scopes.go](../../../components/control-plane/internal/connector/enterprise/lark_application_scopes.go)）自适应暴露（叠加安全剔除、共享群只读与 128 工具数上限兜底）；官方 28 个 Skill 经 `mcp-gateway` SEP-2640 按需下发；**从 `control-plane` 与 `runtime` 双镜像彻底移除 `fusion-lark-cli`**，内置 Eino 改为标准 MCP Client。 | **继续保留 CLI `argv` 元工具或每请求起 CLI 子进程**：仍需模型理解 CLI 语法、无法在 Managed Agent 对单个业务工具配白名单，且 `fork/exec` 进程隔离开销大。<br>**无裁剪全量平铺全部 522 个 Shortcuts**：触发 OpenAI/Codex 等模型 128 tools 硬上限并每轮白白消耗数万 Tokens。<br>**塞进 `mcp-gateway` 或留在 `control-plane`**：破坏 `distroless` 网关定位或控制面边界隔离。<br>**直接裸换 `@larksuiteoapi/lark-mcp` Node 服务**：飞书无免部署官方 SaaS，自托管 Node 栈会丢失 `cliproxy` 原群围栏与单一 OAuth 状态机。 |
| **2. 网关入口与按需装配** | 所有业务 MCP 统一经 `mcp-gateway` 暴露；将 `lark-mcp` 注册为只读 Marketplace 预配置资产（受信任集群内上游），Web Chat / Task / Managed Agent / Eino 按 `MCPSelection` 按需启用，飞书私聊/共享群按入口策略自动注入。 | **绕过 `mcp-gateway` 直连或放宽 SSRF 策略**：直连无法复用平台工具白名单、SEP-2640 与企业策略回查；严禁为连通内网 `lark-mcp` 而放宽 `mcpendpoint.Policy` / `network.go` 面向用户自定义 URL 的私网/loopback 拦截。 |
| **3. Lark OAuth 单一事实源** | `mcp-gateway` 适配飞书 OAuth v2 协议语义（JSON 请求体、业务 `code` 错误分类、一次性 RT 写入证据防重放与 CAS 锁），Phase 1 直接复用 `enterprise_connector` 的 `ContentConnection` 授权源；由 `mcp-gateway` 将单次请求级短期 UAT 与受众上下文透传给 `lark-mcp` 内存，用完即弃。 | **在 Marketplace 另建独立飞书 OAuth 授权**：会导致同一用户重复授权、撤权不同步，以及两套 Refresh Token 状态机竞争刷新致使令牌失效。 |
| **4. 本机开发机联动方式** | 本地开发机通过 `127.0.0.1` 代理经现有 `localconnector.Hub` WebSocket 隧道访问内网 `mcp-gateway`（补齐分块流控与取消透传），不要求 `mcp-gateway` 暴露公网。 | **要求本机直连公网 `mcp-gateway` 或在本地保留 `lark-cli`**：公网暴露不利于企业私有化部署，本地保留 CLI 则无法实现镜像与运行环境去重。 |
| **5. 多源安全文件通道** | 抽象统一 `FileResolver` / `FileWriter`：`SandboxProvider` 直连云沙箱、`LocalConnectorProvider` 走本机隧道 `workspace_jail`、`S3Provider` 复用 Managed Agent / 聊天附件 OSS 通道；`lark-mcp` 仅凭本轮签名短租约调用 `control-plane File Bridge`，不直接持有 S3 / Sandbox / LocalConnector 底层凭据。 | **所有文件强行落地 S3 中转**：实时云沙箱与本机文件无谓多倒腾一次 OSS。<br>**服务端无鉴权反拉或允许模型传入 `sandbox:<pod>:<path>` / 任意 URL**：存在跨租户 IDOR、路径穿越及 SSRF 高危风险。 |

---

## 3. 总体架构

`lark-mcp` **严格挂载在 `mcp-gateway` 后端**，任何前端或 Agent 运行时均不直连 `lark-mcp`。为避免控制面编排、MCP 主调用与文件数据面连线交叉，下面按**部署与 MCP 主调用链路**、**文件上传/下载数据链路**两张独立视图展示：

### 3.1 部署拓扑与 MCP 主调用链路（自上而下）

```mermaid
flowchart TB
  subgraph L1["1. 调用入口（按需启用，均不直连 lark-mcp）"]
    WebChat["Web Chat / Task（云沙箱）"]
    Managed["Managed Agent（E2B）"]
    Eino["内置 Eino Assistant"]
    FeishuIM["飞书私聊 / 共享群"]
    LocalDev["本地开发机（127.0.0.1 代理）"]
  end

  subgraph L1B["本地隧道接入（仅本地开发机经过）"]
    Tunnel["control-plane localconnector.Hub（WS 隧道）"]
  end

  subgraph L2["2. mcp-gateway Pod（唯一业务 MCP 网关）"]
    Gateway["mcp-gateway（/mcp/{id} · 白名单 · SEP-2640 Skills · 租约校验）"]
    CPAuth["control-plane 个人连接 OAuth（ContentConnection 单一事实源）"]
  end

  subgraph L3["3. lark-mcp Pod（挂载在 mcp-gateway 后端的独立无状态服务）"]
    LarkMCP["lark-mcp（纯 Go 进程内直调 larksuite/cli + App Scope 自适应平铺 Tools + cliproxy，无 DB / 无 PVC）"]
  end

  subgraph L4["4. 外部服务"]
    LarkAPI["Lark / Feishu OpenAPI（固定 HTTPS origin）"]
  end

  WebChat -->|"内网 Streamable HTTP"| Gateway
  Managed -->|"内网 Streamable HTTP"| Gateway
  Eino -->|"内网 Streamable HTTP"| Gateway
  FeishuIM -->|"内网 Streamable HTTP"| Gateway
  LocalDev -->|"WS 隧道"| Tunnel
  Tunnel -->|"内网转发 Streamable HTTP"| Gateway

  Gateway -.->|"按需取实时 UAT 与撤权状态"| CPAuth
  Gateway -->|"内网 HTTP（注入单次请求 UAT 与受众）"| LarkMCP
  LarkMCP -->|"HTTPS（cliproxy 校验与原群只读）"| LarkAPI
```

### 3.2 文件上传 / 下载数据链路（不传二进制进模型上下文）

```mermaid
flowchart LR
  Agent["Agent（仅传相对路径或加密 file_id）"] -->|"tools/call"| GW["mcp-gateway"]
  GW -->|"透传单次 UAT + 文件短租约"| LarkMCP["lark-mcp Pod"]
  LarkMCP <-->|"流式上传 / 下载附件"| LarkAPI["Lark / Feishu OpenAPI"]
  LarkMCP <-->|"凭短租约流式取数 / 写回"| Bridge["control-plane File Bridge（验租约与路径沙箱）"]
  Bridge <-->|"SandboxProvider"| Sbx["云端沙箱（e2bclient）"]
  Bridge <-->|"LocalConnectorProvider"| LC["本地开发机（WS 分块隧道 + workspace_jail）"]
  Bridge <-->|"S3Provider"| OSS["平台 S3 / OSS（Managed Agent 产物 / 聊天附件）"]
```

### 四组件镜像与部署职责边界

| 组件 / Pod | 镜像依赖变化 | 持久化状态 | 核心职责 |
| --- | --- | --- | --- |
| **`runtime`**（云沙箱 / 本地 Runner） | **移除 `fusion-lark-cli`**，取消 Home 目录 551 个飞书 Skill 文件物化 | 无飞书凭据 | 只运行通用 ACP Agent 与工作区代码，通过标准 HTTP/本机代理连接 `mcp-gateway`。 |
| **`control-plane`** | **移除 `fusion-lark-cli`**，下线 `cli_execute.go` 子进程执行 | 既有 PG（`ContentConnection` 等） | 会话/任务编排、主体与原群受众鉴权、个人连接 OAuth 状态机、`localconnector.Hub` 隧道与受控 `File Bridge`；内置 Eino 改为消费 MCP。 |
| **`mcp-gateway`** | `distroless` 双静态二进制镜像（含 `/fusion-mcp-gateway` 与 `/fusion-lark-mcp`，兼容三镜像构建与分发流水线） | 既有加密 PG（绑定/策略/OAuth） | 唯一业务 MCP 出口；负责 Marketplace 绑定（含 `enterprise_connector` 预设 `lark`）、工具白名单、SEP-2640 Skills 转发、Lark 授权与受众桥接，并将单次请求上下文透传给 `lark-mcp`。 |
| **`lark-mcp`**（独立 Deployment `fusion-lark-mcp`） | 独立 `components/lark-mcp` Go Module 编译的纯 Go 无状态二进制 `/fusion-lark-mcp`（随 `mcp-gateway` OCI 镜像分发，独立 Pod 与 `NetworkPolicy` 启动） | **无数据库、无 PVC、无持久化密钥** | 暴露标准 Streamable HTTP 结构化平铺 MCP Tools；以 `cmd.Build` 进程内直调 `Shortcut` 与 `api/schema`（零子进程），直接复用 `libraries/im/plugins/lark/cliproxy` 与固定官网 API Origin 交互；仅在单次请求内存中持有一过性 UAT，可独立扩缩容与按需启用（`larkMcp.enabled`）。 |

---

## 4. `lark-mcp` 进程内执行、结构化平铺 Tools 与 App 权限自适应合同

### 4.1 纯 Go 进程内 Server Mode 执行（零子进程与并发隔离）

`components/lark-mcp` 直接导入 `github.com/larksuite/cli@v1.0.98` 预留的 Server Mode 扩展接口，**不执行任何 `os/exec` 子进程调用**，每次请求在独立 Goroutine 内存完成（官方实测全量 `AllShortcuts()` 快照隔离复制仅约 `~165 µs`）。为确保多租户高并发下的线程与凭证隔离，强制执行以下构造红线：

- **禁止调用 `cmd.Execute` / `cmd.ExecuteWithOptions`**：上述 CLI 主入口会写包级全局变量 `rawInvocationArgs`、挂钩 `os.Interrupt` 信号并改写 `output.PendingNotice`。服务端每次请求必须先通过 `cmd.BootstrapInvocationContext(nil)` 获取无环境污染的 `InvocationContext`，再调用 `cmd.Build(ctx, inv, cmd.WithInvocationArgs(args), cmd.WithIO(stdin, &stdout, &stderr), cmd.HideProfile(true), cmd.ConcealRestrictedCommands(), cmd.WithoutPlugins(), cmd.WithoutStrictMode())` + `rootCmd.ExecuteContext(ctx)`，并通过多租户并发 `go test -race` 验证。
- **`credential.Provider`（请求级身份与 `&credential.BlockError{}` 断路）**：从当前请求 `context.Context` 读取单次绑定元数据（`AppID`、`Provider`、`GrantedScopes`）并向 CLI 返回哨兵凭据。若当前上下文缺少托管连接，**必须显式返回 `&credential.BlockError{}`**，绝不返回 `(nil, nil)`，彻底阻断内嵌环境/磁盘/keychain 提供程序被咨询。
- **`transport.Provider`（请求级代理与原群围栏）**：从当前 `context.Context` 获取当次请求短效 UAT 与受众范围（个人 / 共享群 `Shared=true` + `GroupChatID`），通过共享库 `libraries/im/plugins/lark/cliproxy` 校验后直接发往固定 HTTPS origin（`open.feishu.cn` / `open.larksuite.com`）。
- **`fileio.Provider`（Server Mode 流式文件桥接）**：实现官方 `extension/fileio.Provider`，将文件读取与保存操作直接流式转发给 `control-plane File Bridge`（第 7 节），**不在 `lark-mcp` 本地磁盘落任何临时文件**；`Shared=true` 时直接拒绝 `Save` / 写回操作。

### 4.2 基于 `shortcuts` 自动生成结构化平铺 MCP Tools 与长尾 OpenAPI 兜底

告别模型拼接 CLI `argv` 的元工具形态，在服务启动/目录编译期遍历 `shortcuts.AllShortcuts()`（覆盖 20 个业务域、522 个高层 Shortcut），按内置结构化契约自动编译为标准 MCP Tools，同时辅以受控元工具与长尾 OpenAPI 兜底：

- **标准 JSON Schema 参数与 Flag 清洗**：依据 `common.Shortcut.Flags` 生成强类型参数 Schema（如 `lark_doc_fetch`、`lark_im_messages_send`、`lark_calendar_events_create` 等）：
  - 编译期自动剔除 `Flag.Hidden == true` 兼容标志及 CLI 格式控制参数（`--format`、`--json`、`--pretty`、`--quiet`、`--api-version`、`--as`、`--profile`）；
  - 当 `Shortcut.PrintFlagSchema != nil` 时，主动触发内省提取嵌套 JSON Schema（如日程参与人、审批表单、卡片结构），内联为结构化输入属性并在执行时还原为 CLI 参数；
  - 所有平铺业务工具均自动追加可选字符串字段 `connection_id`。
- **多账号 `connection_id` 明确选择与 `lark_connections_list`**：用户仅 1 个就绪连接时自动绑定；存在 `>1` 个活跃连接且未传 `connection_id` 时，`tools/call` 拒绝隐式选默认账号，返回可选连接标识清单引导指定 `connection_id`（可先调 `lark_connections_list` 查看）。
- **风险分级与平台审批联动**：读取 `common.Shortcut.Risk`（`read` / `write` / `high-risk-write`），为 MCP Tool 自动注入 `ReadOnlyHint` / `DestructiveHint` 注解，并与平台 `confirm_each` / `smart_approval` 交互审批联动。
- **长尾无 Shortcut OpenAPI 兜底（`lark_api_schema` + `lark_api_call`）**：对于少量无预置 Shortcut 的长尾 OpenAPI（如部分协作者权限设置），暴露只读元数据检索 `lark_api_schema` 与受控直调 `lark_api_call`；调用前同样由平台检索该接口所需 User Scopes 与企业 `AppUserScopes` 取交集，且经由 `cliproxy` 路由与 `Shared=true` 只读过滤，不放开未受控任意 HTTP 调用。

### 4.3 设计态 / 运行态解耦、App 权限自适应与三道护栏

复用 [lark_application_scopes.go](../../../components/control-plane/internal/connector/enterprise/lark_application_scopes.go) 已有的平台应用权限查询能力（`/open-apis/application/v6/applications/{app_id}`，增加控制面内存 TTL 缓存与变更刷新），并严格解耦**设计态 `Discover`** 与**运行态 `Call`**：

- **设计态 `Discover` 无个人 UAT 依赖**：Marketplace 资产预览、Managed Agent 工具策略编辑器执行 `mcp-gateway.Discover` 时（往往无活跃用户 Turn 也没授权个人连接），`mcp-gateway` 请求控制面 `Mode: "discover"` 获取企业 `AppUserScopes` 与企业开关即可返回自适应工具列表，不强求个人 UAT。
- **运行态 `Purpose` 隔离共享群身份**：普通会话 `BindingRequest.Purpose` 留空；飞书共享群会话显式传入 `Purpose = "lark-shared-group:<provider>:<tenant>:<groupChatID>"`，使 Gateway ConnectionID、`tools/list` 与 `Call` 的 `Shared=true` 状态与同一用户私聊绑定天然隔离。
- **自适应计算规则**：遍历业务 Shortcuts 的 `ScopesForIdentity("user")`，仅当该工具所需全部用户权限均已被企业受管 Lark App 开通（`UserScopes ⊆ AppUserScopes`）时，才将其纳入当前企业 App 的可用工具目录（管理员未在 `BuiltinMCPPolicy` 保存覆盖配置且 `Revision == 0` 时，自动跟随企业连接器 `ContentEnabled && LarkCLIEnabled` 开关）。
- **成员旧 Token 缺新 Scope 增量补授权**：当企业 App 新放开了某项权限使工具进入列表，而个别成员历史 `ContentConnection` 令牌尚未包含该 Scope 时，调用命中 `errs.PermissionError`（`SubtypeMissingScope` / `SubtypeTokenScopeInsufficient`）后按 §4.5 自动触发既有 `AuthorizationRequired` 增量补授权引导。

在此基础上叠加**三道硬护栏**，兼顾安全与模型工具数量限制：

1. **护栏一（永久剔除非业务运维域）**：永久排除 `apps`（应用开发管理后台）及 `auth`、`config`、`profile`、`doctor`、`update`、`completion`、`events`、`whoami`、`skills` 等运维/本地配置命令，不进入 MCP 目录。
2. **护栏二（受众只读与网关策略叠加）**：在飞书共享群（`Shared=true`）会话的 `tools/list` 阶段，仅保留原群安全域内 `Risk == "read"` 只读工具（剔除私人邮箱等高敏感私域，底层 `cliproxy` 仍执行二次强拦截）；同时叠加 `mcp-gateway` 企业策略与 Managed Agent 绑定 `AllowedTools` 白名单。
3. **护栏三（单会话 Tool 数量上限保护）**：当企业 App 开通近乎全量权限导致可用工具数超过主流模型接口上限（如 OpenAI/Codex 的 128 tools 限制）时，默认按核心高频业务域（`im` / `docs` / `drive` / `base` / `sheets` / `wiki` / `calendar` / `task` / `minutes` / `contact` / `search` / `vc`）优先收敛默认目录在 `<= 100` 个工具以内（安全低于 128 上限），扩展工具完整保留在管理员/Managed Agent 策略白名单供显式放开。

### 4.4 官方 Skills CLI -> MCP 编译重写与 SEP-2640 按需下发

`mcp-gateway` 已在 [skills_extension.go](../../../components/mcp-gateway/internal/gateway/skills_extension.go) 与 [libraries/mcp/mcpskills](../../../libraries/mcp/mcpskills/types.go) 实现 Streamable HTTP 下的 `io.modelcontextprotocol/skills` 扩展：

- **确定性 Skill CLI -> MCP 适配**：现有 [official-lark/v1.0.98/skills](../../../libraries/harness/systemskills/official-lark/v1.0.98/skills/lark-shared/SKILL.md) 原始 Markdown 中的示例包含 `lark-cli <service> +<verb> --as user` 与 `requires.bins: ["lark-cli"]`。`lark-mcp` 在服务端统一进行编译重写，并剔除 `lark-apps`：
  - 剥离 frontmatter 的 `requires.bins` 声明，清理 `--as bot`；
  - 在 Skill 头部注入确定性调用映射规则：`lark-cli <service> +<verb>` 对应 MCP Tool `lark_<service>_<verb>`，各 `--flag` 对应 JSON Schema 同名参数；无直接 tool 对应时先查 `lark_api_schema` 再调 `lark_api_call`。
- **SEP-2640 与 `lark_skill_read` 双通路**：通过 `mcp-gateway` 随 MCP 能力声明下发改写后的官方飞书 Skill 清单及 SHA-256 摘要，并保留只读 `lark_skill_read` 供不支持资源协议的客户端按需拉取。
- **`runtime` 与提示词瘦身**：[materialize.go](../../../libraries/harness/systemskills/materialize.go) 移除所有引导 Agent 在 Bash 执行 `lark-cli` 的指令；`systemskills.PrepareHomeWithLark` 不再向 Agent Home 预物化 551 个官方文件。

### 4.5 凭据隔离、脱敏与缺 Scope 结构化通知回流

- `mcp-gateway` 在每次向 `lark-mcp` 转发 `tools/list` / `tools/call` 时，通过内部签名请求上下文注入**单次请求有效**的 UAT、`provider`、`externalTenantId`、企业 App `AppUserScopes` 快照、共享群只读受众声明（`Shared` / `GroupChatID`）以及文件桥接短租约。
- `lark-mcp` 进程不持有 Refresh Token、App Secret、数据库连接或 S3/Sandbox 凭据，仅在当前 Goroutine 的 `context.Context` 内使用单次 UAT 并于请求返回后立即释放。
- 输出继续执行严格字符串替换脱敏，拦截任何令牌或内部地址回显。
- 当 `lark-mcp` 捕获到结构化 `errs.PermissionError` / `errs.AuthenticationError`（[executor.go](../../../components/lark-mcp/internal/executor/executor.go)）时，随 MCP 结果或内部回调返回结构化 `AuthorizationRequired` 元数据（缺失 scopes、原因码），由 `mcp-gateway` / `control-plane` 触发既有的个人连接授权恢复卡片与引导链接，使前端交互体验保持一致。

---

## 5. `mcp-gateway` 统一接入、按需启用与 OAuth 单一事实源

### 5.1 预配置资产注册、鉴权隔离与 SSRF 边界

- 参考 [marketplace_presets.go](../../../components/control-plane/internal/bootstrap/integrations/marketplace_presets.go)（`OfficialMCPID("lark")`）将 `lark` 注册为官方预配置资产（`Name: "lark"`、`DisplayName: "Lark"`、`Auth.Type: "enterprise_connector"`，`MCPArtifactKeys` 返回空切片避免要求手工填环境变量）。
- **内置鉴权类型保护与策略联动**：`enterprise_connector` 仅允许内置官方目录和预配置发布校验通过，普通用户新建或保存自定义 MCP 时由 `validateMCPContent` 明确拒绝（防伪造）。企业尚未在 `BuiltinMCPPolicy` 保存覆盖记录（`Revision == 0`）时，自动跟随企业连接器 Lark 开关（`ContentEnabled && LarkCLIEnabled`）决定是否启用。
- **受信任集群内上游配置**：在 `mcp-gateway` 中通过独立内部变量 `FUSION_MCP_LARK_URL` 指向集群内部 `fusion-lark-mcp` Service 地址 + `FUSION_MCP_GATEWAY_TOKEN` 校验，仅对 `Auth.Type == "enterprise_connector"` 生效。**严禁**为了访问内网 `lark-mcp` Service 而修改 `mcpendpoint.Policy` 或 [network.go](../../../components/mcp-gateway/internal/gateway/network.go) 放宽用户自定义远端 URL 的 loopback / 私网地址拦截。

### 5.2 全入口按需启用策略

| 入口 | 默认状态 | 启用/控制方式 | 特殊约束 |
| --- | --- | --- | --- |
| **Web Chat / Task** | 默认关闭（不注入） | 输入框能力选择器勾选，写入 `turn.MCPSelection` 并跨 Turn 继承（[selected_mcp.go](../../../components/control-plane/internal/bot/chat/selected_mcp.go)） | 勾选预检实时校验个人连接就绪状态，未授权引导至个人连接页 |
| **内置 Eino Assistant** | 默认关闭 | 改造 [worker.go](../../../components/control-plane/internal/bot/chat/worker.go) 为标准 MCP 消费方，按 `turn.MCPSelection` 与入口策略挂载 `lark-mcp` 工具 | 彻底移除 `cli_execute__v1`（`cli_execute.go`）及本地 CLI 依赖 |
| **Managed Agent** | 按 Agent 编排选择 | 在编辑页 MCP 步骤（[managed-agent-step-mcp.tsx](../../../components/console/web/src/components/fusion-agents/managed-agent-step-mcp.tsx)）勾选 `lark-mcp`，并在 `mcpBindings` 配置工具白名单 | 通过 [session_mcp.go](../../../components/control-plane/internal/agents/autopilot/session_mcp.go) 按运行主体实时解析授权，不沿用发布作者凭据 |
| **Automation 节点** | 按节点配置 | 对齐节点 MCP 绑定选择；历史冻结明确 `connectionId` 的发布版本保留显式绑定校验（[agents/lark_cli.go](../../../components/control-plane/internal/agents/lark_cli.go)） | 多连接场景只下发脱敏连接标识清单由模型/配置显式指定 |
| **飞书 Bot 私聊 / 共享群** | **按入口策略默认启用** | 飞书 IM 渠道发起的对话无需人工在网页勾选，控制面自动附加 `lark-mcp` 绑定 | 共享群强制签发 `Shared=true` 租约，沿用 [cliproxy/group.go](../../../libraries/im/plugins/lark/cliproxy/group.go) 原群只读围栏与 `user_info` 裁剪 |

### 5.3 `mcp-gateway` 适配 Lark OAuth v2 与单一事实源方案

**协议差异**：[mcp-gateway/internal/oauth/token.go](../../../components/mcp-gateway/internal/oauth/token.go) 默认遵循标准 RFC 6749 `application/x-www-form-urlencoded` 表单换票与标准元数据发现；而飞书 `/open-apis/authen/v2/oauth/token`（见 [lark.go](../../../components/control-plane/internal/connector/enterprise/lark.go) 与 [lark_refresh.go](../../../components/control-plane/internal/connector/enterprise/lark_refresh.go)）具有以下特异协议要求：
1. 请求体必须为 `application/json`，响应体通过业务 `code != 0` 判定失败而非仅看 HTTP 状态码；
2. 返回字段含 `tenant_key`、`refresh_token_expires_in` 与多种形态的 `scope`；
3. **一次性 Refresh Token 防重放**：飞书 RT 一旦被服务端消费即不可重用，必须依赖 `httptrace` 写入证据（`WroteHeaders` / `WroteRequest`）决定失败时进入退避还是标记需重授权，并由数据库 CAS 围栏协调跨副本刷新与撤权墓碑。

**两条演进路径对比**：

| 阶段/方案 | 授权事实源位置 | 实现方式 | 利弊结论 |
| --- | --- | --- | --- |
| **Phase 1（推荐近期落地）：OAuth 方言适配 + 复用 `enterprise_connector` 授权源** | `enterprise_connector` 持久化表（`ContentConnection`）为唯一事实源 | `mcp-gateway` 为受管 `lark-mcp` 接入控制面授权回调，实时复验并复用 `WithLarkCLICredential` 刷新后的 UAT 与撤权墓碑，随后将单次有效 UAT 透传给无状态 `lark-mcp` | **改造成本最低**，用户只在个人连接授权一次；知识库同步、Bot 卡片与 `lark-mcp` **共用同一份 RT 状态机**，彻底避免双份 RT 竞争失效 |
| **远期可选演进：OAuth 底座收敛至 `mcp-gateway`** | `mcp-gateway` 加密 PG 存储（支持 `lark_v2` OAuth 方言） | 在 `mcp-gateway/internal/oauth` 内实现完整飞书 `lark_v2` 方言与 `httptrace` 防重放，并将个人连接页面与企业连接器消费方统一代理到 `mcp-gateway` | 架构上所有第三方 OAuth 收口至单一组件，但需迁移存量加密连接与知识库同步/Bot 卡片依赖，适合作为独立后续里程碑 |

无论哪个阶段，必须坚持**同一用户在同一 Workspace 对同一飞书企业 App 只存在一套 OAuth 授权与 Refresh Token 状态机**。

---

## 6. `mcp-gateway` 与 `localconnector` 隧道联动协议

为了让本地开发机（Local Runner）不暴露公网即可使用所有经 `mcp-gateway` 托管的 MCP 与文件桥接，通过现有 `localconnector.Hub`（[hub.go](../../../components/control-plane/internal/localconnector/hub.go)）建立双向通道：

### 6.1 正向链路（本机 Agent → `mcp-gateway`）

1. `localconnector` daemon 在本机回环地址 `127.0.0.1:<ephemeral_port>` 启动本地 MCP 代理监听（每轮动态绑定短期本地鉴权 Token）。
2. 控制面为本地 Turn 下发原生运行时配置时，将 `MCPServers[].URL` 指向本机 `127.0.0.1` 代理端点（不把真实内网 `mcp-gateway` URL 或长期网关 Bearer 写入本机持久配置）。
3. 本机代理收到 Streamable HTTP `/mcp/{connectionId}` 请求后，通过既有认证 WebSocket 隧道封装转发至 `control-plane`，由控制面核验当前在线会话归属及租约未过期后，透传给集群内网 `mcp-gateway`。

### 6.2 反向链路（`control-plane File Bridge` → 本机工作区文件）

当 `lark-mcp` 执行本地工作区文件上传或下载回写时，凭本轮文件桥接短租约调用 `control-plane File Bridge`，由 `FileResolver` / `FileWriter` 路由至对应在线 `localconnector` 隧道，执行受 `workspace_jail` 约束的流式读写（对齐并扩展 [workspace_ops.go](../../../components/control-plane/internal/localconnector/workspace_ops.go)）。

### 6.3 隧道改造的三项硬约束

1. **分块流控防队头阻塞**：现有 `hub.go` 在单一 WebSocket 上跑 `wsjson` 单帧消息。扩展隧道协议增加 `stream_open` / `stream_chunk`（如 64 KiB 分块 + 窗口 ack）/ `stream_close` / `stream_cancel` 控制帧，确保 SSE 长流与最大 16 MiB 文件上传不会阻塞同连接的心跳和会话事件推送。
2. **主体与目录强绑定**：反向文件指令必须携带控制面核验的 `{userID, workspaceID, authorizedDirectoryID, turnID}`，daemon 侧仅在已授权目录白名单内通过 `workspace_jail` 解析。
3. **取消与超时联动**：任一端触发 Turn 取消或 `tools/call` 超时，立即发送 `stream_cancel` 终止对端 HTTP/文件读写句柄，且对存在外部副作用的飞书请求不自动重放。

---

## 7. 多源 `FileResolver` / `FileWriter` 抽象与防攻破安全模型

### 7.1 统一数据抽象（消除无谓 S3 中转与凭据隔离）

针对 MCP 协议本身缺乏原生大文件二进制流传输原语的限制，在 `control-plane` 内部 `File Bridge` 提供受控的 `FileResolver`（上传读取源）与 `FileWriter`（下载写入目标）流式接口。`lark-mcp` 本身**不持有 S3、E2B Sandbox 或 LocalConnector 凭据**，仅在文件工具调用期间凭本轮短期签名租约向 `File Bridge` 流式取数/写回：

```text
[lark-mcp 文件类工具调用] (模型只传相对路径或加密 file_id，不传大体积 base64 / URL)
        │  凭当前 Turn 内部短租约流式请求 File Bridge
        ▼
[control-plane File Bridge：FileResolver / FileWriter] (按租约绑定的执行上下文路由)
  ├─ SandboxProvider        ──▶ 云端开发机 / 活跃 E2B envd (e2bclient.ReadFileStream / WriteFile，零 S3 中转)
  ├─ LocalConnectorProvider ──▶ 本地开发机 WS 分块隧道 + workspace_jail (零 S3 中转)
  └─ S3Provider             ──▶ Managed Agent 产物 / 聊天上传附件 / 无活跃沙箱兜底 (复用平台 S3 / OSS)
```

### 7.2 防攻破的 6 条安全红线

1. **租约强绑定实时目标，禁止参数指定来源（防越权路径拼接）**
   - 严禁在 `file_id` 或工具参数中采用 `sandbox:<pod>:<path>` 这类可由模型拼接的明文前缀。
   - 实时工作区场景（云端 Sandbox 或本机）下，目标集群/Pod/设备与工作区根目录**完全由服务端签发的 MCP 与 File Bridge 租约唯一锁定**；模型仅能传入工作区相对路径，服务端忽略并拒绝任何跨环境切换指令。
2. **跨生命周期引用采用 AEAD 加密或高熵不透明 `file_id`（防 IDOR 与伪造）**
   - 针对 S3/OSS 产物、聊天附件及飞书下载暂存文件，签发 256-bit 高熵随机 ID（绑定加密元数据）或使用 32 字节密钥进行 AES-GCM 加密封装，内部载荷固定包含 `{backend, locator, subjectID, workspaceID, executionID, sha256, size, expiresAt}`。
   - 消费 `file_id` 时先验签解密并**逐字段强比对当前租约的 `subjectID`、`workspaceID`、`executionID` 与未过期时间戳**，任何跨用户/跨工作区/跨执行重放一律 403 拒绝。
3. **绝对禁止模型传入任意 URL（防 SSRF）**
   - 工具输入不接受 `http://` / `https://` / `file://` 等外部或内网 URL 作为文件内容来源，只接受当前工作区相对路径（实时环境）或平台签发的合法 `file_id`。
4. **路径沙箱与敏感文件拦截 + 外发人工确认（防 Prompt Injection 窃密）**
   - `SandboxProvider` 与 `LocalConnectorProvider` 统一基于根目录句柄（`os.OpenRoot` / `workspace_jail`）执行路径解析，拒绝 `..` 穿越、拒绝符号链接逃逸，并拦截 `.env`、私钥、`.git/credentials`、运行时租约/配置目录等敏感路径。
   - 向飞书外发文件（消息发文件、云盘上传）走现有 `confirm_each` / `smart_approval` 交互屏障，审批卡片须明示**真实文件名、字节大小与飞书目标（群/文件夹/文档）**，防范飞书恶意文档中的提示词注入静默外传工作区代码。
5. **流式硬配额与短生命周期清理（防 OOM 与滞留）**
   - 全链路强制流式传输与 `io.LimitReader` 硬上限：对齐现行 `cliproxy` 的 **16 MiB** 单文件体积上限，并限制单 Turn 并发/总传输字节数，严禁整包读入堆内存。
   - S3 暂存对象与元数据设置短 TTL（如 15 分钟），消费完成后立即删除；S3 前缀配 Bucket Lifecycle（如 24 小时）兜底回收孤儿对象。
6. **共享群只读围栏不破口**
   - 飞书共享群会话（`Shared=true`）继续在授权层与 `lark-mcp` 内嵌 `cliproxy` 层禁止任何写入与文件上传动作，防止发起人本地/沙箱或工作区内的私密文件被外发到共享群。

---

## 8. 分阶段实施路线与影响范围

| 阶段 | 核心交付 | 主要涉及组件 | 可独立验证的里程碑 |
| --- | --- | --- | --- |
| **Phase 1：独立 `lark-mcp` 服务 + 自适应平铺 Tools + 统一按需启用（无文件传输）** | 新建独立无状态 `components/lark-mcp`（Server Mode 进程内直调 `shortcuts`、复用 `cliproxy`、按 `applicationUserScopes` 自适应暴露结构化平铺 Tools 并叠加三道护栏）；在 Helm Chart 增加可选配置 `larkMcp.enabled`；接入 `mcp-gateway`（受信任集群内上游 + SEP-2640 Skills）；注册预配置 Marketplace 资产；Chat/Task/Managed Agent 按需勾选；内置 Eino 改为 MCP Client 走 `mcp-gateway → lark-mcp`；飞书 IM 默认启用并保持 `Shared=true` 围栏；Phase 1 复用 `enterprise_connector` 授权源。 | `components/lark-mcp`（新建）、`deploy/helm/fusion-harness`、`components/mcp-gateway`、`components/control-plane/internal/bootstrap/integrations`、`components/control-plane/internal/bot/chat`、`components/control-plane/internal/agents/autopilot` | 原生 ACP 进程在非飞书会话恢复跨 Turn 复用；Web/Managed Agent/Eino 可按需启用 `lark-mcp` 并通过独立 `lark-mcp` Pod 进程内直调结构化 Tools 与 SEP-2640 Skills；App Scope 增减时工具目录自适应变化。 |
| **Phase 2：`control-plane` 与 `runtime` 双镜像瘦身与旧入口清理** | 从 `Dockerfile` 的 `control-plane` 与 `runtime` 阶段同时移除 `fusion-lark-cli`；下线控制面 `cli_execute.go`、Runner 端 `systemskills.PrepareHomeWithLark` 551 文件默认物化及旧环境注入路径，改为 [mcp_execute.go](../../../components/control-plane/internal/bot/chat/mcp_execute.go)。 | `Dockerfile`、`libraries/harness/systemskills`、`components/agent-runner/internal/agentsession`、[mcp_execute.go](../../../components/control-plane/internal/bot/chat/mcp_execute.go) | `control-plane` 与 `runtime` 镜像均不再包含 `lark-cli`；全量 `runtime_tool_assembly_matrix_test.go`（`-race`）通过。 |
| **Phase 3：`localconnector` 隧道联动 `mcp-gateway`** | 扩展 `localconnector.Hub` 分块流控与取消帧；daemon 暴露 `127.0.0.1` 本地 MCP 代理；本地开发机经隧道调用内网 `mcp-gateway`（含 `lark-mcp` 与其他 Marketplace MCP）。 | `components/control-plane/internal/localconnector`、`components/agent-runner/internal/localconnector`、`components/control-plane/internal/bot/chat/local_native.go` | 本地开发机在不暴露 `mcp-gateway` 公网端口的前提下稳定调用 Streamable HTTP MCP，大响应流不阻塞心跳。 |
| **Phase 4：多源 `FileResolver` / `FileWriter` 闭环** | 在控制面实现受控 `File Bridge` 及 `SandboxProvider`（含 `e2bclient` / `sandbox-gateway` 流式读接口）、`LocalConnectorProvider`、`S3Provider`；`lark-mcp` 通过 `extension/fileio` 凭短租约流式对接，接入 AEAD 加密 `file_id`、16 MiB 流式限额、路径逃逸拦截与外发审批展示。 | `components/lark-mcp`、`components/control-plane`、`components/mcp-gateway`、`libraries/sandbox/e2bclient`、`components/sandbox-gateway` | 云端 Sandbox、本地开发机与 Managed Agent OSS 产物均可安全上传文件到飞书或安全下载附件，且越权/IDOR/路径穿越测试全拦截。 |

---

## 9. 验收标准与当前未验证边界

### 9.1 计划验收标准（实施阶段对照落地）

1. **镜像清理与进程复用**：`control-plane` 与 `runtime` 镜像内均不存在 `/usr/local/bin/lark-cli`，Runner Home 不再预写入 551 个飞书 Skill 文件；未勾选 `lark-mcp` 的普通原生会话在连续多轮对话中不再因飞书租约触发 `retireTurnRuntime`。
2. **独立无状态与进程内直调边界**：`lark-mcp` Pod 无数据库、无 PVC、无持久化密钥，仅在单次请求 Goroutine 内存中持有透传的 UAT，全程零 `os/exec` 子进程且可独立扩缩容与升级。
3. **自适应工具暴露与三道护栏**：企业 Lark App 开通或收回 Scope 后 `tools/list` 自适应同步；个人旧令牌缺 Scope 触发增量补授权；共享群只读过滤、永久剔除运维域、以及超 128 工具时默认核心层优先并支持扩展层按需勾选。
4. **全入口按需装配**：Web Chat、Task、Managed Agent、内置 Eino Assistant 仅在勾选/策略允许 `lark-mcp` 且个人连接就绪时下发该 MCP；飞书私聊自动启用，共享群强制只读围栏。
5. **单一 OAuth 事实源**：个人连接完成一次授权后即可在 Chat / Managed Agent / Automation 复用；撤权或停用后，已建立的 MCP 会话在下一次 `tools/list` / `tools/call` 实时被拒，且不出现双份 RT 竞态损坏授权。
6. **安全隔离验证**：跨用户/跨工作区/过期 `file_id` 全部返回 403；路径穿越、软链逃逸、`.env` 读取、任意 URL 传参、超 16 MiB 载荷与共享群写操作全部阻断。
7. **隧道可靠性**：`localconnector` 在 16 MiB 分块传输或长 SSE 流期间，心跳与会话状态事件延迟不受队头阻塞影响，Turn 取消后两端资源在有界时间内回收。

### 9.2 当前验证记录与未验证边界声明

- **已验证通过**：
  - `make verify-heavy` 全量四路重型门禁通过（`gate-tests`、`reachability`、`go-verify` 全 10 个 Go 模块 `golangci-lint` / `go test -race ./...` / `go build ./...`、`web-verify`）；
  - `git hook run pre-push -- --force`（含 `formal-sync`、`ratchet-budget`、`package-cohesion`、`runtime-tools`、`go-lint-fast`、`web-check-fast` 等）与 `python3 scripts/context-kg/scripts/context_kg_lint.py context-kg` 通过；
  - `python3 deploy/helm/test-chart.py`（68 tests OK）与 `gateway-sidecar-warmpool` TLA+/TLC 模型及变异体复验（`states=7`，`distinct=6`，`depth=6`，`mutants=2/2`）通过。
- **当前标记为未验证**：
  - `docs/verification/gateway-topology-blast-radius` 的 `run_lean.py` 本地 Lean 4 定理证明器引擎重跑（本机未安装 Lean 4 / `elan` 且 `mise` 仓库不含 `lean@4.36.0`；受保护 `.lean` 定理与 `fusion-gateway` 实现零改动，已通过 `check_formal_sync.py` 静态零 `sorry`/零自定义 `axiom` 检查与 `test-chart.py`）；
  - 真实飞书 / Lark 租户 OAuth v2 刷新、大文件上传下载及共享群端到端业务验收；
  - `localconnector` 回环代理在真实弱网长流与断开重连下的边界表现。
