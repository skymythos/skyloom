// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ChatContextInspector } from "./chat-context-inspector";
import type { ContextReport } from "../lib/context-observability";

vi.mock("../lib/http-api", () => ({
  resolveObservabilityRunByTask: vi.fn(),
  getTaskObservabilityContext: vi.fn(),
  getTaskObservabilityContent: vi.fn(),
}));
const api = await import("../lib/http-api");

const report: ContextReport = {
  taskId: "turn-1",
  traceId: "trace-1",
  availability: "partial",
  coverage: { totalLLMCalls: 1, withContext: 1, withBreakdown: 1, withContent: 0, contentEnabled: false, contentAuthorized: false },
  requests: [{
    requestId: "call-1", index: 1, startedAt: "2026-10-23T02:00:01Z", model: "claude-sonnet",
    usedTokens: 1000, capacityTokens: 200000, breakdown: [{ category: "messages", tokens: 1000 }],
    source: "model", provenance: "measured", toolCallIds: [], contentIds: [],
  }],
  items: [{ id: "call-1-messages", requestId: "call-1", kind: "message", category: "messages", name: "messages", tokens: 1000, provenance: "estimated" }],
  events: [],
  warnings: [],
  total: 1, offset: 0, limit: 50,
};

beforeEach(() => {
  vi.mocked(api.resolveObservabilityRunByTask).mockResolvedValue({ runId: "run-1" } as never);
  vi.mocked(api.getTaskObservabilityContext).mockResolvedValue(report);
  vi.mocked(api.getTaskObservabilityContent).mockResolvedValue({ taskId: "turn-1", traceId: "trace-1", availability: "partial", items: [], warnings: [] });
});

afterEach(() => { cleanup(); vi.clearAllMocks(); });

describe("ChatContextInspector", () => {
  it("loads the current turn context through the task-context endpoint", async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <QueryClientProvider client={client}>
        <MemoryRouter>
          <ChatContextInspector workspaceId="ws" taskId="turn-1" />
        </MemoryRouter>
      </QueryClientProvider>,
    );
    expect(await screen.findByText(/快照覆盖 1\/1 次调用/)).toBeTruthy();
    expect(screen.getByText(/claude-sonnet/)).toBeTruthy();
    expect(api.resolveObservabilityRunByTask).toHaveBeenCalledWith("ws", "turn-1");
    expect(api.getTaskObservabilityContext).toHaveBeenCalledWith("ws", "turn-1", expect.objectContaining({ limit: 200 }));
  });

  it("shows an explicit empty state without a turn id", async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <QueryClientProvider client={client}>
        <MemoryRouter>
          <ChatContextInspector workspaceId="ws" />
        </MemoryRouter>
      </QueryClientProvider>,
    );
    expect(await screen.findByText(/本轮暂无上下文遥测/)).toBeTruthy();
  });
});
