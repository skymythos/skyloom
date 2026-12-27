// @vitest-environment jsdom
import { QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, expect, it, vi } from "vitest";
import type { NotificationConnection } from "../api/generated/models";
import { FusionAgentsRoutes } from "./fusion-agents/routes";
import { MockFusionAgentsApi } from "../lib/fusion-agents/test/mock-api";
import { connectionSaveRequest, emptyConnection, validConnection } from "../lib/notification-connections";
import { ConsolePreferencesProvider } from "../components/console-preferences";
import { createQueryClient } from "../lib/query-feedback";
const notify = { success: vi.fn(), error: vi.fn(), warning: vi.fn() };

const connection: NotificationConnection = { ...emptyConnection("workspace", "w1"), id: "reports", name: "发布通知", url: "", urlConfigured: true, revision: 3, secretConfigured: true };
let calls: { path: string; body?: Record<string, unknown> }[] = [];
function network(role = "admin", status = 200, options: { items?: NotificationConnection[]; identityStatus?: number; listStatus?: number; waitForList?: Promise<void>; waitForSave?: Promise<void> } = {}) {
  calls = [];
  vi.stubGlobal("fetch", vi.fn(async (input: string, init: RequestInit = {}) => {
    const path = new URL(input, "http://test").pathname;
    const body = init.body ? JSON.parse(String(init.body)) : undefined;
    calls.push({ path, body });
    let data: unknown = [];
    if (path.endsWith("/auth/me") && options.identityStatus) return new Response(JSON.stringify({ code: "unavailable", info: "unavailable" }), { status: options.identityStatus });
    if (path.endsWith("/auth/me")) data = { userId: "u1", platformRole: role === "admin" ? "admin" : "member", workspaceMemberships: [{ workspaceId: role === "outsider" ? "w2" : "w1", role: role === "member" ? "workspace_member" : role === "viewer" ? "workspace_viewer" : "workspace_admin" }] };
    if (path.endsWith("/workspace/get")) data = { id: "w1", name: "工程工作区", revision: 1 };
    if (path.endsWith("/notification-connections/list")) {
      await options.waitForList;
      if (options.listStatus) return new Response(JSON.stringify({ code: "unavailable", info: "unavailable" }), { status: options.listStatus });
      data = options.items ?? [connection];
    }
    if (path.endsWith("/notification-connections/oauth-options")) data = [{ id: "native-app", name: "Native app" }];
    if (path.endsWith("/notification-connections/save")) { await options.waitForSave; return new Response(JSON.stringify({ code: status === 200 ? "ok" : "notification_connection.conflict", info: "changed", data: connection }), { status }); }
    return new Response(JSON.stringify({ code: "ok", data }));
  }));
}
function page(workspace = false) {
  const client = createQueryClient({ notify });
  client.setDefaultOptions({ queries: { retry: false } });
  render(<ConsolePreferencesProvider><QueryClientProvider client={client}><MemoryRouter initialEntries={[workspace ? "/w/w1/agents/connections" : "/w/w1/agents/connections?scope=platform"]}><Routes><Route path="/w/:workspaceId/agents/*" element={<FusionAgentsRoutes api={new MockFusionAgentsApi()} />} /></Routes></MemoryRouter></QueryClientProvider></ConsolePreferencesProvider>);
  return client;
}
afterEach(() => { cleanup(); vi.clearAllMocks(); vi.unstubAllGlobals(); localStorage.removeItem("fusion-language"); });

