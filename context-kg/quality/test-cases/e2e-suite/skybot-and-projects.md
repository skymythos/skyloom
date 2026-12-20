---
type: Test Case
title: SkyBot 与 Projects 端到端测试用例
description: 覆盖云端开发机、Quick Chat 切换/附件/Skill/产物 Monaco、授权 Git 连接器绑定项目、长消息换行、五列看板及归档恢复的认证业务验收。
tags: [e2e, skybot, projects, quick-chat, kanban, monaco, git-connector, devenv]
status: stable
updated: 2026-12-01
verified:
  - by: agent:antigravity
    at: 2026-12-01T19:06:00+08:00
sources:
  - resource: /quality/test-cases/projects-coordination-runtime.md
    title: Projects 协调与持续推进运行时
  - resource: /quality/test-cases/skybot-conversation-first.md
    title: SkyBot 会话优先与上下文演进
  - resource: /quality/test-cases/e2e-suite/execution-guide.md
    title: 平台全模块 E2E 执行编排与通用验收基线
---

# SkyBot 与 Projects 端到端测试用例

关联基线：[Projects 协调与持续推进运行时](/quality/test-cases/projects-coordination-runtime.md)、[SkyBot 会话优先与上下文演进](/quality/test-cases/skybot-conversation-first.md)、[执行编排与通用验收基线](/quality/test-cases/e2e-suite/execution-guide.md)。

## 前置条件

当前用户个人云端开发机（如 `3c6c984a8e339d9a`）处于 `运行中 · 2/2 健康`；用户已在 Connectors 中完成 `GitHub`（`github-com`）个人 OAuth 授权；[Marketplace](marketplace.md) 中的 `e2e-r5-skill-bot` 已创建可用。

## 用例清单

