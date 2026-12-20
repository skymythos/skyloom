---
type: Quality Strategy
title: 当前纵向切片质量策略与验证边界
description: 规定当前纵向切片的证据阶梯、验证层级、部署验收和认证业务 E2E 边界。
tags:
- quality
- testing
- contract
- evidence
status: stable
links:
- architecture-overview
- role-aware-console-capability-map
- console-workspace-experience
- console-frontend-design-system
- sandbox-local-dag-runtime
- local-orbstack-service-deployment-sop
- acp-stage-agent-runtime-and-runner-state
- task-embedded-agent-ide-and-acp-session-ownership
updated: 2026-10-17
evidence_count: 27
---

# 当前纵向切片质量策略与验证边界

## 质量目标

质量目标不是用一次绿色构建证明“平台完整”，而是让每个产品声明都能追溯到对应证据。[Fusion 系统架构与技术决策地图](/technical/architecture-overview.md) 的关键 seam 包括：角色与 Workspace 授权、控制面领域持久化、Sandbox/Runner 执行、DAG/Artifact、Knowledge/LightRAG、Connector Secret、开发机与 Serverless、Console 路由和真实部署。任何单层验证都不能替代其它层。

## 证据阶梯

| 等级 | 能证明什么 | 不能证明什么 |
|---|---|---|
| 源码与静态检查 | 路由、RPC、类型、迁移、依赖边界和安全不变量存在 | 代码在运行环境可用 |
| 单元/组件/合同测试 | 指定状态机、权限、Revision、映射和错误路径符合合同 | 多进程、真实存储、浏览器或外部系统贯通 |
| `make verify` | Proto、模块边界、Go、Console 测试/类型/生产构建作为一个仓库门禁通过 | 镜像已构建、已部署或业务已登录运行 |
| production bundle + RPC fixture 浏览器 | 真实前端制品的路由、查询状态、交互、布局和可访问性在受控数据下成立 | 真实身份、数据库、Provider、Gateway、Git 或外部 Connector |
| 已部署制品检查 | 指定代码快照已进入不可变镜像，Deployment/Route/静态资产/健康入口有效 | Sandbox 隔离、真实 Task 或每项业务写操作 |
| 基础设施 smoke | Runtime、NetworkPolicy 正反路径、Web runtime、Collector/Backend canary 的指定链路有效 | 登录用户的产品流程、外部 Gateway/Git 权限 |
| 认证业务 E2E | 真实 Principal 在指定 Gateway、Git、Connector、LightRAG 或 Provider 配置下完成一条业务主链 | 任意租户、任意 Provider、生产容量、高可用与灾备 |
| 生产验收 | 已定义环境的容量、升级、回滚、审计和 SLO 证据成立 | 未覆盖的环境或未来版本 |

报告必须使用上述级别的准确名称。特别是“页面能打开”“Console 无报错”“Pod Ready”“Task 完成”分别属于不同事实，不能合并成“功能已全部上线”。

## 当前能力验证地图

