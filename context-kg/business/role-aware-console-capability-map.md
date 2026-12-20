---
type: Product Capability Map
title: SkyMythos 角色化 Console 能力地图
description: 映射 Member、Workspace Admin、Operations 和 Admin 的 Console 能力、入口、真实权威与授权边界。
tags:
- product
- console
- role
- workspace
- platform
status: stable
links:
- product-strategy-and-domain-model
- architecture-overview
- console-workspace-experience
- console-frontend-design-system
- current-slice-quality-strategy
updated: 2026-11-15
evidence_count: 12
---

# SkyMythos 角色化 Console 能力地图

## 目的与边界

本文回答“谁通过哪个页面完成什么工作，以及该页面背后的真实权威是什么”。它是产品能力和信息架构地图，不替代 [Fusion 系统架构与技术决策地图](/technical/architecture-overview.md) 的组件边界、[Fusion 桌面工作台体验](/technical/adr/console-workspace-experience.md) 的详细交互合同或 [SkyMythos Console 前端设计规范](/technical/adr/console-frontend-design-system.md) 的视觉规范。

Console 中的 `Member / Workspace Admin / Operations / Admin` 必须来自真实持久化授权，不是 `?role=` 演示参数：

- `Member` 是所有已授权 Workspace 成员的日常工作视角，可以创建、编辑所属 Workspace 的普通资源，删除仅限自己创建的资源；同 Workspace 跨作者保存保留创建信息并记录最后编辑者与时间，删除他人资源须 Workspace Admin 或平台 Admin；
- `Workspace Viewer` 保持只读；跨 Workspace 资源仍按自身授权隔离；
- `Workspace Admin` 来自当前 Workspace Membership，可以维护该 Workspace 内的任意普通资源，并只治理该 Workspace；
- `Operations` 是唯一 Organization 内的正式平台角色，拥有全部平台运维能力；
- `Admin` 继承 Operations 的平台运维能力，并治理团队成员、平台角色、Workspace 分配与全平台知识库，可操作任意普通资源；
- 切换视角只重组导航，不扩大权限。每次读取和写入仍由 Control Plane 根据登录 Principal、Organization 与 Workspace Membership 鉴权。

## Member 工作面

| 能力 | 入口 | 用户结果 | 当前真实权威与边界 |
|---|---|---|---|
| Chat | `/w/:workspaceId/chat` | 保存个人会话，并从建议动作进入 Task、开发机或知识等工作面 | 会话和消息按 `user_id + workspace_id` 存入 PostgreSQL `workspaceexperience`；当前助手回复是控制面规则生成的行动建议，不等于通用 LLM Agent 对话 |
| 开发机 | `/w/:workspaceId/development-environments` | 创建、启动、停止、删除个人开发环境，查看镜像、SSH 说明和配额 | `developmentenvironment.Service` 管理 Provider 生命周期，配额与环境记录进入 PostgreSQL；外部 Secret 通过 Connector Broker 的短期 Lease 注入，不回显给浏览器 |
| AI Workflow | `/w/:workspaceId/tasks`、`flows`、`stage-library` | 创建和控制 Task，维护 Flow/Stage，审查冻结 Stage 文件、Diff 和交付 MR | Control Plane 冻结输入并调度 Sandbox；Runner 是 DAG/Session/Artifact 权威；暂停、取消、Resume、64 KiB 文件读取、冻结 base→Stage Diff 与显式 PR/MR 发布均为真实 RPC |
| Serverless | `/w/:workspaceId/agent-runs` | 管理 Function、Trigger、调用和运行记录 | Function/Trigger/Invocation 元数据进入 PostgreSQL；调用解析冻结 Flow 并创建真实 Task，不另建一套 Agent 执行数据面 |
| 知识库 | `/w/:workspaceId/knowledge` | 管理 Knowledge Base、Document、Scope、Grant、搜索和 Project Knowledge | LightRAG 是解析、Chunk、Embedding 与检索数据面；Control Plane 保存 Owner、实时授权、Recall Evidence 和 Task Recall 入口 |
| 知识同步 | `/w/:workspaceId/knowledge/sync` | 工作区成员查看任务与运行记录；工作区管理员配置来源、目标、运行和暂停 | [统一同步任务](/business/knowledge-sync-tasks.md)复用个人 Connector 授权；平台管理员独立控制同步许可，知识保存与索引就绪分别显示 |
| Memory | `/w/:workspaceId/my-memory` | 管理个人资料、规则、状态与隐私设置 | Personal Memory 按用户加密持久化；Task 只消费创建时冻结的受控 Snapshot |
| Marketplace | `/w/:workspaceId/marketplace` | 发现、安装和维护 Flow、Skill、MCP 等能力 | Flow/Stage/Capability 的 Draft、不可变 Release、Tag、Bundle 与来源同步由各 Registry/Blob 权威管理；安装/最近使用状态由 `workspaceexperience` 保存 |
| 连接器 | `/w/:workspaceId/connectors` | 查看可用连接器并授权、轮换或撤销个人凭据 | Git、LLM、企业内容和自定义 OAuth 保持各自领域合同；浏览器只见配置状态，Secret 加密存储并在执行时以短期 Lease 使用 |

