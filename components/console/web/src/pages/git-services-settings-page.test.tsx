// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { getGitOAuthConfig, saveGitOAuthConfig, listAdminGitConnectors, saveGitConnector, listWorkspaceConnectorDefinitions, saveWorkspaceConnectorDefinition } from "../lib/http-api";
import type { GitConnector, WorkspaceConnectorDefinition } from "../lib/types";
import { createQueryClient } from "../lib/query-feedback";
import { translate } from "../lib/i18n";
import { GitConnectorEditor, GitServicesSettingsPage } from "./git-services-settings-page";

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
  getCurrentIdentity: vi
    .fn()
    .mockResolvedValue({
      userId: "admin-1",
      isAdmin: true,
      isSystemAdmin: true,
    }),
  listAdminGitConnectors: vi
    .fn()
    .mockResolvedValue([
      {
        id: "github-com",
        name: "GitHub",
        provider: "github",
        baseUrl: "https://github.com",
        apiBaseUrl: "https://api.github.com",
        enabled: true,
        revision: 1,
      },
    ]),
  getGitOAuthConfig: vi.fn(async (connectorId: string) => ({ connectorId, clientId: "existing-client", secretConfigured: true, redirectUri: "https://console.example/api/v1/git-connectors/oauth/callback", revision: 4 })),
  saveGitOAuthConfig: vi.fn(),
  saveGitConnector: vi.fn(),
  listWorkspaceConnectorDefinitions: vi.fn().mockResolvedValue([]),
  saveWorkspaceConnectorDefinition: vi.fn(),
}));

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
  vi.mocked(saveGitConnector).mockReset();
  vi.mocked(saveWorkspaceConnectorDefinition).mockReset();
  vi.mocked(listWorkspaceConnectorDefinitions).mockReset().mockResolvedValue([]);
});

describe("GitServicesSettingsPage", () => {
  it("新站点内置服务预设并随实例地址生成 API，无需填写内部 ID", async () => {
    const user = userEvent.setup();
    render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><GitServicesSettingsPage /></QueryClientProvider>);
    await user.click(await screen.findByRole("button", { name: "添加 Git 链接器" }));
    expect(screen.getByText("有未保存修改")).toBeTruthy();
    expect((screen.getByLabelText("名称") as HTMLInputElement).value).toBe("GitHub");
    expect(screen.getByRole("combobox", { name: "状态" }).textContent).toContain("停用");
    await user.click(screen.getByRole("combobox", { name: "服务提供方" }));
    await user.click(screen.getByRole("option", { name: "GitLab" }));
    const instance = screen.getByLabelText("实例地址");
    await user.clear(instance);
    await user.type(instance, "https://git.company.example");
    await user.click(screen.getByRole("button", { name: "高级配置" }));
    expect(screen.queryByLabelText("服务 ID")).toBeNull();
    expect((screen.getByLabelText("API 地址") as HTMLInputElement).value).toBe("https://git.company.example/api/v4");
    const api = screen.getByLabelText("API 地址");
    await user.clear(api);
    await user.type(api, "https://git.company.example/custom-api");
    await user.clear(instance);
    await user.type(instance, "https://new.company.example");
    expect((api as HTMLInputElement).value).toBe("https://git.company.example/custom-api");
  });

  it("keeps deployment-level Git service configuration under Settings", async () => {
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    const user = userEvent.setup();
    render(
      <QueryClientProvider client={queryClient}>
        <GitServicesSettingsPage />
      </QueryClientProvider>,
    );

    expect(
      await screen.findByRole("heading", { name: "Git 链接器" }),
    ).toBeTruthy();
    expect(
      await screen.findByRole("heading", { name: "全局 Git 链接器目录" }),
    ).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "编辑" }));
    expect(
      await screen.findByRole("dialog", { name: "编辑 GitHub" }),
    ).toBeTruthy();
    const instanceURL = await screen.findByLabelText("实例地址");
    await waitFor(() =>
      expect((instanceURL as HTMLInputElement).value).toBe(
        "https://github.com",
      ),
    );
    await user.clear(instanceURL);
    await user.type(instanceURL, "https://git.company.example");
    expect(document.activeElement).toBe(instanceURL);
    expect((instanceURL as HTMLInputElement).value).toBe(
      "https://git.company.example",
    );
    expect(screen.queryByLabelText(/Personal access token/)).toBeNull();
  });
});

