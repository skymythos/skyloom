// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { ApiClientError } from "../api/errors";
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter, Link, MemoryRouter, Route, RouterProvider, Routes } from "react-router-dom";
import { useState, type ReactNode } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ConsolePreferencesProvider } from "../components/console-preferences";
import { listAdminTrackerConnectors, getTrackerOAuthConfig, saveAdminTrackerConnector, saveTrackerOAuthConfig } from "../api/tracker-connectors";
import { listAdminGitConnectors, listEnterpriseProviders, listWorkspaceConnectorDefinitions, saveWorkspaceConnectorDefinition, listSandboxProviderInstances, getCurrentIdentity, getEmbeddingGateways, getLLMGateways, getWorkspaceLLMCredentials, deleteWorkspaceLLMCredential, listManagedWorkspaces, listOrganizations, listPlatformKnowledgeModels, saveAccountProfile, saveEmbeddingConnection, savePlatformKnowledgeModel, setWorkspaceLLMCredential } from "../lib/http-api";
import { addExistingWorkspaceMember } from "../lib/workspace-access";
import { SettingsPage } from "./settings-page";
import { WorkspaceSettingsPage } from "./workspace-settings-page";


const openGitEditor = vi.hoisted(() => vi.fn());

vi.mock("../lib/workspace-settings-api", async original => ({
  ...await original<typeof import("../lib/workspace-settings-api")>(),
  getWorkspaceSettings: vi.fn().mockResolvedValue({ id: "platform-engineering", name: "Platform Engineering", status: "active", revision: 1 }),
  getWorkspaceModelDefault: vi.fn().mockResolvedValue({ workspaceId: "platform-engineering", modelKey: "", revision: 0 }),
}));

vi.mock("../lib/workspace-access", () => ({
  addExistingWorkspaceMember: vi.fn().mockResolvedValue({}),
  getWorkspaceAccess: vi.fn().mockResolvedValue({
    members: [
      { userId: "admin-1", email: "admin@example.com", displayName: "Admin", status: "active", role: "workspace_admin", joinedAt: "2026-08-01T00:00:00Z" },
      { userId: "member-1", email: "member@example.com", displayName: "Member", status: "active", role: "workspace_member", joinedAt: "2026-08-02T00:00:00Z" },
    ],
    invitations: [],
  }),
}));

vi.mock("../lib/auth-api", async importOriginal => {
  const actual = await importOriginal<typeof import("../lib/auth-api")>();
  const { useQuery } = await import("@tanstack/react-query");
  return {
    ...actual,
    AUTH_ME_QUERY_KEY: ["auth", "me"] as const,
    getCurrentIdentity: () => import("../lib/http-api").then((m) => m.getCurrentIdentity()),
    useCurrentIdentity: (options?: Record<string, unknown>) =>
      useQuery({ queryKey: ["auth", "me"], queryFn: () => import("../lib/http-api").then((m) => m.getCurrentIdentity()), staleTime: 60_000, retry: false, ...options }),
  };
});
vi.mock("../lib/http-api", () => ({
  getCurrentIdentity: vi.fn().mockResolvedValue({ userId: "admin-1", displayName: "Admin", email: "admin@example.com", platformRole: "admin", isAdmin: true, isSystemAdmin: true, workspaceMemberships: [{ workspaceId: "platform-engineering", role: "workspace_admin" }], organizations: [{ id: "org-1", slug: "acme", name: "Acme", status: "active", revision: 1 }] }),
  listOrganizations: vi.fn().mockResolvedValue([
    { id: "org-1", slug: "acme", name: "Acme", status: "active", revision: 1, createdAt: "2026-08-01T00:00:00Z", memberCount: 12, enterpriseProviders: [{ id: "lark", name: "飞书 / Lark", enabled: true, active: true, loginEnabled: true, contentGrantEnabled: true }] },
    { id: "org-2", slug: "northwind", name: "Northwind", status: "active", revision: 2, createdAt: "2026-08-02T00:00:00Z", memberCount: 3, enterpriseProviders: [] },
  ]),
  createOrganization: vi.fn(),
  listDevelopmentEnvironments: vi.fn().mockResolvedValue([
    { id: "dev-1", ownerId: "admin-1", name: "admin-dev", size: "standard", status: "running", ready: true },
  ]),
  listObservabilityRuns: vi.fn().mockResolvedValue([
    { runId: "run-1", workspaceId: "platform-engineering", taskId: "task-1", ownerUserId: "admin-1", title: "真实运行", status: "completed", availability: "available", startedAt: new Date(Date.now() - 60_000).toISOString(), detailExpiresAt: "2026-09-20T00:00:00Z", indexExpiresAt: "2026-11-20T00:00:00Z", durationMillis: 1000, turns: 2, toolCalls: 3, inputTokens: 1000, outputTokens: 500, estimatedCostUsd: 1.25, providerId: "openai", modelId: "gpt-5" },
  ]),
  listAvailableModels: vi.fn().mockResolvedValue([{ gatewayId: "gw-1", gatewayName: "Gateway", logicalName: "GPT-5", profile: "coding", providerId: "openai", modelId: "gpt-5", protocol: "openai-responses" }]),
  listAgentRuntimes: vi.fn().mockResolvedValue([]),
  listAdminGitConnectors: vi.fn().mockResolvedValue([]),
  getLLMGateways: vi.fn().mockResolvedValue([]),
  getEmbeddingGateways: vi.fn().mockResolvedValue([{ id: "embedding-1", name: "Embedding Gateway", baseUrl: "https://embedding.example.com/v1", models: [{ providerId: "openai", modelId: "BAAI/bge-m3", embeddingDimension: 1024 }], revision: 1 }]),
  getEmbeddingGatewayOptions: vi.fn().mockResolvedValue({ builtin: { available: false, models: [], unavailableReason: "not_configured" }, custom: { gatewayId: "embedding-1" } }),
  saveEmbeddingConnection: vi.fn(),
  getPlatformEmbeddingCredentials: vi.fn().mockResolvedValue([{ gatewayId: "embedding-1", configured: true, revision: 1 }]),
  discoverEmbeddingGatewayModels: vi.fn(), probeEmbeddingGateway: vi.fn(),
  getWorkspaceLLMCredentials: vi.fn().mockResolvedValue([{ workspaceId: "platform-engineering", gatewayId: "gw-1", configured: false, source: "unknown", revision: 0 }]),
  setWorkspaceLLMCredential: vi.fn(),
  deleteWorkspaceLLMCredential: vi.fn(),
  listCapabilities: vi.fn().mockResolvedValue([]),
  listEnterpriseProviders: vi.fn().mockResolvedValue([]),
  listSandboxProviderInstances: vi.fn().mockResolvedValue([]),
  listManagedWorkspaces: vi.fn().mockResolvedValue([{ id: "platform-engineering", organizationId: "org-1", name: "Platform Engineering", region: "ap-southeast-1", status: "active", revision: 1, public: true, createdAt: "2026-08-01T00:00:00Z", updatedAt: "2026-08-01T00:00:00Z" }]),
  createManagedWorkspace: vi.fn(),
  archiveManagedWorkspace: vi.fn(),
  restoreManagedWorkspace: vi.fn(),
  getAccountProfile: vi.fn().mockResolvedValue({ userId: "admin-1", displayName: "Admin", title: "Platform Engineer", department: "Platform Engineering", employeeId: "PE-0042", manager: "Alex", timezone: "Asia/Shanghai", language: "zh-CN", theme: "light", taskNotifications: true, approvalNotifications: true, revision: 2, userRevision: 3, updatedAt: "2026-08-20T00:00:00Z" }),
  saveAccountProfile: vi.fn(),
  listWorkspaceModelPolicies: vi.fn().mockResolvedValue([]),
  saveWorkspaceModelPolicy: vi.fn(),
  listWorkspaceConnectorDefinitions: vi.fn().mockResolvedValue([]),
  saveWorkspaceConnectorDefinition: vi.fn(),
  listPlatformKnowledgeModels: vi.fn().mockResolvedValue([
    { id: "model-1", gatewayId: "embedding-1", gatewayModel: "BAAI/bge-m3", displayName: "BAAI/bge-m3", type: "embedding", default: true, parameters: { interfaceType: "openai", embeddingDimension: 1024 }, revision: 1, updatedBy: "admin-1", updatedAt: "2026-08-26T12:00:00Z", projections: [] },
  ]),
  savePlatformKnowledgeModel: vi.fn(),
  listPlatformUsers: vi.fn().mockResolvedValue([
    { userId: "admin-1", email: "admin@example.com", displayName: "Admin", status: "active", platformRole: "admin", workspaceMemberships: [{ workspaceId: "platform-engineering", role: "workspace_admin" }] },
  ]),
  setPlatformUserRole: vi.fn(),
  setPlatformUserStatus: vi.fn(),
}));
vi.mock("../api/tracker-connectors", () => ({
  listAdminTrackerConnectors: vi.fn().mockResolvedValue([]),
  saveAdminTrackerConnector: vi.fn(),
  getTrackerOAuthConfig: vi.fn(),
  saveTrackerOAuthConfig: vi.fn(),
}));
vi.mock("./llm-gateway-settings-page", () => ({ LLMGatewaySettingsPage: function ModelSettingsEditor({ section = "gateway" }: { section?: string }) {
  const [draft, setDraft] = useState("");
  return <div>Gateway editor <span data-testid="model-settings-section">{section}</span><input aria-label="模型设置草稿" value={draft} onChange={(event) => setDraft(event.target.value)} /></div>;
} }));
vi.mock("./git-services-settings-page", () => ({
  GitServicesSettingsPage: () => <div>Git editor</div>,
  GitConnectorEditor: ({ children }: { children: (openEditor: typeof openGitEditor) => ReactNode }) => <>{children(openGitEditor)}</>,
}));
vi.mock("./runtime-settings-page", () => ({ RuntimeSettingsPage: () => <div>Runtime editor</div> }));
vi.mock("./sandbox-runtime-settings-page", () => ({ SandboxRuntimeSettingsPage: () => <div>Runtime editor</div> }));
vi.mock("./enterprise-connector-settings-page", () => ({
  EnterpriseConnectorSettingsPage: ({ organization }: { organization: { name: string } }) => <div>Enterprise editor for {organization.name}</div>,
  isSupportedEnterpriseProvider: (value: string) => ["lark", "feishu", "slack", "wecom", "dingtalk"].includes(value),
}));
vi.mock("./workspace-members-settings-page", () => ({ WorkspaceMembersSettingsPage: () => <div>Members editor</div> }));

