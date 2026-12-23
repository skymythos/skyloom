# FAQ

> Answers to common questions about SkyMythos architecture, workspace isolation, AI employee training, knowledge publishing, private deployment, and POCs.

> Official URL: https://skymythos.ai/docs/faq/

Below are answers to the most common questions from daily users, workspace admins, and enterprise evaluation teams.

## Product Positioning & Work Modes

### Is SkyMythos a chatbot or an enterprise work platform?

Chat is only one entry point. SkyMythos brings together business goals, AI employees, persistent projects, engineering Tasks, Autopilot (Managed Agents, stateful Sessions, and Flows), Enterprise Knowledge, and isolated sandboxes—focusing on governed execution, inspectable deliverables, and compounding team capabilities.

### Do threads created inside a SkyBot Project become Engineering Tasks automatically?

No. Project threads and formal Engineering Tasks are distinct domain objects. Projects suit iterative exploration over shared working directories, while Tasks freeze requirements, repository baselines, and Flow revisions inside isolated sandboxes with deterministic Unit Gates and Git diffs.

### Does switching Workspaces create a new Cloud Computer?

No. Your `Cloud Computer` is globally unique per `User` and backed by a dedicated Kubernetes PVC and shared NFS drive (`/workspace` and `/home/fusion`), preserving files and tooling seamlessly across workspaces, hibernation, and cold-wake restarts.

## AI Employees, Knowledge & Access Control

### Does 'training' an AI Employee modify underlying LLM weights?

No. Training distills verified work experience into a proposed revision of the employee's prompt, operating rules, and capability bindings. Updates save only after explicit human approval, and active jobs retain their launch-time snapshots.

### Why can't Retrieval Test find a document I just saved?

Knowledge separates **Save Draft**, **Publish New Version**, and **Searchable Index**. Unsaved or unpublished drafts never enter search. Publish the saved draft per document, wait for indexing to report `Searchable`, and verify your separate Embedding Gateway is healthy.

### Does sharing an AI Employee, Skill, or Knowledge Base expose my API keys or Git tokens?

Never. Capability definitions and private credentials stay strictly isolated. Teammates using your shared assets always run under their own authorized credentials or workspace quotas, and are prompted to connect if a required slot is unauthorized.

### Can an Organization Admin automatically read every user's private workspace conversations?

No. Platform infrastructure privileges do not grant automatic read access to private workspace sessions—visibility follows dual-layer Organization and Workspace role boundaries.

## Private Deployment & POC Evaluation

### Does private deployment guarantee 100% zero outbound traffic?

Every integration path must be audited explicitly. While the Control Plane, Knowledge, and Sandboxes run inside your infrastructure, configuring external LLM gateways, Git hosts, or IM connectors sends scoped payloads to those endpoints. Audit egress paths using [Enterprise Readiness & POC](en/enterprise-reference/private-deployment.md).

### How can I try or evaluate SkyMythos Harness?

The source-available Community Edition can be self-hosted for evaluation and permitted internal use under its license. Follow the [Community Edition steps and edition comparison](en/enterprise-reference/licensing-and-support.md). For Enterprise Edition private deployment and customization, teams can [request a POC](/poc) around measurable scenarios and acceptance criteria; commercial terms are agreed per project.
