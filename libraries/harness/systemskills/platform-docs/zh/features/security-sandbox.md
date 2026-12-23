# 权限与安全沙箱

> 了解 SkyMythos 如何用平台级身份鉴权、凭据隔离、隔离沙箱运行时、NetworkPolicy 与人工审批关口替代脆弱的“提示词自律”。

> 官方文档：https://skymythos.ai/zh/docs/security-sandbox/

在企业环境中，“让模型在 Prompt 里承诺不删库、不泄密”并不是安全机制。SkyMythos 明确规定：**Prompt、Skill 与 Agent 自律不构成安全边界**；真正的安全边界由控制面鉴权、凭据隔离、沙箱运行时以及高风险动作的人工审批共同保证。

## 四道平台级安全防线

| 防线维度 | 机制设计 | 实际约束效果 |
| --- | --- | --- |
| **1. 双层角色与最小权限** | 平台与工作区分别鉴权。企业版支持自定义角色与细粒度权限矩阵 | 成员按有效角色访问资源。私有会话和凭据另受资源访问规则保护 |
| **2. 密钥代理** <Enterprise /> | Vault Gateway 托管模型密钥和 Git Token，按密钥的 `allowedHosts` 校验目标域名 | 沙箱只拿到临时凭据，网关核对请求目标后才注入原始密钥 |
| **3. 容器沙箱、无状态云 E2B 与网络策略** | 云电脑、研发 Task 与 Autopilot 分别运行在受控容器或 `agent-sandbox` / OpenKruise Agents 0.6.0 无状态云 E2B 池内，配合集群 `NetworkPolicy` | 由集群网络层限制沙箱出站访问。云电脑仅暴露声明过的受管服务 |
| **4. 人工审批、`smart_approval` 与 MCP 门禁** | `ActionProposal` 审批、`smart_approval` 模型分级分类器与工具级 `Allow / Ask / Deny` 策略，配合全链路持久恢复 | 低风险只读平稳放行；代码合并、生产变更、外发通知等高影响动作由 RunJournal v2 安全挂起，责任人确认后自动断点续跑 |

内置角色、企业版权限配置和审计操作详见[角色与权限](zh/features/roles-permissions.md)。

## 隔离沙箱运行时路线（OCI / gVisor / 无状态云 E2B）

- **本地与默认集群路线**：内置 Kubernetes `agent-sandbox` 控制器默认使用节点标准 OCI 容器运行时（`default`）。
- **强内核隔离路线（gVisor）**：对多租户或高敏感执行有强内核隔离诉求的环境，可在集群节点部署并验证 `runsc` handler 后启用 gVisor 运行时（注意：必须在目标集群完成真实运行时与网络探针验收）。
- **无状态云沙箱池（OpenKruise Agents 0.6.0 / E2B）**：控制面支持通过标准 E2B 协议对接基于 OpenKruise Agents 0.6.0 构建的无状态多集群云沙箱池（`e2bpool`），统一纳入平台调度与生命周期管理。

## 正确理解“默认安全”与企业核查要求

> **接入前务必核对真实边界**
> 私有化部署赋予企业对基础设施的控制权，但不自动等于“零数据出境”。例如，如果模型网关或企业 Git/IM 指向企业外部地址，相关请求仍会按配置出站。请务必参考[企业接入准备与 POC 验收](zh/enterprise-reference/private-deployment.md)逐项核实网络出站与数据流边界，并阅读[安全合规专页](/zh/security)了解平台安全机制设计。
