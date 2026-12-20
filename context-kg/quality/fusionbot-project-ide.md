---
type: Verification Report
title: FusionBot 项目 IDE 与页面预览验证
description: 原版 code-server、标准扩展、权限代理和四档浏览器工作区的验证证据及部署边界。
tags: [fusionbot, code-server, preview, testing]
status: stable
updated: 2026-09-29
---

# FusionBot 项目 IDE 与历史页面预览验证

本页保留此前 IDE 与独立域页面预览的历史验证证据；当前页面预览合同见[Fusion Bot 路径预览 ADR](/technical/adr/fusionbot-path-preview.md)，IDE 与文件协作决策见[项目 IDE ADR](/technical/adr/fusionbot-project-ide.md)。本页的独立子域、cookie 票据和泛域名部署描述不代表当前预览路线。

## 自动化检查

- Console 全量 158 个测试文件、1,294 项测试通过；TypeScript、production build、共享原语合同通过。覆盖按需打开、标签切换保持 iframe、隐藏面板与页面停止目录和磁盘轮询并恢复、旧草稿、引用去重、跨会话隔离、热跳转失败手动重试、外窗事件与关闭、路由离开保护。
- 当时 `go test -race ./components/control-plane/internal/projectide ./components/agent-runner/internal/command/sandbox` 通过。包含 owner/generation、权威目录、私有握手、命令和事件、端口白名单、预览授权兑换/撤销、代理头隔离、进程回收、启动与关闭竞争、Transport 复用、实例容量、用户配置保留及预览活动。此为历史执行命令；Runner 的项目 IDE 实现现位于 `internal/ide/project`，启动装配位于 `internal/bootstrap/development`，当前回归需按现行包运行。
- Control Plane 主程序编译测试、相关 Go vet 通过；扩展 Node 合同 8 项通过。扩展测试验证显式引用、所有文档的脏状态保护、scope/路径边界和轮询清理。
- Helm 23 项检查通过，包含预览域默认关闭、显式环境变量及泛域名规则；组件边界、HTTP 迁移矩阵检查通过。
- Context-KG 基础检查与 diff 空白检查通过；ADR 索引原有遗漏警告不归入本次已修复范围。

## 真实浏览器与进程

使用独立容器中的固定原版 code-server 4.121.0，挂载本次编译的 Runner 测试二进制及标准 Fusion 扩展。通过真实 Control Plane projectide.Service 的 HTTP/WebSocket 代理打开编辑器。浏览器加载 production build 的真实 ProjectIDEWorkspace 与导航保护组件。

已实测：

- 首次打开代码启动真实工作台，Management 和 Extension Host WebSocket 可用；标准扩展完成私有握手，原生 AI 面板默认关闭，未修改 workbench 源码。
- 外部引用热定位 `hello.ts` 第 2–3 行；显式“引用选区”返回内容及行号一次；新窗口独立加载原生工作台。
- 代码、资料往返保留同一 iframe DOM；Radix Tabs 键盘方向键切换和焦点可用。离开会话弹出代码保存确认，取消后仍在原会话。
- 登记已运行的 5173 端口，经随机独立子域的一次性票据跳转，真实页面 HTTP 和 WebSocket 均可用。
- 390、768、1024、1440px 四档分别检查代码、资料、预览：文档无横向溢出，顶部操作及端口输入可达；截图保存在本地忽略目录。生产样式实测选中页签 `display:flex`、字重 600、底边 2px，确认不是仅有 DOM 类名。

本地截图与日志在 `.handoff/project-ide-browser/`，不提交。可复跑进程入口为 `TestProjectIDEBrowserFixture`，只有显式设置 `FUSION_TEST_IDE_LISTEN` 才运行，必须使用隔离容器并仅将端口发布到 loopback。测试创建临时项目和示例预览，不读取用户项目。

## 证据边界和已知限制

