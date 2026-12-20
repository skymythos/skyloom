---
type: Architecture Decision
title: Agent Hub 当前只托管 Fusion 角色
description: 收敛 Agent Hub 为 Fusion 托管角色，关闭 A2A 新接入与推荐，保留历史资产和会话执行。
tags: [agent, marketplace, managed-role, compatibility]
status: stable
updated: 2026-10-01
sources:
  - id: hub-policy
    resource: /components/control-plane/internal/transport/httpapi/capability/agent_hub.go
    title: Agent Hub 公开 API 政策
  - id: hub-current-release
    resource: /components/control-plane/internal/asset/library/agent_hub.go
    title: 当前 Release 与草稿识别
  - id: collaboration
    resource: /components/control-plane/internal/bot/collaboration/service.go
    title: 协作发现和新推荐
  - id: hub-console
    resource: /components/console/web/src/pages/marketplace-agent-detail-page.tsx
    title: Fusion 托管角色详情
---

# Agent Hub 当前只托管 Fusion 角色

用户于 2026-10-01 确认先从 Agent Hub 移除 A2A，只保留 Fusion Agent 角色托管。本决策覆盖[原 Agent Hub 双类型接入方案](agent-hub-a2a-role-agent-collaboration.md)中的当前目录、接入与新推荐范围；原有固定 Release、授权、协作确认和历史执行合同继续适用。

## 当前入口与服务端边界

- Agent Hub 目录、计数、详情、创建、编辑和发布只展示或接受 `fusion_managed_role`。创建保留角色表单和仅接受托管角色的批量导入，移除 Agent Card 发现、地址、接口与认证配置入口。
- 公开 Marketplace 资产列表在分页前排除 A2A，确保 `total` 与返回页一致。旧 A2A 详情返回 `404 marketplace.asset.not_found`；创建、保存、发布、晋升拒绝 A2A，返回 `400 marketplace.agent.managed_role_required`。MCP 等其他资产类型保持原合同。
- 资产类型以精确 `latestVersion` 对应的 Release 为准；未发布时以草稿为准。已发布版本缺失或仍为 A2A 时，不允许用托管角色草稿将其重新显示为可用角色。
- 协作发现只返回已发布托管角色。用户和主 Agent 的新推荐都检查锁定版本的执行类型，不能通过直接传入旧 A2A ID 或旧版本重新招募。

## 历史兼容与能力配置

存量 A2A 资产、Release、推荐与会话不做删除或改写。内部内容解析、历史推荐幂等回放，以及已锁定会话的凭据、委派、轮询和执行保留；已存在的待确认推荐继续遵守原确认流程。删除草稿、丢弃修改和下架仍由原权限与 CAS 合同控制。本次没有执行数据迁移，也没有全面移除 A2A 协议实现。

同一 Fusion Agent 在用户和 Workspace 中的 Skill/MCP 差异仍是独立后续设计。本次没有增加覆盖配置或改变角色发布时的固定能力引用。

## 验证与交付边界

本地后端合同测试覆盖三个可见范围的分页过滤、A2A 写入拒绝、新推荐拒绝，以及历史推荐和执行兼容。前端相关页面与共享组件合同、TypeScript 和 production build 已验证。生产构建在真实 Chromium 中使用 API 夹具检查 1024、1440、1920px 的目录、创建和详情布局、键盘页签、焦点恢复与 computed style。

浏览器夹具不代表真实认证业务 E2E；本次未提交、推送或部署，未操作线上数据。
