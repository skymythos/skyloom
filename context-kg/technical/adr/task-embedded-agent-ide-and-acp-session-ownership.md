---
type: Architecture Decision
title: Task 内嵌 Agent IDE 与 ACP 会话所有权
description: 记录 Task ACP 会话所有权、安全边界及已替代的内嵌 Webview 历史方案。
tags:
- architecture
- acp
- code-server
- console
- sandbox
- session
status: stable
links:
- acp-stage-agent-runtime-and-runner-state
- console-workspace-experience
- sandbox-local-dag-runtime
- sandbox-provider-plugin-architecture
updated: 2026-09-30
evidence_count: 138
---

# Task 内嵌 Agent IDE 与 ACP 会话所有权

> 2026-08-31 更新：Task Detail 的 Codex 式 Review 允许在 `Workspace` Tab 中嵌入无预装 Extension 的标准 code-server 文件工作面。它只服务当前 `(runtimeGeneration, stageId, attempt)` 的文件查看、编辑与 Terminal，不承载 Agent Chat、不附着或创建 Provider Session；左侧 ACP Timeline 仍是唯一会话权威。Console 先取得 observe Lease，只有 Running Stage 才自动申请 control；终态 Attempt 保持只读观察。关闭 Review 只关闭浏览器工作面，不转移 Session owner 或销毁 Sandbox。

> 2026-08-28 更新：仓库已彻底移除第三方和内部 Bootstrap VSIX、制品清单、下载器、离线安装器、CI 缓存以及官方 Webview/Workbench 专属补丁。Task Agent Chat 只使用 ACP 原生时间线或受管原生终端；Development Environment 继续提供无预装 Extension 的标准 code-server 编辑器。下文关于官方 Extension、Webview 控制桥和离线制品的内容仅是历史设计证据，不再代表当前实现。

> 2026-08-23 更新：Codex 原生 Terminal 不再通过 ttyd 启动。Runner PTY Broker 按冻结的 `(runtimeGeneration, stageId, attempt, nativeSessionId)` 解析同一 `codex resume --remote` 目标，并使用与 Task Terminal、Development Environment Terminal 相同的 xterm.js/WS 帧协议；关闭浏览器只解绑连接，不转移 ACP Session owner。下文的 ttyd 表述仅是历史实现证据。

> 2026-08-18 更新：本文以 code-server 官方 Webview 作为 Task Agent Chat 主界面的产品决策已被新方向取代。Task 主展示面改为 Fusion ACP 原生时间线，Runner `execution.db` 中的版本化 provider-neutral Session Event 是历史权威，Control Plane 负责回放与续订，Sandbox Gateway 不消费事件。Console 已移除旧 `AgentIDEPane`、实验开关和用户可达的 Runtime Agent iframe；旧 `/runtimes/:taskId/agent` 深链只重定向到 Task ACP Session。本文关于同一原生 Session owner、Attempt 隔离、控制租约和 Codex 原生终端接入的安全约束继续有效。

## 状态

当前权威实现是 ACP 时间线、受管原生终端、Runner Binding 与 Session Gateway；官方 Webview 控制桥和终态 Extension 查看已移除。IDE Host 只保留无预装 Extension 的普通 code-server 文件编辑/终端能力，可作为 Review 的独立文件工作面，但不承担 Agent Chat 或 Provider Session attach。Task Pod 不增加常驻 IDE sidecar，外部 Provider Relay 仍未实现。

本文记录的历史设计曾把 Task 详情左侧自建 Agent Session Timeline 替换为 Sandbox 内 code-server；该主展示面选择已被上方 2026-08-18 更新取代。右侧执行进度、Stage 队列、Artifact、Trace 与治理操作继续由 Fusion Console 拥有，浏览器仍不得直接连接 Sandbox。

## POC 结论与当前差距

`code-test` 已验证两项不可拆分的产品合同：红框 iframe 必须由官方 Codex/Claude Webview 全屏占据；数据面必须让自动执行端创建并持续管理 root session，官方 Extension 只附着到同一原生会话。Codex Webview 在该绑定会话和 Attempt worktree 内具备原生读写能力，Claude 仍使用只读 observer；二者都不得创建第二个未受管 root session。`session-binding.json` 负责把 Attempt、provider、原生 session ID、当前 turn 与 ownership 交给一个很薄的 VS Code 路由扩展；打开 UI 本身不发送 initial prompt。

POC 的 Codex 根会话由共享 `codex app-server` 的 `thread/start + turn/start` 创建，官方 Extension 通过 stdio-to-Unix-WebSocket shim 连接同一个 app-server。Claude 根会话由一个原生 stream-json 进程拥有，observer gateway 向官方 Extension 广播输出，只接受 interrupt 与 side question 等受控输入。官方 Webview 和 code-server Workbench 使用版本、SHA-256 与唯一锚点固定的 fail-closed 补丁。

POC 的 code-server 不是独立 Compose Service，也不是嵌入 Python/Go 进程的库。Compose 只启动一个 `workspace` 容器；容器内 `start-workspace.sh` 作为 PID 1，先后启动独立的 `codex app-server` 子进程和 `code-server` Node.js 子进程，然后等待 code-server 退出。code-server 还会管理 Extension Host 等子进程。因此“同容器”不等于“同进程”。

Fusion 现在由 Runner 启动逐 Attempt 的 `codex-acp` 或 `claude-agent-acp`，执行 `initialize → authenticate(gateway) → session/new → session/prompt`，并把 ACP update 投影为平台 Event。Kubernetes Task Pod 只有 `runner` 业务容器：Runner 持有原生 Agent、owner/observer socket、Binding 权威，同时通过同进程内的 Go IDE Host 按 `(runtimeGeneration, stageId, attempt)` 懒启动 code-server。Control Plane 只拥有 Attempt Lease、单控制者仲裁、加密 Grant 签发与私网 route resolver；独立 `sandbox-gateway` 是浏览器 IDE HTTP/WebSocket 的唯一数据面。

对当前镜像内固定 adapter 的源码核验得到两个重要事实：

