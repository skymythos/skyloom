---
type: Verification Record
title: Agent Runner 分层与术语迁移验证
description: 记录 Runner 能力分层、typed 调用、Automation 升级及生命周期修复的本地证据与未验证范围。
tags: [quality, agent-runner, automation, migration]
status: stable
updated: 2026-09-29
---

# Agent Runner 分层与术语迁移验证

实现范围与合同见 [Runner 能力边界 ADR](../technical/adr/agent-runner-module-boundaries.md)。实现阶段在已有 CLI 改动和并行 SSH 删除的共享工作区完成；该阶段未提交、推送或部署。下表记录共享工作区验证，独立合入校验另列。

## 行为检查

- typed Agent Session：错误 owner/代次、跨 Workspace 审批、重复审批、Turn 重放与事件消费者失败。
- Memory Append：授权、Invocation ID 幂等与重复追加。
- Automation：同 Run 准入、恢复代次、旧 writer、取消等待真实退出、终态落盘失败、重启 unknown/no-replay、快照隔离。
- 生命周期：并发/重复 Close、停止准入、worker 退出后关 journal；重复 Claude Prepare 保留原 socket；错误数据库 owner 不修改 schema/WAL。
- 升级：历史冻结版本按原摘要验证且拒绝篡改；旧 Run ID 可读；旧运行目录保持绝对路径，新旧目录冲突拒绝启动。
- 终态订阅：阻塞观测回调时仍能取得全部已提交终态 backlog；旧 Attempt 事件在内存和持久 journal 均被拒绝，重点回归 `-race -count=20` 通过。
- 启动：相对路径配置不写入任何状态；次要 Web 端口占用返回失败并释放已绑定主端口；取消回收全部 HTTP Serve。
- 门禁：违规依赖、旧生产术语、原生 flag、内部退出，分别经 rg 与 grep 回退验证非零退出。

## 最终状态

| 检查 | 结果 |
| --- | --- |
| `make verify` | 通过：Proto/OpenAPI 生成、组件/依赖/命名门禁、各 Go Module vet/test/build、前端类型检查与 production build |
| Console tests | 186 文件、1,542 项通过；未修改产品交互，仅同步并行 SSH 清理后个人入口的过时测试断言 |
| `make test-postgres` | 独立临时 PostgreSQL 16，Control Plane 全模块 2,079 项通过、14 项跳过、0 失败 |
| Runner 相关 `go test -race` | bootstrap、command、Automation 应用/HTTP、Supervisor、managed、Session、Conversation、memory、gateway、project workdir/IDE、machineagent 通过 |
| Control Plane PostgreSQL race | Agents（含 function/routine）与 execution/recovery 通过；不代表所有 Control Plane 包都以 race 运行 |
| 恢复/终态订阅专项 | `-race -count=20` 通过；测试同时核对内存投影和持久 journal 中旧 Attempt 事件被拒绝 |
| 合同升级 | `contracts/automation` 通过历史 Schema/Digest、不可篡改、持久 Run ID 与 Bot 身份 JSON key roundtrip 回归 |
| 知识库 | 117 concept、10 index，OKF lint 无错误、无警告；全部本次重命名入链与现行源码链接已修正 |
| 格式与变更边界 | gofmt、`git diff --check` 通过；已有 dirty/untracked 与 staged tasks 删除保持 |

全仓首次检查遇到并行 SSH 删除中的 OpenAPI 生成/测试中间状态，待该接线稳定后整套重跑通过。Runner 并发检查曾暴露终态订阅窗口，已修复并重跑。没有把首次失败或历史部署结果记作本轮通过。

以上实现验证完成时未提交、推送或部署；没有真实模型、原生 CLI/IDE 业务或存量卷升级 E2E 证据。新版本部署必须同步配置与协议，并通过 `automation.persistence.existingClaim` 指向原持久卷。旧数据目录原址定位与静态 Chart 检查不能代替实际卷升级验收。

## 本地 main 合入校验（2026-09-29）

用户授权将本轮合入本地 `main`。提交内容通过独立索引和导出快照构造，排除并行 SSH 下线、Console 和 tasks 目录删除；历史任务文件仅修复本轮重命名所需的入链，已有删除意图继续留在共享暂存区。Runner 原有 SSH 接线随启动装配迁移，后续下线仍由并行任务独立完成。

合入核对修复了飞书完成通知错误使用 Runner `/automation/runs` 路径的问题；通知继续使用 Console 实际存在的 `/cowork/runs` 页面路由。独立候选的 `make verify`、Runner 与 Control Plane 全量 test/vet/build、Helm 与 Runner 相关 race 已通过；Console 为 190 文件、1,558 项通过，production build 通过。候选知识库 OKF 基础结构通过；因保留 `main` 的历史任务目录及不提交本地 output 产物，仍有 4 条既有 tasks 索引警告和 1 条本地产物链接警告，这些不等同于共享工作区的零警告结果。

本轮仅本地集成，不推送或部署；原生 CLI、真实模型与存量卷升级 E2E 的验证边界不变。
