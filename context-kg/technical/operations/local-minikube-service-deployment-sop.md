---
type: Operational Runbook
title: Minikube 本地服务部署与持久存储
description: 记录 minikube-ubuntu 本地测试安装点、标准 PVC 与外部存储、Gateway 域名和迁移验收。
tags: [operations, deployment, minikube, kubernetes, pvc, nfs, s3, gateway, 持久卷]
status: stable
updated: 2026-11-05
sources:
  - resource: ../../../deploy/helm/local.md
    title: 本地 Helm 安装入口
  - resource: ../../../deploy/helm/environments/minikube.yaml
    title: Minikube 安装预设
  - resource: ../../../deploy/prerequisites/local-minikube.md
    title: Minikube 存储与 Gateway 操作说明
  - resource: ../../../deploy/prerequisites/local-minikube-storage.yaml
    title: 标准 NFS CSI StorageClass
  - resource: ../../../deploy/prerequisites/local-minikube-gateway.yaml
    title: Harness 域名路由
---

# Minikube 本地服务部署与持久存储

2026-11-04 用户将本地测试 Kubernetes 从 `orbstack` 切换为 `minikube-ubuntu`，使用域名 `harness.dev.skymythos.ai`。后续操作显式指定 context；可以通过 `kubecm switch minikube-ubuntu` 切换。namespace/release 使用 `fusion`，保留原环境、备份和其他应用资源。

安装与升级使用 [Helm 本地入口](../../../deploy/helm/local.md)，存储与网关命令统一在 [Minikube 前置说明](../../../deploy/prerequisites/local-minikube.md)维护。原环境的 GHCR 只读拉取、独立推送、加密密钥和恢复边界继续参考 [OrbStack SOP](local-orbstack-service-deployment-sop.md)，其中 context 和本地地址不能照搬。

## 存储职责与保障范围

- 开发机领域决定工作区所有者、持久身份、保留周期及升级流程。Agent Sandbox Provider 操作标准 Kubernetes PVC，并在挂载和清理时核对实际身份；云盘、NFS 和 CSI 的供应、绑定与挂载由用户集群提供。
- 工作区和 Home 等需保留的目录挂持久卷；临时 runtime 目录不能据此声称持久化。停止计算、重建 Pod 和升级镜像继续使用原卷；缺失或身份不符时失败并保留恢复状态，不新建空卷替代。
- 本地 `fusion-nfs` 使用官方 NFS CSI 和独立于 Minikube 容器的宿主机目录，PV 及 CSI 删除策略均保留目录。当前默认 `standard` 是节点 hostPath，无法证明跨节点或集群重建的数据保留。
- 上层不按厂商维护云盘连接。Provider 的标准卷挂载与原生编辑的来源证明分别验证，不为支持新驱动放宽编辑授权。
- S3 对象存储是能力资产、Knowledge 源文件与可选产物的独立合同。当前 Minikube preset 关闭内置 Ministack，通过安装点 Secret 接入 S3 兼容服务；PVC 不能代替这个 API 合同。

## 数据迁移与升级

已有安装先备份数据库、数据卷、对象存储和原 Secret，保留平台加密密钥。迁移到新集群时恢复数据并重新建立卷与业务身份映射；新集群中的同名 PVC 不自动拥有原数据或 UID。只从经过核验的备份恢复，不能把随机组织 ID、空数据库或新的密钥当作迁移完成。

PostgreSQL 采用数据库备份恢复；文件卷采用相应卷备份；对象存储跨实现采用 S3 API 迁移并核对对象键及内容。数据库运行时目录和历史冻结记录可能包含旧镜像仓库、旧安装身份与 Sandbox 句柄，须逐类核对，不对数据库做全局字符串替换。运行状态不因恢复记录自动等于可用，未完成迁移的开发机不得挂空卷启动。

恢复旧配置时，单独核对默认 Runtime Catalog 镜像和挂载 Provider 的平台声明是否匹配当前节点架构与本次发布 digest；Helm 的 `images.runtime` 不会覆盖管理员持久化配置。

恢复 NFS 记忆卷后检查最小权限：PV 的 `mountPermissions=0770` 可能在每次挂载时清除卷根 setgid 位，随后 `fsGroup` 再次递归加宽原有 `0700` 目录和 `0600` 文件；不能仅依靠一次 chmod 或 `OnRootMismatch` 保持私有权限。Control Plane 的 Recreate Pod 在应用启动前，由 UID `10001` 的 memory authority guard 每次校验文件权威并收紧内部 `memory/store` 自有子树：目录为 `0700`、普通文件为 `0600`，已有权威 marker 也不跳过。guard 保留内容、owner 和 PVC 根，拒绝符号链接、不属当前 UID 的条目及无法完成的权限修复，不 chown 全卷或更改工作区用户文件；不放宽 role memory、诊断 authority 的生产权限校验或关闭 guard。更新 guard ConfigMap 后重建 Pod，核对私有权限、修复前后文件 SHA 和记忆服务就绪；不替换原 PV/PVC 身份，也不破坏性修改驱动或 StorageClass 参数。

## HTTPS 入口与证书

Minikube preset 的产品入口为 `https://harness.dev.skymythos.ai`，`gateway.insecureCookie=false`；安装点私密 values 保持一致。公开域名的 HTTP URL 不满足企业连接器回调合同，不能通过放宽生产安全校验启动服务。

应用 Gateway 清单前，在 `fusion` namespace 准备 `fusion-gateway-tls` TLS Secret，证书 SAN 覆盖入口域名。Gateway 保留 HTTP listener，新增 HTTPS listener 终止 TLS，同一 HTTPRoute 挂载两个 listener。宿主机持久转发同时保留 `80 → 30080 → 10080` 和 `443 → 30443 → 10443`，具体操作在[Minikube 前置说明](../../../deploy/prerequisites/local-minikube.md#gateway-域名路由)维护。

开发 CA、证书与私钥仅存放在安装点私密目录 `~/.config/fusion/minikube-ubuntu/tls`，不入库。私网开发 CA 需要访问方的浏览器、CLI 和其他客户端信任其公钥证书；正式访问使用客户端认可的可信证书链。显式提供 CA 公钥证书仍须验证域名和证书链，禁止以跳过 TLS 校验作为解决方案。

## 验收

1. Helm、Pod、PVC 与初始化 Job 就绪，镜像实际为节点对应架构且固定 digest。
2. 同一工作区写入文件并记录校验值，停止/启动、替换 Pod 或升级镜像后核对原卷身份与文件内容；缺卷故障不产生新卷。
3. 跨节点挂载需在真实多节点集群验证；单节点 Minikube 不冒充已完成跨节点验收。集群重建需单独验证存储保留及重新绑定，宿主机故障需异机备份恢复。
4. Gateway/listener 的 Accepted、Programmed、ResolvedRefs，以及 Route 两个 parent 的 Accepted/ResolvedRefs 对应当前 generation；HTTPS listener 的证书引用有效，客户端在保留 TLS 校验的条件下经真实 HTTPS 域名检查健康和 Console。DNS 已配置不等于端口转发、证书信任或后端已可用。
5. 登录、模型、Knowledge 索引/召回和 Sandbox 持久文件分别取得真实业务证据；基础健康不能替代完整业务验收。

本页定义当前安装点与验收要求，不以配置或测试存在推定部署、迁移及业务验收已完成。