- `codex-acp@1.2.0` 的 ACP `sessionId` 就是 Codex 原生 `thread.id`，但 adapter 默认私有启动一个 stdio `codex app-server`。可用 `CODEX_PATH` 指向 shim，让 adapter 与官方 Extension 都连接 Runner 预先启动的共享 app-server，无需维护 adapter fork。
- `claude-agent-acp`（0.63.0 起，0.84.0 仍保持）为 SDK query 预先生成原生 UUID，并通过 `options.sessionId` 固定原生会话，因此 ACP `sessionId` 与 Claude 原生 session ID 一致；但官方 Extension 不能再启动第二个 root query 抢占同一会话，仍需要 POC 形态的 observer gateway/wrapper。

实现因此没有把 ACP `sessionId` 当作 iframe 凭据，也不允许官方 Extension 自行恢复并拥有第二个 root 进程；Sandbox 内的 `Agent Session Gateway` 由 Runner 统一管理。

## 决策

### 页面边界

Task Workbench 保持稳定两栏：

- 左栏无条件挂载 `SessionTimeline`，只消费 Control Plane 回放/续订的版本化 ACP Event；它不 iframe code-server，也不经 Sandbox Gateway 读取 transcript。query、构建变量或旧 Runtime 深链均不能恢复 `AgentIDEPane`。
- Runner 继续按序持久化每个 ACP message chunk；Console 展示投影按 Session、角色、文本类型和可选 `messageId` 聚合同一连续文本段。Tool、计划、状态、错误、非文本内容或消息 ID 变化必须中断聚合，协议事件粒度不能直接变成一词一行的消息卡片。
- 右栏继续展示 Fusion 治理投影，不让 Agent UI 负责 Task/Stage 生命周期。
- Stage 选择改变时解析该 Stage 最大 Attempt；窗口关闭、刷新或换设备后从 Runner `execution.db` 权威序列回放，不依赖浏览器内存，也不把 PTY 屏幕缓冲伪装成会话历史。
- 只有所选 Attempt 的持久化事件声明 `runtime=codex@...` 时显示“原始 TUI”Tab。首次切换时签发 Attempt-scoped `session-terminal` Grant，在 Task 左侧主工作区原位替换 ACP 时间线并接入同一 Runner-owned Codex app-server/thread；切回 ACP 时保持 iframe 挂载，不使用遮罩弹窗，也不覆盖右侧 Stage 状态。Claude 与缺少新 Binding 的历史 Attempt 不显示该 Tab。
- Runtime provisioning、断线、Stage 终态、Runtime 已回收和 restore 分别使用明确状态。ACP 历史始终只读可回放；Codex TUI 只在 Runtime 仍存续时可重新连接，不承诺恢复 PTY 的逐字节屏幕缓冲。

以下 code-server、官方 Webview 与控制桥章节只保留迁移前实现及历史安全约束，不再代表可达的 Task 产品界面；对应 VSIX、Bootstrap 和 Webview 补丁已于 2026-08-28 移除。Development Environment 的标准 code-server 不受影响。

### 官方 Webview 输入与控制时序（方案二）

运行中输入组件始终是官方 Codex/Claude Webview 自带的 composer、发送按钮与 Stop，不在 Console 外层重建 textarea 或操作栏。固定版本补丁继续把 follow-up、intervene 与 stop 意图通过 `fusion.agent-ide-control/v1` 送入有用户身份的治理链路，不在浏览器实现 Stage 状态机。除此之外，运行中的 Codex Extension 自身发出的 app-server 请求允许读写精确绑定的原生 thread 与 Attempt worktree；Gateway 以 Binding 做作用域校验，不把 `NativeSessionID` 暴露为浏览器凭据。Stage 终态后 Webview 控制请求由 Console 拒绝、Control Plane 再按权威 Stage 状态拒绝，Codex Gateway 只放行显式读取方法；Claude observer 一直不直达 root stdin。

键盘与按钮合同固定为：

- `Enter` 或点击官方发送按钮：提交 `followup`。当 Agent 忙时由 Runner 排队，在当前 turn 结束后发送到同一 root session；空闲时直接成为下一次 root prompt。
- `Cmd/Ctrl+Enter`：提交 `intervene`。Runner 先取消当前 turn，再把消息发送到同一 root session。
- `Shift+Enter`：只在官方 composer 内换行，不产生控制面请求。
- 官方 `Stop`：提交 `stop`，由 Runner command inbox 取消当前 turn。

本 ADR 中的 “BTW” 指上述 queued root follow-up，不是 `code-test` POC 的 ephemeral side thread/Claude side question。后者不修改 root，但会形成不同的会话语义，不属于本次产品合同。

浏览器跨域嵌套使官方 Webview 无法直接使用 Console 的 HttpOnly 登录态，因此 Console 保留一个不可见的认证消息适配器：它只校验 iframe `source + origin + schema`、调用 Control Plane RPC，并把 accepted/conflict/error 回执送回 Webview；外层不显示接管、介入、Stop 或 Attempt 切换按钮。业务权威仍按以下顺序流动：

Sandbox Gateway 的公开访问必须与 Console 同源。Control Plane 只代理 `/_auth`、`/_session` 与 `/sandboxes/*` 到独立 Gateway Service，仍由 Gateway 完成 Grant 交换、Cookie、路由解析和 Runner 代理；浏览器不能直接使用 NodePort 或另一 hostname。否则现代浏览器可能阻止 iframe 的第三方 Cookie，请求在到达 Runner/IDE Host 前返回 401，而 Console 只能表现为长时间等待 readiness。独立 `sandbox.fusion.localhost` 可用于健康诊断，但不是 Task Agent iframe 的产品入口。

```text
官方 Codex/Claude composer
  → code-server Workbench 可信 relay
  → Console 不可见认证桥
  → Control Plane：成员权限 + 最新 Attempt + Control Lease + 冲突仲裁
  → Runner ApplyCommand inbox
  → 当前 ACP Driver / 同一 root session
  → observer stream
  → 官方 Codex/Claude transcript
```