it("reuses personal OAuth authorization and sends a native Slack template without account credentials", async () => {
  network("workspace-admin"); page(true);
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "编辑 Webhook" }));
  await user.click(screen.getByRole("combobox", { name: "消息格式" }));
  await user.click(screen.getByRole("option", { name: "Slack 消息 API" }));
  expect((screen.getByLabelText("Webhook URL") as HTMLInputElement).value).toBe("https://slack.com/api/chat.postMessage");
  await user.click(screen.getByRole("combobox", { name: "鉴权方式" }));
  await user.click(screen.getByRole("option", { name: "OAuth 2.0" }));
  expect(screen.queryByLabelText("Token / API Key")).toBeNull();
  expect(screen.getByRole("link", { name: "连接与授权" }).getAttribute("href")).toBe("/w/w1/connectors");
  await user.click(screen.getByRole("combobox", { name: "OAuth 应用" }));
  await user.click(await screen.findByRole("option", { name: "Native app" }));
  await user.type(screen.getByLabelText("目标群 ID"), "C1");
  await user.click(screen.getByLabelText("消息模板")); await user.paste("{{status}} {{data.result}}");
  await user.click(screen.getByRole("button", { name: "保存设置" }));
  await waitFor(() => expect(calls.some(call => call.path.endsWith("/notification-connections/save"))).toBe(true));
  const body = calls.find(call => call.path.endsWith("/save"))!.body!;
  expect(body).toMatchObject({ expectedRevision: 3, connection: { authType: "oauth2", oauthConnectorId: "native-app", messageFormat: "slack_api", receiverId: "C1", messageTemplate: "{{status}} {{data.result}}", responseType: "slack" } });
  expect(body).not.toHaveProperty("secret"); expect(body.connection).not.toHaveProperty("oauthConnectorRevision");
  expect(body.connection).not.toHaveProperty("connectionId");
});

it("configures a native DingTalk webhook with signing and a WeCom webhook", async () => {
  network("workspace-admin"); page(true);
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "编辑 Webhook" }));
  await user.click(screen.getByRole("combobox", { name: "消息格式" }));
  await user.click(screen.getByRole("option", { name: "钉钉机器人 Webhook" }));
  await user.type(screen.getByLabelText("Webhook URL"), "https://oapi.dingtalk.com/robot/send?access_token=tok");
  await user.click(screen.getByRole("combobox", { name: "鉴权方式" }));
  await user.click(screen.getByRole("option", { name: "钉钉机器人加签" }));
  await user.type(screen.getByLabelText("签名密钥"), "SEC-dingtalk");
  await user.click(screen.getByRole("button", { name: "保存设置" }));
  await waitFor(() => expect(calls.some(call => call.path.endsWith("/notification-connections/save"))).toBe(true));
  expect(calls.find(call => call.path.endsWith("/save"))!.body).toMatchObject({ secret: "SEC-dingtalk", connection: { messageFormat: "dingtalk_webhook", authType: "dingtalk_signature", responseType: "dingtalk" } });
});

it("configures a native WeCom webhook", async () => {
  network("workspace-admin"); page(true);
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "编辑 Webhook" }));
  await user.click(screen.getByRole("combobox", { name: "消息格式" }));
  await user.click(screen.getByRole("option", { name: "企业微信机器人 Webhook" }));
  await user.type(screen.getByLabelText("Webhook URL"), "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=abc");
  await user.click(screen.getByRole("button", { name: "保存设置" }));
  await waitFor(() => expect(calls.some(call => call.path.endsWith("/notification-connections/save"))).toBe(true));
  expect(calls.find(call => call.path.endsWith("/save"))!.body).toMatchObject({ connection: { messageFormat: "wecom_webhook", authType: "none", responseType: "wecom" } });
});

it("configures a native Lark webhook with its own signing protocol", async () => {
  network("workspace-admin"); page(true);
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "编辑 Webhook" }));
  await user.click(screen.getByRole("combobox", { name: "消息格式" }));
  await user.click(screen.getByRole("option", { name: "飞书 / Lark Webhook" }));
  await user.type(screen.getByLabelText("Webhook URL"), "https://open.feishu.cn/open-apis/bot/v2/hook/private-token");
  await user.click(screen.getByRole("combobox", { name: "鉴权方式" }));
  await user.click(screen.getByRole("option", { name: "飞书机器人签名" }));
  await user.type(screen.getByLabelText("签名密钥"), "feishu-secret");
  await user.click(screen.getByRole("button", { name: "保存设置" }));
  await waitFor(() => expect(calls.some(call => call.path.endsWith("/notification-connections/save"))).toBe(true));
  expect(calls.find(call => call.path.endsWith("/save"))!.body).toMatchObject({ secret: "feishu-secret", connection: { messageFormat: "lark_webhook", authType: "lark_signature", responseType: "lark" } });
});