import githubIcon from "../assets/connectors/github.svg";
import gitlabIcon from "../assets/connectors/gitlab.svg";
import slackIcon from "../assets/connectors/slack.svg";
import linearIcon from "../assets/connectors/linear.svg";
import jiraIcon from "../assets/connectors/jira.svg";
import larkIcon from "../assets/connectors/lark.png";

const brandSources: Record<string, string> = { github: githubIcon, gitlab: gitlabIcon, lark: larkIcon, feishu: larkIcon, slack: slackIcon, linear: linearIcon, jira: jiraIcon };

afterEach(() => {
  cleanup();
  delete window.__FUSION_CONFIG__;
});

describe("SettingsPage", () => {
  it("Assistant、Memory 和 Agent CLI 共用存活的编辑实例，切换时保留草稿", async () => {
    const user = userEvent.setup();
    render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={["/w/platform-engineering/settings?section=platform-chat-agent"]}>
      <Link to="?section=platform-chat-agent">切换 Assistant Agent</Link><Link to="?section=platform-memory">切换 Memory</Link><Link to="?section=platform-agent-cli">切换 Agent CLI</Link><SettingsPage />
    </MemoryRouter></QueryClientProvider>);
    await user.type(await screen.findByRole("textbox", { name: "模型设置草稿" }), "pending gateway draft");
    for (const menu of ["切换 Memory", "切换 Agent CLI", "切换 Assistant Agent"]) {
      await user.click(screen.getByRole("link", { name: menu }));
      expect((screen.getByRole("textbox", { name: "模型设置草稿" }) as HTMLInputElement).value).toBe("pending gateway draft");
    }
  });

  it.each([
    ["platform-ai-gateway", "MaaS Gateway"], ["platform-chat-agent", "Assistant Agent"], ["platform-agent-cli", "Agent CLI"],
  ])("Operations 可直接访问 %s，无需依赖组织接口", async (section, title) => {
    vi.mocked(getCurrentIdentity).mockResolvedValueOnce({ userId: "ops", platformRole: "operations", displayName: "Ops", isAdmin: false, workspaceMemberships: [] });
    vi.mocked(listOrganizations).mockClear();
    render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={[`/w/platform-engineering/settings?section=${section}`]}><SettingsPage /></MemoryRouter></QueryClientProvider>);
    expect(await screen.findByRole("heading", { name: title })).toBeTruthy();
    expect(listOrganizations).not.toHaveBeenCalled();
  });

  it("Operations 不能通过独立 URL 访问 Memory 配置", async () => {
    vi.mocked(getCurrentIdentity).mockResolvedValueOnce({ userId: "ops", platformRole: "operations", displayName: "Ops", isAdmin: false, workspaceMemberships: [] });
    render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={["/w/platform-engineering/settings?section=platform-memory"]}><SettingsPage /></MemoryRouter></QueryClientProvider>);
    expect(await screen.findByText("需要 Admin 权限")).toBeTruthy();
    expect(screen.queryByTestId("model-settings-section")).toBeNull();
  });

  it("CE Admin 可访问 Memory 配置，且直连 platform-roles 提示社区版不支持自定义角色", async () => {
    window.__FUSION_CONFIG__ = { workMode: "all", edition: "ce" };
    vi.mocked(getCurrentIdentity).mockResolvedValueOnce({ userId: "ce-admin", platformRole: "admin", displayName: "CE Admin", isAdmin: true, isSystemAdmin: true, platformPermissions: ["platform.capabilities:manage", "platform.ai_gateway:manage"], workspaceMemberships: [{ workspaceId: "platform-engineering", role: "workspace_admin" }] });
    render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={["/w/platform-engineering/settings?section=platform-memory"]}><SettingsPage /></MemoryRouter></QueryClientProvider>);
    expect((await screen.findByTestId("model-settings-section")).textContent).toBe("memory");
    cleanup();
    vi.mocked(getCurrentIdentity).mockResolvedValueOnce({ userId: "ce-admin", platformRole: "admin", displayName: "CE Admin", isAdmin: true, isSystemAdmin: true, platformPermissions: ["platform.capabilities:manage"], workspaceMemberships: [{ workspaceId: "platform-engineering", role: "workspace_admin" }] });
    render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={["/w/platform-engineering/settings?section=platform-roles"]}><SettingsPage /></MemoryRouter></QueryClientProvider>);
    expect(await screen.findByText("社区版不支持自定义角色")).toBeTruthy();
    expect(screen.queryByText("需要 Admin 权限")).toBeNull();
  });

  it("redirects the legacy workspace profile link to the account page", async () => {
    render(<QueryClientProvider client={new QueryClient()}><MemoryRouter initialEntries={["/w/platform-engineering/settings?section=profile"]}><Routes>
      <Route path="/w/:workspaceId/settings" element={<SettingsPage />} />
      <Route path="/account/profile" element={<h1>个人资料新入口</h1>} />
    </Routes></MemoryRouter></QueryClientProvider>);
    expect(await screen.findByRole("heading", { name: "个人资料新入口" })).toBeTruthy();
  });

  it("projects the Demo Team overview with real workspace data", async () => {
    render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={["/w/platform-engineering/settings?section=team-overview&overviewMode=records"]}><SettingsPage /></MemoryRouter></QueryClientProvider>);

    expect(await screen.findByRole("heading", { name: "Workspace 总览" })).toBeTruthy();
    expect(screen.getAllByRole("heading", { level: 1 })).toHaveLength(1);
    await userEvent.setup().click(screen.getByRole("button", { name: "成员与模型用量" }));
    expect(await screen.findByText(/个人云电脑不纳入 Team 聚合/)).toBeTruthy();
    expect(screen.getByRole("heading", { name: "成员用量" })).toBeTruthy();
    expect(screen.getByText("Admin")).toBeTruthy();
    expect(screen.getAllByText("GPT-5").length).toBeGreaterThan(0);
    expect(screen.getAllByText("US$1.25").length).toBeGreaterThan(0);
  });

  it.each([
    ["team-members", "成员用量", "真实 Task Owner 归属"],
    ["team-cost", "成本分析", "成员成本"],
    ["cost", "成本分析", "成员成本"],
  ])("projects the %s Team section without synthetic metrics", async (section, title, content) => {
    render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={[`/w/platform-engineering/settings?section=${section}`]}><SettingsPage /></MemoryRouter></QueryClientProvider>);

    expect(await screen.findByRole("heading", { name: title, level: 1 })).toBeTruthy();
    expect(screen.getAllByText(new RegExp(content)).length).toBeGreaterThan(0);
  });

  it.each([
    ["organization", "企业信息", "Platform Engineering"],
    ["usage", "用量看板", "我的最近任务"],
    ["preferences", "偏好设置", "平台偏好"],
  ])("opens the %s account section for a normal account route", async (section, title, content) => {
    render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={[`/w/platform-engineering/settings?section=${section}`]}><SettingsPage /></MemoryRouter></QueryClientProvider>);
    expect(await screen.findByRole("heading", { name: title })).toBeTruthy();
    expect((await screen.findAllByText(new RegExp(content))).length).toBeGreaterThan(0);
  });

  it("keeps the account appearance selector browser-local", async () => {
    const user = userEvent.setup();
    vi.mocked(saveAccountProfile).mockClear();
    window.localStorage.setItem("fusion-theme", "light");
    render(<ConsolePreferencesProvider><QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={["/w/platform-engineering/settings?section=preferences"]}><SettingsPage /></MemoryRouter></QueryClientProvider></ConsolePreferencesProvider>);

    const appearance = await screen.findByLabelText("账号外观");
    await user.click(appearance);
    await user.click(await screen.findByRole("option", { name: "暗黑" }));

    expect(window.localStorage.getItem("fusion-theme")).toBe("dark");
    expect(document.documentElement.dataset.themePreference).toBe("dark");
    expect(saveAccountProfile).not.toHaveBeenCalled();
    window.localStorage.removeItem("fusion-theme");
  });

  it.each([
    ["platform-workspaces", "Workspace", "Platform Engineering"],
    ["workspaces", "Workspace", "Platform Engineering"],
    ["platform-workspace-members", "Platform Engineering", "Members editor"],
    ["platform-workspace-llm", "Platform Engineering", "LLM 网关凭据"],
    ["platform-im", "企业身份", "Enterprise editor for Acme"],
    ["enterprise-connectors", "企业身份", "Enterprise editor for Acme"],
    ["platform-ai-gateway", "MaaS Gateway", "添加网关"],
    ["platform-llm", "MaaS Gateway", "添加网关"],
    ["gateways", "MaaS Gateway", "添加网关"],
    ["platform-chat-agent", "Assistant Agent", "chat-agent"],
    ["platform-memory", "Memory", "memory"],
    ["platform-agent-cli", "Agent CLI", "agent-cli"],
    ["platform-git", "连接器目录", "平台公网地址"],
    ["git", "连接器目录", "平台公网地址"],
    ["platform-sandbox", "Sandbox Cluster", "Runtime editor"],
    ["sandbox", "Sandbox Cluster", "Runtime editor"],
    ["platform-connectors", "连接器目录", "平台公网地址"],
  ])("projects the %s Platform section onto real control-plane data", async (section, title, content) => {
    render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={[`/w/platform-engineering/settings?section=${section}`]}><SettingsPage /></MemoryRouter></QueryClientProvider>);

    expect(await screen.findByRole("heading", { name: title })).toBeTruthy();
    expect((await screen.findAllByText(new RegExp(content))).length).toBeGreaterThan(0);
  });

  it("直接展示统一列表，Git 配置打开对应连接器而不切分类", async () => {
    openGitEditor.mockClear();
    const connector = { id: "github", name: "GitHub", provider: "github" as const, baseUrl: "https://github.com", apiBaseUrl: "https://api.github.com", enabled: true, revision: 7 };
    vi.mocked(listAdminGitConnectors).mockResolvedValueOnce([connector]);
    const user = userEvent.setup();
    const router = createMemoryRouter([{ path: "/w/:workspaceId/settings", element: <SettingsPage /> }], { initialEntries: ["/w/platform-engineering/settings?section=platform-connectors"] });
    render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><RouterProvider router={router} /></QueryClientProvider>);
    const list = await screen.findByRole("list", { name: "连接器列表" });
    expect(screen.getByRole("heading", { name: "连接器目录", level: 1 })).toBeTruthy();
    expect(screen.queryByRole("tablist")).toBeNull();
    expect(screen.getAllByRole("heading", { level: 1 })).toHaveLength(1);
    const configure = within(list).getByRole("button", { name: "配置 GitHub" });
    await user.click(configure);
    expect(openGitEditor).toHaveBeenLastCalledWith(configure, connector);
    expect(screen.queryByRole("button", { name: "添加连接器" })).toBeNull();
    expect(screen.queryByText("Git editor")).toBeNull();
    expect(router.state.location.search).toBe("?section=platform-connectors");
  });

  it("Tracker 与 Git 共用卡片网格，并以最新 revision 启停部署级条目", async () => {
    const user = userEvent.setup();
    const linear = { id: "linear", name: "Linear", provider: "linear", baseUrl: "https://linear.app", apiBaseUrl: "https://api.linear.app/graphql", enabled: true, revision: 2 };
    vi.mocked(listAdminGitConnectors).mockResolvedValueOnce([{ id: "github", name: "GitHub", provider: "github", baseUrl: "https://github.com", apiBaseUrl: "https://api.github.com", enabled: true, revision: 1 }]);
    vi.mocked(listAdminTrackerConnectors).mockResolvedValueOnce([linear]).mockResolvedValueOnce([{ ...linear, enabled: false, revision: 3 }]);
    vi.mocked(saveAdminTrackerConnector).mockClear().mockResolvedValueOnce({ ...linear, enabled: false, revision: 3 }).mockResolvedValueOnce({ ...linear, enabled: true, revision: 4 });
    render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={["/w/platform-engineering/settings?section=platform-connectors"]}><SettingsPage /></MemoryRouter></QueryClientProvider>);
    const list = await screen.findByRole("list", { name: "连接器列表" });
    expect(screen.getAllByRole("list")).toHaveLength(1);
    expect(within(list).getByRole("listitem", { name: "GitHub" }).getAttribute("data-slot")).toBe("connector-card");
    const card = within(list).getByRole("listitem", { name: "Linear" });
    expect(card.getAttribute("data-slot")).toBe("connector-card");
    expect(within(card).getByText(linear.baseUrl)).toBeTruthy();
    expect(within(card).getByText(linear.apiBaseUrl)).toBeTruthy();
    expect(within(card).queryByText("成员可见")).toBeNull();
    expect(screen.queryByRole("heading", { name: "Tracker 服务" })).toBeNull();
    const trackerSwitch = await screen.findByRole("switch", { name: "Linear 已启用" });
    expect(trackerSwitch.getAttribute("aria-checked")).toBe("true");
    await user.click(trackerSwitch);
    await waitFor(() => expect(saveAdminTrackerConnector).toHaveBeenCalledWith({ connector: { ...linear, enabled: false }, expectedRevision: 2 }));
    await waitFor(() => expect(trackerSwitch.getAttribute("aria-checked")).toBe("false"));
    await waitFor(() => expect(trackerSwitch.hasAttribute("disabled")).toBe(false));
    await user.click(trackerSwitch);
    await waitFor(() => expect(saveAdminTrackerConnector).toHaveBeenLastCalledWith({ connector: { ...linear, enabled: true, revision: 3 }, expectedRevision: 3 }));
  });

  it("等待 Tracker 时保留加载状态，全部源为空只展示一个空态", async () => {
    let finish!: (value: []) => void;
    vi.mocked(listAdminTrackerConnectors).mockReturnValueOnce(new Promise(resolve => { finish = resolve; }));
    render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={["/w/platform-engineering/settings?section=platform-connectors"]}><SettingsPage /></MemoryRouter></QueryClientProvider>);
    expect(await screen.findByText("正在加载连接器…")).toBeTruthy();
    expect(screen.queryByText("当前没有可管理连接器")).toBeNull();
    await act(async () => finish([]));
    expect(await screen.findByText("当前没有可管理连接器")).toBeTruthy();
    expect(screen.getAllByText("当前没有可管理连接器")).toHaveLength(1);
    expect(screen.queryByRole("list")).toBeNull();
  });

  it("Tracker 查询失败仍保留同一网格中的其他连接器", async () => {
    vi.mocked(listAdminGitConnectors).mockResolvedValueOnce([{ id: "github", name: "GitHub", provider: "github", baseUrl: "https://github.com", apiBaseUrl: "https://api.github.com", enabled: true, revision: 1 }]);
    vi.mocked(listAdminTrackerConnectors).mockRejectedValueOnce(new Error("unavailable"));
    render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={["/w/platform-engineering/settings?section=platform-connectors"]}><SettingsPage /></MemoryRouter></QueryClientProvider>);
    expect(await screen.findByText("Tracker 服务加载失败，请刷新后重试。")).toBeTruthy();
    const list = screen.getByRole("list", { name: "连接器列表" });
    expect(within(list).getByRole("listitem", { name: "GitHub" })).toBeTruthy();
    expect(screen.queryByText("当前没有可管理连接器")).toBeNull();
  });

  it("仅 Tracker 请求失败时展示错误而不是成功空态", async () => {
    vi.mocked(listAdminTrackerConnectors).mockRejectedValueOnce(new Error("unavailable"));
    render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={["/w/platform-engineering/settings?section=platform-connectors"]}><SettingsPage /></MemoryRouter></QueryClientProvider>);
    expect(await screen.findByText("Tracker 服务加载失败，请刷新后重试。")).toBeTruthy();
    expect(screen.queryByText("当前没有可管理连接器")).toBeNull();
    expect(screen.getAllByText("Tracker 服务加载失败，请刷新后重试。")).toHaveLength(1);
  });

  it("Tracker 启停失败保留原状态并展示错误", async () => {
    const linear = { id: "linear", name: "Linear", provider: "linear", baseUrl: "https://linear.app", apiBaseUrl: "https://api.linear.app/graphql", enabled: true, revision: 2 };
    vi.mocked(listAdminTrackerConnectors).mockResolvedValueOnce([linear]);
    vi.mocked(saveAdminTrackerConnector).mockRejectedValueOnce(new ApiClientError(409, "tracker_connector.revision_conflict", "conflict", undefined));
    render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={["/w/platform-engineering/settings?section=platform-connectors"]}><SettingsPage /></MemoryRouter></QueryClientProvider>);
    const control = await screen.findByRole("switch", { name: "Linear 已启用" });
    await userEvent.click(control);
    expect(await screen.findByText("Tracker 服务更新失败，请刷新后重试。")).toBeTruthy();
    expect(control.getAttribute("aria-checked")).toBe("true");
    expect(control.hasAttribute("disabled")).toBe(false);
  });

  it("无 platform.im_connectors:manage 权限不请求或展示缓存中的部署级 Tracker", async () => {
    vi.mocked(getCurrentIdentity).mockResolvedValueOnce({ userId: "git-only", platformRole: "member", displayName: "GitOnly", isAdmin: false, platformPermissions: ["platform.git_providers:manage"], workspaceMemberships: [{ workspaceId: "platform-engineering", role: "workspace_admin" }] });
    vi.mocked(listAdminTrackerConnectors).mockClear();
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    client.setQueryData(["admin", "tracker-connectors"], [{ id: "linear", name: "Linear", provider: "linear", enabled: true, revision: 2 }]);
    render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/platform-engineering/settings?section=platform-connectors"]}><SettingsPage /></MemoryRouter></QueryClientProvider>);
    await screen.findByRole("heading", { name: "连接器目录" });
    expect(screen.queryByRole("listitem", { name: "Linear" })).toBeNull();
    expect(listAdminTrackerConnectors).not.toHaveBeenCalled();
  });

  it("配置 Jira OAuth App 时回显 clientId、只写 secret 并以 revision CAS 保存", async () => {
    const user = userEvent.setup();
    const jira = { id: "jira", name: "Jira", provider: "jira", baseUrl: "https://acme.atlassian.net", apiBaseUrl: "https://api.atlassian.com", enabled: true, revision: 2 };
    vi.mocked(listAdminTrackerConnectors).mockResolvedValueOnce([jira]);
    vi.mocked(getTrackerOAuthConfig).mockResolvedValueOnce({ connectorId: "jira", clientId: "client-id-1", secretConfigured: true, revision: 4, updatedAt: "2026-10-01T00:00:00Z" });
    vi.mocked(saveTrackerOAuthConfig).mockResolvedValueOnce({ connectorId: "jira", clientId: "client-id-1", secretConfigured: true, revision: 5 });
    render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={["/w/platform-engineering/settings?section=platform-connectors"]}><SettingsPage /></MemoryRouter></QueryClientProvider>);
    const jiraCard = await screen.findByRole("listitem", { name: "Jira" });
    expect(jiraCard.parentElement?.getAttribute("data-slot")).toBe("connector-list");
    expect(screen.queryByText("当前没有可管理连接器")).toBeNull();
    await user.click(within(jiraCard).getByRole("button", { name: "配置 Jira 的 OAuth App" }));
    expect(await screen.findByRole("dialog", { name: "Jira OAuth App：Jira" })).toBeTruthy();
    expect((await screen.findByLabelText("Client ID") as HTMLInputElement).value).toBe("client-id-1");
    const secret = screen.getByLabelText("Client Secret") as HTMLInputElement;
    expect(secret.value).toBe("");
    expect(screen.getByText(/已配置（只写不读）/)).toBeTruthy();
    await user.type(secret, "new-secret");
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() => expect(saveTrackerOAuthConfig).toHaveBeenCalledWith({ connectorId: "jira", clientId: "client-id-1", clientSecret: "new-secret", expectedRevision: 4 }));
  });

  it("Jira OAuth App 保存遇到 revision 冲突时提示重新加载", async () => {
    const user = userEvent.setup();
    const jira = { id: "jira", name: "Jira", provider: "jira", baseUrl: "https://acme.atlassian.net", apiBaseUrl: "https://api.atlassian.com", enabled: true, revision: 2 };
    vi.mocked(listAdminTrackerConnectors).mockResolvedValueOnce([jira]);
    vi.mocked(getTrackerOAuthConfig).mockResolvedValueOnce({ connectorId: "jira", clientId: "client-id-1", secretConfigured: false, revision: 4 });
    vi.mocked(saveTrackerOAuthConfig).mockRejectedValueOnce(new ApiClientError(409, "tracker_connector.revision_conflict", "conflict", undefined));
    render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={["/w/platform-engineering/settings?section=platform-connectors"]}><SettingsPage /></MemoryRouter></QueryClientProvider>);
    await user.click(await screen.findByRole("button", { name: "配置 Jira 的 OAuth App" }));
    await user.type(await screen.findByLabelText("Client Secret"), "new-secret");
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    expect(await screen.findByText("配置已在其他页面更新，请重新加载后再保存。")).toBeTruthy();
    expect(screen.getByRole("button", { name: "重试" })).toBeTruthy();
  });


  it("连接器目录仅展示官方 Git 与 Tracker 卡片，并提供企业身份与 MaaS Gateway 归口链接", async () => {
    vi.mocked(listEnterpriseProviders).mockClear();
    vi.mocked(listAdminGitConnectors).mockResolvedValueOnce([{ id: "github", name: "Company GitHub", provider: "github", baseUrl: "https://git.example.test", apiBaseUrl: "https://git.example.test/api/v3", enabled: true, revision: 7 }]);
    vi.mocked(listAdminTrackerConnectors).mockResolvedValueOnce([{ id: "jira", name: "Jira", provider: "jira", baseUrl: "https://acme.atlassian.net", apiBaseUrl: "https://api.atlassian.com", enabled: true, revision: 2 }]);
    vi.mocked(listWorkspaceConnectorDefinitions).mockResolvedValueOnce([{ id: "git-github", workspaceId: "platform-engineering", name: "Company GitHub", category: "git", description: "outdated description", custom: false, exposed: false, revision: 3, updatedBy: "admin-1", updatedAt: "2026-10-16T00:00:00Z" }]);
    render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={["/w/platform-engineering/settings?section=platform-connectors"]}><SettingsPage /></MemoryRouter></QueryClientProvider>);
    const git = within(await screen.findByRole("listitem", { name: "Company GitHub" }));
    expect(git.getByText("https://git.example.test")).toBeTruthy();
    expect(git.getByText("https://git.example.test/api/v3")).toBeTruthy();
    expect(git.queryByRole("switch")).toBeNull();
    expect(git.getByRole("button", { name: "配置 Company GitHub" })).toBeTruthy();
    expect(git.queryByText("outdated description")).toBeNull();
    expect(await screen.findByRole("listitem", { name: "Jira" })).toBeTruthy();
    expect(screen.queryByRole("listitem", { name: "Company Gateway" })).toBeNull();
    expect(screen.queryByRole("listitem", { name: "Lark" })).toBeNull();
    expect(listEnterpriseProviders).not.toHaveBeenCalled();
    expect(screen.getByRole("link", { name: "企业身份" }).getAttribute("href")).toBe("/w/platform-engineering/settings?section=platform-im");
    expect(screen.getByRole("link", { name: "MaaS Gateway" }).getAttribute("href")).toBe("/w/platform-engineering/settings?section=platform-ai-gateway");
    expect(screen.queryByText(/已授权|授权过期|连接正常/)).toBeNull();
    expect(screen.queryByRole("button", { name: /授权|重新连接/ })).toBeNull();
  });

  it("管理目录按真实提供方展示 Git 与 Tracker 品牌图标", async () => {
    vi.mocked(getCurrentIdentity).mockResolvedValueOnce({ userId: "admin-1", displayName: "Admin", platformRole: "admin", isAdmin: true, workspaceMemberships: [{ workspaceId: "platform-engineering", organizationId: "org-1", role: "workspace_admin" }] });
    vi.mocked(listAdminGitConnectors).mockResolvedValueOnce(["github", "gitlab"].map(provider => ({ id: provider, name: `代码服务 ${provider}`, provider: provider as "github" | "gitlab", baseUrl: "https://git.example.test", apiBaseUrl: "https://git.example.test/api", enabled: true, revision: 1 })));
    vi.mocked(listAdminTrackerConnectors).mockResolvedValueOnce(["linear", "jira"].map(provider => ({ id: provider, name: `任务服务 ${provider}`, provider, baseUrl: "https://tracker.example.test", apiBaseUrl: "https://tracker.example.test/api", enabled: true, revision: 1 })));
    render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={["/w/platform-engineering/settings?section=platform-connectors"]}><SettingsPage /></MemoryRouter></QueryClientProvider>);
    for (const [category, providers] of [["代码服务", ["github", "gitlab"]], ["任务服务", ["linear", "jira"]]] as const) {
      for (const provider of providers) {
        const card = await screen.findByRole("listitem", { name: `${category} ${provider}` });
        expect(card.querySelector("header img")?.getAttribute("src")).toBe(brandSources[provider]);
        expect(within(card).queryByRole("img")).toBeNull();
      }
    }
  });


  it("Git 可见性与配置共用编辑器，列表没有即时写入开关", async () => {
    vi.mocked(listAdminGitConnectors).mockResolvedValueOnce([{ id: "github", name: "GitHub", provider: "github", baseUrl: "https://github.com", apiBaseUrl: "https://api.github.com", enabled: true, revision: 7 }]);
    vi.mocked(listWorkspaceConnectorDefinitions).mockResolvedValueOnce([{ id: "git-github", workspaceId: "platform-engineering", name: "GitHub", category: "git", description: "github", custom: false, exposed: true, revision: 3, updatedBy: "admin-1", updatedAt: "2026-10-16T00:00:00Z" }]);
    const user = userEvent.setup();
    render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={["/w/platform-engineering/settings?section=platform-connectors"]}><SettingsPage /></MemoryRouter></QueryClientProvider>);
    openGitEditor.mockClear(); vi.mocked(saveWorkspaceConnectorDefinition).mockClear();
    const configure = await screen.findByRole("button", { name: "配置 GitHub" });
    expect(screen.queryByRole("switch", { name: "GitHub 成员可见" })).toBeNull();
    await user.click(configure);
    expect(openGitEditor).toHaveBeenCalledWith(configure, expect.objectContaining({ id: "github", revision: 7 }));
    expect(saveWorkspaceConnectorDefinition).not.toHaveBeenCalled();
  });

  it("工作区从列表进入资源内设置，子页保留目标并可返回列表", async () => {
    const user = userEvent.setup();
    render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={["/w/platform-engineering/settings?section=platform-workspaces"]}><SettingsPage /></MemoryRouter></QueryClientProvider>);
    await user.type(await screen.findByRole("textbox", { name: "搜索工作区" }), "Platform");
    await waitFor(() => expect(screen.getByRole("link", { name: "Platform Engineering" }).getAttribute("href")).toContain("workspaceSearch=Platform"));
    await user.click(await screen.findByRole("link", { name: "Platform Engineering" }));
    expect(await screen.findByRole("region", { name: "工作区概览" })).toBeTruthy();
    const tabs = screen.getByRole("tablist", { name: "工作区设置" });
    await user.click(within(tabs).getByRole("tab", { name: "成员" }));
    expect(await screen.findByText("Members editor")).toBeTruthy();
    expect(screen.getByRole("tab", { name: "成员" }).getAttribute("aria-selected")).toBe("true");
    expect(screen.getByRole("tabpanel")).toBeTruthy();
    await user.click(screen.getByRole("link", { name: "Workspace" }));
    expect(await screen.findByRole("table", { name: "工作区列表" })).toBeTruthy();
    expect((screen.getByRole("textbox", { name: "搜索工作区" }) as HTMLInputElement).value).toBe("Platform");
  });

  it("全局成员治理入口放行拥有 platform.users:read 的 Operations，但拒绝无权成员", async () => {
    vi.mocked(getCurrentIdentity).mockResolvedValueOnce({ userId: "ops", platformRole: "operations", displayName: "Ops", isAdmin: false, workspaceMemberships: [{ workspaceId: "platform-engineering", role: "workspace_admin" }] });
    render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={["/w/platform-engineering/settings?section=platform-members"]}><SettingsPage /></MemoryRouter></QueryClientProvider>);
    expect(await screen.findByText("Members editor")).toBeTruthy();
    cleanup();
    vi.mocked(getCurrentIdentity).mockResolvedValueOnce({ userId: "member-only", platformRole: "member", displayName: "Member", isAdmin: false, platformPermissions: [], workspaceMemberships: [{ workspaceId: "platform-engineering", role: "workspace_admin" }] });
    render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={["/w/platform-engineering/settings?section=platform-members"]}><SettingsPage /></MemoryRouter></QueryClientProvider>);
    expect(await screen.findByText("需要 Admin 权限")).toBeTruthy();
    expect(screen.queryByText("Members editor")).toBeNull();
  });

  it("does not expose the removed Platform Marketplace management deep link", async () => {
    render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={["/w/platform-engineering/settings?section=platform-marketplace"]}><SettingsPage /></MemoryRouter></QueryClientProvider>);

    expect(await screen.findByRole("heading", { name: "企业" })).toBeTruthy();
    expect(screen.queryByRole("heading", { name: "Marketplace 管理" })).toBeNull();
    expect(screen.queryByText("真实能力目录")).toBeNull();
  });

  it("语言模型深链直接打开连接摘要，不恢复服务Tabs", async () => {
    render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={["/w/platform-engineering/settings?section=platform-ai-gateway&gateway=llm"]}><SettingsPage /></MemoryRouter></QueryClientProvider>);
    expect(await screen.findByRole("heading", { name: "MaaS Gateway" })).toBeTruthy();
    expect(await screen.findByRole("button", { name: "添加网关" })).toBeTruthy();
    expect(screen.queryByRole("tablist", { name: "模型服务分类" })).toBeNull();
  });

  it("denies a Workspace Admin direct access to platform member administration", async () => {
    vi.mocked(getCurrentIdentity).mockResolvedValueOnce({
      userId: "workspace-admin",
      displayName: "Workspace Admin",
      email: "workspace-admin@example.com",
      platformRole: "member",
      isAdmin: false,
      isSystemAdmin: false,
      workspaceMemberships: [{ workspaceId: "platform-engineering", role: "workspace_admin" }],
      organizations: [],
    });
    render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={["/w/platform-engineering/settings?section=platform-members"]}><SettingsPage /></MemoryRouter></QueryClientProvider>);

    expect(await screen.findByRole("heading", { name: "平台" })).toBeTruthy();
    expect(screen.getByText("需要 Admin 权限")).toBeTruthy();
    expect(screen.queryByText("平台成员与角色")).toBeNull();
  });

  it("uses the Tailwind Platform shell for lifecycle and configuration pages", async () => {
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const first = render(<QueryClientProvider client={queryClient}><MemoryRouter initialEntries={["/w/platform-engineering/settings?section=platform-workspaces"]}><SettingsPage /></MemoryRouter></QueryClientProvider>);
    expect(await screen.findByRole("heading", { name: "Workspace" })).toBeTruthy();
    expect(await screen.findByRole("link", { name: "管理" })).toBeTruthy();
    expect(first.container.querySelector('[data-slot="workspace-stats"]')).toBeNull();
    expect(first.container.querySelector('[data-slot="platform-settings-page"][data-section="workspaces"] [data-slot="workspace-row"]')).toBeTruthy();
    first.unmount();

    const second = render(<QueryClientProvider client={queryClient}><MemoryRouter initialEntries={["/w/platform-engineering/settings?section=platform-llm"]}><SettingsPage /></MemoryRouter></QueryClientProvider>);
    expect(await screen.findByRole("heading", { name: "MaaS Gateway" })).toBeTruthy();
    expect(second.container.querySelector('[data-slot="platform-settings-page"][data-section="maas-gateway"]')).toBeTruthy();
  });

  it("旧 Workspace 集群入口不再读取或写入覆盖，工作区页签保留其他设置", async () => {
    render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={["/w/platform-engineering/settings?section=platform-workspace-provider"]}><SettingsPage /></MemoryRouter></QueryClientProvider>);
    expect(await screen.findByRole("link", { name: "查看平台运行环境" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "保存 Workspace 覆盖" })).toBeNull();
    expect(screen.queryByRole("tab", { name: "集群分配" })).toBeNull();
    expect(screen.queryByRole("tab", { name: "运行规格" })).toBeNull();
    expect(screen.getByRole("tab", { name: "模型凭据" })).toBeTruthy();
  });

  it("configures a Workspace LLM Key on its dedicated management page", async () => {
    vi.mocked(getLLMGateways).mockResolvedValueOnce([{ id: "gw-1", name: "Gateway", baseUrl: "https://gateway.invalid/v1", protocols: ["openai-responses"], models: [], revision: 1 }]);
    vi.mocked(getWorkspaceLLMCredentials).mockResolvedValueOnce([{ workspaceId: "platform-engineering", gatewayId: "gw-1", configured: false, source: "unknown", revision: 0 }]);
    vi.mocked(setWorkspaceLLMCredential).mockResolvedValueOnce({ workspaceId: "platform-engineering", gatewayId: "gw-1", configured: true, source: "workspace", revision: 1 });
    const user = userEvent.setup();
    render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={["/w/platform-engineering/settings?section=platform-workspace-llm&targetWorkspace=platform-engineering"]}><SettingsPage /></MemoryRouter></QueryClientProvider>);

    expect(await screen.findByText("未配置 Workspace Key")).toBeTruthy();
    expect(screen.queryByText("继承平台 Key")).toBeNull();
    await user.click(screen.getByRole("button", { name: "配置凭据" }));
    await user.type(screen.getByLabelText("工作区 LLM 网关 API Key"), "workspace-secret");
    await user.click(screen.getByRole("button", { name: "设置专属 Key" }));
    expect(setWorkspaceLLMCredential).toHaveBeenCalledWith({ workspaceId: "platform-engineering", gatewayId: "gw-1", apiKey: "workspace-secret", expectedRevision: 0 });
  });


  it("deletes the Workspace Key without restoring platform inheritance", async () => {
    vi.mocked(getLLMGateways).mockResolvedValue([{ id: "gw-1", name: "Gateway", baseUrl: "https://gateway.invalid/v1", protocols: ["openai-responses"], models: [], revision: 1 }]);
    vi.mocked(getWorkspaceLLMCredentials).mockResolvedValue([{ workspaceId: "platform-engineering", gatewayId: "gw-1", configured: true, source: "workspace", revision: 3 }]);
    vi.mocked(deleteWorkspaceLLMCredential).mockImplementation(async () => {
      const deleted = { workspaceId: "platform-engineering", gatewayId: "gw-1", configured: false, source: "unknown" as const, revision: 4 };
      vi.mocked(getWorkspaceLLMCredentials).mockResolvedValue([deleted]);
      return deleted;
    });
    const user = userEvent.setup();
    render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={["/w/platform-engineering/settings?section=platform-workspace-llm&targetWorkspace=platform-engineering"]}><SettingsPage /></MemoryRouter></QueryClientProvider>);
    await user.click(await screen.findByRole("button", { name: "配置凭据" }));
    await user.click(screen.getByRole("button", { name: "删除 Workspace Key" }));
    expect(await screen.findByRole("dialog", { name: "删除 Workspace Key？" })).toBeTruthy();
    vi.mocked(deleteWorkspaceLLMCredential).mockClear();
    await user.click(screen.getByRole("button", { name: "确认删除" }));
    expect(await screen.findByText("API Key 将在保存后清除；取消可保留当前凭据。")).toBeTruthy();
    expect(deleteWorkspaceLLMCredential).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "取消" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "配置模型凭据" })).toBeNull());
    expect(deleteWorkspaceLLMCredential).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "配置凭据" }));
    expect(screen.queryByText("API Key 将在保存后清除；取消可保留当前凭据。")).toBeNull();
    await user.click(screen.getByRole("button", { name: "删除 Workspace Key" }));
    await user.click(screen.getByRole("button", { name: "确认删除" }));
    await user.click(screen.getByRole("button", { name: "保存设置" }));
    expect(await screen.findByText("未配置 Workspace Key")).toBeTruthy();
    expect(deleteWorkspaceLLMCredential).toHaveBeenCalledWith({ workspaceId: "platform-engineering", gatewayId: "gw-1", expectedRevision: 3 });
    expect(screen.queryByText("继承平台 Key")).toBeNull();
  });

  it("多网关 Workspace 凭据从 URL 和历史恢复选定连接并写入对应网关", async () => {
    const gateways = ["first", "second"].map(id => ({ id, name: id, baseUrl: `https://${id}.example.test/v1`, protocols: ["openai-responses" as const], models: [], revision: 1 }));
    vi.mocked(getLLMGateways).mockResolvedValue(gateways);
    vi.mocked(getWorkspaceLLMCredentials).mockImplementation(async (workspaceId, gatewayId) => [{ workspaceId, gatewayId: gatewayId ?? "first", configured: false, source: "unknown", revision: 0 }]);
    vi.mocked(setWorkspaceLLMCredential).mockResolvedValueOnce({ workspaceId: "platform-engineering", gatewayId: "second", configured: true, source: "workspace", revision: 1 });
    const user = userEvent.setup();
    const router = createMemoryRouter([{ path: "/w/:workspaceId/settings", element: <SettingsPage /> }], { initialEntries: ["/w/platform-engineering/settings?section=platform-workspace-llm&credentialGateway=second"] });
    render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><RouterProvider router={router} /></QueryClientProvider>);
    await waitFor(() => expect(getWorkspaceLLMCredentials).toHaveBeenCalledWith("platform-engineering", "second"));
    await user.click(await screen.findByRole("combobox", { name: "LLM Gateway" }));
    await user.click(screen.getByRole("option", { name: "first" }));
    expect(new URLSearchParams(router.state.location.search).get("credentialGateway")).toBe("first");
    await act(async () => { await router.navigate(-1); });
    expect(screen.getByRole("combobox", { name: "LLM Gateway" }).textContent).toContain("second");
    await act(async () => { await router.navigate(1); });
    expect(screen.getByRole("combobox", { name: "LLM Gateway" }).textContent).toContain("first");
    await act(async () => { await router.navigate(-1); });
    await user.click(screen.getByRole("button", { name: "配置凭据" }));
    await user.type(screen.getByLabelText("工作区 LLM 网关 API Key"), "second-key");
    await user.click(screen.getByRole("button", { name: "设置专属 Key" }));
    await waitFor(() => expect(setWorkspaceLLMCredential).toHaveBeenCalledWith({ workspaceId: "platform-engineering", gatewayId: "second", apiKey: "second-key", expectedRevision: 0 }));
  });

  it("Workspace 凭据随历史切换网关时关闭旧删除确认且不写入新网关", async () => {
    vi.mocked(getLLMGateways).mockResolvedValue(["first", "second"].map(id => ({ id, name: id, baseUrl: `https://${id}.example.test/v1`, protocols: ["openai-responses" as const], models: [], revision: 1 })));
    vi.mocked(getWorkspaceLLMCredentials).mockImplementation(async (workspaceId, gatewayId) => [{ workspaceId, gatewayId: gatewayId ?? "first", configured: true, source: "workspace", revision: 3 }]);
    vi.mocked(deleteWorkspaceLLMCredential).mockClear();
    const user = userEvent.setup();
    const router = createMemoryRouter([{ path: "/w/:workspaceId/settings", element: <SettingsPage /> }], { initialEntries: ["first", "second"].map(id => `/w/platform-engineering/settings?section=platform-workspace-llm&credentialGateway=${id}`) });
    render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><RouterProvider router={router} /></QueryClientProvider>);
    await user.click(await screen.findByRole("button", { name: "配置凭据" }));
    await user.click(screen.getByRole("button", { name: "删除 Workspace Key" }));
    expect(await screen.findByRole("dialog", { name: "删除 Workspace Key？" })).toBeTruthy();
    await act(async () => { await router.navigate(-1); });
    expect(screen.queryByRole("dialog", { name: "删除 Workspace Key？" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "配置凭据" }));
    expect(screen.queryByText("API Key 将在保存后清除；取消可保留当前凭据。")).toBeNull();
    expect(screen.getByRole("button", { name: "删除 Workspace Key" })).toBeTruthy();
    expect(deleteWorkspaceLLMCredential).not.toHaveBeenCalled();
  });

  it("Workspace 的失效网关深链不会改写另一个网关的凭据", async () => {
    vi.mocked(getWorkspaceLLMCredentials).mockClear();
    vi.mocked(setWorkspaceLLMCredential).mockClear();
    vi.mocked(getLLMGateways).mockResolvedValue([{ id: "remaining", name: "Remaining", baseUrl: "https://remaining.example.test/v1", protocols: ["openai-responses"], models: [], revision: 1 }]);
    render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={["/w/platform-engineering/settings?section=platform-workspace-llm&credentialGateway=removed"]}><SettingsPage /></MemoryRouter></QueryClientProvider>);
    expect(await screen.findByText("所选网关已不可用，请选择其他网关。")).toBeTruthy();
    expect((screen.getByRole("button", { name: "配置凭据" }) as HTMLButtonElement).disabled).toBe(true);
    expect(screen.getByRole("combobox", { name: "LLM Gateway" }).textContent).not.toContain("Remaining");
    expect(getWorkspaceLLMCredentials).not.toHaveBeenCalled();
    expect(setWorkspaceLLMCredential).not.toHaveBeenCalled();
  });

  it("Workspace Key CAS 失败后仅读取成功的快照并保留输入", async () => {
    vi.mocked(getLLMGateways).mockResolvedValueOnce([{ id: "gw-1", name: "Gateway", baseUrl: "https://gateway.invalid/v1", protocols: ["openai-responses"], models: [], revision: 1 }]);
    vi.mocked(getWorkspaceLLMCredentials).mockResolvedValueOnce([{ workspaceId: "platform-engineering", gatewayId: "gw-1", configured: true, source: "workspace", revision: 3 }]).mockResolvedValueOnce([{ workspaceId: "platform-engineering", gatewayId: "gw-1", configured: true, source: "workspace", revision: 4 }]);
    vi.mocked(setWorkspaceLLMCredential).mockRejectedValueOnce(new Error("revision conflict")).mockResolvedValueOnce({ workspaceId: "platform-engineering", gatewayId: "gw-1", configured: true, source: "workspace", revision: 5 });
    const user = userEvent.setup();
    render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })}><MemoryRouter initialEntries={["/w/platform-engineering/settings?section=platform-workspace-llm&targetWorkspace=platform-engineering"]}><SettingsPage /></MemoryRouter></QueryClientProvider>);

    await user.click(await screen.findByRole("button", { name: "配置凭据" }));
    const key = screen.getByLabelText("工作区 LLM 网关 API Key") as HTMLInputElement;
    await user.type(key, "workspace-secret");
    await user.click(screen.getByRole("button", { name: "轮换专属 Key" }));
    await screen.findByRole("alert");
    expect((screen.getByRole("button", { name: "轮换专属 Key" }) as HTMLButtonElement).disabled).toBe(true);
    await user.click(screen.getByRole("button", { name: "读取最新状态并保留输入" }));
    expect(key.value).toBe("workspace-secret");
    await user.click(screen.getByRole("button", { name: "轮换专属 Key" }));
    await waitFor(() => expect(setWorkspaceLLMCredential).toHaveBeenLastCalledWith({ workspaceId: "platform-engineering", gatewayId: "gw-1", apiKey: "workspace-secret", expectedRevision: 4 }));
  });


  it("does not expose the platform Chat Agent model in Workspace settings", async () => {
    render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={["/w/platform-engineering/settings?section=team-models"]}><Routes>
      <Route path="/w/:workspaceId/settings" element={<SettingsPage />} />
      <Route path="/w/:workspaceId/workspace-settings" element={<WorkspaceSettingsPage />} />
    </Routes></MemoryRouter></QueryClientProvider>);

    expect(await screen.findByRole("combobox", { name: "新任务默认模型" })).toBeTruthy();
    expect(screen.queryByLabelText("Workspace Agent 模型")).toBeNull();
    expect(screen.queryByText("Workspace Agent 模型")).toBeNull();
    expect(screen.getAllByRole("heading", { level: 1 })).toHaveLength(1);
  });

  it("opens an organization before exposing its configuration workbench", async () => {
    const user = userEvent.setup();
    render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter><SettingsPage /></MemoryRouter></QueryClientProvider>);

    expect(await screen.findByRole("heading", { name: "企业" })).toBeTruthy();
    expect(screen.queryByText("Members editor")).toBeNull();
    expect(screen.getByRole("table", { name: /企业列表/ })).toBeTruthy();
    expect(screen.getByText("12")).toBeTruthy();
    expect(screen.getByText("飞书 / Lark")).toBeTruthy();
    expect(screen.getByText("已启用")).toBeTruthy();
    expect(screen.getByText("2026/08/01")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "管理企业 Acme" }));
    expect(await screen.findByText("Members editor")).toBeTruthy();
    expect(screen.queryByRole("button", { name: /企业 IM 与 SSO/ })).toBeNull();
    expect(screen.queryByRole("button", { name: /企业内容/ })).toBeNull();
    await user.click(screen.getByRole("button", { name: /企业连接/ }));
    expect(await screen.findByText("Enterprise editor for Acme")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: /模型网关/ }));
    expect(await screen.findByText("Gateway editor")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: /Git 链接器/ }));
    expect(await screen.findByText("Git editor")).toBeTruthy();
    expect(screen.queryByText("Gateway editor")).toBeNull();
    await user.click(screen.getByRole("button", { name: /Agent 运行时/ }));
    expect(await screen.findByText("Runtime editor")).toBeTruthy();
  });

  it.each(["identity", "content", "enterprise"])("keeps the legacy %s settings URL on the merged enterprise connector section", async (legacySection) => {
    render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={[`/?organization=org-1&section=${legacySection}`]}><SettingsPage /></MemoryRouter></QueryClientProvider>);

    expect(await screen.findByText("Enterprise editor for Acme")).toBeTruthy();
    expect(screen.getByRole("button", { name: /企业连接/ }).getAttribute("aria-current")).toBe("page");
  });

  it("returns from organization settings to the organization directory", async () => {
    const user = userEvent.setup();
    render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter><SettingsPage /></MemoryRouter></QueryClientProvider>);

    await user.click(await screen.findByRole("button", { name: "管理企业 Acme" }));
    expect(await screen.findByRole("heading", { name: "Acme" })).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "返回企业" }));
    expect(await screen.findByRole("heading", { name: "企业" })).toBeTruthy();
    expect(screen.queryByText("Members editor")).toBeNull();
  });

  it("平台工作区列表可对已加入工作区直接进入，对未加入工作区由管理员一键加入并进入", async () => {
    vi.mocked(listManagedWorkspaces).mockResolvedValueOnce([
      { id: "platform-engineering", organizationId: "org-1", name: "Platform Engineering", region: "ap-southeast-1", status: "active", revision: 1, public: true, createdAt: "2026-08-01T00:00:00Z", updatedAt: "2026-08-01T00:00:00Z" },
      { id: "team-b", organizationId: "org-1", name: "Team B", region: "ap-southeast-1", status: "active", revision: 1, public: false, createdAt: "2026-08-01T00:00:00Z", updatedAt: "2026-08-01T00:00:00Z" },
    ]);
    const user = userEvent.setup();
    render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={["/w/platform-engineering/settings?section=platform-workspaces"]}>
      <Routes>
        <Route path="/w/:workspaceId/settings" element={<SettingsPage />} />
        <Route path="/w/:workspaceId/chat" element={<h1>Team B Chat</h1>} />
      </Routes>
    </MemoryRouter></QueryClientProvider>);
    expect(await screen.findByRole("link", { name: "进入工作区" })).toBeTruthy();
    const joinBtn = screen.getByRole("button", { name: "加入并进入" });
    await user.click(joinBtn);
    await waitFor(() => expect(addExistingWorkspaceMember).toHaveBeenCalledWith("team-b", "admin-1", "workspace_admin"));
    expect(await screen.findByRole("heading", { name: "Team B Chat" })).toBeTruthy();
  });

  it("仅拥有 platform.users:read 的自定义平台角色可进入全局成员，但被拦截在 AI Gateway 外", async () => {
    vi.mocked(getCurrentIdentity).mockResolvedValueOnce({
      userId: "ro-platform",
      displayName: "RO",
      email: "ro@example.com",
      platformRole: "member",
      isAdmin: false,
      isSystemAdmin: false,
      platformPermissions: ["platform.users:read"],
      workspaceMemberships: [{ workspaceId: "platform-engineering", role: "workspace_viewer" }],
    } as Awaited<ReturnType<typeof getCurrentIdentity>>);
    render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={["/w/platform-engineering/settings?section=platform-members"]}>
      <Routes><Route path="/w/:workspaceId/settings" element={<SettingsPage />} /></Routes>
    </MemoryRouter></QueryClientProvider>);
    expect(await screen.findByText("Members editor")).toBeTruthy();
    cleanup();
    vi.mocked(getCurrentIdentity).mockResolvedValueOnce({
      userId: "ro-platform",
      displayName: "RO",
      email: "ro@example.com",
      platformRole: "member",
      isAdmin: false,
      isSystemAdmin: false,
      platformPermissions: ["platform.users:read"],
      workspaceMemberships: [{ workspaceId: "platform-engineering", role: "workspace_viewer" }],
    } as Awaited<ReturnType<typeof getCurrentIdentity>>);
    render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={["/w/platform-engineering/settings?section=platform-ai-gateway"]}>
      <Routes><Route path="/w/:workspaceId/settings" element={<SettingsPage />} /></Routes>
    </MemoryRouter></QueryClientProvider>);
    expect(await screen.findByText("需要平台运维权限")).toBeTruthy();
  });
});
