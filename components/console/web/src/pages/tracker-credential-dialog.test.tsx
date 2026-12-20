// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiClientError } from "../api/errors";
import { connectorEventsConnectors } from "../api/generated/connector-events/connector-events";
import type { TrackerConnector } from "../api/generated/models";
import type { TrackerCredentialStatus } from "../api/generated/models";
import type { TrackerOAuthGrantStatus } from "../api/generated/models";
import { beginTrackerOAuth, deleteTrackerCredential, getTrackerOAuthStatus, refreshTrackerOAuth, revokeTrackerOAuth, setTrackerCredential } from "../api/tracker-connectors";
import type { AuthIdentity } from "../lib/types";
import { ConnectorDraftProvider } from "./connector-drafts";
import { connectorKeys, type ConnectorStatus, type OrdinaryConnector } from "./connector-types";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { TrackerCredentialDialog } from "./tracker-credential-dialog";

vi.mock("../api/tracker-connectors", () => ({
  setTrackerCredential: vi.fn(),
  deleteTrackerCredential: vi.fn(),
  beginTrackerOAuth: vi.fn(),
  getTrackerOAuthStatus: vi.fn(),
  refreshTrackerOAuth: vi.fn(),
  revokeTrackerOAuth: vi.fn(),
}));

vi.mock("../api/generated/connector-events/connector-events", () => ({
  connectorEventsConnectors: vi.fn(),
}));

type TrackerEntry = Extract<OrdinaryConnector, { kind: "tracker" }>;

const site: TrackerConnector = { id: "linear", name: "Linear", provider: "linear", baseUrl: "https://linear.app", apiBaseUrl: "https://api.linear.app/graphql", enabled: true, revision: 2 };
const jiraSite: TrackerConnector = { id: "jira", name: "Jira", provider: "jira", baseUrl: "https://acme.atlassian.net", apiBaseUrl: "https://api.atlassian.com", enabled: true, revision: 3 };

function trackerEntry(credential?: TrackerCredentialStatus, status: ConnectorStatus = "disconnected"): TrackerEntry {
  return { kind: "tracker", id: "tracker:linear", name: "Linear", description: site.baseUrl, site, credential, status };
}

function jiraEntry(status: ConnectorStatus = "disconnected"): TrackerEntry {
  return { kind: "tracker", id: "tracker:jira", name: "Jira", description: jiraSite.baseUrl, site: jiraSite, status };
}

function oauthGrant(authorized: boolean, revision = 2): TrackerOAuthGrantStatus {
  return authorized
    ? { connectorId: "jira", workspaceId: "ws", authorized, cloudId: "cloud-1", accountId: "acc-1", scopes: ["read:jira-work"], expiresAt: "2099-01-01T00:00:00Z", revision }
    : { connectorId: "jira", workspaceId: "ws", authorized, revision };
}

const originalLocation = window.location;

function mockLocationAssign() {
  const assign = vi.fn();
  Object.defineProperty(window, "location", { configurable: true, value: { ...originalLocation, assign } });
  return assign;
}

function LocationProbe() {
  const location = useLocation();
  return <output data-testid="location">{location.pathname + location.search}</output>;
}

const adminIdentity: AuthIdentity = { userId: "u1", displayName: "Admin User", isAdmin: false, workspaceMemberships: [
  { workspaceId: "ws", workspaceName: "Workspace", organizationId: "org-1", role: "workspace_admin" },
] };
const memberIdentity: AuthIdentity = { ...adminIdentity, displayName: "Member User", workspaceMemberships: [
  { workspaceId: "ws", workspaceName: "Workspace", organizationId: "org-1", role: "workspace_member" },
] };

