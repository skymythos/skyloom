---
type: Technical Design
title: AI Memory 分层与 LightRAG 边界
description: 区分 Task Working Memory、Personal Memory、Project Knowledge 与 LightRAG 数据面职责。
tags: [memory, knowledge, lightrag, scope, governance]
status: stable
updated: 2026-09-12
---

# AI Memory 分层与 LightRAG 边界

## 分层

| 层级 | 内容 | 权威 |
|---|---|---|
| Task Working Memory | 当前 Task 的消息、Stage、Attempt、Artifact 和短期摘要 | Sandbox/Runner 与 Task Snapshot |
| Personal Memory | 用户可编辑删除的长期偏好、事实和上下文 | Fusion Personal Memory PostgreSQL |
| Project Knowledge | 文档、PDF、图片、解析结果、Embedding、索引和 Recall | Fusion 治理 + LightRAG 数据面 |
| Repository Context | ADR、规范、源码事实与受审阅知识 | Git 与 `context-kg` |

这些层级不能因为都支持语义检索而混用。Personal Memory 不进入 Project Knowledge Namespace；Task 临时上下文不自动晋升为长期事实；LightRAG 的召回结果也不能绕过 Fusion 的实时授权和来源审计。

## LightRAG 边界

LightRAG 只拥有 Knowledge 文档解析、Chunk、Embedding、索引和 Namespace 内查询。它不拥有 Fusion 用户、Workspace Membership、Scope、Grant、Task、Personal Memory 或产品审计。

一个 Organization 对应一个 LightRAG 实例，每个 Knowledge Base 对应独立 canonical Namespace。浏览器、Runner 和 Sandbox 都不能直接访问 LightRAG，也不能获得其 API Key；它们只调用 Fusion 的受控 Recall 入口。

每次 Recall 都实时检查当前 Principal、Organization、Workspace、Scope 和 Grant。Task 不冻结 Knowledge Release；撤权后的下一次 Recall 立即拒绝。Control Plane 保存查询、授权决策、Namespace、命中摘要和时间等 Recall Evidence，但不复制完整索引。

## 召回与沉淀

召回结果只是带来源的候选上下文，不是自动正确的事实。Agent 输出若要沉淀为 Repository Context，仍需经过明确提炼、审阅和 Git 变更；若要沉淀为 Personal Memory，遵循独立的自动提炼、语言偏好和用户编辑删除生命周期，见 [Personal Memory ADR](/technical/adr/knowledge-save-and-chat-capture.md)。Knowledge 文档更新则创建新的数据面文档版本，索引就绪后原子切换，不要求冻结正在运行的 Task。

## 证据

- `components/control-plane/internal/knowledge/task_access.go`
- `components/control-plane/internal/knowledge/lightrag.go`
- `components/control-plane/internal/personal/`
- `ai-artifacts/zh-CN/skills/knowledge-recall/`
