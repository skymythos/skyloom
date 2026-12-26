# Managed Agents

> Build, publish, and host 7x24 Managed Agents in Autopilot with stateful multi-turn Sessions, MCP Allow/Ask/Deny tool gates, enterprise IM runtimes, and compatible OpenAPI intake.

> Official URL: https://skymythos.ai/docs/autopilot/

**Autopilot** unifies **7×24 Managed Agents**, **stateful multi-turn Sessions**, **event-driven Automations**, and **unified token/cost telemetry** across related work surfaces with shared governed runtime environments.

Open **Managed Agents** (`agents/managed`) or **Automations** from the primary navigation to access four shared sidebar groups:

| Sidebar Group | Pages & Routes | Core Responsibility |
| --- | --- | --- |
| **Managed Agents** | `Managed Agents` (`agents/managed`), `Sessions` (`agents/sessions`) | Define, publish, and host stateful agents on your infrastructure for multi-turn OpenAPI, IM, and Console sessions |
| **Automation** | `Automations` (`agents/flows`), `Traces` (`agents/runs`) | Configure scheduled/event-driven single or multi-agent flows, inline trials, and run logs |
| **Observe** | `Usage` (`cowork/dashboard`) | Track unified tokens, estimated spend, high-usage Sessions, and duration across Autopilot |
| **Shared Resources** | `Environments` (`agents/environments`), `Webhooks` (`agents/connections`) | Manage shared sandboxes pinned to explicit `runtimeImageId`s and outbound webhook connections |

> **Screenshot**: Managed Agents console: manage published services, 7d sessions, token spend, and intake channels
> - 1. **Managed Agents and sessions**: Open Managed Agents or Sessions from the contextual navigation.
> - 2. **New Managed Agent**: Start configuring a Managed Agent.
> - 3. **Agents, sessions and usage**: Review versions, channels, seven-day sessions and token usage.

## Two-Stage Authoring & 3-Step Wizard

Selecting **New Managed Agent** (`agents/managed/new`) launches the two-stage creation flow:

1. **Stage 1 (AI Drafting or Manual Entry)**: Describe the service scope, safety boundaries, and target channels in natural language to let Platform Assistant generate a reviewable draft, or choose **Create with form** to enter the configuration manually.
2. **Stage 2 (3-Step Editor)**:
   - **Step 1 · Define Agent**: Enter the name, responsibility, and work instructions, then choose a model and Skills. To reuse an Employee configuration, choose **Import from Employee**.
   - **Step 2 · Connect Systems & MCP Gates**: Attach Capabilities MCP servers and set credential modes and per-tool **`Allow` / `Ask` / `Deny`** policies. Calls marked `Ask` suspend until a person makes a decision.
   - **Step 3 · Hosting & Channels**. Select an environment and runtime image (`runtimeImageId`), set memory isolation, and configure OpenAPI or available IM channels as needed.

When importing an Employee, review the current and incoming values and any unavailable items, then select the fields to apply. A new agent must include the name field. In the standard creation flow, applying the import creates an agent draft and opens its configuration page. Save any unsaved changes before importing into an existing draft. For later Employee changes, choose **Refresh from Employee**, review and apply the updates, then publish as needed. If the source changes during the operation, refresh the preview and try again. Published Managed Agents do not currently support knowledge attachments. If the publication check reports this blocker, remove the knowledge configuration before publishing.

OAuth and enterprise connector MCPs require **OBO (On-Behalf-Of)** credentials. For an MCP that supports Workspace credentials, choose a workspace runtime environment and supply its required environment variables. Publication checks identify missing configuration. An agent with an OBO MCP can be published for OpenAPI chat. For IM, only Feishu and Lark support per-user OBO mapping, and callers must bind and authorize their accounts. Unattended group schedules and delegations do not support OBO. The agent cannot be used in Automation flows either. See [Scheduled & Event Flows](en/features/autopilot-suite/automations.md).

> **Screenshot**: After choosing an MCP server, check the credential mode and select Configure tools to set per-tool permissions.