真实 code-server 4.121 Webview 还有一层不能省略的边界：官方 Extension 的 `active-frame` 启动脚本会把 `window.parent/window.top/frameElement` 隔离成当前 frame，官方 bundle 不能直接向 Workbench 发送消息。因此固定 SHA 的 code-server Webview wrapper 补丁在浏览器隐藏真实父窗口之前注入冻结的 `__fusionControlTransport`，只允许 `fusion.agent-ide-control/v1` request 离开 `active-frame`；外层 wrapper 再把请求送到 Workbench。返回方向只接受真实父窗口、固定 schema/type 的 response，再转发给 `active-frame`。补丁同时重算 wrapper module script 的 CSP SHA-256；code-server 文件 SHA、CSP 锚点或唯一插入点任一不匹配时启动失败关闭。

Workbench 不能假设官方 Extension 永远只有一个 Webview。Codex 会同时保留会话列表 Webview 和当前 thread Webview，Claude 也可能在重载时短暂并存旧 frame。readiness 选择已经加载的官方 frame，但 intent 接受任一经过 extension ID 校验的可见官方 frame；response 广播到全部匹配 frame，并由 Webview bridge 以 `requestId` 精确消费。这样 frame 切换不会吞掉 accepted/conflict 回执，也不会把一个请求误配给另一份草稿。

composer 获得焦点时自动申请 control，保持焦点期间每 10 秒心跳续约 30 秒 Lease；失焦后不显式占用，Lease 自然过期。若无人控制，提交无弹窗；若另一用户控制，用户仍可继续编辑本地草稿，只有提交时 Webview 才显示一次“继续操作”确认。确认后 Control Plane 在同一临界区原子降级旧控制者为 observer 并授予新控制者，再重放原 intent；取消时草稿不清空。只有 command inbox 接受后才清空官方 composer，避免乐观消息与 observer transcript 重复。

### Sandbox 拓扑

每个 Task 仍只有一个 Sandbox Pod、一个 `runner` 业务容器。`runner-controller` 是 PID 1，并在同一个 Go 进程内装配 IDE Host、Session Gateway、DAG Supervisor 与 Web Access；按 Attempt 懒启动和监督多个 code-server 子进程。Task Pod 使用以下私有卷：

- `/workspace/repository` 与 `/var/lib/fusion/<task>/worktrees`：代码与 Attempt worktree；
- `/var/run/fusion-agent`：Codex/Claude observer socket 和原子 Binding mirror；
- `/var/run/fusion-owner`：仅 Runner 内部使用的 owner socket；
- `/home/fusion` 与 Task 私有 runtime：code-server user-data、原生 Session 文件与工具缓存。

Runner 是执行、Session 与 IDE 子进程的唯一生命周期 owner。code-server 作为无预装 Extension 的标准编辑器子进程运行，Agent Session 由 ACP Driver、Session Gateway 和原生终端单独治理。Integrated Terminal 因此等价于 Task Sandbox 内的 Runner 用户权限；安全边界依赖每 Task Sandbox 隔离、非 root 用户、受控卷、短期凭据和 Gateway 授权，而不是依赖容器内 sidecar 隔离。Git Token 只进入 clone initContainer，LLM Key 只在受控 ACP authenticate 链路短暂出现。

SandboxSpec 新增显式 `InteractiveWorkspacePlan`，冻结 IDE image digest、固定 endpoint 名 `agent-ide`、端口、协议和兼容版本。Provider 只能暴露这个命名 Endpoint，不能把任意 Sandbox 端口转换成公网代理。

Provider 为 Task Pod 解析 Runner Control `8081` 与 Runner Web `8082` 两个内部 endpoint；Agent Sandbox 默认直接返回 Pod IP，不为每个 Task 创建 Service。NetworkPolicy 将入口拆成两条最小规则：Control Plane 只能访问 `8081`，Sandbox Gateway 只能访问 `8082`；浏览器永远不能直连 Pod IP 或 Provider route。

### VSIX 资源移除

仓库、CI、本地部署和镜像构建均不再维护、下载、缓存、安装或解包 VSIX。聚合镜像与独立 Agent IDE 镜像只创建空的受管 Extension 目录；复用旧基础镜像的 overlay 路径必须先删除其中已安装的 Extension，防止历史制品继续进入新镜像。

Agent Chat 不再依赖 code-server Extension、Bootstrap 路由或官方 Webview 补丁；对应功能由 ACP 时间线、Runner Session Gateway 和受管原生终端承担。Development Environment 的 code-server 只提供编辑器和终端，不隐式访问 Marketplace，也不通过构建参数恢复预装 Extension。

### Attempt IDE 实例与多人访问

IDE Host 使用唯一实例键 `(runtimeGeneration, stageId, attempt)`，不使用用户 ID 作为进程键。每个活跃 Attempt 拥有一个 code-server 子进程、独立 `--user-data-dir`、独立内部监听地址与对应 Attempt worktree；镜像内的只读 Extension bundle 可共享。不同 Attempt 不通过一个全局 code-server 的 `open folder` 切换，避免共享 Extension Host、Terminal、workspace state 和 Session Binding。

```text
runner container
└─ runner-controller (PID 1, control :8081, web :8082)
   ├─ in-process IDE host
   ├─ code-server [G1/stage-a/attempt-1] -> worktree A1 -> binding A1
   ├─ code-server [G1/stage-a/attempt-2] -> worktree A2 -> binding A2
   └─ code-server [G1/stage-b/attempt-1] -> worktree B1 -> binding B1
```

IDE Host 只有一个 Pod 内入口。它接收 Access Gateway 注入的已验证 Attempt route，从 Binding mirror 核对 generation、workdir 和 binding revision，在首个访问时启动实例，再将 HTTP/WebSocket 代理到其容器内部地址。内部端口不进入 Service 或 Sandbox 合同。当没有活跃连接且超过可配置 idle TTL 时回收实例；当达到资源上限时只 LRU 回收无连接实例，不驱逐活跃用户。

