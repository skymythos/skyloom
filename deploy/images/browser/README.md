# Sandbox 按需浏览器

默认 Runtime 镜像预装固定的 Playwright 1.63.0、Chromium、系统动态库、中文字体和远程视图依赖。浏览器制品在构建期按固定大小和 SHA256 校验，放在持久 HOME 之外的只读镜像目录 `/opt/fusion/browser/browsers/`；挂载用户卷不会遮蔽它。新 Sandbox 默认不启动浏览器、Xvfb 或远程视图，首次开启无需联网下载。

## SkyBot 人工预览

在 SkyBot 右侧工作区选择「浏览器」，点击「打开浏览器」，直接使用镜像预装的 Chromium。浏览器默认关闭，查看状态或进入会话不会自动启动。未预装浏览器的旧镜像仍可在显式开启后按固定版本、大小和 SHA256 下载，显示实际进度；已有缓存直接复用。

在远端 Chrome 地址栏直接打开 Sandbox 的原始地址，例如 `http://localhost:5173/`。项目照常 `npm run dev`，无需为 Console 修改 base、路由或 HMR 地址。Console 内嵌的是 noVNC 画面客户端；业务页面在 Sandbox 中的 Chrome 顶层运行。人工预览路径由 `Xtigervnc` 配合 `resize=remote` 与 X11/CDP 窗口同步（`display-sync.mjs`）随容器宽高动态调整分辨率与窗口尺寸；SkyBot 接管控制期间切回 `resize=scale&view_only=true` 以保持坐标一致。网站自己的 CORS、登录回调、API 和网络依赖仍需满足。

- **HTML**：在会话文件中选择 HTML 并点击预览，通过 Sandbox 内限目录 HTTP 服务打开，相对 CSS、图片和 ES module 使用原有路径。尚未保存的编辑内容保留在编辑器，预览读取已保存文件。
- **输入文字**：先在远端网页聚焦输入框，再使用工具栏「输入文字」发送中文、emoji 或多行文本。该通路通过受信 CDP 输入网页内容，不等于安装了中文输入法，也不保证 VNC 原生中文剪贴板。
- **重连与新窗口**：重连只重新连接画面；新窗口打开同一只远端浏览器，不创建第二个实例。
- **关闭浏览器**：立即撤销当前画面并回收独占 Chrome、Xvfb 与视图进程，保留浏览器制品，不停止 Agent 自动化浏览器或项目服务器。
- **暂时离开**：收起工作区或切换页签会断开内嵌画面并停止心跳，短暂离开可重连；页面进入后台只停止心跳。仍有画面连接（包括新窗口）时继续保持。没有画面连接和心跳后，服务端默认等待两分钟再回收；状态查询不会续租。
- **网页下载**：下载先进入预览私有临时目录，完成后通过会话文件写 API 导入开启浏览器或最近预览 HTML 时绑定会话的 `artifacts`，单文件上限 8 MiB。归档、会话关闭、容量不足或导入失败均提示错误；不能把临时目录中的文件当作已保存产物。

预览使用独立的 display、profile、状态和进程组，与既有脚本自动化浏览器分开。用户显式允许后，Skybot 可操作当前预览的同一页面和登录态。关闭后删除本次 profile；再次开启需要重新登录网站。预装浏览器制品与自动化功能共享，各自管理进程；旧版下载缓存使用期间禁止清理。旧 Runtime 缺少此接口时页面提示更新，不自动改用业务路径代理。

## 观看 Skybot 操作

在右侧浏览器点击「允许 Skybot 操作」，再在当前对话描述任务。模型通过本地 `skymythos_browser_use__v1` 工具观察、导航、点击、输入、按键、滚动，必要时返回截图。按钮点击会显示目标框、蓝色指针和点击波纹，画面实时反映真实网页结果。

「接管浏览器」会撤销后续 Agent 操作，取消并等待在途操作退出，再恢复人工输入。控制权限绑定启用时的工作区与会话，切换聊天不转移权限；其他会话不能操作。旧 Runtime 提示更新，不自动启用。获准聊天轮次保持浏览器租约，收起画面后可继续执行；结束后恢复正常空闲回收。

普通网页优先用页面结构定位，截图坐标使用网页 viewport 的 CSS pixels。装饰不拦截点击，减少动效模式保留静态指示。运行时图像和页面内容只作为有界工具结果返回。

## Agent 自动化管理

在个人 Sandbox 的「附加功能」中管理「浏览器自动化」：

- **启动浏览器**：直接使用镜像预装制品，不下载或复制到 HOME。重复启动不会中断已有浏览器。
- **停止浏览器**：终止受管浏览器及其进程组，保留预装制品和旧版缓存。正在进行的浏览器操作会随之中断。
- **有头模式**：切换后浏览器用 Sandbox 内的虚拟显示运行完整 Chrome 窗口，而不是 `--headless`。运行中切换会重启浏览器并中断现有页面；启动时额外占用约 68 MiB（Xvfb），不常驻桌面、不新增端口或特权。
- **清理下载缓存**：仅在存在旧版下载缓存时显示，包含人工预览安装的缓存；先停止自动化浏览器，再删除 HOME 中的旧缓存与部分下载，不删除镜像预装制品或项目文件。预装浏览器仍可再次直接启动。

