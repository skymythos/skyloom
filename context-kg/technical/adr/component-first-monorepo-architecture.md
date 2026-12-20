---
type: Architecture Decision
title: Component-first Monorepo 与统一 Proto Contract
description: 定义 Component-first 单仓、依赖方向与统一 Proto 合同。
tags:
- architecture
- monorepo
- component
- protobuf
- grpc
status: stable
links:
- architecture-overview
- sandbox-provider-plugin-architecture
- sandbox-local-dag-runtime
- console-workspace-experience
- sandbox-gateway-task-routing
updated: 2026-11-21
evidence_count: 21
---

# Component-first Monorepo 与统一 Proto Contract

> 2026-08-23 更新：Terminal 不再透明代理 ttyd 私有协议。Console/xterm.js、Sandbox Gateway 授权 Relay 与 Sandbox-local PTY Broker 通过版本化 `fusion.terminal.v1` 协作；Control Plane 仍不持有 PTY，Provider 仍只负责 Sandbox 生命周期与网络事实，OpenSSH 只保留为开发机的标准 CLI 公钥通道。

## 2026-09-29 Runner 实现更新

Runner 已按同一能力归属方案继续收敛：Cobra 命令与 `bootstrap/{development,workflow}` 分离；项目目录/Git、IDE、托管执行和记忆各归其主；原生会话与 Memory 的本地调用改为 typed 接口。`execution/automation.Service` 拥有运行准入、恢复、取消、终态和关闭，`transport/automation` 只适配协议。两类执行继续共用既有 engine 与 journal。

过期 `cowork` 不再作为 Runner 模块、执行模式、合同包、环境变量或路由；共享合同迁入 `contracts/automation/v1`。旧持久 ID/冻结摘要/原生会话路径仅由显式升级读取处理。Control Plane 外部历史 API 和 SQL 不因此被无依据删除。原下文设计/审计表是阶段性历史，当前 Runner 归属、升级边界和证据以 [Runner 能力边界](agent-runner-module-boundaries.md) 为准。

## 决策

Fusion 是一个 Component-first Monorepo。代码所有权首先由运行责任与权威归属决定，再在 Component 内按领域 Module 组织 package。跨 Component 只能依赖显式版本化的 Contract，不能导入另一个 Component 的内部领域模型、Repository、Manager 或 Adapter。

本规范约束的是**划分逻辑和依赖方向**，不是固定目录白名单。下面列出的 Component、领域 Module 和 package 是当前实现与参考结构；后续可以新增、拆分、合并或改名，只要重新满足本页的归属判定、依赖规则和验证要求。

## 术语与层级

四个层级必须分别判断，不能互相代替：

| 层级 | 回答的问题 | 典型物理表达 | 不代表什么 |
| --- | --- | --- | --- |
| Component | 谁独立运行、部署、扩缩容、失败和发布，谁拥有运行时权威？ | `components/<name>/`、镜像或独立前端产物 | 不要求每个内部职责都是独立进程 |
| Go Module | 哪些代码需要独立依赖闭包、构建测试和版本边界？ | `go.mod`；根 `go.work` 只联合开发 | 不是领域分类目录，也不等于每个 package 一个 `go.mod` |
| 领域 Module | 哪组行为由一个小 Interface 隐藏复杂 Implementation，并具有单一业务职责？ | 一个或多个相邻 package | 不一定有 `go.mod`，也不要求与目录一一对应 |
| package | 哪些类型与函数需要共同编译、共同可见，并围绕一个内聚职责变化？ | Go package、TypeScript feature folder | 不是随意增加的架构层级，也不是文件分类桶 |

此外：

- Contract 是跨 Component 的版本化消息与行为约定，不是内部领域模型。
- Library 是无业务权威、可被多个 Component 独立消费的稳定实现，不是放置“公共代码”的默认位置。
- Adapter 是位于 seam 上的具体实现；Port/Interface 由消费方语义拥有，组合根负责装配。
- `deploy/` 是跨 Component 的环境装配层，不属于某个 Go Module；Provider 专属资产可以在部署树中按所有者归组。

## 划分判定规范

### 1. 何时建立或拆分 Component