| 切片 | 当前已有验证 | 仍需单独证明 |
|---|---|---|
| Identity / Workspace / Account | Organization、Membership、Workspace 生命周期、Account Profile CAS、权限拒绝与 PostgreSQL migration 测试 | 多真实账号的跨 Org 邀请、角色切换与恢复窗口 E2E |
| Workspace Experience | Chat/通知/收藏/安装/最近使用、模型策略和 Connector 暴露策略的用户/Workspace 隔离与持久化测试 | Chat 通用 LLM/Agent 化；生产通知渠道与跨浏览器真实账号 E2E |
| Task / Runner / Artifact | Creation Job lease/fencing、DAG、Retry/Rework、pause/cancel/resume、SQLite 恢复、冻结文件、Diff、显式 PR/MR 发布与凭据不落盘回归 | 原生 ACP Session 进程级 resume、跨 Sandbox 恢复、更多发布 Provider E2E |
| Agent Session / IDE | Codex/Claude ACP、Stop/follow-up/intervene、单 owner/多 observer、Attempt-scoped code-server、Gateway generation/path/token fencing | 两个真实账号协作、所有企业 Gateway、官方 Extension 全矩阵 |
| Registry / Marketplace | PostgreSQL Stage/Flow/Capability Draft/Release/Tag、Digest、CAS、Bundle、来源同步和 Task 精确冻结 | 完整发布审计、Public 审批与第三方 Marketplace 生产供应链 |
| Development Environment | `user_id` 唯一聚合、50Gi PVC identity、同卷 Stop/Start、终端活动租约、空闲停止/永不停止、七天软删除恢复、强确认 Purge、挂载失败关闭、用户级 HTTP/OpenAPI 与 SecretLease | 每日对象存储备份/恢复、健康 legacy Pod 冻结复制、SSH/IDE 活动租约、break-glass 审批审计、在线扩容、多 Provider conformance、真实集群持久化与长时会话 E2E |
| Serverless | Function/Trigger/Invocation PostgreSQL 合同、Flow 校验、Invoke→Task 与状态投影测试 | 公网 Trigger 认证/限流、生产调度、重试与真实流量 E2E |
| Knowledge / Connector | LightRAG Namespace、对象引用、Scope/Grant、实时 Recall Evidence、Lark/Slack/自定义 OAuth 与 Secret Broker 定向测试 | 图片 VLM 生产 E2E、空间扫描/Webhook、原系统 ACL 映射和外部 OAuth 业务 E2E |
| Observability | OTLP 环境下发、Run/Trace/Metric 查询适配、Victoria canary 与 Task 投影测试 | 生产容量、长期保留、完整 Logs 与告警闭环 |
| Role Console | production Router、角色可见性、真实 RPC seam、设计系统和完整桌面路由/查询/详情矩阵 | 认证 Member/TL/Ops 对每个高风险写操作的业务 E2E |

## Console 路由与桌面验收

路由清单以 `components/console/web/src/app.tsx` 为入口，并继续展开 ProductShell 的角色导航、`settings?section=*`、页面 `view/type` 查询状态、创建/编辑抽屉和可构造的详情深链。只抽查首页、Task 或 Settings 不能声称“逐页检查”。

页面框架、设备范围、生产样式、真实组合和视口要求统一读取 [Console 前端工程与验收规范](/technical/standards/console-frontend.md)，本策略不另存一套尺寸规则。

检查标题、工具栏、主操作、空态、表格/列表、抽屉/对话框、固定栏、横向溢出和极长文本。通过可验证的 DOM 尺寸、交互结果、Console/Page Error 和截图人工复核共同判断，不能只看 `scrollWidth <= clientWidth`。

fixture 结果必须明确标为 fixture；如果要证明业务链路，需换成真实登录态和真实后端，并记录用户、资源和副作用。产品能力清单见 [SkyMythos 角色化 Console 能力地图](/business/role-aware-console-capability-map.md)。

## 变更对应门禁

`make verify` 是全仓聚合入口。以下变更还需要附加检查：

- Context-KG：Context-KG lint、索引/双向链接、`git diff --check`；
- Proto/跨 Component：`make proto-generate` 后 `make proto-check`，并运行调用两端定向测试；
- Runner 状态、并发或恢复：相关 supervisor/state/gRPC 测试，必要时 `go test -race` 与 fresh-process 回归；
- 数据库领域：memory repository 行为测试 + PostgreSQL migration/integration 测试；
- Secret/Connector：不回显、不落 Snapshot/route/log 的负面断言，以及 Lease 过期/撤销路径；
- Console：定向 Vitest、TypeScript、production build、完整桌面路由矩阵；
- 部署：从明确代码快照构建不可变 digest，按 [Fusion 当前服务部署 SOP（OrbStack）](/technical/operations/local-orbstack-service-deployment-sop.md) 分层验收。

## 获授权的实现任务交付

提交、合并、推送与部署以当前任务及仍适用的既有授权为准，遵守根 `AGENTS.md` 与 `lefthook.yml` 交付门禁。知识库记录本身不扩大授权；用户已要求合入 main 并部署 OrbStack 时，在代码与验证完成后执行以下交付检查：

