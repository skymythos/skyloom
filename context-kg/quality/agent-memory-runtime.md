---
type: Verification Report
title: Agent Memory 原生引擎验证报告
description: 记录 fusion_agent_memory 在真实 PostgreSQL、Go 单元测试、Sandbox CLI、OpenAPI/Console 与容器边界上的实测证据与环境限制。
tags: [quality, verification, memory, fusion-agent-memory]
status: stable
updated: 2026-12-07
---

# Agent Memory 原生引擎验证报告

对应决策 [采用原生 Go Fusion Agent Memory](/technical/adr/fusion-agent-memory.md) 与 [Agent Memory 运行手册](/technical/operations/agent-memory-runtime.md)。

## 已验证证据范围

1. **存储层与真实 PostgreSQL 事务/竞态**：`libraries/memory/{store,memstore,storetest,projectmemory}`、`internal/memory/storepg`、`internal/memory/migrator` 与 `cmd/fusion-migrate-agent-memory` 在本地 PostgreSQL 实库通过 `-race` 验证，覆盖虚文件 CRUD、CJK 分词与 Partial GIN 检索、版本历史、并发冲突检测及策略 B 迁移。
2. **原生引擎、防火墙与模型桥接**：`internal/memory/{engine,eval}`、`internal/model/chatbridge` 与 `internal/agents/autopilot` 通过 `-race` 测试，覆盖 Base Share 三层隐私防火墙、`PlatformChatClient` 模型与密钥轮换、`CoreCache` 与三段式慢压缩流程。
3. **Sandbox 物化与 CLI**：`internal/platformcli`、`internal/execution/managed` 与 `components/agent-runner` 验证 `.fusion/memory/` 快照导出与 `skymythos memory ls|read|search` 命令契约。
4. **OpenAPI 与 Console UI**：`make openapi-check`、Console UI i18n/lint（`pnpm --dir components/console/web check`）、Vitest 与生产构建通过，设置页 `source: "native"` 与枚举契约一致。
5. **Mem0 物理移除与边界门禁**：`scripts/check-component-boundaries.sh` 与 `deploy/helm/test-chart.py`、`deploy/tests/test-agents-e2e-fake-llm.py`、`scripts/local-verify/seed_test.py` 通过，确认零 Mem0 残留且单进程 `tini` 边界受门禁保护。

## 未验证与环境限制（如实披露）

- **宿主机 PL/pgSQL 扩展库版本差异**：当前本地测试机 PostgreSQL 运行 `16.15_1` 而 Homebrew 路径指向 `16.16` `plpgsql.dylib`，导致与本次无关的遗留 PL/pgSQL 触发器/迁移测试（如 `groupchat/memory_errors_test.go` 个别触发器用例、`identity.OpenPostgres` 等）在本机无法执行；纯 SQL 记忆核心包不受影响且已全部实测通过。
- **集群 E2E 与真实容器镜像运行**：真实 Kubernetes/Kind 集群部署及多端 SaaS 闭环尚未在本分支执行真实镜像运行验收。

## 相关页面

- [Fusion Agent Memory 技术方案](/technical/proposals/fusion-agent-memory.md)
- [Agent Memory 运行手册](/technical/operations/agent-memory-runtime.md)
