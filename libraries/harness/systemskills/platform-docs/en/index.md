# Harness guide

> Start tasks in SkyBot, set up employees and knowledge bases, and follow approvals and deliverables in Inbox.

> Official URL: https://skymythos.ai/docs/

SkyMythos Harness runs on Skyloom. You can [self-host Community Edition](en/enterprise-reference/licensing-and-support.md). Enterprise includes all Community features and offers private deployment and customization.

In the sidebar, **EE only** means the main workflow requires Enterprise Edition. **Includes EE** means only some features require it. Look for <Enterprise /> beside those features and select the label to compare editions.

## Core Capabilities

- [SkyBot and Projects](en/features/projects.md): hold conversations and collaborate around shared context.
- [Engineering Tasks](en/features/engineering-suite/tasks.md): organize engineering work around repositories and requirements.
- [Autopilot](en/features/autopilot-suite/autopilot.md): manage hosted agents, sessions, and automations.
- [AI Employees](en/features/employees.md) and [Knowledge](en/features/knowledge-suite/knowledge.md): manage reusable expertise and information.
- [Connectors](en/features/connectors.md) and [Cloud Computer](en/features/dev-environments.md): configure tool connections and execution environments.
- [Harness OpenAPI](en/openapi/index.md) provides the specification and examples for calling agents, triggering flows and searching knowledge from your application.

## Applicable Scenarios

| Scenario Category | What You Can Do with SkyMythos | Where to Start |
| --- | --- | --- |
| Daily Office & Business Ops | Draft and verify policy documents, triage customer feedback, pre-check compliance terms, and build operational digests | [Create a Task](en/getting-started/create-task.md) / [Projects](en/features/projects.md) |
| Software Engineering Delivery | Explore repositories, implement bounded features, add unit tests, run pre-review checks, and hand over Git diffs | [Engineering Tasks](en/features/engineering-suite/tasks.md) / [Cloud Computer](en/features/dev-environments.md) |
| Long-Lived Project Collaboration | Maintain shared project directories, repositories, and sourced project memory across multi-day initiatives | [Projects](en/features/projects.md) |
| Autopilot Agents, Sessions & Flows | Host 7×24 Managed Agents with multi-turn stateful Sessions & MCP approval gates, or run event-driven Flows | [Autopilot & Managed Agents](en/features/autopilot-suite/autopilot.md) / [Managed Agent Sessions](en/features/autopilot-suite/managed-sessions.md) |
| Specialized AI Employees | Invoke configured role specialists (HR, Finance, Legal, Engineering) to reuse standardized methods | [AI Employees](en/features/employees.md) |
| External Service Integrations | Connect Git hosts, Feishu/Lark, Slack, WeCom, DingTalk, and governed MCP servers to operate across enterprise tools | [Connectors](en/features/connectors.md) / [IM Integrations](en/im-integration/index.md) |
| Enterprise Knowledge Compounding | Curate team knowledge bases with strict version releases and permissions so every claim links back to source | [Enterprise Knowledge](en/features/knowledge-suite/knowledge.md) |

For a detailed breakdown across business and engineering roles, see [Applicable Scenarios](en/getting-started/scenarios.md).

## How SkyMythos Differs from Traditional AI Chat

| Dimension | Traditional AI Chat | SkyMythos Enterprise Platform |
| --- | --- | --- |
| Execution Reach | Text suggestions inside a single chat box | Executes in isolated sandboxes with authorized repos and tools |
| Context Handling | Manual copy-paste on every new conversation | Real-time permission-checked knowledge recall and frozen TaskSpecs |
| Workflow Structure | One long thread mixing exploration and edits | Dedicated surfaces for Quick Chats, Projects, Tasks, and Autopilot (Managed Agents, Sessions & Flows) |
| Delivery Standard | Ends with an unverified text reply | Hands over Artifacts, source citations, Git diffs, and Unit Gate logs |
| Capability Retention | Useful prompts stay buried in personal history | Curated into reviewable AI employee proposals and versioned Knowledge |

## Understand the Workspace UI

Inside the SkyMythos Web Console, work happens across four coordinated zones (detailed in [Sidebar & Console Layout](en/features/workspace-guide.md)):

| UI Region | Location & Core Function |
| --- | --- |
| Workspace & Account | Switch Workspaces in the left rail and manage preferences through the account menu |
| Left Navigation Rail | Switch modules and browse conversations, projects, or feature groups in the contextual sidebar |
| Main Workspace Canvas | Displays conversation threads, task creation drawers, code diffs, artifact details, or Autopilot flow editors |
| Right Assistant & Context Area | Toggle the global Platform Assistant for help or draft proposals, and inspect run context, files, and deliverables |

## Recommended Reading Order

- **Getting started** (`en/getting-started/getting-started.md`) — <Card title="Console layout" href="/docs/workspace-guide">Find navigation, conversations, and project context.</Card> <Card title="Create a task" href="/docs/create-task">Choose an entry point and structure your instructions.</Card> <Card title="Task management" href="/docs/task-management">Track progress and handle pending items.</Card> <Card title="Task conversation" href="/docs/conversation">Add context and control runs.</Card> <Card title="View results" href="/docs/results">Review deliverables, checks, and citations.</Card> <Card title="Usage tips" href="/docs/efficient-tips">Improve collaboration with clear instructions and staged work.</Card> </Cards> To get started, review the [edition comparison](/docs/licensing-and-support#editions). For a commercial deployment, see [plans and pricing](/pricing) and [book a demo](/poc) to discuss your use case.
