# Observability & Cost

> Review run summaries, token usage and model cost estimates. Explore collection health, execution traces and content audits in Enterprise.

> Official URL: https://skymythos.ai/docs/observability/

Both editions provide run summaries, token usage, model cost estimates and OpenTelemetry integration. Copy a trace ID from an execution record to look up the run in your tracing system.

## Observability views and Autopilot usage

Open **Observability** for execution records or **Managed Agents → Observe → Usage** to compare agents and automations.

| View | Query Scope / Route | Primary Purpose |
| --- | --- | --- |
| Overview | `observability` | Summarizes recent execution activity, success/failure rates, latency trends, and quick drill-downs |
| Executions | `?scope=runs` | Find execution summaries by workload and copy a trace ID. |
| Usage & Cost | `?scope=cost` | Breaks down input/output/cache tokens, call counts, and known spend by model and workflow surface |
| <Enterprise /> Collection | `?scope=collection` | Monitors health and ingestion status of OpenTelemetry Collectors and GreptimeDB telemetry pipelines |
| Autopilot usage | `cowork/dashboard` | Compare agent usage and [high-usage sessions](en/features/autopilot-suite/managed-sessions.md). |

## Drilling Down from Business Objects to Traces & Spans

<Enterprise /> **Execution details and content audits.** Open the session waterfall in the console to identify slow model and tool calls. You can inspect recorded content only if collection was enabled and your role permits access.

### Start from the Originating Work Object

Identify whether you are investigating a **SkyBot Turn**, a **Managed Agent Session**, an **Engineering Task (WorkNode Attempt)**, or an **Autopilot Automation Run**—never conflate IDs across these separate surfaces.

### Inspect Context & Stage Evidence

Drill down into run, worknode, and context pages to verify which knowledge passages, capabilities, and inputs entered execution.

### Trace Individual Spans

Follow the correlated OpenTelemetry `Trace` (execution evidence) and `Span` tree (individual LLM calls, tool invocations, or Unit Gate commands) to pinpoint exact timings and error payloads, consulting raw runtime Session IDs only when deep diagnostics are needed.

## Reading Token Usage & Diagnostic Signals

Use these checks to investigate an unexpected result.

- **Context Bloat**: If input tokens climb sharply across consecutive turns while outputs remain small, tighten named input bindings or switch from pasting raw files to scoped Knowledge retrieval.
- **Repeated Gate Failures**: Multiple `Attempt` retries failing on the same deterministic Unit Gate error indicate a missing constraint or environment mismatch—step in via `Targeted Resume` with targeted guidance instead of looping blindly.
- **Missing costs.** Check the model’s pricing configuration first. Unknown cost does not mean a free call.
- <Enterprise /> **Collection** shows connectivity and ingestion issues with OpenTelemetry Collector and GreptimeDB.

> **Visibility & Cost Rollup Scope**
> Members see only authorized runs. Enterprise roles can grant access to metrics, traces, and run content separately. See [team settings](en/features/administration.md) and [roles and permissions](en/features/roles-permissions.md) for member usage and cost analysis.