先判断运行边界，而不是先看代码量或名词数量。出现以下一组独立责任时，才应建立或拆分 Component：

- 需要独立部署、升级、回滚、扩缩容或故障隔离。
- 拥有不同的数据或运行状态权威，不能由另一个进程直接修改内部状态。
- 具有不同的安全信任区、凭据、网络暴露面或资源隔离要求。
- 具有独立生命周期、SLO、容量模型或技术栈。
- 通过稳定 Contract 交互比共享内存模型更自然。

如果代码必须同版本发布、同进程失败、共享同一权威和事务，并且拆分后只会产生透传 RPC，则保持在同一 Component 内。代码行数大、团队人数多或目录不好看本身不是拆 Component 的理由。

### 2. 何时建立 Go Module

可部署 Go Component 通常拥有独立 `go.mod`，以证明依赖闭包和独立构建；但 Component 与 Go Module 不是绝对一一对应。新增 Go Module 必须至少满足一项实际需求：

- 需要在 `GOWORK=off` 下独立 build/test，且依赖集合或发布节奏与父级明显不同。
- 需要通过 Go `internal` 可见性和 module dependency 阻止不合法引用。
- 是可独立版本化、无业务权威的 Library 或生成 Contract SDK。
- 是与现有 Component 不同的可部署进程，并且共享父 Module 会掩盖反向依赖。

仅为了把目录“分得更细”、减少单个 `go.mod` 文件大小或给每个领域名建立边界，不新增 Go Module。领域职责拆分优先使用同一 Component 内的 package 与 `internal`。

### 3. 如何划分领域 Module 与 package

Component 内先按领域能力和权威划分，再按实现需要细分 package：

- 一个领域 Module 应具有单一职责、明确 Interface、稳定不变量和自己的测试表面；删除它后，其复杂度会重新散落到多个调用方，而不是直接消失。
- package 应围绕共同变化原因组织。频繁一起修改、共享同一不变量的代码放在一起；生命周期、依赖方向或变化原因不同的代码拆开。
- 顶层优先使用领域词，例如 `task`、`knowledge`、`workflow`、`runtime`；技术词只作为领域内部实现层，例如 `transport/grpc`、`repository/postgres`。
- `internal/` 承载 Component 私有 Implementation 和内部 seam；其他 Component 不得导入。
- `cmd/<binary>` 只做配置解析、依赖装配和进程生命周期，不承载可复用业务规则。
- Sandbox 使用 `components/sandbox/<name>` 下的独立 Go module 表达不同实现，其它领域可用 `adapter/<name>` 表达可替换 Adapter；具体实现与测试由所属 module/package 拥有，私有 lowering 放在该实现自己的 `internal`，不能用 type alias 转发壳隐藏真实所有权，也不能把一个具体 Adapter 当作公共工具包。
- 公开 package 的 Interface 应尽量小。若调用方必须了解内部 DTO、持久化结构、传输细节和执行顺序，说明 Module 太浅，应重新收口 seam。

package 数量不设上限，也不维护固定允许清单。新增 package 必须能说明它的所有者、职责、Interface、依赖方向和测试表面；无法回答时先留在现有 package，而不是创建 `utils`、`common`、`models`、`base`、`misc` 等模糊目录。

### 4. 何时提升 Contract 或 Library

跨 Component 复用不是直接移动到公共目录：

1. 只共享消息与跨进程行为时，提升到 `contracts/`，由 Proto 等 IDL 生成 SDK；各 Component 保留自己的领域模型并在 Adapter 映射。
2. 共享实现只有一个真实消费者时，保留在消费者 Component；不要为假想复用提前建立 Library。
3. 至少两个独立 Component 需要相同语义，且实现无业务权威、无反向依赖、可独立测试和版本化时，才提升到 `libraries/`。
4. 若两个消费者使用的词相同但不变量不同，分别保留各自模型，通过 Contract 转换，不能用巨型共享 struct 消除差异。

Library 必须通过删除测试：删除后，稳定且相同的复杂逻辑会在多个 Component 重复出现；若删除后只是少量字段或一层转发，则不值得成为 Library。

