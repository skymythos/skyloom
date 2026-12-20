// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { afterEach, expect, it, vi } from "vitest";
import { ConnectorsPage } from "./connectors-page";
import { listArtifactEnvironmentValues, listLogicalEnvironments, saveArtifactEnvironmentValue } from "../lib/environment-config-api";
import { getMCPConnectionStatus, getMCPToolCatalog, saveMCPToolPolicy } from "../lib/mcp-assets-api";
import type { MarketplaceAsset } from "../lib/types";
import { translate } from "../lib/i18n";
import { createQueryClient } from "../lib/query-feedback";

const release = (version: string) => ({ version, content: { mcpServers: { demo: { url: "https://example.test/mcp", headers: { Authorization: "Bearer {{artifact.TOKEN}}" }, auth: { type: "header" } } } } });
const asset: MarketplaceAsset = { id: "demo", kind: "mcp", name: "demo", displayName: "Demo MCP", status: "active", scope: "workspace", authorUserId: "u1", maintainerUserIds: [], tagRevision: 1, revision: 4, createdAt: "2026-11-05T00:00:00Z", updatedAt: "2026-11-05T00:00:00Z", draft: { content: release("current").content, revision: 4, updatedBy: "u1", updatedAt: "2026-11-05T00:00:00Z" }, releases: [] };
const mockGetCurrentIdentity = vi.hoisted(() => vi.fn(async () => ({ userId: "u1", displayName: "User", workspaceMemberships: [{ workspaceId: "w1", workspaceName: "Workspace", role: "workspace_admin" }] })));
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
vi.mock("../lib/http-api", async importOriginal => ({ ...(await importOriginal<typeof import("../lib/http-api")>()),
  getCurrentIdentity: mockGetCurrentIdentity,
  listGitConnectors: vi.fn(async () => []), getUserGitCredentials: vi.fn(async () => []),
  listAllAvailableModels: vi.fn(async () => []), getUserLLMCredentials: vi.fn(async () => []),
  listEnterpriseConnections: vi.fn(async () => []), listWorkspaceConnectorDefinitions: vi.fn(async () => []),
  listCustomConnectors: vi.fn(async () => []), getCustomConnectorAuthorizations: vi.fn(async () => []),
  listMarketplaceAssets: vi.fn(async input => input.scope === "workspace" ? [asset] : []),
  listCapabilities: vi.fn(async () => []), getMarketplaceAsset: vi.fn(async () => asset),
}));
vi.mock("../api/tracker-connectors", async importOriginal => ({ ...(await importOriginal<typeof import("../api/tracker-connectors")>()),
  listTrackerConnectors: vi.fn(async () => []), getTrackerCredentials: vi.fn(async () => []),
}));
vi.mock("../lib/environment-config-api", async importOriginal => ({ ...(await importOriginal<typeof import("../lib/environment-config-api")>()),
  listLogicalEnvironments: vi.fn(async () => [{ id: "default", name: "Development", workspaceId: "w1" }, { id: "prod", name: "Production", workspaceId: "w1" }]),
  listArtifactEnvironmentValues: vi.fn(async () => [{ key: "TOKEN", configured: false, revision: 0 }]),
  saveArtifactEnvironmentValue: vi.fn(),
}));
vi.mock("../lib/mcp-assets-api", async importOriginal => ({ ...(await importOriginal<typeof import("../lib/mcp-assets-api")>()),
  getMCPConnectionStatus: vi.fn(async () => ({ connectionId: "c", authStatus: "not_required" })),
  getMCPToolCatalog: vi.fn(async () => ({ connectionId: "c", authStatus: "not_required", allowedTools: null, tools: [] })),
  saveMCPToolPolicy: vi.fn(),
}));
vi.mock("../api/generated/skybot-capabilities/skybot-capabilities", () => ({
  skybotCapabilitiesList: vi.fn(async () => ({
    code: "ok", info: "", data: {
      revision: 1, syncStatus: "synced",
      items: [{ kind: "mcp", id: "demo", sourceType: "asset", name: "demo", displayName: "Demo MCP", description: "", scope: "workspace", enabled: true, status: "auth_required", installedAt: "2026-11-01T00:00:00Z", updatedAt: "2026-11-01T00:00:00Z" }],
    },
  })),
  skybotCapabilityInstall: vi.fn(),
  skybotCapabilityToggle: vi.fn(),
  skybotCapabilityUninstall: vi.fn(),
  skybotCapabilitiesSync: vi.fn(),
}));
afterEach(() => { cleanup(); vi.clearAllMocks(); vi.mocked(listArtifactEnvironmentValues).mockResolvedValue([{ key: "TOKEN", configured: false, revision: 0 }]); });
function Location() { return <output data-testid="location">{useLocation().search}</output>; }

it("MCP 连接状态失败时，当前资源的个人参数仍可用 CAS 保存", async () => {
  vi.mocked(getMCPConnectionStatus).mockRejectedValue(new Error("missing parameters"));
  vi.mocked(saveArtifactEnvironmentValue).mockResolvedValue({ key: "TOKEN", configured: true, revision: 1 });
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/w1/connectors"]}><Routes><Route path="/w/:workspaceId/connectors" element={<ConnectorsPage />} /></Routes></MemoryRouter></QueryClientProvider>);
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "配置 Demo MCP" }));
  const input = await screen.findByPlaceholderText("输入新值以保存或轮换") as HTMLInputElement;
  await waitFor(() => expect(input.matches(":disabled")).toBe(false));
  await user.type(input, "replacement-test-token");
  await user.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(saveArtifactEnvironmentValue).toHaveBeenCalledWith({ artifactKind: "mcp", artifactId: "demo", artifactVersion: "current", workspaceId: "w1", environmentId: "default", key: "TOKEN", value: "replacement-test-token", expectedRevision: 0 }));
});

