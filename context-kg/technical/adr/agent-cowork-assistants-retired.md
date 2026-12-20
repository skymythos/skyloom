---
type: Architecture Decision
title: 停用 Agent Cowork 助手，由 Fusion Bot 替代
description: Agent Cowork 助手退出产品；编排自己持有群绑定和定时；Worker 不再承载助手会话。
tags: [automation, worker, fusion-bot, lark, fusion-agents]
status: stable
updated: 2026-10-09
---

# 停用 Agent Cowork 助手，由 Fusion Bot 替代

## 背景

Agent Cowork 助手（下文称“助手”）是工作区级的 Agent。一个助手有服务身份、群绑定、例行任务、记忆和额度。助手的多轮会话在工作区的 Worker 中运行。Worker 是每个工作区的数据面执行服务。

Fusion Bot 已经提供平台级的对话、群协作和个人执行。助手与 Fusion Bot 有两套对话入口、两套身份和两套会话运行时。编排（Fusion Agents 流程）的群结果投递和定时也依赖助手：群绑定必须指向助手，定时编排的调和器必须与例行任务一起运行。

## 决策

- 助手退出产品。对话和群协作只使用 Fusion Bot。
- 编排自己持有群绑定和定时。群绑定属于工作区，由工作区管理员创建，不需要助手。定时编排的 CronJob 由编排调和器维护，不依赖例行任务。
- Worker 只运行编排的 Run，并提供模型列表。Worker 不再承载助手会话，删除 `/automation/agent-sessions/*` 路由和会话专用配置。Worker 的健康检查只依赖运行服务。
- 开发机的原生会话运行时不变。它继续服务 Fusion Bot。

## 后果

- 控制面不再调用 Worker 的会话路由。Worker 与控制面之间不再需要共同的会话代次。
- 助手的服务身份、记忆、额度和例行任务随助手一起删除。编排的事件来源、Webhook 和定时继续工作。
- 升级后，已有的助手会话和例行任务不再执行。Worker 数据卷中的旧会话目录不再使用，也不自动删除。

## 被否方案

- 保留助手，只隐藏入口：两套会话运行时和身份继续需要维护，隐藏的执行路径仍然可达。
- 把助手迁移为 Fusion Bot 的一种角色：助手的数据模型（服务身份、群绑定、例行任务）与 Fusion Bot 的个人执行模型不一致，迁移成本高于直接停用。
