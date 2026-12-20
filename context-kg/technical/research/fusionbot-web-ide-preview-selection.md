---
type: Technical Research
title: FusionBot 内置 Web IDE 与前端预览选型
description: 对照现有 IDE Host 和官方资料，推荐沿用 code-server，并补齐项目绑定、受控预览与独立生命周期。
tags: [fusionbot, ide, code-server, preview, development-environment]
status: draft
updated: 2026-09-29
sources:
  - id: code-server-guide
    resource: https://coder.com/docs/code-server/guide
    title: code-server 官方代理、认证与部署文档
  - id: code-server-faq
    resource: https://coder.com/docs/code-server/FAQ
    title: code-server 官方产品边界与扩展限制
  - id: openvscode-server
    resource: https://github.com/gitpod-io/openvscode-server
    title: OpenVSCode Server 官方仓库
  - id: microsoft-server
    resource: https://code.visualstudio.com/docs/remote/vscode-server
    title: 微软 VS Code Server 官方使用边界
  - id: current-launcher
    resource: /components/agent-runner/internal/ide/code_server.go
    title: 当前 code-server 启动器
  - id: current-host
    resource: /components/agent-runner/internal/ide/host.go
    title: 当前 Attempt IDE Host
  - id: current-image
    resource: /components/agent-runner/Dockerfile.ide
    title: 当前固定 IDE 镜像
---

# FusionBot 内置 Web IDE 与前端预览选型

## 推荐结论与范围

建议采用 **Coder code-server 作为 Web IDE，Fusion 继续负责身份、个人开发环境、项目与会话，预览走平台受控入口**。这是针对现有 Fusion 的选型建议，不表示已完成 FusionBot 集成、部署或稳定性实测。用户要求成熟度和稳定性优先；用户于 2026-09-20 确认按此方案实施，当前合同见[项目 IDE ADR](/technical/adr/fusionbot-project-ide.md)，实现和验证状态见[任务计划](/tasks/todo.md)。

内置 IDE 对查看代码、手动调整、终端、Git 与调试有明显价值。页面预览仍应是可以直接打开的独立入口，用户只看效果时不必先进入整个编辑器。code-server 是浏览器中的 VS Code OSS 衍生产品，不等于微软官方 VS Code 全部扩展与服务。

## 商业交付许可复核（2026-09-20）

上一轮推荐已提示扩展限制，但未把主项目许可、整包义务与商业交付资格分别论证。经用户提醒，本次将结论收窄为：**code-server 主项目许可允许商业使用，仍是技术首选；最终交付镜像与预装扩展尚未完成许可审计，不能据此宣称整包零风险或已具备商业交付资格。**

