---
type: Operational Runbook
title: OpenKruise Agents 与标准 E2B 部署运维
description: 记录 OpenKruise Agents 前置安装、Helm managedAgents.e2b 与 SandboxSet 预热池配置、排障及回滚方法。
tags: [operations, openkruise, e2b, helm, warm-pool, orbstack, runbook]
status: stable
updated: 2026-11-27
sources:
  - resource: ../../../deploy/prerequisites/openkruise-agents/install-openkruise-agents.sh
    title: OpenKruise Agents 幂等安装脚本
  - resource: ../../../deploy/prerequisites/openkruise-agents/README.md
    title: OpenKruise Agents 安装说明与配置样例
  - resource: ../../../deploy/helm/fusion-harness/templates/e2b-warm-pools.yaml
    title: Fusion E2B SandboxSet 预热池 Helm 模板
  - resource: ../../../deploy/helm/fusion-harness/templates/core.yaml
    title: Control Plane Managed E2B 环境变量与密钥挂载
---

# OpenKruise Agents 与标准 E2B 部署运维

## 1. 前置安装

1. 部署 OpenKruise Agents（`agents-sandbox-controller` + `agents-sandbox-manager` E2B 网关，默认 版本 `0.6.0` 到 `sandbox-system`）：

```sh
./deploy/prerequisites/openkruise-agents/install-openkruise-agents.sh \
  --kube-context orbstack \
  --version 0.6.0 \
  --e2b-domain e2b.local
```

2. 确认 CRD、Controller 与 E2B 网关 Service 就绪：

```sh
kubectl --context orbstack get deploy,svc -n sandbox-system
kubectl --context orbstack rollout status deployment/agents-sandbox-controller deployment/agents-sandbox-manager -n sandbox-system
```

3. 在 Fusion 发布命名空间创建 E2B API Key Secret（禁止把凭据写进 Git 或明文输出到日志）：

```sh
kubectl --context orbstack create secret generic fusion-e2b-credentials \
  -n fusion-maas-review \
  --from-file=api-key=/path/to/e2b-team-api-key
```

## 2. Fusion Helm 配置与预热池

在私有/站点 values 覆盖文件中配置标准 E2B 接入地址与 `SandboxSet` 预热池（`sandbox.taskProvider.type: e2b` 与 `managedAgents.e2b.enabled: true` 现为默认且唯一受支持的 Task Flow / Automations 运行模式；Chart 拒绝 `agent-sandbox`、`kubernetes`、`external` 或 `managedAgents.e2b.enabled: false`）：

- `sandbox.taskProvider.type: e2b`（默认；禁止使用已下线的 `agent-sandbox`、`kubernetes` 或已退役的 `external`）
- `managedAgents.e2b.enabled: true`（默认且强制开启）
- `managedAgents.e2b.apiURL`: 集群内 `http://sandbox-manager.sandbox-system.svc.cluster.local:8080`
- `managedAgents.e2b.dataProxyAddr`: `sandbox-gateway.sandbox-system.svc.cluster.local:7788`（本地 ClusterIP 使用 `dataScheme: http`）
- `managedAgents.e2b.existingSecret`: 指向只含 `api-key` 的 Secret，挂载到 `/var/run/secrets/fusion-e2b/api-key`
- `managedAgents.e2b.transcriptRetentionDays`: 默认 `30`（设为 `0` 可关闭自动 `PutBucketLifecycleConfiguration`）
- `managedAgents.e2b.warmPools`: 开启 `enabled: true` 后，Chart 在发布命名空间渲染 `taskTemplateID` 与 `agentsTemplateID` 两个 `agents.kruise.io/v1alpha1` `SandboxSet`，并继承全局 `images.runtime` 与 `images.pullSecrets`。

> [!NOTE]
> 从手工预创建的同名 `SandboxSet` 迁移至 Helm `warmPools.enabled=true` 前，先删除旧的无 Helm 管理标签的 `SandboxSet`，避免 Helm Ownership 冲突；切勿删改数据库、Redis、GreptimeDB 或 Ministack 的 PVC。

## 3. 常见故障排查

| 现象 | 排查要点 | 处理建议 |
| --- | --- | --- |
| 启动报 `load Managed E2B config: FUSION_MANAGED_E2B_API_URL is required for Managed E2B` 或 `FUSION_MANAGED_E2B_ENABLED=false is retired` | 部署未配置 `managedAgents.e2b.apiURL` 或残留 `FUSION_MANAGED_E2B_ENABLED=false` | 补全 `managedAgents.e2b.apiURL` 与 `existingSecret`，并移除显式关闭开关 |
| 沙箱创建成功但 envd 健康检查失败 | `dataProxyAddr`/`dataScheme` 与集群网路不一致或 `e2b_sandbox_tokens` 无解密密钥 | 检查 `FUSION_MANAGED_E2B_DATA_PROXY_ADDR`、网关端口 `7788` 与平台加密密钥 |
| 冷启动耗时较长 | 目标 `SandboxSet` 就绪副本为 0 或镜像未预拉取 | 检查 `kubectl get sandboxset -n <ns>` 的 `AVAILABLE` 与 Pod 拉取事件 |
| 停靠后旧沙箱未复用而是重建 | 所在 E2B 集群配置 `supportsPause=false` | 预期行为：系统导出 Git Bundle 至 S3 后释放沙箱，恢复时递增 `sandbox_incarnation` |
| S3 启动告警 `apply managed transcript S3 lifecycle rule` | 兼容 S3 实现暂不支持 bucket lifecycle API | 仅记录 Warn 不阻塞启动，可设 `transcriptRetentionDays: 0` |

## 4. 安全回滚

Task Flow 与 Automations 的内置 `agent-sandbox` 路径已彻底下线，不再支持回退到 `sandbox.taskProvider.type=agent-sandbox` 或 `managedAgents.e2b.enabled=false`。如需将运行环境回滚到上一个已知可用版本：

1. 将 `images.controlPlane`、`images.runtime` 与 `managedAgents.e2b`（如 `apiURL`、`warmPools.enabled: false` 等池配置）恢复为上一个稳定版本；
2. 保持 `sandbox.taskProvider.type: e2b`、`managedAgents.e2b.enabled: true` 与 `sandbox.developmentProvider.type: agent-sandbox`；
3. 按原安装全套 `-f` 参数执行 `helm upgrade`（不带 `--force` / 不删 PVC）。已落库的 PostgreSQL `managed_runs` 与 S3 Transcript 历史数据保留不删。

## 相关页面

- [Managed Agents 与标准 E2B 沙箱架构](/technical/adr/managed-agents-e2b-architecture.md)
- [OrbStack 服务部署 SOP](/technical/operations/local-orbstack-service-deployment-sop.md)
