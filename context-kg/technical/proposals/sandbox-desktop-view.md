---
type: Technical Proposal
title: SkyBot 按需真实浏览器预览
description: 独立人工 Chrome 与 noVNC 的实现边界、使用方式、缓存协调、鉴权和验收范围。
tags: [proposal, sandbox, browser, desktop, vnc, preview]
status: draft
links: [sandbox-agent-execution-boundary, sandbox-gateway-task-routing, fusionbot-project-ide]
updated: 2026-11-13
sources:
  - id: preview-runner
    resource: ../../../components/agent-runner/internal/browserpreview/service.go
    title: 独立人工预览生命周期与重连租约
  - id: preview-control-plane
    resource: ../../../components/control-plane/internal/transport/httpapi/browserpreview/service.go
    title: 本人环境的固定预览入口
  - id: browser-launcher
    resource: ../../../deploy/images/browser/serve.mjs
    title: Chrome 与 Xvfb 启动脚本
  - id: preview-console
    resource: ../../../components/console/web/src/components/browser-preview-panel.tsx
    title: SkyBot 浏览器工作区
  - id: preview-smoke
    resource: ../../../deploy/images/smoke-browser-preview.sh
    title: 隔离 Runtime 的真实浏览器验收入口
---

# SkyBot 按需真实浏览器预览

## 目标和实现范围

用户要求查看 Sandbox 内通过 `npm run dev` 等方式启动的网站及 HTML，项目无需为预览修改源码、base path 或路由，可自由开启和关闭。2026-11-12 确认真正浏览器方向，随后授权独立 worktree 开发和本地镜像构建。当前实现包含 Runner、控制面、OpenAPI 和 SkyBot Console；本地验收与镜像不等于已部署，也不构成任意工程兼容承诺。

采用 **独立人工预览 Chrome + Xvfb + x11vnc + websockify/noVNC**，复用默认 Runtime、固定浏览器制品和既有视图代码。每个个人环境一只人工预览实例，使用独立 display、profile、状态和进程组；Agent 自动化浏览器保留自己的页面、模式和生命周期。默认关闭，状态查询和会话进入不会下载或启动。

技术取舍见 [可视浏览器控制决策](../adr/sandbox-visible-browser-control.md)。

```mermaid
flowchart LR
  U[SkyBot 浏览器面板] <-->|画面与键鼠| G[本人环境鉴权与固定视图代理]
  G <-->|generation / session| R[Sandbox Runner]
  R <--> V[noVNC / x11vnc]
  V <--> C[独立人工 Chrome / Xvfb]
  C --> A[原始 localhost 开发服务器]
  C --> F[限目录 HTML 服务]
```

Chrome 直接访问 `http://localhost:5173/` 等原始地址。资源、路由、API 和 HMR 不经过 Console 的业务 URL 改写；Console 内嵌 noVNC 画面客户端，业务网页是远端 Chrome 的普通顶层页面。网站自身的 CORS、登录回调、后端和网络依赖继续生效。

## 使用与生命周期

个人环境的 SkyBot 工作区提供「浏览器」页签、开启、关闭、状态/下载进度、重连、新窗口和输入文字。地址栏、前后退、刷新和标签使用 Chrome 原生 UI。只读或未绑定个人环境的入口保留旧端口/HTML预览。

- **开启**：显式请求才安装固定制品；已有缓存直接复用。Chrome、Xvfb 与视图就绪后才进入 running，失败回收本次资源。首次开启可携带当前会话的下载归属。
- **关闭**：撤销当前画面并回收独占进程、静态服务和临时目录，保留安装缓存；Agent 浏览器和用户 dev server 不停止。本次私有 profile 随会话删除，重开不保留网站登录态。
- **短暂断线**：重连只连接既有画面；收起或切页签断开内嵌画面并停止心跳，隐藏文档只停止心跳。有画面连接时继续保持；无画面连接和心跳后默认两分钟回收，状态轮询不续租。额外打开的新窗口仍是同一会话。
- **HTML**：文件预览读取已保存的会话文件，通过仅监听 loopback 的限目录 HTTP 服务提供相对资源和模块；文件边界逐次校验。切换浏览器页签保留编辑器和聊天草稿，旧会话迟到请求不得导航新会话。
- **中文**：网页中先聚焦输入框，再用「输入文字」通过受信 CDP `Input.insertText` 发送 UTF-8、emoji 与多行文本。没有将 VNC 原生中文剪贴板或完整 IME 记作已支持。
- **下载**：Chrome 只写私有临时目录；完成后通过正式会话文件写 API 导入开启浏览器或最近预览 HTML 时绑定会话的 `artifacts`，单文件上限 8 MiB。复用 Thread 写租约、归档互斥、SourceFence 和幂等回执；未确认完成、会话关闭、容量或导入失败显式报错，不将临时文件当作正式产物。

自动化与人工预览复用 Chrome 制品，使用跨进程文件锁协调首次安装和共享使用租约。运行中的人工预览阻止缓存卸载，已有安装可被另一功能直接使用，不等待人工预览关闭。人工预览不改写自动化功能的 journal 或运行意图；自动化状态只读投影实际安装事实。

## Skybot 可视操作