function mount(entry: TrackerEntry = trackerEntry(), options: { identity?: AuthIdentity; location?: string } = {}) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  if (options.identity) client.setQueryData(["auth", "me"], options.identity);
  const onClose = vi.fn();
  render(<QueryClientProvider client={client}>
    <MemoryRouter initialEntries={[options.location ?? "/w/ws/connectors"]}>
      <LocationProbe />
      <Routes>
        <Route path="/w/:workspaceId/connectors" element={
          <ConnectorDraftProvider scope="u1:ws">
            <TrackerCredentialDialog entry={entry} userId="u1" onClose={onClose} />
          </ConnectorDraftProvider>
        } />
      </Routes>
    </MemoryRouter>
  </QueryClientProvider>);
  return { client, onClose };
}

beforeEach(() => {
  vi.mocked(setTrackerCredential).mockResolvedValue({ connectorId: "linear", configured: true, revision: 4 });
  vi.mocked(deleteTrackerCredential).mockResolvedValue({ connectorId: "linear", configured: false, revision: 5 });
  vi.mocked(getTrackerOAuthStatus).mockResolvedValue(oauthGrant(false));
  vi.mocked(beginTrackerOAuth).mockResolvedValue({ authorizationUrl: "https://auth.atlassian.test/authorize", expiresAt: "2026-10-27T02:10:00Z" });
  vi.mocked(refreshTrackerOAuth).mockResolvedValue(oauthGrant(true, 3));
  vi.mocked(revokeTrackerOAuth).mockResolvedValue({ revoked: true });
  vi.mocked(connectorEventsConnectors).mockResolvedValue({ code: "ok", info: "", data: { connectors: [{ id: "linear", name: "Linear", provider: "linear", ready: true }] } });
});

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
  Object.defineProperty(window, "location", { configurable: true, value: originalLocation });
});

