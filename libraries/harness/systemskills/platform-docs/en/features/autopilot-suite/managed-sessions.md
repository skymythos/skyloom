# Sessions & Usage

> Operate multi-turn stateful cloud sessions in Managed Agents → Sessions and the Unified Usage Dashboard, including warm/cold resume, inline MCP Ask tool approvals, and Enterprise trace waterfalls.

> Official URL: https://skymythos.ai/docs/managed-sessions/

Inside **Autopilot**, every live **Managed Agent** can serve hundreds of concurrent, multi-turn stateful conversations across callers and channels—modeled as **Managed Agent Sessions (`DomainSession`)**. SkyMythos unifies each session's durable state snapshot, event timeline, MCP approval gates (`waitRevision`), token metrics, and OpenTelemetry `Trace` inside a single closed loop.

## What Is a Managed Agent Session?

Unlike one-off stateless script executions, a Managed Agent Session preserves multi-turn context, sandbox bindings, and durable pause/resume per caller (`callerId`) across four intake channels:

| Channel | Entry Point | Isolation & Routing Semantics |
| --- | --- | --- |
| `OpenAPI` | Native Session API / OpenAI Agents / Anthropic Compat endpoints | Created and driven under scoped OpenAPI Keys with multi-turn event intake |
| `IM Bot (im:<provider>)` | Feishu, Lark, Slack, WeCom, and DingTalk channels | Isolates history per caller via `keepPerUserHistory` and 1:1 IM identity links |
| `Console` | **Start session** dialog inside `Managed Agents → Sessions` | Tests published agent versions against explicit runtime environments directly in UI |
| `Sandbox` | Delegated sessions invoked inside sandboxed execution flows | Shares managed environment pinning and end-to-end observability |

## Session Lifecycle & State Machine

Open **`Managed Agents → Sessions`** (`agents/sessions`) to filter sessions across active, pending-approval, sleeping, and terminal states:

| State | Meaning & Resume Behavior | Recommended Operator Action |
| --- | --- | --- |
| `queued` | Initial or follow-up turn queued awaiting sandbox capacity | Wait for scheduling without submitting duplicates |
| `running` | Actively reasoning or executing approved tools inside the sandbox | Watch live events via SSE in Session detail |
| `idle_warm` | Turn complete; held in **warm sleep** for low-latency follow-ups | Send another turn (`user.message`) to resume immediately |
| `idle_cold` | Inactivity timeout reached; compute released with state saved as **cold snapshot** | Any new follow-up message wakes and restores session state cleanly |
| `waiting_approval` | Hit an MCP **`Ask`** policy gate; sandbox released compute awaiting decision | Click **Approve** or **Deny** in Session detail to resume immediately |
| `waiting` | Waiting for an external async dependency or callback | Hold until resolved |
| `completed` / `succeeded` / `failed` / `canceled` | Terminal states | Inspect conversation history and token metrics |

> **Screenshot**: Managed Agents → Sessions: filter and inspect multi-turn stateful sessions across IM, OpenAPI, and Console channels
> - 1. **Managed Agents → Sessions**: Open the workspace session list from Managed Agents.
> - 2. **Start session and filters**: Filter by status or Agent, or start a test session.
> - 3. **Sessions and Trace**: Review status, turns and tokens. Enterprise adds trace links.

## Session Detail, Inline Tool Approvals & Trace Waterfall

Select any row to open **`Managed Agents → Sessions → Session detail`** (`agents/sessions/:sessionId`):

- **KPI Strip & Metadata Binding**: View total tokens (input, output, cache reads/writes), turns, active elapsed duration, model, plus pinned `environmentId`, `imageDigest`, `managedRunId`, `traceId`, and `waitRevision`.
- **Inline MCP `Ask` Approval Panel**: Whenever a tool call matches an `Ask` gate policy, the session suspends cleanly without wasting sandbox compute and surfaces an approval panel displaying the tool name, approval ID, and arguments. Decisions validate `expectedWaitRevision` and resume downstream execution right after clicking **Approve** or **Deny**.
- **Session timeline and follow-up messages**
  1. **Conversation & tools**: Chronological timeline of user messages, tool calls, tool results, assistant replies, and live SSE stream events—plus an inline composer to wake `idle_warm` or `idle_cold` sessions.
  2. <Enterprise /> **Trace waterfall** links model and tool calls by `managedRunId` and opens [execution details](en/features/observability.md). Community shows a token and timing summary. Enterprise also shows this summary while spans are pending.
  3. **Raw event JSON**: Inspect verbatim serialized payloads during integration debugging.

If a session fails, read the error summary and expand **Technical details** to investigate tool authorization, model, or runtime problems. Remove credentials and personal data before sharing details. If an IM conversation asks for personal authorization, follow the account binding and connection prompts, then return to the conversation and ask again.

> **Screenshot**: Session detail: audit metadata bindings, resolve MCP Ask tool approvals, and switch into trace waterfall (Enterprise)
> - 1. **Session and runtime**: Review the Agent version, channel, environment and Trace identifiers.
> - 2. **Pending MCP tool approval**: Review the tool and arguments before approving or denying.
> - 3. **Conversation and diagnostics**: Switch between conversation and tools, trace waterfall (Enterprise) and raw JSON.

## Unified Autopilot Usage Dashboard (`cowork/dashboard`)

Open **`Managed Agents → Observe → Usage`** (`cowork/dashboard`) for unified token, cost, and run health across **Managed Agents** and **Automations**:

1. **Workload & Time-Window Filters**: Switch across **`All Autopilot`**, **`Managed Agents`**, and **`Automations`**, filtering by target agent, model, and period (`24h`, `7d`, `30d`).
2. **Unified KPI Strip**: Track total tokens, estimated model cost, Managed Sessions count (with pending approval / active counts), and Automation run totals and success rate.
3. **High-usage sessions.** Select an agent and open a session to check tokens and duration. Enterprise also provides the trace waterfall. Return to Usage with your filters intact (`from=usage`).

> **Screenshot**: Managed Agents → Usage (`cowork/dashboard`): unified tokens, cost, high-usage Sessions, and Automation trends
> - 1. **Workload and time filters**: Choose all Autopilot, Managed Agents or Automations and a time range.
> - 2. **Unified usage metrics**: Review total tokens, estimated cost, sessions and runs.
> - 3. **High-usage sessions and agents**: Review session and agent usage. Enterprise also shows a trace waterfall.

For workspace-wide OpenTelemetry pipeline configuration and cost attribution across all surfaces, see [Observability & Cost](en/features/observability.md). For production rollout checklists, check [Case 8: Running a 7×24 Enterprise IM Ops Agent](en/practice-cases/practice-managed-agents-im.md) and [Case 9: Integrating Managed Agents via OpenAPI & Compat APIs](en/practice-cases/practice-managed-agents-openapi.md).