同一 Attempt 的多个已授权用户共享同一 code-server 进程、worktree、Attempt user-data 和 Agent observer。这是“共享 Sandbox 工作台”，不宣称为 CRDT 实时协同编辑；拥有 Task IDE 权限的用户对该 Attempt 都拥有同等文件和 Terminal 权限。真实浏览器验证还表明 stock code-server 会为不同浏览器连接建立各自的 remote Extension Host，因此“同一 Attempt 共享 Extension Host”不是可成立的不变量，也不应成为正确性的前提。Viewer 不能仅依靠 code-server UI 实现可靠只读，因此默认不获得 IDE Lease；若未来需要强只读访问，必须使用独立只读 snapshot/实例，不在共享进程中伪造视图权限。

用户身份不进入 code-server 进程键，而保留在 Control Plane 签发的短期 IDE Lease 中。同一 Attempt 可有多个 `observe` Lease，但同时最多一个 `control` Lease；控制权由 composer focus 自动申请和续约，不暴露显式获取、释放或接管按钮。Stop、root follow-up 和强制介入通过同源 Fusion intent endpoint 带回 Lease 身份，经 Control Plane 授权后进入 Runner command inbox；不依赖共享 Extension Host 推断是哪个浏览器用户发起。每个 intent 继续按发起用户审计。

### Agent Session Gateway

Runner 内新增 provider-neutral 的 Session Binding 与 provider-specific attach gateway。Binding 先写 `execution.db`，再原子物化到共享只读 mirror；JSON 文件只是 code-server Extension 的本地发现格式，不是状态权威。

Gateway 数据面统一使用 Go，并与 `runner-controller` 处于同一个主进程。`SessionGateway.Manager` 以 `(taskId, stageId, attempt, nativeSessionId)` 管理 Binding、owner channel、observer channel、UI intent、审计、背压和关闭顺序；Codex 与 Claude 只实现 provider-specific framing/过滤，不各自建立第二套状态权威。它直接调用当前 ACP Driver 的 active session，而不是绕过 Driver 重新实现一套执行调度。

进程内建议拆分为：

```text
internal/sessiongateway/manager.go       lifecycle + registry
internal/sessiongateway/binding.go       SQLite + atomic mirror
internal/sessiongateway/policy.go        root/BTW method policy
internal/sessiongateway/codex.go         app-server JSON-RPC proxy
internal/sessiongateway/claude.go        stream-json multiplexer
internal/sessiongateway/intent.go        UI intent -> command inbox
```

“进入 Runner 进程”不表示把所有依赖静态链接成一个二进制：ACP adapter 仍是固定版本 Node 子进程，Codex app-server/Claude CLI 仍是原生子进程，VS Code 路由扩展仍必须使用 TypeScript/JavaScript。Codex ACP 和 Claude SDK 都要求通过一个 executable 的 stdio 启动，因此镜像中保留同一 Go 代码构建的极薄 `fusion-agent-bridge`；它只做参数校验、握手和字节转发，无 Binding、策略、持久化或独立生命周期。若希望减少镜像文件，也可由 `runner-controller bridge <kind>` 子命令承担，但它仍会被启动为 helper 进程。

Runner 使用两类 Unix socket：owner socket 位于 Runner 私有卷，允许 ACP adapter helper 连接；provider socket 与 Binding mirror 位于独立卷，供 code-server Extension 使用。Codex provider socket 是受 Binding 约束的读写代理，Claude provider socket 是只读 observer；二者都不能取得 owner socket，也不能创建第二个未受管 root。慢客户端使用有界队列并被主动断开，不能反压 ACP owner 或模型进程；Gateway 不因此持久化完整 transcript。

Binding 最小字段为：

```text
taskId, stageId, attempt, runtimeGeneration, workDir
agentRuntime, acpSessionId, nativeSessionId
ownership=runner, turnStatus, bindingRevision, updatedAt
```

Native ID 不返回浏览器，也不作为鉴权凭据。IDE Host 和路由扩展都按 Attempt 实例键在 Binding registry 中选择记录，避免多 Stage/多 Attempt 并行时争用一个全局 `session-binding.json`。

Codex 路径：

1. Runner 为每个 Attempt 启动一个共享 `codex app-server --listen unix://...`。
2. `codex-acp` 使用 `CODEX_PATH=/opt/fusion/fusion-agent-bridge`；helper 收到 `app-server` 参数后，把 stdio 接入 Runner 的 Go owner socket。
3. 官方 Codex Extension 通过同一个 Go Gateway 的 provider/policy socket 访问 app-server。Gateway 是 JSON-RPC-aware proxy：按 Binding 过滤 `thread/list`，全局无目标请求只放行显式只读 allowlist；带 `threadId`、`conversationId` 或 `thread.id` 的读写请求必须精确命中 `NativeSessionID`，受支持的 `fs/getMetadata|readDirectory|readFile|writeFile` 请求必须解析到真实 Attempt `WorkDir` 内。绑定 `turn/start`、thread 元数据写入与工作目录文件写入可到达共享 app-server；未知文件方法、跨 thread、`thread/start|startAeon|fork|delete|archive|unarchive` 生命周期操作、全局配置写入、绝对路径越界和符号链接逃逸失败关闭。`thread/resume` 与 `getConversationSummary` 让官方 Custom Editor 恢复同一 transcript，跨 thread 或缺失 `conversationId` 的摘要请求仍失败关闭。官方 UI 的 feature enablement 写请求只返回合成 no-op 结果，不下发 owner。
4. ACP `session/new` 返回的 ID 直接写入 Binding；官方 Extension deep link 打开同一 thread，并由 Bootstrap 关闭空白 Sidebar 后把该 Custom Editor 最大化。由于模型凭据只属于 Runner 的冻结 ACP Gateway，provider app-server 对 `account/read` 合成无 Secret 的 `apiKey + requiresOpenaiAuth=false` 视图，避免官方 UI 误显示登录页；这不向 Extension 暴露真实 API Key，写权限只来自当前 Attempt Binding。

Claude 路径：

