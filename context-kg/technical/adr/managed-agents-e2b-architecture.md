---
type: Architecture Decision
title: Managed Agents 与标准 E2B 沙箱架构
description: 采用控制面原生 Agent-Out-of-Sandbox 编排与标准 E2B 协议统一对接多集群云沙箱，退役进程外 gRPC Sandbox Provider。
tags: [architecture, managed-agents, e2b, openkruise, microvm, security, transcript]
status: stable
updated: 2026-11-27
sources:
  - resource: ../../../libraries/e2bclient/client.go
    title: 标准 E2B Rest & Envd 客户端库
  - resource: ../../../libraries/transcriptstore/s3_sink.go
    title: S3 zstd Transcript 存储与生命周期管理
  - resource: ../../../components/control-plane/internal/sandbox/e2bpool/pool.go
    title: E2B 多集群连接池与 AEAD Envd Token 持久化
  - resource: ../../../components/control-plane/internal/execution/managed/orchestrator.go
    title: Agent-Out-of-Sandbox Managed Orchestrator 与 ModelProxy
  - resource: ../../../components/control-plane/internal/bot/task/managedrunner/client.go
    title: Managed Task Adapter、Strict YAML 解析与 Live SSE 消费
  - resource: ../../../components/control-plane/internal/agents/managedworker/worker.go
    title: Managed Automation Worker 与子任务终态回调
  - resource: ../../../components/control-plane/internal/bootstrap/application/managed_e2b.go
    title: Control Plane Managed E2B 运行时装配入口
---

# Managed Agents 与标准 E2B 沙箱架构

## 背景与决策

早期 Fusion 通过 `contracts/proto/fusion/provider/v1` 为 OpenSandbox、CubeSandbox 等外部云沙箱维护进程外 gRPC 适配器和 UDS SecretLease 转发，同时把 LLM Agent 进程放在沙箱内部运行，带来了多仓库适配器维护成本、冷启动开销及凭据进沙箱的风险。

2026-11-18 正式确立新的双层架构，并全面退役控制面 `external` Task Sandbox Provider：

1. **计算形态反转（Agent-Out-of-Sandbox）**：ACP Harness、LLM 对话循环、YAML 多阶段编排（`WorkNodes` DAG）、`UnitGate` 自愈循环、人工审批状态机、子任务派发（`ChildTaskSpec`）与 Git 治理全部留在无状态可扩展的 Control Plane Pod 内（`internal/execution/managed`）。远端沙箱只运行轻量标准执行面（Shell、文件 I/O、Git CLI 与端口预览），不再承担业务状态权威。
2. **协议收敛为标准 E2B 兼容接口**：Control Plane 通过 `libraries/e2bclient` 对接所有暴露标准 E2B 控制面与 `envd` 数据面的运行时后端，涵盖 **OpenKruise Agents（`sandbox-manager`）**、标准 E2B 托管集群、Firecracker / Kata MicroVM 与自建兼容网关，不再为新云沙箱厂商编写定制 gRPC Provider 插件。
3. **内置 Agent Sandbox 与 E2B 分工**：
   - `Task Flow` 与 `Automations` 统一使用标准 `e2b` 多集群池路由执行（`--task-sandbox-provider=e2b`，Control Plane 始终启用 Managed E2B）；`agent-sandbox` 任务/Automation 回退路径已于 2026-11-27 彻底下线，前后端目录准入禁止将 `fusion-agent-sandbox` 集群绑定到 Task Flow 或 Automations，存量环境升级时由 `MaterializeMountedClusters` 幂等迁移残留绑定。两者均支持静态多集群配置及通过 Sandbox Cluster 目录动态接入外部标准 E2B 集群或 E2B 适配网关（如 OpenKruise Agents、CubeSandbox E2B 网关、Firecracker / Kata 与云端 E2B）。
   - `SkyBot` 个人持久化开发机（`development-sandbox-provider`）与群沙箱继续使用内置 `Kubernetes Agent Sandbox`（容器 Pod + 独立 PVC，保留停机保盘、升降配与无损镜像升级语义）。
   - 进程外 `external` provider（`internal/sandbox/control/provider/v1`、`sandbox_attachment`、UDS lease 文件）以及 Task/Automation 的 `agent-sandbox` 运行路径正式退役。

## 核心架构契约

