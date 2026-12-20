// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { AutopilotSession } from "../../api/generated/models";
import * as autopilotApi from "../../api/generated/autopilot/autopilot";
import { activeEdition } from "../../edition";
import { MockFusionAgentsApi } from "../../lib/fusion-agents/test/mock-api";
import * as httpApi from "../../lib/http-api";
import { FusionAgentsRoutes } from "./routes";

vi.mock("../../lib/http-api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../../lib/http-api")>();
  return {
    ...actual,
    resolveObservabilityRunByTask: vi.fn(),
    getObservabilityRun: vi.fn(),
  };
});

vi.mock("../../api/generated/autopilot/autopilot", () => ({
  autopilotAgentsList: vi.fn(),
  autopilotAgentsGet: vi.fn(),
  autopilotAgentsSave: vi.fn(),
  autopilotAgentsDelete: vi.fn(),
  autopilotAgentsPublish: vi.fn(),
  autopilotSessionsCreate: vi.fn(),
  autopilotSessionsList: vi.fn(),
  autopilotSessionsGet: vi.fn(),
  autopilotSessionsPostEvent: vi.fn(),
  getAutopilotSessionsStreamUrl: vi.fn((id: string) => `/api/v1/autopilot/sessions/${id}/stream`),
}));

class MockEventSource {
  onerror: (() => void) | null = null;
  addEventListener() {}
  close() {}
}