### 5. 新增代码的决策顺序

每个新能力按以下顺序落位：

1. 确认业务或运行状态的权威所有者。
2. 判断是否需要新的独立运行/部署生命周期；需要才新增 Component。
3. 判断是否需要独立依赖与构建闭包；需要才新增 Go Module。
4. 在所有者 Component 内选择现有领域 Module；职责或不变量独立时才新增领域 Module/package。
5. 为跨领域调用定义消费方 Port，由组合根装配 Adapter。
6. 只有跨进程消息进入 Contract；只有满足多消费者和无业务权威条件的实现进入 Library。
7. 补齐依赖门禁、`GOWORK=off` 验证、Interface 回归和必要的运行证据。

## 2026-09-23 Sandbox Go Module 归属（2026-11-18 更新）

`components/sandbox/agent-sandbox` 为当前唯一同仓内置 Kubernetes Sandbox Go module；控制面不导入外部云厂商 SDK。2026-09 曾短暂同仓合入的进程外插件 `components/sandbox/cubesandbox` 与 `components/sandbox/opensandbox` 已随 [Managed Agents 与标准 E2B 沙箱架构](/technical/adr/managed-agents-e2b-architecture.md) 退役删除，并由 `scripts/check-provider-boundaries.py` 与 `scripts/check-component-boundaries.sh` 禁止重新引入；外部多集群云沙箱统一由控制面标准 E2B 客户端与连接池接入。

## 2026-09-22 IDE 宿主与 Pi ACP 的源码归属

IDE Runtime 与 Agent Adapter 的生命周期由 Agent Runner 管理。`agent-ide` 和 `pi-acp` 不再作为顶层 Component：

- `components/agent-runner/cmd/ide-host` 保留 `fusion-ide-host` 可执行入口；宿主实现在 `internal/ide`，复用 Runner 的 Go module。
- `components/agent-runner/extensions/fusion-workspace` 保存普通工作区扩展。原版 code-server 与扩展行为保持不变。
- `components/agent-runner/adapters/pi-acp` 保存 Pi ACP stdio 适配器，保留独立 Node package、lockfile、测试和 `fusion-pi-acp` 命令。不同语言的依赖闭包不要求新增顶层 Component。
- IDE 专属构建文件迁至 `components/agent-runner/Dockerfile.ide`；主镜像、本地 overlay 和 `go.work` 同步引用新路径。

本次只整理源码，不新增或拆分部署。镜像内 `/app/fusion-ide-host`、`/opt/fusion/pi-acp`、扩展安装位置、监听端口、进程启动与 HTTP/stdio 合同保持不变。

Task/Attempt IDE 的 SessionBinding、generation 与 worktree 校验，和个人项目 IDE 的 Owner、Conversation、项目目录校验，继续分别由原实现负责。本次不合并两套授权和状态模型。`internal/ide` 现在表示 code-server 宿主，不恢复退役的 IDE 专属 Proto/RPC；组件门禁继续阻止旧合同、旧顶层目录和构建路径回流。

## 当前与规划中的 Component 示例（非封闭清单）

以下名称用于说明规范如何落地，其中既有当前实现，也有已经确认但尚未落地的规划：

- `control-plane`：身份、Workspace、TaskSpec、Preflight、治理资源、Sandbox 选择和 Task 最终投影。
- `agent-runner`：Execution Generation、DAG、Stage、Attempt、Agent Session、Artifact、PTY 与 IDE Runtime 生命周期。
- `sandbox-provider-*`：根据冻结的 SandboxSpec 创建、观察、绑定和销毁隔离环境。
- `sandbox-gateway`：浏览器进入 Sandbox 私有 Runtime 服务的受控入口，负责签发后会话校验、Runtime 路由、HTTP/WebSocket 透明代理、Generation fencing 和连接回收；IDE 是首个能力，不是组件边界。
- `console`：Fusion 治理界面和受控嵌入的 VS Code Web 工作台。
- `capability-materializer`、`mcp-proxy`：没有独立业务权威的运行辅助 Component。

当前已经落地的可部署 Go Component 使用独立 `go.mod`，仓库根 `go.work` 只服务本地联合开发。这个结构可以随真实运行边界演进，不要求未来能力机械套入以上名称。

