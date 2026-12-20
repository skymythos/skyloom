---
type: Knowledge Base Schema
title: Fusion Context-KG 结构约定
description: 定义 Fusion Context-KG 的 OKF v0.2 目录、页面、链接、索引、日志和验证约定。
tags: [meta, schema, okf]
status: stable
updated: 2026-11-04
---

# Fusion Context-KG 结构约定

## 格式与目录

本目录是 Open Knowledge Format v0.2 Knowledge Bundle。目录 taxonomy 是 Fusion 项目约定：

- `business/`：产品概念、领域模型、业务规则、产品规格与用户洞察。
- `technical/`：系统架构、技术研究和技术约定；长期决策进入 `technical/adr/`。
- `technical/operations/`：当前可执行的部署、运维 SOP 与故障处置 Runbook；记录操作和验收，不替代 ADR。
- `quality/`：测试策略、缺陷复盘与质量约束。
- `tasks/`：计划、进度、Review、调研过程与 Lessons；不承载长期架构权威。
- `_meta/`：本 Schema 与历史变更日志。

## Concept 页面契约

除任意层级的 `index.md` 和 `log.md` 外，每个 Markdown 页面都是 concept，并以 YAML frontmatter 开头。唯一始终必填字段是 `type`；本项目同时维护 `title`、单句 `description`、`tags`、`status` 和 `updated`：

```yaml
---
type: Architecture Decision
title: 缓存层选型
description: 说明缓存边界、失效策略与选型结果。
tags: [architecture, cache]
status: stable
updated: 2026-08-23
sources:
  - id: cache-config
    resource: /references/cache-config.yaml
    title: 缓存配置
---
```

- `status` 只使用 `stable`、`draft`、`deprecated`；缺失时等同 `stable`。
- `sources` 只保存包含 `resource` 的来源对象列表。无可核验来源时省略；禁止用数字计数代替来源。
- 历史 `sources: N` 迁移为自定义 `evidence_count: N`，仅保留旧计数，不把它解释为 OKF provenance。
- `generated.at`、`verified[].at` 与 `stale_after` 使用带 UTC offset 的 ISO 8601 datetime。
- `links` 和 `updated` 是兼容既有消费者的项目扩展字段；读取器必须容忍未知字段。

## 链接、索引与日志

- Concept 关系使用标准 Markdown 链接，优先使用 bundle-root 路径，例如 `[Sandbox Runtime](/technical/adr/sandbox-local-dag-runtime.md)`。禁止用 WikiLink 作为唯一关系表达。
- 根 `index.md` 只可用 frontmatter 声明 `okf_version: "0.2"`；非根 `index.md` 不含 frontmatter。
- 每个包含多个 concept 或子目录的目录维护 `index.md`，只列直属 concept 和子目录，并提供单句描述。
- `log.md` 不含 frontmatter；以 `## YYYY-MM-DD` 分组，日期从新到旧。同一天的事件用三级标题区分，不改写历史内容。

## 写入与验证

- 先更新 concept，再同步受影响的分层索引和适用日志；长期决策进入 ADR，任务流水只进入 `tasks/`。
- 区分代码证明、测试覆盖、部署 smoke、认证业务 E2E 与未经验证的意图；缺失证据必须标为未验证。
- 完成前运行 `python3 scripts/context-kg/scripts/context_kg_lint.py ./context-kg` 与 `git diff --check`。

## 相关页面

- [Context-KG 根索引](/index.md)
- [任务计划](/tasks/todo.md)
- [经验记录](/tasks/lessons.md)
