# OpenKruise Agents 前置安装（标准 E2B 沙箱数据面）

本目录提供在 Kubernetes 集群中部署 OpenKruise Agents 控制面与 E2B 兼容网关（`sandbox-manager`）的脚本与说明，用于对接 Fusion Control Plane 的 `managedAgents.e2b`（支持 Task Flow、Automations 与 E2B / Firecracker / Kata / MicroVM 多集群统一协议；SkyBot 个人持久开发机继续使用内置 Kubernetes Agent Sandbox）。

## 1. 一键安装 / 升级

默认安装 `0.6.0` 版本到 `sandbox-system` 命名空间：

```sh
./deploy/prerequisites/openkruise-agents/install-openkruise-agents.sh \
  --kube-context orbstack \
  --version 0.6.0 \
  --e2b-domain e2b.local
```

支持幂等重复执行；脚本支持 `--dry-run` 预检，且不会把凭据明文打印到标准输出。如已有预设管理员密钥，可通过环境变量传入：

```sh
E2B_ADMIN_API_KEY="<your-admin-key>" \
  ./deploy/prerequisites/openkruise-agents/install-openkruise-agents.sh --kube-context orbstack
```

## 2. 安装后验证

```sh
kubectl --kube-context orbstack get deploy,svc -n sandbox-system
kubectl --kube-context orbstack get crd | grep agents.kruise.io
```

确认以下对象就绪：
- `Deployment/agents-sandbox-controller`（维护 `Sandbox`、`SandboxSet`、`SandboxClaim` 等 CRD）
- `Deployment/agents-sandbox-manager` 与 `Service/sandbox-manager`（暴露 E2B API 端口 `8080`）
- `Deployment/sandbox-gateway` 与 `Service/sandbox-gateway`（代理沙箱 `envd` 数据面端口 `7788`）

## 3. 在 Fusion Helm Chart 中启用

1. 在发布命名空间中准备只含 E2B API Key 的 Secret（键名默认 `api-key`）：

```sh
kubectl --context orbstack create secret generic fusion-e2b-credentials \
  -n fusion-maas-review \
  --from-file=api-key=/path/to/e2b-api-key
```

2. 在 values 覆盖文件中配置标准 E2B 端点与 `SandboxSet` 预热池（`sandbox.taskProvider.type: e2b` 与 `managedAgents.e2b.enabled: true` 为 Chart 默认值）：

```yaml
sandbox:
  taskProvider:
    type: e2b
managedAgents:
  e2b:
    enabled: true
    apiURL: "http://sandbox-manager.sandbox-system.svc.cluster.local:8080"
    sandboxDomain: "e2b.local"
    dataProxyAddr: "sandbox-gateway.sandbox-system.svc.cluster.local:7788"
    dataScheme: "http"
    supportsPause: false
    existingSecret: "fusion-e2b-credentials"
    secretKey: "api-key"
    taskClusterID: "e2b-task-pool"
    taskTemplateID: "fusion-task-e2b"
    agentsClusterID: "e2b-automation-pool"
    agentsTemplateID: "fusion-automation-e2b"
    transcriptRetentionDays: 30
    warmPools:
      enabled: true
      taskReplicas: 1
      agentsReplicas: 1
```
