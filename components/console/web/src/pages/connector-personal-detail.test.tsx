// @vitest-environment jsdom

import { QueryClientProvider } from "@tanstack/react-query";
import { createQueryClient } from "../lib/query-feedback";
import { translate } from "../lib/i18n";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, expect, it, vi } from "vitest";
import { beginCustomConnectorAuthorization, beginEnterpriseContentGrant, beginGitAuthorization, deleteUserGitCredential, revokeCustomConnectorAuthorization } from "../lib/http-api";
import { ConnectorDraftProvider } from "./connector-drafts";
import { ConnectorOAuthProvider } from "./connector-oauth";
import { PersonalConnectorDetail } from "./connector-personal-detail";
import { connectorKeys, type OrdinaryConnector } from "./connector-types";

vi.mock("../lib/http-api", () => ({
  beginGitAuthorization: vi.fn(), deleteUserGitCredential: vi.fn(),
  beginCustomConnectorAuthorization: vi.fn(), revokeCustomConnectorAuthorization: vi.fn(),
  beginEnterpriseContentGrant: vi.fn(), revokeEnterpriseConnection: vi.fn(),
}));

const git = (id: string, revision = 2, configured = true): OrdinaryConnector => ({ kind: "git", id: `git:${id}`, name: id, description: "", status: configured ? "connected" : "reauthorize", site: { id, name: id, provider: "github", baseUrl: "https://github.com", apiBaseUrl: "https://api.github.com", enabled: true, revision: 1 }, credential: { connectorId: id, configured, needsReauthorization: !configured, revision } });
const model = (id: string, revision = 0): OrdinaryConnector => ({ kind: "model", id: `model:${id}`, name: id, description: "", status: "disconnected", gatewayId: id, models: ["coding"], credential: { gatewayId: id, configured: false, revision } });
const custom = (expiresAt: string): OrdinaryConnector => ({ kind: "custom", id: "custom:ss0", name: "SSO", description: "", status: "reauthorize", definition: { id: "ss0", workspaceId: "ws", name: "SSO", description: "", environmentName: "SSO_TOKEN", authorizationUrl: "https://auth.example", tokenUrl: "https://auth.example/token", clientId: "c", scopes: [], exposed: true, secretConfigured: true, callbackUrl: "", revision: 1, updatedBy: "admin", updatedAt: "" }, authorization: { connectorId: "ss0", workspaceId: "ws", name: "SSO", environmentName: "SSO_TOKEN", configured: true, grantedScopes: [], expiresAt, revision: 4 } });

function mount(entry: OrdinaryConnector, onAuthorizationUpdated?: () => void) {
  const notify = { success: vi.fn(), error: vi.fn(), warning: vi.fn() };
  const client = createQueryClient({ notify, translate: () => (key, values) => translate("zh-CN", key, values) });
  client.setDefaultOptions({ queries: { retry: false }, mutations: { retry: false } });
  const view = (selected: OrdinaryConnector) => <QueryClientProvider client={client}><MemoryRouter><ConnectorDraftProvider scope="user:ws"><ConnectorOAuthProvider><PersonalConnectorDetail entry={selected} workspaceId="ws" userId="user" workspaceName="Workspace" organizationId="org" onAuthorizationUpdated={onAuthorizationUpdated} /></ConnectorOAuthProvider></ConnectorDraftProvider></MemoryRouter></QueryClientProvider>;
  const result = render(view(entry));
  return { client, notify, unmount: result.unmount, switchTo: (selected: OrdinaryConnector) => result.rerender(view(selected)) };
}

afterEach(() => { cleanup(); vi.clearAllMocks(); vi.restoreAllMocks(); });

it.each(["github", "gitlab"])("starts %s OAuth with a connector-specific return and fallback", async id => {
  const user = userEvent.setup();
  vi.spyOn(window, "open").mockReturnValue(null);
  vi.mocked(beginGitAuthorization).mockResolvedValue({ authorizationUrl: "https://git.example/oauth", expiresAt: "2099-01-01" });
  const { client } = mount(git(id));
  const invalidate = vi.spyOn(client, "invalidateQueries");
  expect(screen.queryByLabelText("访问令牌")).toBeNull();
  await user.click(screen.getByRole("button", { name: "重新授权" }));
  await waitFor(() => expect(beginGitAuthorization).toHaveBeenCalledWith({ connectorId: id, returnTo: `/w/ws/connectors?connector=git%3A${id}&authorizationReturn=1` }));
  expect((await screen.findByRole("link", { name: /授权窗口未打开/ })).getAttribute("href")).toBe("https://git.example/oauth");
  await user.click(screen.getByRole("button", { name: "刷新服务端状态" }));
  expect(invalidate).toHaveBeenCalledWith({ queryKey: connectorKeys.git("user") });
  expect(invalidate).toHaveBeenCalledWith({ queryKey: ["git-repositories"] });
});

