# Scheduled & Event Flows

> Package recurring work inside Automations into versioned workflows and independent Run records with inline trials, schedules, webhooks, and connector events.

> Official URL: https://skymythos.ai/docs/automations/

**Automations** (`agents/flows`) is the scheduled and event-driven workflow surface inside **Autopilot**—ideal for weekly feedback digests, scheduled audit summaries, or webhook-driven triage. SkyMythos separates the **Automation Definition** (rules and steps) from each **Automation Run** (a single triggered execution with its own inputs, logs, and outputs).

Both editions support schedules and webhook triggers.

<Enterprise /> Use group scheduling to run tasks in a [multi-agent chat](en/im-integration/index.md) and deliver reports to that group.

> **Boundaries Across Managed Agents, Sessions & Engineering Tasks**
> Autopilot Automations (`agents/flows`) handle scheduled, webhook, and event-triggered workflows. For always-on 7×24 IM channel bots, OpenAPI agents, and multi-turn stateful sessions, see [Autopilot & Managed Agents](en/features/autopilot-suite/autopilot.md) and [Managed Agent Sessions & Unified Usage](en/features/autopilot-suite/managed-sessions.md); for deterministic code delivery, use Engineering Tasks (`tasks` / `flows`). Start new workflows with the inline trial workbench before enabling unattended triggers.

## Configuring Workflow Tasks & Environments

Open **Automations** in the primary rail, then select **Automations** (`agents/flows`) and click **New flow**. You can author in **Single-Agent** or **Multi-Agent** mode (start with a single agent unless clear multi-step delegation is needed):

| Configuration Field | Purpose & Authoring Notes |
| --- | --- |
| Workflow Name | Clearly describes the recurring business objective for operators |
| Task Instructions | Specify expected inputs, method steps, output structure, and when to pause for human confirmation |
| Agent & Capabilities | Choose an existing Managed Agent, or select Write instructions directly and create and bind an executor; configure Skills/MCP tools as needed |
| Runtime Environment, Image Pinning & Vars | Pick a shared environment under `Managed Agents → Shared resources → Environments` (pinning an explicit `runtimeImageId` when required) and environment variables |
| Trigger Mode | Manual run, Cron schedule, Webhook endpoint, or active connector event |
| Result Destination | Choose an approved delivery target if needed, or leave results stored solely on the Run |

A Managed Agent with an OBO MCP can be published for OpenAPI conversations, but cannot be bound to an Automation flow. IM use of OBO also requires per-user identity mapping. See [Managed Agents](en/features/autopilot-suite/autopilot.md). For unattended execution, select an MCP that supports Workspace credentials, configure its workspace environment and required variables, then republish the agent. OAuth and enterprise connector MCPs require OBO and cannot simply be switched to shared credentials. Use another compatible capability or agent for the Automation.

> **Screenshot**: Automations workbench: manage scheduled and webhook workflows independently from individual Runs
> - 1. **Automation and traces**: Open Automations or traces from the contextual navigation.
> - 2. **New Automation Flow**: Create a flow in the editor.
> - 3. **Scheduled and event workflows**: Review status, trigger, recent runs and cost.

In multi-agent workflows, insert upstream outputs via the UI's step-output reference picker and verify dependency ordering. Parameters declared in instructions generate runtime input fields automatically. If a referenced environment variable is reported missing, fix it in environment configuration rather than hardcoding secrets into prompts.

## Inline Automation Trial Workbench

The Flow editor embeds an **Inline Trial Workbench** directly beneath the prompt and canvas so you can iterate without leaving the editor:

- **Single-Step vs. Full-Flow Trials**: Test a single agent step in isolation or execute the entire workflow end-to-end while keeping draft edits separate from saved revisions.
- **Upstream Output Injection & Mock**: Inject or edit mocked upstream JSON/text payloads when testing downstream steps independently before connecting live triggers.
- **AI Tune Bar**: Inspect live step traces and structured outputs right inside the trial panel and invoke Platform Assistant via AI Tune to refine prompts and parameters.

> **Screenshot**: Single-agent instructions, test inputs, and output refinement
> - 1. **Single-agent instruction editor**: Write or refine the single-agent Prompt.
> - 2. **Inputs and test run**: Review or change inputs and start the test run.
> - 3. **Test output and prompt refinement**: Inspect the result, node process and sent instructions, then refine with AI if needed.

## Save Contract & Test Runs

Editing drafts and runnable workflow revisions are managed separately:

1. **Save draft or apply**: Select **Save draft** to keep edits. Once configuration and permissions are ready, select **Save and apply** to make the revision live. Saving an edit to a paused workflow does not automatically resume its triggers.
2. **Test Run**: Validate drafts or updated configs via the Inline Trial Workbench using form or JSON inputs. Test runs still validate required inputs, runtime environments, and caller permissions.

> **Test Runs Can Still Invoke Real Tools**
> While a Test Run suppresses final workflow result notifications, intermediate steps may still execute real bound tools and cause side effects. Always test against authorized POC or non-production resources.

## Adding Schedules, Webhooks & Event Triggers

#### Schedule (Cron)

Verify frequency, run time, and **timezone** together. Saved schedules preserve their stored timezone rather than silently shifting to match whichever browser opens the page later.

#### Webhook

Webhook URLs and signing secrets are generated only after a runnable configuration is saved. Signing secrets are visible solely to authorized administrators—never share screenshots containing full webhook URLs or secrets.

#### Connector Events

Select an active enterprise connector, event type, filter rules, and payload mappings. The admission layer evaluates routing and permissions before instantiating a Run. After saving, send one real sample event and verify rule persistence, event admission, and final output separately.

## Inspecting Runs & Handling Exceptions

Open individual records under **Automations → Traces** (`agents/runs`) to inspect inputs, step outputs, waiting approvals, and errors:

- **Waiting for Confirmation & Durable Suspend (`RunJournal v2`)**: Resolve pending approval prompts, OAuth waits, or multi-hour scheduled pauses inside the Run detail view; `RunJournal v2` and wall-clock scheduling preserve workflow state cleanly across sandbox sleep or pod restarts before resuming downstream steps.
- **Rerun & Cancellation**: Clicking **Rerun** after a failure or cancellation launches a **new Run** using the original inputs without overwriting old evidence. Requesting cancellation on a live Run does not automatically roll back completed external tool calls, and differs from pausing the workflow trigger.
- **Uncertain Submission States**: Inspect the existing Run record via page recovery tools before submitting duplicates. Missing or unknown cost fields indicate uncollected telemetry rather than zero spend.

To trace token consumption and latency down to individual spans, continue to [Observability, Tracing & Cost Analysis](en/features/observability.md).
