// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, expect, it, vi } from "vitest";
import { ConnectorsPage } from "./connectors-page";
import { ConnectorLogo } from "./connector-presentation";
import { ConsolePreferencesProvider } from "../components/console-preferences";
import type { MarketplaceAsset } from "../lib/types";
import { getMCPConnectionStatus, MCPAssetError } from "../lib/mcp-assets-api";
import github from "../assets/connectors/github.svg";
import githubDark from "../assets/connectors/github-dark.svg";
import notionDark from "../assets/connectors/notion-dark.svg";
import linear from "../assets/connectors/linear.svg";
import jira from "../assets/connectors/jira.svg";
import context7 from "../assets/connectors/context7.png";
import lark from "../assets/connectors/lark.png";

const vendors = [
  { name: "context7", displayName: "Context7", icon: context7 },
  { name: "github", displayName: "GitHub", icon: github },
  { name: "linear", displayName: "Linear", icon: linear },
  { name: "jira", displayName: "Jira", icon: jira },
];
const assets = vendors.map(({ name, displayName }) => ({
  id: name, kind: "mcp", name, displayName, scope: "public", builtin: true, status: "active", latestVersion: "1.0.0",
  releases: [{ version: "1.0.0", content: { mcpServers: { [name]: { type: "remote_mcp", url: `https://${name}.example/mcp`, transport: "streamable-http", auth: name === "context7" ? { type: "none" } : { type: "oauth", oauth: name === "github" ? { clientId: "{{artifact.GITHUB_CLIENT_ID}}", clientSecret: "{{artifact.GITHUB_CLIENT_SECRET}}" } : {} } } } } }],
})) as MarketplaceAsset[];
let contentEnabled = true;

const mockGetCurrentIdentity = vi.hoisted(() => vi.fn(async () => ({ userId: "user", workspaceMemberships: [{ workspaceId: "ws", organizationId: "org", role: "workspace_admin" }] })));
vi.mock("../lib/auth-api", async importOriginal => {
  const actual = await importOriginal<typeof import("../lib/auth-api")>();
  const { useQuery } = await import("@tanstack/react-query");
  return {
    ...actual,
    AUTH_ME_QUERY_KEY: ["auth", "me"] as const,
    getCurrentIdentity: mockGetCurrentIdentity,
    useCurrentIdentity: (options?: Record<string, unknown>) =>
      useQuery({ queryKey: ["auth", "me"], queryFn: mockGetCurrentIdentity, staleTime: 60_000, retry: false, ...options }),
  };
});
vi.mock("../lib/http-api", async original => ({ ...await original<typeof import("../lib/http-api")>(),
  getCurrentIdentity: mockGetCurrentIdentity,
  listGitConnectors: vi.fn(async () => []), getUserGitCredentials: vi.fn(async () => []),
  listAllAvailableModels: vi.fn(async () => []), getUserLLMCredentials: vi.fn(async () => []),
  listEnterpriseProviders: vi.fn(async () => [{ id: "lark", name: "Lark", enabled: true, active: false, contentGrantEnabled: contentEnabled }]),
  listEnterpriseConnections: vi.fn(async () => []), listWorkspaceConnectorDefinitions: vi.fn(async () => []),
  listCustomConnectors: vi.fn(async () => []), getCustomConnectorAuthorizations: vi.fn(async () => []),
  listMarketplaceAssets: vi.fn(async input => input.scope === "public" ? assets : []),
  listCapabilities: vi.fn(async () => []), getMarketplaceAsset: vi.fn(async id => assets.find(asset => asset.id === id)),
}));
vi.mock("../api/tracker-connectors", async original => ({
  ...await original<typeof import("../api/tracker-connectors")>(),
  listTrackerConnectors: vi.fn(async () => []), getTrackerCredentials: vi.fn(async () => []),
}));
vi.mock("../api/generated/skybot-personal-model-keys/skybot-personal-model-keys", () => ({
  skybotPersonalModelKeyStatus: vi.fn(async () => ({ code: "ok", info: "", data: [] })),
}));
vi.mock("../api/generated/skybot-capabilities/skybot-capabilities", () => ({
  skybotCapabilitiesList: vi.fn(async () => ({
    code: "ok", info: "", data: {
      revision: 1, syncStatus: "synced",
      items: vendors.map(v => ({ kind: "mcp", id: v.name, sourceType: "asset", name: v.name, displayName: v.displayName, description: "", scope: "public", enabled: true, status: "auth_required", installedAt: "2026-11-01T00:00:00Z", updatedAt: "2026-11-01T00:00:00Z" })),
    },
  })),
  skybotCapabilityInstall: vi.fn(),
  skybotCapabilityToggle: vi.fn(),
  skybotCapabilityUninstall: vi.fn(),
  skybotCapabilitiesSync: vi.fn(),
}));
vi.mock("../api/generated/skybot-subscriptions/skybot-subscriptions", async original => ({
  ...await original<typeof import("../api/generated/skybot-subscriptions/skybot-subscriptions")>(),
  skybotSubscriptionStatus: vi.fn(async (_workspaceId, provider) => ({ code: "ok", info: "", data: { provider, state: "signed_out" } })),
}));
vi.mock("../lib/environment-config-api", async original => ({ ...await original<typeof import("../lib/environment-config-api")>(),
  listLogicalEnvironments: vi.fn(async () => [{ id: "default", name: "Default", workspaceId: "ws" }]),
  listArtifactEnvironmentValues: vi.fn(async () => []),
}));
vi.mock("../lib/mcp-assets-api", async original => ({ ...await original<typeof import("../lib/mcp-assets-api")>(),
  getMCPConnectionStatus: vi.fn(async (_, input) => ({ connectionId: input.assetId, authStatus: input.assetId === "context7" ? "not_required" : "authorization_required" })),
  getMCPToolCatalog: vi.fn(async () => ({ tools: [], authStatus: "not_required" })),
}));
afterEach(() => { cleanup(); contentEnabled = true; vi.clearAllMocks(); });
function mount() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/ws/connectors"]}><Routes><Route path="/w/:workspaceId/connectors" element={<ConnectorsPage />} /></Routes></MemoryRouter></QueryClientProvider>);
}

