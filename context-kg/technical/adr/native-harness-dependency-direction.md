---
type: Architecture Decision
title: 原生 Harness 核心与消费方端口
description: 由消费方拥有执行端口，具体驱动封装协议，共享定义独立于业务模型与传输契约。
tags: [runtime, harness, ports, dependency, acp, testing]
status: stable
updated: 2026-11-01
sources:
  - resource: ../../../libraries/agentruntime/descriptor.go
    title: Harness 自有定义
  - resource: ../../../components/agent-runner/internal/agentsession/port/session.go
    title: Bot 消费方端口
  - resource: ../../../components/agent-runner/internal/harness/acp/connection.go
    title: 驱动内部的 ACP 握手
  - resource: ../../../scripts/check-component-boundaries.sh
    title: 依赖方向门禁
---

# 原生 Harness 核心与消费方端口

## 背景

仅将厂商函数集中到共享包，没有解除 Bot 业务对原生协议的依赖；共享包又接收 Task 的冻结业务模型、承担具体 owner 接线。共用定义嵌入传输 DTO，也使核心依赖外层契约。用户要求唯一性与内聚性，并明确指出依赖方向问题。

## 决策

消费方拥有执行端口，具体驱动实现它，组合根负责注入。Bot 的问答、审批、事件持久化、会话身份及进程回收继续归业务所有；启动后的协议握手、认证、恢复、配置、通知与失败解码由具体驱动处理。Task、Automation 保留现有消费方接口与具体驱动，不强行统一成完整通用 Agent 协议。

共享核心只接收原生路由所需输入，不接收 Task、Bot 的仓储或模型对象。具体驱动负责转换。共享 ACP 工具只能服务驱动，不能反向依赖业务 owner；具体 owner 接线归对应驱动。跨组件定义由核心自有，传输端按需要编码；删除已无生产消费者的重复描述类型，HTTP JSON 保持原形状。

保留单一真实 npm 安装锁，版本、镜像、补丁和 smoke 同源；不在运行容器浮动更新。既有执行的冻结选择、未知旧版本、停止后升级并保持停止的流程不变。

## 后果与否决

上游 CLI 或 ACP SDK 变化在具体驱动和安装边界处理；新增能力先验证真实进程，再决定是否扩展消费方端口。业务只消费其确实需要的能力。不同业务拥有不同生命周期，不建立第二个会话 owner、通用 Runtime 服务、版本投影或完整 ACP 替代。

依赖门禁同时禁止反向 import 和业务内的协议 metadata 编解码，并允许具体驱动使用 SDK。沿用 T3 的外部边界替身、真实编排与持久化测试，以及重构前冻结的交互回放；有限回归不能构成全功能形式化等价证明。

实现与本轮验收见[原生 Harness 纳管](../native-harness-unification.md)。