1. `claude-agent-acp` 继续拥有 SDK query；其 `CLAUDE_CODE_EXECUTABLE` 指向 `fusion-agent-bridge claude-owner`。
2. helper 把 SDK stdio 和经过白名单校验的 CLI 参数交给 Runner 的 Go Claude Hub；Runner 以固定真实 CLI 路径启动 Claude、持有 process group，并按 native session ID 复用同一个 stream-json multiplexer。
3. 官方 Claude Extension 的 process wrapper 使用 `fusion-agent-bridge claude-observer`，读取当前 Binding 后只连接 observer socket，不再启动第二个 root query。
4. Go Gateway 只把根输出广播给 observer；observer 输入全部忽略，Stop、follow-up、intervene 和未来 side-question 必须使用 Fusion intent endpoint，经 Control Plane 授权后进入 Runner command inbox，不能直接写入 ACP-owned stdin。

Stage Attempt 结束时只把 Binding 标记为 terminal、关闭执行 observer，并保留 Provider owner/observer 端点供最后 Session 只读查看。Task Runtime 回收或 Runner 主进程退出时才按顺序撤销终态 Binding、关闭 Provider observer、取消 owner、终止真实 Agent process group，再关闭 socket。Runner 重启后沿用现有 fence 语义：无法证明仍安全可控的活动原生 Session 进入失败，而不是让 code-server 残留连接悄悄恢复执行。

普通 root follow-up、强制介入和 Stop 继续优先落回 Runner command inbox，再由当前 ACP client 执行 `session/prompt`、steer 或 `session/cancel`，从而保留幂等、审计、Stage 状态和预算治理。Codex 官方 Webview 的原生 thread/worktree 读写是同一受管 Session 的交互补充，不得改变冻结 DAG、Stage Release、模型或 Sandbox 边界；无 thread 目标的全局写和新建 root thread继续拒绝。本切片不提供 side-thread BTW。

### 浏览器访问与反向代理

Console 先调用 `agentIDE.acquire`，Control Plane 校验用户、Workspace、Task、Stage、Attempt、Runtime 状态与 generation，创建短期 IDE Lease。Lease 显式包含 `userId + instanceKey + mode(observe|control) + expiresAt`，但只有具备 Task IDE 权限的 Workspace Member 可获得。Control Plane 将这些字段密封为一次性交换的加密 Grant，只返回 Sandbox Gateway 的 `/_auth#token=...` 启动地址；Fragment 不进入 HTTP 请求、代理日志或 Referer。

推荐路径：

```text
/runtime-ide/w/{workspace}/tasks/{task}/g/{runtimeGeneration}/stages/{stage}/attempts/{attempt}/...
```

Sandbox Gateway 在 `/_session` 一次性交换 Grant，并把同一加密值写入仅覆盖该 Attempt 路径的 `HttpOnly + Secure + SameSite=Strict` Cookie。不同 Attempt 的 Cookie Path 不同，因此一个浏览器可以同时保持同一 Workspace 的多个 Attempt；同一 Attempt 的不同用户各自持有独立浏览器 Cookie 和 Lease，但路由到同一个 code-server 实例。

每个普通 HTTP 请求与 WebSocket Upgrade 都由 Sandbox Gateway 携带 Grant identity 调用 Control Plane 私网 resolver。Control Plane 对 `leaseId + userId + workspace + task + generation + stage + attempt` 做全量相等校验，确认 live Provider route 后才返回 Runner Web `8082` 地址与 Task-scoped 内部 token。Sandbox Gateway 再注入可信 Attempt Header；Runner 内 IDE Host 复核内部 token、Workspace route、Binding generation/attempt 和解析符号链接后的 worktree，最后代理到 Attempt Unix socket 上的 code-server。Control Plane 不承载 code-server 字节流，Runner Control `8081` 也不提供 IDE 代理。

Gateway 的 `frame-ancestor` 接受以空格分隔的精确 HTTP(S) origin，逐项校验并去重后写入 CSP。生产只配置 Console 公网 origin；本地 Kind 同时允许 `fusion.localhost`、`127.0.0.1:30080` 与 `localhost:30080`。不允许通配符、带 userinfo/path/query/fragment 的来源。该配置是外层 Console origin 与 iframe 响应策略的显式合同，不能把容器内地址或默认端口当作浏览器 origin。

Sandbox Gateway 必须：

- 校验 Runtime Generation 和 Task route，路由变更立即失效旧连接；
- 丢弃浏览器传入的 `Authorization`、`Cookie`、route header 与 `X-Forwarded-*`，不把 Fusion Cookie 送入 Sandbox；
- 只接受准确 Origin，正确处理 Upgrade、Location、base path 和 code-server 静态资源；
- 不透传上游 `Set-Cookie`，为 iframe 返回受控 `frame-ancestors`，并保留下载/剪贴板所需的最小能力；
- 不得用小于官方 Extension 帧大小的代理 read limit 截断 code-server WebSocket；消息大小治理由经过验证的上游协议/基础设施边界承担。Gateway 仍周期性重新 resolve，generation 或 route 改变时主动关闭旧连接，日志不记录 prompt、模型 Header、native session ID 或文件正文。

code-server 可在 Pod 内使用 `--auth none`，前提是端口只对受控代理可达且代理是唯一身份边界；它不能沿用 POC 的 localhost 暴露假设直接进入生产。集成 Terminal 等价于获得 Task Sandbox 内用户权限，因此至少要求 Workspace Member 且具备 Task IDE 权限，Viewer 默认拒绝。

### 合同边界

跨组件合同只增加治理与路由信息，不增加完整 Chat 消息：

- Sandbox V1：`ResolveInteractiveAccess`，返回 `DIRECT | PROVIDER_RELAY`、内部 endpoint、route ID 与 runtime generation；Endpoint kind 固定为 `AGENT_IDE_HTTP`。
- Runner V1：增加只读 `GetSessionBinding` 或将精简 Binding projection 合入 Stage projection；只暴露 runtime/provider、stage/attempt、binding revision 与 attach readiness，不暴露 native ID。root prompt/stop 继续通过 `ApplyCommand`。
- Console RPC：`agentIDE.acquire` 按最新 Attempt 签发用户 observe Lease，Webview focus/submit 经不可见认证桥调用 `agentIDE.acquireControl`；`releaseControl` 仅保留为内部兼容能力，不对应前端按钮。实际 code-server HTTP/WS 使用普通反向代理，不把 VS Code 协议重新包装成 JSON-RPC 或 Proto。