- 浏览器夹具使用固定测试 Principal、授权与目录 resolver，资料文件列表为空；因此不是完整登录态、真实数据库或已部署 Console 的端到端验收。页面布局证据覆盖本次真实工作区组件，未据此宣称整站响应式均完成。
- 首轮真实进程测试使用固定基础镜像加本次二进制与扩展挂载；后续 OrbStack 发布使用已验证基础层构建干净提交增量镜像，不代表重新验证全部上游工具链下载。
- 未完成容量压测、输入延迟/内存基线、全部语言服务器和扩展兼容矩阵、真实项目 HMR、终端/Git 操作专项验收。页面预览的 WebSocket 成功不等于所有框架 HMR 已验收。
- 原版固定镜像有上游 `vsda` 资源 404 及扩展 Worker 提示，已验证链路仍可用；不声称浏览器控制台零错误。
- 手机工作区操作可达，但原生完整 IDE 仍保留桌面资源树布局，窄屏深入编辑需要折叠原生侧栏或另开窗口；未修改上游自适应行为。
- 预览 iframe 在同会话隐藏时保留，以避免丢失页面表单状态；仍可能运行 HMR/脚本，可通过“撤销当前预览”关闭展示，后台开发服务继续运行。不能把隐藏等同 CPU/连接资源释放。
- 预览不转发应用 Cookie/Authorization，也剥离应用 Set-Cookie；本期适合页面与开发服务展示，需要 Cookie 登录态的应用预览尚不支持。
- 当时验证的独立域预览授权为控制面进程内存状态，30 分钟到期；重启后重新登记。独立域 DNS/TLS 与缺失配置时禁用均属历史路线，不是当前路径预览部署要求。

## 2026-09-20 OrbStack 发布

- 功能提交 `627109aa`、开发镜像扩展打包修复 `cbc6725a`、只读文件系统修复 `388b774a` 已合入并推送 `main`。运行镜像来源为 `388b774a9541d6a6934ea64a07a46a58496f0b59` 的干净工作树。
- 最终 `make verify` 通过，包含 159 个前端文件／1,296 项测试、TypeScript、production build、Go 与部署检查；两个 IDE host 的针对性 race/vet 通过。
- 真实只读 Sandbox 首次验收暴露 code-server 写扩展索引失败；已将镜像扩展作为种子，原子复制到实例可写目录。回归覆盖只读源、用户扩展保留、非法符号链接、种子缺失与失败时不启动进程；实际 Pod 的 code-server 与原生 PTY 输入输出检查通过。
- 控制面和网关完成滚动更新，均为 Ready、0 重启；`/healthz`、`/readyz` 分别 5 次通过。线上 516 个静态文件 SHA-256 与构建一致，另验证动态 runtime-config；4 个 PVC 的 UID 和 PV 绑定不变。
- Agent Sandbox runtime、NetworkPolicy 允许／拒绝、Web Runtime 三项真实集群 smoke 均通过。
- 通过真实登录后的管理 API，以 revision CAS 将个人环境镜像目录从 97 更新为 98；确认无活动任务后执行维护 plan→stop→apply→start。原个人环境和 PVC 保留，新 Pod 使用最终镜像并恢复 Ready，0 重启。
- 控制面镜像：`localhost:5000/fusion-control-plane@sha256:ad7d60bdc7b00bf7eefd6e19e8ac921c7d97787fb6174219dc6a3c112637a996`。
- 个人环境镜像：`localhost:5000/fusion-development-environment@sha256:977d77adb212dad6ff29ac5245812d4630e450923e0a5e57f54a81dd5c1e9392`。
- 本地入口为 `http://fusion.localhost`，独立预览路由为 `*.preview.fusion.localhost`。当前预览为 HTTP；HTTPS Console 内嵌预览仍需配置受信任泛域名证书，不能把本地 HTTP 验收视为生产 TLS 验收。

认证业务验收边界：真实登录和管理 API 操作成功，但当前可用账号仅有 `assistant_chat`，项目 IDE 按合同返回 `403 forbidden`。平台自有会话与个人运行时的现有会话绑定无交集，没有可用的 `agent_session` 验收数据。本次没有发送 Agent 工作或伪造绑定，因此部署后的登录态项目 status/open、编辑器 WebSocket 及预览正向 HTTP/WebSocket 尚未验收；此前隔离夹具证据仍单独保留。独立预览路由的未知授权访问会返回拒绝页面，不落入 Console 路由。

本地发布日志与验证收据保存在忽略目录 `.handoff/project-ide-orbstack-release/`。发布沿用现有非 Helm 资源，不迁移数据库或资源所有权。

## 2026-09-20 自动连接增量发布

