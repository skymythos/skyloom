---
type: Architecture Decision
title: SkyBot 项目派发由 Runner 本地协调
description: 将项目派发账本、依赖调度和执行恢复归属 Runner，平台保留人工审批、实时授权与执行资料准备。
tags: [skybot, projects, dispatch, runner, recovery]
status: stable
updated: 2026-11-13
---

# SkyBot 项目派发由 Runner 本地协调

## 背景

项目 Thread、原生执行与交付事实位于 Sandbox。中心持有派发队列，再回调同一 Runner 查询、创建及恢复 Thread，增加了往返与跨存储协调，并使本地执行依赖中心持续推进。

## 决策

具备新协议的主会话以完整组织、用户、工作区、项目和主会话作用域确定唯一派发归属。没有旧派发历史的作用域交给 Runner，以统一持久日志及本地投影管理意图、依赖、容量、Thread 绑定、受理、取消和恢复。已存在 PG 派发历史的作用域保留旧路径；已确定的 Runner 归属不能因网络错误回退 PG。混合版本的旧写入由数据库屏障拒绝。

平台保留实时身份与工具策略、人工审批、不可变初始授权快照，以及模型、Git 和外部能力的资料准备。Runner 在本地可执行边界发出持久准备请求，平台通过既有受控连接领取并返回结果；平台不重新承担依赖调度或 Thread 创建。人工决定只有在 Runner 成功受理，或按相同持久命令精确对账后才生效。

本地执行受理与派发状态在同一事务内提交，迟到的平台准备结果受代次约束。取消先封闭稳定执行身份；恢复时缺少真实停止证据的执行继续占有未完成义务，不自动重放、不放行后续版本。失权后的资源回收使用持久来源证明，不重新授予执行权限。项目查询与工作台以 Runner 事实生成投影。

## 后果与被否方案

平台依旧参与新执行的授权及凭据准备，本地协调不承诺脱离平台后继续启动任意工作。当前个人机器缺少受信执行回收端点，禁止新建本地派发作用域，已有 PG 历史仍保留兼容。

不采用只把 MCP 端点挪到 Runner、核心队列继续留在中心的方案；不采用按单条操作在两端切换所有者、网络失败回退或不确定执行结果自动重发的方案，避免双重调度与重复执行。

本地竞态、日志恢复和真实 PostgreSQL 与独立 Runner 的组合已有测试覆盖；尚未部署，真实模型及线上业务验收另行进行。

## 相关决策

- [Sandbox 项目本地协调与中心元数据收敛](sandbox-local-project-coordination.md)
- [Projects 协调与执行的运行时边界](projects-coordination-runtime.md)
- [Agent 会话统一日志与可重建 SQLite 投影](agent-conversation-journal-and-projection.md)
