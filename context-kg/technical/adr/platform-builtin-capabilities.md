---
type: Architecture Decision
title: 平台内置能力始终可用，不设开关
description: 平台内置业务能力通过直连工具与内置 CLI 始终可用，不设置额外启用开关，官方远端服务的企业策略各自生效。
tags: [cli, mcp, knowledge, platform, authorization, 内置, 权限]
status: stable
updated: 2026-12-06
sources:
  - resource: ../../../components/control-plane/internal/asset/library/builtin_policy.go
    title: 官方远端服务的企业策略边界
  - resource: ../../../components/control-plane/internal/bootstrap/application/builtin_agent_tool_policy.go
    title: 平台工具及查询别名的发布授权
---

# 平台内置能力始终可用，不设开关

## 背景

统一的 MCP 企业开放策略曾同时限制平台业务能力与官方远端服务。缺少开放记录时，知识库页面已有可检索内容，助手却拿不到检索工具。用户明确要求内置功能只有开启、始终可用，不设置代码开关或开关管理；后续平台知识、任务与项目进一步收敛为内置 `skymythos` CLI 与 System Skill，完全移出 Marketplace MCP 目录。

## 决策

平台内置的知识、任务和项目能力随产品始终提供：SkyBot 对话直接装配运行时业务工具，Workflow 与 Managed E2B 沙箱自动注入 `skymythos` CLI、访问凭据与对应 System Skill。三者不设置可配置的启停开关，不依赖持久开放策略或环境清单配置，也不再作为 `builtin_mcp` 上架市场。

平台直接工具、查询别名与 Platform CLI 端点使用同一域内授权边界。当前用户身份、Workspace 成员关系、知识库与文档访问权限与版本校验仍逐次在控制面验证；内置能力始终提供，具体资源访问权由对应业务授权决定。

Context7、GitHub、Linear、Jira 等官方远端预设继续通过 Marketplace 与 MCP Gateway 提供，并继续遵守企业开放策略（`/internal/v1/builtin-mcp-policy`）、个人 OAuth 授权及连接限制；其策略缺失、关闭或读取失败仍拒绝调用。

## 后果与取舍

移除平台内建能力的 MCP 开关与市场条目，保留官方远端 MCP 企业策略表与 API；历史被移除的内建业务 MCP 绑定与遗留策略记录通过幂等迁移清理。未采用保留伪 MCP 条目并默认全开的方案，因为那样仍会在市场与流程环境里制造冗余开关概念和占位发布信息。

本决定替代原内置 MCP 统一默认关闭的决定，并与 [平台内置业务能力采用内置 CLI 与 System Skill](platform-builtin-cli-and-system-skills.md) 共同约束平台内置能力边界；旧内容由 Git 历史追溯。