it("正式 Connector 页面展示四个公共 MCP 和已启用的 Lark，列表和详情均有品牌图标", async () => {
  mount();
  for (const vendor of [...vendors, { displayName: "Lark", icon: lark }]) {
    const heading = await screen.findByRole("heading", { level: 3, name: vendor.displayName });
    expect(heading.closest("li")?.querySelector("img")?.getAttribute("src")).toBe(vendor.icon);
  }
  await userEvent.click(screen.getByRole("button", { name: "配置 GitHub" }));
  const dialog = await screen.findByRole("dialog", { name: "GitHub" });
  expect(dialog.querySelector("img")?.getAttribute("src")).toBe(github);
  expect(await within(dialog).findByLabelText("OAuth Client ID")).toBeTruthy();
  expect(within(dialog).getByLabelText("OAuth Client Secret")).toBeTruthy();
  expect(within(dialog).getByRole("button", { name: "授权" })).toBeTruthy();
});

it("未开通内容授权的 Lark 不因图标补全而绕过服务端可见性条件", async () => {
  contentEnabled = false; mount();
  await screen.findByRole("heading", { level: 3, name: "Context7" });
  expect(screen.queryByRole("heading", { level: 3, name: "Lark" })).toBeNull();
});

it("自定义 MCP 不能仅靠同名伪装成内置厂商", () => {
  render(<ConnectorLogo entry={{ kind: "mcp", id: "custom", name: "GitHub", description: "", status: "disconnected", asset: { ...assets[1], builtin: false } }} />);
  expect(document.querySelector("img")).toBeNull();
});

it.each([
  ["marketplace.mcp.missing_parameters", "未授权", false],
  ["marketplace.mcp.unavailable", "状态未知", true],
] as const)("MCP 状态 %s 区分待配置与依赖故障", async (code, label, warning) => {
  const status = vi.mocked(getMCPConnectionStatus);
  const original = status.getMockImplementation()!;
  status.mockImplementation(async (...args) => {
    if (args[1].assetId === "github") throw new MCPAssetError(code, "test failure");
    return original(...args);
  });
  try {
    mount();
    const row = (await screen.findByRole("heading", { level: 3, name: "GitHub" })).closest("li")!;
    await within(row).findByText(label);
    expect(Boolean(screen.queryByRole("alert"))).toBe(warning);
    await userEvent.click(within(row).getByRole("button"));
    const dialog = await screen.findByRole("dialog", { name: "GitHub" });
    await within(dialog).findByLabelText("OAuth Client ID");
    expect(Boolean(within(dialog).queryByRole("alert"))).toBe(warning);
  } finally {
    status.mockImplementation(original);
  }
});

it.each([
  [assets[1], githubDark],
  [{ ...assets[1], name: "notion-private", builtin: false }, notionDark],
])("个人 Connector 保留暗色品牌和既有 Notion 图标，尺寸沿用目录合同", (asset, source) => {
  window.localStorage.setItem("fusion-theme", "dark");
  try {
    render(<ConsolePreferencesProvider><ConnectorLogo entry={{ kind: "mcp", id: asset.id, name: asset.displayName, description: "", status: "disconnected", asset }} /></ConsolePreferencesProvider>);
    const icon = document.querySelector("img");
    expect(icon?.getAttribute("src")).toBe(source);
    expect(icon?.classList.contains("size-7")).toBe(true);
    expect(icon?.classList.contains("size-4.5")).toBe(false);
    expect(screen.queryByRole("img")).toBeNull();
  } finally {
    window.localStorage.removeItem("fusion-theme");
  }
});