Runner 的版本化 ACP update 是 Console transcript 权威：SQLite 负责持久化和单调序号，Control Plane 负责回放与续订；Console 只在确定性的展示投影中聚合连续文本 chunk，因此实时订阅与窗口重开回放产生相同消息边界。Task Console 不再提供 Feature Flag、query 或用户路由回退旧 `AgentIDEPane`，同一页面只有 ACP composer。

## 实现状态

| 能力 | 状态 | 证据边界 |
|---|---|---|
| ACP 原生时间线 | 已实现 | Runner `execution.db` 持久化版本化 provider-neutral Session Event，Control Plane 完整映射并从序号续订，Console 按 Stage 最大 Attempt 回放 |
| Attempt IDE Host | 已实现 | 一个 `(runtimeGeneration, stageId, attempt)` 对应一个受监督 code-server、独立 Unix socket/user-data 和 worktree；多人/刷新复用同一 code-server |
| Sandbox Direct Access | 已实现 | Agent Sandbox Pod 仅运行 Runner；Runner Web `8082` 暴露 Task-scoped IDE/Terminal 路由，Provider 解析 Pod route，镜像必须 digest-pinned |
| Runner SessionGateway | 已实现 | Go Manager 在 `runner-controller` 内拥有 Attempt Binding、原子 mirror、owner/observer socket、provider policy、有界请求和关闭顺序；owner socket 使用 Runner 私有卷 |
| Sandbox Gateway Access | 已实现 | Control Plane 短 Lease/单 control Lease、加密一次性 Grant 与私网 resolver；Gateway 持有 Attempt 路径 Cookie、header stripping、动态 Runner Web upstream、精确 frame ancestor 和 WebSocket generation fencing |
| 官方 Webview 控制桥 | 已移除 | Task Agent Chat 已切换到 ACP 时间线与受管原生终端，不再维护 Workbench/Webview relay |
| VSIX 制品链 | 已移除 | 仓库、CI、部署和镜像均不下载或预装 Extension；复用旧基础镜像时主动清空历史 Extension 目录 |
| Console | 已实现 | ACP 是默认主展示面；Codex Event 提供 Attempt-scoped 原始 TUI Tab，两种视图在同一左侧工作区原位切换，旧 Agent IDE 深链重定向到 Task，pending 不伪造 Session |
| Codex shared app-server attach | 已实现 | Runner 每 Attempt 启动一个原生 app-server；ACP 与官方 Extension 经无状态 bridge 连接 owner/provider socket，Webview 可读写精确绑定 thread 与 WorkDir，跨 thread、新 root、全局写和路径逃逸失败关闭，并保留列表过滤与无 Secret account 视图 |
| Codex 原生 Terminal Chat | 已实现 | 独立 `TerminalSocket` 永久拒绝 turn/filesystem/lifecycle mutation；Runner 按 Attempt 懒启动 ttyd + `codex resume --remote`，generation、runtime、Binding root 与 Unix socket 均失败关闭 |
| Claude Session Host/wrapper | 已实现 | Runner 启动唯一原生 Claude stream-json 进程；ACP bridge 持有 owner stream，Hub 缓存真实 initialize response 与有界 transcript 并向 observer 重放，官方 wrapper 的非 initialize 输入仍被忽略 |
| 终态最后 Session | 已实现 | Stage 终态保留 Provider 到 Runtime 回收；Console、Control Plane 与 Codex policy 三层拒绝写入，Claude 终态只重放有界 transcript |
| Provider Relay | 未实现 | 当前只覆盖内置 Sandbox Direct Access |

当前 ACP 集成中，受治理的 follow-up/intervene/stop 路径仍是官方 Webview intent → Console 不可见认证桥 → Control Plane 授权 → Runner V1 `ApplyCommand` → 当前 ACP Driver。IDE Host 不读取 Git 或 Connector 凭据，Binding/native ID 不返回浏览器。Codex Extension 同时是共享 app-server 的 Attempt-scoped 读写客户端，但不是第二个 root owner；Claude Extension 仍是受限 observer。

## 2026-08-15 本地真实 E2E

本地 Kind、GitLab 与真实 DeepSeek `deepseek-v4-flash` 完成四 Stage Bookworm 任务 `task-52e6005b12ca53dc`：需求分析 Stage 在浏览器中接受 BTW 与强制 intervene；完成后前端与后端 Stage 同时进入 running，Review 仅在两个生产 Stage 都完成后开始，并读取两份 producer artifact。最终 Review 修复分支合并和前后端契约偏差后，API 得到 22 pass、Web 得到 13 pass，API TypeScript 与 Web Vite build 全部通过。

任务 Pod 只有 Runner 容器。requirements、frontend 与 review 的 code-server 分别绑定独立 Attempt worktree/socket；requirements 与 frontend 实例同时存活，证明同一 Workspace 的不同 Attempt 不共享进程态。最终 Codex observer 修复由 revision 22 任务 `task-0eb968f489738647` 验证：红框只显示官方 Codex transcript 与工具过程，无登录页、Explorer、编辑器或状态栏；浏览器 BTW 和两次中断提示进入同一原生历史，需求完成后前后端同时 running，Review 等待双产物后启动并完成 4/4 Delivery。最终 Review 为 PASS：API 15/15、Web 13/13、TypeScript 与 Vite build 全绿，并修复 malformed DELETE id 导致 500 的小缺陷。此前 Claude 任务只证明了 Runner inbox/进程时序，官方 Webview 未显示 transcript，因此不计为 Claude UI 验收。多人共享同一 Attempt 的身份/单控制者语义由 `ideaccess` 回归覆盖；本次本地环境只有一个登录用户，不把单用户浏览器操作冒充双真实账号 E2E。

