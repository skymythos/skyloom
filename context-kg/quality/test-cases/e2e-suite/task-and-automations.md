---
type: Test Case
title: Task 混合 DAG 与 Automations 端到端测试用例
description: 覆盖旧路由跳转、独立 WorkNode、五节点并行扇出扇入混合编排 DAG（含员工节点与节点直写 Prompt）、分屏 Trace 与跨运行时三步 Automation 的认证业务验收。
tags: [e2e, task, dag, worknode, automation, claude, codex, pi, e2b, trace]
status: stable
updated: 2026-12-01
verified:
  - by: agent:antigravity
    at: 2026-12-01T19:06:00+08:00
sources:
  - resource: /quality/current-slice-quality-strategy.md
    title: 当前纵向切片质量策略与验证边界
  - resource: /quality/test-cases/e2e-suite/execution-guide.md
    title: 平台全模块 E2E 执行编排与通用验收基线
---

# Task 混合 DAG 与 Automations 端到端测试用例

关联基线：[当前纵向切片质量策略与验证边界](/quality/current-slice-quality-strategy.md)、[执行编排与通用验收基线](/quality/test-cases/e2e-suite/execution-guide.md)。

## 前置条件

E2B 预热沙箱池（`fusion-task-e2b`、`fusion-automation-e2b`）使用与控制面同版本镜像且状态 `Running`；Managed MaaS 同时可用 `Claude`（`claude-haiku-5-5`）、`Codex`（`gpt-6.1-terra`）与 `Pi`（`claude-haiku-5-5`）；[Employee](employee.md) 中创建的员工（如 `e2e-r5-emp-bot`）已在工作区就绪。

## 用例清单

| Case ID | 输入与步骤 | 预期结果 | 覆盖状态 |
| --- | --- | --- | --- |
| E2E-TASK-01 | 依次访问 `/w/{ws}/flows/new`、`/w/{ws}/worknodes/new` 与 `/w/{ws}/worknodes` | 分别干净跳转至 `/flows?create=1`、`/flows?tab=nodes&create=1` 与 `/flows?tab=nodes`，零 404/崩溃 | verified（2026-11-27 真实跳转实测） |
| E2E-TASK-02 | 创建独立 WorkNode `e2e-r5-standalone-node` 并保存草稿 | `POST /api/v1/worknode/save-draft` 返回 HTTP `200` 并成功进入 `/worknodes/e2e-r5-standalone-node` 详情页 | verified（2026-11-27 `hcc6487b...` HTTP 200） |
| E2E-TASK-03 | 新建 4 拓扑层、5 节点扇出/扇入混合编排 Task Flow `e2e-r5-hybrid-dag`：`intake`（节点直写 Prompt）-> 并行分支 `[review-emp (雇佣工作区员工 e2e-r5-emp-bot), analyze-prompt (节点直写 Prompt)]` -> `synth`（依赖两路分支扇入归纳）-> `final`（依赖 `synth` 最终交付）；绑定 `SkyMythos-ai/skills` 与 `gpt-6.1-terra` 触发运行 | `POST /api/v1/flow/import-draft` 返回 `200`，`POST /api/v1/task/create` 返回 `202`；并行分支无 E2B `SendProcessInput 404 process not found`，全部 **`5/5` 节点达 `succeeded`（`已完成`）** | verified（2026-11-27 `task-b621c2965a198c7e` 5/5） |
| E2E-TASK-04 | 在 `5/5` 已完成 Task 详情页检查问答轮询接口，并在 `1440×900` 视口同时展开 `工作流` 浮层与右侧 `Attempt Trace` 分屏 | `GET /api/v1/task/question-list` 返回 HTTP `200`；`dialog "工作流"`（`x=375, w=420`）与 `Trace` 面板（`x=816, w=464`）水平间隔 `21px`，零重叠 | verified（2026-11-27 `noOverlap: true`） |
| E2E-TASK-05 | 新建并运行 3 步跨运行时串联 Automation `e2e-r5-claude-auto`：`s1`（`Claude` / `claude-haiku-5-5` 输出 `R5-CLAUDE-ALIVE-20261127`）-> `s2`（`Codex` / `gpt-6.1-terra` 插值 `{{{input.s1_result}}}` 并追加 `[R5-STEP2-VERIFIED]`）-> `s3`（`Pi` / `claude-haiku-5-5` 串联输出 `[R5-STEP3-DONE]`） | `definition-save` HTTP `200`、`run-create` HTTP `202`；全部 **`3/3` 步 `succeeded`**，汇总 `22,175 ms`、`29,487` 输入 / `866` 输出真实 token，`s3` 产出完整链路文本 | verified（2026-11-27 `automation-2944579c...`） |
| E2E-TASK-06 | 兼容性对照：在 `review-emp` 选用附加了部分扩展 MCP 的表单员工 `e2e-r5-emp-form` 运行同一混合 DAG | 观察到 `review-emp`（`codex`）在 `ACP session/new` 阶段返回 `-32602 Invalid params`，改用无异常扩展 MCP 的 `e2e-r5-emp-bot` 后 5/5 节点稳定跑通 | verified（2026-11-27 对比实测，待单列排查 `-32602`） |
| E2E-TASK-07 | 在 Automation 编辑页（`e2e-r6-3runtime-auto` `flow-mx4l29l0`）将步骤超时上限调至 `120` 分钟保存，并核查托管执行器执行与不确定/503 运行态表现 | 步骤超时输入框无报错接受 **`120`** 分钟并完整保存；三步跨运行时 `Claude -> Codex -> Pi` 运行 `automation-c511c1ffe7332dbbd6f9b620ff9074ef` `20s` `3/3` 成功，零托管执行器 `Info 500`；第 6 轮 5 节点混合 DAG `task-4ae7c671aaa9b3ee`（含并行员工 `e2e-r6-emp-bot`）`5/5` 完成且 `工作流(x=478,w=420)` 与 `Trace(x=919,w=567)` 间距 `21px` 零重叠 | verified（2026-12-01 `flow-mx4l29l0` / `task-4ae7c671aaa9b3ee` 实测） |
| E2E-TASK-08 | 为新建环境 `e2e-r6-cap-env`（绑定旧摘要 `e2e-r6-skill-form`，缺少 `e2e-r6-local-mcp`）在 Automation 编排选中并执行升级修复 | 流编排校验准确提示缺失能力可读名 `e2e-r6-local-mcp 尚未加入环境「e2e-r6-cap-env」`；点击 `在e2e-r6-cap-env中补充` 打开弹窗自动合并缺失 MCP 与原地更新 Skill 并 HTTP `200` 保存至第 2 版；注：非语义 `0.0.0-saved.<sha>` 摘要仍作为更新时间字符串展示，且工作区 Skill 在环境弹窗出现 `marketplace/asset-get` 404 | verified（2026-12-01 缺失合并与原地更新通过；摘要/404 边界见下） |

