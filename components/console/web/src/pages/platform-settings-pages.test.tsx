// @vitest-environment jsdom

import { QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ApiClientError } from "../api/errors";
import { connectorEventsAdminGet, connectorEventsAdminSave, connectorEventsService, connectorEventsServiceSave } from "../api/generated/connector-events/connector-events";
import { getTrackerOAuthConfig, listAdminTrackerConnectors, saveTrackerOAuthConfig } from "../api/tracker-connectors";
import { translate } from "../lib/i18n";
import { createQueryClient } from "../lib/query-feedback";
import { PlatformSettingsSectionPage } from "./platform-settings-pages";

vi.mock("../api/generated/connector-events/connector-events", () => ({ connectorEventsAdminGet: vi.fn(), connectorEventsAdminSave: vi.fn(), connectorEventsService: vi.fn(), connectorEventsServiceSave: vi.fn(), connectorEventsConnectors: vi.fn().mockResolvedValue({ code: "ok", info: "", data: { connectors: [] } }) }));

vi.mock("../lib/http-api", async (importOriginal) => ({
  ...await importOriginal<typeof import("../lib/http-api")>(),
  listAdminGitConnectors: vi.fn().mockResolvedValue([]),
  getLLMGateways: vi.fn().mockResolvedValue([]),
  listWorkspaceConnectorDefinitions: vi.fn().mockResolvedValue([]),
}));
vi.mock("../api/tracker-connectors", () => ({
  listAdminTrackerConnectors: vi.fn(),
  getTrackerOAuthConfig: vi.fn(),
  saveTrackerOAuthConfig: vi.fn(),
}));

const jira = { id: "jira", name: "Jira", provider: "jira", baseUrl: "https://acme.atlassian.net", apiBaseUrl: "https://api.atlassian.com", enabled: true, revision: 2 };
const initialConfig = { connectorId: "jira", clientId: "existing-client", secretConfigured: true, revision: 4 };

beforeEach(() => {
  vi.mocked(listAdminTrackerConnectors).mockResolvedValue([jira]);
  vi.mocked(getTrackerOAuthConfig).mockResolvedValue(initialConfig);
});

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
  vi.mocked(getTrackerOAuthConfig).mockReset();
  vi.mocked(saveTrackerOAuthConfig).mockReset();
});

async function openOAuthConfiguration(user: ReturnType<typeof userEvent.setup>) {
  const notify = { success: vi.fn(), error: vi.fn(), warning: vi.fn() };
  const client = createQueryClient({ notify, translate: () => (key, values) => translate("zh-CN", key, values) });
  client.setDefaultOptions({ queries: { retry: false }, mutations: { retry: false } });
  render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/workspace-a/settings?section=platform-connectors"]}>
    <PlatformSettingsSectionPage section="connectors" workspaceId="workspace-a" identity={{ userId: "admin", displayName: "Admin", isAdmin: true, isSystemAdmin: true }} organizations={[]} />
  </MemoryRouter></QueryClientProvider>);
  const card = await screen.findByRole("listitem", { name: "Jira" });
  await user.click(within(card).getByRole("button", { name: "配置 Jira 的 OAuth App" }));
  const dialog = await screen.findByRole("dialog", { name: "Jira OAuth App：Jira" });
  const clientId = await within(dialog).findByLabelText<HTMLInputElement>("Client ID");
  const secret = within(dialog).getByLabelText<HTMLInputElement>("Client Secret");
  return { client, notify, dialog, clientId, secret };
}

it("真实平台目录中的 OAuth 弹窗在等待时阻止重复提交，成功后仅发统一通知", async () => {
  const user = userEvent.setup();
  let resolveSave!: (value: Awaited<ReturnType<typeof saveTrackerOAuthConfig>>) => void;
  vi.mocked(saveTrackerOAuthConfig).mockImplementationOnce(() => new Promise((resolve) => { resolveSave = resolve; }));
  const { client, notify, dialog, clientId, secret } = await openOAuthConfiguration(user);
  expect(clientId.value).toBe("existing-client");
  expect(secret.value).toBe("");
  await user.type(secret, "rotated-secret");
  await user.click(within(dialog).getByRole("button", { name: "保存配置" }));
  const pending = within(dialog).getByRole("button", { name: "正在保存…" });
  expect(pending.hasAttribute("disabled")).toBe(true);
  expect(pending.getAttribute("aria-busy")).toBe("true");
  expect(pending.querySelector('svg[class*="animate-spin"]')).toBeTruthy();
  expect(within(dialog).getByRole("button", { name: "取消" }).hasAttribute("disabled")).toBe(true);
  await user.click(pending);
  expect(saveTrackerOAuthConfig).toHaveBeenCalledExactlyOnceWith({ connectorId: "jira", clientId: "existing-client", clientSecret: "rotated-secret", expectedRevision: 4 });
  expect(notify.success).not.toHaveBeenCalled();
  await act(async () => resolveSave({ ...initialConfig, revision: 5 }));
  await waitFor(() => expect(notify.success).toHaveBeenCalledExactlyOnceWith("配置已保存"));
  expect(notify.error).not.toHaveBeenCalled();
  expect(secret.value).toBe("");
  expect(client.getQueryData(["admin", "tracker-oauth-config", "jira"])).toEqual({ ...initialConfig, revision: 5 });
  expect(within(dialog).queryByText("配置已保存")).toBeNull();
  expect(document.body.textContent).not.toContain("rotated-secret");
});

