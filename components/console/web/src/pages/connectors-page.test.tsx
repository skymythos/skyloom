import { getPersonalLogicalEnvironment, listEnvironmentVariables, saveEnvironmentVariable, type EnvironmentVariable } from "../lib/environment-config-api";
import { readMCPAssetContent } from "../lib/mcp-assets-api";
// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Link, MemoryRouter, Route, Routes, useLocation, useNavigate } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { deleteTrackerCredential, getTrackerCredentials, getTrackerOAuthStatus, listTrackerConnectors, setTrackerCredential } from "../api/tracker-connectors";
import { deleteUserGitCredential, getCurrentIdentity, getUserGitCredentials, getUserLLMCredentials, listAllAvailableModels, listEnterpriseConnections, listEnterpriseProviders, listGitConnectors, listMarketplaceAssets, listWorkspaceConnectorDefinitions, beginGitAuthorization } from "../lib/http-api";
import type { AuthIdentity, MarketplaceAsset } from "../lib/types";
import { ConnectorsPage } from "./connectors-page";
import { connectorKeys } from "./connector-types";
import { ClientDraftScope, ClientDraftScopeContext } from "../lib/client-draft-scope";
import { skybotImportStore } from "../lib/skybot-import-draft";
import { SkyBotImportPage } from "./my-ai/skybot-import-page";

const identity: AuthIdentity = { userId: "u1", displayName: "User One", isAdmin: false, workspaceMemberships: [
  { workspaceId: "platform-engineering", workspaceName: "Platform", organizationId: "org-1", role: "workspace_admin" },
  { workspaceId: "other", workspaceName: "Other", organizationId: "org-1", role: "workspace_member" },
] };
const github = { id: "github-com", name: "GitHub", provider: "github" as const, baseUrl: "https://github.com", apiBaseUrl: "https://api.github.com", enabled: true, revision: 1 };
const gitlab = { id: "gitlab-com", name: "GitLab", provider: "gitlab" as const, baseUrl: "https://gitlab.com", apiBaseUrl: "https://gitlab.com/api/v4", enabled: true, revision: 1 };
const linear = { id: "linear", name: "Linear", provider: "linear", baseUrl: "https://linear.app", apiBaseUrl: "https://api.linear.app/graphql", enabled: true, revision: 2 };
const jira = { id: "jira", name: "Jira", provider: "jira", baseUrl: "https://acme.atlassian.net", apiBaseUrl: "https://api.atlassian.com", enabled: true, revision: 3 };
const notion: MarketplaceAsset = { id: "notion", kind: "mcp", name: "notion", displayName: "Notion", scope: "workspace", status: "active", authorUserId: "u1", maintainerUserIds: [], latestVersion: "1.0.0", releases: [{ id: "release-1", assetId: "notion", version: "1.0.0", scope: "workspace", content: {}, digest: "digest", notes: "", publishedBy: "u1", publishedAt: "2026-10-01T00:00:00Z" }], tagRevision: 1, revision: 1, createdAt: "2026-10-01T00:00:00Z", updatedAt: "2026-10-01T00:00:00Z" };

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
  getCurrentIdentity: vi.fn().mockResolvedValue({ userId: "u1", displayName: "User One", isAdmin: false, workspaceMemberships: [
    { workspaceId: "platform-engineering", workspaceName: "Platform", organizationId: "org-1", role: "workspace_admin" },
    { workspaceId: "other", workspaceName: "Other", organizationId: "org-1", role: "workspace_member" },
  ] }),
  listGitConnectors: vi.fn().mockResolvedValue([{ id: "github-com", name: "GitHub", provider: "github", baseUrl: "https://github.com", apiBaseUrl: "https://api.github.com", enabled: true, revision: 1 }]),
  getUserGitCredentials: vi.fn().mockResolvedValue([{ connectorId: "github-com", configured: true, revision: 3, updatedAt: "2026-10-01T00:00:00Z" }]),
  beginGitAuthorization: vi.fn().mockResolvedValue({ authorizationUrl: "https://git.example/oauth", expiresAt: "2099-01-01" }),
  deleteUserGitCredential: vi.fn(),
  listAllAvailableModels: vi.fn().mockResolvedValue([{ gatewayId: "apigo", gatewayName: "Apigo Models", gatewayBaseUrl: "https://api.apigo.ai/v1", logicalName: "coding-default", providerId: "apigo", modelId: "coding-default", protocol: "openai-responses" }]),
  getUserLLMCredentials: vi.fn().mockResolvedValue([{ gatewayId: "apigo", configured: false, revision: 1 }]),
  listEnterpriseProviders: vi.fn().mockResolvedValue([]), listEnterpriseConnections: vi.fn().mockResolvedValue([]),
  beginEnterpriseContentGrant: vi.fn(), revokeEnterpriseConnection: vi.fn(),
  listCustomConnectors: vi.fn().mockResolvedValue([{ id: "internal-sso", workspaceId: "platform-engineering", name: "Internal SSO", description: "Internal OAuth", environmentName: "INTERNAL_SSO_TOKEN", authorizationUrl: "https://auth.example/authorize", tokenUrl: "https://auth.example/token", clientId: "client", scopes: ["read"], exposed: true, secretConfigured: true, callbackUrl: "https://console.example/callback", revision: 1, updatedBy: "admin", updatedAt: "2026-10-01T00:00:00Z" }]),
  getCustomConnectorAuthorizations: vi.fn().mockResolvedValue([]), beginCustomConnectorAuthorization: vi.fn(), revokeCustomConnectorAuthorization: vi.fn(),
  listWorkspaceConnectorDefinitions: vi.fn().mockResolvedValue([]),
  getMarketplaceAsset: vi.fn(async () => notion),
  listMarketplaceAssets: vi.fn().mockResolvedValue([]), listCapabilities: vi.fn().mockResolvedValue([]),
}));
vi.mock("../api/tracker-connectors", () => ({
  listTrackerConnectors: vi.fn().mockResolvedValue([]), getTrackerCredentials: vi.fn().mockResolvedValue([]),
  setTrackerCredential: vi.fn(), deleteTrackerCredential: vi.fn(),
  getTrackerOAuthStatus: vi.fn().mockResolvedValue({ connectorId: "jira", workspaceId: "platform-engineering", authorized: false, revision: 0 }),
}));
vi.mock("../lib/mcp-assets-api", async original => ({
  ...await original<typeof import("../lib/mcp-assets-api")>(),
  getMCPToolCatalog: vi.fn().mockResolvedValue({ connectionId: "notion", authStatus: "not_required", allowedTools: null, tools: [] }),
  getMCPConnectionStatus: vi.fn().mockResolvedValue({ authStatus: "not_required" }),
  readMCPAssetContent: vi.fn().mockReturnValue({ description: "Notion workspace", mcpServers: {} }),
  mcpAssetVariables: vi.fn().mockReturnValue([]),
}));
vi.mock("../lib/environment-config-api", async original => ({ ...await original<typeof import("../lib/environment-config-api")>(), getPersonalLogicalEnvironment: vi.fn(), listEnvironmentVariables: vi.fn(), saveEnvironmentVariable: vi.fn(), listArtifactEnvironmentValues: vi.fn().mockResolvedValue([]) }));
vi.mock("../api/generated/connector-events/connector-events", () => ({
  connectorEventsCatalog: vi.fn().mockResolvedValue({ code: "ok", info: "", data: { providers: [{ provider: "github", events: [{ type: "github.push", description: "", fields: [] }] }] } }),
  connectorEventsIngress: vi.fn().mockResolvedValue({ code: "ok", info: "", data: { connectorId: "github-com", provider: "github", path: "/hooks/connectors/platform-engineering/github-com", webhookUrl: "https://console.example/hooks/connectors/platform-engineering/github-com", secret: "whsec-page-test" } }),
}));
vi.mock("../api/generated/skybot-capabilities/skybot-capabilities", () => ({
  skybotCapabilitiesList: vi.fn(async () => ({
    code: "ok", info: "", data: {
      revision: 1, syncStatus: "synced",
      items: [{ kind: "mcp", id: "weather-mcp", sourceType: "asset", name: "weather-mcp", displayName: "Weather MCP", description: "", scope: "workspace", enabled: true, status: "auth_required", installedAt: "2026-11-01T00:00:00Z", updatedAt: "2026-11-01T00:00:00Z" }],
    },
  })),
  skybotCapabilityInstall: vi.fn(),
  skybotCapabilityToggle: vi.fn(),
  skybotCapabilityUninstall: vi.fn(),
  skybotCapabilitiesSync: vi.fn(),
}));

