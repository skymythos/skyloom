# 正式消息引用验收

先在当前工作树构建 production Console，再从 `components/console/web` 执行：

```bash
pnpm build
FUSION_PLAYWRIGHT_MODULE=/absolute/path/to/playwright-core \
FUSION_CHROME=/absolute/path/to/chrome \
FUSION_VERIFY_OUT=/absolute/path/to/evidence \
pnpm exec node fixtures/chat-message-reference/verify.mjs
```

脚本自动启动及关闭 Vite preview，使用正式 App 与真实组件，在 HTTP 边界提供受控用户、项目、主会话、Thread 和发送响应。不会连接真实模型或写入业务环境。

覆盖逐条悬浮显隐、连续移入按钮、菜单保持、复制 Markdown、助手正文正下方左对齐与用户气泡左侧底部对齐几何、引用/替换/取消/定位、失败恢复与幂等键、发送后快照、主会话和 Thread 草稿隔离、Flow AI 润色右侧全局助手长提示词滚动到底后操作可达与复制，以及明暗主题 × 1024/1440/1920/2300 桌面宽度（固定默认 13px 聊天字号）。检查实际主题 dataset、正文/表格/代码字号、按钮几何和页面溢出。

输出 `after-report.json` 与截图，失败时输出 `after-failure.png` 并返回非零。报告仅记录已执行的局部检查，必须以脚本最终退出码判断整体通过。

使用 `FUSION_REFERENCE_BASELINE=1` 可在改动前的 production 构建上拍摄明暗主题四档桌面对照；该模式不运行新功能断言。服务端权限、数据库快照与模型输入需独立 Go 测试证明。