it("shows personal model status without issuing, replacing or revoking keys", () => {
  const { switchTo } = mount(model("a"));
  expect(screen.getByText("尚未分配")).toBeTruthy();
  const connected = model("b", 3);
  if (connected.kind !== "model") throw new Error("expected model");
  switchTo({ ...connected, status: "connected", credential: { gatewayId: "b", configured: true, revision: 3 } });
  expect(screen.getByText("已就绪")).toBeTruthy();
  switchTo({ ...connected, status: "connected", credential: { gatewayId: "b", source: "workspace", configured: true, revision: 2 } });
  expect(screen.getByText("使用工作区共享凭据")).toBeTruthy();
  expect(screen.getByText("个人模型凭据尚未分配，当前自动使用本工作区的共享凭据。")).toBeTruthy();
  expect(screen.queryByLabelText("API Key")).toBeNull();
  for (const name of ["保存凭据", "更新凭据", "撤销连接"]) expect(screen.queryByRole("button", { name })).toBeNull();
});

it("can revoke a stale Git credential even when configured is false", async () => {
  const user = userEvent.setup();
  vi.mocked(deleteUserGitCredential).mockResolvedValue({ connectorId: "github", configured: false, revision: 3 });
  mount(git("github", 2, false));
  expect(screen.getByText("需重新授权")).toBeTruthy();
  expect(screen.getByRole("button", { name: "重新授权" }).getAttribute("data-variant")).toBe("default");
  expect(screen.getByRole("button", { name: "撤销连接" }).getAttribute("data-variant")).toBe("destructive-ghost");
  await user.click(screen.getByRole("button", { name: "撤销连接" }));
  await user.click(within(screen.getByRole("dialog", { name: "确认撤销连接" })).getByRole("button", { name: "撤销连接" }));
  await waitFor(() => expect(deleteUserGitCredential).toHaveBeenCalledWith({ connectorId: "github", expectedRevision: 2 }));
});

it("shows expired custom OAuth and can revoke its revision", async () => {
  const user = userEvent.setup();
  vi.mocked(revokeCustomConnectorAuthorization).mockResolvedValue({ connectorId: "ss0", workspaceId: "ws", name: "SSO", environmentName: "SSO_TOKEN", configured: false, grantedScopes: [], revision: 5 });
  mount(custom("2020-01-01T00:00:00Z"));
  expect(screen.getByText("授权已过期")).toBeTruthy();
  expect(screen.getByText("这是向任务注入凭据时使用的变量名，不代表逻辑环境。")).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "撤销连接" }));
  await user.click(within(screen.getByRole("dialog", { name: "确认撤销连接" })).getByRole("button", { name: "撤销连接" }));
  await waitFor(() => expect(revokeCustomConnectorAuthorization).toHaveBeenCalledWith("ws", "ss0", 4));
});

it("starts real enterprise and custom OAuth with a per-entry return target", async () => {
  const user = userEvent.setup();
  vi.spyOn(window, "open").mockReturnValue(null);
  vi.mocked(beginEnterpriseContentGrant).mockResolvedValue({ url: "https://auth.example/enterprise", expiresAt: "2099-01-01" });
  vi.mocked(beginCustomConnectorAuthorization).mockResolvedValue({ url: "https://auth.example/custom", expiresAt: "2099-01-01" });
  const enterprise: OrdinaryConnector = { kind: "enterprise", id: "enterprise:lark", name: "Lark", description: "", status: "disconnected", provider: { id: "lark", name: "Lark", enabled: true, active: true } };
  const { switchTo } = mount(enterprise);
  expect(screen.getByText(/Automation 会使用执行者本人的可用连接，无需在流程中选择账号/)).toBeTruthy();
  expect(screen.getByRole("button", { name: "前往授权" }).getAttribute("data-variant")).toBe("default");
  await user.click(screen.getByRole("button", { name: "前往授权" }));
  await waitFor(() => expect(beginEnterpriseContentGrant).toHaveBeenCalledWith({ organizationId: "org", provider: "lark", workspaceId: "ws", returnTo: "/w/ws/connectors?connector=enterprise%3Alark&authorizationReturn=1" }));
  switchTo(custom("2099-01-01"));
  expect(screen.getByRole("button", { name: "重新授权" }).getAttribute("data-variant")).toBe("default");
  await user.click(screen.getByRole("button", { name: "重新授权" }));
  await waitFor(() => expect(beginCustomConnectorAuthorization).toHaveBeenCalledWith({ workspaceId: "ws", connectorId: "ss0", returnTo: "/w/ws/connectors?connector=custom%3Ass0&authorizationReturn=1" }));
});

