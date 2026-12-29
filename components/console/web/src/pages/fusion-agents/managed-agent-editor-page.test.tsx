// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes, useLocation, useNavigate } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { AutopilotManagedAgent } from "../../api/generated/models";
import * as autopilotApi from "../../api/generated/autopilot/autopilot";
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
  autopilotEmployeeImportPreview: vi.fn(),
  autopilotEmployeeImportApply: vi.fn(),
  autopilotPublishedAgentsList: vi.fn(),
  autopilotAgentUsageList: vi.fn(),
  autopilotSessionsCreate: vi.fn(),
  autopilotSessionsList: vi.fn(),
  autopilotSessionsGet: vi.fn(),
  autopilotSessionsPostEvent: vi.fn(),
  getAutopilotSessionsStreamUrl: vi.fn((id: string) => `/api/v1/autopilot/sessions/${id}/stream`),
}));

vi.mock("../../lib/colleague-api", () => ({
  colleagueApi: {
    list: vi.fn().mockResolvedValue({
      items: [
        { id: "employee-1", name: "财务查账专员", responsibility: "核对客户账单", kind: "professional", status: "ready", lifecycle: "active", revision: 7, reasons: [] },
        { id: "employee-2", name: "法务合同专员", responsibility: "审查合同条款", kind: "professional", status: "ready", lifecycle: "active", revision: 2, reasons: [] },
      ],
      total: 2,
      page: 1,
      size: 100,
    }),
  },
}));

function existingAgent(overrides: Partial<AutopilotManagedAgent> = {}): AutopilotManagedAgent {
  return {
    id: "ma_abc123",
    workspaceId: "ws-1",
    slug: "ma_abc123",
    name: "财务查账服务",
    responsibility: "值守对账与回款核销",
    sourceMode: "employee",
    employeeRefId: "employee-1",
    revision: 1,
    publishedVersion: 1,
    hasDraftChanges: false,
    skills: [],
    mcpBindings: [],
    triggers: [],
    memory: { keepPerUserHistory: true, extractSharedInsights: false },
    channels: { openApiEnabled: true, imEnabled: false, imBindings: [] },
    createdAt: "2026-12-05T10:00:00Z",
    updatedAt: "2026-12-05T10:00:00Z",
    ...overrides,
  };
}

function renderEditor(initialPath: string) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  const api = new MockFusionAgentsApi({ stepMs: 0 });
  let navigate: ReturnType<typeof useNavigate>;
  let search = "";
  let pathname = "";
  function History() {
    navigate = useNavigate();
    const loc = useLocation();
    search = loc.search;
    pathname = loc.pathname;
    return null;
  }
  render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={[initialPath]}>
        <History />
        <Routes>
          <Route path="/w/:workspaceId/agents/*" element={<FusionAgentsRoutes api={api} />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
  return {
    search: () => search,
    pathname: () => pathname,
    go: (delta: number) => act(async () => { await navigate(delta); }),
  };
}

