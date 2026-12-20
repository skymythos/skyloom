---
type: Test Case
title: Knowledge 端到端测试用例
description: 覆盖知识库可见性、多文档 LightRAG 索引、全部可访问知识库跨库召回、GreptimeDB 质量评测与多跳知识图谱的认证业务验收。
tags: [e2e, knowledge, lightrag, greptimedb, knowledge-graph, recall, evaluation]
status: stable
updated: 2026-12-01
verified:
  - by: agent:antigravity
    at: 2026-12-01T19:06:00+08:00
sources:
  - resource: /quality/test-cases/knowledge-index-progress.md
    title: 知识库导入进度与正文权限隔离
  - resource: /quality/test-cases/e2e-suite/execution-guide.md
    title: 平台全模块 E2E 执行编排与通用验收基线
---

# Knowledge 端到端测试用例

关联基线：[知识库导入进度与正文权限隔离](/quality/test-cases/knowledge-index-progress.md)、[执行编排与通用验收基线](/quality/test-cases/e2e-suite/execution-guide.md)。

## 前置条件

LightRAG 数据面、Embedding Runtime 与 GreptimeDB 查询端点健康可用；准备两份含唯一可验证事实标记的 Markdown 测试文档（如 `r5-kb-orion.md` 含 `R5-KB-FACT-ORION` / SLA `185ms P99`、`r5-kb-lyra.md` 含 `R5-KB-FACT-LYRA` / 端口 `19443`）。

## 用例清单

| Case ID | 输入与步骤 | 预期结果 | 覆盖状态 |
| --- | --- | --- | --- |
| E2E-KB-01 | 进入 `/w/{workspaceId}/knowledge` 打开新建弹窗，核验可见性选项（Workspace / Private）并创建工作区知识库 `E2E R5 Workspace KB` | 创建接口返回 HTTP `201`，知识库进入列表且 `scope` 为工作区可见 | verified（2026-11-27 `85317a11-...` HTTP 201） |
| E2E-KB-02 | 向新建知识库上传 `r5-kb-orion.md` 与 `r5-kb-lyra.md`，轮询索引进度直至稳定终态 | 两篇文档均完成切块与图谱/向量索引，汇总计数显示 `文档 2 · 可检索 2 · 索引处理中 0 · 索引失败 0` | verified（2026-11-27 `2/2 ready`） |
| E2E-KB-03 | 检查文档列表表格宽度与父容器边界，并打开 `?tab=settings` 设置页签巡检 | 文档表宽度（实测 `610px <= 866px`）不触发横向溢出；设置页无异常错误横幅（`alerts` 为空） | verified（2026-11-27 真实 DOM 检查） |
| E2E-KB-04 | 在单库范围内直接检索 `R5-KB-FACT-ORION` 并通过检索对话助手提问 | `POST /api/v1/knowledge-base/search` 返回 HTTP `200` 且高分命中 `r5-kb-orion.md`；助手调用 `knowledge_recall__v1` 与 `knowledge_usage_report__v1` 返回带原文引用的答复 | verified（2026-11-27 `chat-2358e144...`） |
| E2E-KB-05 | 切换检索范围为 `全部可访问知识库`：分别验证直接检索、**未点名库名的跨库提问**，以及**提问中显式点名 `E2E R5 Workspace KB`** 的对话 | 直搜返回 HTTP `200`；两种提问均通过 `knowledge_recall__v1` 成功召回目标事实与引用（`185ms P99`/`Lin Wei` 与 `19443`/`/internal/v2/lyra/readyz`），零 `knowledge.not_found` | verified（2026-11-27 `chat-3f47d7e0...` / `chat-6f24e213...`） |
| E2E-KB-06 | 查看工作区质量页（`/knowledge/quality`）与单库质量页，确认 GreptimeDB 状态并对已产生证据提交人工评价（`正确`） | `GET /api/v1/knowledge-quality` 返回 HTTP `200` 且 GreptimeDB 指标状态为 `完整`（非降级）；`POST /api/v1/knowledge-quality/evaluate` 返回 HTTP `202`；单库页正确刷新 `Recall@K`、`回答正确率`、`精确率`、`报告覆盖`、`无结果率` | verified（2026-11-27 HTTP 202 + `Recall@K 100.0%`） |
| E2E-KB-07 | 打开 `?tab=graph` 知识图谱页，检查全局概览与文档溯源标注，并依次切换 `局部探索` `1 层 / 2 层 / 3 层关系` | 全局渲染完整实体与边（实测 `14` 节点 · `13` 关系）；聚焦 `Orion Telemetry Gateway` 在 `1/2/3` 跳下分别呈 `6/13/14` 节点与 `5/12/13` 关系，来源文件名准确可查 | verified（2026-11-27 `14/13` 图谱及 3 跳切换） |

## 自动化映射

- 第 6 轮 `minikube-ubuntu`（Revision 72）实测补充：`E2E R6 Workspace KB`（`6b6ac936-47c7-47eb-b45a-f860c2cf3264`，HTTP `201`）完成 `e2e-kb-orion.md` / `e2e-kb-lyra.md` `2/2` 索引、单库与 11 库全库问答（`185ms P99`/`19443`）、GreptimeDB HTTP `202` 人工评测（`Recall@K 100.0%`）及 `11` 节点 `9` 边 3 跳图谱；`E2E-KB-01` ~ `E2E-KB-07` 全部通过（表格宽 `716px <= 972px`，无告警）。
- 全部可访问知识库范围与可访问清单上下文：`components/control-plane/internal/bot/chat/knowledge_query_scope.go`、`knowledge_query_scope_test.go`、`knowledge_query_tools_test.go`。
- 检索页面帮助提示与范围切换：`components/console/web/src/pages/knowledge-retrieval-page.tsx`。
- 知识检索助手 Skill：`libraries/harness/systemskills/builtin/skymythos-kg-query/SKILL.md`。