it("真实连接列表弹窗仅保留一份工具策略，键盘查看定义不启用工具，失败后可重试保存", async () => {
  vi.mocked(listArtifactEnvironmentValues).mockResolvedValue([{ key: "TOKEN", configured: true, revision: 1 }]);
  let allowedTools: string[] = [];
  vi.mocked(getMCPToolCatalog).mockImplementation(async () => ({ connectionId: "c", authStatus: "not_required", allowedTools, tools: [{ name: "read", description: "Read files", inputSchema: { type: "object", properties: { owner: { type: "string" } } } }] }));
  vi.mocked(saveMCPToolPolicy).mockRejectedValueOnce(new Error("offline")).mockImplementation(async () => { allowedTools = ["read"]; return { connectionId: "c", authStatus: "not_required", allowedTools }; });
  const notify = { success: vi.fn(), error: vi.fn(), warning: vi.fn() };
  const client = createQueryClient({ notify, translate: () => (key, values) => translate("zh-CN", key, values) });
  render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/w1/connectors"]}><Routes><Route path="/w/:workspaceId/connectors" element={<ConnectorsPage />} /></Routes></MemoryRouter></QueryClientProvider>);
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: /^(配置|管理) Demo MCP$/ }));
  const dialog = await screen.findByRole("dialog", { name: "Demo MCP" });
  const tool = await within(dialog).findByRole("checkbox", { name: "启用 read" });
  await waitFor(() => expect(tool.hasAttribute("disabled")).toBe(false));
  expect(within(dialog).getAllByRole("heading", { name: "个人工具策略" })).toHaveLength(1);
  expect(within(dialog).getAllByRole("button", { name: "保存工具策略" })).toHaveLength(1);
  await user.click(within(dialog).getByRole("textbox", { name: "搜索工具名称或说明" }));
  await user.tab(); expect(document.activeElement).toBe(tool);
  await user.tab(); await user.keyboard("{Enter}");
  expect(tool.getAttribute("aria-checked")).toBe("false");
  expect(within(dialog).getByRole("region", { name: "工具定义" })).toBeTruthy();
  await user.tab({ shift: true }); await user.keyboard(" ");
  expect(tool.getAttribute("aria-checked")).toBe("true");
  await user.click(within(dialog).getByRole("button", { name: "保存工具策略" }));
  expect(await within(dialog).findByRole("alert")).toBeTruthy();
  expect(tool.getAttribute("aria-checked")).toBe("true");
  expect(notify.success).not.toHaveBeenCalled();
  expect(notify.error).not.toHaveBeenCalled();
  await user.click(within(dialog).getByRole("button", { name: "保存工具策略" }));
  await waitFor(() => expect(notify.success).toHaveBeenCalledExactlyOnceWith("配置已保存"));
  expect(within(dialog).queryByText("工具策略已保存")).toBeNull();
  expect(saveMCPToolPolicy).toHaveBeenLastCalledWith(expect.any(Function), { assetId: "demo", version: "current", environmentId: "default", workspaceId: "w1", allowedTools: ["read"] }, expect.any(String));
});
it("真实目录和弹窗使用当前资源，忽略旧URL版本环境，保存中阻止关闭并保留尚未保存的连接设置", async () => {
  let resolve!: (value: { key: string; configured: boolean; revision: number }) => void;
  vi.mocked(saveArtifactEnvironmentValue).mockReturnValueOnce(new Promise(yes => { resolve = yes; }));
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/w1/connectors?connector=mcp%3Ademo&version=1.0.0&environment=prod"]}><Location /><Routes><Route path="/w/:workspaceId/connectors" element={<ConnectorsPage />} /></Routes></MemoryRouter></QueryClientProvider>);
  const user = userEvent.setup();
  expect(await screen.findByRole("dialog", { name: "Demo MCP" })).toBeTruthy();
  const field = () => screen.getByPlaceholderText("输入新值以保存或轮换") as HTMLInputElement;
  await waitFor(() => expect(field().disabled).toBe(false));
  expect(screen.queryByRole("combobox", { name: "版本" })).toBeNull();
  expect(screen.queryByRole("combobox", { name: "环境" })).toBeNull();
  expect(listLogicalEnvironments).not.toHaveBeenCalled();
  await user.type(field(), "current-secret");
  await user.click(screen.getByRole("button", { name: "保存" }));
  expect(saveArtifactEnvironmentValue).toHaveBeenCalledWith({ artifactKind: "mcp", artifactId: "demo", artifactVersion: "current", workspaceId: "w1", environmentId: "default", key: "TOKEN", value: "current-secret", expectedRevision: 0 });
  expect(screen.getByRole("button", { name: "关闭Demo MCP" }).hasAttribute("disabled")).toBe(true);
  await act(async () => resolve({ key: "TOKEN", configured: true, revision: 1 }));
  await waitFor(() => expect(field().value).toBe(""));
  await waitFor(() => expect(field().disabled).toBe(false));
  await user.type(field(), "unsaved-next-value");
  await act(async () => client.setQueryData(["marketplace-asset", "demo", "u1"], { ...asset, draft: { content: release("current").content, revision: 5, updatedBy: "u1", updatedAt: "2026-11-05T00:00:00Z" } }));
  expect(field().value).toBe("unsaved-next-value");
  await user.click(screen.getByRole("button", { name: "关闭Demo MCP" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(screen.getByTestId("location").textContent).toBe("");
  await user.click(screen.getByRole("button", { name: /^(配置|管理) Demo MCP$/ }));
  expect(field().value).toBe("unsaved-next-value");
  const params = new URLSearchParams(screen.getByTestId("location").textContent!);
  expect(params.get("version")).toBeNull(); expect(params.get("environment")).toBeNull();
});