## Workspace Admin 工作面

Workspace Admin 继承 Member 能力，并增加当前 Workspace 的治理，但不获得平台配置或跨 Workspace 权限：

| 能力 | 入口 | 当前事实来源 |
|---|---|---|
| 团队总览 | `settings?section=team-overview` | Workspace Membership、开发机、Observability Run 与模型目录的实时聚合 |
| 成员管理 | `settings?section=team-roster` | 当前 Workspace Membership 权威与邀请、角色、移除合同 |
| 成员用量 | `settings?section=team-members` | 按 Task Owner 聚合运行数、成功/失败、Token、成本与主要模型；CSV 由当前查询结果导出 |
| 成本分析 | `settings?section=team-cost` | Observability Run 的冻结模型、Token 与估算成本，不用前端演示常量 |
| 模型与配额 | `settings?section=team-models` | 可用模型目录 + PostgreSQL Workspace Model Policy，写入使用 Revision CAS |

## Operations 工作面

Operations 继承 Member 能力，并增加部署级资源与基础配置：

| 能力 | 入口 | 当前真实权威与操作边界 |
|---|---|---|
| 资源大盘 | `/w/:workspaceId/observability` | In-cluster Platform Telemetry、Observability Run 与 Task 关联；空态不得伪造容量或健康数据 |
| Provider 集群与 Sandbox | `/w/:workspaceId/runtimes?view=providers`、`runtimes` | Provider Catalog/Instance 与 Task Runtime 对账；Runtime 是 Task 派生实例，不提供脱离 Task 的伪创建入口 |
| Workspace 管理 | `settings?section=platform-workspaces` | PostgreSQL Workspace 生命周期；创建、归档和七日窗口内恢复使用 Revision 围栏，Public Workspace 不可销毁 |
| Sandbox 策略 | `settings?section=platform-sandbox` | Provider Definition/Instance、Runtime Settings、Template 与 Workspace Policy 的冻结选择 |
| 企业 IM | `settings?section=platform-im` | Organization 范围的 Lark/飞书/Slack 配置、激活 Provider 与成员内容 Grant |
| LLM Gateway / Git | `settings?section=platform-llm`、`platform-git` | 部署级服务目录与模型/仓库发现；用户 Key/Token 单独加密保存，管理员不能读取明文 |
| Marketplace 管理 | `settings?section=platform-marketplace` | 真实 Capability Draft/Release 目录，不把静态卡片当发布状态 |
| 连接器管理 | `settings?section=platform-connectors` | Workspace 暴露策略和自定义 OAuth Connector；Client Secret 加密保存，成员授权后由 Broker/SecretLease 注入受管环境 |

## Admin 工作面

