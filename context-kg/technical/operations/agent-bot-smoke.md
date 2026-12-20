---
type: Operations Runbook
title: Agent Bot 真实 Gateway Smoke
description: 使用已加密保存的平台模型配置验证 Agent Bot、LLM Gateway 与 Provider Responses 链路，并保持 Secret 和模型正文不出现在输出中。
tags: [operations, agent-bot, llm-gateway, smoke]
status: stable
updated: 2026-08-28
sources:
  - id: agent-bot-smoke-command
    resource: /components/control-plane/cmd/agent-bot-smoke/main.go
    title: Agent Bot Smoke 命令
---

# Agent Bot 真实 Gateway Smoke

## 适用范围

本 Smoke 验证当前部署实际保存的 Platform Agent Model、Gateway revision 和加密 Platform Credential，经 Control Plane 所配置的 Agent Bot Endpoint 发起一条最小 OpenAI Responses 调用。它不创建 Conversation、Turn、Task、Workflow 或 Serverless Run，也不替代登录态 Chat 业务 E2E。

命令只输出 Gateway ID、非敏感模型逻辑名、revision 和 Token Usage；不输出 API Key、Base URL、实际模型回复或 Provider 错误正文。成功要求模型只返回固定哨兵 `FUSION_AGENT_BOT_OK`。

## 执行

Control Plane 镜像包含 `/app/fusion-agent-bot-smoke`。它复用 Pod 已挂载的数据库 URL、平台加密 Key、Agent Bot Token、Endpoint 和可选私有 CA：

```bash
kubectl --context <context> -n fusion exec deployment/fusion-control-plane -c control-plane -- \
  /app/fusion-agent-bot-smoke -timeout=150s
```

成功输出是单行 JSON，`ok` 为 `true`，并且 `modelCalls` 为 `1`。

失败时可启用一次受控 Gateway 诊断。该模式在 Agent Bot 调用失败后额外请求一次 `/v1/responses` 和一次 `/v1/models`，只输出 HTTP 状态与所选模型是否存在；会产生额外 Provider 调用和少量成本：

```bash
kubectl --context <context> -n fusion exec deployment/fusion-control-plane -c control-plane -- \
  env FUSION_AGENT_BOT_SMOKE_PROBE_GATEWAY=1 \
  /app/fusion-agent-bot-smoke -timeout=150s
```

## 结果分层

- `models status 401/403`：平台保存的 Gateway Credential 无法通过 Gateway 鉴权。
- `models status 200` 且 `selected model present false`：Platform Agent 选择与 Gateway 模型目录漂移。
- `models status 200`、所选模型存在，但 `responses status 5xx`：Fusion Registry、Agent Bot 连接与模型目录有效，继续检查 Gateway 到上游 Provider 的日志和健康。
- Smoke 成功：证明单次真实模型调用完成，但不证明 Tool Call、审批、Task/Workflow/Serverless 执行或登录态 Chat E2E。

排障日志必须按 Request ID、Provider、Protocol、Model、Status 与 Error Kind 关联；不得输出 Authorization、API Key、上游错误正文或模型回复。

## 相关页面

- [Workspace Agent 对话编排、Eino Runtime 与 Memory 边界](/technical/adr/workspace-agent-chat-orchestration-and-memory.md)
- [OrbStack 服务部署 SOP](/technical/operations/local-orbstack-service-deployment-sop.md)
