---
type: Engineering Standard
title: 内置 RuntimeTool、MCP Server 与 System Skill 装配规范
description: 规定内置工具共享构造边界与装配错误不得伪装为开发机离线的不可自动化约束。
tags: [standards, runtime-tools, mcp]
status: stable
updated: 2026-12-08
---

# 内置 RuntimeTool 与 MCP 装配规范

`skymythos_` / `skymythos-` 前缀、旧 `fusion_*` 禁用与跨文件重名登记已由 `scripts/quality/check_runtime_tools.py` 强制执行。以下为门禁外的语义约束：

- **共享构造边界**：多入口共用的工具定义构造函数只能包含所有调用方均需要且都已实现执行器的工具；单入口独享工具仅在该入口装配处追加。
- **装配错误不得伪装为 503 离线**：`agentruntime.NewRuntimeTools` 返回的 `ErrInvalidRuntimeTool` 属于控制面内部装配 Bug，调用链必须记录 `ERROR` 并透传内部错误，严禁吞并映射为 `ErrUnavailable` / `ErrAgentServerUnavailable`（503“开发机暂不可用”）。
- **不得改写既有浏览器/传输键名**：`fusion_session`、`x-fusion-*`、`fusion.ui/1` 等非工具协议键名不在 `skymythos` 重命名范围内。
- **全入口装配验证**：修改工具目录或指令注入后运行 `runtime_tool_assembly_matrix_test.go`（`-race`）。