旧镜像没有预装制品且缓存缺失时，保留「下载并启用」「停止下载」和重试入口。下载仍校验固定大小和 SHA256，中断后显式重试才使用 HTTP Range 续传；查看状态或调用失败不会隐式下载。

旧 Runtime 已暴露浏览器接口但状态里没有 `mode` 时，控制面按“需要更新运行时”返回不支持，页面提示更新镜像；不会把缺失模式当成 headless，也不会返回违反契约的空模式。

命令意图、显示模式、连接文件及旧版下载缓存保存在个人持久 HOME 的 `.fusion/runtime-features/browser/`，与镜像预装制品、项目及 Agent 的临时 HOME 分开。关闭页面不取消已受理的操作；Sandbox 重启后恢复已保存的运行意图，因此此前主动开启的自动化浏览器会恢复运行。新 HOME 保持停止，中断的旧版安装必须显式重试。旧 Runtime 会提示更新，不把缺少接口当成未安装。

当前固定 Chromium 153.0.8010.12，支持 Linux arm64/amd64。构建与运行时共用 `components/agent-runner/internal/runtimefeature/browser-manifest.json` 制品清单；默认从官方地址下载，构建期可按[构建说明](../BUILDING.md)选择同内容镜像源，仍校验固定大小和 SHA256，运行期不接收下载地址。浏览器只监听 Sandbox 内的 loopback；不新增公网访问或集群权限。有头模式默认使用 `1440x900x24` 虚拟屏幕，可由沙箱环境变量 `FUSION_BROWSER_SCREEN` 覆盖；Xvfb 由浏览器进程组监督，停止浏览器或退出时一并回收。

## Agent 使用

启用后从项目目录导入 `FUSION_PLAYWRIGHT_MODULE`，不需要修改项目依赖：

```js
const { chromium } = await import(process.env.FUSION_PLAYWRIGHT_MODULE);
const browser = await chromium.launch({ channel: 'chromium', headless: true, timeout: 15000 });
try {
  const page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
  await page.goto('http://127.0.0.1:5173', { waitUntil: 'domcontentloaded' });
  await page.screenshot({ path: 'artifacts/preview.png' });
} finally {
  await browser.close();
}
```

`launch` 连接到受管 Chromium，仅接受 `channel: chromium`、`headless` 和 `timeout`；视口、语言、Cookie 等使用独立 BrowserContext 配置。默认无头模式拒绝 `headless: false`；在页面开启有头模式后，`headless: false` 连接到同一受管浏览器（显示模式由功能状态决定，不按单次调用切换）。关闭连接不停止 Sandbox 中的浏览器服务；页面的停止操作负责终止服务。未启用时明确报错，不隐式下载。

有头模式适合需要真实窗口、扩展或更接近人工浏览行为的场景。它不提供桌面环境、窗口管理器或公网访问。浏览器直接运行在 Sandbox 内，与 Sandbox 共享 namespace 和文件系统视图；有头模式使用同一 Sandbox 内的 Xvfb，不额外挂载隔离文件视图。

浏览器运行在 Sandbox 的文件系统与 HOME 中，因此可访问范围由该 Sandbox 的文件挂载和身份权限决定。`file://` 与 CDP 下载路径也受这些权限约束；截图和 PDF 数据返回调用侧写入其有权访问的路径。直接向网页传递本机文件路径及读取浏览器下载目录不属于此接口，文件传输应由任务文件工具或 HTTP 客户端完成。

CLI 支持 `playwright screenshot` 和 `playwright pdf`，以及 `--viewport-size`、`--timeout`、`--full-page`、`--wait-for-selector`、`--wait-for-timeout`、`--device`。其他操作使用上述 JavaScript API；不再提供会自行下载浏览器的原生 `playwright install` 入口。

无页面的 Workflow Sandbox 可以显式执行 `fusion-harness browser serve`，在其运行期间使用同一 CLI/API；Ctrl-C 或父生命周期取消会停止服务并保留缓存。`fusion-harness browser serve --headed` 在本次启动请求有头模式（省略时沿用已保存模式）。个人 Sandbox 已由平台管理时使用页面启用，不能创建第二个管理者。

## CLI 查看自动化浏览器

有头模式只提供虚拟显示，不直接提供人肉查看入口。仓库同时提供前台命令 `fusion-harness desktop serve`：在已运行的有头浏览器旁按需启动 x11vnc 与 noVNC，默认监听 `6080`（`--port` 可改），VNC 只绑定 loopback。

个人开发机已由平台管理浏览器，不能再启动第二个管理者；体验路径是先在「附加功能」开启有头模式，再在 WebTerminal 执行：

