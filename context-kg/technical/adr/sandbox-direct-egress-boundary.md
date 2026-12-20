---
type: Architecture Decision
title: Sandbox 模型与 Git 直接出站边界
description: 规定 Task Sandbox 与个人开发机直接访问冻结模型和 Git 目标，同时保留平台授权、注入、生命周期及入口控制。
tags:
- architecture
- sandbox
- network
- egress
- credentials
status: stable
updated: 2026-09-12
---

# Sandbox 模型与 Git 直接出站边界

## 决策

当前阶段，Task Sandbox 和个人开发机均允许主动出站：模型运行时直接连接 Control Plane 已解析并冻结的 Gateway 地址，Git 克隆直接连接已授权仓库的目标地址。Control Plane 不再作为模型请求、流式响应或 Git 传输的强制网络代理。

Control Plane 仍是配置、授权和生命周期权威。它在创建或启动运行时解析并注入冻结的 Gateway 地址、API Key、模型/协议选择和用户 Git 凭据；继续负责 Task/开发机创建、状态、租约、平台工具、当前 RBAC、审计和运行时入口。直接出站不允许运行时自行选择未冻结模型、协议、凭据或 Git 身份，也不改变每 Turn/Task 的冻结与失败关闭合同。

本决策只放开主动出站。浏览器、Console 和外部客户端到 Sandbox 的入站仍须经既有 Gateway、Grant、认证、授权和路由边界；不因此开放任意端口、用户应用发布、NodePort 或 Pod IP 直连。Control Plane 到 Runner 的控制调用仍走 Sandbox Gateway 的受控 Relay，不能借此改为数据面直连。平台工具的授权与执行也不因网络直连而下放给模型或 Sandbox。

## 凭据与基本卫生

- Gateway API Key 与用户 Git 凭据由 Fusion 在运行期按最小接收者注入；Fusion 不主动把 Key 写入镜像、业务 Git 仓库或日志。第三方原生 CLI 的私有 HOME、缓存或会话配置可按现有 Adapter/CLI 行为保留，本 ADR 不对其是否持久化凭据作未经验证的绝对承诺。
- 运行时仍只消费 Control Plane 已冻结的地址、模型、协议和凭据 revision；重试、恢复或旧执行实例不能隐式改用新选择。
- 本轮不把域名 allowlist、出口代理、逐目标 lease、深度包检查或额外凭据隔离当作前置条件。这些安全增强保留为后续单独设计，不能倒推为当前直连已具备。

## 迁移与证据边界

NetworkPolicy、运行时装配和部署清单必须同时反映本决策。已有运行中的 Task Sandbox 与个人开发机只有在后续部署其运行程序和网络策略后才会获得该行为；修改 ADR、镜像模板或停止/启动本身不构成旧实例已升级的证据。

本 ADR 记录已确认的目标合同，不声明本轮已完成代码、测试、构建、部署或真实模型/Git 验收。

## 取代与关联

本文取代下列页面中“Task Sandbox 或个人开发机必须经 Control Plane/任务级代理才能访问模型或 Git”的网络要求；这些页面其余关于模型/协议冻结、凭据归属、平台工具、生命周期和入站 Gateway 的规定继续有效：

- [Sandbox 内 DAG 与 Stage 运行时](/technical/adr/sandbox-local-dag-runtime.md)
- [个人开发机唯一身份与持久化工作区](/technical/adr/personal-development-environment-persistence.md)
- [Workspace Agent 对话编排、Assistant 与开发机 ACP Runtime 边界](/technical/adr/workspace-agent-chat-orchestration-and-memory.md)
- [ACP Stage Agent Runtime 与 Runner 持久执行态](/technical/adr/acp-stage-agent-runtime-and-runner-state.md)
- [Sandbox Gateway Task 路由与 Pod IP 代理](/technical/adr/sandbox-gateway-task-routing.md)