r10 对 Webview wrapper transport 的增量验收使用 Runner 镜像 `localhost:5000/fusion-control-plane@sha256:8141718887f094c8e12e3345ba1fb0a419ad56acf852e4c168db5b18a3b7e34f`，Control Plane/Gateway 基础镜像为 `sha256:d00b619035dc321d862c65926952bfd10460e7d644040587a38a0e474c9c4409`。Codex 打断任务 `task-b6f26f099065a285` 在官方 transcript 明确显示 `sleep 600` 正在运行后，通过 `Cmd+Enter` 提交 `CODEX_INTERRUPT_MARKER_R10_20260815`；同一 thread 随后确认 sleep 被终止、marker 原样写入产物，Task 1/1 Delivery 通过。Codex BTW 任务 `task-e20040cf114258a6` 在 `sleep 600` 运行期间通过普通 `Enter` 产生 durable inbox `ide-followup-*` 记录；sleep 以 exit 0 跑满 600 秒、没有 interrupt，之后同一 root session 才收到并原样确认 `CODEX_BTW_QUEUE_MARKER_R10_ACTIVE_20260815`。两条时序共同证明 `Enter=排队` 与 `Cmd/Ctrl+Enter=先取消再发送` 没有混用。

r11 修复了 Claude Flow 的模型选择缺陷：创建页仍不暴露额外 Model Profile 控件，但会读取 Flow 中显式 `agentRuntime` 与 Runtime Catalog，自动选择当前用户已配置、协议兼容的模型；Manifest 编译对显式 runtime 的未知值或协议不兼容直接失败。Control Plane r11 使用 `sha256:ede3bb580c94fb6f1a5cbdbfe78f249700e5bfb3b399f658e7da5303b4ba6a84`，Runner 继续使用已验收的 r10 digest。

Claude r11 任务 `task-bb6651505da28bd7` 冻结为 `runtimeId=claude`、`gatewayId=deepseek-anthropic`、`protocol=anthropic-messages`，并证明 Enter/Cmd+Enter intent 能到达 durable inbox、前台进程被打断后 root PID 与 native session ID 不变。但官方 Claude Extension 当时停在 subprocess initialize timeout/loading，截图没有可见 transcript，因此这条证据只计入 Runner 控制链，不计入官方 Webview UI 通过。

r12 修复 Claude observer 协议：SDK 会先向子进程 stdin 发送 `control_request.initialize` 并等待相同 `request_id` 的 `control_response`；旧 Hub 忽略 observer stdin，必然超时。新 Hub 从 owner 路径缓存真实 initialize response body，向 observer 重写 request ID，同时重放真实 system/init 与有界 transcript；observer 其余输入仍不能到达 native root。最终浏览器任务 `task-2722b119f23ecf52` 使用 Flow `official-webview-claude-e2e@1.0.1`、Runtime Profile revision 36 和 Runner digest `sha256:7c1c2096bbde414f4d4b5769a72a6637077a480d955fdf6df5b9d7c321ea4e3a`：官方 Claude Webview 可见初始 prompt、思考、工具调用和前台 `sleep 600`；普通 Enter 的 `CLAUDE_BTW_MARKER` 只在当前 turn 结束后进入下一轮并再次前台等待；Cmd+Enter 的 `CLAUDE_INTERRUPT_MARKER` 立即中断工具，同一 native Claude root 继续处理并逐字写入声明产物与 `result.md`，Task 1/1 完成。代码仓库只保留 Task ID、版本、可复现时序和测试结论；浏览器截图存放在仓库外，不作为 Git 二进制证据。

这次终态 Webview 访问还暴露了 Control Plane 竞态：terminal cleanup 在 Runtime 查询读取 `archived` 后可把 `route.runner` 清空，`snapshot()` 随后空指针。r13 在 route 锁内捕获 Runner；已回收时直接返回冻结快照，并以 `TestSnapshotReturnsFrozenViewWhenRunnerIsRetired` 覆盖。Linux ARM64 Control Plane digest 为 `sha256:5dd36db228ce981318ace2691bdef5ca876152266728f1ccdc619dce14f0a0a7`。

## 验收门槛

- 打开 iframe 不产生 root prompt、turn、文件修改或模型调用；同一 Stage/Attempt/native session ID 可被证明。
- Runner 发起 prompt 时官方 UI 实时显示；官方 `Enter`/发送按钮经 Runner command inbox 排队 root follow-up，`Cmd/Ctrl+Enter` 取消当前 turn 后发送同一 root session，`Shift+Enter` 只换行，官方 Stop 取消同一 turn。
- 两个并行 Stage 分别打开自己的 Attempt worktree 与 Binding，互不串会话。
- 同一 Task 的两个 Attempt 可同时保持 code-server/WebSocket 活跃，切换或回收其中一个不影响另一个。
- 两个用户打开同一 Attempt 时复用同一 code-server 实例、worktree 和 Agent observer，但允许 code-server 为各浏览器建立独立 Extension Host；用户保留独立 IDE Lease 与审计身份，同时只有 control Lease 持有者能提交 Stop/root intent。冲突不阻断草稿编辑，提交时只确认一次“继续操作”，确认后原子接管，取消后保留草稿。
- Codex Webview 可读写 Binding 指定 thread 和真实 Attempt worktree；跨 thread 读写、新建/复制/删除/归档 thread、全局配置写、绝对路径越界和 worktree 内符号链接逃逸均失败关闭。Claude observer 的任意 stdin 不得到达 root process。
- 页面刷新、WebSocket 重连、code-server Extension Host 重启不创建新 root session；Runtime Generation 改变后旧 Lease、HTTP 与 WS 都失败关闭。
- IDE 进程环境、代理 Header、URL、日志和 Binding 中无 LLM/Git/Connector Secret；Sandbox 端口从集群外不可达。
- 构建、CI 与部署不得访问 Extension Marketplace；新镜像的受管 code-server Extension 目录必须为空，overlay 不得继承旧制品。
- running Attempt 可查看和交互；Stage 终态后打开最大 Attempt 的最后 Session 并明确标记只读。终态不得取得 control Lease、提交 follow-up/intervene/stop、启动 Codex turn 或写入 Attempt worktree；Runtime 回收后进入不可用/恢复状态，不把历史 Task 记录误当在线 Session。