describe("TrackerCredentialDialog", () => {
  it("shows tracker metadata and never echoes a stored personal key", () => {
    mount(trackerEntry({ connectorId: "linear", configured: true, revision: 3, updatedAt: "2026-10-01T00:00:00Z" }, "connected"));
    expect(screen.getByRole("dialog", { name: "Linear" })).toBeTruthy();
    expect(screen.getByText("linear")).toBeTruthy();
    expect(screen.getByText("https://linear.app")).toBeTruthy();
    expect(screen.getByText("已连接")).toBeTruthy();
    expect(screen.getByText(/个人 API Key 只以你的身份读取/)).toBeTruthy();
    const key = screen.getByLabelText("个人 API Key") as HTMLInputElement;
    expect(key.type).toBe("password");
    expect(key.value).toBe("");
    expect(screen.getByRole("button", { name: "更新凭据" })).toBeTruthy();
    const link = screen.getByRole("link", { name: /打开 Linear API 设置/ });
    expect(link.getAttribute("href")).toBe("https://linear.app/settings/api");
  });

  it("saves a trimmed key with the current revision, updates the cache and closes", async () => {
    const user = userEvent.setup();
    const { client, onClose } = mount(trackerEntry({ connectorId: "linear", configured: true, revision: 3 }, "connected"));
    await user.type(screen.getByLabelText("个人 API Key"), "  lin_api_key_123  ");
    await user.click(screen.getByRole("button", { name: "更新凭据" }));
    await waitFor(() => expect(setTrackerCredential).toHaveBeenCalledWith({ connectorId: "linear", token: "lin_api_key_123", expectedRevision: 3 }));
    await waitFor(() => expect(onClose).toHaveBeenCalled());
    expect(client.getQueryData(connectorKeys.tracker("u1"))).toEqual([{ connectorId: "linear", configured: true, revision: 4 }]);
    expect((screen.getByLabelText("个人 API Key") as HTMLInputElement).value).toBe("");
  });

  it("keeps the draft after a failure and refreshes when asked", async () => {
    const user = userEvent.setup();
    vi.mocked(setTrackerCredential).mockRejectedValueOnce(new Error("unavailable"));
    const { client } = mount();
    const invalidate = vi.spyOn(client, "invalidateQueries");
    await user.type(screen.getByLabelText("个人 API Key"), "lin_draft");
    await user.click(screen.getByRole("button", { name: "保存凭据" }));
    const alert = await screen.findByRole("alert");
    expect(alert.textContent).toContain("操作失败。输入已保留");
    expect((screen.getByLabelText("个人 API Key") as HTMLInputElement).value).toBe("lin_draft");
    await user.click(within(alert).getByRole("button", { name: "刷新服务端状态" }));
    expect(invalidate).toHaveBeenCalledWith({ queryKey: connectorKeys.tracker("u1") });
  });

  it("explains stale revisions and unavailable encryption with retryable recovery", async () => {
    const user = userEvent.setup();
    vi.mocked(setTrackerCredential)
      .mockRejectedValueOnce(new ApiClientError(409, "tracker.credential.revision_conflict", "conflict", undefined))
      .mockRejectedValueOnce(new ApiClientError(412, "tracker.credential.encryption_unavailable", "unavailable", undefined));
    mount(trackerEntry({ connectorId: "linear", configured: true, revision: 2 }, "connected"));
    await user.type(screen.getByLabelText("个人 API Key"), "first-key");
    await user.click(screen.getByRole("button", { name: "更新凭据" }));
    expect((await screen.findByRole("alert")).textContent).toContain("凭据已在其他页面更新");
    await user.click(screen.getByRole("button", { name: "更新凭据" }));
    expect((await screen.findByRole("alert")).textContent).toContain("部署尚未配置凭据加密密钥");
  });

  it("revokes the personal key with the credential revision", async () => {
    const user = userEvent.setup();
    const { client } = mount(trackerEntry({ connectorId: "linear", configured: true, revision: 3 }, "connected"));
    await user.click(screen.getByRole("button", { name: "撤销连接" }));
    const confirm = screen.getByRole("dialog", { name: "确认撤销连接" });
    await user.click(within(confirm).getByRole("button", { name: "撤销连接" }));
    await waitFor(() => expect(deleteTrackerCredential).toHaveBeenCalledWith({ connectorId: "linear", expectedRevision: 3 }));
    expect(client.getQueryData(connectorKeys.tracker("u1"))).toEqual([{ connectorId: "linear", configured: false, revision: 5 }]);
  });

  it("asks for a new key when the connector definition changed", () => {
    mount(trackerEntry({ connectorId: "linear", configured: false, needsReauthorization: true, revision: 6 }, "reauthorize"));
    expect(screen.getByText(/连接器定义（服务商或地址）已变化/)).toBeTruthy();
    expect(screen.getByRole("button", { name: "保存凭据" })).toBeTruthy();
  });

  it("explains that no personal key is configured yet", () => {
    mount();
    expect(screen.getByText(/尚未配置个人 API Key/)).toBeTruthy();
    expect(screen.queryByRole("button", { name: "撤销连接" })).toBeNull();
  });

  it("does not link the key guide to a non-official tracker host", () => {
    const foreign: TrackerEntry = { ...trackerEntry(), site: { ...site, baseUrl: "https://linear.app.example.test" } };
    mount(foreign);
    expect(screen.queryByRole("link", { name: /打开 Linear API 设置/ })).toBeNull();
    expect(screen.getByText("创建 Linear 个人 API Key")).toBeTruthy();
  });

  it.each([adminIdentity, memberIdentity])("shows only event readiness to workspace members", async identity => {
    mount(trackerEntry(), { identity });
    expect(await screen.findByText(/平台事件来源: 已验证/)).toBeTruthy();
    expect(screen.queryByLabelText("签名密钥")).toBeNull();
    expect(screen.queryByLabelText("Webhook 地址")).toBeNull();
    expect(connectorEventsConnectors).toHaveBeenCalledWith({ workspaceId: "ws" });
  });

});