## 当前参考结构（非白名单）

```text
components/
  control-plane/
  agent-runner/
    cmd/ide-host/
    internal/ide/
    extensions/fusion-workspace/
    adapters/pi-acp/
    Dockerfile.ide
  sandbox-gateway/
  sandbox/providers/{agent-sandbox,kubernetes,reference}/
  console/
  helpers/{capability-materializer,mcp-proxy}/
contracts/
  proto/fusion/{controlplane,runner,sandbox}/v1/
  gen/{go,typescript}/
libraries/
  capability-bundle/
```

Control Plane 当前使用 `iam`、`workspace`、`task`、`workflow`、`capability`、`sourcecontrol`、`enterprisecontent`、`knowledge`、`memory`、`llm`、`toolchain`、`observability` 与 `sandboxcontrol` 等垂直领域 Module。这些是现状示例，可以根据新的权威和不变量继续演进。Agent Runner 的外部深模块是 `execution.Runner`，其 Supervisor、DAG、Stage、Artifact、Runtime、OpenCode Driver 和 Git WorkDir 都是实现细节。

## 权威与依赖方向

Control Plane 是 Task 身份、归属、TaskSpec、冻结策略、Sandbox 选择和 Task 级最终投影的权威。Runner 是 DAG、Stage、Attempt、Agent Session、Artifact 和执行事件序列的权威。Control Plane 不直接写 Runner 内部 Stage 状态；Runner 不重新解析 Workspace 策略、浮动 Flow、Skill 或 Toolchain。Knowledge 是例外：Runner 只持有短期 Access Policy，通过 Fusion Recall API 实时读取最新 `ready` 内容；每次调用都由 Control Plane 重验 Scope 与 Grant。

Sandbox Provider 只理解 SandboxSpec、BootstrapPlan、SecretLeaseRef、NetworkIntent、RuntimeArtifact、RunnerAccess 和环境生命周期。Provider 不理解 Flow、Stage、Prompt、Skill Marketplace、Knowledge、Attempt 或 Artifact 业务语义。Agent Sandbox 与外部 Provider 都必须通过同一 Contract 与 conformance suite；历史直接 Pod 仅保留内部恢复/排空兼容。

组件内部跨领域调用所需 Port 由消费方定义，并使用消费方语义的最小 Interface。组合根负责把实现方 Adapter 接到消费方 Port；领域 Module 不暴露万能 Manager，也不依赖传输层。

## 统一 Contract 与传输

Protocol Buffers 是跨 Component 消息与 RPC 的唯一 IDL。当前所有协议均为尚未正式对外冻结的 V1 草案，可以破坏性收敛；仓库已删除先于正式 V1 存在的 Sandbox V2 实验实现和不参与生成的 OpenRPC 镜像。只有明确宣布 V1 对外冻结后，才建立历史兼容基线并在后续不兼容演进时创建 V2。

服务间使用原生 gRPC/HTTP/2，允许 unary、client stream、server stream 与 bidirectional stream：

```text
Control Plane <-> Runner
Control Plane <-> Sandbox Provider
```

Console 的普通治理请求使用从相同 Proto 生成的 Connect unary，Task 治理事件使用 Connect server stream。Proto DTO 只存在于传输 Adapter；每个 Component 将其转换为自己的内部领域模型，不共享巨型 Task、Snapshot 或 Stage Go struct。

## Agent Session UI 与 IDE

Agent Session Chat 不由 Fusion Console 消费完整 Agent Session Event 后重新渲染。Sandbox 内 VS Code Web 工作台及 Claude/Codex Extension Webview 拥有 Chat 交互界面，Fusion Console 只受控嵌入 IDE：

```text
Console iframe -> Sandbox Gateway -> Sandbox VS Code Web -> Extension Webview
```