it.each(["lark", "feishu"] as const)("explains missing application permissions when %s authorization cannot start", async (provider) => {
  const user = userEvent.setup();
  vi.spyOn(window, "open").mockReturnValue(null);
  vi.mocked(beginEnterpriseContentGrant).mockRejectedValueOnce({ status: 422, code: "enterprise_connector.application_scope_missing", info: "private-provider-details" });
  const entry: OrdinaryConnector = { kind: "enterprise", id: `enterprise:${provider}`, name: provider, description: "", status: "disconnected", provider: { id: provider, name: provider, enabled: true, active: true } };
  mount(entry);
  expect(screen.getByText(/自动沿用.*用户权限/)).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "前往授权" }));
  const alert = await screen.findByRole("alert");
  expect(alert.textContent).toContain("application:application:self_manage");
  expect(alert.textContent).toContain("请联系管理员");
  expect(alert.textContent).toContain("飞书或 Lark 开放平台");
  expect(alert.textContent).not.toContain("private-provider-details");
  expect(screen.queryByRole("textbox", { name: /权限范围/ })).toBeNull();
});

it("does not expose unexpected authorization error details", async () => {
  const user = userEvent.setup();
  vi.spyOn(window, "open").mockReturnValue(null);
  vi.mocked(beginEnterpriseContentGrant).mockRejectedValueOnce({ status: 422, code: "enterprise_connector.scope_missing", info: "private-provider-details" });
  mount({ kind: "enterprise", id: "enterprise:lark", name: "Lark", description: "", status: "disconnected", provider: { id: "lark", name: "Lark", enabled: true, active: true } });
  await user.click(screen.getByRole("button", { name: "前往授权" }));
  const alert = await screen.findByRole("alert");
  expect(alert.textContent).toBe("无法开始授权，请稍后重试。");
});

it("keeps personal Lark authorization separate from knowledge sync configuration", () => {
  const enterprise: OrdinaryConnector = { kind: "enterprise", id: "enterprise:lark", name: "Lark", description: "", status: "connected", provider: { id: "lark", name: "Lark", enabled: true, active: true }, connection: { id: "conn-1", organizationId: "org", provider: "lark", workspaceId: "ws", ownerUserId: "user", grantedScopes: [], status: "active", createdAt: "", updatedAt: "", revision: 2 } };
  mount(enterprise);
  expect(screen.queryByRole("button", { name: "添加同步根目录" })).toBeNull();
  expect(screen.queryByLabelText("目标项目 ID")).toBeNull();
  expect(screen.getByRole("button", { name: "重新授权" }).getAttribute("data-variant")).toBe("outline");
  expect(screen.getByRole("button", { name: "撤销连接" }).getAttribute("data-variant")).toBe("destructive-ghost");
});


it("returns from enterprise authorization only after the authoritative connection changed", async () => {
  const user = userEvent.setup(), onUpdated = vi.fn();
  const popup = { closed: false, location: { href: "" }, focus: vi.fn(), close: vi.fn() };
  vi.spyOn(window, "open").mockReturnValue(popup as unknown as Window);
  vi.mocked(beginEnterpriseContentGrant).mockResolvedValue({ url: "https://auth.example/enterprise", expiresAt: "2099-01-01" });
  const connection = { id: "connection-a", organizationId: "org", workspaceId: "ws", ownerUserId: "user", provider: "lark" as const, status: "active" as const, grantedScopes: [], revision: 1, createdAt: "", updatedAt: "before" };
  const entry: OrdinaryConnector = { kind: "enterprise", id: "enterprise:lark", name: "Lark", description: "", status: "connected", provider: { id: "lark", name: "Lark", enabled: true, active: true }, connection };
  const { client } = mount(entry, onUpdated);
  client.setQueryData(connectorKeys.enterprise("ws", "user"), [connection]);
  await user.click(screen.getByRole("button", { name: "重新授权" }));
  await waitFor(() => expect(popup.location.href).toBe("https://auth.example/enterprise"));
  popup.closed = true;
  await screen.findByRole("button", { name: "重新授权" });
  expect(onUpdated).not.toHaveBeenCalled();
  popup.closed = false;
  await user.click(screen.getByRole("button", { name: "重新授权" }));
  client.setQueryData(connectorKeys.enterprise("ws", "user"), [{ ...connection, revision: 2, updatedAt: "after" }]);
  popup.closed = true;
  await waitFor(() => expect(onUpdated).toHaveBeenCalledTimes(1));
});

it("关闭授权窗口回读目标用户状态和仓库目录", async () => {
  const user = userEvent.setup();
  const popup = { closed: false, location: { href: "" }, close: vi.fn(), focus: vi.fn() };
  vi.spyOn(window, "open").mockReturnValue(popup as unknown as Window);
  vi.mocked(beginGitAuthorization).mockResolvedValueOnce({ authorizationUrl: "https://git.example/oauth", expiresAt: "2099-01-01" });
  const { client } = mount(git("github"));
  const invalidate = vi.spyOn(client, "invalidateQueries");
  await user.click(screen.getByRole("button", { name: "重新授权" }));
  await waitFor(() => expect(popup.location.href).toBe("https://git.example/oauth"));
  popup.closed = true;
  await waitFor(() => expect(invalidate).toHaveBeenCalledWith({ queryKey: connectorKeys.git("user") }));
  expect(invalidate).toHaveBeenCalledWith({ queryKey: ["user", "git-credentials"] });
  expect(invalidate).toHaveBeenCalledWith({ queryKey: ["git-repositories"] });
});