it("全局 Git 目录只提供地址和启用配置", async () => {
  const user = userEvent.setup();
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><GitServicesSettingsPage /></QueryClientProvider>);
  await user.click(await screen.findByRole("button", { name: "编辑" }));
  expect(screen.queryByLabelText(/Token/)).toBeNull();
  expect(screen.queryByRole("button", { name: /平台 Token/ })).toBeNull();
  expect(screen.getByDisplayValue("https://github.com")).toBeTruthy();
});

const existingConnector: GitConnector = {
  id: "github-com", name: "GitHub", provider: "github", baseUrl: "https://github.com",
  apiBaseUrl: "https://api.github.com", enabled: true, revision: 1,
};

it("独立编辑器保存修订并更新目录缓存，关闭后将焦点还给触发按钮", async () => {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const saved = { ...existingConnector, name: "Company GitHub", revision: 2 };
  vi.mocked(saveGitConnector).mockResolvedValueOnce(saved);
  const user = userEvent.setup();
  render(<QueryClientProvider client={queryClient}>
    <GitConnectorEditor>{(openEditor) => <button onClick={(event) => openEditor(event.currentTarget, existingConnector)}>Open editor</button>}</GitConnectorEditor>
  </QueryClientProvider>);

  const trigger = screen.getByRole("button", { name: "Open editor" });
  await user.click(trigger);
  const name = screen.getByLabelText("名称");
  await user.clear(name);
  await user.type(name, saved.name);
  await user.click(screen.getByRole("button", { name: "保存 Git 链接器" }));

  await waitFor(() => expect(saveGitConnector).toHaveBeenCalledWith({
    connector: {
      id: existingConnector.id, name: saved.name, provider: existingConnector.provider,
      baseUrl: existingConnector.baseUrl, apiBaseUrl: existingConnector.apiBaseUrl,
      enabled: existingConnector.enabled,
    },
    expectedRevision: 1,
  }));
  await waitFor(() => expect(screen.queryByRole("dialog", { name: /编辑/ })).toBeNull());
  await waitFor(() => expect(document.activeElement).toBe(trigger));
  expect(queryClient.getQueryData(["admin", "git-connectors"])).toEqual([saved]);
  expect(listAdminGitConnectors).not.toHaveBeenCalled();
});

it("保存失败保留草稿并在关闭前要求确认", async () => {
  vi.mocked(saveGitConnector).mockRejectedValueOnce(new Error("conflict"));
  const user = userEvent.setup();
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
    <GitConnectorEditor>{(openEditor) => <button onClick={(event) => openEditor(event.currentTarget, existingConnector)}>Open editor</button>}</GitConnectorEditor>
  </QueryClientProvider>);

  await user.click(screen.getByRole("button", { name: "Open editor" }));
  const name = screen.getByLabelText("名称");
  await user.clear(name);
  await user.type(name, "Changed GitHub");
  await user.click(screen.getByRole("button", { name: "保存 Git 链接器" }));
  expect(await screen.findByRole("alert", { name: "" })).toBeTruthy();
  expect((name as HTMLInputElement).value).toBe("Changed GitHub");
  await user.click(screen.getByRole("button", { name: "关闭" }));
  expect(screen.getByRole("dialog", { name: "放弃未保存的修改？" })).toBeTruthy();
});