## Manage an existing agent

Open a **Managed Agent** from the list. The detail page has three tabs.

- Under **Overview → Channels**, choose **Configure** next to OpenAPI or an IM platform. An agent can connect to multiple IM platforms. Binding, unbinding, and channel switches take effect immediately. For a new agent or one with unsaved changes, IM binding first validates and saves the draft, then attempts the binding. If binding fails, check both draft and channel status. See the [IM integration guide](en/im-integration/index.md) for platform prerequisites.
- In **Configuration**, update responsibilities, instructions, the model, or MCP tool permissions. Save a draft and review the changes before publishing.
- In **Version history**, review published releases and check which version a channel should use.

> **Review version settings before publishing**
> The IM version policy is saved in the agent draft and shared by that agent's IM channels. Saving the policy can change the target version for subsequent IM messages. Switching a pinned version does not require republishing. When the policy follows the latest release, publishing a new version changes the target. A version switch creates a new session for that version. Running sessions and those awaiting approval are not interrupted immediately.

If the detail page says the active release uses a legacy configuration snapshot, open **Configuration**, review its model, tools, and credentials, then republish to enable the latest tool authorization checks and frozen execution specification.

## Stateful Sessions & Pinned Runtime Images

- **DomainSession Lifecycle**: Every API, IM, or Console conversation runs inside an isolated `DomainSession` supporting `idle_warm` resume, `idle_cold` snapshots, and durable MCP `Ask` approval waits—inspectable end-to-end in [Managed Agent Sessions & Unified Usage](en/features/autopilot-suite/managed-sessions.md) (`agents/sessions` & `cowork/dashboard`).

<Enterprise /> Open the trace waterfall in [session details](en/features/autopilot-suite/managed-sessions.md) to see how much time went to model responses and tool calls.
- **Memory Policy**: Keeps per-user session history isolated by default (`keepPerUserHistory`) with an explicit toggle for extracting shared insights (`extractSharedInsights`).
- **Explicit Runtime Image Pinning**: Shared environments (`agents/environments`) bind directly to an explicit `runtimeImageId`, blocking silent template fallback so managed sessions always run on a verified runtime image.
- **Scheduled & Event Flows**: For Cron schedules, webhooks, and connector-triggered workflows, switch to the [Autopilot Flows & Event Runs](en/features/autopilot-suite/automations.md) guide inside this group.

## OpenAPI & Compatible Protocol Intake

When OpenAPI intake is enabled, external systems authenticate with scoped [OpenAPI Keys](en/features/openapi-keys.md) across three endpoints:

| Endpoint Type | Path | Intended Use |
| --- | --- | --- |
| Native Autopilot Intake | `POST /api/v1/autopilot/agents/{slug}/sessions` | Create and drive governed sessions by agent slug |
| OpenAI-Compatible Intake | `POST /api/autopilot/compat/openai/v1/agents/sessions` | Integrate using OpenAI-compatible session creation and streaming |
| Anthropic-Compatible Intake | `POST /api/autopilot/compat/anthropic/v1/sessions` | Integrate existing toolchains speaking Anthropic Sessions/Events |

> **Enterprise IM Bots Moved to Managed Agents**
> Legacy per-employee Role Bot dialogs have been retired and replaced by the **Managed Agent IM Runtime**. See the [Enterprise IM Integration Overview](en/im-integration/index.md) for step-by-step setup across Feishu, Lark, Slack, WeCom, and DingTalk.

> **Managed Agents Best Practice Guides**
> Ready to roll out a service? Read [Case 8: Running a 7×24 Enterprise IM Ops Agent](en/practice-cases/practice-managed-agents-im.md) (authorship mode, MCP `Allow/Ask/Deny` policies, and pinned releases) and [Case 9: Integrating Managed Agents via OpenAPI & Compat APIs](en/practice-cases/practice-managed-agents-openapi.md) (scoped keys, `callerId` isolation, and SSE approvals).
