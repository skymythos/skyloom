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

function sampleAgent(overrides: Partial<AutopilotManagedAgent> = {}): AutopilotManagedAgent {
  return {
    id: "ma-1",
    workspaceId: "ws-1",
    slug: "ops-triage",
    name: "运维分诊助手",
    responsibility: "自动分析线上告警",
    sourceMode: "direct",
    revision: 1,
    publishedVersion: 1,
    hasDraftChanges: false,
    mcpBindings: [{ mcpId: "mcp-ops", credentialMode: "workspace", toolPolicies: { restart_pod: "ask" } }],
    memory: { keepPerUserHistory: true, extractSharedInsights: false },
    channels: { openApiEnabled: true, imEnabled: false },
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
  });

  afterEach(() => {
    cleanup();
  });

  it("renders lightweight empty state without avatar or duplicate create button when list is empty", async () => {
    vi.mocked(autopilotApi.autopilotAgentsList).mockResolvedValue({ code: "ok", info: "", data: [], total: 0 });
    const { container } = renderAgentsRoute("/w/ws-1/agents/managed");

    expect(await screen.findByText("还没有 Managed Agent")).toBeTruthy();
    const emptyBlock = container.querySelector('[data-view="empty"]') as HTMLElement;
    expect(emptyBlock).toBeTruthy();
    expect(emptyBlock.querySelector("[data-avatar-identity]")).toBeNull();
    expect(within(emptyBlock).queryByRole("button")).toBeNull();
    expect(screen.getAllByRole("button", { name: "新建 Managed Agent" })).toHaveLength(1);
  });

  it("renders Managed Agents list and deletes with confirmation dialog", async () => {
    let store = [sampleAgent(), sampleAgent({ id: "ma-2", slug: "draft-helper", name: "草稿客服", publishedVersion: undefined, hasDraftChanges: true })];
    vi.mocked(autopilotApi.autopilotAgentsList).mockImplementation(async () => ({ code: "ok", info: "", data: store, total: store.length }));
    vi.mocked(autopilotApi.autopilotAgentsDelete).mockImplementation(async (agentId) => {
      store = store.filter((a) => a.id !== agentId);
      return { code: "ok", info: "", data: { deleted: true } };
    });

    const user = userEvent.setup();
    renderAgentsRoute("/w/ws-1/agents/managed");

    expect(await screen.findByRole("heading", { name: "Managed Agents", level: 1 })).toBeTruthy();
    expect(await screen.findByText("ma-1")).toBeTruthy();
    expect(screen.getByText("已发布 v1")).toBeTruthy();
    expect(screen.getByText("ma-2")).toBeTruthy();

    await user.click(screen.getByRole("button", { name: "操作 运维分诊助手" }));
    await user.click(await screen.findByRole("menuitem", { name: "删除" }));
    const dialog = await screen.findByRole("dialog", { name: "删除 Managed Agent" });
    await waitFor(() => expect(within(dialog).getByRole("button", { name: "确认删除" })).toHaveProperty("disabled", false));
    await user.click(within(dialog).getByRole("button", { name: "确认删除" }));

    await waitFor(() => expect(autopilotApi.autopilotAgentsDelete).toHaveBeenCalledWith("ma-1", { workspaceId: "ws-1" }));
    await waitFor(() => expect(screen.queryByText("ma-1")).toBeNull());
  });

  it("creates, saves, and publishes a Managed Agent from the editor", async () => {
    const created = sampleAgent({ id: "ma-new", slug: "ma-new", name: "发布守卫", publishedVersion: undefined, hasDraftChanges: true });
    vi.mocked(autopilotApi.autopilotAgentsSave).mockResolvedValue({ code: "ok", info: "", data: created });
    vi.mocked(autopilotApi.autopilotAgentsGet).mockResolvedValue({ code: "ok", info: "", data: created });
    vi.mocked(autopilotApi.autopilotAgentsPublishPreview).mockResolvedValue({
      code: "ok", info: "", data: { draftRevision: 1, previewDigest: "preview", automationAvailable: true, interactionAvailable: true, blockers: [] },
    });
    vi.mocked(autopilotApi.autopilotAgentsPublish).mockResolvedValue({
      code: "ok",
      info: "",
      data: {
        workspaceId: "ws-1",
        agentId: "ma-new",
        version: 1,
        digest: "sha",
        snapshot: { ...created, publishedVersion: 1, hasDraftChanges: false },
        publishedAt: "2026-12-04T11:00:00Z",
      },
    });

    const user = userEvent.setup();
    renderAgentsRoute("/w/ws-1/agents/managed/new");

    expect(await screen.findByRole("heading", { name: "你想创建一个什么样的 Managed Agent？", level: 2 })).toBeTruthy();
    await user.click(screen.getByRole("tab", { name: "表单自己创建" }));

    expect(await screen.findByRole("heading", { name: "新建 Managed Agent", level: 1 })).toBeTruthy();
    expect(screen.queryByLabelText("服务 Slug")).toBeNull();
    await user.type(screen.getByLabelText("显示名称"), "发布守卫");
    await user.click(screen.getByRole("button", { name: "保存草稿" }));

    await waitFor(() => expect(autopilotApi.autopilotAgentsSave).toHaveBeenCalled());
    await user.click(await screen.findByRole("button", { name: "预览发布" }));
    const preview = await screen.findByRole("dialog", { name: "预览发布" });
    expect(autopilotApi.autopilotAgentsPublish).not.toHaveBeenCalled();
    await user.click(within(preview).getByRole("button", { name: "发布版本" }));
    await waitFor(() => expect(autopilotApi.autopilotAgentsPublish).toHaveBeenCalledWith(
      "ma-new",
      { workspaceId: "ws-1", expectedDraftRevision: 1, previewDigest: "preview" },
      { headers: { "Idempotency-Key": expect.any(String) } },
    ));
  });

  it("shows session/usage metrics and direct drill-down shortcuts on Managed Agent rows", async () => {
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
          channel: "im",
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
          channel: "openapi",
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
    expect(screen.getByRole("link", { name: "Sessions 运维分诊助手" }).getAttribute("href")).toBe("/w/ws-1/agents/sessions?agentId=ma-1");
    await user.click(screen.getByRole("button", { name: "操作 运维分诊助手" }));
    expect((await screen.findByRole("menuitem", { name: "用量 运维分诊助手" })).getAttribute("href")).toBe("/w/ws-1/cowork/dashboard?workload=managed_agent&targetId=ma-1");
  });

  it("redirects legacy /agents/managed-agents path to /agents/managed", async () => {
    vi.mocked(autopilotApi.autopilotAgentsList).mockResolvedValue({ code: "ok", info: "", data: [sampleAgent()], total: 1 });
    vi.mocked(autopilotApi.autopilotSessionsList).mockResolvedValue({ code: "ok", info: "", data: [], total: 0 });

    renderAgentsRoute("/w/ws-1/agents/managed-agents");

    expect(await screen.findByText("运维分诊助手")).toBeTruthy();
  });
});
