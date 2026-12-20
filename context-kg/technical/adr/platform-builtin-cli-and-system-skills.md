---
type: Architecture Decision
title: 平台内置业务能力采用内置 CLI 与 System Skill
description: 平台知识、任务与项目能力在沙箱与执行节点统一通过内置 skymythos CLI 和 System Skill 提供，撤销 Marketplace builtin_mcp 集成。
tags: [cli, system-skills, mcp, sandbox, authorization]
status: stable
updated: 2026-12-06
sources:
  - resource: ../../../components/agent-runner/cmd/skymythos/main.go
    title: 统一内置业务 CLI 入口
  - resource: ../../../components/control-plane/internal/bootstrap/application/routes_platform.go
    title: 控制面 Platform CLI 内部接口与 token 鉴权
  - resource: ../../../components/control-plane/internal/execution/managed/platform_cli.go
    title: Managed E2B 沙箱凭据注入与 System Skill 物化
  - resource: ../../../libraries/harness/systemskills/builtin/skymythos-platform-cli/SKILL.md
    title: 平台内置 CLI System Skill 定义
---

# 平台内置业务能力采用内置 CLI 与 System Skill

## 背景

`skymythos-knowledge`、`skymythos-tasks` 与 `skymythos-projects` 曾以 `builtin_mcp` 形式挂载到 Marketplace 并经 MCP Gateway 回查控制面。该路径导致全市场呈现带 `1970/1/1` 占位时间的伪 MCP 卡片、环境清单特殊豁免，以及 Workflow/Managed/Autopilot 沙箱对外部 MCP 连接的多余依赖。用户决定将三项平台内建业务彻底从 Marketplace MCP 中移除，统一收口为镜像内置 CLI 与 System Skill。

## 决策

1. **统一内置 CLI**：`components/agent-runner/cmd/skymythos` 提供单一平台命令行工具 `skymythos`，包含 `knowledge`、`tasks` 与 `projects` 三个子命令族，通过 `SKYMYTHOS_CLI_ENDPOINT` 与短期签名 token（`SKYMYTHOS_CLI_TOKEN`）调用控制面 `/internal/v1/platform-cli/*` 接口；不再构建独立的 `fusion-knowledge` 二进制。
2. **默认 System Skill 指导调用**：控制面与 Workflow Runner 将 `skymythos-kg-query`、`skymythos-platform-cli` 作为 System Skill 自动物化至 Workflow 沙箱与 Managed E2B（含 Employee 与 Autopilot）会话环境，向模型提供命令用法与认证上下文，无需用户在 Marketplace 手动绑定。
3. **保留按运行时分工的执行边界**：SkyBot 对话轮次继续使用进程内授权直连 `RuntimeTool`；沙箱/后台 Worker 统一走 `skymythos` CLI，并在 `RunSpec.ActorUserID` / `ExecuteRequest.RunAs` 传递调用主体，日志与转录自动脱敏 `SKYMYTHOS_CLI_TOKEN`。
4. **严格保留官方远端 MCP 与企业策略**：删除 `builtin_mcp` 协议类型及上述 3 个内置业务 MCP 定义与历史绑定数据（控制面 Migration `012_purge_removed_platform_builtin_mcps.sql` 与 `mcp-gateway` 启动幂等清理），但保留 `context7`、`github`、`linear`、`jira` 四项官方远端 MCP 预设及其确定性 UUID、企业开放策略 API/表（`/api/v1/marketplace/builtin-mcp-policy-*`、`/internal/v1/builtin-mcp-policy`）。

## 后果与取舍

- **后果**：Marketplace 仅保留外部服务类 MCP；能力卡片、流程编排与工作区环境不再维护 `platformBuiltin` 或 `builtin_mcp` 特判；非Builtin 资产外不再出现 `1970/1/1` 占位日期。
- **取舍**：放弃通过 MCP Gateway 为第三方外部客户端暴露平台内建工具，换取更低延迟、零连接配置与与原生 CLI 运行时更契合的调用模型。
- **替代关系**：本决策替代并删除原 `official-business-mcp.md`；与 [平台内置能力始终可用，不设开关](platform-builtin-capabilities.md) 一并生效。
