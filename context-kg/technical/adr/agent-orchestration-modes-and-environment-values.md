---
type: Architecture Decision
title: 编排节点执行模式与环境实际值
description: Automation、Task Node 与 Task Flow 支持默认直接配置与按需雇佣 Employee 二选一互斥模式；环境只维护实际值，能力与凭据隔离保持不变。
tags: [automation, workflow, employee, environment, mcp, capabilities]
status: stable
updated: 2026-11-24
---

# 编排节点执行模式与环境实际值

## 背景

要求用户为每一个单步或多步编排先雇佣数字员工（Employee）过重；用户应可在编排节点内直接填写 Prompt、Skills、MCP 与模型，同时保留按需雇佣专业员工复用其身份、记忆与固定配置的能力，并保持工作区/个人环境隔离与凭据安全边界。

## 决定

- **直接配置 vs 雇佣员工互斥二选一（默认直接配置）**：
  - **Automation Flow**（单步与多步 DAG 各节点独立配置，支持同一 Flow 混排）：未设置 `agentRef` 时为直接配置，作者在步骤上维护 `task` 与可选 `capabilities`（`skill/<assetId>@<version>`、`mcp/<assetId>@<version>`）、`model`（空值在发布/准入时自动解析为工作区首个可用模型）与 `runtimeOverride`，冻结快照置 `rolePrompt = ""`、`prompt = task`；设置 `agentRef` 时为雇佣员工，禁用节点级 `model`/`capabilities`，由服务端冻结员工 `Instructions` 为 `rolePrompt` 与员工模型/能力，同时**保留**步骤 `task`（用于步骤指令与 `{{参数}}`/`{{步骤}}` 引用）。
  - **Task Node 与 Task Flow 内联/模板节点**：未设置 `employee` 时为直接配置，节点维护 `prompt`、`model`、`agentRuntime` 与可选 `skills`/`mcp`；设置 `employee` 时为雇佣员工，员工定义**完全替代**节点本地 `prompt`、`model`、`agentRuntime`、`skills`、`mcp`、`subagents` 与局部策略覆盖。
  - 前后端与 AI Assistant 均拒绝在单节点混填互斥来源，已保存历史配置与旧环境变量引用继续兼容。
- **环境取值、可用清单与隔离边界不变**：
  - 个人默认环境归个人拥有；Automation 仅读取工作区环境，不回退个人或平台默认环境。
  - 环境只维护变量名称与实际值（敏感值加密存储，不接受新增引用链），MCP/Skill 依赖按所选明确版本解析与校验，不静默升级或隐式跨区使用。
- **Console 前端一致性**：所有入口的 `Skills` 与 `MCP` 共用同一套基于 `SelectionPopover` 的单列纵向堆叠多选器；Task Node 创建与编辑表单采用居中单列上下布局。

## 后果与被否方案

降低单步与多步直配流程门槛，同时保持员工托管与环境隔离契约。拒绝“未雇佣员工时隐式复用全局或个人配置”“单节点内允许同时填写 Employee 引用与本地模型/能力覆写”“不区分 Automation 与 Task Node 对 Employee 与节点 Prompt 的叠加/替代语义”。本轮修改基于测试与本地可控栈验证，集群部署与真实外部模型/MCP 上游验收另行进行。