it("保存进行中禁止关闭编辑器", async () => {
  let finishSave!: (connector: GitConnector) => void;
  vi.mocked(saveGitConnector).mockImplementationOnce(() => new Promise((resolve) => { finishSave = resolve; }));
  const user = userEvent.setup();
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
    <GitConnectorEditor>{(openEditor) => <button onClick={(event) => openEditor(event.currentTarget, existingConnector)}>Open editor</button>}</GitConnectorEditor>
  </QueryClientProvider>);

  await user.click(screen.getByRole("button", { name: "Open editor" }));
  const name = screen.getByLabelText("名称");
  await user.clear(name);
  await user.type(name, "Changed GitHub");
  await user.click(screen.getByRole("button", { name: "保存 Git 链接器" }));
  const close = screen.getByRole("button", { name: "关闭" });
  await waitFor(() => expect((close as HTMLButtonElement).disabled).toBe(true));
  const pending = screen.getByRole("button", { name: "正在保存…" });
  expect(pending.getAttribute("aria-busy")).toBe("true");
  expect(pending.hasAttribute("disabled")).toBe(true);
  expect(pending.querySelector('svg[class*="animate-spin"]')).toBeTruthy();
  await user.keyboard("{Escape}");
  expect(screen.getByRole("dialog", { name: "编辑 Changed GitHub" })).toBeTruthy();
  finishSave({ ...existingConnector, name: "Changed GitHub", revision: 2 });
  await waitFor(() => expect(screen.queryByRole("dialog", { name: "编辑 Changed GitHub" })).toBeNull());
});

function renderScopedEditor(connector?: GitConnector, notify = { success: vi.fn(), error: vi.fn(), warning: vi.fn() }) {
  const client = createQueryClient({ notify, translate: () => (key, values) => translate("zh-CN", key, values) });
  client.setDefaultOptions({ queries: { retry: false }, mutations: { retry: false } });
  render(<QueryClientProvider client={client}><GitConnectorEditor workspaceId="workspace-a">{(open) => <button onClick={(event) => open(event.currentTarget, connector)}>配置</button>}</GitConnectorEditor></QueryClientProvider>);
  return client;
}

const visiblePolicy: WorkspaceConnectorDefinition = { id: "git-github-com", workspaceId: "workspace-a", name: "GitHub", category: "git", description: "github", custom: false, exposed: true, revision: 7, updatedBy: "admin", updatedAt: "" };

it("新 Connector 一次保存地址、平台启用与工作区可见性", async () => {
  const user = userEvent.setup();
  vi.mocked(saveGitConnector).mockImplementationOnce(async ({ connector }) => ({ ...connector, revision: 1 }));
  vi.mocked(saveWorkspaceConnectorDefinition).mockImplementationOnce(async ({ connector }) => ({ ...connector, revision: 1, updatedBy: "admin", updatedAt: "" }));
  renderScopedEditor();
  await user.click(screen.getByRole("button", { name: "配置" }));
  const visible = await screen.findByRole("switch", { name: "当前工作区可见" });
  expect(visible.getAttribute("aria-checked")).toBe("false");
  await user.click(visible);
  await user.click(screen.getByRole("combobox", { name: "平台启用（全局）" }));
  await user.click(screen.getByRole("option", { name: "启用" }));
  const url = screen.getByLabelText("实例地址");
  await user.clear(url);
  await user.type(url, "https://git.company.example");
  expect(saveGitConnector).not.toHaveBeenCalled();
  expect(saveWorkspaceConnectorDefinition).not.toHaveBeenCalled();
  await user.click(screen.getByRole("button", { name: "保存 Git 链接器" }));
  await waitFor(() => expect(saveWorkspaceConnectorDefinition).toHaveBeenCalledTimes(1));
  expect(saveGitConnector).toHaveBeenCalledWith(expect.objectContaining({ connector: expect.objectContaining({ baseUrl: "https://git.company.example", enabled: true }), expectedRevision: 0 }));
  expect(saveWorkspaceConnectorDefinition).toHaveBeenCalledWith(expect.objectContaining({ connector: expect.objectContaining({ workspaceId: "workspace-a", exposed: true }), expectedRevision: 0 }));
  await waitFor(() => expect(screen.queryByRole("dialog", { name: /添加/ })).toBeNull());
});