## 已知非阻断观察边界

- **分屏窄栏截断与 Trace 延迟**：当同时打开 `工作流` 弹窗与 `Attempt Trace` 面板时，`1440×900` 视口下两者本身无横向重叠（实测第 6 轮 `898 < 919`），但中间 Session 子栏顶部标题可能被截断为省略号；若 GreptimeDB 尚未完成对应 Run Span 写入，接口会如实提示 `availability: "partial"`。
- **扩展 MCP 员工接入 Codex Task 节点（`E2E-TASK-06`）**：已记录 `e2e-r5-emp-form`（绑定 `skymythos-projects` MCP）触发 `-32602 Invalid params` 的对比现象，属于待排查兼容性边界，不修改产品合同将其标为正常行为。
- **Automation 第 3 步占位符展开**：`automation-2944579cba958850cc0020a05e979dc8` 与 `automation-c511c1ffe7332dbbd6f9b620ff9074ef` 均已串联成功并输出完整链路结果。
- **`E2E-TASK-08` 环境能力与 Skill 选择边界（第 6 轮实测记录）**：工作区 Skill 的内容寻址版本号 `0.0.0-saved.<sha256>` 当前仍出现在环境弹窗「更新到 ...」按钮文案中，且环境弹窗按 SHA UUID 请求 `GET /api/v1/marketplace/asset-get` 返回 `404` 触发误报红色失效标签（同时仍可保存）；此外 Automation 步骤 `选择 Skills` 当前将 24 个工作区 Skill 置灰禁用（`此能力暂不支持加入 Agent。`）。已完成 `e2e-r6-standalone-node`（v1->v2 HTTP 200）及临时环境 `e2e-r6-cap-env` 清理。

## 自动化映射

- 托管执行器 `Info`、长租约 `2h` 与环境能力差异化修复：`components/control-plane/internal/agents/managedworker/worker.go`、`components/console/web/src/lib/fusion-agents/flow-rules.ts`、`components/console/web/src/components/environment-capability-editor.tsx`、`components/console/web/src/pages/fusion-agents/flow-sections.tsx`。
- E2B 并行启动进程句柄就绪重试：`libraries/e2bclient/acp_conn.go`、`libraries/e2bclient/envd_process_test.go`（`TestACPStdioConnRetriesTransientNotFoundDuringProcessStartup`）。
- 受管 Claude ACP 环境变量与代理路径标准化：`libraries/agentruntime/configure.go`、`configure_test.go`、`components/control-plane/internal/execution/managed/model_proxy.go`、`model_proxy_test.go`、`remote_acp_protocol.go`、`remote_acp_protocol_test.go`。
- 标准 E2B Provider 校验与 Helm 门禁：`deploy/helm/test-chart.py`、`components/control-plane/internal/sandbox/control/settings/service_test.go`。
