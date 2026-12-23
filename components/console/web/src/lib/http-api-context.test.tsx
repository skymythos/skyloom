// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import { operationMap } from "../api/operation-map";
import { ChatContextInspector } from "../components/chat-context-inspector";
import { ContextObservationView } from "../components/observability/context-observation-view";
import { getTaskObservabilityContext, HTTPClientError } from "./http-api";

function contextResponse(breakdown: unknown) {
  return {
    taskId: "turn-1", traceId: "trace-1", availability: "partial",
    coverage: { totalLLMCalls: 1, withContext: 1, withBreakdown: 0, withContent: 0, contentEnabled: false, contentAuthorized: false },
    requests: [{
      requestId: "call-1", index: 1, startedAt: "2026-10-23T02:00:01Z", model: "test-model",
      usedTokens: 1000, capacityTokens: 200000, breakdown,
      source: "model", provenance: "measured", toolCallIds: [], contentIds: [],
    }],
    items: [], events: [], warnings: [], total: 1, offset: 0, limit: 200,
  };
}

function serveContext(data: unknown) {
  const responses: Record<string, unknown> = {
    [operationMap["observability.runs.resolveTask"].path]: { runId: "run-1" },
    [operationMap["observability.taskContext"].path]: data,
    [operationMap["observability.taskContent"].path]: { items: [], warnings: [] },
  };
  const fetchMock = vi.fn(async (url: string, _init?: RequestInit) => {
    const path = new URL(url, "http://localhost").pathname;
    if (!(path in responses)) throw new Error(`Unexpected request: ${url}`);
    return new Response(JSON.stringify({ code: "ok", info: "", data: responses[path] }), {
      headers: { "Content-Type": "application/json" },
    });
  });
  vi.stubGlobal("fetch", fetchMock);
  return fetchMock;
}

afterEach(() => { cleanup(); vi.unstubAllGlobals(); });

describe("task context transport", () => {
  it.each([null, undefined, [], [{ category: "messages", tokens: 1000 }]])("normalizes breakdown %j at the API boundary", async (breakdown) => {
    const response = contextResponse(breakdown);
    const fetchMock = serveContext(response);
    const result = await getTaskObservabilityContext("ws", "turn-1", { workNodeId: "code", attempt: 2, limit: 200, offset: 1 });
    expect(result).toEqual({ ...response, requests: [{ ...response.requests[0], breakdown: breakdown ?? [] }] });
    expect(JSON.parse(String(fetchMock.mock.calls[0][1]?.body))).toMatchObject({
      workspaceId: "ws", taskId: "turn-1", workNodeId: "code", attempt: 2, limit: 200, offset: 1,
    });
  });

  it.each([null, undefined, []])("keeps empty requests %j usable", async (requests) => {
    serveContext({ ...contextResponse(null), requests });
    expect((await getTaskObservabilityContext("ws", "turn-1")).requests).toEqual([]);
  });

  it("preserves API errors", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => new Response(JSON.stringify({
      code: "observability.unavailable", info: "unavailable", data: null,
    }), { status: 503 })));
    await expect(getTaskObservabilityContext("ws", "turn-1")).rejects.toBeInstanceOf(HTTPClientError);
  });

  it.each([
    { compact: true, breakdown: null },
    { compact: true, breakdown: undefined },
    { compact: false, breakdown: null },
    { compact: false, breakdown: undefined },
  ])("renders total-only context through real HTTP adapters: %j", async ({ compact, breakdown }) => {
    serveContext(contextResponse(breakdown));
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <QueryClientProvider client={client}>
        <MemoryRouter>
          {compact
            ? <ChatContextInspector workspaceId="ws" taskId="turn-1" />
            : <ContextObservationView workspaceId="ws" runId="run-1" taskId="turn-1" />}
        </MemoryRouter>
      </QueryClientProvider>,
    );
    expect(await screen.findByText(/快照覆盖 1\/1 次调用/)).toBeTruthy();
    expect(screen.getAllByText(/test-model/).length).toBeGreaterThan(0);
    expect(screen.getAllByText(/1,000/).length).toBeGreaterThan(0);
    expect(screen.getByText("该请求没有可用的分项构成，仅展示总量。")).toBeTruthy();
    expect(screen.queryByText(/Unexpected Application Error/)).toBeNull();
  });
});