it("keeps personal OAuth accounts out of shared platform connections", async () => {
  network(); page();
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "创建 Webhook" }));
  await user.click(screen.getByRole("combobox", { name: "鉴权方式" }));
  expect(screen.queryByRole("option", { name: "OAuth 2.0" })).toBeNull();
  expect(calls.some(call => call.path.endsWith("/oauth-options"))).toBe(false);
});

it("reuses the real Automations route and omits an unchanged secret", async () => {
  network(); page(true);
  expect(await screen.findByRole("heading", { name: "Webhooks", level: 1 })).toBeTruthy();
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "编辑 Webhook" }));
  const dialog = within(screen.getByRole("dialog", { name: "编辑 Webhook" }));
  const secret = dialog.getByLabelText("签名密钥") as HTMLInputElement;
  expect(secret.value).toBe(""); expect(secret.type).toBe("password");
  expect((dialog.getByLabelText("Webhook URL") as HTMLInputElement).value).toBe("");
  expect(dialog.getByPlaceholderText("已加密保存；留空保留原地址")).toBeTruthy();
  expect(dialog.getAllByRole("button", { name: "保存设置" })).toHaveLength(1);
  await user.click(dialog.getByRole("button", { name: "保存设置" }));
  await waitFor(() => expect(calls.some(call => call.path.endsWith("/notification-connections/save"))).toBe(true));
  const body = calls.find(call => call.path.endsWith("/notification-connections/save"))!.body!;
  await waitFor(() => expect(notify.success).toHaveBeenCalledExactlyOnceWith("配置已保存"));
  expect(body.expectedRevision).toBe(3); expect(body).not.toHaveProperty("secret");
  expect(body.connection).toMatchObject({ url: "", authType: "hmac", responseType: "http" });
  expect(body.connection).not.toHaveProperty("urlConfigured");
});

it("keeps changes on a conflict and sends a replacement secret only when entered", async () => {
  network("admin", 409); page(true);
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "编辑 Webhook" }));
  await user.clear(screen.getByLabelText("Webhook 名称")); await user.type(screen.getByLabelText("Webhook 名称"), "改后的名称");
  await user.type(screen.getByLabelText("签名密钥"), "new-secret-".repeat(4));
  await user.click(screen.getByRole("button", { name: "保存设置" }));
  expect((await screen.findByRole("alert")).textContent).toContain("输入已保留");
  expect((screen.getByLabelText("Webhook 名称") as HTMLInputElement).value).toBe("改后的名称");
  expect((screen.getByLabelText("签名密钥") as HTMLInputElement).value).toBe("new-secret-".repeat(4));
  expect(notify.success).not.toHaveBeenCalled();
  expect(notify.error).not.toHaveBeenCalled();
  expect(calls.find(call => call.path.endsWith("/save"))?.body?.secret).toBe("new-secret-".repeat(4));
});

it("allows a workspace member to create and edit Webhooks through the real route", async () => {
  network("member"); page(true);
  const user = userEvent.setup();
  expect(await screen.findByRole("button", { name: "创建 Webhook" })).toBeTruthy();
  expect(screen.queryByRole("combobox", { name: "作用域" })).toBeNull();
  await user.click(await screen.findByRole("button", { name: "编辑 Webhook" }));
  await user.clear(screen.getByLabelText("Webhook 名称"));
  await user.type(screen.getByLabelText("Webhook 名称"), "成员编辑");
  await user.click(screen.getByRole("button", { name: "保存设置" }));
  await waitFor(() => expect(calls.some(call => call.path.endsWith("/save"))).toBe(true));
  expect(calls.find(call => call.path.endsWith("/save"))?.body).toMatchObject({ expectedRevision: 3, connection: { name: "成员编辑", workspaceId: "w1", scope: "workspace" } });
  expect(calls.some(call => call.path.endsWith("/admin/workspace-list"))).toBe(false);
});

it.each(["viewer", "outsider"])("denies workspace management to a %s before loading data", async role => {
  network(role); page(true);
  await screen.findByRole("alert");
  expect(calls.some(call => call.path.endsWith("/notification-connections/list"))).toBe(false);
  expect(screen.queryByRole("button", { name: "创建 Webhook" })).toBeNull();
});

