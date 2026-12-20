---
type: Architecture Decision
title: 个人开发机直接运行工具进程
description: 个人 Sandbox 作为普通开发机直接运行 Git、IDE 和 Agent 工具，保留外层环境与平台访问边界。
tags: [architecture, development, sandbox, processes]
status: stable
updated: 2026-10-19
---

# 个人开发机直接运行工具进程

## 背景与决策

个人开发机是用户长期使用的计算与文件环境。2026-10-19，用户明确确认 Git、code-server 与开发工具应像在普通开发机上一样启动，不需要在开发机内部再创建额外隔离环境。

个人开发机直接启动 Git、code-server、页面终端、Agent CLI 和本地 MCP 工具。内部 namespace、Bubblewrap 能力及首次工作区来源证明不再是个人开发机执行命令的前置条件；已有工作目录和历史执行记录不因此被清空。

## 保留的边界

外层容器与网络配置、个人开发机所有权、平台认证授权和运行代次仍然有效。平台文件入口继续校验目录、拒绝越界路径，并以实际内容版本判断写入冲突；线程归档与清理继续检查活跃会话和未保存内容。

普通工具由启动方负责取消与关闭。需要收尾的同组子进程使用普通进程组处理；页面终端的重连保留原会话，已正常退出 shell 的后台服务遵循普通开发机行为。不再对这类进程作额外 namespace 隔离或完整收容保证。

本决策适用于个人开发机。Workflow 的冻结执行、产物与独立运行时合同沿其现有实现验收，不由个人开发机的修复自动变更。

## 后果与被否方案

个人开发机不再为了启动 Git 或 IDE 要求节点开放嵌套 user namespace；停止后重开可以继续使用原有卷。发布仍需验证真实启动、Clone、IDE 与数据保留，源码更新不代表既有用户实例已经升级。

不采用“先放开共享节点能力以满足内部隔离层”的修复方向，也不通过删除历史来源标记或执行账本恢复工具运行。

相关决定：[个人开发机唯一身份与持久化工作区](personal-development-environment-persistence.md)、[Sandbox 模型与 Git 直接出站边界](sandbox-direct-egress-boundary.md)。