it("OAuth 保存失败保留输入，原位报错并允许以相同 CAS 重试", async () => {
  const user = userEvent.setup();
  vi.mocked(saveTrackerOAuthConfig)
    .mockRejectedValueOnce(new ApiClientError(503, "tracker_connector.unavailable", "unavailable", undefined))
    .mockResolvedValueOnce({ ...initialConfig, clientId: "updated-client", revision: 5 });
  const { notify, dialog, clientId, secret } = await openOAuthConfiguration(user);
  await user.clear(clientId);
  await user.type(clientId, "updated-client");
  await user.type(secret, "kept-secret");
  await user.click(within(dialog).getByRole("button", { name: "保存配置" }));
  expect(await within(dialog).findByRole("alert")).toBeTruthy();
  expect(clientId.value).toBe("updated-client");
  expect(secret.value).toBe("kept-secret");
  expect(notify.success).not.toHaveBeenCalled();
  expect(notify.error).not.toHaveBeenCalled();
  await user.click(within(dialog).getByRole("button", { name: "保存配置" }));
  await waitFor(() => expect(notify.success).toHaveBeenCalledExactlyOnceWith("配置已保存"));
  expect(saveTrackerOAuthConfig).toHaveBeenCalledTimes(2);
  expect(saveTrackerOAuthConfig).toHaveBeenNthCalledWith(2, { connectorId: "jira", clientId: "updated-client", clientSecret: "kept-secret", expectedRevision: 4 });
  expect(within(dialog).queryByRole("alert")).toBeNull();
  expect(secret.value).toBe("");
});

it("OAuth 配置缺失按 revision 0 创建，冲突后重新加载 CAS 且保留 secret", async () => {
  const user = userEvent.setup();
  vi.mocked(getTrackerOAuthConfig)
    .mockRejectedValueOnce(new ApiClientError(404, "tracker_connector.not_found", "not found", undefined))
    .mockResolvedValueOnce({ ...initialConfig, revision: 6 });
  vi.mocked(saveTrackerOAuthConfig)
    .mockRejectedValueOnce(new ApiClientError(409, "tracker_connector.revision_conflict", "conflict", undefined))
    .mockResolvedValueOnce({ ...initialConfig, revision: 7 });
  const { notify, dialog, clientId, secret } = await openOAuthConfiguration(user);
  await user.type(clientId, "new-client");
  await user.type(secret, "kept-secret");
  await user.click(within(dialog).getByRole("button", { name: "保存配置" }));
  expect((await within(dialog).findByRole("alert")).textContent).toContain("配置已在其他页面更新");
  expect(saveTrackerOAuthConfig).toHaveBeenNthCalledWith(1, { connectorId: "jira", clientId: "new-client", clientSecret: "kept-secret", expectedRevision: 0 });
  expect(notify.success).not.toHaveBeenCalled();
  await user.click(within(dialog).getByRole("button", { name: "重试" }));
  await waitFor(() => expect(clientId.value).toBe("existing-client"));
  expect(secret.value).toBe("kept-secret");
  await user.click(within(dialog).getByRole("button", { name: "保存配置" }));
  await waitFor(() => expect(notify.success).toHaveBeenCalledExactlyOnceWith("配置已保存"));
  expect(saveTrackerOAuthConfig).toHaveBeenNthCalledWith(2, { connectorId: "jira", clientId: "existing-client", clientSecret: "kept-secret", expectedRevision: 6 });
});


