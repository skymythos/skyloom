// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, useLocation } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ContextObservationView } from "./context-observation-view";
import type { ObservabilitySpan, TaskObservabilityContent, TaskObservabilityOverview, TaskObservabilityTrace } from "../../lib/types";

vi.mock("../../lib/http-api", () => ({ getTaskObservabilityContent: vi.fn(), getTaskObservabilityContext: vi.fn().mockRejectedValue(new Error("not available")) }));
const api = await import("../../lib/http-api");

const tokens = { input: 120, output: 30, reasoning: 0, cacheRead: 0, cacheWrite: 0 };
const spanCost = { available: true, source: "catalog_inferred" as const, currency: "USD", totalUsd: 0.0042 };
const noCost = { available: false, source: "unknown" as const };
const context = (used: number, breakdown: string) => ({
  "fusion.context.used_tokens": String(used),
  "fusion.context.capacity_tokens": "200000",
  "fusion.context.breakdown": breakdown,
});

const trace: TaskObservabilityTrace = {
  taskId: "task-a", traceId: "trace-a", availability: "partial",
  warnings: ["当前数据来自 Task Runtime"],
  spans: [
    {
      id: "call-1", name: "llm.call", status: "ok", workNodeId: "code", attempt: 1, sessionId: "ses-1",
      startedAt: "2026-10-23T02:00:01Z", endedAt: "2026-10-23T02:00:01Z", durationMs: 0,
      attributes: context(1000, "tool_results:400,messages:600"), tokens, cost: spanCost,
      providerId: "anthropic", modelId: "claude-sonnet", startSeq: 1, endSeq: 1,
    },
    {
      id: "tool-1", name: "tool.call", status: "ok", workNodeId: "code", attempt: 1, sessionId: "ses-1",
      toolCallId: "tool-1", startedAt: "2026-10-23T02:00:02Z", endedAt: "2026-10-23T02:00:03Z", durationMs: 1000,
      attributes: { "fusion.tool.name": "bash" }, tokens: { input: 0, output: 0, reasoning: 0, cacheRead: 0, cacheWrite: 0 }, cost: noCost,
      startSeq: 2, endSeq: 3,
    },
    {
      id: "call-2", name: "llm.call", status: "ok", workNodeId: "code", attempt: 1, sessionId: "ses-1",
      startedAt: "2026-10-23T02:00:04Z", endedAt: "2026-10-23T02:00:05Z", durationMs: 1000,
      attributes: context(2000, "tool_results:800,messages:1200"), tokens, cost: spanCost,
      providerId: "anthropic", modelId: "claude-sonnet", startSeq: 4, endSeq: 4,
    },
  ] as ObservabilitySpan[],
};

const overview: TaskObservabilityOverview = {
  taskId: "task-a", traceId: "trace-a", availability: "partial", status: "completed", flowId: "flow", flowVersion: "1",
  startedAt: "2026-10-23T02:00:00Z", endedAt: "2026-10-23T02:00:10Z", durationMs: 10000, completedStages: 1, failedStages: 0,
  attempts: 1, agentTurns: 1, llmCalls: 2, toolCalls: 1, toolErrors: 0, tokens,
  cost: { available: true, currency: "USD", estimatedUsd: 0.0042, calls: 2 }, worknodes: [], warnings: ["当前数据来自 Task Runtime"],
};

const content: TaskObservabilityContent = {
  taskId: "task-a", runId: "run-a", traceId: "trace-a", availability: "partial", warnings: [],
  items: [
    { id: "tool-req", role: "tool_request", source: "tool_request", spanId: "tool-1", sequence: 2, body: "{\"command\":\"ls\"}", sizeBytes: 20, truncated: false, capturedAt: "2026-10-23T02:00:02Z" },
    { id: "tool-res", role: "tool_result", source: "tool_result", spanId: "tool-1", sequence: 3, body: "index.ts", sizeBytes: 8, truncated: false, capturedAt: "2026-10-23T02:00:03Z" },
  ],
};

beforeEach(() => {
  vi.mocked(api.getTaskObservabilityContent).mockResolvedValue(content);
});

afterEach(() => { cleanup(); vi.clearAllMocks(); });

function LocationProbe() { const location = useLocation(); return <output data-testid="context-location">{location.search}</output>; }

function renderView(path = "/") {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={[path]}><LocationProbe />
        <ContextObservationView
          workspaceId="w1"
          runId="run-1"
          taskId="task-a"
          trace={trace}
          overview={overview}
          content={{ ...content, items: [] }}
        />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

describe("ContextObservationView", () => {
  it("renders requests from the trace without page chrome", () => {
    renderView();
    expect(screen.getByText("逐请求趋势")).toBeTruthy();
    expect(screen.getByText("请求明细")).toBeTruthy();
    expect(screen.getByText(/快照覆盖 2\/2 次调用/)).toBeTruthy();
    expect(screen.getAllByText("#1").length).toBeGreaterThan(0);
    expect(screen.getAllByText("claude-sonnet").length).toBeGreaterThan(0);
    expect(screen.getByText(/1,000 \/ 200,000/)).toBeTruthy();
    expect(screen.queryByText("上下文观测")).toBeNull();
  });

  it("loads governed content only after opening the item tab", async () => {
    renderView();
    expect(api.getTaskObservabilityContent).not.toHaveBeenCalled();
    await userEvent.click(screen.getByRole("tab", { name: "上下文明细" }));
    await waitFor(() => expect(api.getTaskObservabilityContent).toHaveBeenCalledWith("w1", "task-a"));
    const tool = await screen.findByText("bash");
    await userEvent.click(tool);
    expect(await screen.findByText(/index\.ts/)).toBeTruthy();
    expect(screen.getByText(/\{"command":"ls"\}/)).toBeTruthy();
  });

  it("switches the detail panel with the selected request", async () => {
    renderView();
    const firstRow = screen.getByRole("row", { name: /#1/ });
    await userEvent.click(firstRow);
    expect(await screen.findByRole("heading", { name: /第 1 次/ })).toBeTruthy();
    expect(screen.queryByRole("heading", { name: /第 2 次/ })).toBeNull();
  });
});

it("request selection atomically replaces the previous request and reopens its panel", async () => {
  renderView("/?request=call-2&panel=0");
  await userEvent.click(screen.getByRole("row", { name: /#1/ }));
  await waitFor(() => expect(screen.getByTestId("context-location").textContent).toBe("?request=call-1"));
  expect(await screen.findByRole("heading", { name: /第 1 次/ })).toBeTruthy();
});
