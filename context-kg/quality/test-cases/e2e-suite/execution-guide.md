---
type: Test Case
title: 平台全模块 E2E 执行编排与通用验收基线
description: 定义六模块认证业务 E2E 的环境前置条件、串行编排顺序与桌面端通用验收断言。
tags: [e2e, execution-guide, desktop, minikube, sandbox, verification]
status: stable
updated: 2026-12-01
verified:
  - by: agent:antigravity
    at: 2026-12-01T19:06:00+08:00
sources:
  - resource: /quality/current-slice-quality-strategy.md
    title: 当前纵向切片质量策略与验证边界
  - resource: /technical/operations/local-minikube-service-deployment-sop.md
    title: Minikube 本地服务部署与持久存储
---

# 平台全模块 E2E 执行编排与通用验收基线

依据：[当前纵向切片质量策略与验证边界](/quality/current-slice-quality-strategy.md)、[Minikube 本地服务部署与持久存储](/technical/operations/local-minikube-service-deployment-sop.md)。本页记录认证业务 E2E 的整体执行编排与跨模块通用基线。

## 前置条件

1. 目标集群（如 `minikube-ubuntu`）Helm Release 已部署就绪，Control Plane 与 Runtime / DevEnv 镜像均固定同一目标提交的 `@sha256` digest，核心组件健康探针（`GET /healthz`、`GET /readyz`）返回 `HTTP 200`。
2. 基础设施与数据面服务均处于健康可用状态：PostgreSQL、LightRAG 数据面、GreptimeDB + OTLP Collector、Mem0 运行时、标准 E2B `SandboxSet` 预热池（`fusion-task-e2b`、`fusion-automation-e2b`）以及当前用户个人云端开发机处于 `Running`（健康探针 `2/2`），存量 PVC 均保持 `Bound`。
3. 平台模型目录（Managed MaaS）至少具备可用的 `Claude`、`Codex` 与 `Pi` 运行时模型（如 `claude-haiku-5-5`、`claude-sonnet-5-5`、`gpt-6.1-terra`），工作区已配置已授权的 `GitHub` 连接器及测试仓库（如 `SkyMythos-ai/skills`）。
4. 浏览器以已登录有效主体（如 `harness-admin`）进入目标 Workspace（如 `Public`），桌面视口固定为 `1440×900`（按需要补充 `1024` 与 `1920` 检查），且禁止因清理测试状态而删除存量 PVC 或个人云端开发机。

## 推荐模块执行顺序

为消除跨模块产物依赖并避免共享状态互相干扰，按模块顺序逐一执行：

1. **[平台管理、工作区设置与连接器](settings-and-connectors.md)**：核验个人资料、工作区成员引导、全局搜索与网关容量预设、管理员工作区进入、飞书 OAuth 回调地址前置及控制面 RollingUpdate / Ingress 上传配置。
2. **[Marketplace](marketplace.md)**：创建并验证 `Skill`、`MCP`、`Task Node`、`Task Flow` 资源，并检查英文界面内置 MCP 本地化、`OpenAPI` 统一上传与助手任务停靠。
3. **[Knowledge](knowledge.md)**：独立创建知识库、上传文档触发 LightRAG 索引，完成单库与全库跨库召回、GreptimeDB 质量评测及知识图谱。
4. **[Employee](employee.md)**：创建助手版与表单版员工，完成 SkyBot 雇佣、异步委派、四步自进化及记忆/经验沉淀（产出后续混合 DAG 可雇佣的员工节点）。
5. **[SkyBot 与 Projects](skybot-and-projects.md)**：验证云端开发机与 Quick Chat 全能力（首轮前切换 CLI、草稿连续性、截图粘贴与拖拽、含空格括号文件预览与直接下载、MCP 继承、自动标题去语法、停止回滚与休眠会话删除、挂载第 2 步 Skill、首次点击右侧产物 Monaco），再通过授权 Git 连接器创建 Project 跑通子讨论、线程派发、五列看板与归档恢复。
6. **[Task 混合 DAG 与 Automations](task-and-automations.md)**：验证旧路由跳转、独立节点、`120m` 超时配置、环境能力差异化报错与原地升级，再运行包含“第 4 步员工节点 + 节点直写 Prompt”的五节点扇出/扇入混合 DAG，以及 `Claude -> Codex -> Pi` 三步跨运行时 Automation。

## 通用桌面与运行验收基线

| Case ID | 输入与检查动作 | 预期结果 | 覆盖状态 |
| --- | --- | --- | --- |
| E2E-PRE-01 | 访问目标站点 `/healthz` 与 `/readyz` 并核对 Pod / PVC 状态 | 探针返回 HTTP `200`，核心 Pod `Running`，存量 PVC 与开发机保持未破坏状态 | verified（2026-12-01 minikube-ubuntu Revision 72/73） |
| E2E-PRE-02 | 在所有 6 个模块业务操作期间捕获控制台网络响应与页面错误 | 无未捕获 Console/PageError，主链路提交与查询无非预期 `4xx/5xx`；业务拒绝（如未绑定仓库阻断）有明确结构化错误码 | verified（2026-12-01 真实浏览器全链路；已知存量非阻断边界分模块记录） |
| E2E-PRE-03 | 检查表格、文档列表、聊天长消息、设置表单底部栏、助手提案卡片及分屏 Trace 面板 | 列表、消息与 420px 助手抽屉满足 `scrollWidth <= clientWidth`，底部保存条与表单控件间距充足不遮挡，分屏弹窗与右侧面板无水平重叠 | verified（2026-12-01 Revision 73 `1440×900` 实测） |
| E2E-PRE-04 | 首次打开 Skill/Flow 源码编辑器及 SkyBot 右侧 `产物` 文件预览（展开前） | 首次渲染时 `.monaco-editor` 宽高即非零可用（非 `0px` 折叠），支持展开全宽与恢复分栏后自动重排 | verified（2026-12-01 真实浏览器尺寸实测 `732×1104` / `970×1083`） |
| E2E-PRE-05 | 本轮 E2E 执行完成后核对宿主浏览器访问事实（`visited_origins`、`blocked_origins`） | 全程仅访问目标站源且无未预期源阻塞，每模块保留终态截图与接口状态证据（截图不入库，保存于外部证据目录） | verified（2026-12-01 宿主事实核对 `https://harness.dev.skymythos.ai`） |

## 证据边界

- 本用例集属于**认证业务 E2E**层级，验证登录态主体在真实数据库、LightRAG、GreptimeDB、Mem0、E2B Sandbox、Managed MaaS 与 GitHub 连接器下的端到端主链路，不替代本地单元/合同测试、全量仓库门禁或生产多租户压测与灾备验收。
- 第 4 轮与第 5 轮完整验收已在 `minikube-ubuntu`（Helm Revision 44/45，代码基线 `3d7d5aa70`）完成；第 6 轮全 6 模块 + 飞书缺陷回归验收已在 `minikube-ubuntu`（Helm Revision 72/73，代码基线 `af753ed03`，开发机 `3c6c984a8e339d9a` Revision 44）完成，截图及流水证据单独保存在会话外部工件目录。
