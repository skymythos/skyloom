# 内置开源 MaaS（ai-gateway）部署

`fusion-harness` Chart **默认内嵌并开启开源 `ai-gateway`**（`maas.enabled: true`、`maas.builtin.enabled: true`），在控制面与网关集群内同站点拉起 `fusion-maas-control-plane`、`fusion-maas-gateway`（含 Lyra Engine）及专用 `fusion-maas-redis`，并与平台 **共享同一个 PostgreSQL 实例**（自动创建独立库 `ai_gateway` 与独立角色 `ai_gateway`，由官方 `ai-gateway-migrations` 镜像负责业务表初始化/升级，不复制 `ai-gateway` 业务源码或 SQL 到 Fusion 代码库）。

- **总开关关闭**：设置 `maas.enabled: false` 时，Helm 不渲染、也不初始化任何 `ai-gateway` 资源（包括 PostgreSQL `ai_gateway` 库、Redis、Secret、PVC 和 OIDC 自动客户端）。
- **外部独立模式**：设置 `maas.enabled: true` 且 `maas.builtin.enabled: false` 时，不拉起内嵌 Pod，仅通过 `maas.existingSecret` 和独立 `oidcProvider` 对接外部独立部署的 `ai-gateway`。

## 配置说明

### 1. 默认内嵌模式（推荐）

执行 `python3 deploy/helm/prepare-values.py --with-components` 可一并生成内嵌 MaaS 所需的 11 项高强度随机密钥（`maas.builtin.secrets`）。同时配置镜像摘要和公开入口：

```yaml
maas:
  enabled: true
  consoleURL: https://maas.example.test
  # gatewayURL / controlPlaneURL 在本地 allowHTTP=true 时可留空使用集群内 Service，云环境填写 HTTPS 地址
  gatewayURL: https://models.example.test/v1
  controlPlaneURL: https://maas.example.test
  builtin:
    enabled: true
    images:
      controlPlane: registry.example/maas-control-plane@sha256:REPLACE
      gateway: registry.example/maas-gateway@sha256:REPLACE
      migrations: registry.example/maas-migrations@sha256:REPLACE
```

若集群由 KMS/ExternalSecret 预置密钥，可指定 `maas.builtin.existingSecret`（须包含 `jwt-secret`、`internal-api-token`、`encryption-key`、`gateway-callback-token`、`lyra-engine-token`、`lyra-gateway-token`、`lyra-delegation-key`、`oidc-client-secret`，内置 PG 时含 `postgres-password`，内置 Redis 时含 `redis-password`），并同时提供 `maas.existingSecret`（`integration-token`）和 `oidcProvider.existingSecret`（`clients-json`）。

默认 Chart 会将 `integration-token`（`fusion-maas-integration`）与 `clients-json`（`fusion-maas-oidc-clients`）和内部运行时密钥（`fusion-maas-runtime`）拆分成独立 Secret；`fusion-control-plane` 仅挂载前者，Agent Bot、Sandbox 与浏览器都不接收它们。

### 2. 关闭开关（不安装 MaaS）

```yaml
maas:
  enabled: false
```

关闭后不会创建 `ai_gateway` 数据库或任何 `fusion-maas-*` 对象，页面中也不会出现「内置 MaaS」选项；仍可使用 ApiGo、OpenRouter 等外部模型网关。

### 3. 对接外部独立 `ai-gateway`

先按官网 [Lyra Kubernetes 部署指南](https://skymythos.ai/zh/docs/lyra/kubernetes/) 独立部署 `ai-gateway`（平台对接说明见 [Lyra 平台集成指南](https://skymythos.ai/zh/docs/lyra/platform-integration/)），创建 `maas-management`（`integration-token`）与 `maas-oidc-clients`（`clients-json`）后配置：

```yaml
maas:
  enabled: true
  controlPlaneURL: https://maas.example.test
  gatewayURL: https://gateway.example.test/v1
  consoleURL: https://maas.example.test
  issuer: https://fusion.example.test/oidc
  existingSecret: maas-management
  integrationTokenKey: integration-token
  builtin:
    enabled: false
oidcProvider:
  enabled: true
  issuer: https://fusion.example.test/oidc
  existingSecret: maas-oidc-clients
  clientsKey: clients-json
```

地址不能包含用户信息、查询参数或片段。生产必须使用 HTTPS；本地协议验收可在 `environment=local` 时分别显式设置 `maas.allowHTTP` 和 `oidcProvider.allowInsecureHTTP`，云环境拒绝这些开关。Issuer、上游 OIDC issuer 和 integration issuer 必须相同，回调 URI 必须精确注册。

Skymythos 自身使用飞书登录时，ai-gateway 仍以 Skymythos 为 OIDC 身份提供方：未登录的浏览器先完成 Skymythos 现有登录，再恢复 OIDC 授权事务。

## 升级与退出

- 内嵌 `fusion-maas-reports` 与 `fusion-maas-redis` 数据卷均保留原 PVC；`maas.builtin.migration.mode` 默认为 `auto-initialize`（仅在 `ai_gateway` 的 `public` 表数为 0 时运行初始化，已有安装重启或普通升级时仅校验 `public.users` 存在并保留现有账号、供应商、模型和 Key；需要执行上游增量 SQL 时先备份再显式传 `upgrade`）。
- 若要完全退出并在已安装实例上停用 MaaS，应先完成业务退出或账号迁移；修改 Secret 轮换后显式重启相关 Deployment。

## 验收

```sh
python3 tests/helm/test-maas-integration.py
```

该检查验证默认内置开启、`maas.enabled=false` 零资源渲染、外部独立模式、HTTP/缺失凭据拒绝、Secret 最小权限隔离以及升级时既有 PVC/Secret 保留。真实集群验收须核对 `ai_gateway` 独立库初始化、管理员在设置页选择「内置 MaaS」、原生控制台 SSO、供应商/模型配置、成员自动发钥以及经由 Gateway 的真实推理与用量结算。