```text
Console / Lark / Automation Trigger
  │
  ├──▶ SkyBot 个人持久开发机 ──▶ Kubernetes Agent Sandbox (内置容器 Pod + 独立 PVC)
  │
  ▼
Control Plane Pod (Stateless, Horizontal Scale)
  ├─ managed.Orchestrator (PostgreSQL: managed_runs / sandbox_incarnation / cursor_seq)
  ├─ managed.ModelProxy  (/internal/managed-llm/{fmg_token}/... -> 真实 LLM API Key)
  ├─ managed.PreviewProxy (/internal/e2b-preview/{cluster}/{sbx}/{port}/... HTTP + WS 101)
  ├─ managed.LivePeer    (/internal/managed-live 跨副本 SSE 中继 + S3 回放兜底)
  ├─ e2bpool.Controller  (Sandbox 预热池、目录多集群同步、AEAD e2b_sandbox_tokens)
  └─ transcriptstore     (S3 zstd 分段归档 + 30 天 Bucket Lifecycle + 大产物 Presign PUT)
  │
  │  Standard E2B Control & envd Data Plane (X-E2B-API-Key + EnvdAccessToken + TraceContext)
  ▼
Multi-Cluster E2B Backends
  ├─ e2b-task-pool       (Task Flow 多阶段 DAG / OpenKruise SandboxSet / 兼容 E2B 网关)
  └─ e2b-automation-pool (Automations / Role Bot 隔离执行，支持按运行目录切换多集群)
```

### 1. 零信任凭据隔离（ModelProxy 与 Envd AEAD）

- 所有沙箱内仅注入指向控制面 `/internal/managed-llm/{fmg_<32hex>}/` 的临时基址与一次性租约 Token；真实上游 LLM API Key 永不进入沙箱环境变量、命令行或磁盘，由 `managed.ModelProxy` 在代理转发前校验租约、剥离沙箱认证头并注入真实密钥、流式计量 `InputTokens`/`OutputTokens`， turn 结束即吊销。
- 沙箱 `envd` 访问令牌加密存储在 PostgreSQL `e2b_sandbox_tokens`（使用平台加密密钥 `in.keyProvider` 做 AEAD 封印），保证控制面 Pod 重启后 `ResolveEnvdTarget` 可恢复路由，并在沙箱销毁时 `ForgetSandbox` 清理。

### 2. 无状态停靠、唤醒与跨副本观测

- **停靠零沙箱计费**：当流程进入人工审批或 `session/request_input` 等待时，支持 pause 的后端执行挂起，不支持 pause 的后端自动导出 Git Bundle / 状态归档至 S3 后释放云沙箱；用户恢复时（`ResumeWithInput`）按递增 `sandbox_incarnation` 在目标池幂等重建（`e2bclient.EnsureSandbox`）并还原工作区。
- **PostgreSQL + S3 权威投影**：运行状态与游标持久化在 PostgreSQL（`managed_runs`），完整对话/输出按块以 `application/zstd` 写入 S3，超过 `16 MiB` 的大构建产物通过 `PresignArtifactPut` + `HeadObject` 校验直传对象存储；默认自动配置 30 天 S3 Lifecycle 过期规则（`FUSION_MANAGED_TRANSCRIPT_RETENTION_DAYS`）。
- **跨副本 Live SSE**：`WorkerID` 编码控制面副本地址，订阅命中非当前持有副本时自动通过内部端点 `/internal/managed-live` 透明中继 SSE，已完成或已迁移 Run 则从 S3 日志无损回放。

### 3. 可观测性与质量隔离

- 复用 GreptimeDB `observabilityrun.Service` 记录全链路 Run 与节点状态，并在跨暂停/恢复重构的沙箱调用链间通过 OpenTelemetry `trace.Link` 串联。
- 边界脚本（`scripts/check-provider-boundaries.py`、`scripts/check-component-boundaries.sh`）强制隔离已退役外部插件路径，并禁止核心领域包反向依赖组件或云厂商专有 SDK。

## 验证边界

- **源码与单测证明**：已完成 `e2bclient`、`transcriptstore`、`e2bpool`、`managed`、`managedrunner`、`managedworker`、`bootstrap` 的 `-race` 单元测试与 `golangci-lint`、Helm Chart 渲染及边界门禁检查。
- **集群部署与业务 E2E**：OrbStack 实机部署拓扑与验收见 [OpenKruise Agents 与标准 E2B 部署运维](/technical/operations/openkruise-agents-e2b-deployment.md)；云端 Firecracker/Kata 硬件虚拟化多节点隔离仍需独立云环境压测验收。

## 相关页面

- [Sandbox Provider 进程隔离与同仓治理](/technical/adr/sandbox-provider-plugin-architecture.md)
- [Agent Runner 能力归属、运行生命周期与 Automation 命名](/technical/adr/agent-runner-module-boundaries.md)
- [OpenKruise Agents 与标准 E2B 部署运维](/technical/operations/openkruise-agents-e2b-deployment.md)
- [Fusion 可观测性完整技术方案](/technical/adr/task-agent-observability.md)
