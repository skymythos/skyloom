import { describe, expect, it } from "vitest";
import { buildContextReport, deriveAgentUsage, deriveFileActivity } from "./context-observability";
import type { ObservabilitySpan, TaskObservabilityContent, TaskObservabilityTrace } from "./types";

const tokens = { input: 100, output: 20, reasoning: 0, cacheRead: 0, cacheWrite: 0 };
const spanCost = { available: true, source: "catalog_inferred" as const, currency: "USD", totalUsd: 0.001 };
const noCost = { available: false, source: "unknown" as const };

function span(overrides: Partial<ObservabilitySpan>): ObservabilitySpan {
  return {
    id: "span", name: "llm.call", status: "ok", workNodeId: "code", attempt: 1, sessionId: "ses-1",
    startedAt: "2026-10-23T02:00:00Z", endedAt: "2026-10-23T02:00:01Z", durationMs: 1000,
    attributes: {}, tokens, cost: noCost, ...overrides,
  };
}

const contextAttributes = (used: number, breakdown: string) => ({
  "fusion.context.used_tokens": String(used),
  "fusion.context.capacity_tokens": "200000",
  "fusion.context.breakdown": breakdown,
});

function trace(spans: ObservabilitySpan[]): TaskObservabilityTrace {
  return { taskId: "task-a", traceId: "trace-a", availability: "partial", warnings: ["来自 Task Runtime"], spans };
}

function content(items: TaskObservabilityContent["items"]): TaskObservabilityContent {
  return { taskId: "task-a", runId: "run-a", traceId: "trace-a", availability: "partial", warnings: [], items };
}

describe("buildContextReport", () => {
  it("builds requests from llm.call and attributes tools to the next request", () => {
    const report = buildContextReport({
      trace: trace([
        span({ id: "call-1", startSeq: 1, endSeq: 1, startedAt: "2026-10-23T02:00:01Z", attributes: contextAttributes(1000, "tool_results:400,messages:600") }),
        span({ id: "tool-1", name: "tool.call", toolCallId: "tool-1", startSeq: 2, endSeq: 3, startedAt: "2026-10-23T02:00:02Z", endedAt: "2026-10-23T02:00:03Z", durationMs: 1000, attributes: { "fusion.tool.name": "bash" } }),
        span({ id: "call-2", startSeq: 4, endSeq: 4, startedAt: "2026-10-23T02:00:04Z", attributes: contextAttributes(2000, "tool_results:800,messages:1200") }),
      ]),
      content: content([
        { id: "tool-req", role: "tool_request", source: "tool_request", spanId: "tool-1", sequence: 1, body: "{\"command\":\"ls\"}", sizeBytes: 20, truncated: false, capturedAt: "2026-10-23T02:00:02Z" },
        { id: "tool-res", role: "tool_result", source: "tool_result", spanId: "tool-1", sequence: 2, body: "a.ts", sizeBytes: 5, truncated: false, capturedAt: "2026-10-23T02:00:03Z" },
      ]),
    });

    expect(report.requests.map((request) => request.index)).toEqual([1, 2]);
    expect(report.requests[0].usedTokens).toBe(1000);
    expect(report.requests[0].breakdown).toEqual([
      { category: "tool_results", tokens: 400 },
      { category: "messages", tokens: 600 },
    ]);
    const tool = report.items.find((item) => item.kind === "tool");
    expect(tool?.name).toBe("bash");
    expect(tool?.body).toContain("a.ts");
    expect(report.requests[0].toolCallIds).toEqual([]);
    expect(report.requests[1].toolCallIds).toEqual(["tool-1"]);
    expect(report.coverage.totalLLMCalls).toBe(2);
    expect(report.coverage.withContext).toBe(2);
    expect(report.coverage.withBreakdown).toBe(2);
    expect(report.coverage.contentEnabled).toBe(true);
  });

  it("keeps total-only requests usable when no breakdown exists", () => {
    const report = buildContextReport({
      trace: trace([span({ id: "call-1", attributes: {
        "fusion.context.used_tokens": "900",
        "fusion.context.capacity_tokens": "200000",
      } })]),
    });
    expect(report.requests).toHaveLength(1);
    expect(report.requests[0].breakdown).toEqual([]);
    expect(report.requests[0].usedTokens).toBe(900);
    expect(report.coverage.withBreakdown).toBe(0);
    expect(report.warnings).toContain("context_breakdown_missing");
  });

  it("filters by worknode and exposes content as unavailable without the content plane", () => {
    const report = buildContextReport({
      trace: trace([
        span({ id: "call-code", workNodeId: "code", attributes: contextAttributes(100, "messages:100") }),
        span({ id: "call-test", workNodeId: "test", attributes: contextAttributes(200, "messages:200") }),
      ]),
      workNodeId: "code",
    });
    expect(report.requests).toHaveLength(1);
    expect(report.requests[0].usedTokens).toBe(100);
    expect(report.coverage.contentEnabled).toBe(false);
    expect(report.items.every((item) => !item.body)).toBe(true);
  });
});

