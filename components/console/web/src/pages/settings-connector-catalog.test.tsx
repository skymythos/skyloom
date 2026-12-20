// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { listAdminGitConnectors, saveGitConnector, saveGitOAuthConfig, saveWorkspaceConnectorDefinition } from "../lib/http-api";
import type { CustomConnector, GitConnector, WorkspaceConnectorDefinition } from "../lib/types";
import { SettingsPage } from "./settings-page";

const mockGetCurrentIdentity = vi.hoisted(() => vi.fn().mockResolvedValue({ userId: "admin", platformRole: "admin", isAdmin: true, workspaceMemberships: [{ workspaceId: "workspace", organizationId: "org", role: "workspace_admin" }] }));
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
vi.mock("../lib/http-api", async original => ({
  ...await original<typeof import("../lib/http-api")>(),
  getCurrentIdentity: mockGetCurrentIdentity,
  listOrganizations: vi.fn().mockResolvedValue([]),
  listEnterpriseProviders: vi.fn().mockResolvedValue([]),
  getLLMGateways: vi.fn().mockResolvedValue([]),
  listAdminGitConnectors: vi.fn().mockResolvedValue([]),
  listWorkspaceConnectorDefinitions: vi.fn().mockResolvedValue([]),
  getGitOAuthConfig: vi.fn(async (connectorId: string) => ({
    connectorId, clientId: "existing-client", secretConfigured: true,
    redirectUri: "https://console.example/api/v1/git-connectors/oauth/callback", revision: 4,
  })),
  saveGitConnector: vi.fn(),
  saveGitOAuthConfig: vi.fn(),
  saveWorkspaceConnectorDefinition: vi.fn(),
}));
vi.mock("../api/tracker-connectors", () => ({
  listAdminTrackerConnectors: vi.fn().mockResolvedValue([]),
}));
vi.mock("../api/generated/connector-events/connector-events", () => ({
  connectorEventsConnectors: vi.fn().mockResolvedValue({ data: { connectors: [] } }),
}));

const gitlab: GitConnector = { id: "gitlab", name: "GitLab", provider: "gitlab", baseUrl: "https://gitlab.com", apiBaseUrl: "https://gitlab.com/api/v4", enabled: true, revision: 7 };
const policy: WorkspaceConnectorDefinition = { id: "git-gitlab", workspaceId: "workspace", name: "GitLab", category: "git", description: "gitlab", custom: false, exposed: true, revision: 4, updatedBy: "admin", updatedAt: "" };
const custom: CustomConnector = { id: "internal-sso", workspaceId: "workspace", name: "Internal SSO", description: "Legacy custom connector", environmentName: "INTERNAL_TOKEN", authorizationUrl: "https://auth.example.test/authorize", tokenUrl: "https://auth.example.test/token", clientId: "client", scopes: ["read"], exposed: true, secretConfigured: true, callbackUrl: "https://console.example.test/callback", revision: 2, updatedBy: "admin", updatedAt: "" };

beforeEach(() => vi.clearAllMocks());
afterEach(cleanup);

function mount() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity }, mutations: { retry: false } } });
  client.setQueryData(["admin", "workspace", "custom-connectors"], [custom]);
  client.setQueryData(["governance", "workspace", "connectors"], [policy, { ...custom, category: "oauth", custom: true }]);
  render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/workspace/settings?section=platform-connectors"]}>
    <Routes><Route path="/w/:workspaceId/settings" element={<SettingsPage />} /></Routes>
  </MemoryRouter></QueryClientProvider>);
  return client;
}

it("目录不提供添加入口，也不展示或查询历史自定义连接器", async () => {
  vi.mocked(listAdminGitConnectors).mockResolvedValueOnce([gitlab]);
  mount();
  const list = await screen.findByRole("list", { name: "连接器列表" });
  expect(within(list).getAllByRole("listitem")).toHaveLength(1);
  expect(within(list).getByRole("listitem", { name: "GitLab" })).toBeTruthy();
  expect(screen.queryByText("Internal SSO")).toBeNull();
  expect(screen.queryByRole("button", { name: /添加.*连接器|添加 Git/ })).toBeNull();
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(screen.queryByRole("alert")).toBeNull();
});

it.each(["https://git.company.example", "https://git.saas.example"])("从官方 GitLab 卡片保存服务地址 %s，并保留类型和治理策略", async baseUrl => {
  vi.mocked(listAdminGitConnectors).mockResolvedValueOnce([gitlab]);
  const saved = { ...gitlab, baseUrl, apiBaseUrl: `${baseUrl}/api/v4`, revision: 8 };
  vi.mocked(saveGitConnector).mockResolvedValueOnce(saved);
  const user = userEvent.setup(), client = mount();
  const trigger = await screen.findByRole("button", { name: "配置 GitLab" });
  await user.click(trigger);
  const editor = within(await screen.findByRole("dialog", { name: "编辑 GitLab" }));
  const instance = editor.getByLabelText("实例地址");
  expect((instance as HTMLInputElement).value).toBe(gitlab.baseUrl);
  expect(instance.hasAttribute("readonly")).toBe(false);
  await user.clear(instance);
  await user.type(instance, baseUrl);
  await user.click(editor.getByRole("button", { name: "高级配置" }));
  expect((editor.getByLabelText("API 地址") as HTMLInputElement).value).toBe(saved.apiBaseUrl);
  expect(saveGitConnector).not.toHaveBeenCalled();
  const save = editor.getByRole("button", { name: "保存 Git 链接器" });
  await waitFor(() => expect((save as HTMLButtonElement).disabled).toBe(false));
  await user.click(save);
  await waitFor(() => expect(saveGitConnector).toHaveBeenCalledWith({ connector: { id: gitlab.id, name: gitlab.name, provider: "gitlab", baseUrl, apiBaseUrl: saved.apiBaseUrl, enabled: true }, expectedRevision: 7 }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(client.getQueryData(["admin", "git-connectors"])).toEqual([saved]);
  expect(saveGitOAuthConfig).not.toHaveBeenCalled();
  expect(saveWorkspaceConnectorDefinition).not.toHaveBeenCalled();
  const card = within(screen.getByRole("listitem", { name: "GitLab" }));
  expect(card.getByText(baseUrl)).toBeTruthy();
  expect(card.getByText(saved.apiBaseUrl)).toBeTruthy();
  await waitFor(() => expect(document.activeElement).toBe(trigger));
  await user.keyboard("{Enter}");
  expect((await screen.findByLabelText("实例地址") as HTMLInputElement).value).toBe(baseUrl);
  await user.keyboard("{Escape}");
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
});
