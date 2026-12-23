# Case 9: Integrating Managed Agents via OpenAPI & Compat APIs

> Integrate external portals and toolchains with Managed Agents using workspace-scoped OpenAPI Keys, Native or OpenAI/Anthropic compat endpoints, per-caller memory isolation, SSE streams, and Unified Usage tracking.

> Official URL: https://skymythos.ai/docs/practice-managed-agents-openapi/

A support portal can start an agent session, receive live events and route tool approvals to an authorized reviewer. See [Harness OpenAPI](en/openapi/index.md) for request fields and commands you can copy.

## Choosing the Right Endpoint

Open **Overview → Channels → OpenAPI** on the agent detail page and select **Configure**. Once enabled and published, the agent can serve callers through three endpoints (see [Managed Agents](en/features/autopilot-suite/autopilot.md)):

| Protocol Option | Endpoint Path | Best For |
| --- | --- | --- |
| **Native Autopilot Sessions API** | `POST /api/v1/autopilot/agents/{slug}/sessions` | Recommended for custom backends needing full access to `callerId` isolation, `waiting_approval` states, and `expectedWaitRevision` approvals |
| **OpenAI-Compatible Intake** | `POST /api/autopilot/compat/openai/v1/agents/sessions` | Existing callers built around OpenAI-style session creation and streaming loops |
| **Anthropic-Compatible Intake** | `POST /api/autopilot/compat/anthropic/v1/sessions` | Existing toolchains speaking Anthropic Sessions/Events while sharing SkyMythos sandboxes and traces |

## Step-by-Step Integration Guide

### 1. Issue Least-Privilege OpenAPI Keys per Environment

  Open **Team → OpenAPI Keys** (see [OpenAPI Keys](en/features/openapi-keys.md)) and create separate keys for staging and production services:
  - Grant only the Autopilot session and read scopes required by the caller—never share full workspace admin keys across external integrations;
  - Inject keys strictly from backend services or API gateways; never bundle keys into browser client code;
  - Name keys after the calling service (for example, `prod-ticket-portal`) for fast revocation and auditability.

> **Screenshot**: OpenAPI Keys: issue isolated, scope-limited keys per environment and calling application
> - 1. **Team → OpenAPI Keys**: Open key management from Team navigation.
> - 2. **Create an OpenAPI key**: Choose the required permission scopes and resources.
> - 3. **Key inventory**: Review scopes, status, usage and expiry.

### 2. Isolate State & Memory with `callerId`

When creating a native session, set **`callerId`** to a stable identifier verified by the backend, such as a tenant-qualified user ID. Bind the returned `data.id` to the user and ticket. For follow-ups, verify ownership and pass the session ID in the [event path](en/openapi/index.md).
- Enable `keepPerUserHistory` to separate personal memory by caller. Your backend must still check who can view sessions, read events and submit approvals.
- **Review `extractSharedInsights` carefully**: Enable cross-session insight extraction only for internal ops teams after privacy review; leave it off for external customer or multi-tenant workloads.

### 3. Stream SSE Events & Handle `expectedWaitRevision` Approvals

Subscribe to the session's SSE event stream during active turns:
- If a session sleeps as `idle_warm` or `idle_cold`, sending the next turn to the same `sessionId` restores prior context automatically without resending full transcripts;
- When a tool hits an `Ask` policy and enters `waiting_approval`, display the tool name, arguments, and `waitRevision` in your own UI, then submit the decision with **`expectedWaitRevision`** so concurrent approvals cannot trigger duplicate execution.

### 4. Monitor Spend & Latency in Autopilot Usage

  After launch, open **`Managed Agents → Observe → Usage`** (`cowork/dashboard`) and switch to the **`Managed Agents`** view:
  - Track total tokens, estimated model spend, and pending approvals across `24h`, `7d`, and `30d` windows per agent;
  - Open a high-usage session and check token usage and elapsed time. Return to Usage to keep your filters.
  - <Enterprise /> Check the trace waterfall for repeated MCP calls or slow model requests.

> **Screenshot**: Managed Agents → Usage: track OpenAPI token consumption, estimated spend, and outlier sessions by Managed Agent
> - 1. **Workload and time filters**: Choose all Autopilot, Managed Agents or Automations and a time range.
> - 2. **Unified usage metrics**: Review total tokens, estimated cost, sessions and runs.
> - 3. **High-usage sessions and agents**: Review session and agent usage. Enterprise also shows a trace waterfall.

## Production Integration Checklist

- [ ] **Secret hygiene**: Each service uses its own server-side OpenAPI Key stored outside client bundles.
- [ ] Create a session with each of two users. Verify that the portal denies each user access to the other user’s sessions and approvals.
- [ ] **Pinned release**: Production traffic points to a `pinned` release version while prompt/MCP changes test against staging first.
- [ ] Save the session ID and, when available, `data.session.traceId` from the session detail for troubleshooting.