describe("ManagedAgentEditorPage", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(autopilotApi.autopilotPublishedAgentsList).mockResolvedValue({ code: "ok", info: "", data: [] });
    vi.mocked(autopilotApi.autopilotAgentUsageList).mockResolvedValue({ code: "ok", info: "", data: [], total: 0 });
    vi.mocked(autopilotApi.autopilotSessionsList).mockResolvedValue({ code: "ok", info: "", data: [], total: 0 });
    vi.stubGlobal("fetch", vi.fn(async (input: string | URL) => {
      const url = new URL(typeof input === "string" ? input : input.toString(), "http://console.test");
      if (url.pathname === "/api/v1/auth/me") {
        return new Response(
          JSON.stringify({
            code: "ok",
            info: "",
            data: { userId: "u-1", isAdmin: true, workspaceMemberships: [{ workspaceId: "ws-1", organizationId: "org-1", role: "admin" }] },
          }),
          { headers: { "Content-Type": "application/json" } },
        );
      }
      if (url.pathname === "/auth/enterprise/providers") {
        return new Response(JSON.stringify({ providers: [{ id: "feishu", name: "Feishu", enabled: true }] }), { headers: { "Content-Type": "application/json" } });
      }
      return new Response(JSON.stringify({ code: "ok", info: "", data: [] }), { headers: { "Content-Type": "application/json" } });
    }));
  });

  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
  });

  it("supports browser history across Triggers and Sessions tabs and switches Employee without version concepts", async () => {
    const agent = existingAgent();
    const switched = { ...agent, employeeRefId: "employee-2", name: "法务审查服务", revision: 2 };
    vi.mocked(autopilotApi.autopilotAgentsGet).mockResolvedValue({ code: "ok", info: "", data: agent });
    vi.mocked(autopilotApi.autopilotAgentsSave).mockResolvedValue({ code: "ok", info: "", data: switched });

    const user = userEvent.setup();
    const history = renderEditor("/w/ws-1/agents/managed/ma_abc123?from=agents&tab=bad");

    expect((await screen.findByRole("tab", { name: /触发器/ })).getAttribute("aria-selected")).toBe("true");
    expect(await screen.findByText("@财务查账专员")).toBeTruthy();
    expect(screen.queryByRole("tab", { name: "版本历史" })).toBeNull();
    expect(screen.queryByText(/已发布 v/)).toBeNull();

    await user.click(screen.getByRole("tab", { name: /会话记录/ }));
    expect(history.search()).toBe("?from=agents&tab=sessions");
    await history.go(-1);
    expect(screen.getByRole("tab", { name: /触发器/ }).getAttribute("aria-selected")).toBe("true");

    await user.click(screen.getByRole("button", { name: "切换员工" }));
    const dialog = await screen.findByRole("dialog", { name: "切换承载数字员工" });
    const nameInput = within(dialog).getByLabelText("显示名称");
    await user.clear(nameInput);
    await user.type(nameInput, "法务审查服务");
    await user.click(within(dialog).getByRole("button", { name: "保存设置" }));

    await waitFor(() =>
      expect(autopilotApi.autopilotAgentsSave).toHaveBeenCalledWith(
        expect.objectContaining({
          expectedRevision: 1,
          agent: expect.objectContaining({ name: "法务审查服务", sourceMode: "employee" }),
        }),
      ),
    );
    expect(await screen.findByRole("heading", { name: /法务审查服务/, level: 1 })).toBeTruthy();
  });

  it("pre-populates Digital Employee when navigated from Employee page (?employeeId=) and creates immediately", async () => {
    const saved = existingAgent({ id: "ma-emp-1", name: "财务查账专员" });
    vi.mocked(autopilotApi.autopilotAgentsSave).mockResolvedValue({ code: "ok", info: "", data: saved });
    vi.mocked(autopilotApi.autopilotAgentsGet).mockResolvedValue({ code: "ok", info: "", data: saved });

    const user = userEvent.setup();
    renderEditor("/w/ws-1/agents/managed/new?method=form&employeeId=employee-1");

    const nameInput = await screen.findByLabelText("显示名称") as HTMLInputElement;
    await waitFor(() => expect(nameInput.value).toBe("财务查账专员"));
    await user.click(screen.getByRole("button", { name: "创建托管代理" }));

    await waitFor(() =>
      expect(autopilotApi.autopilotAgentsSave).toHaveBeenCalledWith(
        expect.objectContaining({
          agent: expect.objectContaining({
            sourceMode: "employee",
            employeeRefId: "employee-1",
            name: "财务查账专员",
          }),
        }),
      ),
    );
    expect(autopilotApi.autopilotAgentsPublish).not.toHaveBeenCalled();
  });

  it("manages IM, Schedule, and Event triggers in ONE unified table and launches stateful sessions via triggerId", async () => {
    let current = existingAgent();
    vi.mocked(autopilotApi.autopilotAgentsGet).mockImplementation(async () => ({ code: "ok", info: "", data: current }));
    vi.mocked(autopilotApi.autopilotAgentsBindIM).mockImplementation(async () => {
      current = {
        ...current,
        channels: {
          ...current.channels,
          imEnabled: true,
          imBindings: [{
            connectionId: "aim_1",
            provider: "feishu",
            enabled: true,
            botName: "@飞书查账助手",
            appId: "cli_test123",
            maskedAppId: "cli_***123",
            health: "ready",
            statusText: "已连接 · 运行中",
            updatedAt: "2026-12-05T10:05:00Z",
          }],
        },
      };
      return { code: "ok", info: "", data: current };
    });
    vi.mocked(autopilotApi.autopilotAgentsSetIMState).mockImplementation(async (_id, _prov, body) => {
      current = {
        ...current,
        channels: {
          ...current.channels,
          imEnabled: body.enabled,
          imBindings: (current.channels.imBindings ?? []).map((b) => ({ ...b, enabled: body.enabled })),
        },
      };
      return { code: "ok", info: "", data: current };
    });
    vi.mocked(autopilotApi.autopilotAgentsSave).mockImplementation(async (body) => {
      current = { ...current, ...body.agent, revision: current.revision + 1 };
      return { code: "ok", info: "", data: current };
    });
    vi.mocked(autopilotApi.autopilotSessionsCreate).mockResolvedValue({
      code: "ok",
      info: "",
      data: {
        id: "sess_trg_1",
        workspaceId: "ws-1",
        agentId: "ma_abc123",
        agentSlug: "ma_abc123",
        agentVersion: 1,
        managedRunId: "mr_1",
        channel: "schedule",
        status: "running",
        turnCount: 1,
        createdAt: "2026-12-05T10:10:00Z",
        updatedAt: "2026-12-05T10:10:00Z",
      },
    });
    vi.mocked(autopilotApi.autopilotSessionsGet).mockResolvedValue({
      code: "ok",
      info: "",
      data: {
        session: {
          id: "sess_trg_1",
          workspaceId: "ws-1",
          agentId: "ma_abc123",
          agentSlug: "ma_abc123",
          agentVersion: 1,
          managedRunId: "mr_1",
          channel: "schedule",
          status: "running",
          turnCount: 1,
          createdAt: "2026-12-05T10:10:00Z",
          updatedAt: "2026-12-05T10:10:00Z",
        },
        events: [],
      },
    });

    const user = userEvent.setup();
    const history = renderEditor("/w/ws-1/agents/managed/ma_abc123");

    expect(await screen.findByText("尚未添加触发器")).toBeTruthy();

    await user.click(screen.getByRole("button", { name: "API 接入" }));
    const apiDialog = await screen.findByRole("dialog", { name: "API 接入" });
    expect(within(apiDialog).getByText(/\/api\/autopilot\/compat\/openai\/v1\/agents\/sessions/)).toBeTruthy();
    expect(within(apiDialog).getByText(/\/api\/autopilot\/compat\/anthropic\/v1\/sessions/)).toBeTruthy();
    await user.keyboard("{Escape}");

    await user.click(screen.getAllByRole("button", { name: "添加触发器" })[0]);
    const addImDialog = await screen.findByRole("dialog", { name: "添加触发器" });
    expect(within(addImDialog).getByRole("button", { name: "飞书" })).toBeTruthy();
    expect(within(addImDialog).queryByRole("button", { name: "Slack" })).toBeNull();
    await user.type(within(addImDialog).getByLabelText("IM 机器人名称"), "@飞书查账助手");
    await user.type(within(addImDialog).getByLabelText("App ID"), "cli_test123");
    await user.type(within(addImDialog).getByLabelText("App Secret"), "sec_test456");
    await user.click(within(addImDialog).getByRole("button", { name: "校验并绑定通道" }));

    await waitFor(() =>
      expect(autopilotApi.autopilotAgentsBindIM).toHaveBeenCalledWith("ma_abc123", {
        workspaceId: "ws-1",
        provider: "feishu",
        botName: "@飞书查账助手",
        credentials: { appId: "cli_test123", appSecret: "sec_test456" },
      }),
    );
    expect(await screen.findByText("@飞书查账助手")).toBeTruthy();

    await user.click(screen.getByRole("button", { name: "添加触发器" }));
    const addSchedDialog = await screen.findByRole("dialog", { name: "添加触发器" });
    await user.click(within(addSchedDialog).getByRole("button", { name: "定时任务" }));
    await user.type(within(addSchedDialog).getByLabelText("触发器名称"), "每日逾期对账晨报");
    await user.type(within(addSchedDialog).getByLabelText("触发时交代给员工的任务指令"), "核对万哥等重点客户待结清账单");
    await user.click(within(addSchedDialog).getByRole("button", { name: "保存触发器" }));

    await waitFor(() => expect(autopilotApi.autopilotAgentsSave).toHaveBeenCalled());
    expect(await screen.findByText("每日逾期对账晨报")).toBeTruthy();

    await user.click(screen.getByRole("switch", { name: "启用触发器 @飞书查账助手" }));
    await waitFor(() =>
      expect(autopilotApi.autopilotAgentsSetIMState).toHaveBeenCalledWith("ma_abc123", "feishu", {
        workspaceId: "ws-1",
        enabled: false,
      }),
    );

    const savedTriggerId = current.triggers?.[0]?.id;
    expect(savedTriggerId).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "试跑 每日逾期对账晨报" }));
    await waitFor(() =>
      expect(autopilotApi.autopilotSessionsCreate).toHaveBeenCalledWith("ma_abc123", {
        workspaceId: "ws-1",
        triggerId: savedTriggerId,
        agentVersion: undefined,
      }),
    );
    await waitFor(() => expect(history.pathname()).toBe("/w/ws-1/agents/sessions/sess_trg_1"));
  });

  it("preserves persisted IM appId when rotating secret and supports unbinding from the IM configuration modal", async () => {
    const bound = existingAgent({
      channels: {
        openApiEnabled: true,
        imEnabled: true,
        imBindings: [
          {
            connectionId: "aim_feishu",
            provider: "feishu",
            enabled: true,
            botName: "Sky Developer",
            appId: "cli_aabbcc8bd6",
            maskedAppId: "cli_aa…8bd6",
            health: "ready",
            statusText: "已连接 · 运行中",
            updatedAt: "2026-12-06T08:00:00Z",
          },
        ],
      },
    });
    vi.mocked(autopilotApi.autopilotAgentsGet).mockResolvedValue({ code: "ok", info: "", data: bound });
    vi.mocked(autopilotApi.autopilotAgentsBindIM).mockResolvedValue({ code: "ok", info: "", data: bound });
    vi.mocked(autopilotApi.autopilotAgentsUnbindIM).mockResolvedValue({
      code: "ok",
      info: "",
      data: { ...bound, channels: { openApiEnabled: true, imEnabled: false, imBindings: [] } },
    });

    const user = userEvent.setup();
    renderEditor("/w/ws-1/agents/managed/ma_abc123");

    await user.click(await screen.findByRole("button", { name: "配置 Sky Developer" }));
    const dialog = await screen.findByRole("dialog", { name: /飞书/ });
    expect((within(dialog).getByLabelText("App ID") as HTMLInputElement).value).toBe("cli_aabbcc8bd6");
    expect((within(dialog).getByLabelText("App Secret") as HTMLInputElement).value).toBe("");

    await user.type(within(dialog).getByLabelText("App Secret"), "sec_rotated");
    await user.click(within(dialog).getByRole("button", { name: "校验并绑定通道" }));
    await waitFor(() =>
      expect(autopilotApi.autopilotAgentsBindIM).toHaveBeenCalledWith("ma_abc123", {
        workspaceId: "ws-1",
        provider: "feishu",
        botName: "Sky Developer",
        credentials: { appId: "cli_aabbcc8bd6", appSecret: "sec_rotated" },
      }),
    );

    await user.click(within(dialog).getByRole("button", { name: "解绑通道" }));
    await user.click(await screen.findByRole("button", { name: "确认解绑" }));
    await waitFor(() =>
      expect(autopilotApi.autopilotAgentsUnbindIM).toHaveBeenCalledWith("ma_abc123", "feishu", { workspaceId: "ws-1" }),
    );
  });

  it("blocks deletion when Managed Agent has active references and deletes cleanly when unused", async () => {
    const agent = existingAgent();
    vi.mocked(autopilotApi.autopilotAgentsGet).mockResolvedValue({ code: "ok", info: "", data: agent });
    vi.mocked(autopilotApi.autopilotAgentUsageList).mockResolvedValueOnce({
      code: "ok",
      info: "",
      data: [{ kind: "published", definitionId: "flow-1", agentVersion: 1 }],
      total: 1,
    }).mockResolvedValue({ code: "ok", info: "", data: [], total: 0 });
    vi.mocked(autopilotApi.autopilotAgentsList).mockResolvedValue({ code: "ok", info: "", data: [], total: 0 });
    vi.mocked(autopilotApi.autopilotAgentsDelete).mockResolvedValue({ code: "ok", info: "", data: { deleted: true } });

    const user = userEvent.setup();
    renderEditor("/w/ws-1/agents/managed/ma_abc123");

    await user.click(await screen.findByRole("button", { name: "删除" }));
    const blockedDialog = await screen.findByRole("dialog", { name: "删除 Managed Agent" });
    expect(await within(blockedDialog).findByText(/这个 Agent 有 1 条引用，无法删除/)).toBeTruthy();
    expect(within(blockedDialog).getByRole("button", { name: "确认删除" })).toHaveProperty("disabled", true);
    await user.click(within(blockedDialog).getByRole("button", { name: "取消" }));

    await user.click(await screen.findByRole("button", { name: "删除" }));
    const readyDialog = await screen.findByRole("dialog", { name: "删除 Managed Agent" });
    await waitFor(() => expect(within(readyDialog).getByRole("button", { name: "确认删除" })).toHaveProperty("disabled", false));
    await user.click(within(readyDialog).getByRole("button", { name: "确认删除" }));

    await waitFor(() => expect(autopilotApi.autopilotAgentsDelete).toHaveBeenCalledWith("ma_abc123", { workspaceId: "ws-1" }));
    expect(await screen.findByRole("heading", { name: "托管代理", level: 1 })).toBeTruthy();
  });
});