async function cleanupPage() {
  cleanup();
  // Radix 延后恢复焦点；在 jsdom 撤销全局事件构造器前完成卸载回调。
  await act(async () => { await new Promise<void>(resolve => setTimeout(resolve, 0)); });
}

function subscriptionFixture(path: RequestInfo | URL) {
  const provider = new URL(String(path), "http://localhost").pathname.split("/").at(-1);
  if (provider === "qwen" || provider === "claude" || provider === "openai" || provider === "agy") {
    return { provider, state: "signed_out" };
  }
}

beforeEach(() => {
  vi.stubGlobal("fetch", vi.fn(async (path: RequestInfo | URL) => new Response(JSON.stringify({ code: "ok", data: subscriptionFixture(path) ?? [] }), { status: 200, headers: { "Content-Type": "application/json" } })));
});

afterEach(async () => { await cleanupPage(); vi.unstubAllGlobals(); vi.clearAllMocks(); vi.mocked(listMarketplaceAssets).mockResolvedValue([]); });

function LocationControls() {
  const location = useLocation(); const navigate = useNavigate();
  return <><output data-testid="location">{location.search}</output><button onClick={() => navigate(-1)}>Back</button></>;
}

function renderPage(start = "/w/platform-engineering/connectors", scope?: ClientDraftScope) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  render(<ClientDraftScopeContext.Provider value={scope}><QueryClientProvider client={client}><MemoryRouter initialEntries={[start]}><nav>
    <Link to="?view=all">全部连接</Link><Link to="?view=log">授权记录</Link>
    <Link to="/w/other/connectors">其他工作区</Link>
  </nav><LocationControls /><Routes><Route path="/w/:workspaceId/connectors" element={<ConnectorsPage />} /><Route path="/w/platform-engineering/my-ai" element={<SkyBotImportPage ownerId="u1" workspaceId="platform-engineering" onBack={() => undefined} />} /></Routes></MemoryRouter></QueryClientProvider></ClientDraftScopeContext.Provider>);
  return client;
}

function row(name: string) { return screen.getByRole("heading", { name, level: 3, hidden: true }).closest("li")!; }
async function open(user: ReturnType<typeof userEvent.setup>, name: string) {
  await user.click(await screen.findByRole("button", { name: new RegExp(`^(管理|配置) ${name}$`) }));
  return screen.findByRole("dialog", { name });
}
async function close(user: ReturnType<typeof userEvent.setup>, name: string) {
  await user.click(screen.getByRole("button", { name: `关闭${name}` }));
  await waitFor(() => expect(screen.queryByRole("dialog", { name })).toBeNull());
}

