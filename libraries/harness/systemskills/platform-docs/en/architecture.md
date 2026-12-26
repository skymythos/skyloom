# Technical Architecture & Security Boundaries

> Deep dive into the SkyMythos Control Plane, isolated Sandbox Runner, version freezing contracts, LightRAG pipeline, and observability storage.

> Official URL: https://skymythos.ai/docs/architecture/

SkyMythos is architected around three structural separations: **Control Plane vs. Execution Plane**, **Capability Definitions vs. User Credentials**, and **Process Telemetry vs. Business Truth**. This ensures agents can work autonomously inside isolated environments while permissions, egress boundaries, and failure recovery stay governed by the platform.

## Control Plane & Execution Plane Responsibilities

| Layer | Components & Stack | Primary Responsibilities | State & Authority Boundary |
| --- | --- | --- | --- |
| Presentation Layer | Web Console (React) & Platform Assistant | Renders work surfaces, displays delivery evidence, and collects human approvals or draft reviews | Accepting a UI action means the request was submitted; authoritative gating lives in the Control Plane |
| Control Plane | Control Plane (Go) | Enforces Org/Workspace AuthZ, resolves Asset/Flow versions, gates knowledge access, schedules Sandboxes | Queuing execution does not equal runtime readiness or task completion |
| Execution Plane | Agent Sandbox (K8s / Stateless Cloud E2B), Local Connector & Runner / Supervisor | Runs stage DAGs, tracks Attempts/Generations, hosts 5 Agent Runtimes, brokers consented desktop/browser jobs via Durable Job Ledger | Container or desktop readiness proves runtime health, not business success |
| Knowledge Data Plane | LightRAG & 3-Tier Embedding Service | Parses, chunks, embeds, and indexes published document revisions | Serves retrieval compute only; access decisions always remain with the Control Plane |
| Persistence & Telemetry | PostgreSQL, RunJournal v2 / SQLite Journal, Git, S3 Storage, OTel + GreptimeDB | Stores authoritative domain state, durable pause/resume journals (`RunJournal v2`), thread checkpoints, Git commits, artifacts, and traces | Cancellation acceptance, process exit, and business acceptance are recorded separately |

## Input Freezing, Artifact Handoff & Targeted Resume

To eliminate long-context drift and destructive retries in engineering workflows, SkyMythos relies on three deterministic mechanisms:

1. **Frozen Specifications (`TaskSpec` & `CapabilityLock`)**: Before execution starts, the Control Plane resolves requirements, repository, base branch, Flow snapshot, model bindings, and exact Skill/MCP digests into an immutable `TaskSpec` (with zero plaintext secrets). Active runs never silently pick up unreviewed draft edits.
2. **Contractual Stage Handoff (`Artifact` & `Unit Gate`)**: Each WorkNode executes in its own isolated Agent Session. Beyond narrative summaries (`result.md`), stages communicate via explicit `artifacts.json` manifests and deterministic `Unit Gate` commands (tests, linters, schema checks).
3. **Generation-Based Recovery (`Targeted Resume`)**: When a stage fails a gate or requires human steering, all prior Attempts and evidence remain intact. Users or Gate Decisions invoke `Targeted Resume` from a chosen WorkNode to spin up a new Execution Generation and rerun only the affected subgraph.

## Real-Time Authorized Knowledge Recall

Rather than baking static knowledge dumps into sandbox containers, SkyMythos splits retrieval into **policy evaluation (Control Plane)** and **search compute (LightRAG)**:

- On every recall call from the Console or a Sandbox agent, the Control Plane re-verifies the caller's `Subject`, `Organization`, `Workspace`, and active grants, restricting retrieval to `ready` published revisions.
- Every query records provenance evidence—workspace, authorized knowledge base, index version, and matching passages—so reviewers can open the exact source document revision to verify claims.

> **Recall Evidence Is Live-Authorized, Not an Unbounded Snapshot**
> While `TaskSpec` freezes code and capability versions, knowledge recall records live authorization facts at query time. If access to a knowledge base is subsequently revoked, new recall queries are denied immediately.

## Isolation Runtime & Cluster Security Boundaries

- **Cloud Computer & Local Connector vs. Ephemeral Task Sandboxes**: Personal Cloud Computers mount persistent PVCs and shared NFS storage behind governed gateway endpoints (`Workspace API`, `Web Terminal`) with idle hibernation and cold-wake; Local Connector pairs macOS/Windows desktop clients for consented folder, browser, and guarded desktop GUI actions; Engineering Tasks launch isolated sandboxes per task.
- **Container Runtime Options**: Local setups default to the Kubernetes `agent-sandbox` controller with standard OCI runtime (`default`). Clusters requiring kernel-level isolation can deploy verified **gVisor** (`runsc`) node handlers or connect **OpenKruise Agents 0.6.0** stateless cloud sandbox pools via the standard **E2B** protocol.
- **Network isolation and approvals** use cluster `NetworkPolicy` and tool-level `Allow / Ask / Deny` policies. `RunJournal v2` resumes execution after a disconnect or approval.
- <Enterprise /> **Vault Gateway** injects credentials outside the sandbox and checks each destination against the key’s `allowedHosts`. See [sandbox security](en/features/security-sandbox.md).

> **Next Steps for Evaluation & Architecture**
> Review [Enterprise Readiness & POC Acceptance](en/enterprise-reference/private-deployment.md) to map real data flows and pilot checks, or proceed to the [Product Whitepaper](en/enterprise-reference/whitepaper.md) for the broader product design overview.
