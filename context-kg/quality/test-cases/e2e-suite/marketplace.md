---
type: Test Case
title: Marketplace 端到端测试用例
description: 覆盖 Marketplace 旧路由重定向、Skill/MCP/WorkNode/Task Flow 的对话助手与表单创建、Monaco 编辑器及入库流程的认证业务验收。
tags: [e2e, marketplace, skill, mcp, worknode, task-flow, monaco, assistant-bot]
status: stable
updated: 2026-12-01
verified:
  - by: agent:antigravity
    at: 2026-12-01T19:06:00+08:00
sources:
  - resource: /quality/test-cases/resource-lifecycle.md
    title: 资源保存即用与可见性
  - resource: /quality/test-cases/e2e-suite/execution-guide.md
    title: 平台全模块 E2E 执行编排与通用验收基线
---

# Marketplace 端到端测试用例

关联基线：[资源保存即用与可见性](/quality/test-cases/resource-lifecycle.md)、[执行编排与通用验收基线](/quality/test-cases/e2e-suite/execution-guide.md)。

## 前置条件

已登录授权成员账号并进入 Workspace `Public`，桌面视口 `1440×900`；工作区具备对话式资源创建助手（搭载 `skymythos-resource-authoring`）及标准资产存储。

## 用例清单

| Case ID | 输入与步骤 | 预期结果 | 覆盖状态 |
| --- | --- | --- | --- |
| E2E-MKT-01 | 直接访问旧路径 `/w/{workspaceId}/marketplace/agents/new` | 页面干净重定向至 `/w/{workspaceId}/my-ai/agents/new`，HTTP `200`，无 404 或崩溃页 | verified（2026-11-27 Revision 45 实测 HTTP 200） |
| E2E-MKT-02 | 在 `/marketplace` 打开 `新建资源 -> Skill -> 对话式创建助手`，创建名为 `e2e-r5-skill-bot` 的 Skill，不手动修改生成源码直接确认创建 | 调用 `POST /api/v1/capability/skill-draft-create` 返回 HTTP `201`，伴随 `skill-draft-save-file` / `skill-draft-save` / `action-form-complete` 返回 HTTP `200`，目录可见该 Skill | verified（2026-11-27 `e2e-r5-skill-bot` HTTP 201） |
| E2E-MKT-03 | 通过 `新建资源 -> Skill -> 表单创建` 创建 `e2e-r5-skill-form`，随后打开详情 `?edit=1 -> 源码` 页签测量编辑器容器 | 创建返回 HTTP `201`；`源码` 页签 `.monaco-editor` 正常挂载且具备非零可视宽高（实测 `626×552px`） | verified（2026-11-27 `e2e-r5-skill-form`） |
| E2E-MKT-04 | 通过 `新建资源 -> MCP -> Local MCP` 表单创建 `e2e-r5-local-mcp`，填表完成后检查底部保存栏定位 | `POST /api/v1/marketplace/asset-create` 返回 HTTP `201`；底部 `保存` 按钮与上方 `+ 添加环境变量` 区域保持明显垂直间距（实测间距 `81px`），无遮挡 | verified（2026-11-27 `ee6ea1de-...` HTTP 201） |
| E2E-MKT-05 | 通过 `新建资源 -> MCP -> OpenAPI MCP` 表单创建 `e2e-r5-openapi-mcp`，检查底部操作栏间距 | `POST /api/v1/marketplace/asset-create` 返回 HTTP `201`；`保存` / `解析文档` 按钮位于表单末尾下方（实测间距 `105px`），无遮挡 | verified（2026-11-27 `a5aacbc9-...` HTTP 201） |
| E2E-MKT-06 | 通过 `新建资源 -> Task Node -> 对话式创建助手` 创建 `e2e-r5-worknode-bot`，零手动修改 YAML 直接确认创建 | 前端候选规范化正确处理 Task Node 定义（不误注入冲突字段），`POST /api/v1/marketplace/asset-create` 返回 HTTP `201` | verified（2026-11-27 `03a699b2-...` HTTP 201） |
| E2E-MKT-07 | 通过 `新建资源 -> Task Node -> 表单创建` 创建 `e2e-r5-worknode-form` | `POST /api/v1/marketplace/asset-create` 返回 HTTP `201` | verified（2026-11-27 `0acd1713-...` HTTP 201） |
| E2E-MKT-08 | 通过 `新建资源 -> Task Flow -> 对话式创建助手` 以自然语言描述创建 `e2e-r5-flow-bot`（包含参数 `targetUrl`、超时描述 `5m`、人工交付审批超时 `24h`），响应规范化确认提示后**零手动修改 YAML** 点击 `确认创建 Task Flow` | 助手引导输入参数名规范化（`targetUrl -> target_url`）；候选规范化与 authoring skill 输出合规 `completionApproval`（`timeout: PT24H`、`onTimeout: "fail-task"`）；`POST /api/v1/marketplace/asset-create` 返回 HTTP `201` | verified（2026-11-27 `d9c4ca90-...` HTTP 201） |
| E2E-MKT-09 | 通过 `新建资源 -> Task Flow -> 表单创建` 创建 `e2e-r5-flow-form`，打开 `定义源码` 与 `?edit=1` 检查编辑器，再点击 `加入执行库 -> 创建` | 创建返回 HTTP `201`；`定义源码` Monaco 宽高 `1024×632px`（`?edit=1` 为 `866×489px`）；`POST /api/v1/flow/import-draft` 返回 HTTP `200` 并跳转 `/flows/e2e-r5-flow-form?mode=edit` | verified（2026-11-27 `a917fce4-...`） |
| E2E-MKT-10 | 切换界面语言至英文（`en`）并整页刷新（冷加载 `en` 目录），访问 `/w/{workspaceId}/marketplace?type=mcp` 与官方远端 MCP 访问管理弹窗检查全部 7 个官方 MCP 描述及页面品牌词 | `All scopes` 展示全视图说明；17 张 MCP 卡片与官方远端 MCP 管理弹窗中 `skymythos-tasks`、`skymythos-knowledge`、`skymythos-projects`、`Context7`、`GitHub`、`Linear`、`Jira` **全英文展示（0 中文字符）**；Marketplace 与员工详情无旧 `Fusion` 品牌词残留 | verified（2026-12-01 Revision 73 冷加载英文复测通过） |
| E2E-MKT-11 | 打开 `新建资源 -> MCP -> OpenAPI MCP` 验证文件上传控件交互，先传非法文件 `e2e-openapi-invalid.txt`，再传合法文档创建 `e2e-r6-openapi-mcp` | 渲染统一 `<FileUpload>` 上传控件；非法文件仅显示 **1 条**错误提示（无双份重复报错），保存距表单控件 `105px`，`asset-create` 返回 HTTP `201`（Ingress `32m` 由 Helm 单测覆盖） | verified（2026-12-01 `ccd5864c-...` HTTP 201 + 单条错误） |
| E2E-MKT-12 | 在对话式创建助手（含 Global Assistant）触发 `e2e-r6-drawer-probe` 提案卡片并在 420px 抽屉测量排版，记录模型瞬态失败后的重试表现 | 抽屉宽 `442.39px` 内提案卡片 `409.39px` 无水平溢出（`overflowArticles: []`），`查看草稿`/`查看已创建资源` 按钮完整可见；`gpt-6.1-terra` 遇 1 次 `runtime_failed` 后点击重试成功 | verified（2026-12-01 Revision 73 抽屉尺寸测量通过） |