```sh
fusion-harness desktop serve            # 另开终端或放到后台，Ctrl-C 停止
```

在保留端口预览的旧入口中可登记端口 `6080`，或使用现有受控端口转发打开 noVNC。关闭 desktop serve 即停止 VNC 与 noVNC；Xvfb 归有头浏览器所有，关闭有头模式或停止浏览器时一并回收。无页面的 Workflow Sandbox 没有页面开关，可直接 `fusion-harness browser serve --headed` 后再执行同一命令。

这条 CLI 观察的是已有自动化浏览器。SkyBot 的「浏览器」入口使用前述独立人工实例，不需要执行该命令，也不会切换自动化浏览器的显示模式。

## 默认镜像承载

个人 SkyBot 与个人开发机使用同一个默认 Sandbox runtime 镜像，不新增独立的“带 UI 镜像”。Chromium、Xvfb、x11vnc、noVNC 与 websockify 随默认镜像发布，默认不启动；`smoke-runtime-image.sh` 验证依赖存在、默认关闭和预装浏览器可离线运行。独立人工预览由个人开发环境装配；Workflow 的 CLI 能力保持独立。

## 镜像与资源

浏览器与桌面依赖占用镜像磁盘，普通任务不会启动浏览器或桌面进程；`smoke-browser-base-image.sh` 和 `smoke-desktop-view.sh` 验证默认关闭。镜像实际体积以本次构建产物为准。以下为既有静态单页的运行期测量，不代表所有项目的资源上限：

- 有头模式：额外约 68 MiB（Xvfb），浏览器本身 430–470 MiB（PSS，静态单页实测，真实页面更高）。
- 按需视图：仅 `desktop serve` 运行期间额外约 43 MiB（x11vnc + websockify）；关闭即回收，Xvfb 归有头浏览器所有。
- 无 GPU：WebGL/视频走软件渲染，CPU 高于静态页面。

后续可用 Node/Go WebSocket 代理替代 Python websockify，以减少镜像与依赖体积；本轮优先复用发行版固定版本。

## 与 Console 预览的关系

个人环境的 SkyBot 工作区通过独立浏览器预览项目；只读或未绑定个人环境的既有入口仍保留原端口/HTML预览行为。控制面只代理固定 noVNC 资源和画面 WebSocket，以本人环境、runtime generation 和预览 session 授权，不接受任意上游地址，不公开 CDP/VNC。

浏览器直接运行在 Sandbox 容器的 namespace、文件系统和运行时安全配置内，不再由 Bubblewrap 或额外 writer seccomp 包装；Sandbox 是执行隔离边界。Chrome 保留现有启动参数（包括 `--no-sandbox`），本功能不承诺独立隔离不可信公网网站。容器继续使用非 root、只读 rootfs、禁止提权和 cap-drop ALL；不新增 privileged、SYS_ADMIN、host IPC 或定制 seccomp。

## 验证

默认 Runtime 镜像门禁调用 `smoke-browser-base-image.sh <image>`：断网、只读、非 root，验证预装制品可读可执行且默认不启动、不下载、不复制到 HOME。

预装能力门禁使用 `smoke-browser-image.sh <image>`，在容器默认 `RuntimeDefault` seccomp 下验证空 HOME 首次离线启动、真实 Chromium JS/点击/DOM/CSS/中文字体、1024/1440/1920 截图、CLI、停止和再次启动。默认镜像门禁也会运行它；可选第二参数 `<verified-browser-archive.zip>` 保留旧镜像的离线安装回归，归档必须匹配固定 SHA256。这证明离线运行与真实渲染，不证明公网下载速度或独立于 Sandbox 的浏览器隔离。

有头模式与桌面视图依赖的门禁使用 `smoke-desktop-view.sh <image>`：断网、只读、非 root 下确认 Xvfb/x11vnc/noVNC/websockify 存在、普通任务默认不启动桌面服务或 X display、缺少 display 时快速失败并提示先开启有头模式；另真实启动 Xvfb + `desktop serve`，验证 noVNC 端口可访问且停止后无视图进程。该脚本已由默认镜像门禁 `smoke-runtime-image.sh` 调用。

独立人工预览使用 `smoke-browser-preview.sh <image>`（旧镜像可追加固定归档）：在隔离 development 容器中通过真实会话 API 准备文件，验证独立 headed Chrome、noVNC 鼠标、中文文本、HTML 相对 CSS/ES module、下载导入和关闭后 Agent/HTTP 服务保持。与上述默认关闭 smoke 分开运行；记录的证据不代表所有框架、原生 IME、双向剪贴板或真实集群已验收。

本地镜像构建的 repository proxy 和 BuildKit 缓存配置见 [构建说明](../BUILDING.md)。

带 `linux_integration` 标签的 IDE 浏览器测试也使用受管接口；运行测试前显式启动 `fusion-harness browser serve`，测试本身不会联网安装浏览器。