it("平台连接器目录以 revision 保存全局 Webhook，并展示部署服务", async () => {
  const data = { connectorId: "jira", provider: "jira", supported: true, connectorEnabled: true, enabled: false, ready: false, revision: 3, path: "/hooks/connectors/jira", webhookUrl: "https://example.test/hooks/connectors/jira", secret: "webhook-secret" };
  vi.mocked(connectorEventsAdminGet).mockResolvedValue({ code: "ok", info: "", data });
  vi.mocked(connectorEventsAdminSave).mockResolvedValue({ code: "ok", info: "", data: { ...data, enabled: true, revision: 4 } });
  vi.mocked(connectorEventsService).mockResolvedValue({ code: "ok", info: "", data: { listenAddress: ":8081", consolePublicBaseUrl: "https://console.test", publicBaseUrl: "https://example.test", revision: 1 } });
  const user = userEvent.setup();
  const client = createQueryClient({ notify: { success: vi.fn(), error: vi.fn(), warning: vi.fn() }, translate: () => (key, values) => translate("zh-CN", key, values) });
  render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/ws/settings?section=platform-connectors"]}><PlatformSettingsSectionPage section="connectors" workspaceId="ws" identity={{ userId: "admin", displayName: "Admin", isAdmin: true, isSystemAdmin: true }} organizations={[]} /></MemoryRouter></QueryClientProvider>);
  const card = await screen.findByRole("listitem", { name: "Jira" });
  await user.click(within(card).getByRole("button", { name: "Jira · Webhook 配置" }));
  const dialog = await screen.findByRole("dialog", { name: "Jira · Webhook 配置" });
  expect(await within(dialog).findByDisplayValue(data.webhookUrl)).toBeTruthy();
  expect((within(dialog).getByLabelText("签名密钥") as HTMLInputElement).type).toBe("password");
  await user.click(within(dialog).getByRole("switch", { name: "启用 Jira Webhook" }));
  await user.click(within(dialog).getByRole("button", { name: "保存设置" }));
  await waitFor(() => expect(connectorEventsAdminSave).toHaveBeenCalledWith({ connectorId: "jira", enabled: true, expectedRevision: 3 }));
  expect(await within(dialog).findByText("等待验证")).toBeTruthy();
  await user.click(within(dialog).getByRole("button", { name: "关闭" }));
  await user.click(screen.getByRole("button", { name: "平台公网地址" }));
  expect(await screen.findByText(":8081")).toBeTruthy();
});


it("刷新失败隐藏旧验证状态、保留草稿并允许重试", async () => {
  const data = { connectorId: "jira", provider: "jira", supported: true, connectorEnabled: true, enabled: true, ready: true, revision: 3, path: "/hooks/connectors/jira", webhookUrl: "https://example.test/hooks/connectors/jira", secret: "test-secret" };
  vi.mocked(connectorEventsAdminGet).mockResolvedValueOnce({ code: "ok", info: "", data }).mockRejectedValueOnce(new ApiClientError(503, "unavailable", "unavailable", undefined)).mockResolvedValueOnce({ code: "ok", info: "", data });
  const user = userEvent.setup();
  const client = createQueryClient({ notify: { success: vi.fn(), error: vi.fn(), warning: vi.fn() }, translate: () => (key, values) => translate("zh-CN", key, values) });
  render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/ws/settings?section=platform-connectors"]}><PlatformSettingsSectionPage section="connectors" workspaceId="ws" identity={{ userId: "admin", displayName: "Admin", isAdmin: true, isSystemAdmin: true }} organizations={[]} /></MemoryRouter></QueryClientProvider>);
  const card = await screen.findByRole("listitem", { name: "Jira" });
  await user.click(within(card).getByRole("button", { name: "Jira · Webhook 配置" }));
  const dialog = await screen.findByRole("dialog", { name: "Jira · Webhook 配置" });
  expect(await within(dialog).findByText("已验证")).toBeTruthy();
  const toggle = within(dialog).getByRole("switch", { name: "启用 Jira Webhook" });
  await user.click(toggle);
  await user.click(within(dialog).getByRole("button", { name: "刷新状态" }));
  expect(await within(dialog).findByRole("alert")).toBeTruthy();
  expect(within(dialog).queryByText("已验证")).toBeNull();
  expect(toggle.getAttribute("aria-checked")).toBe("false");
  await user.click(within(dialog).getByRole("button", { name: "刷新状态" }));
  expect(await within(dialog).findByText("已验证")).toBeTruthy();
  expect(toggle.getAttribute("aria-checked")).toBe("false");
});


