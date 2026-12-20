---
type: Architecture Decision
title: Kubernetes Helm 三环境部署与数据库选择
description: 统一 local、aliyun、aws 的应用交付，明确 PostgreSQL 自动内外部选择、GreptimeDB 持久化、无域名 ACK 验收及可选 Caddy TLS edge 边界。
tags: [deployment, kubernetes, helm, postgresql, observability, ack, caddy, tls]
status: stable
updated: 2026-09-14
sources:
  - resource: ../../../deploy/helm/fusion-harness/values.yaml
    title: Chart 配置合同
  - resource: ../../../deploy/helm/test-chart.py
    title: 离线渲染验证
  - resource: ../../../deploy/helm/fusion-harness/templates/edge.yaml
    title: 可选 Caddy TLS edge 合同
---

# 决策

统一应用 Chart 位于 `deploy/helm/fusion-harness`，本地、ACK、EKS 通过独立环境 values 覆盖存储类、镜像、运行时和公网安全配置。集群基础设施、CSI、CNI、Agent Sandbox Controller 和节点 runtime 由平台预先准备。一个 namespace 安装一个 Fusion 实例，固定资源名沿用现有运行协议；namespace 与集群 RBAC 名称动态生成。

PostgreSQL 以外部连接为权威：外部 host 非空时使用外部 PG；已有连接 Secret 非空时直接引用；两者互斥。都未配置时才创建持久化 pgvector PostgreSQL，初始化业务 `fusion` 和 Memory `fusion_memory` 两库。Memory schema 通过已有迁移二进制在控制面启动前执行。填写外部地址不触发数据复制；已有卷改用外部库须先迁移数据和权限。

GreptimeDB standalone 与 OTel Collector 默认随 Chart 交付；内容/质量事件表与 pipeline 初始化后才启动采集，质量事件队列持久化。正文采集默认关闭。外部 GreptimeDB 支持无认证受信网络端点，不把配置渲染通过声明为真实采集成功。

本地用持久化 Ministack 满足能力资产和 Knowledge 源对象存储硬启动依赖。云上使用两个外部 S3 兼容 Secret；Capability endpoint 不含 scheme，secure 用 0/1；Knowledge endpoint 为 HTTP(S) URL，secure 用布尔字符串。LightRAG、Cowork Runner 与 Embedding 数据面均已封装为 Chart 组件，通过 enabled 显式启用。LightRAG 共享 namespace assertion、知识源 S3 和模型桥接，内置 PG 配套角色/schema 初始化；Cowork 同时物化 Workspace Runner 与控制面连接映射；Embedding 保持模型 SHA 校验、PVC 缓存及 8192 完整窗口。镜像、真实 Organization/Workspace 与模型凭据必须由安装点提供。

密钥和密码明确提供或引用已有 Secret，不在 Helm render/upgrade 时随机生成。辅助工具只首次生成私密 values 并拒绝覆盖。持久卷保留与密钥备份共同构成恢复条件；Chart 不执行云数据库创建、旧资源接管或主版本升级。

没有域名和 TLS 的 ACK 短期验收可显式设置 `publicAccess.allowInsecureLoadBalancerIP: true`，但只能使用 `http://IPv4[:端口]` 的 `publicURL`、`fusion-http` LoadBalancer 和禁用的 Ingress。默认云端路径仍要求 HTTPS；该开关不适用于 local，也不替代正式公网入口。

此模式把控制面的 Sandbox Gateway URL 指向 namespace 内 ClusterIP，并省略同源 `sandbox-gateway-proxy-upstream`。因此 Sandbox Gateway、Sandbox Web/IDE 和 Sandbox API 不经管控面 LoadBalancer 公开；外部浏览器不能使用 Sandbox，这一部署仅验收控制面公网 IP。控制面仍以非空绝对 Gateway URL 启动，未修改镜像源码。

有正式域名时，Chart 可显式启用单副本 Caddy TLS edge。它使用固定摘要的私有镜像、Recreate Deployment、UID/GID 10001 和保留的 `/data` PVC，由 Caddy ACME issuer 管理证书状态；`/config` 与 `/tmp` 保持临时，admin 仅回环监听。edge 复用 `fusion-http` LoadBalancer：外部 80/443 映射到 Caddy 的非特权 8080/8443，旧 8080 只重定向到域名 HTTPS；Ingress 与 HTTP-IP 模式不能并存。

edge 必须令 `publicURL` 等于 `https://edge.host` 并显式设置 `sandbox.publicGateway: false`。控制面由此使用内部 Sandbox Gateway URL且不注册同源 proxy；TLS edge 只公开控制面和 Console，不公开 Sandbox Web、IDE 或 API。Caddy 自动 HTTPS 配置提供首次签发和续期机制，但真实 DNS、HTTP-01、首签、续期和重启后证书复用仍是目标集群的独立验收。

# 验证边界

