---
type: Architecture Decision
title: Agent 会话统一日志与可重建 SQLite 投影
description: 使用有版本和校验的本地文件日志保存会话事务事实，通过可重建 SQLite 查询投影与有界 ACP 排队降低逐事件同步开销。
tags: [architecture, agentbot, persistence, acp, journal]
status: stable
updated: 2026-11-10
sources:
  - id: journal-component
    resource: /components/agent-runner/internal/sessionjournal/journal.go
    title: 原子批次、group commit 与单写者文件日志
  - id: local-store
    resource: /components/agent-runner/internal/agentconversation/store.go
    title: SQLite 投影初始化与日志接入
  - id: native-batch
    resource: /components/agent-runner/internal/agentconversation/native_batch.go
    title: 原生事件顺序、幂等与终态批量事务
  - id: acp-queue
    resource: /third_party/acp-go-sdk/notification_queue.go
    title: ACP 有界内存队列与磁盘溢写
---

# Agent 会话统一日志与可重建 SQLite 投影

## 决策与范围

私人 AgentBot 会话继续保存在对应 Sandbox 的持久卷。Fusion 自己维护完整会话事务日志，SQLite 提供列表、权限、队列、幂等和历史查询投影。控制面不新增 PostgreSQL 聊天镜像，CLI 原生文件仍只承担各运行时自己的上下文恢复。

本决策替代[开发机会话存储决策](agentbot-development-local-conversations.md)中 SQLite 为唯一权威的部分，保留其用户归属、gRPC 执行、凭据与 Assistant 分责边界。统一日志覆盖会话 Store 内持久化业务事实，不把代码仓库、项目记忆文件或原生 CLI HOME 变成日志内附件；完整恢复这些文件仍需持久卷备份。

## 文件编码与持久确认

`/workspace/.fusion/agent-conversations/session.journal` 是会话 Store 的权威日志。每帧由 44 字节大端头和 payload 构成；头保存 magic、格式版本、头长度、连续序号、批次 ID、批次数量、批次内序号、payload 长度及头和正文的 CRC32C。payload 记录有版本的事务行事实及基线信息，不通过重新执行历史 SQL 推导业务状态。

批次是原子恢复单位。只有整批写入并成功 `fsync` 后才确认持久成功；并发追加允许共享一次同步。启动时只截断尾部不完整批次并同步截断结果；中间损坏、序号缺口和未知格式必须报错。写入或同步故障后停止继续确认，重开后恢复。稳定 sidecar 锁覆盖追加和基线替换，拒绝第二写者。

业务事务先由 SQLite 校验并形成确定的行变化，再持久写日志，最后提交 SQLite 查询投影及应用水位。SQLite 使用 WAL 和 `synchronous=NORMAL`，持久保证来自日志。日志成功、SQLite 提交失败或进程退出时，重开按日志恢复；调用方未看到成功的请求可能已经持久化，重试必须使用原幂等键。

## 顺序、批量与排队

原生事件保留每个真实类型与正文—工具—正文顺序。同一 Turn 的原生序号连续；重复序号必须内容相同，间隙或冲突使整批回滚。连续事件共用事务，只在批末更新 Turn 与会话文档；终态、最终回复和业务终态事件在同一事务提交。

会话服务使用容量 128 的内存写队列，按最多 256 帧、约 4 MiB 或 5 ms 聚合。单帧最多 256 KiB，因此字节阈值最多超出一帧。完成、失败、审批和输入事件作为提交屏障；执行返回时关闭并等待写入器。运行中取消后仍排空通知并保留历史，但不覆盖取消终态或生成完成回复；记录执行停止后拒绝迟到的普通通知。内存入队成功不构成用户消息受理确认。

ACP 通知继续串行消费。内存层限制为 1024 条及 8 MiB，超过后按序溢写到最多 64 MiB 的临时磁盘队列；响应和协议取消继续由接收循环处理。磁盘空间耗尽或读写故障明确关闭连接并报告错误，不能静默丢通知或无限增长。该临时队列不承担进程崩溃后的业务恢复，持久确认仍以会话日志为准。

接入会话日志的主会话 Manager 不再同步另一份逐轮正文 NDJSON，也不把整轮历史长期留在内存；执行时分配序号，重放时读取已提交投影。未接入会话服务的兼容调用和独立成员路径保留原日志合同，不宣称全部执行路径已统一。产品完整历史 RPC 仍有既有消息尺寸上限，文件可追加不等于无限历史查询已实现。

## 迁移、恢复与删除

存量 SQLite 首次打开时先校验 owner 与路径，再将一致基线持久化到日志；原有会话、审批、幂等、协作、项目、删除和游标状态均须保留。后续事务保存确定行事实，回滚不产生业务日志。SQLite 缺失或应用水位落后时按完整基线及尾部事实重建，不重新执行有副作用的工具。

日志压缩使用持锁的临时文件写入、同步、原子替换与目录同步。重写后的日志使用新代次，SQLite 恢复同时比较代次和水位，避免重置序号后误用旧索引。项目物理清理须以当前剩余事实重写基线，使删除的正文从权威日志中消失；不能只追加墓碑却宣称完成物理清理。

升级前保存一致持久卷备份。新版本写入权威日志后，不允许直接启动忽略日志的旧 Runner 继续写入；回滚需要恢复升级前一致备份或执行明确的数据兼容恢复。备份必须保留日志、SQLite 投影及原生目录，并遵循[本地部署 SOP](../operations/local-minikube-service-deployment-sop.md)。

## 验证边界

验收覆盖文件组件的批次截断、CRC、锁、同步故障及原子重写；Store 的存量迁移、投影丢失与落后恢复、事务回滚、权限、幂等、删除与游标；ACP 超过 1024 条通知时的顺序、响应、取消及容量故障；实际 Manager/gRPC 组合在 5000 条通知后重建 SQLite 并继续原生会话。

测试存在与实际通过分别报告。组件及 fixture 通过不能替代部署后的卷身份、数据保留、实际 Runner 镜像和真实模型业务验证；发布结果以交付证据为准。