it.each([[409, "配置已被其他管理员修改，请刷新后重试。"], [403, "保存失败，请刷新配置后重试。"], [500, "保存失败，请刷新配置后重试。"]])("Webhook 保存失败 %i 显示对应提示", async (status, message) => {
  const data = { connectorId: "jira", provider: "jira", supported: true, connectorEnabled: true, enabled: false, ready: false, revision: 3, path: "/hooks/connectors/jira", webhookUrl: "https://example.test/hooks/connectors/jira" };
  vi.mocked(connectorEventsAdminGet).mockResolvedValue({ code: "ok", info: "", data });
  vi.mocked(connectorEventsAdminSave).mockRejectedValueOnce(new ApiClientError(status, "connector-events.failed", "failed", undefined));
  const user = userEvent.setup();
  const client = createQueryClient({ notify: { success: vi.fn(), error: vi.fn(), warning: vi.fn() }, translate: () => (key, values) => translate("zh-CN", key, values) });
  render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/ws/settings?section=platform-connectors"]}><PlatformSettingsSectionPage section="connectors" workspaceId="ws" identity={{ userId: "admin", displayName: "Admin", isAdmin: true, isSystemAdmin: true }} organizations={[]} /></MemoryRouter></QueryClientProvider>);
  const card = await screen.findByRole("listitem", { name: "Jira" });
  await user.click(within(card).getByRole("button", { name: "Jira · Webhook 配置" }));
  const dialog = await screen.findByRole("dialog", { name: "Jira · Webhook 配置" });
  await within(dialog).findByDisplayValue(data.webhookUrl);
  await user.click(within(dialog).getByRole("switch", { name: "启用 Jira Webhook" }));
  await user.click(within(dialog).getByRole("button", { name: "保存设置" }));
  expect((await within(dialog).findByRole("alert")).textContent).toContain(message);
});


it.each([400, 409, 503])("平台服务保存失败 %i 后刷新版本并保留地址草稿", async status => {
  const original = { listenAddress: ":8081", consolePublicBaseUrl: "https://console.test", publicBaseUrl: "https://example.test", revision: 1 };
  vi.mocked(connectorEventsService).mockResolvedValueOnce({ code: "ok", info: "", data: original }).mockResolvedValueOnce({ code: "ok", info: "", data: { ...original, revision: 2 } });
  vi.mocked(connectorEventsServiceSave).mockRejectedValueOnce(new ApiClientError(status, "failed", "failed", undefined)).mockResolvedValueOnce({ code: "ok", info: "", data: { ...original, publicBaseUrl: "https://new.test", consolePublicBaseUrl: "https://new-console.test", revision: 3 } });
  const user = userEvent.setup();
  const client = createQueryClient({ notify: { success: vi.fn(), error: vi.fn(), warning: vi.fn() }, translate: () => (key, values) => translate("zh-CN", key, values) });
  render(<QueryClientProvider client={client}><MemoryRouter><PlatformSettingsSectionPage section="connectors" workspaceId="ws" identity={{ userId: "admin", displayName: "Admin", isAdmin: true, isSystemAdmin: true }} organizations={[]} /></MemoryRouter></QueryClientProvider>);
  await user.click(await screen.findByRole("button", { name: "平台公网地址" }));
  const dialog = await screen.findByRole("dialog", { name: "平台公网地址" });
  const input = await within(dialog).findByLabelText<HTMLInputElement>("Webhook 公网地址");
  await user.clear(input); await user.type(input, "https://new.test");
  const consoleInput = within(dialog).getByLabelText<HTMLInputElement>("管理平台公网地址");
  await user.clear(consoleInput); await user.type(consoleInput, "https://new-console.test");
  await user.click(within(dialog).getByRole("button", { name: "保存设置" }));
  await within(dialog).findByRole("alert");
  expect(connectorEventsServiceSave).toHaveBeenCalledWith({ publicBaseUrl: "https://new.test", consolePublicBaseUrl: "https://new-console.test", expectedRevision: 1 });
  expect(input.value).toBe("https://new.test");
  expect(consoleInput.value).toBe("https://new-console.test");
  expect(within(dialog).getByRole("button", { name: "保存设置" }).hasAttribute("disabled")).toBe(true);
  await user.click(within(dialog).getByRole("button", { name: "重试" }));
  await waitFor(() => expect(within(dialog).queryByRole("alert")).toBeNull());
  expect(input.value).toBe("https://new.test");
  expect(consoleInput.value).toBe("https://new-console.test");
  await user.click(within(dialog).getByRole("button", { name: "保存设置" }));
  await waitFor(() => expect(connectorEventsServiceSave).toHaveBeenLastCalledWith({ publicBaseUrl: "https://new.test", consolePublicBaseUrl: "https://new-console.test", expectedRevision: 2 }));
});


