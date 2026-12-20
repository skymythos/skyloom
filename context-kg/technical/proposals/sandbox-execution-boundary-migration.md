---
type: Technical Proposal
title: Sandbox 内层隔离清理实施记录
description: 记录 writer、Bubblewrap、专用 seccomp 的删除范围、旧开发机升级兼容与验证边界。
status: draft
updated: 2026-10-29
tags: [sandbox, runner, cleanup, migration]
sources:
  - resource: ../../../components/agent-runner/internal/bootstrap/workflow/main.go
  - resource: ../../../components/agent-runner/internal/workdir/project/workspace_checkpoint.go
  - resource: ../../../components/sandbox/agent-sandbox/runtime_isolation.go
  - resource: ../../../libraries/sandbox-lifecycle/runtime_images_json.go
  - resource: ../../../deploy/images/browser/serve.mjs
---

# Sandbox 内层隔离清理实施记录

## 范围

落实 [Sandbox 执行边界](../adr/sandbox-agent-execution-boundary.md)：删除额外 writer/Bubblewrap 隔离及其专用 seccomp 安装依赖。本轮只修改代码、部署定义和说明；不合并、推送或更改运行集群，不删除存量卷与数据。

## 现状核对与方案收敛

最初的迁移蓝图把 writer 包的 Quiesce/Proof 能力当成现行生产合同，提出迁出全部本地状态和新增 Provider 停稳证明。重新沿当前源码核查，生产没有 Quiesce 调用，个人开发机已经不注入 writer，文件控制权命令固定返回 control_not_required，checkpoint 已使用内容变化检测。

因此实施按当前产品行为清理，不新增管理容器或分布式状态迁移。不把本轮描述为实现全写者停稳、不可篡改的 Sandbox 内数据库或会话间隔离。

## 删除与保留

删除 writer 包、namespace 握手与生命周期 FD、内层 seccomp、writer journal、调用方配置和隔离上下文；Workflow 与 Development 对齐直接执行。删除节点 profile 生成器、制品、DaemonSet/ConfigMap、Helm values/schema 接线、Control Plane flag、Adapter 配置和镜像内 Bubblewrap 构建。

保留平台授权与租约、任务 attempt/generation、取消与进程组收尾、PTY/IDE 生命周期、活动会话保护、文件 owner 锁及回执恢复、文件路径和 revision 检查、checkpoint 采集变化检测。后台自行脱离进程组的程序可继续存在于其 Sandbox 中；整体容器结束时才回收全部进程。

浏览器直接启动 Chrome，沿用既有参数并共享 Sandbox 文件视图。有头显示和按需 noVNC 不变；不以新增特权、宿主挂载或自定义 seccomp 替代 Bubblewrap。

## 存量升级

新建环境使用 RuntimeDefault。旧开发机沿现有停止、确认 Pod 已退出、运行时升级 CAS、恢复路径处理，保留 PVC。

运行时快照用通用 RuntimeIsolationRevision 记录精确观测配置。同镜像由旧 Localhost 切回 RuntimeDefault 也需完成升级；旧 writerSeccompProfile 只在读取旧日志时转换，新序列化与配置不再输出该字段。未知或不匹配的配置拒绝升级，不静默丢弃 CAS 身份。Helm 明确拒绝旧 writerIsolation 与旧 CLI 参数。

数据库初始化只删除废弃 workspace_writers 表，保留业务执行、文件资源与回执。旧节点 profile 文件不再被新运行时引用；本轮未操作宿主文件，待旧运行时全部退役后单独清理。

## 验证与缺口

受影响 Runner 定向测试、Sandbox Adapter 测试、控制面 application/command 测试、升级日志转换与同镜像 CAS 回归、Helm 渲染与废弃配置拒绝测试已通过。受共享契约影响的全部 Go 模块竞态测试与构建、增量 lint（0 issues）、组件边界检查均通过。基于已有工具链镜像叠加当前 Runner 和浏览器启动器、删除 bwrap 的本地验证镜像通过 Runtime 完整 smoke 与开发机 smoke；这不是从零重建全部基础镜像。

本轮未部署；真实浏览器下载/渲染、存量开发机升级、集群冷启动和业务模型调用不在已完成证据内。容器 smoke 与替身测试不代表真实集群业务验收。
