// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { AutopilotManagedAgent, AutopilotSession, AutopilotSessionEvent } from "../../api/generated/models";
import * as autopilotApi from "../../api/generated/autopilot/autopilot";
import { MockFusionAgentsApi } from "../../lib/fusion-agents/test/mock-api";
import { FusionAgentsRoutes } from "./routes";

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
  static instances: MockEventSource[] = [];
  listeners = new Map<string, Set<(ev: MessageEvent<string>) => void>>();
  closed = false;
  onerror: (() => void) | null = null;
  constructor(public url: string) {
    MockEventSource.instances.push(this);
  }
  addEventListener(type: string, cb: (ev: MessageEvent<string>) => void) {
    const set = this.listeners.get(type) ?? new Set();
    set.add(cb);
    this.listeners.set(type, set);
  }
  emit(type: string, data: unknown) {
    const ev = { data: JSON.stringify(data), lastEventId: "1" } as MessageEvent<string>;
    for (const cb of this.listeners.get(type) ?? []) cb(ev);
  }
  close() {
    this.closed = true;
  }
}

function renderSessionsRoute(initialPath: string) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const api = new MockFusionAgentsApi({ stepMs: 0 });
  return render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={[initialPath]}>
        <Routes>
          <Route path="/w/:workspaceId/agents/*" element={<FusionAgentsRoutes api={api} />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

describe("Managed Sessions pages", () => {
  const originalEventSource = globalThis.EventSource;

  beforeEach(() => {
    vi.clearAllMocks();
    MockEventSource.instances = [];
    globalThis.EventSource = MockEventSource as unknown as typeof EventSource;
  });

  afterEach(() => {
    cleanup();
    globalThis.EventSource = originalEventSource;
  });

  it("lists sessions and starts a new session from dialog", async () => {
    const published: AutopilotManagedAgent = {
      id: "ma-1",
      workspaceId: "ws-1",
      slug: "ops-triage",
      name: "运维分诊",
      sourceMode: "direct",
      revision: 1,
      publishedVersion: 2,
      hasDraftChanges: false,
      memory: {},
      channels: { openApiEnabled: true },
      createdAt: "2026-12-04T10:00:00Z",
      updatedAt: "2026-12-04T10:00:00Z",
    };
    const existing: AutopilotSession = {
      id: "sess-1",
      workspaceId: "ws-1",
      agentId: "ma-1",
      agentSlug: "ops-triage",
      agentVersion: 2,
      managedRunId: "mr-1",
      channel: "console",
      status: "idle_warm",
      turnCount: 1,
      createdAt: "2026-12-04T10:00:00Z",
      updatedAt: "2026-12-04T10:00:00Z",
    };
    const created: AutopilotSession = { ...existing, id: "sess-2" };

    vi.mocked(autopilotApi.autopilotAgentsList).mockResolvedValue({ code: "ok", info: "", data: [published], total: 1 });
    vi.mocked(autopilotApi.autopilotSessionsList).mockResolvedValue({ code: "ok", info: "", data: [existing], total: 1 });
    vi.mocked(autopilotApi.autopilotSessionsCreate).mockResolvedValue({ code: "ok", info: "", data: created });
    vi.mocked(autopilotApi.autopilotSessionsGet).mockResolvedValue({ code: "ok", info: "", data: { session: created, events: [] } });

    const user = userEvent.setup();
    renderSessionsRoute("/w/ws-1/agents/sessions");

    expect(await screen.findByRole("heading", { name: "Sessions", level: 1 })).toBeTruthy();
    expect(await screen.findByText("sess-1")).toBeTruthy();

    await user.click(screen.getByRole("button", { name: "发起测试会话" }));
    const dialog = await screen.findByRole("dialog", { name: "发起新的托管会话" });
    await user.type(within(dialog).getByLabelText("首轮消息"), "检查最新Pod日志");
    await user.click(within(dialog).getByRole("button", { name: "启动会话" }));

    await waitFor(() =>
      expect(autopilotApi.autopilotSessionsCreate).toHaveBeenCalledWith("ops-triage", {
        workspaceId: "ws-1",
        initialMessage: "检查最新Pod日志",
        channel: "console",
        agentVersion: undefined,
      }),
    );
    expect(await screen.findByRole("heading", { name: /Session 详情/, level: 1 })).toBeTruthy();
  });

  it("handles tool approval, follow-up user turn, and SSE live frames in detail page", async () => {
    const waitingSession: AutopilotSession = {
      id: "sess-9",
      workspaceId: "ws-1",
      agentId: "ma-1",
      agentSlug: "ops-triage",
      agentVersion: 1,
      managedRunId: "mr-9",
      channel: "console",
      status: "waiting_approval",
      turnCount: 1,
      waitRevision: 3,
      pendingApproval: { approvalId: "ap-77", toolName: "restart_pod", argsSummary: '{"pod":"api-1"}' },
      createdAt: "2026-12-04T10:00:00Z",
      updatedAt: "2026-12-04T10:00:00Z",
    };
    const events: AutopilotSessionEvent[] = [
      { id: "ev-1", sessionId: "sess-9", seq: 1, kind: "user.message", payload: { text: "重启异常Pod" }, createdAt: "2026-12-04T10:00:00Z" },
    ];
    vi.mocked(autopilotApi.autopilotSessionsGet).mockResolvedValue({ code: "ok", info: "", data: { session: waitingSession, events } });
    vi.mocked(autopilotApi.autopilotSessionsPostEvent).mockResolvedValue({
      code: "ok",
      info: "",
      data: { ...waitingSession, status: "running", pendingApproval: undefined },
    });

    const user = userEvent.setup();
    renderSessionsRoute("/w/ws-1/agents/sessions/sess-9");

    expect(await screen.findByText("restart_pod")).toBeTruthy();
    await user.type(screen.getByLabelText("审批说明（可选）"), "确认安全重启");
    await user.click(screen.getByRole("button", { name: "批准放行" }));

    await waitFor(() =>
      expect(autopilotApi.autopilotSessionsPostEvent).toHaveBeenCalledWith("sess-9", {
        workspaceId: "ws-1",
        type: "tool.approval",
        approvalId: "ap-77",
        expectedWaitRevision: 3,
        approved: true,
        reason: "确认安全重启",
      }),
    );

    await user.type(screen.getByLabelText("继续发送下一轮消息"), "确认状态");
    await user.click(screen.getByRole("button", { name: "发送消息" }));
    await waitFor(() =>
      expect(autopilotApi.autopilotSessionsPostEvent).toHaveBeenCalledWith("sess-9", {
        workspaceId: "ws-1",
        type: "user.message",
        text: "确认状态",
      }),
    );

    const es = MockEventSource.instances[0];
    expect(es?.url).toBe("/api/v1/autopilot/sessions/sess-9/stream");
    act(() => {
      es.emit("assistant.delta", { text: "Pod 已恢复健康" });
      es.emit("run.terminal", { status: "succeeded" });
    });
    expect(await screen.findByText(/Pod 已恢复健康/)).toBeTruthy();
    expect(es.closed).toBe(true);
  });

  it("displays resolved Agent name instead of raw ID, quick status chips, and agent filter banner", async () => {
    const agent: AutopilotManagedAgent = {
      id: "ma_9155962abd73c4b4",
      workspaceId: "ws-1",
      slug: "ma_9155962abd73c4b4",
      name: "智能对话助手",
      sourceMode: "direct",
      revision: 1,
      publishedVersion: 2,
      hasDraftChanges: false,
      memory: {},
      channels: { openApiEnabled: true },
      createdAt: "2026-12-04T10:00:00Z",
      updatedAt: "2026-12-04T10:00:00Z",
    };
    const waiting: AutopilotSession = {
      id: "sess-wait",
      workspaceId: "ws-1",
      agentId: "ma_9155962abd73c4b4",
      agentSlug: "ma_9155962abd73c4b4",
      agentName: "智能对话助手",
      agentVersion: 2,
      managedRunId: "mr-wait",
      summary: "排查线上订单超时告警",
      channel: "im",
      callerId: "ou_ops_1",
      status: "waiting_approval",
      turnCount: 4,
      inputTokens: 1500,
      outputTokens: 900,
      createdAt: "2026-12-06T10:00:00Z",
      updatedAt: "2026-12-06T10:05:00Z",
    };
    const done: AutopilotSession = {
      ...waiting,
      id: "sess-done",
      summary: "生成每日巡检汇总",
      status: "succeeded",
      turnCount: 2,
    };

    vi.mocked(autopilotApi.autopilotAgentsList).mockResolvedValue({ code: "ok", info: "", data: [agent], total: 1 });
    vi.mocked(autopilotApi.autopilotSessionsList).mockResolvedValue({ code: "ok", info: "", data: [waiting, done], total: 2 });

    const user = userEvent.setup();
    renderSessionsRoute("/w/ws-1/agents/sessions?agentId=ma_9155962abd73c4b4");

    expect(await screen.findByText("正在查看 智能对话助手 的历史会话（共 2 条）")).toBeTruthy();
    expect(screen.getByRole("link", { name: "查看该 Agent 用量" }).getAttribute("href")).toBe("/w/ws-1/cowork/dashboard?workload=managed_agent&targetId=ma_9155962abd73c4b4");
    expect(screen.getByText("排查线上订单超时告警")).toBeTruthy();
    expect(screen.getAllByText("智能对话助手").length).toBeGreaterThanOrEqual(2);
    expect(screen.queryByText("ma_9155962abd73c4b4")).toBeNull();

    const quickGroup = screen.getByRole("group", { name: "会话状态" });
    await user.click(within(quickGroup).getByRole("button", { name: /等待工具审批/ }));
    expect(screen.getByText("排查线上订单超时告警")).toBeTruthy();
    expect(screen.queryByText("生成每日巡检汇总")).toBeNull();
  });

  it("renders brand logo and localized channel label for IM provider sessions such as feishu", async () => {
    const feishuSession: AutopilotSession = {
      id: "sess-feishu",
      workspaceId: "ws-1",
      agentId: "ma-1",
      agentSlug: "ops-triage",
      agentName: "智能对话助手",
      agentVersion: 1,
      managedRunId: "mr-feishu",
      summary: "飞书群聊触发会话",
      channel: "feishu",
      status: "idle_warm",
      turnCount: 2,
      createdAt: "2026-12-06T10:00:00Z",
      updatedAt: "2026-12-06T10:05:00Z",
    };

    vi.mocked(autopilotApi.autopilotAgentsList).mockResolvedValue({ code: "ok", info: "", data: [], total: 0 });
    vi.mocked(autopilotApi.autopilotSessionsList).mockResolvedValue({ code: "ok", info: "", data: [feishuSession], total: 1 });

    renderSessionsRoute("/w/ws-1/agents/sessions");

    const row = (await screen.findByText("飞书群聊触发会话")).closest("tr");
    expect(row).toBeTruthy();
    expect(within(row!).getByText("飞书")).toBeTruthy();
    expect(within(row!).queryByText("feishu")).toBeNull();
    const logo = row!.querySelector("img");
    expect(logo).toBeTruthy();
    expect(logo?.getAttribute("aria-hidden")).toBe("true");
  });
});
