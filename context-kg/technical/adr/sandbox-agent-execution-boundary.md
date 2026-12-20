---
type: Architecture Decision
title: Sandbox 作为 Agent 执行边界
description: 移除 Sandbox 内部 writer、Bubblewrap 与专用 seccomp 安装链，Agent 和工具直接运行在已有 Sandbox 中。
status: stable
updated: 2026-10-29
tags: [sandbox, runner, browser, execution-boundary]
---

# Sandbox 作为 Agent 执行边界

## 背景

用户确认 Sandbox 已是 Agent 的执行环境，不需要再用 writer/Bubblewrap 包装每次命令。节点 writer profile 的用途是放行 Bubblewrap 建立内层命名空间和挂载，并不是独立业务能力。

实施前重新核查发现：个人开发机已经直接执行命令；文件编辑已取消独占控制权授予；checkpoint 只串行文件 API，并检测采集期间内容变化；writer 停稳接口没有生产调用。早期方案把包内能力误当成现行生产合同，不能据此新增一套外部协调器。

## 决策

- Agent、终端、IDE、Git、MCP 和浏览器直接运行在 Sandbox 内，删除内层 writer/Bubblewrap、过滤器、生命周期账本和专用 seccomp 安装链。
- 保留 Sandbox 本身的非 root、只读根文件系统、禁止提权、cap-drop ALL、RuntimeDefault、资源配额及平台授权边界。Sandbox 内不承诺会话之间的进程、文件或凭据隔离。
- 保留当前任务取消、进程组收尾、会话 busy 保护、文件回执恢复、revision 检查、attempt/generation 校验与 checkpoint 内容变化检测。进程组信号不能证明 detached 后代全部结束；完整运行环境回收由容器生命周期负责。
- Sandbox 本地执行数据库用于恢复，不授予平台权限。控制面继续验证身份、租约、代次及结果接受；本次不新增管理容器或改变这些协议。
- 有头浏览器继续使用按需 Xvfb；远程视图继续使用按需 noVNC，不新增桌面发行版。浏览器沿用现有 `--no-sandbox` 参数，与其他工具共享 Sandbox 文件视图，不再声称具有独立浏览器隔离。

## 后果

新运行时不再依赖节点安装 writer profile。旧开发机保留工作卷，经已有停止、升级和恢复流程原子切回 RuntimeDefault；旧快照只为迁移读取，不作为新配置入口。当前代码与验证进度见[实施记录](../proposals/sandbox-execution-boundary-migration.md)，本决策不代表已部署。

## 被否方案

- 只删除安装 Pod，留下命令启动与 profile 引用：重建后会失败。
- 保留空 writer 包或用 killpg 签发旧停稳证明：留下死接口或虚假的一致性保证。
- 为无人消费的旧 Proof 新建分布式管理面：扩大范围，不能改善现有产品链路。
