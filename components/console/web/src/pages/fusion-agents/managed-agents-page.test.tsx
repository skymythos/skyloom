// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { AutopilotManagedAgent } from "../../api/generated/models";
import * as autopilotApi from "../../api/generated/autopilot/autopilot";
import { AUTH_ME_QUERY_KEY } from "../../lib/auth-api";
import { MockFusionAgentsApi } from "../../lib/fusion-agents/test/mock-api";
import { FusionAgentsRoutes } from "./routes";

vi.mock("../../api/generated/autopilot/autopilot", () => ({
  autopilotAgentsList: vi.fn(),
  autopilotAgentsGet: vi.fn(),
  autopilotAgentsSave: vi.fn(),
  autopilotAgentsBindIM: vi.fn(),
  autopilotAgentsSetIMState: vi.fn(),
  autopilotAgentsUnbindIM: vi.fn(),
  autopilotAgentsDelete: vi.fn(),
  autopilotAgentsPublish: vi.fn(),
  autopilotAgentsPublishPreview: vi.fn(),
  autopilotAgentUsageList: vi.fn(),
  autopilotPublishedAgentsList: vi.fn(),
  autopilotAgentReleaseAvailabilitySet: vi.fn(),
  autopilotSessionsCreate: vi.fn(),
  autopilotSessionsList: vi.fn(),
  autopilotSessionsGet: vi.fn(),
  autopilotSessionsPostEvent: vi.fn(),
  getAutopilotSessionsStreamUrl: vi.fn((id: string) => `/api/v1/autopilot/sessions/${id}/stream`),
}));

vi.mock("../../lib/colleague-api", () => ({
  colleagueApi: {
    list: vi.fn().mockResolvedValue({
      items: [{ id: "emp-billing", name: "财务查账专员", responsibility: "负责重点客户账单核对", kind: "professional", status: "ready", lifecycle: "active", revision: 3, reasons: [] }],
      total: 1,
      page: 1,
      size: 100,
    }),
  },
}));

function sampleAgent(overrides: Partial<AutopilotManagedAgent> = {}): AutopilotManagedAgent {
  return {
    id: "ma-1",
    workspaceId: "ws-1",
    slug: "ops-triage",
    name: "财务查账服务",
    responsibility: "自动核对重点客户账单",
    sourceMode: "employee",
    employeeRefId: "emp-billing",
    revision: 1,
    publishedVersion: 1,
    hasDraftChanges: false,
    mcpBindings: [{ mcpId: "mcp-ops", credentialMode: "workspace", toolPolicies: { restart_pod: "ask" } }],
    triggers: [
      { id: "trg-1", name: "每日逾期对账晨报", kind: "schedule", enabled: true, cronExpr: "0 9 * * *", timezone: "Asia/Shanghai", prompt: "生成逾期对账汇总" },
      { id: "trg-2", name: "ERP 回款入账自动核销", kind: "webhook", enabled: true, eventTopic: "erp.payment.received", prompt: "核对回款尾差" },
    ],
    memory: { keepPerUserHistory: true, extractSharedInsights: false },
    channels: {
      openApiEnabled: true,
      imEnabled: true,
      imBindings: [{ connectionId: "aim-1", provider: "feishu", enabled: true, botName: "@财务查账助手", updatedAt: "2026-12-04T10:00:00Z" }],
    },
    createdBy: "u-owner",
    createdAt: "2026-12-04T10:00:00Z",
    updatedAt: "2026-12-04T10:00:00Z",
    ...overrides,
  };
}

function renderAgentsRoute(initialPath: string) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  client.setQueryData(AUTH_ME_QUERY_KEY, {
    userId: "u-owner",
    displayName: "Owner",
    platformRole: "member",
    workspaceMemberships: [{ workspaceId: "ws-1", role: "member" }],
  });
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