1. 只提交本次功能边界并合入 `main`，共享工作树的无关改动保持隔离；
2. 推送 `origin/main` 并核对本地、跟踪分支和远端指向；
3. 从最终确认的提交或明确记录的干净 detached 快照构建镜像，不复用来源不明的旧制品；
4. 显式使用 `kubectl --context orbstack` 更新本地环境，并记录各独立镜像 digest；
5. 完成健康、路由、静态资源、相关基础设施 smoke，并对需要的能力执行认证业务 E2E。

纯文档、分析、评审、诊断，或用户未授权相应交付动作的任务不触发上述发布动作。验证失败的代码不能以“先提交部署再说”绕过门禁。

## 跨层不变量

- Workspace、Organization 与 User 是每个 RPC 的授权事实；角色视角、隐藏菜单或 URL 参数不能授权。
- 已发布 Flow/Stage/Capability 不可原位改写；Task 冻结精确 Release、Digest、Model、Git、Knowledge、Runtime 和 Toolchain。
- Stage 只有在 `result.md`、非空 `artifacts.json` 与全部必需 Artifact 通过路径、大小和摘要校验后才能完成。
- WebSocket 事件序号对单 Task 单调递增；迟到 HTTP Snapshot 不能回滚已消费的状态。
- Pause/Cancel 必须持久化为对应 Task 终态或可恢复态；不能把控制中断误投影为普通失败。
- Stage 文件与 Diff 只读取冻结 Revision；浏览器和 Control Plane 不直接读取 Runner 工作目录。
- 发布 PR/MR 的凭据只按调用瞬时解析，不能进入 TaskSpec、Snapshot、持久化请求、路由、Artifact、事件或日志。
- LLM、Git、企业内容和自定义 Connector Secret 不回显；Sandbox/开发机只通过受控 Secret/Lease 获得最小集合。
- LightRAG 是 Knowledge 正文与索引唯一数据面；Control Plane 不能建立影子 Chunk/Embedding 存储。
- Runtime 是 Task 派生执行实例；页面不能把硬编码 Provider、Ready 或资源数字冒充观测事实。
- 失败、空数据、未知历史字段与未接入能力必须显式呈现，不能用 fixture/default 推导成功。

## 证据

- 聚合门禁：`Makefile`、`README.md`、`protocol/README.md`。
- Console：`components/console/web/src/app.tsx`、`components/console/web/src/components/product-shell.tsx`、`components/console/web/src/lib/rpc.ts` 与对应页面测试。
- Control Plane：`components/control-plane/internal/transport/rpc`、`internal/task/orchestration`、`internal/workspaceexperience`、`internal/developmentenvironment`、`internal/serverless`、`internal/knowledge` 与 `internal/connector` 测试。
- Runner/Gateway：`components/agent-runner/internal/execution`、`internal/workdir`、`internal/transport/grpc`、`components/sandbox-gateway/internal/gateway` 与 Runner V1 协议测试。
- 部署：`deploy/helm/deploy-local.sh`、`deploy/tests/smoke-real.sh`、`deploy/helm/fusion-harness/`；Agent Sandbox 前置验收位于 `deploy/prerequisites/agent-sandbox/`。

## 相关页面

- [Fusion 系统架构与技术决策地图](/technical/architecture-overview.md)
- [SkyMythos 角色化 Console 能力地图](/business/role-aware-console-capability-map.md)
- [Fusion 桌面工作台体验](/technical/adr/console-workspace-experience.md)
- [SkyMythos Console 前端设计规范](/technical/adr/console-frontend-design-system.md)
- [Sandbox 内 DAG 与 Stage 运行时](/technical/adr/sandbox-local-dag-runtime.md)
- [Fusion 当前服务部署 SOP（OrbStack）](/technical/operations/local-orbstack-service-deployment-sop.md)
- [ACP Stage Agent Runtime 与 Runner 持久执行态](/technical/adr/acp-stage-agent-runtime-and-runner-state.md)
- [Task 内嵌 Agent IDE 与 ACP 会话所有权](/technical/adr/task-embedded-agent-ide-and-acp-session-ownership.md)