- 源码 `3d8cb8159b2148f3eab9324bf3a9100b977b7549` 已推送 main。文件区默认代码页，在可见、前台且状态可用时自动连接一次；失败手动重试，资料／产物显式链接和旧草稿保护保留。
- 干净工作树 `make verify` 通过：159 个前端文件、1,301 项测试，以及类型、构建和仓库发布检查。生产组件 + 模拟 API 的 390/768/1024/1440px 视口已验证自动连接、无横向溢出和资料往返保留未保存文本；此项不是登录态真实后端 E2E。
- 控制面镜像：`localhost:5000/fusion-control-plane@sha256:12b59b3182554b1e857386f9f3406ead026a9b9a32c2cabd7fdde4786317fb03`。按原有资源执行带 UID/resourceVersion 前置条件的更新，Ready、0 重启；健康检查 10 次通过，线上 516 个静态资源哈希匹配，另校验动态 runtime-config。
- 真实只读 Pod 的 code-server 和原生 PTY 输入输出 smoke 通过。个人开发环境未换镜像或重启，Pod UID 不变；Sandbox Gateway 配置与 4 个 PVC 的 UID/PV 绑定不变。
- 日志和发布收据位于本地忽略目录 `.handoff/project-ide-autoconnect-release/`；此前登录态业务验收和 HTTP 预览边界保持不变。

## 2026-09-29 多根 Workspace 回归

- 真实 `open` Handler 的回归先因返回 `folder` 参数失败，修复后验证 `workspace` 参数与 Launcher 文件一致、项目 scope/cwd 不变、Cargo.toml 所在仓库被单独列为根。覆盖空项目、隐藏目录、符号链接容器/条目、用户 JSONC/settings 原样保留。
- 扩展 18 项 Node 合同通过，覆盖自动增删排序、用户额外根与重命名保留、读取失败、异步 folder 回执、慢回执跨定时周期恢复、dispose 清理、项目相对状态路径和选区 scope。
- `go test -race ./internal/ide/project ./internal/workdir/project` 与 IDE 包 `go vet` 通过。固定 code-server 4.121.0 的真实启动、HTTP 代理及 workspace/payload 加载集成通过；原夹具依赖 code-server 懒创建扩展目录，现显式创建种子，避免时序偶发失败。
- 隔离容器中运行 rust-analyzer 1.89.0 工具链组件的真实 LSP 对照：只传项目根得到 health=error、Failed to discover workspace、空符号列表；传生成文件中的项目根和仓库根得到 health=ok，并通过 workspace/symbol 找到 `answer()`。测试工程采用与用户相同的 `project/repositories/pole-client-rust/Cargo.toml` 层级，无 linkedProjects 设置。此为发现及符号索引验证，不代表用户实际仓库的全部工具链、宏和依赖均已通过。
- `make verify` 通过，含 190 个 Console 测试文件／1,575 项测试、TypeScript、production build、Go vet/test/build、协议和组件边界检查。首跑被本地存量空 `internal/channel/lark/migrations` 目录阻断；确认无文件后仅移除空目录，未修改领域实现，复跑通过。构建保留原有 sourcemap/canvas 提示，不声称日志无警告。
- 真实浏览器通过 Runner 代理完成私有握手、仓库自动新增/删除、仓库文件热定位及选区回传；选区为 `scope=repositories`、`path=pole-client-rust/src/lib.rs`。显式关闭测试 workspace 自动保存后，删除另一仓库仍保留编辑器未保存标记及 `dirty=true`，磁盘未写入新文本，workspace 的自动保存/字号设置保留。已捕获 1024/1440/1920px 原生工作台截图；不据此宣称已部署 Console 登录态或用户实际项目 E2E 通过。夹具的 Service Worker/扩展市场网络仍有原有错误，不声称浏览器无错误。
- 完成全仓门禁后，工作区出现其他任务的 Memory/部署配置改动；本次未修改或撤销这些内容。上述全仓通过证据对应门禁执行时的工作树，不覆盖随后出现的并行变更。
- 证据位于本地忽略的 `output/playwright/project-workspace/`，包含 Go、Node、全仓门禁、code-server 及 Rust LSP 日志。后续按用户要求仅合入本地 main；不推送或部署，不修改既有个人开发环境或 PVC。