it("keeps server audit fields out of save requests", () => {
  const request = connectionSaveRequest({ ...connection, createdBy: "creator", createdAt: "2026-11-01T00:00:00Z", updatedBy: "editor", updatedAt: "2026-11-08T00:00:00Z" }, "");
  for (const field of ["createdBy", "createdAt", "updatedBy", "updatedAt"]) expect(request.connection).not.toHaveProperty(field);
});

it("denies a member before loading platform administration data", async () => {
  network("member"); page();
  await screen.findByRole("alert");
  expect(calls.some(call => call.path.includes("notification-connections/list"))).toBe(false);
  expect(screen.queryByRole("button", { name: "创建 Webhook" })).toBeNull();
});

it("validates URLs and required signing credentials without persisting secrets in the connection", () => {
  expect(validConnection(connection, "")).toBe(true);
  expect(validConnection({ ...connection, allowedFields: ["outputs.node.result"] }, "")).toBe(true);
  expect(validConnection(connection, "r".repeat(32))).toBe(true);
  expect(validConnection(connection, "valid".repeat(10) + "\n")).toBe(false);
  expect(validConnection({ ...connection, url: "http://hooks.example:8080/callback" }, "")).toBe(true);
  for (const url of ["ftp://hooks.example", "http://user:pass@hooks.example", "http://hooks.example/#fragment", "https://user:pass@hooks.example", "https://hooks.example/#fragment"]) {
    expect(validConnection({ ...connection, url }, "")).toBe(false);
  }
  expect(validConnection({ ...connection, urlConfigured: false }, "")).toBe(false);
  expect(validConnection({ ...connection, secretConfigured: false }, "short")).toBe(false);
  expect(connectionSaveRequest(connection, "replacement").secret).toBe("replacement");
});

it.each([
  { type: "Bearer Token", authType: "bearer", label: "Token / API Key", username: "", headerName: "" },
  { type: "API Key Header", authType: "header", label: "Token / API Key", username: "", headerName: "X-Api-Key" },
  { type: "Basic Auth", authType: "basic", label: "密码", username: "sender", headerName: "" },
])("saves $authType credentials without reusing the original HMAC secret", async ({ type, authType, label, username, headerName }) => {
  network("workspace-admin"); page(true);
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "编辑 Webhook" }));
  await user.click(screen.getByRole("combobox", { name: "鉴权方式" }));
  await user.click(screen.getByRole("option", { name: type }));
  expect(screen.queryByLabelText("签名密钥")).toBeNull();
  expect((screen.getByRole("button", { name: "保存设置" }) as HTMLButtonElement).disabled).toBe(true);
  if (username) await user.type(screen.getByLabelText("用户名"), username);
  if (headerName) await user.type(screen.getByLabelText("鉴权请求头名称"), headerName);
  await user.type(screen.getByLabelText(label), "short-token");
  await user.click(screen.getByRole("combobox", { name: "响应校验" }));
  await user.click(screen.getByRole("option", { name: "Slack 响应" }));
  await user.click(screen.getByRole("button", { name: "保存设置" }));
  await waitFor(() => expect(calls.some(call => call.path.endsWith("/notification-connections/save"))).toBe(true));
  expect(calls.find(call => call.path.endsWith("/save"))?.body).toMatchObject({ secret: "short-token", connection: { authType, username, headerName, responseType: "slack", url: "" } });
});

it.each(["http", "https"])("saves an %s callback without requiring or submitting a signing secret", async protocol => {
  network("workspace-admin"); page(true);
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "编辑 Webhook" }));
  await user.type(screen.getByLabelText("签名密钥"), "must-not-be-submitted".repeat(2));
  await user.click(screen.getByRole("combobox", { name: "鉴权方式" }));
  await user.click(screen.getByRole("option", { name: "仅 URL 凭据" }));
  expect(screen.queryByLabelText("签名密钥")).toBeNull();
  const url = `${protocol}://hooks.example/new-secret?token=secret`;
  await user.type(screen.getByLabelText("Webhook URL"), url);
  expect((screen.getByRole("button", { name: "保存设置" }) as HTMLButtonElement).disabled).toBe(false);
  await user.click(screen.getByRole("button", { name: "保存设置" }));
  await waitFor(() => expect(calls.some(call => call.path.endsWith("/notification-connections/save"))).toBe(true));
  const body = calls.find(call => call.path.endsWith("/save"))!.body!;
  expect(body).not.toHaveProperty("secret");
  expect(body.connection).toMatchObject({ authType: "none", url });
});

