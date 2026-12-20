---
type: Technical Proposal
title: Fusion Agent Memory 原生虚文件记忆架构（Route A）
description: 采用零向量、零 pgvector 的 Go 内嵌引擎与 PostgreSQL fusion_agent_memory schema，统一管理分层树形记忆与 Base Share 三层隐私隔离。
tags: [memory, fusion-agent-memory, postgres, architecture]
status: stable
updated: 2026-12-07
---

# Fusion Agent Memory 原生虚文件记忆架构（Route A）

## 核心选型

彻底退役外置 Python Mem0 与 `pgvector` 向量依赖，转为控制面同进程 Go 原生引擎（`libraries/memory/store`、`internal/memory/storepg`、`internal/memory/engine`），基于 PostgreSQL `fusion_agent_memory` schema 存储虚文件系统（VFS）文档与树形索引（`L0` 摘要 / `L1` `index.md` / `L2` 完整正文）。

## 关键机制

1. **零向量多路检索与中文 CJK 分词**：写入期通过 Go 分词器生成标准英文/数字 token 与 CJK bigram，写入 PostgreSQL `GENERATED ALWAYS AS (...) STORED TSVECTOR` 列，配合 Partial GIN 索引（仅索引活跃未过期行）与 LRU 核心树缓存，支持 RRF 融合排序与 L1 单步路由召回。
2. **Base Share 三层隐私防火墙**：严格区分 L1 Owner 私有层、L2 Shared Base 受控共享层与 L3 Working Mount；个人私有（`personal`）绝对禁止进入公开/共享挂载，组群记忆禁止回流 Owner 私有池；人工与自动升级经 `EvidenceGrounding` 与审批门槛保护。
3. **三段式无锁慢压缩（Slow Compaction）**：Phase 1 短事务读取 + PG Advisory Lock 防并发 -> Phase 2 释放连接后通过 `chatbridge.PlatformChatClient` 调用平台默认模型提炼 -> Phase 3 短事务CAS 提交与历史版本串联（`superseded_by`），彻底避免长事务占锁 PG。
4. **Sandbox 只读浏览与物化**：控制面将作用域虚文件树快照物化到工作目录 `.fusion/memory/<mountAlias>/<virtualPath>`，并在 Sandbox 内提供 `skymythos memory ls|read|search` CLI 供运行时渐进读取。
5. **存量迁移**：通过 `fusion-migrate-agent-memory`（`internal/memory/migrator`）实施策略 B 只读扫描迁移，保留原 UUID 与变更历史。

## 相关页面

- [采用 Fusion Agent Memory 取代 Mem0](/technical/adr/fusion-agent-memory.md)
- [记忆运行合同](/technical/memory-runtime-contract.md)
- [Agent Memory 运行手册](/technical/operations/agent-memory-runtime.md)
- [Agent Memory 运行时验证](/quality/agent-memory-runtime.md)