function renderSessionDetail(session: AutopilotSession, initialEntry?: string | { pathname: string; search?: string; state?: unknown }) {
  vi.mocked(autopilotApi.autopilotSessionsGet).mockResolvedValue({
    code: "ok",
    info: "",
    data: { session, events: [] },
  });
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const api = new MockFusionAgentsApi({ stepMs: 0 });
  return render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={[initialEntry ?? `/w/ws-1/agents/sessions/${session.id}`]}>
        <Routes>
          <Route path="/w/:workspaceId/agents/*" element={<FusionAgentsRoutes api={api} />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

const baseSession: AutopilotSession = {
  id: "sess-detail-1",
  workspaceId: "ws-1",
  agentId: "ma-1",
  agentSlug: "ops-triage",
  agentVersion: 1,
  managedRunId: "mr-1",
  channel: "console",
  status: "running",
  turnCount: 1,
  createdAt: "2026-12-06T12:00:00Z",
  updatedAt: "2026-12-06T12:00:00Z",
};

describe("ManagedSessionDetailPage thinking status", () => {
  const originalEventSource = globalThis.EventSource;

  beforeEach(() => {
    vi.clearAllMocks();
    globalThis.EventSource = MockEventSource as unknown as typeof EventSource;
  });

  afterEach(() => {
    cleanup();
    globalThis.EventSource = originalEventSource;
  });

  it("shows thinking status when session is running or queued", async () => {
    renderSessionDetail({ ...baseSession, status: "running" });
    const thinking = await screen.findByText("正在思考…");
    expect(thinking.closest('[role="status"]')).toBeTruthy();

    cleanup();
    renderSessionDetail({ ...baseSession, id: "sess-detail-queued", status: "queued" });
    const queued = await screen.findByText("正在排队等待执行…");
    expect(queued.closest('[role="status"]')).toBeTruthy();
  });

  it.each(["idle_warm", "waiting_approval", "succeeded", "failed"] as const)(
    "does not show thinking status when session status is %s",
    async (status) => {
      renderSessionDetail({
        ...baseSession,
        id: `sess-detail-${status}`,
        status,
        ...(status === "waiting_approval" ? { pendingApproval: { approvalId: "appr-1", toolName: "bash" } } : {}),
      });
      await screen.findByText("事件历史与实时流");
      expect(screen.queryByText("正在思考…")).toBeNull();
      expect(screen.queryByText("正在排队等待执行…")).toBeNull();
    },
  );

  it("supports returning to Usage with preserved filters and renders Trace waterfall or honest fallback", async () => {
    vi.mocked(httpApi.resolveObservabilityRunByTask).mockResolvedValue({
      runId: "obs-run-1",
      workspaceId: "ws-1",
      taskId: "mr-1",
      title: "运维排查",
      status: "succeeded",
      availability: "available",
      startedAt: "2026-12-06T12:00:00Z",
      detailExpiresAt: "2026-12-13T12:00:00Z",
      indexExpiresAt: "2026-12-13T12:00:00Z",
      durationMillis: 1400,
      turns: 2,
      toolCalls: 1,
      inputTokens: 1200,
      outputTokens: 300,
      estimatedCostUsd: 0.012,
    });
    vi.mocked(httpApi.getObservabilityRun).mockResolvedValue({
      run: {
        runId: "obs-run-1",
        workspaceId: "ws-1",
        taskId: "mr-1",
        title: "运维排查",
        status: "succeeded",
        availability: "available",
        startedAt: "2026-12-06T12:00:00Z",
        detailExpiresAt: "2026-12-13T12:00:00Z",
        indexExpiresAt: "2026-12-13T12:00:00Z",
        durationMillis: 1400,
        turns: 2,
        toolCalls: 1,
        inputTokens: 1200,
        outputTokens: 300,
        estimatedCostUsd: 0.012,
      },
      report: {
        overview: {
          taskId: "mr-1",
          traceId: "trace-abc-123",
          availability: "available",
          status: "succeeded",
          flowId: "ma-1",
          flowVersion: "v1",
          startedAt: "2026-12-06T12:00:00Z",
          durationMs: 1400,
          completedStages: 1,
          failedStages: 0,
          attempts: 1,
          agentTurns: 2,
          llmCalls: 1,
          toolCalls: 1,
          toolErrors: 0,
          tokens: { input: 1200, output: 300, reasoning: 0, cacheRead: 0, cacheWrite: 0 },
          cost: { available: true, calls: 1, estimatedUsd: 0.012 },
          worknodes: [],
          warnings: [],
        },
        trace: {
          taskId: "mr-1",
          traceId: "trace-abc-123",
          availability: "available",
          spans: [
            {
              id: "span-1",
              name: "llm.completion",
              status: "ok",
              startedAt: "2026-12-06T12:00:00Z",
              endedAt: "2026-12-06T12:00:01Z",
              durationMs: 1000,
              attributes: {},
              tokens: { input: 1200, output: 300, reasoning: 0, cacheRead: 0, cacheWrite: 0 },
              cost: { available: true, source: "catalog_inferred", totalUsd: 0.012 },
            },
          ],
          warnings: [],
        },
        metrics: { taskId: "mr-1", traceId: "trace-abc-123", availability: "available", series: [], warnings: [] },
        content: { taskId: "mr-1", traceId: "trace-abc-123", availability: "available", items: [], warnings: [] },
      },
    });

    renderSessionDetail(
      {
        ...baseSession,
        status: "succeeded",
        agentName: "智能对话助手",
        summary: "检查支付网关延迟",
        traceId: "trace-abc-123",
        inputTokens: 1200,
        outputTokens: 300,
        activeElapsedMs: 1400,
        model: "claude-sonnet-4",
      },
      {
        pathname: "/w/ws-1/agents/sessions/sess-detail-1",
        search: "?from=usage&tab=trace",
        state: { returnSearch: "?workload=managed_agent&period=24h" },
      },
    );

    const backLink = await screen.findByRole("link", { name: "返回 用量" });
    expect(backLink.getAttribute("href")).toBe("/w/ws-1/cowork/dashboard?workload=managed_agent&period=24h");
    expect(await screen.findByText("检查支付网关延迟")).toBeTruthy();
    if (activeEdition().capabilities.deepObservability) {
      expect((await screen.findAllByText("llm.completion")).length).toBeGreaterThanOrEqual(1);
      const openRunHref = screen.getByRole("link", { name: "在 Run 观测页打开" }).getAttribute("href");
      expect(openRunHref).toBe("/w/ws-1/observability/obs-run-1");
      expect(openRunHref).not.toContain("/observability/runs/");
    } else {
      expect(screen.getAllByText(/trace-abc-123/).length).toBeGreaterThanOrEqual(1);
    }
  });

  it("renders brand logo and localized channel label in session detail metadata", async () => {
    renderSessionDetail({
      ...baseSession,
      id: "sess-detail-feishu",
      channel: "feishu",
      status: "idle_warm",
    });

    const channelLabel = await screen.findByText("接入通道");
    const channelRow = channelLabel.parentElement;
    expect(channelRow).toBeTruthy();
    expect(channelRow?.textContent).toContain("飞书");
    expect(screen.queryByText("feishu")).toBeNull();
    const logo = channelRow?.querySelector("img");
    expect(logo).toBeTruthy();
    expect(logo?.getAttribute("aria-hidden")).toBe("true");
  });

  it("merges consecutive assistant.delta events and virtualizes lists with over 40 events", async () => {
    const events = [
      { id: "ev-1", sessionId: "sess-detail-1", seq: 1, kind: "assistant.delta", payload: { text: "Hello " }, createdAt: "2026-12-06T12:00:00Z" },
      { id: "ev-2", sessionId: "sess-detail-1", seq: 2, kind: "assistant.delta", payload: { text: "world!" }, createdAt: "2026-12-06T12:00:01Z" },
      ...Array.from({ length: 1500 }, (_, i) => ({
        id: `ev-msg-${i}`,
        sessionId: "sess-detail-1",
        seq: i + 3,
        kind: i % 2 === 0 ? "user.message" : "assistant.message",
        payload: { text: `Message item ${i}` },
        createdAt: "2026-12-06T12:01:00Z",
      })),
    ];
    vi.mocked(autopilotApi.autopilotSessionsGet).mockResolvedValue({
      code: "ok",
      info: "",
      data: { session: { ...baseSession, status: "succeeded" }, events },
    });
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    const { container } = render(
      <QueryClientProvider client={client}>
        <MemoryRouter initialEntries={["/w/ws-1/agents/sessions/sess-detail-1"]}>
          <Routes>
            <Route path="/w/:workspaceId/agents/*" element={<FusionAgentsRoutes api={api} />} />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );

    expect(await screen.findByText("Hello world!")).toBeTruthy();
    const virtualContainer = container.querySelector('[data-slot="session-events-virtual-list"]');
    expect(virtualContainer).toBeTruthy();
    const renderedRows = virtualContainer!.querySelectorAll("[data-session-event-kind]");
    expect(renderedRows.length).toBeGreaterThan(0);
    expect(renderedRows.length).toBeLessThan(80);
  });

  it("renders user-friendly summary and collapsible technical details for sandbox errorMessage", async () => {
    renderSessionDetail({
      ...baseSession,
      id: "sess-detail-err",
      status: "failed",
      errorMessage: "exClient List (status=405 code=): Method Not Allowed",
    });

    expect(await screen.findByText(/云端运行环境调度异常/)).toBeTruthy();
    expect(screen.getByText("查看技术详情")).toBeTruthy();
    expect(screen.getByText("exClient List (status=405 code=): Method Not Allowed")).toBeTruthy();
  });
});