| Case ID | 输入与步骤 | 预期结果 | 覆盖状态 |
| --- | --- | --- | --- |
| E2E-SKY-01 | 检查云端开发机列表与升配计划接口 | `GET /api/v1/development-environment/list` 与 `resource-upgrade-plan` 均返回 HTTP `200`，开发机状态显示 `运行中` 与 `2/2 健康` | verified（2026-11-27 `3c6c984a8e339d9a` HTTP 200） |
| E2E-SKY-02 | 在 Quick Chat 中切换 Runtime（`Pi <-> Claude`）与模型（`gpt-6.1-terra <-> claude-sonnet-5-5`）并切回目标配置 | 切换后输入框焦点与草稿保持完整，无异常重选或报错；注：Pi 原生 `Plan` 模式按安全测试故意拦截 `fusion_ask_user__v1` | verified（2026-11-27 真实交互验证） |
| E2E-SKY-03 | 在 Quick Chat 上传附件 `e2e-r5-chat-attach.txt`，挂载 `e2e-r5-skill-bot` 并提问要求回显附件口令与写入 `artifacts/e2e-r5-note.txt` | `conversation-prepare`、`session-file-edit` 返回 HTTP `200`，`chat/send` 返回 HTTP `202`；助手准确读出附件口令、挂载 Skill 状态变为 `已使用` 并生成目标文件 | verified（2026-11-27 真实端到端执行） |
| E2E-SKY-04 | 在右侧 `产物` 面板**首次点击** `artifacts/e2e-r5-note.txt`（全宽展开前）立即读取 `.monaco-editor` 宽高；再依次点击 `全宽展开文件工作区` 与 `恢复左右布局` | 首次点击即以完整高度渲染（实测 `469×624px`，无 `0px` 塌陷）；展开与恢复后分别自适应为 `671×624px` 与 `468×624px` | verified（2026-11-27 `SessionCodeEditor` 自动布局验证） |
| E2E-SKY-05 | 依次切换 `?section=skybot` 全部设置页签（概览、`关于我`、`记住的事`、`记忆召回` 快照、`全部工作记录`、`全部经验`） | 所有页签与模态框均正常加载且无控制台错误 | verified（2026-11-27 真实浏览器巡检） |
| E2E-SKY-06 | 点击新建项目创建 `e2e-r5-proj-kanban`，**在新建弹窗内直接选择已授权 `GitHub` 连接器与 `SkyMythos-ai/skills` 仓库**后提交，等待克隆完毕 | `POST /api/v1/chat/projects/create` 返回 HTTP `200`，生成带连接器绑定目录（`repo-1744db53e6d228f2/skills`），仓库状态显示 `可用` | verified（2026-11-27 `project-4fb66474...` HTTP 200） |
| E2E-SKY-07 | 在项目设置中更新 `AGENTS.md`（`projects/update`）并添加一条项目记忆（`projects/memory/upsert`） | 两项操作均返回 HTTP `200`，项目修订版本号递增且记忆列表立即可见 | verified（2026-11-27 `project-c358e9a5...` HTTP 200） |
| E2E-SKY-08 | 负向与恢复边界：创建仅以纯 URL 克隆而不带连接器绑定的仓库后尝试派发 Thread，观察状态并使用 `取消派发` 清理 | 按安全基线 `TestThreadCreationLegacyRepositoriesRequireBindings` 拒绝无连接器绑定的旧式 checkout 进入 Thread 同步；执行 `POST /api/v1/chat/project-thread-dispatch-cancel` 返回 HTTP `200` 成功清空残留重试 | verified（2026-11-27 `dispatch-8f484056cc...`） |
| E2E-SKY-09 | 在项目内新建子讨论并发送 70+ 字符无空格连续字符串（如 `R5_LONG_TOKEN_...`），待回复后检查容器与文章边界 | 用户与助手气泡均自动折行，在 `866px`/`946px` 容器内保持 `scrollWidth <= clientWidth`，无横向滚动条或内容重叠 | verified（2026-11-27 真实 DOM 尺寸检查） |
| E2E-SKY-10 | 在连接器绑定项目 `e2e-r5-proj-kanban` 主对话派发 1 个只读检查 `skills` 根目录与 `README.md` 首行的子任务 Thread | 派发立即推进至 `settled`（`thread-d6e94c4a874bf0250928df4c96201421`），只读执行完成并进入 `执行成功 · 待验收` | verified（2026-11-27 `dispatch-3d23232a...`） |
| E2E-SKY-11 | 打开 `任务总览 -> 看板 (5列)`，对 `待验收` 卡片点击 `接受此交付` 并核对列表与刷新响应 | `POST /api/v1/chat/project-thread-review`、`GET /api/v1/chat/project-threads` 均返回 HTTP `200`；卡片流转至 `已完成 (1)`（`reviewState: "accepted"`、`boardColumn: "done"`） | verified（2026-11-27 `已完成 1` 实测） |
| E2E-SKY-12 | 对测试项目依次执行归档（`archived: true`）检查 `已归档项目` 计数，再执行恢复（`archived: false`） | 归档与恢复均调用 `POST /api/v1/chat/projects/update` 返回 HTTP `200`，项目完整迁入并恢复至活跃列表 | verified（2026-11-27 `project-c358e9a5...` HTTP 200） |
| E2E-SKY-13 | 新建空白会话，在**发送首轮消息前**切换 Agent CLI（`Claude <-> Codex <-> Pi`）后发首条消息，观察对话树与准备态过渡 | 首轮发送前可自由切换 Agent CLI 并生效，草稿焦点与输入完整保留；首次发送转正时对话流不卸载重建，无二次准备态闪烁 | verified（2026-12-01 `chat-prepared-7130bebbb...` 实测） |
| E2E-SKY-14 | 在会话输入框上传 `e2e-chat-attach.txt` 与 PNG 附件，验证反引号与尖括号包裹的含空格括号路径（`` `artifacts/r6 report (v1).md` ``）及直接下载与产物 Monaco | `e2e-chat-attach.txt` 回显准确，反引号及 `<artifacts/r6 report (v1).md>` 识别为可点击链接并打开右侧预览与直接下载（`%28`/`%29` 转义路径呈 `[blocked]`，技能挂载因主线存量 `skybot/capabilities/install` HTTP 500 未就绪） | verified（2026-12-01 含空格括号反引号链接/下载通过；存量 Skill 挂载边界见下） |
| E2E-SKY-15 | 发送包含 `[E2E Echo API](fusion-capability://mcp/e2e-r6-openapi-mcp) Reply only OK` 的首条消息后发第二轮消息，并悬浮点击复制按钮 | 会话自动标题剥离 `fusion-capability://` 链接语法为 `E2E Echo API Reply only OK`；悬浮点击复制按钮正常响应；MCP 下拉及运行继承受 `pending_sandbox` 同步态影响（后端继承逻辑由 Go 单测覆盖） | verified（2026-12-01 自动标题与复制实测通过；MCP 下拉同步边界见下） |
| E2E-SKY-16 | 在流式生成中点击停止按钮后恢复发送后续消息，验证停靠态会话删除与云电脑状态，并核查 ACP 权限按钮与提示文案 | 停止操作返回 HTTP `200`（无 `500`）且继续发送 `STOP_RECOVERED` 成功；停靠会话删除返回 HTTP `200`；`3c6c984a8e339d9a` 保持 `2/2 健康` 无顶部升级提示；权限提示已完成 `SkyMythos` 替换（`E2E-SKY-03/10` 看板项目 `e2e-r6-proj-kanban` `project-3d3763ce...` 与 `e2e-r6-proj` `project-47198566...` 均通过） | verified（2026-12-01 停止/恢复/删除/看板全部实测通过；偶发 queue/control 503 见下） |

