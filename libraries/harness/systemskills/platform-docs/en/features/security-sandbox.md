# Permissions & Sandboxes

> Learn how SkyMythos enforces real platform security through RBAC, credential isolation, isolated sandbox runtimes, NetworkPolicy, and human approval gates.

> Official URL: https://skymythos.ai/docs/security-sandbox/

Asking an LLM inside a prompt to "be careful and never leak secrets" is not a security control. SkyMythos operates on a clear rule: **prompts, Skills, and agent self-discipline never constitute security boundaries**. Real enforcement comes from Control Plane authorization, credential isolation, sandboxed runtimes, and human confirmation gates.

## Four Platform-Level Security Layers

| Security Layer | Platform Mechanism | What It Enforces |
| --- | --- | --- |
| **1. Dual-layer RBAC** | Platform and workspace grants are checked separately. Enterprise adds custom roles and a fine-grained matrix | Effective roles govern resource access. Private sessions and credentials also have resource-specific access rules |
| **2. Credential proxy** <Enterprise /> | Vault Gateway manages model keys and Git tokens and checks each key’s `allowedHosts` | The sandbox receives short-lived credentials. The gateway injects the original secret only after it checks the destination. |
| **3. Container Sandboxes, Stateless Cloud E2B & NetworkPolicy** | Cloud Computer, Tasks, and Autopilot run in isolated Kubernetes `agent-sandbox` / OpenKruise Agents 0.6.0 stateless E2B pools governed by cluster `NetworkPolicy` | Constrains outbound sandbox traffic at the CNI layer; exposes only manifest-declared managed services |
| **4. Human Approval Gates, `smart_approval` & MCP Policies** | Explicit `ActionProposal` approvals, `smart_approval` model-assisted classifier, and per-tool `Allow / Ask / Deny` MCP policies backed by Full-Chain Durable Execution | Low-risk reads stay smooth while high-impact actions—merging code, production edits, external sends—pause durably in Inbox or RunJournal v2 until accountable human sign-off |

See [Roles and permissions](en/features/roles-permissions.md) for built-in roles, Enterprise configuration, and audit.

## Sandbox Runtime Options (OCI / gVisor / Stateless Cloud E2B)

- **Default Kubernetes Runtime**: Built-in `agent-sandbox` deployments default to the node's standard OCI runtime (`default`).
- **Kernel-Level Isolation (gVisor)**: Clusters requiring stronger syscall isolation can install and verify `runsc` handlers on worker nodes (always validate with actual sandbox and network smoke tests).
- **Stateless Cloud Sandbox Pools (OpenKruise Agents 0.6.0 / E2B)**: The Control Plane attaches external stateless multi-cluster cloud sandbox pools via the standard E2B protocol (`e2bpool`) powered by OpenKruise Agents 0.6.0 with centralized scheduling and lifecycle management.

## Auditing Real Data Flows Before Rollout

> **Audit Every Outbound Path**
> Private deployment gives you control over your infrastructure, not automatic zero-egress guarantees—if your configured LLM gateway, Git host, or IM connector lives outside your VPC, payloads flow there as configured. Review [Enterprise Readiness & POC](en/enterprise-reference/private-deployment.md) and the [Security overview](/security) to audit every egress boundary.