it("只修改工作区可见性不写全局 Connector", async () => {
  const user = userEvent.setup();
  vi.mocked(listWorkspaceConnectorDefinitions).mockResolvedValueOnce([visiblePolicy]);
  vi.mocked(saveWorkspaceConnectorDefinition).mockResolvedValueOnce({ ...visiblePolicy, exposed: false, revision: 8 });
  const client = renderScopedEditor(existingConnector);
  await user.click(screen.getByRole("button", { name: "配置" }));
  await user.click(await screen.findByRole("switch", { name: "当前工作区可见" }));
  await user.click(screen.getByRole("button", { name: "保存 Git 链接器" }));
  await waitFor(() => expect(saveWorkspaceConnectorDefinition).toHaveBeenCalledWith(expect.objectContaining({ expectedRevision: 7, connector: expect.objectContaining({ exposed: false }) })));
  expect(saveGitConnector).not.toHaveBeenCalled();
  expect(client.getQueryData(["governance", "workspace-a", "connectors"])).toEqual([{ ...visiblePolicy, exposed: false, revision: 8 }]);
  expect(client.getQueryData(["governance", "workspace-b", "connectors"])).toBeUndefined();
});

it("第二步失败保留可见性草稿，重试只写治理 CAS", async () => {
  const user = userEvent.setup();
  vi.mocked(listWorkspaceConnectorDefinitions).mockResolvedValueOnce([visiblePolicy]);
  vi.mocked(saveGitConnector).mockResolvedValueOnce({ ...existingConnector, name: "Company GitHub", revision: 2 });
  vi.mocked(saveWorkspaceConnectorDefinition).mockRejectedValueOnce(new Error("visibility conflict")).mockResolvedValueOnce({ ...visiblePolicy, exposed: false, revision: 8 });
  const notify = { success: vi.fn(), error: vi.fn(), warning: vi.fn() };
  renderScopedEditor(existingConnector, notify);
  await user.click(screen.getByRole("button", { name: "配置" }));
  await user.click(await screen.findByRole("switch", { name: "当前工作区可见" }));
  const name = screen.getByLabelText("名称");
  await user.clear(name);
  await user.type(name, "Company GitHub");
  await user.click(screen.getByRole("button", { name: "保存 Git 链接器" }));
  expect((await screen.findByRole("alert")).textContent).toContain("平台配置已保存");
  expect(notify.success).not.toHaveBeenCalled();
  expect(notify.error).not.toHaveBeenCalled();
  expect(screen.getByRole("switch", { name: "当前工作区可见" }).getAttribute("data-state")).toBe("unchecked");
  await user.click(screen.getByRole("button", { name: "保存 Git 链接器" }));
  await waitFor(() => expect(saveWorkspaceConnectorDefinition).toHaveBeenCalledTimes(2));
  expect(saveGitConnector).toHaveBeenCalledTimes(1);
  expect(saveWorkspaceConnectorDefinition).toHaveBeenNthCalledWith(2, expect.objectContaining({ expectedRevision: 7, connector: expect.objectContaining({ name: "Company GitHub", exposed: false }) }));
  await waitFor(() => expect(notify.success).toHaveBeenCalledExactlyOnceWith("配置已保存"));
  await waitFor(() => expect(screen.queryByRole("dialog", { name: /编辑/ })).toBeNull());
});


it("既有停用 Connector 缺少治理策略时，启用平台仍保留工作区隐藏", async () => {
  const user = userEvent.setup();
  vi.mocked(listWorkspaceConnectorDefinitions).mockResolvedValueOnce([]);
  vi.mocked(saveGitConnector).mockResolvedValueOnce({ ...existingConnector, enabled: true, revision: 2 });
  vi.mocked(saveWorkspaceConnectorDefinition).mockRejectedValueOnce(new Error("policy unavailable")).mockResolvedValueOnce({ ...visiblePolicy, exposed: false, revision: 1 });
  renderScopedEditor({ ...existingConnector, enabled: false });
  await user.click(screen.getByRole("button", { name: "配置" }));
  const visibility = await screen.findByRole("switch", { name: "当前工作区可见" });
  expect(visibility.getAttribute("data-state")).toBe("unchecked");
  await user.click(screen.getByRole("combobox", { name: "平台启用（全局）" }));
  await user.click(screen.getByRole("option", { name: "启用" }));
  await user.click(screen.getByRole("button", { name: "保存 Git 链接器" }));
  expect((await screen.findByRole("alert")).textContent).toContain("平台配置已保存");
  expect(saveWorkspaceConnectorDefinition).toHaveBeenNthCalledWith(1, expect.objectContaining({ expectedRevision: 0, connector: expect.objectContaining({ exposed: false }) }));
  expect(visibility.getAttribute("data-state")).toBe("unchecked");
  await user.click(screen.getByRole("button", { name: "保存 Git 链接器" }));
  await waitFor(() => expect(saveWorkspaceConnectorDefinition).toHaveBeenCalledTimes(2));
  expect(saveGitConnector).toHaveBeenCalledTimes(1);
  expect(saveWorkspaceConnectorDefinition).toHaveBeenNthCalledWith(2, expect.objectContaining({ expectedRevision: 0, connector: expect.objectContaining({ exposed: false }) }));
  await waitFor(() => expect(screen.queryByRole("dialog", { name: /编辑/ })).toBeNull());
});