## 已知非阻断观察边界

- `E2E-MKT-08` 中 `e2e-r5-flow-bot` / `e2e-r6-flow-bot`（`f5ca53fb-...`）的后端规范化逻辑已通过；第 6 轮还完成 `e2e-r6-skill-bot` / `e2e-r6-skill-form`（Monaco `732×1104px`）、`e2e-r6-local-mcp`（`9e44731a-...`，`81px`）、`e2e-r6-worknode-bot/form`（`35da22d9-...`/`a3adc4ec-...`）、`e2e-r6-flow-form`（`41427d0d-...`，Monaco `972×1042px`）全量 HTTP `201`/`200` 验证。
- 市场详情页 `最近编辑者` 字段与反馈提交作者目前展示原始用户 UUID，而非显示名称；直接访问带 `?scope=official` 的非法查询会按后端校验返回 HTTP `400`。

## 自动化映射

- 候选 YAML 规范化与创作提示回归：`components/console/web/src/lib/marketplace-candidate-normalize.ts`、`components/console/web/src/lib/marketplace-creation-source.test.ts`、`components/console/web/src/pages/marketplace-creation.test.tsx`。
- Skill 与 MCP/Marketplace 页面合同：`components/console/web/src/pages/marketplace-page.test.tsx`、`components/console/web/src/pages/mcp-create-page.test.tsx`、`components/console/web/src/lib/builtin-mcp-descriptions.ts`、`components/console/web/src/pages/mcp-openapi-document.tsx`。
- 全局助手任务停靠与失败原因透出：`components/console/web/src/components/global-assistant.tsx`、`assistant-authoring-task.tsx`、`chat-turn-failure.tsx`。
- 资源作者 Skill 与清单：`libraries/harness/systemskills/builtin/skymythos-resource-authoring/SKILL.md`。