describe("ConnectorsPage", () => {
  it("配置凭据后从真实 MCP 详情返回混合迁移包的已导入 MCP", async () => {
    const scope = new ClientDraftScope("u1", "platform-engineering");
    skybotImportStore(scope, "u1").update({
      source: { items: [
        { id: "instructions", source: "codex", kind: "instructions", name: "AGENTS.md", text: "本地指令" },
        { id: "skill", source: "claude", kind: "skill", name: "Review", archiveBase64: "UEsFBgAAAAAAAAAAAAAAAAAAAAAAAA==" },
        { id: "pending", source: "codex", kind: "mcp", name: "Pending MCP", mcp: { transport: "http", url: "https://pending.example.test" } },
        { id: "local", source: "codex", kind: "mcp", name: "Notion", mcp: { transport: "http", url: "https://example.test" } },
      ] },
      selected: new Set(["local"]),
      inspectedId: "local",
      results: { local: { assetId: "notion" } },
    });
    vi.mocked(listMarketplaceAssets).mockResolvedValue([notion]);
    vi.mocked(readMCPAssetContent).mockReturnValue({ description: "Notion workspace", mcpServers: { notion: { type: "local_mcp", url: "", command: "npx", args: ["notion"], auth: { type: "none" }, parameterBindings: { env: { TOKEN: { kind: "envRef", key: "NOTION_TOKEN", secret: true } } } } } });
    vi.mocked(getPersonalLogicalEnvironment).mockResolvedValue({ id: "personal-u1" } as never);
    let values: EnvironmentVariable[] = [];
    vi.mocked(listEnvironmentVariables).mockImplementation(async () => values);
    vi.mocked(saveEnvironmentVariable).mockImplementation(async input => {
      const saved: EnvironmentVariable = { key: input.key, binding: { kind: "literal" }, secret: true, configured: true, revision: 1, resolution: { status: "resolved", secret: true, missingKeys: [] } };
      values = [saved]; return saved;
    });
    const user = userEvent.setup();
    renderPage("/w/platform-engineering/connectors?connector=mcp%3Anotion&from=skybot-import", scope);
    const dialog = await screen.findByRole("dialog", { name: "Notion" });
    const input = await within(dialog).findByRole("textbox", { name: /NOTION_TOKEN/ });
    await user.type(input, "token");
    await user.click(within(dialog).getByRole("button", { name: "保存变量" }));
    await waitFor(() => expect(saveEnvironmentVariable).toHaveBeenCalledTimes(1));
    const back = within(dialog).getByRole("link", { name: "返回导入结果" });
    expect(back.getAttribute("href")).toBe("/w/platform-engineering/my-ai?section=skybot&tab=import&importKind=mcp&importStatus=imported");
    await user.click(back);
    expect(screen.getByTestId("location").textContent).toBe("?section=skybot&tab=import&importKind=mcp&importStatus=imported");
    const categories = await screen.findByRole("tablist", { name: "配置分类" });
    expect(within(categories).getByRole("tab", { name: "个人指令" })).toBeTruthy();
    expect(within(categories).getByRole("tab", { name: "Skills" })).toBeTruthy();
    expect(within(categories).getByRole("tab", { name: "MCP", selected: true })).toBeTruthy();
    expect(screen.getByRole("button", { name: "预览内容：Notion", current: true })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "预览内容：Pending MCP" })).toBeNull();
    expect(await within(screen.getByRole("region", { name: "内容预览" })).findByText("凭据已配置")).toBeTruthy();
    scope.clear();
  });
  it("深链打开个人模型资源并配置 DeepSeek Key", async () => {
    const fetcher = vi.fn(async (path: RequestInfo | URL) => {
      const url = String(path);
      const subscription = subscriptionFixture(path);
      if (subscription) return new Response(JSON.stringify({ code: "ok", data: subscription }), { status: 200, headers: { "Content-Type": "application/json" } });
      if (!url.includes("/personal-model-keys/")) throw new Error(`Unexpected request: ${url}`);
      const data = url.endsWith("/status") ? [{ gatewayId: "personal-deepseek", configured: false, revision: 0 }] : { gatewayId: "personal-deepseek", configured: true, revision: 1 };
      return new Response(JSON.stringify({ code: "ok", data }), { status: 200, headers: { "Content-Type": "application/json" } });
    });
    vi.stubGlobal("fetch", fetcher);
    const user = userEvent.setup(); renderPage("/w/platform-engineering/connectors?connector=model%3Achatgpt-subscription");
    const dialog = await screen.findByRole("dialog", { name: "个人模型资源" });
    expect(row("个人模型资源").closest("section")?.getAttribute("aria-label")).toBe("模型服务");
    expect(within(dialog).getByRole("button", { name: "授权 OpenAI" })).toBeTruthy();
    expect(within(dialog).getByRole("button", { name: "授权 Claude" })).toBeTruthy();
    expect(within(dialog).getByRole("button", { name: "授权 Qwen" })).toBeTruthy();
    await user.click(within(dialog).getByRole("button", { name: "配置 DeepSeek" }));
    await user.type(await within(dialog).findByLabelText("API Key", { exact: true }), "sample");
    await user.click(within(dialog).getByRole("button", { name: "保存 API Key" }));
    await waitFor(() => expect(fetcher.mock.calls.some(([url]) => String(url).endsWith("/set"))).toBe(true));
    expect(fetcher.mock.calls.some(([url]) => String(url).includes("/personal-runner/"))).toBe(false);
  });
  it("finishes deferred focus restoration before the test environment is released", async () => {
    const user = userEvent.setup(); renderPage();
    const dialog = await open(user, "GitHub");
    const onUnmount = vi.fn();
    dialog.addEventListener("focusScope.autoFocusOnUnmount", onUnmount);
    await cleanupPage();
    expect(onUnmount).toHaveBeenCalledTimes(1);
  });

  it("shows dynamic grouped rows, enabled services, and no default detail", async () => {
    vi.mocked(listGitConnectors).mockResolvedValueOnce([github, gitlab, { ...github, id: "disabled", name: "Disabled Git", enabled: false }]);
    const user = userEvent.setup(); renderPage();
    expect(await screen.findByRole("heading", { name: "连接与授权" })).toBeTruthy();
    await screen.findByRole("button", { name: "管理 GitHub" });
    expect(within(row("GitHub")).getByText("已授权")).toBeTruthy();
    expect(within(row("GitLab")).getByText("未授权")).toBeTruthy();
    expect(within(row("Apigo Models")).getByText("未连接")).toBeTruthy();
    expect(within(row("Internal SSO")).getByText("未授权")).toBeTruthy();
    expect(screen.queryByText("Disabled Git")).toBeNull();
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(listAllAvailableModels).toHaveBeenCalledWith("platform-engineering");
    await open(user, "GitLab");
    expect(within(screen.getByRole("dialog", { name: "GitLab" })).getByText("https://gitlab.com")).toBeTruthy();
  });

  it("Git 授权使用当前实例并提供弹窗失败的恢复链接", async () => {
    vi.spyOn(window, "open").mockReturnValue(null);
    vi.mocked(listGitConnectors).mockResolvedValueOnce([github, gitlab]);
    const user = userEvent.setup(); renderPage();
    await screen.findByRole("button", { name: /GitHub/ });
    expect(screen.queryByText("Personal Access Token")).toBeNull();
    await open(user, "GitHub");
    expect(screen.queryByLabelText("访问令牌")).toBeNull();
    await user.click(screen.getByRole("button", { name: "重新授权" }));
    await waitFor(() => expect(beginGitAuthorization).toHaveBeenCalledWith({ connectorId: "github-com", returnTo: "/w/platform-engineering/connectors?connector=git%3Agithub-com&authorizationReturn=1" }));
    expect(await screen.findByRole("link", { name: /授权窗口未打开/ })).toBeTruthy();
    await close(user, "GitHub"); await open(user, "GitLab");
    await user.click(screen.getByRole("button", { name: "前往授权" }));
    await waitFor(() => expect(beginGitAuthorization).toHaveBeenCalledWith({ connectorId: "gitlab-com", returnTo: "/w/platform-engineering/connectors?connector=git%3Agitlab-com&authorizationReturn=1" }));
  });

  it("counts status tabs after search/type filters and clears an empty filter", async () => {
    const user = userEvent.setup(); renderPage();
    const search = await screen.findByLabelText("搜索连接器");
    await screen.findByRole("button", { name: "管理 GitHub" });
    expect(screen.getByRole("tab", { name: "全部 4" })).toBeTruthy();
    expect(screen.getByRole("tab", { name: "可使用 1" })).toBeTruthy();
    expect(await screen.findByRole("tab", { name: "待配置 3" })).toBeTruthy();
    await user.type(search, "Apigo");
    expect(screen.queryByRole("heading", { name: "GitHub", level: 3 })).toBeNull();
    expect(screen.getByRole("tab", { name: "全部 1" })).toBeTruthy();
    await user.click(screen.getByRole("tab", { name: "可使用 0" }));
    expect(screen.getByText("没有匹配的连接器")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "清除筛选" }));
    await user.click(screen.getByRole("combobox", { name: "连接器类型" }));
    await user.click(screen.getByRole("option", { name: "模型服务" }));
    expect(screen.getByRole("tab", { name: "全部 2" })).toBeTruthy();
    expect(screen.getByRole("heading", { name: "Apigo Models", level: 3, hidden: true })).toBeTruthy();
  });

  it.each(["log", "authorized", "on"])("converges legacy view=%s to the catalog and fails closed for unknown status", async view => {
    vi.mocked(getUserGitCredentials).mockRejectedValueOnce(new Error("unavailable"));
    renderPage(`/w/platform-engineering/connectors?view=${view}&connector=git:github-com`);
    await screen.findByRole("dialog", { name: "GitHub" });
    expect(within(row("GitHub")).getByText("状态未知")).toBeTruthy();
    expect(screen.getByRole("button", { name: "前往授权" }).hasAttribute("disabled")).toBe(true);
    expect(screen.getByRole("tab", { name: "状态待确认 1", hidden: true })).toBeTruthy();
    expect(screen.queryByRole("table", { name: "连接器授权记录" })).toBeNull();
    expect(screen.getByRole("heading", { name: "Apigo Models", level: 3, hidden: true })).toBeTruthy();
  });

  it("preserves filters and unrelated URL parameters when deep links close, with Back", async () => {
    const user = userEvent.setup(); renderPage("/w/platform-engineering/connectors?connector=git:github-com&q=Apigo&type=model&status=setup&origin=onboarding");
    await screen.findByRole("dialog", { name: "GitHub" }); await close(user, "GitHub");
    expect(screen.getByTestId("location").textContent).toBe("?q=Apigo&type=model&status=setup&origin=onboarding");
    expect(screen.getByRole("tab", { name: "待配置 1" }).getAttribute("aria-selected")).toBe("true");
    await user.click(screen.getByRole("button", { name: "Back" }));
    expect(await screen.findByRole("dialog", { name: "GitHub" })).toBeTruthy();
  });

  it("keeps invalid deep links unavailable without selecting another connector", async () => {
    const user = userEvent.setup(); renderPage("/w/platform-engineering/connectors?connector=git:missing");
    await screen.findByText("此连接器当前不可用"); expect(screen.queryByRole("dialog")).toBeNull();
    await user.click(screen.getByRole("button", { name: "返回目录" }));
    expect(screen.getByTestId("location").textContent).toBe("");
  });

  it("shows the updated managed model status and restores focus when the row leaves its filter", async () => {
    const user = userEvent.setup(); const client = renderPage("/w/platform-engineering/connectors?status=setup");
    await open(user, "Apigo Models");
    act(() => { client.setQueryData(connectorKeys.model("u1", "platform-engineering"), [{ gatewayId: "apigo", configured: true, revision: 2 }]); });
    expect(await within(screen.getByRole("dialog")).findByText("已就绪")).toBeTruthy();
    expect(screen.queryByLabelText("API Key")).toBeNull();
    expect(screen.queryByRole("link", { name: /创建 API Key/ })).toBeNull();
    for (const name of ["保存凭据", "更新凭据", "撤销连接"]) expect(screen.queryByRole("button", { name })).toBeNull();
    await close(user, "Apigo Models");
    expect(screen.queryByRole("heading", { name: "Apigo Models", level: 3 })).toBeNull();
    await waitFor(() => expect(document.activeElement).toBe(screen.getByLabelText("搜索连接器").closest("div")));
  });

  it("hides dependent ordinary entries when governance fails", async () => {
    vi.mocked(listWorkspaceConnectorDefinitions).mockRejectedValueOnce(new Error("governance unavailable"));
    renderPage(); await screen.findByRole("alert");
    expect(screen.queryByRole("heading", { name: "GitHub", level: 3 })).toBeNull();
    expect(screen.queryByRole("heading", { name: "Apigo Models", level: 3 })).toBeNull();
    expect(screen.queryByRole("heading", { name: "Internal SSO", level: 3 })).toBeNull();
  });

  it("excludes providers without document support and keeps only the current owner's enterprise connection", async () => {
    vi.mocked(listEnterpriseProviders).mockResolvedValueOnce([
      { organizationId: "org-1", id: "slack", name: "Slack", enabled: true, active: true, capabilities: { accountLogin: true, documents: false, imChatBot: false, organizationIM: true, autoProvision: true } },
      { organizationId: "org-1", id: "lark", name: "Lark", enabled: true, active: true, contentGrantEnabled: true },
      { organizationId: "org-1", id: "feishu", name: "Feishu", enabled: true, active: true, contentGrantEnabled: true },
    ]);
    vi.mocked(listEnterpriseConnections).mockResolvedValueOnce([
      { id: "other-owner", organizationId: "org-1", provider: "lark", workspaceId: "platform-engineering", ownerUserId: "u2", status: "active", externalTenantId: "OTHER", grantedScopes: [], createdAt: "2026-10-01", updatedAt: "2026-10-01", revision: 1 },
      { id: "mine", organizationId: "org-1", provider: "feishu", workspaceId: "platform-engineering", ownerUserId: "u1", status: "active", externalTenantId: "MINE", grantedScopes: [], createdAt: "2026-10-01", updatedAt: "2026-10-01", revision: 2 },
    ]);
    const user = userEvent.setup(); renderPage();
    await open(user, "Lark"); expect(screen.queryByText("OTHER")).toBeNull();
    await close(user, "Lark"); await open(user, "Feishu"); expect(screen.getByText("MINE")).toBeTruthy();
    expect(screen.queryByRole("heading", { name: "Slack", level: 3 })).toBeNull();
  });

  it("reloads managed model status when account or workspace scope changes", async () => {
    const user = userEvent.setup(); const client = renderPage("/w/platform-engineering/connectors?connector=model:apigo");
    await within(await screen.findByRole("dialog", { name: "Apigo Models" })).findByText("尚未分配");
    act(() => { client.setQueryData(connectorKeys.model("u1", "platform-engineering"), [{ gatewayId: "apigo", configured: true, revision: 2 }]); });
    await within(screen.getByRole("dialog", { name: "Apigo Models" })).findByText("已就绪");
    await cleanupPage();
    vi.mocked(getCurrentIdentity).mockResolvedValueOnce({ ...identity, userId: "u2", displayName: "User Two" });
    renderPage("/w/platform-engineering/connectors?connector=model:apigo");
    await within(await screen.findByRole("dialog", { name: "Apigo Models" })).findByText("尚未分配");
    fireEvent.click(screen.getByRole("link", { name: "其他工作区", hidden: true }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await open(user, "Apigo Models");
    expect(screen.queryByLabelText("API Key")).toBeNull();
    expect(vi.mocked(getUserGitCredentials).mock.calls.length).toBeGreaterThanOrEqual(2);
    expect(listAllAvailableModels).toHaveBeenCalledWith("other");
  });

  it("exposes content-enabled Lark independently of SSO and trusts server grant status", async () => {
    vi.mocked(listWorkspaceConnectorDefinitions).mockResolvedValueOnce([
      { id: "enterprise-lark", workspaceId: "platform-engineering", name: "Lark", category: "enterprise", description: "lark", custom: false, exposed: false, revision: 2, updatedBy: "admin", updatedAt: "" },
    ]);
    vi.mocked(listEnterpriseProviders).mockResolvedValueOnce([
      { organizationId: "org-1", id: "lark", name: "Lark", enabled: true, active: false, contentGrantEnabled: true },
      { organizationId: "org-1", id: "feishu", name: "Feishu", enabled: true, active: false, contentGrantEnabled: true },
      { organizationId: "org-1", id: "slack", name: "Slack", enabled: true, active: true, contentGrantEnabled: false },
    ]);
    vi.mocked(listEnterpriseConnections).mockResolvedValueOnce([
      { id: "renewable", organizationId: "org-1", provider: "lark", workspaceId: "platform-engineering", ownerUserId: "u1", status: "active", externalTenantId: "TENANT", expiresAt: "2020-01-01", grantedScopes: [], createdAt: "2026-10-01", updatedAt: "2026-10-01", revision: 1 },
      { id: "invalid-refresh", organizationId: "org-1", provider: "feishu", workspaceId: "platform-engineering", ownerUserId: "u1", status: "expired", grantedScopes: [], createdAt: "2026-10-01", updatedAt: "2026-10-01", revision: 1 },
    ]);
    const user = userEvent.setup(); renderPage();
    await open(user, "Lark");
    const larkDialog = screen.getByRole("dialog", { name: "Lark" });
    const reauthBtn = within(larkDialog).getByRole("button", { name: "重新授权" });
    expect(reauthBtn.hasAttribute("disabled")).toBe(false);
    expect(reauthBtn.getAttribute("data-variant")).toBe("outline");
    expect(within(larkDialog).getByText("已连接")).toBeTruthy();
    await close(user, "Lark");
    expect(within(row("Feishu")).getByText(/重新授权/)).toBeTruthy();
    expect(screen.queryByRole("heading", { name: "Slack", level: 3 })).toBeNull();
  });
  it("never displays model key application guidance for either official or custom endpoints", async () => {
    const user = userEvent.setup(); const client = renderPage(); await open(user, "Apigo Models");
    expect(within(screen.getByRole("dialog")).queryByRole("link")).toBeNull();
    await close(user, "Apigo Models");
    vi.mocked(listAllAvailableModels).mockResolvedValueOnce([{ gatewayId: "apigo", gatewayName: "Apigo Models", gatewayBaseUrl: "https://models.example/v1", logicalName: "custom", providerId: "apigo", modelId: "custom", protocol: "openai-responses" }]);
    await act(async () => { await client.invalidateQueries({ queryKey: ["models", "available", "credentials", "platform-engineering", "u1"] }); });
    await open(user, "Apigo Models");
    expect(screen.queryByRole("link", { name: /APIGO/ })).toBeNull();
  });

  it("fails closed when Git metadata becomes unavailable", async () => {
    const user = userEvent.setup(); const client = renderPage();
    await open(user, "GitHub");
    vi.mocked(listGitConnectors).mockRejectedValueOnce(new Error("metadata unavailable"));
    await act(async () => { await client.invalidateQueries({ queryKey: ["git-connectors", "available"] }); });
    await waitFor(() => expect(screen.getByRole("button", { name: "重新授权" }).hasAttribute("disabled")).toBe(true));
  });

  it("keeps the opened model status unknown when metadata can no longer be fetched", async () => {
    const user = userEvent.setup(); const client = renderPage();
    await open(user, "Apigo Models");
    vi.mocked(getUserLLMCredentials).mockRejectedValueOnce(new Error("credential status unavailable"));
    await act(async () => { await client.invalidateQueries({ queryKey: connectorKeys.model("u1", "platform-engineering") }); });
    const dialog = screen.getByRole("dialog", { name: "Apigo Models" });
    expect(await within(dialog).findByText("状态未知")).toBeTruthy();
    expect(within(dialog).queryByLabelText("API Key")).toBeNull();
  });

  it("freezes the Git revoke revision inside the real nested confirmation", async () => {
    vi.mocked(deleteUserGitCredential).mockResolvedValueOnce({ connectorId: "github-com", configured: false, revision: 4 });
    const user = userEvent.setup(); const client = renderPage(); await open(user, "GitHub");
    await user.click(screen.getByRole("button", { name: "撤销连接" }));
    const confirm = screen.getByRole("dialog", { name: "确认撤销连接" });
    act(() => { client.setQueryData(connectorKeys.git("u1"), [{ connectorId: "github-com", configured: true, revision: 99 }]); });
    await user.click(within(confirm).getByRole("button", { name: "撤销连接" }));
    await waitFor(() => expect(deleteUserGitCredential).toHaveBeenCalledWith({ connectorId: "github-com", expectedRevision: 3 }));
    expect(await screen.findByRole("dialog", { name: "GitHub" })).toBeTruthy();
  });

  it.each(["git", "model"])("pins the resolved %s alias when its first service is hidden", async kind => {
    const git = kind === "git";
    vi.mocked(listGitConnectors).mockResolvedValueOnce([github, gitlab]);
    if (!git) vi.mocked(listAllAvailableModels).mockResolvedValueOnce([
      { gatewayId: "apigo", gatewayName: "Apigo Models", logicalName: "first", providerId: "apigo", modelId: "first", protocol: "openai-responses" },
      { gatewayId: "backup", gatewayName: "Backup Models", logicalName: "second", providerId: "custom", modelId: "second", protocol: "openai-responses" },
    ]);
    const user = userEvent.setup(); const client = renderPage(`/w/platform-engineering/connectors?connector=${kind}`);
    const name = git ? "GitHub" : "Apigo Models";
    await screen.findByRole("dialog", { name });
    act(() => { client.setQueryData(["governance", "platform-engineering", "connectors"], [{ id: git ? "git-github-com" : "llm-apigo", exposed: false }]); });
    await waitFor(() => expect(screen.getByRole("dialog", { name })).toBeTruthy());
    expect(screen.queryByRole("dialog", { name: git ? "GitLab" : "Backup Models" })).toBeNull();
    if (git) {
      expect(screen.getByRole("button", { name: "重新授权" }).hasAttribute("disabled")).toBe(true);
    } else {
      expect(within(screen.getByRole("dialog", { name })).getByText("状态未知")).toBeTruthy();
      expect(screen.queryByLabelText("API Key")).toBeNull();
    }
  });


  it("does not expose webhook credentials in the personal connector dialog", async () => {
    const user = userEvent.setup(); renderPage(); await open(user, "GitHub");
    expect(screen.queryByLabelText("签名密钥")).toBeNull();
    expect(screen.queryByLabelText("Webhook 地址")).toBeNull();
  });

  it("lists enabled tracker connectors, filters by type and saves the personal API key", async () => {
    vi.mocked(listTrackerConnectors).mockResolvedValueOnce([linear]);
    vi.mocked(getTrackerCredentials).mockResolvedValueOnce([{ connectorId: "linear", configured: true, revision: 3 }]);
    vi.mocked(setTrackerCredential).mockResolvedValueOnce({ connectorId: "linear", configured: true, revision: 4 });
    const user = userEvent.setup(); renderPage();
    expect(await screen.findByRole("heading", { name: "Issue 跟踪" })).toBeTruthy();
    const trackerRow = (await screen.findByRole("heading", { name: "Linear", level: 3, hidden: true })).closest("li")!;
    expect(within(trackerRow).getByText("已连接")).toBeTruthy();
    await user.click(screen.getByRole("combobox", { name: "连接器类型" }));
    await user.click(screen.getByRole("option", { name: "Issue 跟踪" }));
    expect(screen.queryByRole("heading", { name: "GitHub", level: 3, hidden: true })).toBeNull();
    await user.click(screen.getByRole("button", { name: "管理 Linear" }));
    expect(await screen.findByRole("dialog", { name: "Linear" })).toBeTruthy();
    await user.type(screen.getByLabelText("个人 API Key"), "lin_key");
    await user.click(screen.getByRole("button", { name: "更新凭据" }));
    await waitFor(() => expect(setTrackerCredential).toHaveBeenCalledWith({ connectorId: "linear", token: "lin_key", expectedRevision: 3 }));
  });

  it("uses the Jira OAuth grant for catalog status and opens the OAuth dialog", async () => {
    const grant = { connectorId: "jira", workspaceId: "platform-engineering", authorized: true, cloudId: "cloud-1", accountId: "acc-1", scopes: ["read:jira-work"], expiresAt: "2099-01-01T00:00:00Z", revision: 2 };
    vi.mocked(listTrackerConnectors).mockResolvedValueOnce([jira]);
    vi.mocked(getTrackerOAuthStatus).mockResolvedValueOnce(grant).mockResolvedValueOnce(grant);
    const user = userEvent.setup(); renderPage();
    const row = (await screen.findByRole("heading", { name: "Jira", level: 3, hidden: true })).closest("li")!;
    expect(within(row).getByText("已连接")).toBeTruthy();
    await user.click(within(row).getByRole("button", { name: "管理 Jira" }));
    expect(await screen.findByRole("dialog", { name: "Jira" })).toBeTruthy();
    expect(await screen.findByText("cloud-1")).toBeTruthy();
    expect(screen.queryByLabelText("个人 API Key")).toBeNull();
    expect(screen.getByRole("button", { name: "刷新授权" })).toBeTruthy();
  });

  it("shows workspace shared credential fallback status and preserves stale personal state", async () => {
    vi.mocked(getUserLLMCredentials).mockResolvedValueOnce([{ gatewayId: "apigo", source: "workspace", configured: true, revision: 1 }]);
    const user = userEvent.setup();
    renderPage();
    await screen.findByRole("heading", { name: "Apigo Models", level: 3 });
    expect(within(row("Apigo Models")).getByText("使用工作区共享凭据")).toBeTruthy();
    await open(user, "Apigo Models");
    const dialog = screen.getByRole("dialog", { name: "Apigo Models" });
    expect(within(dialog).getByText("使用工作区共享凭据")).toBeTruthy();
    expect(within(dialog).getByText("个人模型凭据尚未分配，当前自动使用本工作区的共享凭据。")).toBeTruthy();
    await close(user, "Apigo Models");

    await cleanupPage();
    vi.mocked(getUserLLMCredentials).mockResolvedValueOnce([{ gatewayId: "apigo", configured: false, needsReauthorization: true, revision: 2 }]);
    renderPage("/w/platform-engineering/connectors?connector=model:apigo");
    const staleDialog = await screen.findByRole("dialog", { name: "Apigo Models" });
    expect(within(staleDialog).getByText("需平台处理")).toBeTruthy();
    expect(within(staleDialog).queryByText("使用工作区共享凭据")).toBeNull();
  });

  it("renders unified chrome, human identity, copyable tenant ID and footer actions in enterprise, git and model dialogs", async () => {
    vi.mocked(listEnterpriseProviders).mockResolvedValueOnce([
      { organizationId: "org-1", id: "feishu", name: "飞书", enabled: true, active: true, contentGrantEnabled: true },
      { organizationId: "org-1", id: "lark", name: "Lark", enabled: true, active: true, contentGrantEnabled: true },
    ]);
    vi.mocked(listEnterpriseConnections).mockResolvedValueOnce([
      { id: "mine", organizationId: "org-1", provider: "feishu", workspaceId: "platform-engineering", ownerUserId: "u1", status: "active", externalTenantId: "19c49c3bae48dbe0", grantedScopes: [], createdAt: "2026-10-01", updatedAt: "2026-10-01", revision: 2 },
    ]);
    const user = userEvent.setup();
    renderPage();

    await screen.findByRole("heading", { name: "飞书", level: 3 });
    expect(within(row("飞书")).getByText("此用户授权的企业文档")).toBeTruthy();
    expect(within(row("飞书")).queryByText("feishu")).toBeNull();

    await open(user, "飞书");
    const feishuDialog = screen.getByRole("dialog", { name: "飞书" });
    expect(within(feishuDialog).getByText("User One")).toBeTruthy();
    expect(within(feishuDialog).queryByText("u1")).toBeNull();
    expect(within(feishuDialog).queryByText("feishu")).toBeNull();
    expect(within(feishuDialog).getByText("企业内容")).toBeTruthy();
    expect(within(feishuDialog).getByText("已连接")).toBeTruthy();
    expect(within(feishuDialog).getByText("19c49c3bae48dbe0")).toBeTruthy();
    expect(within(feishuDialog).getByRole("button", { name: "复制 租户" })).toBeTruthy();
    expect(within(feishuDialog).getByText("授权与使用说明")).toBeTruthy();
    const revokeBtn = within(feishuDialog).getByRole("button", { name: "撤销连接" });
    expect(revokeBtn.getAttribute("data-variant")).toBe("destructive-ghost");
    expect(revokeBtn.closest('[data-slot="dialog-footer"]')).toBeTruthy();
    expect(within(feishuDialog).getByRole("button", { name: "重新授权" }).getAttribute("data-variant")).toBe("outline");
    await close(user, "飞书");

    await open(user, "Lark");
    const larkDialog = screen.getByRole("dialog", { name: "Lark" });
    expect(within(larkDialog).getByText("未连接")).toBeTruthy();
    expect(within(larkDialog).getByRole("button", { name: "前往授权" }).getAttribute("data-variant")).toBe("default");
    await close(user, "Lark");

    await open(user, "GitHub");
    const gitDialog = screen.getByRole("dialog", { name: "GitHub" });
    expect(within(gitDialog).getByText("代码托管")).toBeTruthy();
    expect(within(gitDialog).getByText("已配置")).toBeTruthy();
    expect(within(gitDialog).getByText("User One")).toBeTruthy();
    expect(within(gitDialog).getByRole("button", { name: "重新授权" }).getAttribute("data-variant")).toBe("outline");
    await close(user, "GitHub");

    await open(user, "Apigo Models");
    const modelDialog = screen.getByRole("dialog", { name: "Apigo Models" });
    expect(within(modelDialog).getByText("模型服务")).toBeTruthy();
    expect(within(modelDialog).getByText("尚未分配")).toBeTruthy();
  });

});