| 层次 | 当前一手证据 | Fusion 的处理 |
| --- | --- | --- |
| code-server 本体 | [v4.121.0 LICENSE](https://github.com/coder/code-server/blob/v4.121.0/LICENSE)与[v4.137.0 LICENSE](https://github.com/coder/code-server/blob/v4.137.0/LICENSE)均为 MIT，明确允许使用、修改、分发和销售，要求在副本或重要部分中保留版权与许可声明 | 本体没有非商业或强制公开 Fusion 源码的条款；保留声明，不把结论扩展到所有依赖 |
| 完整 Coder 平台 | 不同仓库 [coder/coder 根 LICENSE](https://github.com/coder/coder/blob/main/LICENSE)为 AGPLv3，商业版/特定目录还需按其具体许可另审 | 不将 code-server 的 MIT 结论套给 Coder；AGPL 本身允许商业使用，但存在相应源码义务，是否涉及组合交付须单独判断 |
| 微软 Marketplace 与扩展 | [code-server FAQ](https://coder.com/docs/code-server/FAQ#why-cant-code-server-use-microsofts-extension-marketplace)明确其不能使用微软扩展市场，手动安装 VSIX 只是技术方式 | 不绕过市场限制；每个扩展及其附带二进制独立核对商用和再分发条件，不能把 Open VSX 上架等同全量商用授权 |
| 名称与图标 | [微软品牌规范](https://code.visualstudio.com/brand)对名称、图标及暗示背书有独立限制 | 产品使用 Fusion IDE/Web IDE 名称；说明采用 Code OSS/code-server 技术时遵守规范，不把它包装成微软官方产品 |
| 打包依赖 | [固定版 ThirdPartyNotices](https://github.com/coder/code-server/blob/v4.121.0/ThirdPartyNotices.txt)包含 VS Code 声明，但该文件仍出现旧版本标记，不能当成整个当前镜像的完整清单 | 最终按实际 digest 生成组件清单，核对 OS 包、Node、Code OSS、内置/预装扩展及其依赖，随包保留必需声明，满足实际适用的其他义务 |

商业化路线建议：以固定 code-server 版本构建 Fusion IDE，默认只提供经逐项确认的最小扩展集合；保留许可和第三方声明，避免依赖微软受限发行物与商业扩展。SaaS 运行和向客户交付私有部署镜像的义务分别核对。正式对外发布前由法务针对最终组件清单和交付形式复核；本页是官方文本核查与工程建议，不是完整法律意见。

## 候选比较

| 候选 | 一手事实 | 本项目判断 |
| --- | --- | --- |
| code-server | 官方提供自托管、外部认证接入、Ports 面板端口代理、子路径与子域访问；本仓已固定集成 | 首选。可复用已有内核、镜像和 Host，预览支持也更贴近本次需求 |
| OpenVSCode Server | 官方定位是以最小修改提供浏览器版 VS Code，避免加入额外产品能力 | 可用备选；目前没有足以抵消替换与重新验收成本的明确收益，不能据此称它不稳定 |
| 微软 VS Code Server / Remote Tunnels | 官方 FAQ 明确实例面向单用户，且不允许作为托管服务提供 | 不作为 Fusion 内嵌服务底座；用户自行使用桌面 VS Code 的远程开发方式另行核对，不混同平台嵌入 |
| 自建 Monaco 工作台 | Monaco 只解决编辑器的一部分能力，终端、扩展、调试与预览需平台自行组合 | 不适合本次成熟稳定优先的目标 |
| 完整 Coder 平台 | code-server 与 Coder 是不同产品，后者管理团队开发工作区 | Fusion 已有对应身份与环境控制面；本次只采用 code-server，不引入第二套环境管理系统 |

依据：[code-server FAQ](https://coder.com/docs/code-server/FAQ)、[代理指南](https://coder.com/docs/code-server/guide)、[OpenVSCode 项目范围](https://github.com/gitpod-io/openvscode-server#the-scope-of-this-project)、[微软 FAQ](https://code.visualstudio.com/docs/remote/vscode-server#_common-questions)。上表的“首选”是结合源码与需求的工程判断，不是候选之间的稳定性基准测试。

## 发行与成熟度核查

截至 2026-09-20，官方 [code-server 发布页](https://github.com/coder/code-server/releases)显示最近版本为 v4.137.0（9 月 11 日），并有连续发行记录；[OpenVSCode 发布页](https://github.com/gitpod-io/openvscode-server/releases)显示最近稳定版为 v1.109.5（2 月 20 日）。这是当前发行快照，不是安全性排名或长期维护承诺。code-server 的持续发行、明确的预览接口以及本仓复用基础共同支持本次推荐；新版本仍必须先验收，不能仅因最新就直接上线。

## 当前源码事实

- 根 `Dockerfile` 和 `components/agent-runner/Dockerfile.ide` 固定 `ghcr.io/coder/code-server:4.121.0` 及 SHA-256 摘要。这只是仓库基线，不表示该版本是当前上游最新版或应直接用于新交付。
- `CodeServerLauncher.Launch` 以 Unix socket 启动，使用独立 user-data 目录、扩展目录和 `binding.WorkDir`；当前关闭产品内认证、遥测与更新检查。关闭内置认证只能在不可绕过的 Fusion 鉴权入口后使用。
- `Host.ServeHTTP` 验证绑定并代理 HTTP/WebSocket；`Host.acquire` 按运行 generation 和 Attempt 创建或复用进程，包含空闲回收逻辑。它不是可直接用于任意 Project 的通用 IDE 服务。
- `ideaccess.Scope` 和 `task-detail-page.tsx` 中的 `AgentIDEWorkspace` 使用 Workspace、Task、WorkNode、Attempt 与运行 generation；前端已存在 iframe。不得把已有 Workflow IDE 等同于 FusionBot 项目 IDE 已接通，也不能仅从 observe/control 文案推断编辑权限已在文件与终端层完整执行。
- 当前 IDE 镜像明确创建空扩展目录；Host 只写少量基础设置。历史记忆中的 workbench patch、Codex 专用扩展与兼容开关不能直接作为现状或本次依赖。
- [AgentBot 个人项目合同](/technical/adr/bot-personal-projects.md)确定同项目会话使用同一个实际目录，CLI 上下文仍独立。IDE 必须复用这条权威目录解析，不另建副本，也不把打开文件夹当作 OS 文件权限隔离。

CodeGraph：本轮沿用已同步为 complete 的索引，精确查询定位 `Host.ServeHTTP → Host.acquire → CodeServerLauncher.Launch`；补充源码搜索检查 Console 入口、镜像与项目合同。未进行浏览器、部署或真实前端项目验收。

## 建议架构与体验

用户在 FusionBot 当前会话可打开“代码”或“预览”。代码打开成熟的 Web IDE，支持放大和新窗口；预览直接显示运行页面，提供刷新、新窗口、日志和停止。手机优先全屏查看页面与单独打开 IDE，不强制并排显示完整工作台。

推荐链路：

```text
FusionBot 会话
  ├─ 代码 → Fusion 鉴权 → IDE Host → code-server → 当前项目实际目录
  └─ 预览 → Fusion 鉴权与预览登记 → 受控 HTTP/WebSocket 代理 → 项目服务
```

这张图是目标方案，不表示两条链路现已全部实现。

1. **身份和目录归 Fusion。** 项目会话由 Owner、Workspace、执行环境、Project 和 runtime generation 解析目录；无项目旧会话继续绑定原会话目录。项目 IDE 按 User/Environment/Project 按需复用，Workflow 保持 Attempt 隔离，不能把同一 scope 模型硬套给两者。
2. **运行环境保持一致。** code-server、Agent 和预览服务使用相同项目文件、用户权限及可兼容的语言工具链。首版复用个人开发环境，不再创建另一台开发机。完整 IDE 具有该运行用户的文件与终端能力，不能向仅有页面查看权限的人授予 IDE。
3. **预览登记独立管理。** 服务记录绑定环境、项目/会话、实际端口、启动命令、进程身份、状态和保留策略。按登记结果生成 URL；不把模型打印的 localhost 链接当作已就绪。端口冲突时明确失败或以实际分配端口更新登记。
4. **优先独立预览子域。** 为每个预览使用独立来源，目标是减少资源绝对路径、路由与 HMR 的子路径兼容问题，同时与 Console 和 IDE 隔离。预览域不得接收 Console 的域级登录 Cookie 或平台 Authorization；使用独立、有限范围的访问会话。通配 DNS/TLS 或等效的内网路由是部署前提。代理必须支持 WebSocket，并验证应用自己的 Host、Origin 和 HMR 配置。
5. **采用现成能力，但保留平台授权边界。** code-server 的 Ports 面板支持 `VSCODE_PROXY_URI` 指向自有代理，可衔接 Fusion 的预览登记与入口。该环境变量只是链接模板，不能替代鉴权。默认不直通任意 `/proxy/<port>`、`/absproxy/<port>` 或 Host 指定的端口，需在网关/运行时禁用或拒绝未登记目标，覆盖 HTTP 与 WebSocket；不能只隐藏 UI。
   官方提供 `--disable-proxy` / `CS_DISABLE_PROXY` 关闭内置 domain/path 的 HTTP/WebSocket 代理。它不会隐藏 Ports 面板，也不自动关闭端口发现；`remote.autoForwardPorts=false` 只控制对应 UI 行为。若平台接管代理，应验证原代理确已关闭，并将已登记服务通过平台入口呈现，不能把某个开关当成全部端口访问的安全证明。见[官方说明](https://coder.com/docs/code-server/FAQ#how-do-i-disable-the-proxy)。
6. **生命周期分开。** Agent 一轮结束、关闭 IDE 和停止预览是不同动作。运行服务不依赖 Agent 工具调用的短生命周期。环境停止时显示离线；重启后校验 generation 和实际服务状态，旧 URL 不得落到复用该端口的其他进程。关闭页面不删除项目文件，活动租约和空闲停止沿用开发环境已有政策。
7. **并行编辑保持诚实。** 项目共享目录不自动解决人和 Agent 的同时写入。保留运行会话提示与外部文件变化提示，人工接管可显式暂停目标 Agent；不得通过串行化整个项目破坏既有多会话并行合同，也不承诺无冲突协作编辑。

code-server 的子域、子路径与自有代理接口见[官方指南](https://coder.com/docs/code-server/guide#accessing-web-services)。该指南也建议通过子域减少前端应用的路径适配问题。HMR 另见 [Vite 官方说明](https://vite.dev/config/server-options#server-hmr)。独立来源、登记与生命周期是本次推荐的 Fusion 适配工作，不能归为 code-server 自动提供。

## 现有轻量编辑器的衔接

[Agent Session 轻量代码工作台](/technical/adr/agent-session-code-workbench.md)已承载未保存草稿、资料/代码/产物浏览、选区引用和 Git 差异。首版增加“在 IDE 中打开”，保留 Composer 引用与现有草稿保护；切换前不能隐式丢弃或覆盖草稿。完整 code-server 稳定后再评估合并重复编辑界面，不在本次选型中默认删除这些能力。沿用[现有 Task IDE 决策](/technical/adr/task-embedded-agent-ide-and-acp-session-ownership.md)中“IDE 提供文件/终端，Fusion 持有 Agent 会话”的职责，不恢复历史第三方 Agent Webview 与工作台补丁。

## 维护与扩展原则

- 沿用上游镜像，固定 release、镜像 digest 和经验证的扩展版本；按安全更新与兼容测试有计划地升级，不使用 `latest` 作为交付依据，也不永久冻结旧版本。
- 第一阶段保持原生工作台，只通过配置、宿主和必要的小扩展接入 Fusion；不直接修改工作台打包后的 JS，不将 Agent 会话依赖到某个第三方 AI 扩展。FusionBot 已有的 Agent 执行链继续独立运行。
- 扩展使用 Open VSX 或已核对许可与兼容性的 VSIX。不能承诺微软 Marketplace 全量兼容，也不能把手工安装 VSIX 等同于获得使用或再分发授权。[官方扩展说明](https://coder.com/docs/code-server/FAQ#why-cant-code-server-use-microsofts-extension-marketplace)
- IDE 按需启动并限制空闲保留；预览、语言服务器和扩展的实际资源占用需测量，不先给没有实测依据的容量承诺。
- iframe 只是展示容器。需验证嵌入许可头、浏览器 Cookie、WebSocket Origin、快捷键、剪贴板与扩展 webview；新窗口应作为完整开发体验入口和嵌入受限时的可用路径。

## 实施顺序与验收门槛

**第一阶段：项目 IDE。** 接通 FusionBot Project/Conversation 到现有 code-server Host；打开真实目录，完成编辑、终端、Git、断线重连和环境恢复。按用户与环境隔离，保留无项目旧会话行为。code-server 选定发布版本与扩展清单后固定镜像。

**第二阶段：可交互预览。** 项目中启动一个静态页面、一个 Vite React 应用和一个 Next.js 应用，登记服务后在会话内打开。验证 HMR、深层路由、刷新、API 代理、WebSocket、Cookie、错误日志、端口冲突和停止/重启。第一版交付需同时完成前两阶段，不能把 IDE 可打开当成预览能力完成。

**第三阶段：增强。** 增加静态快照、浏览器截图/交互验收、多服务管理，再评估本机 Connector 接入。桌面 VS Code Remote SSH 可作为另一路专业入口，其现有设计与落地状态单独核验。

验收必须覆盖：

- Agent 与 IDE 编辑的文件在同一真实目录可见；已有未保存编辑发生外部变化时有明确反馈。
- 不同用户、不同环境、旧 generation、过期访问会话与未登记端口均不能越界访问；页面查看权限不等于终端权限。
- 预览停止、开发机停止、重启及断线恢复后的状态真实；关闭 IDE 不误停被明确保留的预览。
- 从生产构建在 390、768、1024、1440px 浏览器中验证核心入口、布局和浮层；完整 IDE 嵌入与新窗口分别记录证据。
- 固定镜像的真实 IDE 启动、扩展、终端、Git、HMR 和浏览器代理通过；源码测试、基础健康与业务 E2E 分别记录。

本次结论：选择 code-server 路线，实施上述薄适配层。未运行容量基准、扩展兼容矩阵、浏览器验收或上线部署；不把选型结论表述为已交付功能。


## 截图中文件区的体验与性能建议（2026-09-20，已确认实施）

用户希望将当前右侧文件工作面接入 code-server，使用代码跳转并保持页面性能。截图显示外层“协作/文件/Tasks”、内层“会话文件”标题、“资料/代码/产物”页签以及树/编辑区域；叠加完整 IDE 后应减少重复导航。用户随后确认按本版实施，采用按需启动并安装标准 Fusion 薄扩展；以下保留方案取舍，当前实现和验收以[项目 IDE ADR](/technical/adr/fusionbot-project-ide.md)与[验证报告](/quality/fusionbot-project-ide.md)为准。

### 推荐交互

右侧作为可调宽度的工作区：紧凑一行显示当前项目/仓库、分支与放大/新窗口动作；下一行提供代码、预览、资料、产物。去掉重复的“会话文件”大标题。代码模式由原版 code-server 自己管理资源树、搜索、标签、Git 和终端；外层不再显示第二套同功能树和工具栏。资料与产物保留轻量浏览及上传/下载，不因看附件启动语言服务。原有协作和 Tasks 入口保留，外层“文件”是否改名“工作区”属于待确认文案。

首次打开文件区只加载轻量列表/最近文件；点击源码、聊天代码引用或“进入 IDE”时启动当前作用域 IDE，并展示“正在连接开发环境/加载编辑器”。IDE 打开后同一项目内继续复用，用户不需要每次进入模式切换流程。冷启动失败保留聊天和轻量内容，并提供明确重试。

宽桌面进入代码模式后给 IDE 较大面积，支持拖动比例；窄桌面用“聊天/工作区”单面切换，手机全屏工作区并优先提供预览和阅读。断点依据容器宽度，按 390/768/1024/1440px 验收。尺寸切换尽量维持同一 DOM 容器；新窗口复用服务实例但会建立另一浏览器工作台，不能承诺零额外内存或共享未保存缓冲区。

### 跳转与 Agent 联动分级

- **文件定位**：聊天中诸如 `clients/cache/disk_cache.go:141` 的引用点击后定位当前工作区文件和行。当前 `revealFileReference → SessionFilesPanel → openFile/reveal` 已有入口；迁移后由服务端根据身份、环境、项目或会话、仓库、相对路径解析，不能单靠文件名猜测或把模型输出绝对路径视为授权。多个仓库歧义时由用户选择。历史位置显示引用的版本；当前文件变化后标明定位可能过期。
- **符号导航**：定义、引用、悬浮信息、补全来自对应语言扩展/语言服务器和真实项目依赖。语法高亮不代表完整语义能力已就绪；Go/TypeScript 等各自验证，索引中或依赖缺失明确提示，不阻塞打开文件。
- **原版 URL 能力**：官方 FAQ 提供 `folder/workspace` 与 `payload` 文件行列定位，可用于首次加载/新窗口。修改已挂载 iframe 的 `src` 可能导致整个工作台重载，不能用它冒充连续点击的平滑跳转。
- **建议的增强层**：若要求聊天连续点击不重载、选区“添加到对话”、脏缓冲区状态反馈，优先通过正常 VS Code Extension API 做一个小型可选 Fusion 扩展和受限通信通道；不改 code-server 源码、不 patch 工作台 JS。扩展内的文件打开/选区使用标准 API；控制面连接、当前浏览器会话关联与鉴权仍需自建和验证，不能假定任意跨域 iframe 原生支持 postMessage 命令。仅白名单动作，不接受任意命令字符串。
- **严格不装 Fusion 扩展的首版**：可以交付原生 IDE、语言扩展导航和启动 URL 定位；保留原有轻量文件引用。不能承诺双向选区同步或无重载的外部跳转已完成。此增强层范围需用户确认。
- **引用仍是草稿**：IDE 选区携带路径、行号、内容快照和未保存标记加入当前 Composer，用户确认发送才形成消息。不因选中代码自动发送，不替换 FusionBot 会话权威；同项目切换会话后必须重新核对接收会话。

依据：[code-server 文件行列定位](https://coder.com/docs/code-server/FAQ#can-i-open-a-file-at-a-specific-line-from-a-url)、[VS Code 标准打开/差异命令](https://code.visualstudio.com/api/references/commands)、[语言定义与引用能力](https://code.visualstudio.com/api/language-extensions/programmatic-language-features)。这些是接口证据，固定镜像实际行为仍待验收。

### 加载与资源合同

1. 聊天首屏不创建 code-server iframe、不下载 IDE 资源、不启动语言服务器；只在明确代码操作后启动。IDE 页面独立加载，不把完整工作台打入 Console JS bundle。预热只对已表达的进入意图考虑，避免每个会话都预热。
2. 当前工作区仅保留一个活跃 iframe。同项目会话复用服务/文件上下文，跨项目不积累隐藏 iframe；同一用户不同浏览器窗口分别测量。iframe 隔离 DOM，不保证独立浏览器进程，也不自动消除 CPU/内存竞争。
3. 第一次使用后，短时间切换协作、Tasks 或预览保留 IDE；冷启动与保温是两种状态。保温窗口和服务空闲 TTL 分别设定，不能为了“永不重载”常驻所有会话。
4. 只在确认可恢复或无未保存编辑时卸载工作台。无法确认脏状态时保留或显式提示，不按计时器强杀；保存文件、编辑草稿恢复、终端进程和预览服务生命周期分别处理。原有轻量草稿交给 IDE 前要明确保存/保留，不隐式覆盖。
5. code-server 已拥有的文件监控和语言分析不再由外层重复执行。当前 `AgentSessionInspector` 的文件 TabsContent 使用 forceMount；`SessionFilesPanel` 的列表和当前文件各以 5 秒刷新，且无面板可见性参数。隐藏并不停止应用层定时器；应增加可见性门控，恢复可见时刷新，事件驱动为后续优化。此为源码观察，未对线上流量做性能测量。
6. 扩展按语言和工作区按需激活；限制默认预装数量、索引范围和构建缓存监听，避免重复启动语言服务器。IDE 与 Agent 的 CPU/内存竞争在运行环境侧也需测量与限额；同容器预算不能当作单进程强隔离。
7. 预览入口独立于 IDE，在用户只看页面时不要求启动编辑器。预览隐藏后的动画/HMR/网络连接仍可能运行，采用与草稿无冲突的暂停/关闭策略，不能宣称 CSS hidden 等于资源释放。

### 可验证的体验目标

在同设备、相同项目和网络上比较当前版本与目标实现，分别记录：纯聊天首屏资源与输入延迟、IDE 冷启动到可编辑时间、已就绪后的文件跳转耗时、不同语言索引耗时、聊天流式输出时编辑输入延迟、反复切换后的浏览器/运行环境内存与后台请求量。首屏零 IDE 请求、连续跳转不重复加载工作台、隐藏面板停止 Fusion 自有文件轮询、跨项目无隐藏实例累积、未保存草稿不丢失作为行为门禁；数值预算在基线实测后确定，不提前保证零性能影响。

本轮 CodeGraph sync complete，定位 `AgentSessionInspector → SessionFilesPanel → useSessionEditor/openFile`；源码补充确认 forceMount、两条 5 秒刷新和模块内存草稿。此为设计阶段证据；随后已完成实现、生产构建和真实组件浏览器验收，数值性能基线仍未测量。