打开浏览器后，点击「允许 Skybot 操作」将同一页面和登录态绑定到当前会话；模型可导航、观察、点击、输入、按键、滚动及按需截图。真实动作显示指针、高亮和点击波纹；「接管浏览器」撤销后续操作并取消、等待在途动作结束，再恢复人工输入。切换聊天不隐式转移浏览器控制权。

本地会话 MCP 逐次复核本轮和平台授权，工具不允许模型选择其他会话或自行启用控制。获准的执行轮次持有浏览器租约，收起面板不会触发两分钟回收；轮次结束后恢复空闲期限。关闭浏览器仍取消当前操作并回收独占资源。

Console 组合夹具、真实 MCP 权限与取消测试、真实 Runtime Driver/noVNC 画布测试分别验证对应边界；它们不代表真实模型业务任务或集群部署已验收。

## 入口与权限

公开控制入口为 `/api/v1/browser-preview/{environmentId}/status|control`，画面入口为 `/api/v1/browser-preview/{environmentId}/view/{generation}/{sessionId}/...`。Console 绑定本人环境、generation 和 session；命令沿用 operationId 幂等与 expectedRevision 比较更新。旧 Runtime 返回不支持并提示更新，不隐式退回业务路径重写。

控制面按本人环境解析固定 Runner，Runner 再解析当前会话固定 loopback 端点，不接受客户端指定代理上游。静态资源和 WebSocket 都经过鉴权，平台 Cookie、Bearer 与内部身份不传给业务页面；CDP 和 VNC 不公开。关闭、登出/撤权、generation 变化与控制面退出使长连接结束。旧 stop 的幂等重放只撤销旧 session，不能断开新会话。

浏览器仍运行在现有 Sandbox 的 namespace、文件权限和容器限制中。复用非 root、只读 rootfs、禁止提权和 cap-drop ALL；不增加 privileged、SYS_ADMIN、host IPC 或额外常驻 sidecar。浏览器沿用现有 Chrome 启动参数，独立人工实例不增加一层网站安全隔离。

## 调研发现与验证入口

调研时复现旧 `serve.mjs` 启动 Xvfb 后未把 DISPLAY 传给 Chrome，默认 headed 启动报 `Missing X server or $DISPLAY`。实现已把实际 display 传给子进程，并支持人工实例的独立 profile；[启动回归](../../../deploy/images/browser/serve.test.mjs)覆盖默认环境和显式 display，旧脚本可重现失败。

| 范围 | 可执行证据 | 证明边界 |
| --- | --- | --- |
| Runner 生命周期、缓存、文件、下载 | `internal/browserpreview`、`internal/runtimefeature` 与 development 下载桥竞态测试 | 状态、取消、并发缓存、归档与正式文件写入 |
| 本人环境及 HTTP/WS代理 | 控制面 `httpapi/browserpreview`、development 和 bootstrap 测试 | 权限、固定目标、generation、旧session撤销和装配 |
| Console真实组合 | `browser-preview-panel.test.tsx`、`browser-preview-api.test.ts` | 组合入口、错误恢复、草稿、切会话/环境和中文重试 |
| production UI | `fixtures/browser-preview-browser.mjs` | 真实App+HTTP夹具、1024/1440/1920与短窗口；不是Runner E2E |
| 真实独立浏览器 | `deploy/images/smoke-browser-preview.sh <image> <verified-chrome.zip>` | development、headed Chrome、noVNC鼠标、中文、HTML资源、下载、关闭与Agent/服务器保持 |
| 默认关闭与现有能力 | `smoke-runtime-image.sh`、`smoke-browser-image.sh` | 普通任务默认不安装/启动及现有自动化/CLI回归 |

每次运行结果和截图保留在本地忽略的验收目录，由交付说明记录实际通过、失败和未运行项；脚本存在不等于已经通过。宿主 arm64 复用 amd64 镜像的功能验收不能作为原生性能基线。

## 取舍和剩余范围

noVNC 直接展示完整 Chrome 窗口，复用现有键鼠和连接客户端；若改用 CDP 页面帧，需要另做地址栏、Target切换、弹窗、坐标、输入和恢复协议，首期没有采用。CDP 用于受信辅助和获准会话的浏览器操作，不公开调试端口。

当前没有完整桌面或窗口管理器。所有框架与任意工程、原生 IME、双向剪贴板、多窗口焦点/文件对话框、从本机直接上传、音视频、GPU/3D、多用户控制、观察 Agent 同一页面和任意 browser MCP 接管均不由本实现自动承诺。复杂工程验收需分别覆盖资源、子路由刷新、API、HMR及多个端口；只测一张静态页面不够。

原生目标架构的冷/热启动、PSS、CPU、带宽、画面/输入延迟及真实集群验收留作上线前检查，不把历史静态单页或仿真容器数字当作生产容量承诺。需要部署时同时发布匹配的控制面/Runtime，并按现有升级流程更新个人环境；本次本地构建不更新存量 Sandbox。

本地构建的 repository proxy、默认源探测及可复用缓存见 [镜像构建说明](../../../deploy/images/BUILDING.md)。网络配置仅作用于本次构建，不改全局 Docker daemon 或 shell。