describe("TrackerCredentialDialog Jira OAuth", () => {
  it("starts authorization with the current page as returnTo and redirects the browser", async () => {
    const assign = mockLocationAssign();
    const user = userEvent.setup();
    mount(jiraEntry(), { location: "/w/ws/connectors?connector=tracker%3Ajira" });
    expect(await screen.findByText("https://acme.atlassian.net")).toBeTruthy();
    expect(screen.queryByLabelText("个人 API Key")).toBeNull();
    expect(await screen.findByText(/尚未连接 Jira：授权只会读取你可见的 Issue/)).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "连接 Jira" }));
    await waitFor(() => expect(beginTrackerOAuth).toHaveBeenCalledWith({ connectorId: "jira", workspaceId: "ws", returnTo: "/w/ws/connectors?connector=tracker%3Ajira" }));
    await waitFor(() => expect(assign).toHaveBeenCalledWith("https://auth.atlassian.test/authorize"));
  });

  it("shows an authorized grant, refreshes it and revokes with the revision CAS", async () => {
    vi.mocked(getTrackerOAuthStatus).mockResolvedValue(oauthGrant(true, 4));
    vi.mocked(refreshTrackerOAuth).mockResolvedValue(oauthGrant(true, 5));
    const user = userEvent.setup();
    mount(jiraEntry("connected"));
    expect(await screen.findByText("已连接")).toBeTruthy();
    expect(await screen.findByText("cloud-1")).toBeTruthy();
    expect(screen.getByText("read:jira-work")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "刷新授权" }));
    await waitFor(() => expect(refreshTrackerOAuth).toHaveBeenCalledWith({ connectorId: "jira", workspaceId: "ws" }));
    await user.click(screen.getByRole("button", { name: "撤销授权" }));
    const confirm = screen.getByRole("dialog", { name: "确认撤销 Jira 授权" });
    await user.click(within(confirm).getByRole("button", { name: "撤销授权" }));
    await waitFor(() => expect(revokeTrackerOAuth).toHaveBeenCalledWith({ connectorId: "jira", workspaceId: "ws", expectedRevision: 5 }));
    expect(await screen.findByText("尚未连接 Jira：授权只会读取你可见的 Issue，不会写入。")).toBeTruthy();
  });

  it("reports the callback result once and clears the URL marker", async () => {
    vi.mocked(getTrackerOAuthStatus).mockResolvedValue(oauthGrant(true));
    mount(jiraEntry("connected"), { location: "/w/ws/connectors?connector=tracker%3Ajira&trackerAuthorization=ok&connectorId=jira" });
    expect(await screen.findByText("Jira 授权已完成，正在刷新授权状态。")).toBeTruthy();
    await waitFor(() => expect(screen.getByTestId("location").textContent).toBe("/w/ws/connectors?connector=tracker%3Ajira"));
    expect(getTrackerOAuthStatus).toHaveBeenCalled();
  });

  it("keeps the existing grant and explains a failed or cancelled callback", async () => {
    vi.mocked(getTrackerOAuthStatus).mockResolvedValue(oauthGrant(true));
    mount(jiraEntry("connected"), { location: "/w/ws/connectors?trackerAuthorization=error&connectorId=jira" });
    expect(await screen.findByText("Jira 授权未完成；可以重新连接，已有授权状态不受影响。")).toBeTruthy();
    expect(await screen.findByText("已连接")).toBeTruthy();
  });

  it.each([
    [401, "Jira 拒绝了当前授权，请重新连接。"],
    [403, "你无权为此工作区授权 Jira。"],
    [404, "Jira 连接器不存在或已禁用。"],
    [409, "授权状态已在其他页面变化，请刷新后重试。"],
    [412, "需要重新授权 Jira 后继续。"],
    [502, "Jira 暂不可用，请稍后重试。"],
    [503, "部署尚未配置 Jira OAuth 应用或回调地址，请联系平台管理员。"],
  ])("maps authorization failure %s to an actionable message", async (status, message) => {
    vi.mocked(beginTrackerOAuth).mockRejectedValueOnce(new ApiClientError(status, "tracker_connector.test", "failed", undefined));
    const user = userEvent.setup();
    mount(jiraEntry());
    await user.click(await screen.findByRole("button", { name: "连接 Jira" }));
    expect(await screen.findByText(message)).toBeTruthy();
  });
});
