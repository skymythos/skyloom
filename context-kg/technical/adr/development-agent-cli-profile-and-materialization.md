---
type: Architecture Decision
title: 开发机 Agent CLI 平台 Profile 与安全物化
description: 定义开发机原生 Agent CLI 的平台级选择、Workspace 凭据解析、Adapter 扩展、Secret Lease 注入与不可变生成合同。
tags:
- architecture
- development-environment
- agent-cli
- llm-gateway
- secret-lease
status: stable
links:
- architecture-overview
- workspace-agent-chat-orchestration-and-memory
- sandbox-provider-plugin-architecture
- sandbox-direct-egress-boundary
updated: 2026-09-26
sources:
- id: agent-cli-contract
  resource: /libraries/agentcli
  title: Agent CLI Plan、Adapter Registry 与物化器
- id: development-agent-cli-provisioner
  resource: /components/control-plane/internal/sandbox/development/agentcli/provisioner.go
  title: 开发机 Agent CLI Provisioner
- id: development-environment-service
  resource: /components/control-plane/internal/sandbox/development/service.go
  title: Development Environment 创建合同
---

# 开发机 Agent CLI 平台 Profile 与安全物化

## 决策

开发机中的 Codex、Claude 以及后续 Pi Agent、Qwen CLI 使用平台级 `DeveloperAgentCLIProfile` 显式启用。每个 Profile 固定 `cliId`、Gateway、逻辑模型、协议与 revision；它不属于 Workspace。Workspace 只决定访问和 RBAC，并在创建开发机时提供该 Gateway 的 Workspace Credential override；没有 override 时继承 Platform Credential，已存在但无法解密的 override 必须失败关闭，不能静默回退。

Development Environment 仅依赖窄 `Provisioner.Provision(workspaceID, sandboxID)` 接口。Provisioner 读取启用的 Profile、解析有效模型与凭据、校验 CLI Adapter 协议，并输出不含 Secret 的不可变 Plan、逐 CLI 状态与独立 Secret Lease。开发机创建服务不理解 Codex、Claude 或未来 CLI 的原生文件格式。

原生格式由强类型 Go `Adapter Registry` 管理。新增 CLI 只需注册 Adapter、支持协议与配置生成逻辑，再纳入平台 CLI catalog；首版不加载用户上传代码或动态插件。协议不兼容、模型缺失或凭据缺失只将对应 CLI 标记为 `unavailable`，不会伪造配置，也不会阻断其它兼容 CLI。Repository、Secret Lease 等基础设施错误仍终止开发机创建。

## 配置与 Secret 边界

Control Plane 把 Plan 作为 `FUSION_DEVELOPMENT_AGENT_CLI_PLAN_JSON` 普通环境变量下发。Plan 只包含 CLI、generation、Provider Model ID、Base URL、协议与 API Key 环境变量名；API Key 不进入 Plan、SandboxSpec、metadata、RPC 或日志。

每个 CLI 使用独立的一次性 Lease，audience 为 `runner:<sandboxID>:agent-cli:<cliId>`，并只绑定 `FUSION_DEVELOPMENT_AGENT_CLI_<CLI>_API_KEY`。Pod lowering 将它投影为 Secret env；开发机直接出站到已冻结 Gateway，不以 Gateway Host allow-list 或 Control Plane 代理作为当前前置条件，统一网络边界见 [Sandbox 模型与 Git 直接出站边界](/technical/adr/sandbox-direct-egress-boundary.md)。

开发机进程在 SSHD 和 Terminal Broker 启动前，将非敏感配置物化到 `~/.fusion/agent-cli/<cli>/<generation>`。目录权限固定 `0700`，文件权限固定 `0600`，拒绝未知 Plan 字段、路径逃逸、符号链接目标和 Adapter 环境冲突。通过 `CODEX_HOME` / `CLAUDE_CONFIG_DIR` 保留用户执行命令 `codex` / `claude`，并且不覆盖用户原生 `~/.codex` 或 `~/.claude` 文件。

当前 Fusion 生成的 Codex 配置使用 `model_providers.<id>.env_key` 引用 Secret env，Claude 配置使用 `apiKeyHelper` 读取 Secret env。该适配方式不等同于对第三方原生 CLI 私有 HOME、缓存或会话配置的持久化行为作绝对承诺；本轮只保证 Fusion 不主动把 Key 写入镜像、业务仓库或日志。原生私有配置按既有 Adapter/CLI 行为保留，额外凭据隔离和持久化治理留待后续安全设计。

## 生命周期

Profile、Gateway 与 Credential revision 共同形成 generation。首版只在创建新开发机时冻结并物化，不做运行中热切换，也不把 Stop/Start 描述成刷新配置。既有开发机没有 Plan metadata，API 与 Console 明确显示 `legacy`；要采用新配置必须新建开发机。

开发机创建成功后，同一 generation 在该实例生命周期内保持不变。平台更新 Profile 或轮换 Credential 只影响以后新建的开发机，不修改已有 HOME 或运行中进程环境。

## 当前交付边界

Codex Adapter 已可使用现有 `openai-responses` 模型。Claude Adapter 已交付，但只有平台 Gateway Catalog 存在兼容的 `anthropic-messages` 模型并显式启用 Claude Profile 时才会生成配置；当前无兼容模型时必须显示不可用，而不是把 Responses 模型伪装成 Claude Messages。


## 配置修复与禁用（2026-09-12）

已启用的 CLI 可在 Console 选择兼容模型并通过“保存模型”直接更新 Profile，保持 enabled；保存与启停分别表达，未保存草稿不改变列表摘要。提交使用当前 Profile revision，成功后更新模型、状态和 revision；失败保留草稿以便重试。

禁用是关闭执行配置，不要求已保存模型继续存在、协议继续兼容或凭据仍有效；仅关闭当前配置也不能意外提交模型草稿。启用和更换模型仍检查模型、Adapter 协议兼容性及平台凭据，管理员授权、严格 JSON 解码和 revision CAS 继续生效。2026-09-12 版本只匹配默认协议的限制，由下方多协议兼容决策替代。

实现证据：[Profile Registry](../../../components/control-plane/internal/model/gateway/registry.go)、[HTTP 失效配置回归](../../../components/control-plane/internal/transport/httpapi/platformconfig/developer_cli_test.go)、[Console 页面回归](../../../components/console/web/src/pages/llm-gateway-settings-page.test.tsx)。验证包含协议变更或模型移除后的禁用、更换模型、CAS 与未知字段拒绝；交付范围见 [任务 Review](/tasks/todo.md)。

## 多协议兼容性修复（2026-09-26）

模型默认协议只表达优先选择，不代表唯一支持能力。CLI 候选列表、提交校验、Profile 保存与可用状态、开发机 Plan 生成均按模型支持协议与 Adapter 支持协议的交集判断。模型未提供支持协议集合时，沿用默认协议作为唯一已知能力；不根据模型名称猜测协议，也不因本地目录缺少声明就自动开放。

后端统一选择本次 CLI 使用的协议：默认协议在交集中时优先使用；否则按 Adapter 协议顺序选择首个交集协议。没有交集继续返回协议不兼容。选择在物化前完成并写入不可变 Plan，不修改模型的全局默认协议，不在调用失败后切换协议。例：默认 Anthropic 且支持 Anthropic/Responses 的同一模型可供 Claude 和 Codex 使用，Codex Plan 固定 Responses。

验证包含上述场景的前端候选与保存、后端 Profile/Plan 回归；真实上游 Responses 调用和已部署环境仍需单独验证。