it("工作区切换以 key 重建编辑器，不携带旧治理策略和抽屉", async () => {
  const user = userEvent.setup();
  const policyA = { ...visiblePolicy, workspaceId: "workspace-a", environmentName: "A_TOKEN", authorizationUrl: "https://a.example/auth" };
  const policyB = { ...visiblePolicy, workspaceId: "workspace-b", environmentName: "B_TOKEN", authorizationUrl: "https://b.example/auth" };
  vi.mocked(listWorkspaceConnectorDefinitions).mockImplementationOnce(async () => [policyA]).mockImplementationOnce(async () => [policyB]);
  vi.mocked(saveWorkspaceConnectorDefinition).mockResolvedValueOnce({ ...policyB, exposed: false, revision: 8 });
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const view = (workspaceId: string) => <QueryClientProvider client={client}><GitConnectorEditor key={workspaceId} workspaceId={workspaceId}>{(open) => <button onClick={(event) => open(event.currentTarget, existingConnector)}>配置</button>}</GitConnectorEditor></QueryClientProvider>;
  const rendered = render(view("workspace-a"));
  await user.click(screen.getByRole("button", { name: "配置" }));
  await screen.findByRole("switch", { name: "当前工作区可见" });
  await waitFor(() => expect(screen.getByRole("button", { name: "保存 Git 链接器" }).hasAttribute("disabled")).toBe(true));
  rendered.rerender(view("workspace-b"));
  expect(screen.queryByRole("dialog", { name: /编辑/ })).toBeNull();
  await user.click(screen.getByRole("button", { name: "配置" }));
  await user.click(await screen.findByRole("switch", { name: "当前工作区可见" }));
  await user.click(screen.getByRole("button", { name: "保存 Git 链接器" }));
  await waitFor(() => expect(saveWorkspaceConnectorDefinition).toHaveBeenCalledWith(expect.objectContaining({ expectedRevision: 7, connector: expect.objectContaining({ workspaceId: "workspace-b", environmentName: "B_TOKEN", authorizationUrl: "https://b.example/auth", exposed: false }) })));
  expect(saveGitConnector).not.toHaveBeenCalled();
  expect(client.getQueryData(["governance", "workspace-a", "connectors"])).toEqual([policyA]);
});

it("OAuth 配置读取真实回调地址，保存 Client ID 时保留未修改密钥", async () => {
  vi.mocked(saveGitOAuthConfig).mockResolvedValueOnce({ connectorId: "github-com", clientId: "new-client", secretConfigured: true, redirectUri: "https://console.example/api/v1/git-connectors/oauth/callback", revision: 5 });
  const user = userEvent.setup();
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><GitConnectorEditor>{open => <button onClick={e => open(e.currentTarget, existingConnector)}>Open</button>}</GitConnectorEditor></QueryClientProvider>);
  await user.click(screen.getByRole("button", { name: "Open" }));
  await waitFor(() => expect((screen.getByLabelText("Client ID") as HTMLInputElement).value).toBe("existing-client"));
  expect(screen.getByText("https://console.example/api/v1/git-connectors/oauth/callback")).toBeTruthy();
  expect((screen.getByLabelText("Client Secret") as HTMLInputElement).value).toBe("");
  await user.clear(screen.getByLabelText("Client ID")); await user.type(screen.getByLabelText("Client ID"), "new-client");
  await user.click(screen.getByRole("button", { name: "保存 Git 链接器" }));
  await waitFor(() => expect(saveGitOAuthConfig).toHaveBeenCalledWith({ connectorId: "github-com", clientId: "new-client", expectedRevision: 4 }));
  expect(getGitOAuthConfig).toHaveBeenCalledWith("github-com");
});