it("MCP目录中的typed缺值保持未配置，不能因旧artifact键为空而就绪", async () => {
  const content = { mcpServers: { weather_mcp: { type: "remote_mcp", url: "https://weather.example.test", auth: { type: "query" }, parameterBindings: { query: { api_key: { kind: "envRef", key: "WEATHER_MCP_API_KEY" } } } } } };
  const typed = { ...notion, id: "weather-mcp", name: "weather-mcp", displayName: "Weather MCP", draft: { content, revision: 1, updatedBy: "u1", updatedAt: "now" } } as MarketplaceAsset;
  vi.mocked(listMarketplaceAssets).mockResolvedValue([typed]);
  vi.mocked(readMCPAssetContent).mockReturnValue(content as import("../lib/mcp-assets-api").MCPAssetContent);
  vi.mocked(getPersonalLogicalEnvironment).mockResolvedValue({ id: "personal-u1", name: "个人环境", revision: 1, createdAt: "now", updatedAt: "now", scope: "personal", ownerUserId: "u1" });
  vi.mocked(listEnvironmentVariables).mockResolvedValue([]);
  const client = renderPage();
  await screen.findByRole("heading", { name: "Weather MCP", level: 3, hidden: true });
  await waitFor(() => expect(within(row("Weather MCP")).getByText("未连接")).toBeTruthy());
  act(() => client.setQueryData(["environment-config", "variables", "personal-u1", "u1"], [{ key: "WEATHER_MCP_API_KEY", configured: true, revision: 1, binding: { kind: "literal", secret: true }, secret: true, resolution: { status: "resolved", secret: true, missingKeys: [] } }]));
  await waitFor(() => expect(within(row("Weather MCP")).getByText("可使用")).toBeTruthy());
  expect(getPersonalLogicalEnvironment).toHaveBeenCalledTimes(1);
});

