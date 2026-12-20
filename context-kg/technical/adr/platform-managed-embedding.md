---
type: Architecture Decision
title: Embedding 由平台统一管理
description: 将 Embedding 配置收敛为平台管理能力，Workspace 只使用知识索引服务并保留历史索引绑定。
tags: [architecture, embedding, platform, knowledge, credentials]
status: stable
updated: 2026-11-15
sources:
  - resource: ../../../components/control-plane/internal/knowledge/workspace_embedding.go
    title: 平台默认模型冻结与历史索引解析
  - resource: ../../../components/control-plane/internal/knowledge/domain.go
    title: 内部索引绑定与公开资源元数据的边界
  - resource: ../../../api/openapi/schemas/knowledge.yaml
    title: Workspace 知识库创建合同
---

# Embedding 由平台统一管理

## 背景

Workspace 独立 Embedding 凭据只支持可选的自有模型账号，并非知识库数据隔离的必要条件。此前创建接口会将显式模型选择解释为 Workspace 自有凭据，导致引用平台内置模型反而创建失败。用户明确要求只有平台管理员需要感知 Embedding，Workspace 领域不提供该配置能力。

## 决策

Embedding 的服务、模型及凭据由平台管理权限统一维护。Workspace 用户和 Agent 创建知识库时只提交业务资料，不选择 Embedding 或配置 Key；公开资源元数据也不返回内部模型绑定。平台管理保留现有权限边界，Workspace Admin 不因此获得平台管理权限。

平台 Admin 在[知识库管理](/business/knowledge-administration.md)中维护服务。外部公开配置仅包含地址、Header Key 和 Header Value；内部自动发现唯一模型并校验维度，已有模型身份继续保留，不再向浏览器提供模型与维度选择。内置服务可用时仅展示启用状态。旧 Embedding 设置地址跳转到该入口，MaaS Gateway 仅保留语言模型管理。

新索引使用平台配置，并保存创建时的模型与维度绑定。共享模型服务不改变 Workspace、知识库范围与授权校验。平台默认调整仅影响新索引，已有索引继续按原绑定读取。

删除 Workspace 配置、模型发现及公开合同后，旧索引的内部读取兼容继续保留。原模型、维度与绑定标识不可被当前默认值覆盖；凭据轮换和更换模型分别处理，更换实际向量模型需要重建对应索引。

## 后果与取舍

Workspace 无需承担模型服务配置，界面、API 和 Agent 目录保持一致。平台承担统一可用性与凭据维护，索引服务错误引导联系平台管理员。

不保留 Workspace 自带 Embedding 账号作为新能力；仅隐藏页面仍会让 API 或 Agent 进入旧分支，故同时收敛公开合同与运行入口。历史密文不自动删除，数据模型与索引迁移另行核验。

本决策描述仓库中的实现合同；安装点是否升级以实际发布版本与部署验收为准。