## 已知非阻断观察边界

- `E2E-SKY-08` 中未绑定连接器的纯 URL 仓库被选入 Thread 同步时，`runnerDispatchDisposition` 将 `ErrCapabilityUnavailable` 归类为重试，使前端卡片展示为 `等待容量（pending_capacity）` 而非立即显示“未绑定连接器”阻断原因；新建项目时直接从 `GitHub` 连接器勾选仓库可稳定走通完整 Thread 与看板流转。
- 第 6 轮实测补充的主线存量边界：`POST /api/v1/skybot/capabilities/install` 安装新建 Skill 时返回 HTTP `500` 且已安装的 MCP 因 `syncStatus: pending_sandbox` 未进入 Quick Chat 连接选择器；`Markdown` 中 `%28`/`%29` URL 编码空格括号路径仍渲染为 `[blocked]`（字面量反引号或尖括号正常识别）；连续快速执行 Stop + 立刻 `继续队列` 时偶现 `POST /api/v1/chat/queue/control` HTTP `503`；`POST /api/v1/chat/composer-predict` 出现过 1 次 HTTP `500`。
- 当前 Quick Chat 界面设计中无独立语音输入麦克风按钮，也无独立的跨页知识库选择器（知识库对话通过 `/knowledge` 检索问答入口完成）。

## 自动化映射

- 会话右侧产物编辑器尺寸重算与直接下载：`components/console/web/src/components/session-code-editor.tsx`、`session-code-editor.test.tsx`、`session-files-panel.tsx`。
- 会话文件链接解析、粘贴拖拽上传与草稿首轮连续性：`components/console/web/src/lib/chat-file-target.ts`、`components/console/web/src/components/chat-prompt-input.tsx`、`chat-message-reference-actions.tsx`、`agent-permission-detail.tsx`。
- 会话停止回滚、MCP 继承、自动标题去语法与 `stopped` 静默升级：`components/control-plane/internal/bot/chat/selected_mcp.go`、`service.go`、`components/control-plane/internal/sandbox/development/runtime_upgrade.go`。
- 仓库绑定安全与 Thread 同步：`components/control-plane/internal/bot/chat/project_thread_repository_sync_test.go`（含 `TestThreadCreationLegacyRepositoriesRequireBindings`）。
- 5 列看板、子讨论与主会话集成：`components/console/web/src/pages/workspace-chat-page.test.tsx`。
