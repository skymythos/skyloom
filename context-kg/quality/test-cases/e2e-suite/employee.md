---
type: Test Case
title: Employee 端到端测试用例
description: 覆盖员工目录筛选、对话助手与三步表单创建、雇佣、SkyBot 异步委派与源码回跳、四步自进化及经验记忆召回图谱的认证业务验收。
tags: [e2e, employee, skybot, delegation, self-evolution, memory, experience, recall-graph]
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

# Employee 端到端测试用例

关联基线：[资源保存即用与可见性](/quality/test-cases/resource-lifecycle.md)、[执行编排与通用验收基线](/quality/test-cases/e2e-suite/execution-guide.md)。

## 前置条件

Mem0 记忆服务、Embedding Runtime 与 Managed MaaS 模型均在线可用；准备唯一识别规则标记（如 `R5-EMP-MEM-2026: always verify Helm revision digest before release`）用于验证委托执行与记忆继承。

## 用例清单

| Case ID | 输入与步骤 | 预期结果 | 覆盖状态 |
| --- | --- | --- | --- |
| E2E-EMP-01 | 访问 `/w/{workspaceId}/my-ai?section=employees` 与 `?section=market`，测试角色标签、关键词搜索与范围选择器 | `?section=employees` 正确落入已雇佣协作视图；`?section=market` 列表加载正常且关键词/角色筛选命中准确 | verified（2026-11-27 真实页面验证） |
| E2E-EMP-02 | 在助手创建页通过对话式助手创建一个不附带复杂 MCP 的通用审查员工 `e2e-r5-emp-bot` | `POST /api/v1/employees/save` 返回 HTTP `200`，生成独立员工 ID 与共享资产 ID（实测 `5930d6ec-...` / `revision: 1`） | verified（2026-11-27 `5930d6ec-...` HTTP 200） |
| E2E-EMP-03 | 通过 `?method=form` 三步表单创建 `e2e-r5-emp-form`，写入包含 `R5-EMP-MEM-2026` 的指令并按需选择能力提交保存 | `POST /api/v1/employees/save` 返回 HTTP `200`，生成表单员工 ID（实测 `4a289a5f-...` / `shareAssetId: dc92319b-...`） | verified（2026-11-27 `4a289a5f-...` HTTP 200） |
| E2E-EMP-04 | 在员工市场选中 `e2e-r5-emp-form` 通过 `HireEmployeeDialog` 雇佣至个人 SkyBot 协作团队 | `POST /api/v1/employees/hire` 返回 HTTP `200`，产生只读雇佣实例（实测 `3738e5c5-...`）并出现在已雇佣团队中 | verified（2026-11-27 `3738e5c5-...` HTTP 200） |
| E2E-EMP-05 | 在 SkyBot 对话中指示主 Agent 委派 `e2e-r5-emp-form` 汇报其规则 `R5-EMP-MEM-2026`；等待异步执行与主 Agent 自动续写完成后，进入员工 `&panel=work` 点击 `回到来源消息` | 异步委派执行成功并由 SkyBot 自动续写总结（准确引用 `R5-EMP-MEM-2026`）；工作记录持久化；点击 `回到来源消息` 精确跳转并高亮原始对话消息 | verified（2026-11-27 `chat-prepared-63d1da66...`） |
| E2E-EMP-06 | 将已雇佣只读实例点击 `复制为可培养员工`（`POST /api/v1/employees/copy` `200`），进入 `3 训练` 依次执行四步自进化（`save -> prepare -> verify -> apply`） | 四个培养阶段接口全部返回 HTTP `200`，`baseEmployeeRevision` 由 `1` 递增为 `2`，页面提示更新生效 | verified（2026-11-27 `d692b6ab-...` revision 2） |
| E2E-EMP-07 | 检查可培养/雇佣员工的 `工作经验`（`GET /api/v1/employees/experience`）、SkyBot `记忆`（`GET /api/v1/personal-memory/list`）与 `?section=skybot&tab=recalls` 记忆召回图谱 | 员工侧显示 `accumulating` 工作经验；记忆列表与召回图谱接口返回 HTTP `200`；召回图谱准确展示命中的记忆与经验节点（实测共 `26` 项：记忆 `2` · 经验 `24`） | verified（2026-11-27 真实后端数据） |

## 自动化映射

- 第 6 轮 `minikube-ubuntu`（Revision 72/73）实测补充：`e2e-r6-emp-bot`（`01cd21b3-...`）、`e2e-r6-emp-form`（`2029aa79-...` / 雇佣实例 `ce16fe29-...` / 复制训练 `379fb2bf-...`）、委派回跳高亮 `chat-message-86a048de...`、四步培养与 `26` 项召回图谱全部通过。已知非阻断边界：在对话「协作」弹窗点击只读雇佣实例的「角色记忆」存在弹窗层级遮挡且 `/api/v1/role-memory/*` 返回 HTTP `403`/`404`；释放再重雇后的市场详情页仍显示「雇用为员工」。
- 员工创建、目录管理与工作台前端单测：`components/console/web/src/pages/agent-create-page.test.tsx`、`components/console/web/src/pages/marketplace-agent-management.test.tsx`、`components/console/web/src/pages/employee-workbench.test.tsx`。
- 员工训练产物保存边界：`components/control-plane/internal/bootstrap/application/employee_training_skill_save_test.go`。
- 协作成员异步委派与自动续写：`components/control-plane/internal/bootstrap/application/role_auto_native_retry_test.go`、`role_auto_native_cancel_pending_test.go`。
