---
type: Architecture Decision
title: 采用原生 Go Fusion Agent Memory 并彻底退役 Mem0
description: 在控制面同进程内以 PostgreSQL STORED TSVECTOR 与虚文件分层树替代 Mem0 与 pgvector，保持单体单进程部署并复用平台模型配置。
tags: [adr, memory, fusion-agent-memory, postgres]
status: stable
updated: 2026-12-07
---

# 采用原生 Go Fusion Agent Memory 并彻底退役 Mem0

## 背景

此前控制面容器内通过 `supervisor.py` 同容器监管 Python Mem0 进程，依赖 `pgvector` 与独立 `FUSION_MEM0_*` / `mem0-token` 运维契约。该架构引入 Python 运行时耦合、跨进程通信开销与 Embedding 维度漂移风险。

## 决策

1. **完全移除 Mem0**：物理删除 `libraries/memory/mem0`、`deploy/mem0`、`deploy/control-plane/supervisor.py` 及所有 `FUSION_MEM0_*`、`mem0-token` 与 Mem0 Helm/脚本配置，控制面恢复为 `/usr/bin/tini -- /app/fusion-control-plane` 单二进制进程。
2. **原生 Go + PostgreSQL `fusion_agent_memory`**：由 `internal/memory/storepg` 维护 `fusion_agent_memory` 独立 schema 与 Partial GIN 全文索引，结合 `libraries/memory/store` / `memstore` / `projectmemory` 抽象接口。
3. **复用平台模型网关**：慢压缩与 L1 路由直接通过进程内 `chatbridge.PlatformChatClient`（携带 `X-Fusion-Platform-Model`）调用平台网关默认模型，无需第二套模型凭据或向量 Embedding 模型。
4. **隐私与作用域隔离**：以 `engine.ResolveMemoryChain` 与三层防火墙边界保证个人、项目、群聊、角色与员工作用域隔离，并在 `autopilot` 与 Sandbox Snapshot 中强制执行只读物化与权限检查。

## 后果

- 控制面镜像、Helm 模板与本地启动链路大幅简化，不再依赖 Python 虚拟环境或 `pgvector` 扩展。
- 存量历史 Mem0 数据通过离线只读工具 `fusion-migrate-agent-memory` 平滑导入。

## 相关页面

- [Fusion Agent Memory 技术方案](/technical/proposals/fusion-agent-memory.md)
- [记忆运行合同](/technical/memory-runtime-contract.md)
- [Agent Memory 运行手册](/technical/operations/agent-memory-runtime.md)
- [Agent Memory 运行时验证](/quality/agent-memory-runtime.md)
