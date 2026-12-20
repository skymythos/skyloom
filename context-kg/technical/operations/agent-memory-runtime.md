---
type: Operations Manual
title: Agent Memory PostgreSQL 运行手册
description: 说明原生记忆开关、project-memory-master Secret、fusion_agent_memory schema 初始化与存量数据迁移操作边界。
tags: [operations, memory, fusion-agent-memory, postgres]
status: stable
updated: 2026-12-07
---

# Agent Memory PostgreSQL 运行手册

对应架构决策 [采用原生 Go Fusion Agent Memory](/technical/adr/fusion-agent-memory.md)。

## 运行时配置

- **开关**：`FUSION_MEMORY_ENABLED`（默认 `"true"`；Helm 通过 `memory.enabled` 注入）。不再支持 `FUSION_MEM0_*` 或 `MEM0_*`。
- **凭据**：`memory.existingSecret` 仅需包含 `project-memory-master`（供 `:8085` 项目记忆主密钥与加密签名使用），已移除 `mem0-token`。
- **数据库 Schema**：控制面启动时由 `storepg.EnsureSchema` 自动在控制面 PostgreSQL 实例创建并迁移 `fusion_agent_memory` schema（零 `pgvector` 扩展依赖）。
- **模型依赖**：慢压缩与单步树路由直接复用平台网关默认聊天模型（`chatbridge.PlatformChatClient`）；未配置默认模型时记忆写入保持 fast-write 原文档与基础检索可用，后台慢压缩跳过并在健康状态暴露原因。

## 存量迁移（策略 B）

当旧环境曾写入遗留 `fusion_memory` 表时，在升级或迁移窗口运行只读扫描导入工具：

```bash
fusion-migrate-agent-memory \
  --database-url "$FUSION_DATABASE_URL" \
  [--dry-run]
```

- 默认仅扫描并按新分词规则重建 `tokens_tsv`，保留原记录 UUID 与 `superseded_by` 历史链表；
- 对 `groupchat` 与已批准 `automation` 记录自动跳过二次压缩，避免篡改已定稿事实。

## 健康检查与回滚边界

- 控制面 `/healthz` 与记忆就绪探针直接调用 `store.Health` 验证 `fusion_agent_memory` 可写可读，不再探活外部 Python 进程。
- 物理移除 Mem0 后不允许在 `controlPlane.extraEnv` 注入已废弃 `FUSION_MEM0_*` 变量，Helm `validate.yaml` 会显式阻断。

## 相关页面

- [采用原生 Go Fusion Agent Memory](/technical/adr/fusion-agent-memory.md)
- [Agent Memory 运行时验证](/quality/agent-memory-runtime.md)