Admin 继承 Operations 的平台运维入口与操作权限，并提供唯一 Organization 的团队治理和全平台知识库管理：

| 能力 | 入口 | 当前真实权威与操作边界 |
|---|---|---|
| 团队成员与平台角色 | `settings?section=organization` | Organization Membership 的 Admin / Operations / Member；Operations 无权读取或修改该团队视角 |
| Workspace 分配 | `settings?section=team-roster` | User 到多个 Workspace 的 Membership；Workspace Admin 只能管理自己有权治理的 Workspace |
| 知识库管理 | `settings?section=platform-knowledge` | [全平台活跃知识库、文章数量与原文字节统计](/business/knowledge-administration.md)，支持筛选、详情及授权原文读取；含私有知识，仅平台 Admin 可用。Embedding 外部仅地址和鉴权 Header，内置仅展示启用状态，Workspace 不感知模型与凭据 |

## 账号与跨工作面能力

- 顶部 Workspace 选择器来自登录身份的真实 Membership；切换 Workspace 保留安全的页面后缀，Task 详情深链退回新 Workspace 的任务列表。
- 个人信息、企业信息、用量和偏好分别位于 `settings?section=profile|organization|usage|preferences`；显示名称、语言、主题、时区和通知偏好以 Account Profile Revision CAS 持久化。
- 通知来自 Task 终态事件，按用户和 Workspace 保存及标记已读；不能由前端定时器虚构完成消息。
- 搜索快捷键进入 Chat 搜索/提问入口；它不绕过资源自身的授权与查询合同。

## 能力完成度与证据口径

“页面存在”不等于“能力完整”。每项能力按以下四级分别陈述：

1. **已实现**：路由、RPC、领域服务和权威存储/运行时链路存在，并有定向测试；
2. **已通过仓库门禁**：相关测试、类型、构建、协议与模块边界验证通过；
3. **已部署**：明确代码快照已构建为不可变镜像并在指定环境完成健康、路由和相关 smoke；
4. **认证业务 E2E**：真实登录 Principal 使用真实 Gateway、Git、Connector 或数据面完成对应读写链路。

受控 RPC fixture 的全路由浏览器检查只证明 production bundle、路由与布局；不能替代第四级。最新验证策略见 [当前纵向切片质量策略与验证边界](/quality/current-slice-quality-strategy.md)，具体部署快照只写入任务 Review 与变更日志，不固化在本页。

## 证据

- Console 路由与角色导航：`components/console/web/src/app.tsx`、`components/console/web/src/components/product-shell.tsx`、`components/console/web/src/pages/settings-page.tsx`。
- 页面数据合同：`components/console/web/src/lib/rpc.ts`、`components/console/web/src/pages/team-settings-pages.tsx`、`components/console/web/src/pages/platform-settings-pages.tsx`。
- 控制面组合与授权：`components/control-plane/internal/bootstrap/application/main.go`、`components/control-plane/internal/transport/rpc/handler.go`。
- Workspace 体验与账号：`components/control-plane/internal/workspaceexperience`、`components/control-plane/internal/iam`。
- 执行与交付：`components/control-plane/internal/bot/task/orchestration`、`components/control-plane/internal/execution/runner`、`components/agent-runner/internal/execution`、`components/agent-runner/internal/workdir`、`contracts/proto/fusion/runner/v1/runner.proto`。
- 数据面：`components/control-plane/internal/knowledge`、`components/control-plane/internal/developmentenvironment`、`components/control-plane/internal/serverless`、`components/control-plane/internal/connector`。

## 相关页面

- [Fusion 产品策略与领域模型](/business/product-strategy-and-domain-model.md)
- [Fusion 系统架构与技术决策地图](/technical/architecture-overview.md)
- [Fusion 桌面工作台体验](/technical/adr/console-workspace-experience.md)
- [SkyMythos Console 前端设计规范](/technical/adr/console-frontend-design-system.md)
- [当前纵向切片质量策略与验证边界](/quality/current-slice-quality-strategy.md)
