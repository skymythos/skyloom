---
type: Architecture Decision
title: 冻结任务创建恢复与运行环境退役
description: 定义启动凭据失效、受管镜像更新和不确定 Start 响应下的安全恢复边界。
tags: [task, creation, recovery, sandbox]
status: stable
updated: 2026-09-30
---

# 冻结任务创建恢复与运行环境退役

创建重试沿用原 Task、创建 Run、请求摘要、冻结规划、Git revision、知识授权身份和历史记录。规划无默认总时长上限的既有决策不变；恢复不得通过重新规划、重选模型、读取旧容器环境或复活 consumed Lease 实现。

## 换代条件与执行边界

启动失败或凭据到期且 Runner 不健康时，或者当前受管运行镜像已更新时，可以准备新的 Sandbox ID 和 RuntimeGeneration。已初始化且健康的 Runner 不因启动凭据过期而换代。

一旦持久化步骤到达 starting_execution，恢复入口必须先查询原 Runner。已有执行时只重建控制面路由和视图，不再次调用 StartExecution。不确定的 RPC 或单独的 NotFound 不足以证明未开始执行；必须同时具有已持久化的结构化 Manifest 拒绝记录，才能允许另一次启动。无法确认时返回 creation_recovery_indeterminate，保留旧实例及历史，不自动重放可能带有外部副作用的工作。

Runner 在实际 Manifest 解码入口产生 EXECUTION_MANIFEST_INVALID 结构化原因，控制面识别为 execution_manifest_invalid。诊断不转发远端原始错误文本或凭据；错误映射保留 gRPC code 和 errors.Is 合同。规划 repair 阶段归一为 generation_repair。

## 重新授权与冻结校验

新启动材料由当前授权服务签发。Skill/MCP 按原 ID、精确版本、摘要和运行锁核对；不重新解析 latest。Yank 阻止新选择，但仍遵守允许已有冻结 Release 使用的既有合同，当前 Workspace 授权撤销会拒绝续签。

知识凭据续签保持原 PolicyID 与 SHA，同时重新核对任务、主体、组织、工作区、选定知识库以及当前访问权限。调用时仍执行实时 Recall 授权。

Artifact 配置必须与原快照一致，重放后最终能力锁必须完全相同。模型身份、协议、网关 authority、容量和价格语义保持冻结；Git 保持原选择和 base revision。运行镜像升级仅更新镜像绑定；工具链重新解析后除 RunnerImageDigest 外必须完全一致，资源和保留策略变化不得借恢复隐式生效。

启动 Lease 和能力下载 token 使用真实最早到期时间。租约签发中途或持久化失败时撤销本次已签材料，不记录明文 token。

## 持久化顺序与旧实例退役

先以创建 Worker 租约和 aggregate revision CAS 持久化新规格及旧实例 journal，再调用 Provider 退役旧运行时。进程在任一副作用后中断，下一 Worker 都从同一 journal 继续，不能生成第二个候选实例。

Provider 必须支持实际退役确认。Agent Sandbox 在校验资源身份后请求 Suspended，并等待 controller-owned Pod 终止或消失；desired state 不是停止证据。CR 已缺失时保守等待相同安装和任务标签的全部 Pod 结束。查询或等待超时保留 pending journal，不创建新实例。

旧实例退役成功后才创建新 Sandbox，旧 Lease 不再复用。任务删除收集当前、恢复以及创建换代历史中的所有实例；普通创建失败不直接删除用户任务记录。冻结 portable SandboxSpec 与 lifecycle spec 在首次 Provider Create 前一起写入检查点，避免崩溃后丢失 Provider 选择。

## 验证证据与限制

确定性回归覆盖失效启动、实际续签、原规划与 Git 保持、退役响应丢失后续跑同一候选、启动结果不确定不重放、真实 server 结构化错误、权限撤销、第二个 Lease 失败时回收第一个 Lease，以及 Pod 观察与超时。PostgreSQL 回归验证换代 journal 跨读取保留以及过期 Worker 无法确认退役。

正在运行的用户任务不作为故障注入对象。单元、协议、数据库及部署 smoke 分别记录证据；这些检查不替代真实用户任务所有业务节点的端到端完成。

## 代码入口

- [创建恢复](../../../components/control-plane/internal/bot/task/orchestration/creation_recovery.go)
- [凭据准备与冻结比较](../../../components/control-plane/internal/bot/task/orchestration/creation_refresh.go)
- [精确能力续签](../../../components/control-plane/internal/bot/planning/capabilityprovisioner/provisioner.go)
- [Agent Sandbox 退役观察](../../../components/sandbox/agent-sandbox/adapter.go)
- [动态 Flow 生命周期](agent-generated-flow-lifecycle.md)
