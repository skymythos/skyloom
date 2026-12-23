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

<h3>Turn requirements and repositories into governed, observable, deliverable engineering tasks.</h3>

<p>
  <a href="./README.zh-CN.md">简体中文</a> &nbsp;·&nbsp;
  <a href="https://skymythos.ai/docs/">Documentation</a> &nbsp;·&nbsp;
  <a href="https://skymythos.ai/zh/docs/">中文文档</a> &nbsp;·&nbsp;
  <a href="https://skymythos.ai/docs/openapi/">OpenAPI</a> &nbsp;·&nbsp;
  <a href="#editions">Editions</a> &nbsp;·&nbsp;
  <a href="#quick-start">Quick Start</a> &nbsp;·&nbsp;
  <a href="#verification--testing">Verification</a> &nbsp;·&nbsp;
  <a href="#license">License</a>
</p>

</div>

---

## Overview

**Skyloom** powers SkyMythos Harness, a self-hosted **autonomous software engineering control plane and agent harness** built for real engineering teams. This repository is **Skyloom Community Edition**, distributed under the SkyMythos Source-Available License. Skyloom Enterprise Edition is offered under a separate proprietary commercial agreement for private deployment and customization.

Instead of wrapping a language model in a chat box, Skyloom turns every requirement or design document into a **governed, reproducible, and auditable engineering task**:

- Orchestrates multi-stage DAG workflows using **versioned Flows and Stage Releases**.
- Runs coding agents inside **per-task isolated sandboxes** (Local, Kubernetes `agent-sandbox` + gVisor, or E2B clusters).
- Hands off work across stages via **deterministic Artifact contracts and Unit Gates**.
- Delivers reviewable **Git diffs, verification evidence, and merge-ready summaries**.

