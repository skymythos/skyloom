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

function existingAgent(): AutopilotManagedAgent {
  return {
    id: "ma_abc123",
    workspaceId: "ws-1",
    slug: "ma_abc123",
    name: "值守智能体",
    responsibility: "值守告警分析",
    sourceMode: "direct",
    revision: 1,
    publishedVersion: 1,
    hasDraftChanges: false,
    skills: [],
    mcpBindings: [],
    memory: { keepPerUserHistory: true, extractSharedInsights: false },
    channels: { openApiEnabled: true, imEnabled: false, imBindings: [] },
    createdAt: "2026-12-05T10:00:00Z",
    updatedAt: "2026-12-05T10:00:00Z",
  };
}

function renderEditor(initialPath: string) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  const api = new MockFusionAgentsApi({ stepMs: 0 });
  let navigate: ReturnType<typeof useNavigate>;
  let search = "";
  function History() {
    navigate = useNavigate();
    search = useLocation().search;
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
  return { search: () => search, go: (delta: number) => act(async () => { await navigate(delta); }) };
}

describe("ManagedAgentEditorPage", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(autopilotApi.autopilotPublishedAgentsList).mockResolvedValue({ code: "ok", info: "", data: [] });
    vi.mocked(autopilotApi.autopilotAgentUsageList).mockResolvedValue({ code: "ok", info: "", data: [], total: 0 });
    vi.stubGlobal("fetch", vi.fn(async (input: string) => {
      const path = new URL(input, "http://console.test").pathname;
      if (path === "/api/v1/auth/me") {
        return new Response(JSON.stringify({ code: "ok", info: "", data: { userId: "u-1", isAdmin: true } }), { headers: { "Content-Type": "application/json" } });
      }
      if (path === "/auth/enterprise/providers") {
        return new Response(JSON.stringify({ providers: [{ id: "feishu", name: "Feishu", enabled: true }] }), { headers: { "Content-Type": "application/json" } });
      }
      return new Response(JSON.stringify({ code: "ok", info: "", data: [] }), { headers: { "Content-Type": "application/json" } });
    }));
  });

  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
  });

  it("概览、智能体配置与版本历史支持前进后退，跨区保留同一份草稿", async () => {
    const agent = existingAgent();
    vi.mocked(autopilotApi.autopilotAgentsGet).mockResolvedValue({ code: "ok", info: "", data: agent });
    const user = userEvent.setup();
    const history = renderEditor("/w/ws-1/agents/managed/ma_abc123?from=agents&tab=bad");

    expect((await screen.findByRole("tab", { name: "概览" })).getAttribute("aria-selected")).toBe("true");
    expect(screen.getByText("与已发布版本一致")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "下一步" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "编辑配置" }));
    expect(history.search()).toBe("?from=agents&tab=config");
    expect(screen.getByRole("button", { name: "选择 Skills" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "选择 MCP" })).toBeTruthy();
    await user.type(screen.getByLabelText("显示名称"), "草稿");
    await user.click(screen.getByRole("tab", { name: "概览" }));
    expect(history.search()).toBe("?from=agents");
    await user.click(screen.getByRole("switch", { name: "提取团队共享记忆洞察" }));
    await user.click(await screen.findByRole("button", { name: "配置 飞书" }));
    expect(screen.getByRole("button", { name: "校验并绑定通道" })).toHaveProperty("disabled", false);
    await user.keyboard("{Escape}");
    await user.click(screen.getByRole("button", { name: "查看全部" }));
    expect(history.search()).toBe("?from=agents&tab=versions");
    expect(screen.getByText("有未保存的更改")).toBeTruthy();
    expect(screen.getByText("查看引用影响")).toBeTruthy();
    await history.go(-1);
    expect(screen.getByRole("switch", { name: "提取团队共享记忆洞察" }).getAttribute("aria-checked")).toBe("true");
    await history.go(-1);
    expect(screen.getByDisplayValue("值守智能体草稿")).toBeTruthy();
    await history.go(1);
    expect(screen.getByRole("tab", { name: "概览" }).getAttribute("aria-selected")).toBe("true");
    expect(autopilotApi.autopilotAgentsSave).not.toHaveBeenCalled();
  });

  it("缺少名称时引导回配置，预览保存修改，确认后回到已发布的概览", async () => {
    const agent = existingAgent();
    const saved = { ...agent, revision: 2, name: "排障助手", hasDraftChanges: true };
    const published = { ...saved, revision: 3, publishedVersion: 2, hasDraftChanges: false };
    const previewDigest = "sha256:" + "a".repeat(64);
    vi.mocked(autopilotApi.autopilotAgentsGet).mockResolvedValueOnce({ code: "ok", info: "", data: agent })
      .mockResolvedValue({ code: "ok", info: "", data: published });
    vi.mocked(autopilotApi.autopilotAgentsSave).mockResolvedValue({ code: "ok", info: "", data: saved });
    vi.mocked(autopilotApi.autopilotAgentsPublishPreview).mockResolvedValue({ code: "ok", info: "", data: {
      draftRevision: 2, previewDigest, automationAvailable: true, interactionAvailable: true, blockers: [],
    } });
    vi.mocked(autopilotApi.autopilotAgentsPublish).mockResolvedValue({ code: "ok", info: "", data: {
      workspaceId: agent.workspaceId, agentId: agent.id, version: 2, snapshot: saved, digest: previewDigest, publishedAt: saved.updatedAt,
    } });
    const user = userEvent.setup();
    const history = renderEditor("/w/ws-1/agents/managed/ma_abc123?tab=config");
    await user.clear(await screen.findByLabelText("显示名称"));
    await user.click(screen.getByRole("tab", { name: "版本历史" }));
    await user.click(screen.getByRole("button", { name: "预览发布" }));
    expect(screen.getByText("请填写显示名称。")).toBeTruthy();
    await waitFor(() => expect(document.activeElement).toBe(screen.getByLabelText("显示名称")));
    expect(autopilotApi.autopilotAgentsSave).not.toHaveBeenCalled();
    await user.type(screen.getByLabelText("显示名称"), saved.name);
    await user.click(screen.getByRole("button", { name: "预览发布" }));
    const dialog = await screen.findByRole("dialog", { name: "预览发布" });
    expect(autopilotApi.autopilotAgentsSave).toHaveBeenCalledWith(expect.objectContaining({
      expectedRevision: 1, agent: expect.objectContaining({ name: saved.name }),
    }));
    expect(autopilotApi.autopilotAgentsPublish).not.toHaveBeenCalled();
    await user.click(within(dialog).getByRole("button", { name: "发布版本" }));
    await screen.findByText("已发布 v2");
    expect(autopilotApi.autopilotAgentsPublish).toHaveBeenCalledWith(agent.id,
      { workspaceId: agent.workspaceId, expectedDraftRevision: 2, previewDigest },
      { headers: { "Idempotency-Key": expect.any(String) } });
    expect(history.search()).toBe("");
    expect(screen.getByText("与已发布版本一致")).toBeTruthy();
  });

  it("previews Employee fields from the detail link and applies only confirmed values", async () => {
    const saved = {
      ...existingAgent(),
      name: "派生审查 Agent",
      sourceMode: "employee" as const,
      employeeSource: { employeeId: "employee-1", revision: 7, configurationDigest: "source-7" },
      model: "gateway::selected",
      instructions: "审查改动",
      publishedVersion: undefined,
    };
    const fields = [
      { field: "name", status: "available", incoming: saved.name },
      { field: "instructions", status: "available", incoming: saved.instructions },
      { field: "model", status: "available", incoming: saved.model },
    ] as const;
    vi.mocked(autopilotApi.autopilotEmployeeImportPreview).mockResolvedValue({
      code: "ok",
      info: "",
      data: { employeeId: "employee-1", revision: 7, configurationDigest: "source-7", fields: [...fields], unavailable: [] },
    });
    vi.mocked(autopilotApi.autopilotEmployeeImportApply).mockResolvedValue({ code: "ok", info: "", data: saved });
    vi.mocked(autopilotApi.autopilotAgentsGet).mockResolvedValue({ code: "ok", info: "", data: saved });
    const user = userEvent.setup();
    renderEditor("/w/ws-1/agents/managed/new?method=form&employeeId=employee-1");

    const dialog = await screen.findByRole("dialog", { name: "从员工导入" });
    expect(await within(dialog).findByText("gateway::selected")).toBeTruthy();
    expect(autopilotApi.autopilotEmployeeImportApply).not.toHaveBeenCalled();
    await user.click(within(dialog).getByRole("checkbox", { name: /系统指令/ }));
    await user.click(within(dialog).getByRole("button", { name: "应用到草稿" }));

    await waitFor(() => expect(autopilotApi.autopilotEmployeeImportApply).toHaveBeenCalledWith({
      workspaceId: "ws-1",
      employeeId: "employee-1",
      agentId: undefined,
      expectedDraftRevision: undefined,
      revision: 7,
      configurationDigest: "source-7",
      fields: ["name", "model"],
    }));
    expect(await screen.findByDisplayValue("派生审查 Agent")).toBeTruthy();
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(autopilotApi.autopilotAgentsPublish).not.toHaveBeenCalled();
  });

  it("renders the overview, omits removed legacy fields, shows OpenAI/Claude compat URLs & code snippets, and binds multiple IM channels", async () => {
    const agent = existingAgent();
    vi.mocked(autopilotApi.autopilotAgentsGet).mockResolvedValue({ code: "ok", info: "", data: agent });
    vi.mocked(autopilotApi.autopilotAgentsBindIM).mockResolvedValue({
      code: "ok",
      info: "",
      data: {
        ...agent,
        channels: {
          ...agent.channels,
          imEnabled: true,
          imBindings: [{
            connectionId: "aim_1",
            provider: "feishu",
            enabled: true,
            botName: "@飞书值守",
            appId: "cli_test123",
            maskedAppId: "cli_***123",
            health: "ready",
            statusText: "已连接 · 运行中",
            updatedAt: "2026-12-05T10:05:00Z",
          }],
        },
      },
    });
    vi.mocked(autopilotApi.autopilotAgentsSetIMState).mockResolvedValue({
      code: "ok",
      info: "",
      data: {
        ...agent,
        channels: {
          ...agent.channels,
          imEnabled: false,
          imBindings: [{
            connectionId: "aim_1",
            provider: "feishu",
            enabled: false,
            botName: "@飞书值守",
            appId: "cli_test123",
            maskedAppId: "cli_***123",
            health: "disabled",
            statusText: "已停用",
            updatedAt: "2026-12-05T10:06:00Z",
          }],
        },
      },
    });
    vi.mocked(autopilotApi.autopilotAgentsUnbindIM).mockResolvedValue({
      code: "ok",
      info: "",
      data: {
        ...agent,
        channels: { ...agent.channels, imEnabled: false, imBindings: [] },
      },
    });

    const user = userEvent.setup();
    renderEditor("/w/ws-1/agents/managed/ma_abc123");

    expect((await screen.findByRole("tab", { name: "概览" })).getAttribute("aria-selected")).toBe("true");
    expect(screen.getByRole("tab", { name: "智能体配置" })).toBeTruthy();
    expect(screen.getByRole("tab", { name: "版本历史" })).toBeTruthy();
    expect(screen.queryByLabelText("服务 Slug")).toBeNull();
    await user.click(screen.getByRole("button", { name: "配置 OpenAPI" }));

    expect(await screen.findByText(/\/api\/autopilot\/compat\/openai\/v1\/agents\/sessions/)).toBeTruthy();
    expect(screen.getByText(/\/api\/autopilot\/compat\/anthropic\/v1\/sessions/)).toBeTruthy();
    expect(screen.queryByText(/按调用方隔离会话历史/)).toBeNull();
    expect(screen.queryByText(/出站网络策略/)).toBeNull();

    // Verify code examples dialog for OpenAI & Claude (ignoring environment_id)
    await user.click(screen.getByRole("button", { name: "查看接入代码示例" }));
    const codeDialog = await screen.findByRole("dialog", { name: "OpenAPI 接入代码示例" });
    await user.click(within(codeDialog).getByRole("tab", { name: "Claude Managed Agents" }));
    expect(within(codeDialog).getByText(/Claude 兼容接口不支持外部覆盖 environment_id/)).toBeTruthy();
    expect(within(codeDialog).getByText(/events/)).toBeTruthy();
    await user.keyboard("{Escape}");
    await user.keyboard("{Escape}");

    // Verify enterprise IM credential binding submits to autopilotAgentsBindIM: only enabled feishu is visible
    expect(await screen.findByRole("button", { name: /飞书/ })).toBeTruthy();
    expect(screen.queryByRole("button", { name: /Lark/ })).toBeNull();
    expect(screen.queryByRole("button", { name: /Slack/ })).toBeNull();
    expect(screen.queryByRole("button", { name: /企业微信/ })).toBeNull();
    expect(screen.queryByRole("button", { name: /钉钉/ })).toBeNull();

    await user.click(screen.getByRole("button", { name: /飞书/ }));
    await user.type(screen.getByLabelText("App ID"), "cli_test123");
    await user.type(screen.getByLabelText("App Secret"), "sec_test456");
    await user.click(screen.getByRole("button", { name: "校验并绑定通道" }));

    await waitFor(() =>
      expect(autopilotApi.autopilotAgentsBindIM).toHaveBeenCalledWith("ma_abc123", {
        workspaceId: "ws-1",
        provider: "feishu",
        credentials: { appId: "cli_test123", appSecret: "sec_test456" },
      }),
    );
    expect(await screen.findByText(/已绑定凭据 ID：cli_\*\*\*123/)).toBeTruthy();
    expect(screen.getByText("已连接 · 运行中")).toBeTruthy();
    expect((screen.getByLabelText("App ID") as HTMLInputElement).value).toBe("cli_test123");
    expect((screen.getByLabelText("App Secret") as HTMLInputElement).value).toBe("");

    // Toggle IM channel state and then unbind
    await user.click(screen.getByRole("switch", { name: "启用该 IM 机器人通道" }));
    await waitFor(() =>
      expect(autopilotApi.autopilotAgentsSetIMState).toHaveBeenCalledWith("ma_abc123", "feishu", {
        workspaceId: "ws-1",
        enabled: false,
      }),
    );

    await user.click(screen.getByRole("button", { name: "解绑通道" }));
    expect(autopilotApi.autopilotAgentsUnbindIM).not.toHaveBeenCalled();
    await user.click(await screen.findByRole("button", { name: "确认解绑" }));
    await waitFor(() =>
      expect(autopilotApi.autopilotAgentsUnbindIM).toHaveBeenCalledWith("ma_abc123", "feishu", {
        workspaceId: "ws-1",
      }),
    );
    expect(screen.queryByText(/已绑定凭据 ID：cli_\*\*\*123/)).toBeNull();
    expect((screen.getByLabelText("App ID") as HTMLInputElement).value).toBe("");
  });

  it("displays persisted IM appId after reload/save, preserves it when rotating secret, and falls back to maskedAppId placeholder", async () => {
    const boundAgent: AutopilotManagedAgent = {
      ...existingAgent(),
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
            health: "pending",
            statusText: "已发布 · 连接中",
            updatedAt: "2026-12-06T08:00:00Z",
          },
          {
            connectionId: "aim_lark_legacy",
            provider: "lark",
            enabled: true,
            botName: "Legacy Lark",
            maskedAppId: "cli_legacy…99",
            health: "ready",
            statusText: "已连接 · 运行中",
            updatedAt: "2026-12-06T08:00:00Z",
          },
        ],
      },
    };
    const savedAgent: AutopilotManagedAgent = {
      ...boundAgent,
      revision: boundAgent.revision + 1,
    };
    vi.mocked(autopilotApi.autopilotAgentsGet).mockResolvedValue({ code: "ok", info: "", data: boundAgent });
    vi.mocked(autopilotApi.autopilotAgentsSave).mockResolvedValue({ code: "ok", info: "", data: savedAgent });
    vi.mocked(autopilotApi.autopilotAgentsBindIM).mockResolvedValue({ code: "ok", info: "", data: savedAgent });

    const user = userEvent.setup();
    renderEditor("/w/ws-1/agents/managed/ma_abc123");

    await screen.findByRole("tab", { name: "概览" });
    await user.click(screen.getByRole("button", { name: /飞书/ }));

    expect((screen.getByLabelText("App ID") as HTMLInputElement).value).toBe("cli_aabbcc8bd6");
    expect((screen.getByLabelText("App Secret") as HTMLInputElement).value).toBe("");

    await user.keyboard("{Escape}");
    await user.click(screen.getByRole("switch", { name: "提取团队共享记忆洞察" }));
    await user.click(screen.getByRole("button", { name: "保存草稿" }));
    await waitFor(() => expect(autopilotApi.autopilotAgentsSave).toHaveBeenCalledTimes(1));
    await user.click(await screen.findByRole("button", { name: /飞书/ }));
    expect((screen.getByLabelText("App ID") as HTMLInputElement).value).toBe("cli_aabbcc8bd6");

    await user.type(screen.getByLabelText("App Secret"), "sec_rotated");
    await user.click(screen.getByRole("button", { name: "校验并绑定通道" }));
    await waitFor(() =>
      expect(autopilotApi.autopilotAgentsBindIM).toHaveBeenCalledWith("ma_abc123", {
        workspaceId: "ws-1",
        provider: "feishu",
        botName: "Sky Developer",
        credentials: { appId: "cli_aabbcc8bd6", appSecret: "sec_rotated" },
      }),
    );

    await user.keyboard("{Escape}");
    await user.click(screen.getByRole("button", { name: /Lark/ }));
    expect((screen.getByLabelText("App ID") as HTMLInputElement).value).toBe("");
    expect(screen.getByLabelText("App ID").getAttribute("placeholder")).toBe("cli_legacy…99");
  });

  it("shows only enabled enterprise IM channels for the workspace organization on creation page", async () => {
    const providerSets = [
      [{ id: "feishu", name: "飞书", enabled: true }, { id: "lark", name: "Lark", enabled: false }],
      [{ id: "wecom", name: "企业微信", enabled: false, active: true }, { id: "feishu", name: "飞书", enabled: false }],
      [{ id: "slack", name: "Slack", enabled: true }, { id: "dingtalk", name: "钉钉", enabled: false }],
    ];
    for (const providers of providerSets) {
      const requestedUrls: string[] = [];
      vi.stubGlobal("fetch", vi.fn(async (input: string | URL) => {
        const raw = typeof input === "string" ? input : input.toString();
        const url = new URL(raw, "http://console.test");
        requestedUrls.push(url.pathname + url.search);
        if (url.pathname === "/api/v1/auth/me") {
          return new Response(
            JSON.stringify({
              code: "ok",
              info: "",
              data: {
                userId: "u-1",
                isAdmin: true,
                workspaceMemberships: [{ workspaceId: "ws-1", organizationId: "org-99", role: "admin" }],
              },
            }),
            { headers: { "Content-Type": "application/json" } },
          );
        }
        if (url.pathname === "/auth/enterprise/providers") {
          return new Response(JSON.stringify({ providers }), { headers: { "Content-Type": "application/json" } });
        }
        return new Response(JSON.stringify({ code: "ok", info: "", data: [] }), { headers: { "Content-Type": "application/json" } });
      }));

      const user = userEvent.setup();
      renderEditor("/w/ws-1/agents/managed/new?method=form");
      await user.click(await screen.findByRole("tab", { name: /托管与接入/ }));

      const expectedLabel = providers[0].name;
      expect(await screen.findByRole("button", { name: new RegExp(expectedLabel) })).toBeTruthy();
      expect(requestedUrls).toContain("/auth/enterprise/providers?organizationId=org-99");
      for (const hiddenLabel of ["飞书", "Lark", "Slack", "企业微信", "钉钉"].filter((l) => l !== expectedLabel)) {
        expect(screen.queryByRole("button", { name: new RegExp(hiddenLabel) })).toBeNull();
      }
      cleanup();
    }
  });

  it("shows empty hint and enterprise IM settings link when no enterprise IM channel is enabled", async () => {
    vi.stubGlobal("fetch", vi.fn(async (input: string | URL) => {
      const url = new URL(typeof input === "string" ? input : input.toString(), "http://console.test");
      if (url.pathname === "/api/v1/auth/me") {
        return new Response(JSON.stringify({ code: "ok", info: "", data: { userId: "u-1", isAdmin: true } }), { headers: { "Content-Type": "application/json" } });
      }
      if (url.pathname === "/auth/enterprise/providers") {
        return new Response(
          JSON.stringify({
            providers: [
              { id: "feishu", name: "飞书", enabled: false, active: false },
              { id: "lark", name: "Lark", enabled: false, active: false },
              { id: "slack", name: "Slack", enabled: false, active: false },
              { id: "wecom", name: "企业微信", enabled: false, active: false },
              { id: "dingtalk", name: "钉钉", enabled: false, active: false },
            ],
          }),
          { headers: { "Content-Type": "application/json" } },
        );
      }
      return new Response(JSON.stringify({ code: "ok", info: "", data: [] }), { headers: { "Content-Type": "application/json" } });
    }));

    const user = userEvent.setup();
    renderEditor("/w/ws-1/agents/managed/new?method=form");
    await user.click(await screen.findByRole("tab", { name: /托管与接入/ }));

    expect(await screen.findByText("当前尚未配置启用企业 IM 通道。")).toBeTruthy();
    const link = screen.getByRole("link", { name: "前往企业 IM 设置" });
    expect(link.getAttribute("href")).toBe("/w/ws-1/settings?section=platform-im");
    for (const label of ["飞书", "Lark", "Slack", "企业微信", "钉钉"]) {
      expect(screen.queryByRole("button", { name: new RegExp(label) })).toBeNull();
    }
  });

  it("keeps existing disabled IM binding manageable until unbound, then returns to OpenAPI panel", async () => {
    const agent: AutopilotManagedAgent = {
      ...existingAgent(),
      channels: {
        openApiEnabled: true,
        imEnabled: true,
        imBindings: [
          {
            connectionId: "aim_lark_legacy",
            provider: "lark",
            enabled: true,
            botName: "Legacy Lark",
            maskedAppId: "cli_legacy…99",
            health: "ready",
            statusText: "已连接 · 运行中",
            updatedAt: "2026-12-06T08:00:00Z",
          },
        ],
      },
    };
    vi.mocked(autopilotApi.autopilotAgentsGet).mockResolvedValue({ code: "ok", info: "", data: agent });
    vi.mocked(autopilotApi.autopilotAgentsUnbindIM).mockResolvedValue({
      code: "ok",
      info: "",
      data: {
        ...agent,
        channels: { openApiEnabled: true, imEnabled: false, imBindings: [] },
      },
    });

    const user = userEvent.setup();
    renderEditor("/w/ws-1/agents/managed/ma_abc123");
    await screen.findByRole("tab", { name: "概览" });

    const larkBtn = await screen.findByRole("button", { name: /Lark/ });
    expect(await screen.findByRole("button", { name: /飞书/ })).toBeTruthy();
    expect(screen.queryByRole("button", { name: /Slack/ })).toBeNull();

    await user.click(larkBtn);
    expect(await screen.findByText("该通道当前未在组织企业 IM 设置中启用，仅保留已有绑定供停用或解绑。")).toBeTruthy();

    await user.click(screen.getByRole("button", { name: "解绑通道" }));
    expect(autopilotApi.autopilotAgentsUnbindIM).not.toHaveBeenCalled();
    await user.click(await screen.findByRole("button", { name: "确认解绑" }));
    await waitFor(() => expect(screen.queryByRole("button", { name: /Lark/ })).toBeNull());
    expect(screen.getByRole("button", { name: "配置 OpenAPI" })).toBeTruthy();
  });

  it("fails closed when enterprise providers fail to load and recovers after retry", async () => {
    let shouldFail = true;
    vi.stubGlobal("fetch", vi.fn(async (input: string | URL) => {
      const url = new URL(typeof input === "string" ? input : input.toString(), "http://console.test");
      if (url.pathname === "/api/v1/auth/me") {
        return new Response(JSON.stringify({ code: "ok", info: "", data: { userId: "u-1", isAdmin: true } }), { headers: { "Content-Type": "application/json" } });
      }
      if (url.pathname === "/auth/enterprise/providers") {
        if (shouldFail) {
          return new Response("upstream error", { status: 500 });
        }
        return new Response(JSON.stringify({ providers: [{ id: "feishu", name: "飞书", enabled: true }] }), { headers: { "Content-Type": "application/json" } });
      }
      return new Response(JSON.stringify({ code: "ok", info: "", data: [] }), { headers: { "Content-Type": "application/json" } });
    }));

    const user = userEvent.setup();
    renderEditor("/w/ws-1/agents/managed/new?method=form");
    await user.click(await screen.findByRole("tab", { name: /托管与接入/ }));

    expect(await screen.findByText("无法读取已启用的企业 IM 通道。")).toBeTruthy();
    for (const label of ["飞书", "Lark", "Slack", "企业微信", "钉钉"]) {
      expect(screen.queryByRole("button", { name: new RegExp(label) })).toBeNull();
    }

    shouldFail = false;
    await user.click(screen.getByRole("button", { name: "重试" }));
    expect(await screen.findByRole("button", { name: /飞书/ })).toBeTruthy();
    expect(screen.queryByText("无法读取已启用的企业 IM 通道。")).toBeNull();
  });

  it("shows localized IM conflict error, reload button on 409 save conflict, and localized publish blockers", async () => {
    const initial = existingAgent();
    const updated = { ...initial, revision: 2, name: "后台已更新名称" };
    vi.mocked(autopilotApi.autopilotAgentsGet)
      .mockResolvedValueOnce({ code: "ok", info: "", data: initial })
      .mockResolvedValueOnce({ code: "ok", info: "", data: updated });
    vi.mocked(autopilotApi.autopilotAgentsSave).mockRejectedValueOnce(
      Object.assign(new Error("conflict"), { status: 409, code: "autopilot.conflict" }),
    );
    vi.mocked(autopilotApi.autopilotAgentsBindIM).mockRejectedValueOnce(
      Object.assign(new Error("conflict"), { status: 409, code: "autopilot.im_app_already_bound" }),
    );
    vi.mocked(autopilotApi.autopilotAgentsPublishPreview).mockResolvedValueOnce({
      code: "ok",
      info: "",
      data: {
        draftRevision: 2,
        previewDigest: "sha256:" + "a".repeat(64),
        automationAvailable: false,
        interactionAvailable: false,
        blockers: ["mcp_automation_unavailable", "mcp_requires_workspace_environment"],
      },
    });

    const user = userEvent.setup();
    renderEditor("/w/ws-1/agents/managed/ma_abc123");

    await user.click(await screen.findByRole("button", { name: "编辑配置" }));
    const nameInput = await screen.findByDisplayValue("值守智能体");
    await user.clear(nameInput);
    await user.type(nameInput, "本地修改");
    await user.click(screen.getByRole("button", { name: "保存草稿" }));

    expect(await screen.findByText("检测到后台版本已更新，请重新加载最新配置后再保存。")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "重新加载最新配置" }));
    expect(await screen.findByDisplayValue("后台已更新名称")).toBeTruthy();

    await user.click(screen.getByRole("button", { name: "预览发布" }));
    const previewDialog = await screen.findByRole("dialog", { name: "预览发布" });
    expect(within(previewDialog).getByText(/使用「工作区共享凭据」模式的 MCP 必须先/)).toBeTruthy();
    expect(within(previewDialog).getByText(/包含个人授权（OBO）模式的 MCP：支持发布后在 IM 与 OpenAPI 对话中使用/)).toBeTruthy();
    expect(within(previewDialog).queryByText("mcp_requires_workspace_environment")).toBeNull();
    await user.click(within(previewDialog).getByRole("button", { name: "取消" }));

    await user.click(screen.getByRole("tab", { name: "概览" }));
    await user.click(await screen.findByRole("button", { name: /飞书/ }));
    await user.type(screen.getByLabelText("App ID"), "cli_dup");
    await user.type(screen.getByLabelText("App Secret"), "sec_dup");
    await user.click(screen.getByRole("button", { name: "校验并绑定通道" }));
    expect(await screen.findByText(/该企业 IM 应用（App ID）已绑定到其他 Managed Agent/)).toBeTruthy();
  });

  it("预览返回其他修订时禁止直接发布，允许重新加载最新配置", async () => {
    const agent = existingAgent();
    vi.mocked(autopilotApi.autopilotAgentsGet).mockResolvedValueOnce({ code: "ok", info: "", data: agent })
      .mockResolvedValue({ code: "ok", info: "", data: { ...agent, revision: 2, name: "最新配置" } });
    vi.mocked(autopilotApi.autopilotAgentsPublishPreview).mockResolvedValueOnce({
      code: "ok", info: "", data: { draftRevision: 2, previewDigest: "preview", automationAvailable: true, interactionAvailable: true, blockers: [] },
    });
    const user = userEvent.setup();
    renderEditor("/w/ws-1/agents/managed/ma_abc123?tab=config");
    await user.click(await screen.findByRole("button", { name: "预览发布" }));
    const reload = await screen.findByRole("button", { name: "重新加载最新配置" });
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(autopilotApi.autopilotAgentsPublish).not.toHaveBeenCalled();
    await user.click(reload);
    expect(await screen.findByDisplayValue("最新配置")).toBeTruthy();
  });

  it("blocks deletion in editor when Managed Agent is in use", async () => {
    const agent = existingAgent();
    vi.mocked(autopilotApi.autopilotAgentsGet).mockResolvedValue({ code: "ok", info: "", data: agent });
    vi.mocked(autopilotApi.autopilotAgentUsageList).mockResolvedValue({
      code: "ok",
      info: "",
      data: [{ kind: "published", definitionId: "flow-1", agentVersion: 1 }],
      total: 1,
    });

    const user = userEvent.setup();
    renderEditor("/w/ws-1/agents/managed/ma_abc123");

    await user.click(await screen.findByRole("button", { name: "删除" }));
    const blockedDialog = await screen.findByRole("dialog", { name: "删除 Managed Agent" });
    expect(await within(blockedDialog).findByText(/这个 Agent 有 1 条引用，无法删除/)).toBeTruthy();
    expect(within(blockedDialog).getByRole("button", { name: "确认删除" })).toHaveProperty("disabled", true);
    await user.click(within(blockedDialog).getByRole("link", { name: "查看引用影响" }));
    expect((await screen.findByRole("tab", { name: "版本历史" })).getAttribute("aria-selected")).toBe("true");
    expect(screen.getByRole("button", { name: "查看引用影响" }).getAttribute("aria-expanded")).toBe("true");
    expect(await screen.findByRole("link", { name: "flow-1" })).toBeTruthy();
  });

  it("deletes unused Managed Agent from editor and navigates back to list", async () => {
    const agent = existingAgent();
    vi.mocked(autopilotApi.autopilotAgentsGet).mockResolvedValue({ code: "ok", info: "", data: agent });
    vi.mocked(autopilotApi.autopilotAgentsList).mockResolvedValue({ code: "ok", info: "", data: [], total: 0 });
    vi.mocked(autopilotApi.autopilotSessionsList).mockResolvedValue({ code: "ok", info: "", data: [], total: 0 });
    vi.mocked(autopilotApi.autopilotAgentUsageList).mockResolvedValue({ code: "ok", info: "", data: [], total: 0 });
    vi.mocked(autopilotApi.autopilotAgentsDelete).mockResolvedValue({ code: "ok", info: "", data: { deleted: true } });

    const user = userEvent.setup();
    renderEditor("/w/ws-1/agents/managed/ma_abc123");

    await user.click(await screen.findByRole("button", { name: "删除" }));
    const readyDialog = await screen.findByRole("dialog", { name: "删除 Managed Agent" });
    await waitFor(() => expect(within(readyDialog).getByRole("button", { name: "确认删除" })).toHaveProperty("disabled", false));
    await user.click(within(readyDialog).getByRole("button", { name: "确认删除" }));

    await waitFor(() => expect(autopilotApi.autopilotAgentsDelete).toHaveBeenCalledWith("ma_abc123", { workspaceId: "ws-1" }));
    expect(await screen.findByRole("heading", { name: "Managed Agents", level: 1 })).toBeTruthy();
  });

  it("normalizes legacy obo enterprise_connector MCP binding to bot and enables saving draft", async () => {
    const legacy = {
      ...existingAgent(),
      mcpBindings: [{ mcpId: "mcp/1f00aefa-1b21-5500-85b7-5630ebcdf5dd@1.0.0", credentialMode: "obo" as const, toolPolicies: {} }],
      channels: {
        openApiEnabled: false,
        imEnabled: true,
        imBindings: [{
          connectionId: "conn-1",
          provider: "feishu",
          displayName: "Sky Developer",
          appIdMasked: "cli_***",
          enabled: true,
          createdAt: "2026-12-05T10:00:00Z",
          updatedAt: "2026-12-05T10:00:00Z",
        }],
      },
    };
    vi.mocked(autopilotApi.autopilotAgentsGet).mockResolvedValue({ code: "ok", info: "", data: legacy });
    vi.mocked(autopilotApi.autopilotAgentsSave).mockImplementation(async (body) => ({
      code: "ok",
      info: "",
      data: { ...legacy, mcpBindings: body.agent.mcpBindings ?? [], revision: 2 },
    }));
    vi.stubGlobal("fetch", vi.fn(async (input: string | URL) => {
      const url = new URL(typeof input === "string" ? input : input.toString(), "http://console.test");
      if (url.pathname === "/api/v1/auth/me") {
        return new Response(JSON.stringify({ code: "ok", info: "", data: { userId: "u-1", isAdmin: true } }), { headers: { "Content-Type": "application/json" } });
      }
      if (url.pathname === "/api/v1/marketplace/asset-list" && url.searchParams.get("kind") === "mcp" && url.searchParams.get("scope") === "public") {
        return new Response(JSON.stringify({
          code: "ok",
          info: "",
          data: [{
            id: "1f00aefa-1b21-5500-85b7-5630ebcdf5dd",
            kind: "mcp",
            scope: "public",
            name: "lark",
            displayName: "飞书",
            builtin: true,
            status: "active",
            authorUserId: "system",
            latestVersion: "1.0.0",
            releases: [{
              version: "1.0.0",
              digest: "sha256:lark",
              content: {
                mcpServers: {
                  lark: { type: "remote_mcp", url: "https://builtin.skymythos.internal/lark", auth: { type: "enterprise_connector" } },
                },
              },
            }],
          }],
          total: 1,
        }), { headers: { "Content-Type": "application/json" } });
      }
      return new Response(JSON.stringify({ code: "ok", info: "", data: [], total: 0 }), { headers: { "Content-Type": "application/json" } });
    }));

    const user = userEvent.setup();
    renderEditor("/w/ws-1/agents/managed/ma_abc123?tab=config");

    const saveBtn = await screen.findByRole("button", { name: "保存草稿" });
    await waitFor(() => expect(saveBtn).toHaveProperty("disabled", false));
    await user.click(saveBtn);

    await waitFor(() => expect(autopilotApi.autopilotAgentsSave).toHaveBeenCalledWith(
      expect.objectContaining({
        workspaceId: "ws-1",
        expectedRevision: 1,
        agent: expect.objectContaining({
          mcpBindings: [expect.objectContaining({ mcpId: "mcp/1f00aefa-1b21-5500-85b7-5630ebcdf5dd@1.0.0", credentialMode: "bot" })],
        }),
      }),
    ));
  });
});
