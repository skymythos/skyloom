---
type: Architecture Decision
title: Sandbox Provider 进程隔离与同仓治理
description: 定义 Sandbox Provider V1 插件边界、Contrib 架构与默认实现。
tags:
- architecture
- sandbox
- provider
- plugin
- contrib
status: stable
links:
- architecture-overview
- agent-sandbox-gvisor-research
- sandbox-local-dag-runtime
- current-slice-quality-strategy
- lessons
- todo
updated: 2026-11-27
evidence_count: 8
---

# Sandbox Provider 进程隔离与同仓治理

## 决策与现行边界

Control Plane 只通过 `libraries/sandbox-lifecycle` 的窄接口与语义约束驱动沙箱，不向调度、恢复、Workspace 或 Console 暴露 Kubernetes 或云沙箱基础设施专有类型：

- **内置 Kubernetes Provider（`agent-sandbox`）**：唯一内置且唯一受支持的个人云开发机与群沙箱 Provider，实现位于独立 Go module `components/sandbox/agent-sandbox`，PodTemplate/NetworkPolicy/Secret lowering 收敛在包内私有 `internal/kubeworkload`。`--task-sandbox-provider` 只接受 `e2b`（默认且唯一），`--development-sandbox-provider` 只接受 `agent-sandbox`；已退役的 Task `agent-sandbox`、`kubernetes`、`external` 及空壳参数 `--task-sandbox-provider-protocol` 均在启动前和 Helm `validate.yaml` 拒绝。
- **外部云沙箱接入（标准 E2B）**：原进程外 gRPC `external` Provider 运行时适配器（`internal/sandbox/control/provider/v1`、UDS SecretLease 转发、`contracts/proto/fusion/provider/v1`）以及历史 `cubesandbox`/`opensandbox` 插件均已于 2026-11-18 起陆续退役并彻底清理。多集群云沙箱与微虚拟机运行时统一由控制面通过标准 E2B 协议对接，完整决策见 [Managed Agents 与标准 E2B 沙箱架构](/technical/adr/managed-agents-e2b-architecture.md)。
- **协议标识常量与目录治理**：[contracts/provider/v1/protocol.go](../../../contracts/provider/v1/protocol.go) 定义唯一的目录及 Handle 协议标识 `ProtocolVersion = "fusion.provider/v1"`。2026-10-01 保留的一次性数据库迁移（将存量 `fusion.sandbox/v1` 修复为 `fusion.provider/v1` 并递增 revision）不改变不提供其他旧协议兼容的原则。

## 核心不变量

1. **Lifecycle 与 SpecDigest 围栏**：`Provider` 只接受 `SandboxSpec + BootstrapPlan`。规范化 `SpecDigest` 是 Create 的幂等围栏：相同 ID 和摘要返回同一 `SandboxHandle`，不同摘要返回 conflict；支持的隔离级别与不变量在创建前 fail-closed。
2. **Installation fencing**：每个远端资源、Handle 与 List/Recover 都绑定 `InstallationID`，orphan cleanup 与恢复扫描严禁跨安装作用于非匹配资源。
3. **RunnerAccess 与 SecretLeaseBroker**：通过 direct URL 或控制面可达入口连接 Runner，Secret 只以短生命周期、受 audience 约束且支持 `PrepareBatch` / `CommitBatch` / `AbortBatch` 原子两阶段消费的 `SecretLeaseRef` 经 `SecretLeaseBroker` 受控颁发与撤销，严禁以明文环境变量进入 Handle、事件、日志或浏览器。
4. **单向依赖门禁**：`scripts/check-provider-boundaries.py` 与 `scripts/check-component-boundaries.sh` 禁止核心业务包直接导入 `agent-sandbox`（仅组合根装配），并禁止 `cubesandbox` / `opensandbox` 目录或厂商 SDK 重新引入。

## 历史与取代关系

- 2026-09-30 移除旧直接 Pod 恢复（`legacypod`、`RecoveringAdapter`）并收敛到 Kubernetes Agent Sandbox。
- 2026-11-18 ~ 2026-11-21 退役进程外 gRPC Provider V1 与 `cubesandbox` / `opensandbox`，移除已废弃 proto/conformance、`RemoteProvider`、UDS broker 及空壳 `--task-sandbox-provider-protocol` 参数；已撤回的跨运行时 V2 草案已在 Git 历史归档（不再作为现行承诺）。

## 证据

- 核心生命周期合同：`libraries/sandbox-lifecycle/runtime.go`、`libraries/sandbox-lifecycle/contract_v1.go`、`libraries/sandbox-lifecycle/secretlease.go`
- 唯一协议标识常量：`contracts/provider/v1/protocol.go`
- 内置 Kubernetes 实现：`components/sandbox/agent-sandbox/adapter.go`、`components/sandbox/agent-sandbox/internal/kubeworkload`
- 组合根装配与启动校验：`components/control-plane/internal/bootstrap/application/main.go`、`components/control-plane/internal/bootstrap/application/sandbox_provider_selection.go`
- 本地 gVisor 与 Agent Sandbox 调研：[Agent Sandbox 与 gVisor 在 OrbStack ARM64 的部署调研](/technical/agent-sandbox-gvisor-research.md)
- 质量边界：[当前纵向切片质量策略与验证边界](/quality/current-slice-quality-strategy.md)

## 相关页面

- [Fusion 系统架构与技术决策地图](/technical/architecture-overview.md)
- [Managed Agents 与标准 E2B 沙箱架构](/technical/adr/managed-agents-e2b-architecture.md)
- [Component-first Monorepo 与统一 Proto Contract](/technical/adr/component-first-monorepo-architecture.md)
- [Sandbox 内 DAG 与 Stage 运行时](/technical/adr/sandbox-local-dag-runtime.md)
- [Agent Sandbox 与 gVisor 在 OrbStack ARM64 的部署调研](/technical/agent-sandbox-gvisor-research.md)
- [Sandbox 内 DAG 与 Stage 运行时](/technical/adr/sandbox-local-dag-runtime.md)
- [当前纵向切片质量策略与验证边界](/quality/current-slice-quality-strategy.md)
- [经验记录](/tasks/lessons.md)
- [企业级 Agent 工程闭环产品推演](/tasks/todo.md)

## 实际合同的生成与兼容门禁

`make proto-check` 与 Provider CI 检查实际 `fusion.provider.v1` 的格式、lint、生成漂移和迁移前描述符基线。生成检查使用独立临时目录，缺失、过期和多余文件均返回非零且不改写工作区；负向夹具验证退出码与只读性。为了保留现行 RPC/枚举名称，只对该 IDL 豁免四条 Buf 命名规则。

`fusion.sandbox.v1` 为 deprecated 历史草案，不能替代当前 Provider 接口，边界门禁拒绝新增运行时 import。旧 Go alias 仅服务外部源码迁移，待使用者完成迁移并确认发布窗口后删除；不保留重复服务实现，也不新增 V2。