> **Compatibility note:** Internal Go modules, API prefixes, CLI flags, storage keys, and Kubernetes resources retain `fusion` identifiers for backward compatibility. Full product guides and references are maintained at **[skymythos.ai/docs](https://skymythos.ai/docs/)** ([中文文档](https://skymythos.ai/zh/docs/)).

---

## Editions

| | Skyloom Community Edition | Skyloom Enterprise Edition |
| --- | --- | --- |
| **License** | [SkyMythos Source-Available License](LICENSE), including Additional Commercial Terms | Proprietary commercial license under a written agreement with SkyMythos |
| **Deployment** | Self-hosted and self-managed; permitted personal, academic, evaluation, and internal organizational use is free under the license | Private deployment and customization scoped to the organization |
| **Access Control (RBAC)** | Built-in fixed roles (`System Admin`, `Workspace Admin`, `Member`, `Viewer`) with zero extra RBAC tables | Pluggable custom RBAC role matrix, page/button-level visibility, IdP group mapping, and authorization audit logs |
| **Capabilities** | Core Flows, Tasks, Managed Agents, sandboxes, artifacts, knowledge, and connectors | Community capabilities plus enterprise security gateway, group collaboration, extended observability, team cost analysis, and knowledge governance |
| **Support** | [Official documentation](https://skymythos.ai/docs/) and self-management | Delivery and support as agreed in the commercial agreement |

Community Edition uses the SkyMythos Source-Available License, which combines Apache License 2.0 with Additional Commercial Terms. The exact terms are in [LICENSE](LICENSE). Enterprise evaluation, staging, and production use require an executed written Enterprise License Agreement.

To start with Community Edition, follow [Quick Start](#quick-start). For Enterprise Edition, private deployment, customization, or commercial licensing, contact **`licensing@skymythos.ai`**. See the [Harness edition comparison](https://skymythos.ai/docs/licensing-and-support/#editions) for a full breakdown.

---

## Why Skyloom?

Coding agents can already generate code. What teams still lack is a reliable platform to run them inside production software engineering workflows:

| Ad-Hoc Coding Agent Usage | Skyloom Governed Engineering |
| --- | --- |
| Depends on personal prompts and ephemeral chats | Organizes delivery through versioned **Flows** and **Stages** |
| One long session handles everything from plan to PR | Parallel and sequential **Stage Sessions** run inside a DAG |
| Context drifts mid-execution | Freezes **TaskSpec**, models, skills, and **Knowledge Release Sets** up front |
| Reports completion in free-form natural language | Proves completion with **Artifacts**, **Unit Gates**, and verification logs |
| Restarts from scratch after failures | Preserves execution lineage for **Stage Resume** and **Runtime Snapshots** |
| Architectural decisions vanish with closed chats | Compounds confirmed facts back into **Repository / Project Knowledge** |
| Credentials and tools rely on agent self-discipline | Enforces **Sandbox**, least-privilege credentials, and policy boundaries |

---

## How It Works

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./.github/assets/architecture-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset="./.github/assets/architecture-light.svg">
    <img alt="Skyloom End-to-End Execution Architecture" src="./.github/assets/architecture-light.svg" width="100%">
  </picture>
</p>

Every **Task** executes from an immutable, frozen input snapshot. Each **Stage** runs as an independent Agent Session (via ACP), and **Artifacts** form the formal data plane between stages.

- **Control Plane** owns identity, RBAC, versioned registries, policies, sandbox lifecycle, Managed Agents, and the Console UI.
- **In-Sandbox DAG Supervisor** executes the task DAG, tracks attempts and sessions, and validates stage Artifact contracts locally inside the isolated runtime.

See [Technical Architecture & Security Boundaries](https://skymythos.ai/docs/architecture/) for details.

---

## Key Capabilities

- **Tasks & Versioned Flows** — Publish immutable Flows and Stage Releases to reuse agent capabilities, prompts, and quality gates across teams. Monitor live stages, sessions, artifacts, and delivery status from a unified Console workbench.
- **Managed Agents & Automations** — Configure long-lived Managed Agents with hosted sessions, OpenAPI tool access, 1:1 enterprise IM bindings (Lark / Feishu / Slack), and scheduled or event-driven Automations.
- **Per-Task Isolated Sandboxes** — Run one isolated sandbox per task across local development, built-in Kubernetes [`agent-sandbox`](components/sandbox/README.md) with gVisor, or external multi-cluster sandboxes via the standard **E2B** protocol (`libraries/e2bclient`). *(Legacy out-of-process CubeSandbox / OpenSandbox plugins have been retired.)*
- **Deterministic Artifacts & Unit Gates** — Enforce explicit stage completion contracts using `artifacts.json`, `result.md`, content digests, and automated checks. Trigger targeted rework when a gate fails.
- **Lineage-Aware Snapshot & Stage Resume** — Preserve execution generations, attempts, and runtime snapshots so you can resume a task from an exact stage boundary instead of re-running everything.
- **Project Knowledge & Personal Memory** — Maintain curated repository knowledge and project decisions recalled read-only into sandboxes, alongside native Go **Fusion Agent Memory** frozen per task.
- **Skill Marketplace & MCP Connectors** — Package and distribute versioned Skills, MCP servers, and enterprise connectors so tasks consume only resolved, pinned capabilities.
- **OpenTelemetry Observability & Formal Verification** — Deploy a stateless `fusion-otel-collector` (`collector-otel-ce.yaml`) paired with PostgreSQL run summaries and Grafana templates under [`deploy/observability/`](deploy/observability/). Nine critical concurrency, isolation, and lifecycle subsystems are backed by **TLA+ and Lean 4** specs under [`tests/formal/`](tests/formal/).

---

## Repository Structure

| Path | Description |
| --- | --- |
| [`components/control-plane/`](components/control-plane/) | Core Go control plane: API, auth, flows, managed agents, automations, knowledge, and sandbox orchestration |
| [`components/agent-runner/`](components/agent-runner/) | In-sandbox runtime, ACP driver, workspace management, and DAG supervisor |
| [`components/console/web/`](components/console/web/) | React + TypeScript Console web application |
| [`components/sandbox/`](components/sandbox/README.md) | Built-in Kubernetes `agent-sandbox` module |
| [`components/sandbox-gateway/`](components/sandbox-gateway/) | Sandbox connectivity and runtime gateway |
| [`components/mcp-gateway/`](components/mcp-gateway/) | MCP server gateway and tool routing |
| [`components/lark-mcp/`](components/lark-mcp/) | Lark / Feishu MCP integration |
| [`components/helpers/`](components/helpers/) | Shared runtime helper binaries |
| [`contracts/`](contracts/) | Protobuf contracts and generated Go types |
| [`api/openapi/`](api/openapi/) | OpenAPI specifications, bundling config, and code generation |
| [`libraries/`](libraries/) | Reusable Go libraries (`e2bclient`, workspace sync, harness runtime, etc.) |
| [`deploy/`](deploy/) | Helm charts, Kubernetes deployment scripts, observability templates, and `agent-sandbox` prerequisites |
| [`tests/`](tests/) | E2E suites (`agents`, `bookworm`, `knowledge`, `smoke`), container & Helm contract tests, and 9 TLA+ / Lean 4 formal verification specs (`tests/formal/`) |
| [`templates/`](templates/) | Reserved for optional community-imported Flow, WorkNode, and Skill templates |

---

## Quick Start

### Prerequisites

- **Source development:** Go `1.26.9+` (repository toolchain: `go1.27.5`), Node.js `24`, `pnpm`, Docker Buildx (for container builds).
- **Kubernetes deployment:** Kubernetes `1.26+`, Helm `3`, `kubectl`, `jq`, Python `3.9+`.

### 1. Run Locally

For **control plane + Console UI** development (uses existing local PostgreSQL / dev setup):

```bash
pnpm install
pnpm build:web
make run-api
```

To run with the Kubernetes sandbox driver attached (`-coding-driver=kubernetes`):

```bash
make run-local
```

Open [http://127.0.0.1:8080](http://127.0.0.1:8080) and navigate to **Settings → LLM Gateways** to add your Gateway Base URL, API Key, and available models. For a full step-by-step walkthrough, see [Start Your First Task](https://skymythos.ai/docs/getting-started/).

### 2. Deploy to Local Kubernetes

When your Kubernetes cluster (e.g. OrbStack / Kind), private values, site config, and image config are ready:

```bash
deploy/helm/deploy-local.sh "$HOME/.config/fusion/helm-private.yaml" \
  -f "$HOME/.config/fusion/site.yaml" \
  -f "$HOME/.config/fusion/images.yaml"
```

`deploy-local.sh` defaults to context `orbstack` with [`deploy/helm/environments/local.yaml`](deploy/helm/environments/local.yaml); pass `FUSION_KUBE_CONTEXT=minikube` to target a Minikube cluster using `minikube.yaml`.

See:
- [Local Kubernetes Deployment Guide (zh-CN)](deploy/helm/local.md)
- [Helm Chart Reference (zh-CN)](deploy/helm/README.md)
- [Agent Sandbox Prerequisites (zh-CN)](deploy/prerequisites/agent-sandbox/README.md)
- [Self-Host Community Edition Guide](https://skymythos.ai/docs/licensing-and-support/#community-self-hosting)

### 3. Enterprise Identity & Document Connectors (Lark / Feishu / Slack)

The enterprise identity connector requires PostgreSQL identity mode. Sign in as System Admin, open **Settings → Enterprise Identity & Documents**, enter your region, App ID, App Secret, and Public Base URL, and enable SSO login and/or document authorization. Changes take effect immediately without restarting; App Secrets are write-only and never echoed back.

Bootstrap environment variables apply only on initial startup (when no admin record exists yet in the database):

```bash
FUSION_LARK_APP_ID=cli_xxx
FUSION_LARK_APP_SECRET=***
FUSION_PUBLIC_BASE_URL=https://fusion.example.com
FUSION_LARK_AUTO_PROVISION=true
```

- **OAuth callbacks:** `/auth/enterprise/lark/callback` (Lark), `/auth/enterprise/feishu/callback` (Feishu), or `/auth/enterprise/slack/callback` (Slack).
- **Document import:** Requires `docs:document.content:read` and `offline_access`.
- **Full setup guides:** [IM Integrations](https://skymythos.ai/docs/im-integration/) ([Feishu](https://skymythos.ai/docs/im-integration/feishu/), [Lark](https://skymythos.ai/docs/im-integration/lark/), [Slack](https://skymythos.ai/docs/im-integration/slack/)) · [Connectors](https://skymythos.ai/docs/connectors/).

---

## Documentation

User guides, architecture references, and API docs live at **[skymythos.ai/docs](https://skymythos.ai/docs/)** (English) and **[skymythos.ai/zh/docs](https://skymythos.ai/zh/docs/)** (简体中文):

- **Getting Started & Concepts:** [Harness Guide](https://skymythos.ai/docs/) · [Start Your First Task](https://skymythos.ai/docs/getting-started/) · [Console Workspace Layout](https://skymythos.ai/docs/workspace-guide/) · [Domain Model](https://skymythos.ai/docs/domain-model/) · [Product Whitepaper](https://skymythos.ai/docs/whitepaper/)
- **Architecture & Security:** [Technical Architecture & Security Boundaries](https://skymythos.ai/docs/architecture/) · [Sandbox Security & Isolation](https://skymythos.ai/docs/security-sandbox/) · [Cloud Computer](https://skymythos.ai/docs/dev-environments/)
- **Core Workflows & Agents:** [Engineering Tasks](https://skymythos.ai/docs/tasks/) · [Flows & WorkNodes](https://skymythos.ai/docs/flows-worknodes/) · [Autopilot & Managed Agents](https://skymythos.ai/docs/autopilot/) · [Managed Sessions](https://skymythos.ai/docs/managed-sessions/) · [Automations](https://skymythos.ai/docs/automations/) · [AI Employees](https://skymythos.ai/docs/employees/)
- **Knowledge, Connectors & API:** [Enterprise Knowledge](https://skymythos.ai/docs/knowledge/) · [Layered Memory](https://skymythos.ai/docs/memory/) · [Skills & Marketplace](https://skymythos.ai/docs/marketplace-connectors/) · [IM Integrations](https://skymythos.ai/docs/im-integration/) · [Harness OpenAPI Reference](https://skymythos.ai/docs/openapi/) · [FAQ & Troubleshooting](https://skymythos.ai/docs/troubleshooting/)

---

## Verification & Testing

```bash
# Full aggregate verification: Proto authority, Go modules (lint/test/build),
# TypeScript checks, web unit tests, and production bundle
make verify

# PostgreSQL integration tests in components/control-plane
# Reuses FUSION_TEST_DATABASE_URL if set; otherwise starts a disposable postgres:16 container
make test-postgres

# Check formal verification manifest synchronization (9 TLA+ / Lean 4 specs)
python3 scripts/quality/check_formal_sync.py check

# Fast formal verification smoke run
make formal-smoke
```

> Changes touching sandboxes, browser flows, or external storage should also be verified against live runtime environments — compilation and health checks alone are not sufficient.

---

## Project Status & Non-Goals

Skyloom already runs end-to-end across local and OrbStack vertical slices covering the control plane, real ACP sessions, isolated sandboxes, DAG scheduling, artifact handoff, knowledge, runtime snapshots/resume, observability, and Console UX. Production hardening (full persistence coverage, enterprise HA control plane, additional coding drivers, upgrade workflows, and live gateway/SCM E2E suites) is actively underway.

**Explicit non-goals:**

- Not a replacement for GitHub, GitLab, or existing code review platforms.
- Not a general-purpose CI/CD or production release engine.
- Not a DAG-canvas-first tool — active Tasks and Agent Sessions are the primary workspace.
- Not prompt-based security — credentials and external side effects are enforced at the platform boundary.
- Not raw chat history dumps — long-term Knowledge must be reviewable, traceable, and grounded in authoritative sources.

---

## Contributing & Security

- Contributions are welcome! Please review [CONTRIBUTING.md](CONTRIBUTING.md), follow the [Code of Conduct](CODE_OF_CONDUCT.md), and sign the [Contributor License Agreement (CLA v1.0)](CLA.md) (comment `I have read the CLA Document and I hereby sign the CLA` on your first Pull Request).
- **Security vulnerabilities:** Please do **not** open public issues. Report privately to **`security@skymythos.ai`** or via GitHub Private Vulnerability Reporting — see [SECURITY.md](SECURITY.md).

---

## License

Skyloom Community Edition is distributed under the **SkyMythos Source-Available License** (Apache License 2.0 with Additional Commercial Terms). See [LICENSE](LICENSE) for full terms and [NOTICE](NOTICE) for third-party attributions.

- **Permitted for free:** Personal/academic use, and **internal self-hosted deployment and modification** within your own organization for internal employees and engineering workflows.
- **Separate commercial license required for:**
  1. Offering the software to third parties as a managed service, multi-tenant platform, hosted agent runtime, or commercial API resale offering;
  2. Selling, OEM-bundling, or delivering the software as part of paid third-party outsourcing, system integration, or consulting engagements;
  3. Removing, obscuring, altering, or replacing SkyMythos branding, logos, or license controls, or circumventing license or edition controls (including white-labeling).

For commercial licensing inquiries, contact **`licensing@skymythos.ai`**.