按 [部署说明](../../../deploy/helm/README.md) 运行三环境渲染、外部 PG／已有 Secret 分支、URI 特殊字符、失败路径和 Kubernetes 结构校验；另覆盖无域名 LoadBalancer IP 以及 Caddy edge 的参数、拒绝路径、Service 切换、PVC、网络策略和 Sandbox 代理禁用合同。实际云集群、生产镜像拉取、CSI、RuntimeClass、DNS、ACME 签发/续期、真实数据库初始化与业务 E2E 必须在目标环境另外验收。本次整理只更新部署资产，不修改现有集群。

存量安装继续遵守 [命名与切换 ADR](fusion-naming-and-upgrade.md)；旧应用脚本与清单已经退役，遗留资源不可与 Helm 在同一 namespace 混用。

## 业务组件升级合同

三组件使用单副本 Recreate 和保留 PVC，支持既有 Secret/持久卷、三环境存储和调度参数；除下述内置 Embedding 网关首次初始化外，不自动创建组织、Workspace 或业务绑定。LightRAG 内置 PG 的独立角色密码随其初始化器同步，主 PG 管理账户与外部数据库密码仍由运维显式轮换。组织 Runtime 的环境变量仅首次 bootstrap，后续 API Key 变更必须先通过平台配置 API 更新持久化绑定；Chart 使用 lookup 默认阻止其管理的既有 API Key 被直接轮换，维护完成后显式允许本次变更。已有 Secret 的外部轮换仍需管理员协调。

Cowork 默认一个 Runner 绑定一个 Workspace，模型 JSON 明确提供 gatewayId/model/modelId/baseUrl/secret，代次同时写入双方；关闭内置组件时不保留过时的连接 Secret。Embedding 启用时默认通过控制面首次初始化平台 Embedding Gateway，已有任意同类网关则保留原样；LightRAG 的内置直连仍是显式选择。见 [组件部署说明](../../../deploy/helm/components/README.md)。

## ACK 个人开发环境使用 NAS

阿里云 preset 的 sandbox.storageClass 默认 fusion-nas。独立 fusion-aliyun-nas 前置 Chart 使用官方 NAS CSI、已有通用 NAS 挂载点、每 PVC 子目录和 Retain；CSI 由 ACK 组件管理安装维护，业务容器不装驱动。托管 csi-provisioner 的 Pod 可能不可见，预检不得据此失败。数据库及其它组件继续使用云盘。

个人开发环境保持 50Gi/RWO 及用户级 PVC 身份，持久化 workspace/home；普通任务仍使用临时卷。已有云盘 PVC 不自动迁移；Retain 数据需要独立回收。真实挂载、UID/GID 10001 权限和停止重启后的保留需在 ACK 验收。操作入口见 [NAS 前置部署](../../../deploy/prerequisites/aliyun-nas/README.md)。


## 内置 Embedding 首次初始化

启用 embedding.enabled 默认同步启用 embedding.bootstrapGateway；控制面接收内网 Base URL 与同一个运行时 Secret 的 api-key 引用，无需用户复制 Key。启动在 Gateway 数据库迁移完成后运行，不依赖首次 Organization 设置完成。网关、BAAI/bge-m3 的 1024 维模型目录和平台信封加密凭据必须一次事务创建，不留下无 Key 的半配置。

初始化只在没有任何 Embedding Gateway 时执行；并发启动只能一个成功创建，后续启动保留已有地址、模型、凭据 revision 及管理员选择。外部网关、历史记录和已撤销凭据都不能被初始化覆盖。embedding.bootstrapGateway=false 可只部署推理服务，未启用内置服务时不注入初始化配置。配置缺项应明确失败，不输出 Key。

初始化不选择 Knowledge 或 Workspace 默认模型，不等待模型下载，不把数据库初始化当作真实推理可用证据。关闭内置服务不删除持久网关，Secret 轮换或切换外部服务需要同步维护平台配置。新 Chart 必须配合支持该初始化能力的控制面镜像；已部署旧镜像不会自动取得此能力。

实现证据：[启动接线](../../../components/control-plane/internal/bootstrap/application/builtin_embedding.go)、[网关初始化](../../../components/control-plane/internal/model/gateway/builtin_embedding.go)、[Helm 注入](../../../deploy/helm/fusion-harness/templates/_embedding.tpl)。事务、并发和失败回滚见 [PostgreSQL 集成回归](../../../components/control-plane/internal/model/gateway/postgres_integration_test.go)。

## Skill 物化镜像与部署验收

Skill Task 的编排安全门禁要求任务专属下载 Token 与固定 digest 的物化镜像。Helm 必须显式传入 capability-materializer-image；images.capabilityMaterializer 默认复用 images.controlPlane，可配置独立镜像。所有环境在渲染阶段拒绝未固定 digest 的最终物化镜像，extraArgs 不得覆盖同名参数。物化程序必须存在于所选镜像中。

安装交互按镜像发布、安装点渲染、资源差异核对、rollout、实际 Pod 配置核对、含 Skill 的认证任务验收推进；缺少前一阶段证据不得用后续健康状态替代。Token 由控制面按任务签发，不是用户需要填写的部署凭据。离线三环境合同已进入 make verify；具体命令见 [部署说明](../../../deploy/helm/README.md)。