Sandbox Gateway 是独立 Component。Control Plane 负责授权并签发绑定 User、Workspace、Task、Runtime Generation 的短期访问 Grant；解析路由时先由 Task 找到持久化 Sandbox Handle，再向创建该 Sandbox 的 Provider 查询实时 Runner Access。对于与 Gateway 同集群的 Agent Sandbox，Sandbox 是 singleton Pod-backed workload，Provider 默认读取当前 `status.podIPs[]` 并返回 Pod IP + Runner port，不为每个动态 Sandbox 创建 Service，也不把 IP 称为 FQDN；Pod 重建导致的地址变化由每次连接重新解析和 `runtimeGeneration` fencing 处理。Service DNS 只用于明确启用 Service 的 Provider 模式或兼容回退。Provider 不理解 code-server、ttyd 等 Runner 子进程。Gateway 负责验证 Grant、代理静态资源和 Upgrade、隔离 Cookie/Origin/CSP/路径并在 Generation 变化或 Runtime 回收时关闭连接；Agent Runner 负责把 `agent` 与 `terminal` 请求映射到其管理的具体子进程。Sandbox 地址、Runner Token 和 Provider Token 不得暴露给浏览器。单一 Gateway Origin 使用 `/sandboxes/{workspaceId}/{taskId}/agent/*` 代理 code-server 与 Agent Extension 工作界面，使用 `/sandboxes/{workspaceId}/{taskId}/terminal/*` 代理独立 ttyd/tmux 终端；随机 Grant ID 只用于防重放和审计，不参与 Sandbox 路由。共享访问 Contract 应表达 Sandbox Web Access 能力，不再以 IDE 作为整个协议边界。

Runner 管理 VS Code Web 作为 Runtime 子进程，只负责 Start、Ready、Endpoint、Reconcile 和 Stop，不理解 Extension Chat 私有协议。如果产品需要 IDE 外独立 Terminal，才提供专用 Terminal WebSocket；默认优先使用 VS Code Integrated Terminal。WebSocket 不作为 Fusion 通用业务总线。

## 迁移规则

迁移按 Contract-first 增量进行：

1. 建立 `go.work`、Proto V1、生成链与组件依赖门禁。
2. 提取 Agent Runner Component，消除 Control Plane 对 `demo.CreateRequest`、`dagrun.Snapshot` 等 Runner 内部模型的依赖。
3. 将 Agent Sandbox、Kubernetes 与外部 Provider 的生命周期收敛到唯一 Sandbox V1 Contract；只有确有独立部署价值的 Provider 才建立独立进程。
4. 按领域 Module 重组 Control Plane，将中央 RPC Handler 下沉为领域传输 Adapter。
5. 将 Console 迁移到生成的 Connect Client。
6. 实现 Sandbox Gateway 与 Runner IDE Runtime Adapter；继续删除旧 JSON-RPC、旧共享模型和迁移桥。

每个阶段必须保持主分支可构建、可测试、可部署。Compatibility Adapter 只能依赖新实现，必须声明删除条件；新实现不得反向依赖旧 package。内部 Go import path 没有对外兼容承诺，但已有数据库数据、持久化 Task/Flow/Snapshot、部署参数、Secret 名称和 Helm values 必须显式迁移或提供兼容窗口。

## 质量门禁

- 每个 `go.mod` 独立执行 build、test 和 race test，根 `go.work` 执行联合验证。
- Proto 执行 format、lint、生成漂移和 Contract/conformance tests；V1 冻结前不对旧草案启用 breaking-change 阻断。
- CI 禁止跨 Component 源码 import、Contract 反向依赖 Component，以及手写生成 DTO。
- Console 执行类型、测试、生产构建和真实浏览器验证。
- Runner、Sandbox Provider 与 Sandbox Gateway 分别执行黑盒验证；静态 Contract 通过不能替代真实 Runtime、代理和浏览器证据。
- 边界脚本只强制依赖方向、禁止模式和已经成立的迁移删除条件，不维护“只能存在这些 package”的允许清单。
- 新增 Component、Go Module、Contract 或 Library 时，必须在 ADR/Context-KG 记录判定依据；新增普通内部 package 不要求逐项审批，但必须遵守所有权与依赖方向。

## 当前物理实现

