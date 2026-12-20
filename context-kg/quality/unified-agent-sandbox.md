---
type: Quality Report
title: 统一本地与远程 Agent Sandbox 验证
description: 记录托管目录、环境绑定、Connector 和统一 Console 的实施证据及未验证范围。
status: stable
tags: [quality, sandbox, local-machine]
updated: 2026-09-20
links:
  - https://github.com/SkyMythos-ai/fusion-harness/blob/b25a051e9c47e9b19a294414099bdfcfdada6050/context-kg/technical/adr/local-machine-native-execution.md
---

# 统一本地与远程 Agent Sandbox 验证

## 实施范围

Agent Sandbox 使用本地/云端页签，支持同时存在。本地下载后通过 `setup` 初始化统一托管根、探测 Codex/Claude/Pi、授权 Workspace 并建立出站 WSS。项目与会话在 PostgreSQL 保存不可变环境定位，执行数据仍由目标环境的 SQLite/文件管理；本地复用项目、会话、文件与审批界面。CLI 使用用户自己的登录与默认模型，不向平台上传凭据。

Project 先于 Conversation 做 CAS 环境绑定，避免同项目首次并发请求选中不同机器。相同幂等 Key 在不同机器请求中冲突。离线、撤权、CLI 缺失或绑定冲突均不回退云端。嵌入式平台助手显式使用云端，避免继承外层机器页面的环境。

## 已验证证据

- Go 全模块回归已执行；新增控制面、Host、CLI、协议、幂等与模型选择测试通过。`go test -race` 验证环境绑定、relay、conversationworkspace、machineagent、localcli；受影响控制面 `go vet` 通过。
- 真实隔离 PostgreSQL 验证绑定持久化、owner/Workspace 拒绝、并发 CAS、同项目双机器仅一方成功且失败方无 Conversation 残留；新并发场景连续 10 次通过。
- 真 Connector 进程通过 TLS/WSS，覆盖项目创建、prepare、会话执行、历史、文件读写与断线拒绝。该测试的控制面身份注册表与绑定 Store 使用内存夹具；PostgreSQL 持久化单独验证。CLI 使用测试进程，不冒充真实登录或模型服务。
- 重连后旧会话可继续；空白 accept 响应返回不可用，并保留有界 reconcile，确认终态才释放能力租约。
- Pi 生成扩展与真实 MCP SDK/Node 完成协议及私有 CA 互操作；Codex/Claude/Pi 输入和临时凭据配置有定向测试。
- macOS ARM64 和 Linux ARM64 在 `CGO_ENABLED=0 GOWORK=off` 下编译成功；产物分别为 Mach-O arm64 与静态 ELF aarch64。未据此声称 Linux ARM64 真机执行通过。
- 生产构建浏览器在 390、768、1024、1440px 验证 Agent Sandbox 和本地聊天：文档宽度等于视口、登记弹窗可操作、Tabs 左右键及焦点正常、激活状态 computed style 生效、发送按钮可达。
- 浏览器受控 HTTP 验证本地 send 携带正确机器 header/runtime、不携带云端 modelRef；发送失败保留草稿；离线状态禁用发送；无页面运行异常。
- 组件边界与部署合同检查、全部 Go 模块构建、TypeScript 和 production build 通过；完整前端回归 155 个文件/1274 项测试全部通过（4 workers）。

## 回归中修复的问题

`make verify` 首轮发现问题创建测试以固定 sleep 推测运行状态，改用确定性进程屏障后目标连续 50 次、包连续 3 次和 race 通过。前端完整运行发现请求测试直接按对象读取标准 Headers，已改为标准 Headers API；SSE 用例中异步 act 等待虚拟时钟推进导致负载下悬挂并污染后续测试，改为同步推进计时器、每例结束恢复真实时钟；随后 4 workers 全量通过，未放宽超时或删除断言。

## 证据边界与运维要求

- 浏览器使用生产静态产物和受控 HTTP 响应，后端集成使用独立 PostgreSQL/Connector/CLI 夹具；两者不等于已部署环境的登录业务 E2E。
- 未调用真实付费模型，未验证所有已安装 CLI 版本的登录状态、恢复或 Claude/Pi 自动执行。探测可执行文件不代表已登录。
- Claude/Pi 需要平台 `automatic` 且本机显式 `--allow-unattended`；Codex 支持页面逐次审批。本机使用启动用户权限，不构成 OS 隔离。
- 外部仓库原目录关联/搬迁、跨机器同步、全部云端成员/sidecar 能力等不属于本轮已验证范围。
- Public MCP 复用 HTTPS `FUSION_PUBLIC_BASE_URL` 与现有 Gateway。Node 私有 CA 使用 `--ca-file`；不关闭 TLS 验证。当前能力注册表与机器连接驻留进程内，多副本跨进程路由不属于本轮交付。
- 功能提交为 `88d159ad`，本地 main 合入记录见任务 Review 和 Git 合并提交。未部署 OrbStack、未修改线上数据或用户 CLI 凭据。
