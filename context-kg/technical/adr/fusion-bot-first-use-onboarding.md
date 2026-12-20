---
type: Architecture Decision
title: Fusion Bot 首次使用与个人环境初始化
description: 首次进入聊天的按需初始化、自定义配置、页面 Terminal、重复创建保护与会话就绪边界。
tags: [fusion-bot, onboarding, sandbox, console]
status: stable
updated: 2026-11-04
---

# Fusion Bot 首次使用与个人环境初始化

用户确认包含自定义 Sandbox 参数的 HTML Demo 后，正式接入现有 Console 和个人环境 API。本文记录实现合同；本地测试通过不代表已部署或完成真实模型执行。

## 交互与配置

- 新建云端 Agent 会话先读取用户唯一的个人环境。未创建时在聊天主区域展示启用页，不暴露不可执行的输入框；点击启用前不创建资源。
- 默认值来自平台镜像与规格目录。用户可修改名称、镜像、CPU/内存规格和空闲停止策略。50 GiB 持久存储只读展示；不再提供 SSH 公钥启用项，交互访问使用页面 Terminal。
- 配置弹窗编辑独立草稿；取消不修改、应用只保存草稿、启用才提交。显式选择的镜像或规格失效时要求重新选择，不悄悄替换为默认项。
- 配置和未完成的创建意图按 User ID 保存在当前标签页 sessionStorage；只存配置 ID 和非秘密字段。刷新继续同一意图。聊天文本仍沿用现有内存草稿，不新增浏览器持久存储。
- 创建、启动、会话服务检查依赖后端真实状态，不使用假百分比。就绪后原地回到输入框并恢复焦点；已有草稿保留，不自动发送。
- 暂停或终态失败启动原环境；已删除、恢复失败等状态链接到 Agent Sandbox 恢复入口。查询失败不能推断环境不存在。
- 仅开放云 Sandbox。旧本机页面与接入不再提供执行入口；历史会话和环境绑定保留，不自动迁移或重跑。

## 唯一环境与失败重试

创建前回读用户环境；存在时复用，不覆盖已有配置。创建请求的 body 使用稳定 `onboarding-UUID` actionId；资源 ID 包含用户作用域。后端 PostgreSQL advisory lock 串行化同一用户的创建流程，独立短生命周期锁连接不占用查询池；会话关闭释放锁。

HTTP Idempotency-Key 继续每次生成，因为现有幂等中间件会缓存失败响应。响应丢失时回读环境；网络或 500 等不确定错误保留 actionId 和配置。确定性配置/权限拒绝，且回读确认无环境后，解除配置冻结以允许修改。

## Bot 就绪与 Terminal 边界

Bot 的前端准入为：运行环境 ready、有效 generation、会话服务 workspace-api 健康，以及所选运行时和模型目录可用。后台健康探测约每 15 秒运行，超过 45 秒的数据不作为健康证据；用户可主动重新检查。

终端不作为 Bot 的前置条件。Developer CLI plan 是环境全局开发工具的预配置快照，不能用于阻断 ACP 会话：每轮会话通过独立 home 与绑定模型配置启动 CLI。目录可用不证明二进制实机正常，真正启动失败仍由现有会话错误链路报告。

2026-09-28 起原生 SSH 接入暂停，不再根据公钥配置启动 sshd、生成 SSH 接入端口或签发 SSH 材料；2026-09-29 用户确认连同历史公钥表、字段和兼容逻辑彻底删除。页面 Terminal 继续使用 WebSocket / PTY。旧运行环境的在线停用须通过对应控制面与 Runner 发布、环境升级完成，详见 [Sandbox Gateway 接入边界](sandbox-gateway-task-routing.md#统一接入与当前协议范围)。

## 侧栏指引

顺序为启用 Agent Sandbox、首次 Agent 对话、连接 Git（可选）、使用 Knowledge（可选）。环境完成态使用 Bot 环境就绪条件；对话完成态读取最近 8 个 Agent 会话详情，只有真实用户消息或 Turn 才计入，空 prepare 会话不计入。此有界窗口可能不包含更早的已完成对话。

云环境未就绪时禁用项目读取和创建入口，保留历史会话入口。旧本机目标不可执行；整体 Sandbox 健康指示不要求 SSH 服务。

## 证据与交付边界

- 前端实现：`agent-environment-onboarding.tsx`、`personal-environment-config.tsx`、`agent-environment-readiness.ts`、WorkspaceChatPage 与 ProductShell。
- 后端实现：developmentenvironment Service、creation_lock，以及 agent-runner sandbox 的页面 Terminal 与会话服务。
- 验证结果与四档视口记录见[本轮任务 Review](../../tasks/todo.md#2026-09-24-fusion-bot-首次使用正式实现)。
- 未部署、未提交；独立 PostgreSQL 集成测试与本地 HTTP fixture 浏览器检查均不替代真实注册、Kubernetes 资源创建及模型执行 E2E。

相关合同：[Console 前端规范](console-frontend-design-system.md)、[云 Sandbox 唯一执行模式](cloud-sandbox-only-execution.md)、[Workspace Agent 会话边界](workspace-agent-chat-orchestration-and-memory.md)。
