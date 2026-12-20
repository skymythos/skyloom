---
type: Architecture Decision
title: 内置 Embedding 网关部署初始化
description: 部署时复用运行时 Secret，幂等初始化平台网关与加密凭据。
tags: [embedding, deployment, gateway]
status: stable
updated: 2026-09-14
---

# 内置 Embedding 首次初始化

启用 embedding.enabled 默认同步启用 embedding.bootstrapGateway；控制面接收内网 Base URL 与同一个运行时 Secret 的 api-key 引用，无需用户复制 Key。启动在 Gateway 数据库迁移完成后运行，不依赖首次 Organization 设置完成。网关、BAAI/bge-m3 的 1024 维模型目录和平台信封加密凭据必须一次事务创建，不留下无 Key 的半配置。

初始化只在没有任何 Embedding Gateway 时执行；并发启动只能一个成功创建，后续启动保留已有地址、模型、凭据 revision 及管理员选择。外部网关、历史记录和已撤销凭据都不能被初始化覆盖。embedding.bootstrapGateway=false 可只部署推理服务，未启用内置服务时不注入初始化配置。配置缺项应明确失败，不输出 Key。

初始化不选择 Knowledge 或 Workspace 默认模型，不等待模型下载，不把数据库初始化当作真实推理可用证据。关闭内置服务不删除持久网关，Secret 轮换或切换外部服务需要同步维护平台配置。新 Chart 必须配合支持该初始化能力的控制面镜像；已部署旧镜像不会自动取得此能力。

实现证据：[启动接线](../../../components/control-plane/internal/bootstrap/application/builtin_embedding.go)、[网关初始化](../../../components/control-plane/internal/model/gateway/builtin_embedding.go)、[Helm 注入](../../../deploy/helm/fusion-harness/templates/_embedding.tpl)。事务、并发和失败回滚见 [PostgreSQL 集成回归](../../../components/control-plane/internal/model/gateway/postgres_integration_test.go)。

验证入口：`python3 deploy/helm/test-chart.py`。Chart 与 local、aliyun、aws 预设作为初始化接线的基础一起交付；不代表旧部署资产已迁移或新版已上线。