- `components/control-plane`、`components/agent-runner`、`components/sandbox-gateway`、`components/sandbox/agent-sandbox`、`components/helpers`、`components/lark-cli`、`components/mcp-gateway`、`libraries` 与 `contracts` 分别拥有独立 `go.mod`；根 `go.work` 只联合这些 Module（含 `third_party/acp-go-sdk`），各自以 `GOWORK=off` 验证独立闭包。
- Control Plane 组合根、RPC/WebSocket、Task orchestration、IAM、Workflow、LLM、Toolchain、Knowledge、Memory、Connector 与 Sandbox control 均位于 `components/control-plane`。Control Plane 不再导入 Runner 源码；Runner V1 gRPC Client 通过消费方拥有的 Port 接入。
- Control Plane 内部以 `task/contract` 作为 Task application 的唯一模型与 Port 权威；`orchestration.Manager` 直接实现这些窄 Port，并由显式 `Application` 组合根装配 Task、Event、Runtime、Restore、Observability、Stage 与 IDE 能力。`orchestration` 只保留冻结创建记录和 Runner Port 等实现模型，不再维护第二套 Task/Stage/Snapshot 投影，也不通过 `any` 或运行时 type assertion 猜测能力。
- Agent Runner 的组合根、Execution Supervisor、DAG、Runtime、Driver、WorkDir、Contract Adapter 与 gRPC Transport 均位于 `components/agent-runner`。Agent Runner 生产代码不再依赖根实现 package、Control Plane planner 或 LLM Gateway。
- Sandbox Gateway 已作为独立 Module 和 Deployment 落地：Control Plane 签发密封的 User/Workspace/Task/Runtime Generation Grant，Gateway 以 HttpOnly Cookie 完成一次性交换并按连接重新解析路由；HTTP 与 WebSocket 透明代理均在 Generation 变化时失败关闭。Runner 管理固定版本的 `code-server` 子进程并透明代理其根路径与绝对静态资源。当前实现仍使用 `/ide/{workspaceId}/{taskId}/`、`ide/v1` 和根路径 Cookie，Agent Sandbox Adapter 仍设置 `spec.service: true` 并只消费 `status.serviceFQDN`；尚未迁移到已确定的 `/sandboxes/{workspaceId}/{taskId}/{agent|terminal}/*` 双入口和 `status.podIPs[]` 直连模型，且一个 Gateway Origin 的浏览器 Cookie 同时只绑定一个访问 Grant；这些属于待实施差距。Claude/Codex Extension 与 ttyd/tmux 的安装、Base Path 和 WebSocket 兼容性仍需分别实测，不能由代理黑盒测试替代。
- Kubernetes 新建环境统一由 `components/sandbox/agent-sandbox` 提供；历史直接 Pod 实现、恢复包装器、`legacypod` 及进程外 `cubesandbox`/`opensandbox` 插件已删除。Agent Sandbox 私有的 `SandboxSpec -> PodTemplate/Secret/NetworkPolicy` lowering 位于仅 Agent Sandbox module 可见的 `components/sandbox/agent-sandbox/internal/kubeworkload`。`contracts/provider/v1/protocol.go` 保留 `ProtocolVersion = "fusion.provider/v1"` 作为目录与 Handle 协议版本常量；外部云沙箱统一通过标准 E2B 协议（`libraries/e2bclient` + `components/control-plane/internal/sandbox/e2bpool`）接入。
- `libraries` 只承载经过论证的无业务权威实现：Capability Bundle、LLM Pricing、Sandbox Lifecycle 与 Telemetry；边界门禁禁止 Library 反向依赖任何可部署 Component。
- LightRAG 是唯一 Knowledge 解析、Embedding、索引与 Recall 数据面。`components/control-plane/internal/knowledge` 保存 Organization Runtime、Owner、Scope、Grant、Recall Evidence 与 LightRAG Adapter；Project 仅作为 `components/control-plane/internal/project` 的 Workspace 元数据存在。
- Console 已归入 `components/console/web`，辅助二进制归入 `components/helpers`。Docker、Makefile、pnpm workspace 与 GitHub Actions 使用新路径和多 Module 依赖缓存。

## 当前协议状态

