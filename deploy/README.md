# Skyloom 部署入口（Kubernetes）

开源社区版 `deploy/` 专注于**通用 Kubernetes 部署**，统一使用 [Helm Chart](helm/README.md)：

| 环境 | 配置文件 | 持久存储与依赖 |
| --- | --- | --- |
| 本地 Kubernetes（OrbStack / Kind） | [local.yaml](helm/environments/local.yaml) | `local-path`，内置 PostgreSQL、Ministack |
| 本地 Minikube | [minikube.yaml](helm/environments/minikube.yaml) | 标准 NFS CSI（示例 `fusion-nfs`），外部 S3 |
| 通用标准 Kubernetes | [kubernetes.yaml](helm/environments/kubernetes.yaml) | 动态 StorageClass（示例 `standard`），外部 PG/S3 或内置 PG |

[Chart 默认值](helm/fusion-harness/values.yaml) 包含全部配置入口。填写 `postgresql.external.host` 或 `postgresql.external.existingSecret` 后不会部署内置 PostgreSQL；两者都空时部署带 PVC 的内置 PostgreSQL。

## 目录职责

- `helm/`：唯一应用安装入口，包含通用 Helm Chart、环境预设、[本地部署指南](helm/local.md)、私密 values 工具与 `deploy-local.sh`。
- `images/`：本地与发布镜像构建脚本、Dockerfile 和镜像级检查工具。
- `prerequisites/`：Chart 之外的集群前置组件安装（`agent-sandbox`、`openkruise-agents`）与本地 Gateway 示例。
- `observability/`：开源社区版无状态 OpenTelemetry Collector 配置与 Grafana 看板模板。
- `release/`：按 tag 与镜像 digest 打包与发布 GitHub Release 的工具。
- `tools/`：Kubernetes 运维与探测工具（CronJob 渲染、部署后探测、minikube 发布、Flow 种子写入等）。

> 所有端到端测试、容器契约测试与 Helm 渲染测试已统一收口至仓库顶层 [`tests/`](../tests/) 目录。
