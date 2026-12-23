<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="./.github/assets/hero-dark.svg">
  <source media="(prefers-color-scheme: light)" srcset="./.github/assets/hero-light.svg">
  <img alt="Skyloom by SkyMythos — Autonomous Software Engineering Control Plane" src="./.github/assets/hero-light.svg" width="100%">
</picture>

<br />

<p>
  <a href="./LICENSE"><img alt="License: SkyMythos Source-Available" src="https://img.shields.io/badge/License-SkyMythos_Source--Available-475569?style=flat-square"></a>
  <img alt="Edition: Community" src="https://img.shields.io/badge/Edition-Community-3156FF?style=flat-square">
  <img alt="Go 1.26.9+ / toolchain 1.27.5" src="https://img.shields.io/badge/Go-1.26.9%2B-00ADD8?style=flat-square&logo=go&logoColor=white">
  <img alt="Console: React + TypeScript" src="https://img.shields.io/badge/Console-React_%2B_TypeScript-3178C6?style=flat-square&logo=typescript&logoColor=white">
  <img alt="Sandbox: K8s gVisor & E2B" src="https://img.shields.io/badge/Sandbox-K8s_gVisor_%26_E2B-0F172A?style=flat-square&logo=kubernetes&logoColor=white">
  <img alt="Formal Verification: TLA+ & Lean 4" src="https://img.shields.io/badge/Formal_Specs-9_TLA%2B_%2F_Lean_4-10B981?style=flat-square">
  <a href="https://codecov.io/gh/skymythos/skyloom"><img alt="Coverage" src="https://img.shields.io/codecov/c/github/skymythos/skyloom?style=flat-square&logo=codecov&logoColor=white"></a>
</p>

<h3>将需求与代码仓库转化为受治理、可观测、可交付的工程任务。</h3>

<p>
  <a href="./README.md">English</a> &nbsp;·&nbsp;
  <a href="https://skymythos.ai/zh/docs/">官方文档</a> &nbsp;·&nbsp;
  <a href="https://skymythos.ai/docs/">Docs (EN)</a> &nbsp;·&nbsp;
  <a href="https://skymythos.ai/zh/docs/openapi/">OpenAPI</a> &nbsp;·&nbsp;
  <a href="#版本对照">版本对照</a> &nbsp;·&nbsp;
  <a href="#快速开始">快速开始</a> &nbsp;·&nbsp;
  <a href="#验证与测试">验证与测试</a> &nbsp;·&nbsp;
  <a href="#许可证">许可证</a>
</p>

</div>

---

## 简介

**Skyloom** 是 SkyMythos Harness 的核心引擎，面向真实研发与业务团队的自托管 **Autonomous Software Engineering Control Plane & Agent Harness**。本仓库为 **Skyloom 社区版（Community Edition）**，基于 SkyMythos Source-Available License 发布；企业版（Enterprise Edition）面向私有化部署与定制通过独立商业协议提供。