it("OAuth 保存失败保留草稿，重试不重复已成功的全局保存", async () => {
  const saved = { ...existingConnector, name: "Updated", revision: 2 };
  vi.mocked(saveGitConnector).mockResolvedValueOnce(saved);
  vi.mocked(saveGitOAuthConfig).mockRejectedValueOnce(new Error("conflict")).mockResolvedValueOnce({ connectorId: saved.id, clientId: "new-client", secretConfigured: true, redirectUri: "https://console.example/api/v1/git-connectors/oauth/callback", revision: 5 });
  const user = userEvent.setup();
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })}><GitConnectorEditor>{open => <button onClick={e => open(e.currentTarget, existingConnector)}>Open</button>}</GitConnectorEditor></QueryClientProvider>);
  await user.click(screen.getByRole("button", { name: "Open" }));
  await waitFor(() => expect((screen.getByLabelText("Client ID") as HTMLInputElement).value).toBe("existing-client"));
  await user.clear(screen.getByLabelText("名称")); await user.type(screen.getByLabelText("名称"), "Updated");
  await user.clear(screen.getByLabelText("Client ID")); await user.type(screen.getByLabelText("Client ID"), "new-client");
  await user.type(screen.getByLabelText("Client Secret"), "new-secret");
  await user.click(screen.getByRole("button", { name: "保存 Git 链接器" }));
  await screen.findByRole("alert");
  expect((screen.getByLabelText("Client Secret") as HTMLInputElement).value).toBe("new-secret");
  await user.click(screen.getByRole("button", { name: "保存 Git 链接器" }));
  await waitFor(() => expect(saveGitOAuthConfig).toHaveBeenCalledTimes(2));
  expect(saveGitConnector).toHaveBeenCalledTimes(1);
  expect(saveGitOAuthConfig).toHaveBeenLastCalledWith({ connectorId: saved.id, clientId: "new-client", clientSecret: "new-secret", expectedRevision: 4 });
});

it("新连接器先保存定义，再以初始版本保存 OAuth 应用", async () => {
  vi.mocked(getGitOAuthConfig).mockImplementationOnce(async connectorId => ({ connectorId, clientId: "", secretConfigured: false, redirectUri: "https://console.example/callback", revision: 0 }));
  vi.mocked(saveGitConnector).mockImplementationOnce(async ({ connector }) => ({ ...connector, revision: 1 }));
  vi.mocked(saveGitOAuthConfig).mockImplementationOnce(async input => ({ connectorId: input.connectorId, clientId: input.clientId, secretConfigured: true, redirectUri: "https://console.example/callback", revision: 1 }));
  const user = userEvent.setup();
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><GitConnectorEditor>{open => <button onClick={e => open(e.currentTarget)}>Open</button>}</GitConnectorEditor></QueryClientProvider>);
  await user.click(screen.getByRole("button", { name: "Open" }));
  await waitFor(() => expect(screen.getByLabelText("Client ID").hasAttribute("disabled")).toBe(false));
  await user.type(screen.getByLabelText("Client ID"), "client");
  expect(screen.getByRole("button", { name: "保存 Git 链接器" }).hasAttribute("disabled")).toBe(true);
  await user.type(screen.getByLabelText("Client Secret"), "secret");
  await user.click(screen.getByRole("button", { name: "保存 Git 链接器" }));
  await waitFor(() => expect(saveGitOAuthConfig).toHaveBeenCalledWith(expect.objectContaining({ clientId: "client", clientSecret: "secret", expectedRevision: 0 })));
  expect(vi.mocked(saveGitConnector).mock.invocationCallOrder[0]).toBeLessThan(vi.mocked(saveGitOAuthConfig).mock.invocationCallOrder[0]!);
});
