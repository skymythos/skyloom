---
type: Architecture Decision
title: Skybot 在同一可视浏览器中执行受控操作
description: 默认人工预览按需授权给当前会话，复用浏览器画面并显示真实动作，保留人工接管和独立自动化的生命周期。
tags: [skybot, browser, computer-use, sandbox, mcp]
status: stable
updated: 2026-11-14
sources:
  - id: visible-browser-implementation
    resource: ../../../components/agent-runner/internal/browserpreview/agent.go
    title: 可视浏览器控制与生命周期
  - id: browser-session-tools
    resource: ../../../components/agent-runner/internal/agentconversation/local_session_browser_mcp.go
    title: 本地会话工具与动态授权
---

# Skybot 在同一可视浏览器中执行受控操作

## 背景

用户希望实时看见大模型对网页的点击和输入。已有个人 Sandbox 的人工 Chrome 与 noVNC 能显示真实网页，但与 Agent 脚本自动化使用独立页面和登录态。单独增加截图或另一只后台浏览器无法满足同一画面的操作体验。

## 决策

保留默认关闭、独立 profile 和按需回收的预览浏览器。用户将其明确交给当前聊天会话后，Skybot 通过 Runner 本地 MCP 控制同一浏览器；复用固定版本的 Playwright、CDP 和 noVNC，不另外启动 Agent 框架或桌面虚拟机。页面结构用于普通交互，截图和坐标用于需要视觉定位的网页。

真实动作的执行位置显示指针、目标高亮、点击波纹与完成或失败状态。标记不截获输入，不进入无障碍树，并遵循减少动效偏好。人工接管先撤销新的操作准入，再取消并等待在途动作结束；会话授权逐次复核，模型不能选择其他会话或自行接管。

正在执行的获准轮次持有浏览器租约，收起画面不打断它；轮次结束后恢复正常空闲回收。关闭浏览器回收其独占 Chrome、视图和临时 profile，既有独立自动化浏览器与用户开发服务继续运行。网站登录只在当前 profile 生命周期内保留，下载沿用正式会话产物写入边界。

## 后果与取舍

复用已安装的固定浏览器依赖，避免为第一版控制能力同时升级浏览器和模型协议；原生模型的 computer-use 协议仍可独立评估。新旧运行时显式协商工具能力，旧运行时提示升级，不自动取得控制权限。

页面、键鼠与动态授权的本地测试不等于真实模型或部署验收。上线需要匹配的 Console、控制面和 Runtime，现有环境不会因本地合入自动升级。