- Runner 只服务 Runner V1 原生 gRPC 与 `/healthz`；Runner 专用 JSON-RPC、WebSocket 和 HTTP Runtime Archive 已删除。Direct 与 Provider Relay RunnerAccess 均使用原生 gRPC，Relay Route ID 通过 `x-fusion-runner-route-id` metadata 传递。
- 浏览器治理流已迁入 Control Plane OpenAPI + `httpapi` HTTP/SSE 契约；Console Connect Client 与 JSON-RPC compatibility adapter 已清理。
- Control Plane 组合根直接装配 Sandbox 内置 `agent-sandbox` Provider 与标准 E2B 池，边界门禁禁止其他包或组件反向导入具体沙箱实现或厂商 SDK。

## 证据

- `go.work`
- `components/control-plane/go.mod`
- `components/control-plane/internal/bootstrap/application/main.go`
- `components/control-plane/internal/bot/task/orchestration/manager.go`
- `components/control-plane/internal/bot/task/contract/ports.go`
- `components/control-plane/internal/bot/task/orchestration/application.go`
- `components/control-plane/internal/execution/runner/client/grpc_client.go`
- `components/control-plane/internal/knowledge/lightrag.go`
- `components/control-plane/internal/project/service.go`
- `components/agent-runner/go.mod`
- `components/agent-runner/cmd/runner-controller/main.go`
- `components/agent-runner/internal/execution/supervisor/manager.go`
- `components/agent-runner/internal/transport/grpc/server.go`
- `components/sandbox/agent-sandbox/go.mod`
- `components/sandbox/agent-sandbox/adapter.go`
- `components/sandbox/agent-sandbox/internal/kubeworkload/workload.go`
- `libraries/sandbox-lifecycle/runtime.go`
- `contracts/proto/fusion/runner/v1/runner.proto`
- `contracts/provider/v1/protocol.go`
- `scripts/check-component-boundaries.sh`

## 相关页面

- [Fusion 系统架构与技术决策地图](/technical/architecture-overview.md)
- [Sandbox Provider 进程隔离与同仓治理](/technical/adr/sandbox-provider-plugin-architecture.md)
- [Sandbox 内 DAG 与 Stage 运行时](/technical/adr/sandbox-local-dag-runtime.md)
- [Fusion 桌面工作台体验](/technical/adr/console-workspace-experience.md)
- [Sandbox Gateway Task 路由与 Pod IP 代理](/technical/adr/sandbox-gateway-task-routing.md)

## 2026-09-23 Workspace Agent 接受与执行准备边界

- 会话幂等查询显式携带 ConversationType，未指定或非法类型在 I/O 前拒绝；AgentSession 查询 Runner，Assistant/AgentCowork 保持控制面存储。已有会话仍以持久绑定与调用者归属校验为准，不使用 context.Value 保存存储路由。
- Application 消费独立的 LocalPermissionResponder，由组合根显式注入。仓储装饰器不改变权限回复目标；原有 owner、活动 Turn、待处理请求和选项校验继续在发送之前执行。
- LocalRequestPreparer 独立拥有身份、模型、个人记忆、Workspace 动作模式与会话 transport 依赖。Workspace 策略由 PostgreSQL 读取，续轮历史直接由 Runner 读取；它不持有 Worker 或接受 Turn 的混合仓储。
- LocalConversationRepository 在构造时固定 transport 与 Prepare，必需能力缺失即拒绝构造；不再创建可变 Prepare 再由 Worker 回填。Worker 保留执行生命周期与 LocalCapabilities，准备请求不要求先构造 Worker。
- 该调整不改变 HTTP/Runner 会话 wire、数据库 schema、会话幂等冲突、动作模式上限或模型选择策略。消费方小接口用于隔离实际可替换能力，不要求为每个实现建立镜像接口。

实现证据：`internal/workspaceagent/local_request_preparer.go`、`local_conversations.go`、`development_session.go`、`explicit_route_test.go` 与 `cmd/control-plane/main.go`。本轮结果见[架构复审实施进展](https://github.com/SkyMythos-ai/fusion-harness/blob/c5523d7af640fe1f535fe8de3e3da1e5583b05e2/context-kg/tasks/2026-09-23-post-monorepo-layering-review.md#实施进展)。
