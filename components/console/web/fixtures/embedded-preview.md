# 同源预览本地验收夹具

此夹具构建真实 `ProjectIDEWorkspace`。`status`、端口登记、撤销和两个预览 iframe 均访问真实 Control Plane；身份由仅绑定 loopback 的测试服务提供，固定为 `u1/w1/c1`。文件面板的 `project/index.html` 列表与读取内容在 `embedded-preview.tsx` 中固定，供点击入口使用；HTML iframe 的 `src` 始终是后端路由 `/__fusion_preview/workspaces/w1/conversations/c1/files/project/index.html`，读取 Runner 项目目录里的实际文件。因此，文件面板中的源码文字只代表夹具数据，浏览器中实际渲染内容以 Runner 项目目录为准。

在仓库根目录准备绝对路径的临时项目目录，并放入 `index.html` 及需要验证的 CSS/JS 文件。Runner 默认在 `127.0.0.1:5173` 提供测试 Web 与 WebSocket；若要验收自己已启动的服务，设置 `FUSION_TEST_IDE_PORT=5174`，并另行让服务监听 `127.0.0.1:5174`。页面和服务无需配置平台 base、路由 basename、资源路径模式或 HMR 路径。

分别在独立终端运行，`PREVIEW_WORKTREE` 指当前仓库的绝对路径：

```sh
# components/console/web
node fixtures/build-embedded-preview.mjs

# components/agent-runner
FUSION_TEST_IDE_LISTEN=127.0.0.1:18080 \
FUSION_TEST_IDE_ROOT="$PREVIEW_WORKTREE/output/embedded-preview/site" \
go test ./internal/ide/project -run '^TestProjectIDEBrowserFixture$' -count=1 -v -timeout 50m

# components/control-plane
FUSION_TEST_PREVIEW_LISTEN=127.0.0.1:18081 \
FUSION_TEST_RUNNER_URL=http://127.0.0.1:18080 \
FUSION_TEST_CONSOLE_DIST="$PREVIEW_WORKTREE/components/console/web/dist/embedded-fixture" \
go test ./internal/transport/httpapi/projectide -run '^TestEmbeddedBrowserFixture$' -count=1 -v -timeout 50m
```

打开 `http://127.0.0.1:18081/fixture-login`。端口预览：选择“预览”，输入 `5173` 登记，检查 iframe、静态资源、API 与 WebSocket；另用新窗口打开。文件预览：选择“代码”，打开 `index.html`，点“预览 HTML”，检查 iframe 加载项目目录中的真实文件及旁边的 CSS/JS；可刷新和新窗口打开。文件预览不依赖端口登记，也不依赖 `previewAvailable`。刷新、关闭预览后，代码页签和已打开文件仍在。

验收时核对网络请求都经 `127.0.0.1:18081/__fusion_preview/...`，访问其他会话路径或撤销后的端口授权应失败。检查 1024、1440、1920、2300 × 900px 及桌面 560px 分栏，记录 iframe 高度、边界和资源/WS 请求结果。结束后关闭本地服务。`dist/embedded-fixture` 与 `output/` 为可再生本地文件，不提交；此夹具不证明生产身份、Ingress/TLS 或部署验收。
