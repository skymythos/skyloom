---
type: Architecture Decision
title: Pi 原生运行时
description: 使用 Pi 1.4.0 原生 CLI 和 Fusion ACP 桥，不加载 SoL-Pi。
tags: [pi, acp, workflow]
status: stable
updated: 2026-11-04
sources:
  - resource: https://github.com/earendil-works/pi/releases/tag/v1.4.0
    title: Pi 1.4.0 发布记录
  - resource: ../../../libraries/agentruntime/npm/pi-acp/README.md
    title: ACP 桥配置、权限与验证入口
  - resource: /libraries/piconfig/config.go
    title: 平台模型配置生成
---

# Pi 原生运行时

## 决策与理由

平台固定 Pi 1.4.0，通过原生 `pi --mode rpc` 执行 Chat 与 Workflow WorkNode；Fusion ACP 桥只转换协议，不创建 SDK Agent，也不保留执行回退。移除 SoL-Pi 默认扩展及源码供应链，解除其 peer 版本约束。文件编辑和命令验证改用原生工具分次调用，上下文压缩交给 Pi；工具轮次、上下文量和成本变化尚未量化。

Workflow 由现有 Planner 规划、Runner 调度，Pi 在平台管理的云 Sandbox 内执行已下发节点；能力与模型按执行绑定冻结，见 [原生 Harness 纳管](../native-harness-unification.md)。执行范围遵循 [云 Sandbox 唯一执行模式](cloud-sandbox-only-execution.md)。

## 所有权与边界

平台模型来自已授权目录、Profile 和冻结 ModelLock；仅投影真实 ID、端点、协议与已声明的上下文／最大输出能力。缺失能力必须拒绝，不采用猜测值。Key 仅通过环境引用，私有配置目录与文件沿用权限隔离。平台受管 CLI 禁止发现项目扩展及原生 MCP，显式加载 Fusion 桥；MCP 通过授权 ACP 会话接线，凭据留在宿主。

平台冻结字段不能由 WorkNode 覆盖，依赖或权限缺失时明确不可用。适配器保留的 `local_cli` 配置模式不代表 Fusion 开放个人机器接入；旧本机目标不得静默转成云端任务或重新执行。

所有工具经过 ACP permission；拒绝或权限传输失败不得产生工具副作用。只读 plan 限制写入、执行与未经明确授权的 MCP 查询；Fusion 继续负责 DAG、产物 gate 与恢复。桥等待 `agent_settled`、校验 stopReason 并刷新通知后结束 Turn；取消传给模型与 MCP，退出和失败不得返回成功。

同一 Conversation 不跨协议恢复历史；同协议新 Turn 可显式换模型。Workflow 每 Attempt 独立运行；既有会话数据保留，不因卸载扩展删除归档。

## 验证与后果

原生 CLI、本地模拟 provider、配置生成与权限回归分别验证协议合同，不能代替真实 provider、历史 SoL-Pi 会话跨版本恢复、完整镜像构建和部署业务验收。本决策取代默认 SoL-Pi 方案；继续绑定 SoL-Pi 的备选方案因版本耦合与额外维护成本被否决。

- [历史调研](/technical/research/pi-sol-pi-runtime-integration.md)
- [ACP Workflow 合同](acp-stage-agent-runtime-and-runner-state.md)
- [开发机 CLI Profile](development-agent-cli-profile-and-materialization.md)