it("后台刷新不会把地址草稿的 CAS 版本推进到其他管理员的版本", async () => {
  const original = { listenAddress: ":8081", consolePublicBaseUrl: "https://console.test", publicBaseUrl: "https://example.test", revision: 1 };
  vi.mocked(connectorEventsService).mockResolvedValueOnce({ code: "ok", info: "", data: original }).mockResolvedValueOnce({ code: "ok", info: "", data: { ...original, publicBaseUrl: "https://other.test", consolePublicBaseUrl: "https://other-console.test", revision: 2 } });
  vi.mocked(connectorEventsServiceSave).mockRejectedValueOnce(new ApiClientError(409, "failed", "failed", undefined));
  const user = userEvent.setup();
  const client = createQueryClient({ notify: { success: vi.fn(), error: vi.fn(), warning: vi.fn() }, translate: () => (key, values) => translate("zh-CN", key, values) });
  render(<QueryClientProvider client={client}><MemoryRouter><PlatformSettingsSectionPage section="connectors" workspaceId="ws" identity={{ userId: "admin", displayName: "Admin", isAdmin: true, isSystemAdmin: true }} organizations={[]} /></MemoryRouter></QueryClientProvider>);
  await user.click(await screen.findByRole("button", { name: "平台公网地址" }));
  const dialog = await screen.findByRole("dialog", { name: "平台公网地址" });
  const input = await within(dialog).findByLabelText<HTMLInputElement>("Webhook 公网地址");
  await user.clear(input); await user.type(input, "https://new.test");
  const consoleInput = within(dialog).getByLabelText<HTMLInputElement>("管理平台公网地址");
  await user.clear(consoleInput); await user.type(consoleInput, "https://new-console.test");
  await act(async () => { await client.refetchQueries({ queryKey: ["connector-events", "service"] }); });
  expect(input.value).toBe("https://new.test");
  expect(consoleInput.value).toBe("https://new-console.test");
  await user.click(within(dialog).getByRole("button", { name: "保存设置" }));
  await within(dialog).findByRole("alert");
  expect(connectorEventsServiceSave).toHaveBeenCalledWith({ publicBaseUrl: "https://new.test", consolePublicBaseUrl: "https://new-console.test", expectedRevision: 1 });
});


it("平台服务保存期间弹窗不能关闭，完成后显示保存结果", async () => {
  const data = { listenAddress: ":8081", consolePublicBaseUrl: "https://console.test", publicBaseUrl: "https://example.test", revision: 1 };
  vi.mocked(connectorEventsService).mockResolvedValue({ code: "ok", info: "", data });
  let finish!: (value: Awaited<ReturnType<typeof connectorEventsServiceSave>>) => void;
  vi.mocked(connectorEventsServiceSave).mockImplementationOnce(() => new Promise(resolve => { finish = resolve; }));
  const user = userEvent.setup();
  const notify = { success: vi.fn(), error: vi.fn(), warning: vi.fn() };
  const client = createQueryClient({ notify, translate: () => (key, values) => translate("zh-CN", key, values) });
  render(<QueryClientProvider client={client}><MemoryRouter><PlatformSettingsSectionPage section="connectors" workspaceId="ws" identity={{ userId: "admin", displayName: "Admin", isAdmin: true, isSystemAdmin: true }} organizations={[]} /></MemoryRouter></QueryClientProvider>);
  await user.click(await screen.findByRole("button", { name: "平台公网地址" }));
  const dialog = await screen.findByRole("dialog", { name: "平台公网地址" });
  const input = await within(dialog).findByLabelText("Webhook 公网地址");
  await user.clear(input); await user.type(input, "https://new.test");
  const consoleInput = within(dialog).getByLabelText<HTMLInputElement>("管理平台公网地址");
  await user.clear(consoleInput); await user.type(consoleInput, "https://new-console.test");
  await user.click(within(dialog).getByRole("button", { name: "保存设置" }));
  const pending = within(dialog).getByRole("button", { name: "正在保存…" });
  expect(pending.getAttribute("aria-busy")).toBe("true");
  const close = within(dialog).getByRole("button", { name: "关闭平台公网地址" });
  expect(close.hasAttribute("disabled")).toBe(true);
  await user.keyboard("{Escape}");
  expect(screen.getByRole("dialog", { name: "平台公网地址" })).toBeTruthy();
  await act(async () => finish({ code: "ok", info: "", data: { ...data, publicBaseUrl: "https://new.test", revision: 2 } }));
  await waitFor(() => expect(notify.success).toHaveBeenCalledWith("配置已保存"));
  expect(close.hasAttribute("disabled")).toBe(false);
});