it("marks a material context drop as an inferred compaction event", () => {
  const report = buildContextReport({
    trace: trace([
      span({ id: "call-1", startedAt: "2026-10-23T02:00:01Z", attributes: contextAttributes(12000, "messages:12000") }),
      span({ id: "call-2", startedAt: "2026-10-23T02:00:02Z", attributes: contextAttributes(4000, "messages:4000") }),
    ]),
  });
  expect(report.events).toEqual([
    { kind: "compact", at: "2026-10-23T02:00:02Z", requestId: "call-2", deltaTokens: -8000, source: "inferred" },
  ]);
});

it("prefers measured context span events over inferred drops", () => {
  const report = buildContextReport({
    trace: trace([
      span({ id: "call-1", startedAt: "2026-10-23T02:00:01Z", attributes: contextAttributes(12000, "messages:12000") }),
      span({
        id: "call-2",
        startedAt: "2026-10-23T02:00:02Z",
        attributes: contextAttributes(4000, "messages:4000"),
        events: [{ name: "context.compacted", timestamp: "2026-10-23T02:00:02Z", attributes: { "fusion.context.delta_tokens": "-8000" } }],
      }),
    ]),
  });
  expect(report.events).toEqual([
    { kind: "compact", at: "2026-10-23T02:00:02Z", requestId: "call-2", deltaTokens: -8000, source: "event" },
  ]);
});

it("associates message content through the agent.turn span before falling back to time", () => {
  const report = buildContextReport({
    trace: trace([
      span({ id: "call-1", parentId: "turn-1", startedAt: "2026-10-23T02:00:01Z", attributes: contextAttributes(1000, "messages:1000") }),
    ]),
    content: content([
      { id: "prompt", role: "prompt", source: "user_prompt", spanId: "turn-1", sequence: 1, body: "exact prompt", sizeBytes: 12, truncated: false, capturedAt: "2026-10-23T02:05:00Z" },
    ]),
  });
  expect(report.requests[0].contentIds).toContain("prompt");
  expect(report.items.find((item) => item.category === "messages")?.body).toContain("exact prompt");
});

it("associates assistant content through its model call id", () => {
  const report = buildContextReport({
    trace: trace([
      span({ id: "call-1", modelCallId: "request-1", startedAt: "2026-10-23T02:00:01Z", attributes: contextAttributes(1000, "messages:1000") }),
      span({ id: "call-2", modelCallId: "request-2", startedAt: "2026-10-23T02:00:10Z", attributes: contextAttributes(2000, "messages:2000") }),
    ]),
    content: content([
      { id: "answer", role: "response", source: "assistant_history", modelCallId: "request-1", sequence: 1, body: "from the first request", sizeBytes: 20, truncated: false, capturedAt: "2026-10-23T02:00:11Z" },
    ]),
  });
  expect(report.requests[0].contentIds).toContain("answer");
  expect(report.requests[1].contentIds).not.toContain("answer");
});

it("derives file activity only from structured tool paths and agent usage only from explicit identities", () => {
  const tool = { ...span({ id: "tool-1", name: "tool.call", toolCallId: "tool-1", attributes: { "fusion.tool.name": "read" } }) };
  const call = span({ id: "call-1", agentExecutionId: "agent-1" });
  const traceValue = trace([call, tool]);
  const request = { ...buildContextReport({ trace: traceValue }).requests[0], requestId: "call-1", usedTokens: 1000, toolCallIds: ["tool-1"] };
  const files = deriveFileActivity(traceValue, content([
    { id: "tool-req", role: "tool_request", source: "tool_request", spanId: "tool-1", sequence: 1, body: JSON.stringify({ path: "src/a.ts" }), sizeBytes: 10, truncated: false, capturedAt: "2026-10-23T02:00:01Z" },
    { id: "other", role: "tool_request", source: "tool_request", sequence: 2, body: "not json", sizeBytes: 8, truncated: false, capturedAt: "2026-10-23T02:00:01Z" },
  ]), [request]);
  expect(files).toEqual([{ path: "src/a.ts", operation: "read", requestId: "call-1", count: 1 }]);
  expect(deriveAgentUsage(traceValue, [request])).toEqual([{ agentId: "agent-1", requests: 1, usedTokens: 1000 }]);
});
