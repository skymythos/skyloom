---
type: Architecture Decision
title: 三类执行统计统一存入 GreptimeDB
description: 统一 Bot、Task 和 Automation 的统计事实、持久化确认和授权查询边界。
tags: [observability, greptimedb, execution, recovery]
status: stable
updated: 2026-11-02
sources:
  - resource: ../../../libraries/telemetry/facts.go
    title: 统一事实写入与查询
  - resource: ../../../components/control-plane/internal/observability/run/facts_pending_postgres_test.go
    title: 持久化补报与并发确认验证
  - resource: ../../../libraries/telemetry/facts_integration_test.go
    title: GreptimeDB 幂等、覆盖与故障验证
---

# 三类执行统计统一存入 GreptimeDB

Bot、Task、Automation 原来分别维护统计，导致执行明细、列表与费用口径不一致。Sandbox 也是临时资源，不能承担长期统计存储。

决定由 GreptimeDB 唯一保存和汇总执行统计事实。PostgreSQL 只承担业务生命周期、权限、恢复与待确认的持久化传输；原有执行日志仍用于业务恢复，不再作为另一套统计查询来源。三类场景通过同一个事实查询边界返回原有 API，浏览器不自行累加节点统计。

事实按实际模型调用归属，冻结当次价格依据；父节点汇总不再计费。重复补报保持同一身份与原始时间，实际重试另计消耗。供应商未报告用量、价格缺失或失败尾部未确认时保留已知小计，明确未知，不能用零冒充完整统计。

执行端先持久化，确认 GreptimeDB 写入后才能确认传输、清理源环境。数据库故障时保留执行日志并重试；控制面直接执行模型调用时复用业务存储的持久化待报队列。Sandbox 回收后查询只依赖数据库。旧统计先幂等导入，再清除旧聚合；迁移失败保留原数据。

拒绝在各业务表继续维护汇总副本，也不以异步 Trace 到达与否决定费用。两者都会扩大口径和恢复路径。

代价是统计查询依赖 GreptimeDB；不可用时返回失败，不返回虚假的零。当前升级迁移要求 GreptimeDB 可用，迁移失败会阻止启动。统计遵循配置的保留期，不能把过期数据当作零消耗。

2026-11-02 本地真实验证：三个场景 DSH 执行与随机标记产物通过；Bot 环境停止、Task Sandbox 删除、Automation 自动回收后统计保持一致；首次超时后第二次成功的消耗分别保留；GreptimeDB 断连后自动补报并回收 Sandbox。独立 GreptimeDB fixture 强杀并重建容器后，70,203 条事实及规范查询结果保持一致。这些证据不代表生产环境负载或高可用验证。