> **兼容性说明：** 内部 Go 模块、API 前缀、CLI 参数、存储键与 Kubernetes 资源保留 `fusion` 标识以确保向后兼容。完整产品使用教程、架构解析与 API 文档统一维护在官网 **[skymythos.ai/zh/docs](https://skymythos.ai/zh/docs/)**（[English Docs](https://skymythos.ai/docs/)）。

---

## 版本对照

| | Skyloom 社区版 | Skyloom 企业版（商业授权） |
| --- | --- | --- |
| **许可证** | [SkyMythos Source-Available License](LICENSE)（含附加商业条款） | 签署书面商业协议的专有许可 |
| **部署与使用** | 自行部署与维护；许可条款范围内支持个人、学术、评估与组织内部免费使用 | 企业私有化部署与定制交付 |
| **权限体系（RBAC）** | 内置 4 个固定角色（系统管理员 / 工作区管理员 / 成员 / 访客），零额外 RBAC 库表 | 可插拔自定义 RBAC 角色矩阵、菜单/按钮级可见性控制、IdP 用户组映射与授权审计 |
| **功能范围** | 核心 Flow、Task、Managed Agents、沙箱隔离、产物契约、知识库与连接器 | 包含社区版全部能力，并增加企业安全网关、群组协作、深度可观测、团队成本分析与知识治理 |
| **支持方式** | [官方文档](https://skymythos.ai/zh/docs/) 与自助运维 | 按商业协议约定提供交付与支持 |

详见官网 [版本对照、授权与支持](https://skymythos.ai/zh/docs/licensing-and-support/#editions)。商业授权与企业版咨询请联系 **`licensing@skymythos.ai`**。

---

## 架构与核心能力

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./.github/assets/architecture-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset="./.github/assets/architecture-light.svg">
    <img alt="Skyloom End-to-End Execution Architecture" src="./.github/assets/architecture-light.svg" width="100%">
  </picture>
</p>

- **Tasks & 版本化 Flows**：以不可变冻结的 `TaskSpec` 驱动多阶段 DAG 编排，通过 `artifacts.json` 与 `Unit Gate` 完成阶段交接与质量门禁。
- **Managed Agents & Automations**：托管长生命周期智能体、多轮有状态会话、OpenAPI 工具访问、1:1 企业 IM 绑定（飞书 / Lark / Slack）与定时/事件触发。
- **隔离沙箱执行**：支持内置 Kubernetes [`agent-sandbox`](components/sandbox/README.md)（支持 gVisor）与标准 **E2B** 协议多集群沙箱池。
- **企业知识库与分层记忆**：控制面实时鉴权召回，配合原生 Go 分层记忆引擎，每条结论可追溯至已发布版本原文。
- **技能市场与连接器**：版本化发布 Skill、MCP Server 与企业连接器，严格隔离凭据边界。
- **可观测性与形式化验证**：内置无状态 `fusion-otel-collector`（`collector-otel-ce.yaml`）与 [`deploy/observability/`](deploy/observability/) 看板模板；[`tests/formal/`](tests/formal/) 包含 9 套 TLA+ / Lean 4 并发与隔离规范。

---

## 仓库结构

| 路径 | 说明 |
| --- | --- |
| [`components/control-plane/`](components/control-plane/) | Go 控制面：API、身份鉴权、Flow、Managed Agents、知识库与沙箱编排 |
| [`components/agent-runner/`](components/agent-runner/) | 沙箱内运行时、ACP 驱动、工作区管理与 DAG 调度器 |
| [`components/console/web/`](components/console/web/) | React + TypeScript 控制台前端 |
| [`components/sandbox/`](components/sandbox/README.md) | 内置 Kubernetes `agent-sandbox` 模块 |
| [`components/sandbox-gateway/`](components/sandbox-gateway/) | 沙箱连接与运行时网关 |
| [`components/mcp-gateway/`](components/mcp-gateway/) | MCP 服务网关与工具路由 |
| [`components/lark-mcp/`](components/lark-mcp/) | 飞书 / Lark MCP 集成 |
| [`components/helpers/`](components/helpers/) | 运行时辅助二进制组件 |
| [`contracts/`](contracts/) | Protobuf 契约与生成的 Go 代码 |
| [`api/openapi/`](api/openapi/) | OpenAPI 规范与代码生成配置 |
| [`libraries/`](libraries/) | 可复用 Go 基础库（`e2bclient`、工作区同步、Harness 运行时等） |
| [`deploy/`](deploy/) | Helm Chart、Kubernetes 部署脚本、可观测模板与前置组件 |
| [`tests/`](tests/) | E2E 套件、容器/Helm 契约测试与 9 套 TLA+ / Lean 4 形式化规范（`tests/formal/`） |
| [`templates/`](templates/) | 预留用于社区导入的 Flow、WorkNode 与 Skill 模板 |

---

## 快速开始

### 前置依赖

- **源码开发：** Go `1.26.9+`（仓库工具链：`go1.27.5`）、Node.js `24`、`pnpm`、Docker Buildx。
- **Kubernetes 部署：** Kubernetes `1.26+`、Helm `3`、`kubectl`、`jq`、Python `3.9+`。

### 1. 本地启动

仅启动控制面与前端控制台（用于日常联调，需提前准备数据库）：

```bash
pnpm install
pnpm build:web
make run-api
```

若需要挂载 Kubernetes 沙箱驱动（`-coding-driver=kubernetes`）：

```bash
make run-local
```

启动后访问 [http://127.0.0.1:8080](http://127.0.0.1:8080)，在 **设置 → 模型网关（LLM Gateways）** 中配置网关地址、API Key 与可用模型，完整入门步骤请查看 [开启你的第一个任务](https://skymythos.ai/zh/docs/getting-started/)。

### 2. 部署到本地 Kubernetes

准备好本地集群（如 OrbStack / Kind）、私密 values、站点配置与镜像清单后执行：

```bash
deploy/helm/deploy-local.sh "$HOME/.config/fusion/helm-private.yaml" \
  -f "$HOME/.config/fusion/site.yaml" \
  -f "$HOME/.config/fusion/images.yaml"
```

`deploy-local.sh` 默认使用 `orbstack` context 与 [`deploy/helm/environments/local.yaml`](deploy/helm/environments/local.yaml)；若使用 Minikube，请设置 `FUSION_KUBE_CONTEXT=minikube`。

相关部署指南：
- [本地 Kubernetes 部署指南](deploy/helm/local.md)
- [Helm Chart 配置参考](deploy/helm/README.md)
- [Agent Sandbox 前置安装](deploy/prerequisites/agent-sandbox/README.md)
- [社区版自部署说明](https://skymythos.ai/zh/docs/licensing-and-support/#community-self-hosting)

### 3. 企业身份与 IM 接入（飞书 / Lark / Slack）

企业身份连接器需运行在 PostgreSQL 模式。使用系统管理员登录后前往 **设置 → 企业身份与文档** 配置 App ID、App Secret 与公网地址；OAuth 回调地址分别为 `/auth/enterprise/feishu/callback`、`/auth/enterprise/lark/callback` 与 `/auth/enterprise/slack/callback`。

详细图文步骤见官网：[IM 集成总览](https://skymythos.ai/zh/docs/im-integration/)（[飞书](https://skymythos.ai/zh/docs/im-integration/feishu/) · [Lark](https://skymythos.ai/zh/docs/im-integration/lark/) · [Slack](https://skymythos.ai/zh/docs/im-integration/slack/)）· [连接器](https://skymythos.ai/zh/docs/connectors/)。

---

## 官方文档

完整中文产品文档位于 **[skymythos.ai/zh/docs](https://skymythos.ai/zh/docs/)**（英文文档位于 **[skymythos.ai/docs](https://skymythos.ai/docs/)**）：

- **入门与概念：** [Harness 指南](https://skymythos.ai/zh/docs/) · [开启你的第一个任务](https://skymythos.ai/zh/docs/getting-started/) · [工作台布局](https://skymythos.ai/zh/docs/workspace-guide/) · [领域模型](https://skymythos.ai/zh/docs/domain-model/) · [产品白皮书](https://skymythos.ai/zh/docs/whitepaper/)
- **架构与安全：** [技术架构与安全边界](https://skymythos.ai/zh/docs/architecture/) · [沙箱安全与隔离](https://skymythos.ai/zh/docs/security-sandbox/) · [个人云电脑](https://skymythos.ai/zh/docs/dev-environments/)
- **核心编排与智能体：** [研发任务](https://skymythos.ai/zh/docs/tasks/) · [Flows 与 WorkNodes](https://skymythos.ai/zh/docs/flows-worknodes/) · [Autopilot 与托管代理](https://skymythos.ai/zh/docs/autopilot/) · [托管会话](https://skymythos.ai/zh/docs/managed-sessions/) · [自动化](https://skymythos.ai/zh/docs/automations/) · [数字员工](https://skymythos.ai/zh/docs/employees/)
- **知识库、连接器与 API：** [企业知识库](https://skymythos.ai/zh/docs/knowledge/) · [分层记忆](https://skymythos.ai/zh/docs/memory/) · [技能与能力市场](https://skymythos.ai/zh/docs/marketplace-connectors/) · [IM 集成](https://skymythos.ai/zh/docs/im-integration/) · [OpenAPI 参考](https://skymythos.ai/zh/docs/openapi/) · [常见问题与排障](https://skymythos.ai/zh/docs/troubleshooting/)

---

## 验证与测试

```bash
make verify
make test-postgres
python3 scripts/quality/check_formal_sync.py check
make formal-smoke
```

---

## 参与贡献与安全

- 欢迎提交 Issue 与 Pull Request，请先阅读 [CONTRIBUTING.md](CONTRIBUTING.md)、[行为准则](CODE_OF_CONDUCT.md) 并签署 [CLA v1.0](CLA.md)。
- **安全漏洞上报：** 请勿在公开 Issue 披露，私密发送至 **`security@skymythos.ai`** 或使用 GitHub Private Vulnerability Reporting，详见 [SECURITY.md](SECURITY.md)。

---

## 许可证

Skyloom 社区版采用 **SkyMythos Source-Available License**（Apache License 2.0 + 附加商业条款），完整条款见 [LICENSE](LICENSE) 与 [NOTICE](NOTICE)。商业授权咨询请联系 **`licensing@skymythos.ai`**。