it("默认连接目录隐藏未安装且未授权的 MCP，点击提示可前往 Marketplace", async () => {
  vi.mocked(listMarketplaceAssets).mockResolvedValue([notion]);
  renderPage();
  await screen.findByRole("heading", { name: "Apigo Models", level: 3 });
  expect(screen.queryByRole("heading", { name: "Notion", level: 3 })).toBeNull();
  expect(screen.getByText(/仅展示已安装到 SkyBot 的 MCP 服务/)).toBeTruthy();
});

it("从数字员工详情页携带合法 returnTo 进入时展示返回数字员工入口，非法跨工作区地址被拦截", async () => {
  renderPage("/w/ws-1/connectors?type=mcp&returnTo=%2Fw%2Fws-1%2Fmy-ai%3Fsection%3Demployees%26employee%3Demp-1");
  const backLink = await screen.findByRole("link", { name: "返回数字员工" });
  expect(backLink.getAttribute("href")).toBe("/w/ws-1/my-ai?section=employees&employee=emp-1");

  cleanup();
  renderPage("/w/ws-1/connectors?type=mcp&returnTo=%2Fw%2Fother-ws%2Fmy-ai%3Femployee%3Demp-1");
  await screen.findByRole("heading", { name: "连接与授权", level: 1 });
  expect(screen.queryByRole("link", { name: "返回数字员工" })).toBeNull();
});