it("creates a platform connection with explicit workspace sharing and a stable client ID", async () => {
  network(); page();
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "创建 Webhook" }));
  const save = screen.getByRole("button", { name: "保存设置" }) as HTMLButtonElement;
  expect(save.disabled).toBe(true);
  await user.type(screen.getByLabelText("Webhook 名称"), "平台发布");
  await user.type(screen.getByLabelText("Webhook URL"), "https://hooks.example/platform");
  await user.type(screen.getByLabelText("签名密钥"), "signing-secret-".repeat(3));
  await user.click(screen.getByRole("switch", { name: "允许所有 Workspace 使用" }));
  await user.click(save);
  await waitFor(() => expect(calls.some(call => call.path.endsWith("/notification-connections/save"))).toBe(true));
  const body = calls.find(call => call.path.endsWith("/notification-connections/save"))!.body!;
  expect(body).toMatchObject({ expectedRevision: 0, secret: "signing-secret-".repeat(3), connection: { scope: "platform", allWorkspaces: true, allowedWorkspaces: [] } });
  expect((body.connection as NotificationConnection).id).toMatch(/^[a-f0-9-]{36}$/);
  expect(body.connection).not.toHaveProperty("secretConfigured");
  expect(body.connection).not.toHaveProperty("updatedAt");
});

it("lets a workspace administrator manage local connections without loading platform resources", async () => {
  network("workspace-admin"); page(true);
  expect(await screen.findByRole("button", { name: "编辑 Webhook" })).toBeTruthy();
  expect(calls.some(call => call.path.endsWith("/admin/workspace-list"))).toBe(false);
  await userEvent.setup().click(screen.getByRole("button", { name: "编辑 Webhook" }));
  expect(screen.queryByRole("switch", { name: "允许所有 Workspace 使用" })).toBeNull();
});


it.each([
  { language: "zh-CN", empty: "还没有 Webhook", create: "创建 Webhook", name: "Webhook 名称", enabled: "启用此 Webhook" },
  { language: "en", empty: "No Webhooks yet", create: "Create Webhook", name: "Webhook name", enabled: "Enable Webhook" },
])("uses Webhook throughout the empty state and creation form in $language", async copy => {
  localStorage.setItem("fusion-language", copy.language);
  network("workspace-admin", 200, { items: [] }); page(true);
  await screen.findByText(copy.empty);
  expect(document.body.textContent).not.toMatch(/连接|connections?/i);
  const create = screen.getByRole("button", { name: copy.create });
  expect(create.closest('[data-slot="page-header"]')).toBeTruthy();
  expect(screen.queryByRole("textbox", { name: "搜索 Webhook" })).toBeNull();
  expect(screen.queryByRole("navigation", { name: "资源分页" })).toBeNull();
  expect(screen.queryByText("暂无可用 Webhook，请联系管理员配置。")).toBeNull();
  expect(document.querySelector('[data-slot="workspace-settings-page"] [data-slot="page-column"]')).toBeNull();
  await userEvent.setup().click(create);
  const dialog = await screen.findByRole("dialog", { name: copy.create });
  expect(within(dialog).getByRole("textbox", { name: copy.name })).toBeTruthy();
  expect(within(dialog).getByRole("switch", { name: copy.enabled })).toBeTruthy();
  expect(dialog.textContent).not.toMatch(/连接|connections?/i);
});

it("distinguishes a search with no matches and restores the list when cleared", async () => {
  network("workspace-admin"); page(true);
  const user = userEvent.setup();
  const search = await screen.findByRole("textbox", { name: "搜索 Webhook" });
  await user.type(search, "missing");
  expect(await screen.findByText("没有匹配的 Webhook")).toBeTruthy();
  expect(screen.queryByText("还没有 Webhook")).toBeNull();
  expect(screen.queryByRole("navigation", { name: "资源分页" })).toBeNull();
  await user.click(screen.getByRole("button", { name: "清除筛选" }));
  expect(await screen.findByRole("button", { name: "编辑 Webhook" })).toBeTruthy();
  expect(search).toHaveProperty("value", "");
});