describe("Managed Agents pages", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(autopilotApi.autopilotAgentUsageList).mockResolvedValue({ code: "ok", info: "", data: [], total: 0 });
    vi.mocked(autopilotApi.autopilotPublishedAgentsList).mockResolvedValue({ code: "ok", info: "", data: [] });
    vi.mocked(autopilotApi.autopilotSessionsList).mockResolvedValue({ code: "ok", info: "", data: [], total: 0 });
  });

  afterEach(() => {
    cleanup();
  });

  it("renders lightweight empty state without avatar or duplicate create button when list is empty", async () => {
    vi.mocked(autopilotApi.autopilotAgentsList).mockResolvedValue({ code: "ok", info: "", data: [], total: 0 });
    const { container } = renderAgentsRoute("/w/ws-1/agents/managed");

    expect(await screen.findByText("还没有托管代理")).toBeTruthy();
    const emptyBlock = container.querySelector('[data-view="empty"]') as HTMLElement;
    expect(emptyBlock).toBeTruthy();
    expect(emptyBlock.querySelector("[data-avatar-identity]")).toBeNull();
    expect(within(emptyBlock).queryByRole("button")).toBeNull();
    expect(screen.getAllByRole("button", { name: "新建托管代理" })).toHaveLength(1);
  });

  it("renders versionless Managed Agents list with Employee carrier and unified trigger pills, and deletes with confirmation", async () => {
    let store = [
      sampleAgent(),
      sampleAgent({
        id: "ma-2",
        slug: "setup-helper",
        name: "待配置服务",
        sourceMode: "direct",
        employeeRefId: undefined,
        publishedVersion: undefined,
        triggers: [],
        channels: { openApiEnabled: false, imEnabled: false, imBindings: [] },
      }),
    ];
    vi.mocked(autopilotApi.autopilotAgentsList).mockImplementation(async () => ({ code: "ok", info: "", data: store, total: store.length }));
    vi.mocked(autopilotApi.autopilotAgentsDelete).mockImplementation(async (agentId) => {
      store = store.filter((a) => a.id !== agentId);
      return { code: "ok", info: "", data: { deleted: true } };
    });

    const user = userEvent.setup();
    renderAgentsRoute("/w/ws-1/agents/managed");

    expect(await screen.findByRole("heading", { name: "托管代理", level: 1 })).toBeTruthy();
    expect(await screen.findByText("财务查账服务")).toBeTruthy();
    expect(await screen.findByText("@财务查账专员")).toBeTruthy();
    expect(screen.getByText("@财务查账助手")).toBeTruthy();
    expect(screen.getByText("每日逾期对账晨报")).toBeTruthy();
    expect(screen.getByText("ERP 回款入账自动核销")).toBeTruthy();
    expect(screen.queryByText(/已发布 v/)).toBeNull();
    expect(screen.getByText("待完善")).toBeTruthy();

    await user.click(screen.getByRole("button", { name: "操作 财务查账服务" }));
    await user.click(await screen.findByRole("menuitem", { name: "删除" }));
    const dialog = await screen.findByRole("dialog", { name: "删除 Managed Agent" });
    await waitFor(() => expect(within(dialog).getByRole("button", { name: "确认删除" })).toHaveProperty("disabled", false));
    await user.click(within(dialog).getByRole("button", { name: "确认删除" }));

    await waitFor(() => expect(autopilotApi.autopilotAgentsDelete).toHaveBeenCalledWith("ma-1", { workspaceId: "ws-1" }));
    await waitFor(() => expect(screen.queryByText("财务查账服务")).toBeNull());
  });

  it("creates a Managed Agent directly on the zero-modal Detail view by selecting an Employee card without separate draft/publish steps", async () => {
    const created = sampleAgent({ id: "ma-new", slug: "ma-new", name: "财务查账专员" });
    vi.mocked(autopilotApi.autopilotAgentsSave).mockResolvedValue({ code: "ok", info: "", data: created });
    vi.mocked(autopilotApi.autopilotAgentsGet).mockResolvedValue({ code: "ok", info: "", data: created });

    const user = userEvent.setup();
    renderAgentsRoute("/w/ws-1/agents/managed/new");

    expect(await screen.findByRole("heading", { name: "新建托管代理", level: 1 })).toBeTruthy();
    expect(screen.queryByRole("heading", { name: "你想创建一个什么样的 Managed Agent？", level: 2 })).toBeNull();
    expect(screen.queryByLabelText("服务 Slug")).toBeNull();

    const empCard = await screen.findByRole("radio", { name: /@财务查账专员/ });
    await user.click(empCard);
    expect((screen.getByLabelText("显示名称") as HTMLInputElement).value).toBe("财务查账专员");

    await user.click(screen.getByRole("button", { name: "创建托管代理" }));

    await waitFor(() =>
      expect(autopilotApi.autopilotAgentsSave).toHaveBeenCalledWith(
        expect.objectContaining({
          agent: expect.objectContaining({
            sourceMode: "employee",
            employeeRefId: "emp-billing",
            name: "财务查账专员",
          }),
        }),
      ),
    );
    expect(await screen.findByRole("tab", { name: /触发器/ })).toBeTruthy();
    expect(autopilotApi.autopilotAgentsPublish).not.toHaveBeenCalled();
  });

  it("shows session counts and usage drill-down shortcuts on Managed Agent rows", async () => {
    vi.mocked(autopilotApi.autopilotAgentsList).mockResolvedValue({
      code: "ok",
      info: "",
      data: [sampleAgent()],
      total: 1,
    });
    vi.mocked(autopilotApi.autopilotSessionsList).mockResolvedValue({
      code: "ok",
      info: "",
      data: [
        {
          id: "sess-1",
          workspaceId: "ws-1",
          agentId: "ma-1",
          agentSlug: "ops-triage",
          agentVersion: 1,
          managedRunId: "mr-1",
          channel: "im:feishu",
          status: "waiting_approval",
          turnCount: 3,
          inputTokens: 1200,
          outputTokens: 800,
          createdAt: "2026-12-06T09:00:00Z",
          updatedAt: "2026-12-06T10:00:00Z",
        },
        {
          id: "sess-2",
          workspaceId: "ws-1",
          agentId: "ma-1",
          agentSlug: "ops-triage",
          agentVersion: 1,
          managedRunId: "mr-2",
          channel: "schedule",
          status: "succeeded",
          turnCount: 2,
          inputTokens: 700,
          outputTokens: 500,
          createdAt: "2026-12-06T08:00:00Z",
          updatedAt: "2026-12-06T08:30:00Z",
        },
      ],
      total: 2,
    });

    const user = userEvent.setup();
    renderAgentsRoute("/w/ws-1/agents/managed");

    expect(await screen.findByText("2 个会话")).toBeTruthy();
    expect(screen.getByText("1 待审批")).toBeTruthy();
    expect(screen.getByRole("link", { name: "查看整体用量" }).getAttribute("href")).toBe("/w/ws-1/cowork/dashboard?workload=managed_agent");
    expect(screen.getByRole("link", { name: "Sessions 财务查账服务" }).getAttribute("href")).toBe("/w/ws-1/agents/sessions?agentId=ma-1");
    await user.click(screen.getByRole("button", { name: "操作 财务查账服务" }));
    expect((await screen.findByRole("menuitem", { name: "用量 财务查账服务" })).getAttribute("href")).toBe("/w/ws-1/cowork/dashboard?workload=managed_agent&targetId=ma-1");
  });

  it("redirects legacy /agents/managed-agents path to /agents/managed", async () => {
    vi.mocked(autopilotApi.autopilotAgentsList).mockResolvedValue({ code: "ok", info: "", data: [sampleAgent()], total: 1 });

    renderAgentsRoute("/w/ws-1/agents/managed-agents");

    expect(await screen.findByText("财务查账服务")).toBeTruthy();
  });
});
