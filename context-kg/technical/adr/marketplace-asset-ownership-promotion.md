---
type: Architecture Decision
title: Marketplace 定义导入与运行配置边界
description: 记录 Marketplace 的定义来源、执行库边界，以及个人凭据和运行配置快照的隔离。
tags: [architecture, marketplace, ownership, lifecycle, capability]
status: stable
links:
- agent-hub-a2a-role-agent-collaboration
- agent-generated-flow-lifecycle
- skill-marketplace-supply-chain
- system-workflow-yaml-import
- product-strategy-and-domain-model
updated: 2026-11-20
---

# Marketplace 定义导入与运行配置边界

Marketplace 统一采用工作区和公开两档可见性，资源在成功保存后可用。目录、维护权限和升级清理遵循[资源保存与可见性](/business/resource-lifecycle.md)。

## 定义身份与执行库

Marketplace 资产按类型与名称区分，授权解析使用稳定资产身份，执行使用服务端冻结的精确内容。公开可见性独立于定义维护权限。运行快照可保留内部版本与摘要，用户通过保存维护当前内容。

Marketplace 的 Flow Template 和 WorkNode 与工作区执行库有各自的目录与编辑入口，共用正式 YAML 合同。用户显式加入执行库时，使用服务端当前可用快照创建独立定义。同名冲突拒绝覆盖。该边界避免模板后续变化隐式改写工作区工作流。未完成编辑的恢复数据独立于可运行内容，详见[资源存量与快照](/business/resource-lifecycle.md#内部一致性与存量)。

## Agent Hub 与 MCP 快速导入（2026-09-14）

托管角色与 MCP 的批量导入先解析并逐项预览，再由用户确认。MCP 使用远程服务定义和 Header 模板，敏感值由连接配置提供。重复名称与格式错误在预览中反馈，最终由服务端验证。逐项使用稳定幂等键，成功项无需重发，失败项可重试。导入的资源可见性遵循现行[资源合同](/business/resource-lifecycle.md)。

## 创建交互与原型对齐（2026-09-26）

从远端地址或文件读取只产生待确认的定义。HTTPS 地址读取限制大小、时间和凭据，使用类型专用解析校验；浏览器无法跨域读取时可使用文件导入。输入方式切换保留各自内容，失败或迟到的结果不能覆盖正在编辑的定义。可信的创建结果来自正式写入回执。

## Mustache 渲染与生成（2026-09-09）

平台与 Harness 共用 Mustache 引擎，JSON 模板仅渲染字符串字段，随后统一编码。配置模式采用原文插值，参数来源以命名空间显式区分，缺失必要值即失败。模板文件路径由生成器校验；输出以私有文件权限写入，失败时清理本次未完成生成。Skill 模板作为文件覆盖层使用，保留源包与未覆盖文件。

Harness 的 `render` 命令接受调用方已授权并冻结的输入，也可用于独立文件生成。服务运行复用同一模板库，在进程内传递授权后的渲染结果。平台值引用与资产参数的来源明确区分，渲染器不隐式读取进程环境或数据库。

## 运行配置消费（2026-09-09）

控制面根据运行主体和精确资产引用授权解析配置，并冻结环境 revision 与模板内容。运行配置走私密传输，普通状态只记录选择、快照标识和摘要。Task 恢复复用当次快照，个人开发机按账户校验所有权，A2A 客户端在认证请求中消费获授权的 Header。配置不能改变已冻结的端点或执行身份。

Task 的默认执行环境为 `default`，没有显式资产绑定时无需生成空配置快照。工作流基于精确依赖装配 Skill 与 MCP，按 WorkNode 隔离原生 Agent 配置。个人开发机工具配置通过专用私有通道写入本人持久目录，工具装配与开发机生命周期分别管理。

个人 Sandbox 动态安装固定使用 `default`，控制面复核开发机所有权和精确资产使用权限，经带运行代次的私有通道下发，并以稳定安装操作标识绑定已冻结的配置供幂等重放。动态安装载荷上限为 8 MiB，启动时一次性 SecretLease 的环境项上限为 64 KiB。

MCP 共享定义表达连接方法和参数要求，实际凭据按账户隔离。公开定义、导入内容、运行事件与日志均不包含个人秘密。Marketplace 无独立逻辑环境目录，Automation Environment 延续自己的管理合同。

参见[统一 Harness 二进制](/technical/adr/fusion-naming-and-upgrade.md)和[资源回归用例](/quality/test-cases/resource-lifecycle.md)。