it("shows loading and retry without a false empty state or zero-item pagination", async () => {
  let resolve!: () => void;
  const pending = new Promise<void>(done => { resolve = done; });
  const options = { waitForList: pending, listStatus: 503 };
  network("workspace-admin", 200, options); page(true);
  await screen.findByRole("button", { name: "创建 Webhook" });
  expect(screen.queryByText("还没有 Webhook")).toBeNull();
  expect(screen.queryByRole("navigation", { name: "资源分页" })).toBeNull();
  resolve();
  await screen.findByRole("alert");
  expect(screen.queryByRole("textbox", { name: "搜索 Webhook" })).toBeNull();
  options.listStatus = 0;
  await userEvent.setup().click(screen.getByRole("button", { name: "重试" }));
  expect(await screen.findByRole("button", { name: "编辑 Webhook" })).toBeTruthy();
});

it("does not report an identity read failure as insufficient permission", async () => {
  const options = { identityStatus: 503 };
  network("admin", 200, options); page();
  await screen.findByRole("alert");
  expect(screen.queryByText("需要此作用域的管理员权限")).toBeNull();
  expect(calls.some(call => call.path.endsWith("notification-connections/list"))).toBe(false);
  options.identityStatus = 0;
  await userEvent.setup().click(screen.getByRole("button", { name: "重试" }));
  expect(await screen.findByRole("button", { name: "编辑 Webhook" })).toBeTruthy();
});

it("labels missing export configuration without promising a metadata-only delivery", async () => {
  network("workspace-admin", 200, { items: [{ ...connection, allowedFields: [] }] }); page(true);
  expect(await screen.findByRole("cell", { name: "未设置" })).toBeTruthy();
  expect(screen.queryByText("仅事件元数据")).toBeNull();
});

it("hides create when an identity refresh fails even if an old administrator identity is cached", async () => {
  const options = { identityStatus: 0 };
  network("admin", 200, options); const client = page();
  await screen.findByRole("button", { name: "编辑 Webhook" });
  options.identityStatus = 503;
  await act(async () => { await client.refetchQueries({ queryKey: ["auth", "me"] }); });
  await screen.findByRole("alert");
  expect(screen.queryByRole("button", { name: "创建 Webhook" })).toBeNull();
});


it("switches platform and workspace connections within Automations", async () => {
  network(); page(true);
  const user = userEvent.setup();
  await user.click(await screen.findByRole("combobox", { name: "作用域" }));
  await user.click(screen.getByRole("option", { name: "平台" }));
  expect(screen.getAllByRole("heading", { name: "Webhooks", level: 1 })).toHaveLength(1);
  await user.click(await screen.findByRole("button", { name: "创建 Webhook" }));
  expect(screen.getByRole("dialog", { name: "创建 Webhook" })).toBeTruthy();
  expect(screen.getByRole("switch", { name: "允许所有 Workspace 使用" })).toBeTruthy();
});

it("denies platform management to workspace administrators", async () => {
  network("workspace-admin"); page();
  await screen.findByRole("alert");
  expect(screen.queryByRole("combobox", { name: "作用域" })).toBeNull();
  expect(calls.some(call => call.path.endsWith("/notification-connections/list"))).toBe(false);
  expect(screen.queryByRole("button", { name: "创建 Webhook" })).toBeNull();
});


it("共享通知连接保存等待时禁用重复提交，完成后统一通知并关闭编辑器", async () => {
  let complete!: () => void;
  network("workspace-admin", 200, { waitForSave: new Promise(resolve => { complete = resolve; }) }); page(true);
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "编辑 Webhook" }));
  const save = screen.getByRole("button", { name: "保存设置" });
  await user.click(save);
  expect(save.getAttribute("aria-busy")).toBe("true");
  expect(save.hasAttribute("disabled")).toBe(true);
  expect(save.textContent).toBe("正在保存…");
  expect(notify.success).not.toHaveBeenCalled();
  await user.click(save);
  expect(calls.filter(call => call.path.endsWith("/notification-connections/save"))).toHaveLength(1);
  complete();
  await waitFor(() => expect(notify.success).toHaveBeenCalledExactlyOnceWith("配置已保存"));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
});