## 不采用的方案

- Console 自建 Codex/Claude transcript：重复私有协议，升级成本高，已违反嵌入 IDE 的产品边界。
- 浏览器直连 Pod/Service：绕过 Workspace RBAC、generation fencing、Provider Relay 与审计。
- 把 code-server 静态合入 Go 进程：Runner 统一监督数据面，但 code-server、Extension Host、ACP adapter 与 Agent CLI 仍保持独立子进程和可单独回收的 Attempt 生命周期。
- 一个 Task 只启动一个全局 code-server 并切换 folder：会让并行 Attempt 共享 Extension Host、Terminal、workspace state 和 Binding，一个用户的切换会改变其他用户的上下文。
- 默认每个用户启动一个 code-server：会重复 Extension Host 和 Agent observer，但仍共享同一 worktree，无法自动解决文件冲突。用户隔离应由独立 snapshot/runtime 表达，不以进程复制伪造。
- 用 Go 重写 `codex-acp` 或 `claude-agent-acp`：这会复制上游 adapter 对原生协议、模型选项、权限、工具事件和版本兼容的维护负担；Go Gateway 只整合 attach 数据面，不取代 ACP adapter。
- 让官方 Extension 创建或独占第二个 root session：会绕过 ACP、command inbox、Stage 状态与冻结模型治理；当前只允许它读写 Runner 已创建且由 Binding 精确限定的同一 Codex session。
- 沿用 `code-test` 的浏览器直连 Runtime 与 busy side-thread BTW：没有 Workspace 用户身份、短 Lease、单控制者和统一审计，而且 side thread 与当前产品要求的 root queued follow-up 语义不同。
- 直接使用单个全局 `session-binding.json`：并行 Stage 或多窗口会串绑；必须按 workdir/attempt 解析 registry。

## 证据

- POC：`/Users/mariexaos/projects/code-test/README.md`、`Dockerfile`、`compose.yaml`、`scripts/start-workspace.sh`、`scripts/codex_stdio_bridge.py`、`scripts/claude_session_gateway.py`、`scripts/claude_stdio_observer.py`、`bootstrap-extension/extension.js`、`bootstrap-extension/package.json`、`config/code-server-settings.json`、`scripts/patch-code-server-workbench.js`、`patches/workbench-official-ui.css`。
- Fusion Console/合同：`components/console/web/src/pages/task-detail-page.tsx`、`components/console/web/src/components/session-timeline.tsx`、`contracts/proto/fusion/runner/v1/runner.proto`、`contracts/proto/fusion/sandbox/v1/sandbox.proto`、`contracts/runner/v1/agent_runtime_catalog.go`。
- Fusion Runtime：`components/agent-runner/internal/driver/acp/client.go`、`components/agent-runner/internal/driver/acp/driver.go`、`components/agent-runner/internal/sessiongateway/manager.go`、`components/agent-runner/internal/sessiongateway/codex.go`、`components/agent-runner/internal/sessiongateway/claude.go`、`components/agent-runner/internal/agentbridge/bridge.go`、`components/agent-runner/internal/execution/runtime/acp.go`、`components/agent-runner/internal/webaccess/runtime.go`、`components/agent-runner/cmd/runner-controller/main.go`、`components/agent-runner/cmd/agent-bridge/main.go`、`components/agent-runner/internal/ide/host.go`、`components/agent-runner/internal/ide/code_server.go`、`components/sandbox/agent-sandbox/internal/kubeworkload/spec_translate.go`。
- Access/Console：`contracts/proto/fusion/ide/v1/ide.proto`、`contracts/ide/v1/session.go`、`components/control-plane/internal/ide/session.go`、`components/control-plane/internal/sandbox/access/ide/manager.go`、`components/control-plane/internal/transport/rpc/handler.go`、`components/sandbox-gateway/internal/gateway/gateway.go`、`components/sandbox-gateway/internal/gateway/websocket.go`。
- VSIX 移除证据：`.github/workflows/verify.yml`、根 `Dockerfile`、`components/agent-runner/Dockerfile.ide`、`deploy/images/Dockerfile.local-overlay`、`Makefile`。
- 验证：`components/agent-runner/internal/sessiongateway/codex_test.go`、`components/agent-runner/internal/sessiongateway/claude_test.go`、`components/agent-runner/internal/agentbridge/bridge_test.go`、`components/agent-runner/internal/driver/acp/driver_test.go`、`components/agent-runner/internal/workdir/git_worktree_test.go`、`components/agent-runner/internal/webaccess/runtime_test.go`、`components/agent-runner/internal/ide/host_test.go`、`components/control-plane/internal/sandbox/access/ide/manager_test.go`、`components/sandbox-gateway/internal/gateway/gateway_test.go`、`components/control-plane/internal/transport/rpc/agent_ide_test.go`、`components/console/web/src/components/agent-ide-pane.test.tsx`。最终 Kind E2E 使用本地 GitLab、DeepSeek v4 flash、Runner-only Pod 与真实 code-server，覆盖人工介入、并行开发、双产物 Review、Attempt 隔离和 Console iframe。
- 精确 adapter 核验：本机固定 Fusion 镜像内 `codex-acp@1.2.0/dist/index.js` 与 `claude-agent-acp@0.63.0/dist/acp-agent.js`。

## 相关页面

- [ACP Stage Agent Runtime 与 Runner 持久执行态](/technical/adr/acp-stage-agent-runtime-and-runner-state.md)
- [Fusion 桌面工作台体验](/technical/adr/console-workspace-experience.md)
- [Sandbox 内 DAG 与 Stage 运行时](/technical/adr/sandbox-local-dag-runtime.md)
- [Sandbox Provider 外部插件与 Contrib 架构](/technical/adr/sandbox-provider-plugin-architecture.md)
