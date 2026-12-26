# Case 8: Running a 7×24 Enterprise IM Ops Agent

> Deploy a 7×24 Managed Agent for Feishu, Lark, Slack, WeCom, or DingTalk in Autopilot—pin runtimeImageId, set Allow/Ask/Deny MCP gates with OBO credentials, manage release versions, and handle approvals in Sessions.

> Official URL: https://skymythos.ai/docs/practice-managed-agents-im/

When a team needs an always-on agent inside Feishu, Lark, Slack, WeCom, or DingTalk that retains multi-turn context and calls approved tools safely—such as first-line IT support, ticket triage, or release checks—use **Managed Agents** rather than ad-hoc chats or scheduled cron jobs.

<Enterprise /> Check [group collaboration](en/im-integration/index.md) before coordinating several agents or scheduling reports in a group. For a single bot in direct messages, continue below.

## Choosing Managed Agents vs. Automation Flows

| Dimension | **Managed Agents** (this guide) | **Automation Flows** ([Case 4](en/practice-cases/practice-daily-briefing.md)) |
| --- | --- | --- |
| **Trigger model** | External callers start multi-turn chats (5 IM platforms, OpenAPI, Console) | Cron schedules, webhooks, or connector events |
| **State model** | Stateful per-caller `DomainSession` with warm/cold pause and resume | Discrete flow `Run` executing configured stages |
| **Approval loop** | MCP `Ask` gates suspend mid-turn, release compute, and resume on sign-off | Explicit workflow step gates or retry policies |

## Step-by-Step Setup & Hardening

### 1. Enter a Definition or Import an Employee

Open **`Managed Agents`** (`agents/managed`), click **New Managed Agent**, then choose **Create with form**:
- **Enter a definition**: Fill in the name, responsibility, and work instructions, then choose a model and Skills for the service.
- **Import from Employee**: Choose **Import from Employee** and select an [AI Employee](en/features/employees.md). Review responsibilities, instructions, and available capabilities, then select fields to apply to the agent draft. Later Employee changes require another preview and apply. Published agents do not currently support knowledge attachments, so resolve any publication blocker before publishing.

### 2. Pin an Explicit Runtime Image (`runtimeImageId`)

Open **`Managed Agents → Shared Resources → Environments`** (`agents/environments`) and select or create an environment explicitly pinned to a registered **`runtimeImageId`**. Explicit pinning ensures production agent sessions never fall back silently to an unverified base image.

### 3. Tier MCP Tool Gates (`Allow` / `Ask` / `Deny`) and Credentials

In Step 2 of the wizard, attach Capabilities MCP servers and configure both credential mode and per-tool policies:
- **Credential mode**: OAuth and enterprise connector MCPs require **OBO (On-Behalf-Of)** delegation. For other MCPs that support shared credentials, use **Workspace** mode with a workspace environment. Only Feishu and Lark support per-user OBO mapping in IM. Callers must bind and authorize their accounts. Unattended group schedules and delegations do not support OBO.
- **Tool gate policies**:
  - **`Allow`** for safe read-only retrieval and ticket status lookups.
  - **`Ask`** for state mutations, external record updates, or channel-wide replies.
  - **`Deny`** at the template level for destructive or administrative endpoints.

### 4. Publish Immutable Versions & Bind IM Channels

In the selected agent’s **Overview → Channels**, choose **Configure** for each desired platform. One Managed Agent can bind multiple IM platforms. Binding, unbinding, and channel toggles take effect immediately. The version policy is saved to the agent draft (see [Enterprise IM Integration Overview](en/im-integration/index.md)):
- Save edits to responsibilities and instructions as a draft. Publish to include them in a new release. Saving the IM version policy can change the target for subsequent messages.
- After validation, choose **Save & Publish** to create an immutable release.
- An agent's IM channels share one version policy. Use `follow_latest` for a pilot or `pinned` for production. To manage pilot and production versions separately, use separate agents and configure their channels independently.

> **Screenshot**: Managed Agents: manage release version policies, 7d active sessions, token spend, and IM/OpenAPI channels
> - 1. **Managed Agents and sessions**: Open Managed Agents or Sessions from the contextual navigation.
> - 2. **New Managed Agent**: Start configuring a Managed Agent.
> - 3. **Agents, sessions and usage**: Review versions, channels, seven-day sessions and token usage.

## Runtime Operations: Warm/Cold Resume & Inline Approvals

Before enabling a production IM group—and during day-to-day operations—manage live traffic inside **`Managed Agents → Sessions`** (`agents/sessions`):

1. **Dry-run with Console Test Sessions first**: Click **Start session** in `Managed Agents → Sessions` to test multi-turn prompts and confirm that `Ask`-gated tools pause cleanly under the exact production `runtimeImageId`.
2. **Understand `idle_warm` and `idle_cold` resume**:
   - During active conversations, sessions stay `idle_warm` so follow-up IM turns resume quickly;
   - After an idle window, compute is released and state persists as an `idle_cold` snapshot; days later, a follow-up question from the same caller restores the snapshot and continues.
3. **Resolve `waiting_approval` gates safely**: When an `Ask`-gated tool is invoked, the sandbox releases compute and enters `waiting_approval`. An operator opens **Session detail**, inspects the tool name and arguments, and clicks **Approve** or **Deny** (validated with `expectedWaitRevision` against concurrent actions) to resume downstream execution immediately.

> **Screenshot**: Session detail: inspect arguments and Approve or Deny MCP Ask gates, then switch into trace waterfall (Enterprise)
> - 1. **Session and runtime**: Review the Agent version, channel, environment and Trace identifiers.
> - 2. **Pending MCP tool approval**: Review the tool and arguments before approving or denying.
> - 3. **Conversation and diagnostics**: Switch between conversation and tools, trace waterfall (Enterprise) and raw JSON.

## Pre-Launch Checklist

- [ ] **Gate audit**: Configure `Ask` or `Deny` for write actions according to risk. OBO delegates caller identity and does not replace a tool approval.
- [ ] **Caller isolation**: `keepPerUserHistory` stays enabled across multi-user channels, and `extractSharedInsights` is only turned on after privacy review.
- [ ] **Version pinning**: Production IM bots point to a `pinned` published release with a known rollback version.
- [ ] **Usage check.** Run a console test session and verify token usage and duration.
- [ ] <Enterprise /> **Call tracing.** Open the trace waterfall from session details and check model and tool latency.
