---
type: Architecture Decision
title: Sandbox 运行配置收敛为平台统一管理
description: 运行环境统一为平台配置，三个运行时独立管理成员与默认项；Workspace 覆盖写入和解析优先级退役。
tags: [sandbox, workspace, configuration]
status: stable
updated: 2026-10-01
---

# Sandbox 运行配置收敛为平台统一管理

## 当前决定（2026-10-01）

用户在运行环境原型评审中明确要求先移除 Workspace 覆盖，降低配置复杂度。本决定替代下方 Workspace 独立配置与继承方案；本 worktree 已实现平台页面、后端保存/解析与 Workspace 覆盖退役，尚未合入或部署。

- Provider 集群目录在平台统一管理。Fusion Bot、Fusion Tasks、Fusion Agents 各自维护平台级可用集群列表、默认集群、镜像、资源和生命周期配置，三个运行时独立保存。
- Workspace 不提供运行配置覆盖的创建、编辑、删除或恢复继承入口。各 Workspace 的新建运行实例使用对应运行时的当前平台配置。
- 已创建的个人环境、Task 和会话保留创建时冻结的配置与实际集群绑定。平台配置变更不自动迁移或回写已有实例。
- Workspace 身份、权限与数据隔离继续适用；取消运行配置覆盖不等于取消这些准入约束，也不将个人开发环境改成 Workspace 所有。

实施证据：平台页面 [RuntimeSettingsPage](../../../components/console/web/src/pages/runtime-settings-page.tsx) 只读取平台 Catalog；[Workspace 旧入口](../../../components/console/web/src/pages/workspace-sandbox-settings.tsx) 展示退役说明与平台管理入口，不再编辑覆盖。后端 [运行设置服务](../../../components/control-plane/internal/sandbox/control/settings/service.go) 的有效解析不读取 Workspace 覆盖，旧覆盖写入和删除明确拒绝；历史记录、身份、权限及数据隔离保留。

成员、默认项与运行参数通过整份 Catalog 的 revision 原子保存，Provider 用途来自保存后的成员列表。添加运行时成员从已接入的 Provider 目录选择，不能借此创建 Provider。未装配的合格集群可登记为计划成员；新建必须与当前实际装配 ID 相符，并重新读取集群状态、协议、制品和必需能力。Fusion Bot 还必须有已实现的持久工作区事实。未知资源水位不显示为零。

Fusion Agents 的独立配置目前用于 Function 调用的 `serverless` Task 创建。托管 Role 的云端执行仍使用 User 的个人环境，不在此次改造中伪装成独立 Agent 集群。当前进程仍按启动参数装配实际执行适配器，目录登记不代表动态接入；Token 或连接参数保存也不自动重建已装配适配器。旧镜像版本业务入口退役，但不可变 Template Release、digest 与创建冻结继续作为后端合同。

本轮已通过前端全量测试、TypeScript、production build、四档桌面和抽屉交互验收，后端相关 Go 测试/vet/race、隔离 PostgreSQL 迁移与并发验证、Provider Token gRPC、Helm 和协议门禁。浏览器使用 production 页面与固定 API，未作真实 Provider 业务 E2E、未提交或部署；详细证据见 [任务计划](/tasks/todo.md)。本决定仅覆盖 Sandbox 运行配置，不扩展到 Workspace 的其他设置。

## 历史方案（2026-09-12，已被当前决定替代）

用户确认 Workspace Sandbox 覆盖必须是独立填写、保存和删除的表单，不是从 Sandbox 模板目录中选择一个条目。

### 配置语义

- 无覆盖时，页面展示当前有效的全局默认配置，创建覆盖后才进入编辑状态；保存后仅影响目标 Workspace 的新建运行实例。
- Workspace 独立维护 Workflow 和 Agent Session Pod 的镜像、资源规格与终态保留时长。底层 Provider 分配仍属于独立策略。
- 个人开发机归属 User，不因 Workspace 切换而变化；开发机配置继续来自全局配置，不进入 Workspace 覆盖。
- 删除覆盖后立即恢复实时继承，不能将当时的全局值复制成永久覆盖。已运行实例保持已冻结的配置。
- 保存和删除使用 Workspace 自己的 revision 做并发校验。删除保留版本记录，避免删除再创建后的旧请求覆盖新配置。
- 配置读取失败必须显示独立错误，不得伪装成“无覆盖”；保存失败保留用户草稿。切换目标 Workspace 时清除前一个目标的编辑状态。

### Task 镜像与 Provider 策略

Task 创建以服务端解析的有效 Runtime 配置作为镜像权威：存在 Workspace 覆盖时使用覆盖，否则继承当前平台值。平台更新镜像后，新 Task 自动使用新 digest；不能因为 Provider 分配页面曾保存旧模板清单而要求再次逐版本放行。

内置 Provider resolver 将有效镜像发布为不可变 Template Release，再通过仅供服务端调用的配置解析入口选择实例。Workspace 的允许实例、启用状态、容量、平台、制品类型与必需能力仍参与匹配，选择证据记录 `configured-runtime-template`。此入口不对 HTTP 请求开放“跳过策略”字段，不扩大或重写管理员保存的模板允许列表。

独立 Catalog 的显式模板选择继续使用 Workspace 模板允许列表；它与根据已授权 Runtime 配置创建 Task 是两个不同的选择来源。新镜像仅影响尚未冻结的创建输入，已冻结 Task 保持原镜像、Template 与匹配证据。相关边界见 [Sandbox Provider 架构](/technical/adr/sandbox-provider-plugin-architecture.md)。

### 历史验证边界

实现与验证记录见[任务计划](/tasks/todo.md)。组件测试和浏览器 fixture 证明交互合同，不替代真实登录态持久化与新建运行实例 E2E。
