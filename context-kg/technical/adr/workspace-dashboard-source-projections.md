---
type: Architecture Decision
title: Workspace 看板按权威来源组合指标
description: 规定工作、Run、员工贡献证据与 MR 状态各自的权限、时间和缺失语义，以及有界 MR 缓存对账。
tags: [console, dashboard, observability, employee, merge-request]
status: stable
updated: 2026-10-30
sources:
  - id: dashboard
    resource: ../../../components/console/web/src/pages/team-overview/dashboard-page.tsx
    title: 正式工作成效看板
  - id: run-summary
    resource: ../../../components/control-plane/internal/observability/run/query.go
    title: Run 聚合与有效墙钟时长样本
  - id: mr-report
    resource: ../../../components/control-plane/internal/bot/taskqueue/merge_request_report.go
    title: MR 授权、覆盖与有界缓存对账
---

# Workspace 看板按权威来源组合指标

## 背景与决策

看板沿用 `section=team-overview`。工作、运行、员工贡献与 MR 的来源和生命周期不同，不能把 Run、重试或协作参与数相加成业务产出，也不能从执行成功推断验收质量。

采用独立来源投影，前端以同一查询时间窗口组合，各来源分别保留加载、错误、空态、未知与覆盖限制；不承诺跨来源原子快照。

- 逻辑工作使用既有可读 Task 与本人授权 Work，按创建时间分组统计当前状态；同事务返回全量统计、24 小时桶与分页。
- Run 使用已分类团队运行，排除个人开发机；项目筛选基于已登记关联。P50/P90 使用有效终态起止的墙钟差，运行中和缺时序排除并显示有效样本；旧累计时长字段保持其原语义。成本为带完整性计数的 USD 模型估算值。
- 员工仅汇总当前主体有权读取的来源证据，按采集时间、每员工 Work ID 去重；目录与记录截断、局部失败显式标记。该投影不能证明全量主责或业务验收。
- MR 来源限定可读 Task 发布快照，按 Provider/主机/仓库/编号去重，事件按 Provider 创建与合并时间计算。持久缓存对账有 TTL、并发与调用预算；每次先检查发布者当前凭据，再决定是否使用缓存。撤权、Provider 故障和预算不足保留未知或陈旧，不折算为关闭或零。
- 首次验收、返工、完整等待、统一交付成本、评审/CI/回滚缺少权威事件时保持未接入。原型仅作为显式设计预览。

## 后果与被否方案

各来源可以独立失败，统计口径和覆盖可追溯。现阶段 MR 依赖读取时对账，长时间无人查看时不保证主动刷新；员工汇总为有界证据读取，后续范围索引可以替换其读取方式。

不采用浏览器全量分页扫描来计算统计，不平均日分位数，不用会话链接推断 MR 合并，也不把已知部分成本作为完整交付成本。真实 Provider、认证业务与部署验收须另留运行证据。
