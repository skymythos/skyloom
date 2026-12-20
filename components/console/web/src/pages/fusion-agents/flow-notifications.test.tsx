import { notificationExports } from "./flow-notifications";
// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeAll, expect, it, vi } from "vitest";
import { MockFusionAgentsApi } from "../../lib/fusion-agents/test/mock-api";
import { FusionAgentsRoutes } from "./routes";

beforeAll(() => Promise.all([import("./flow-editor-page"), import("./run-pages"), import("../notification-connections-page")]), 30_000);

function page(api: MockFusionAgentsApi, path = "flows/weekly") {
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={[`/w/w1/agents/${path}`]}><Routes><Route path="/w/:workspaceId/agents/*" element={<FusionAgentsRoutes api={api} />} /></Routes></MemoryRouter></QueryClientProvider>);
}
afterEach(() => { cleanup(); vi.unstubAllGlobals(); });
it("saves, publishes and reloads the progress notification option without changing the task", async () => {
  const api = new MockFusionAgentsApi();
  const original = await api.getFlow("weekly");
  page(api);
  const user = userEvent.setup();
  const disclosure = await screen.findByRole("button", { name: /运行结束后通知/ });
  expect(disclosure.getAttribute("aria-expanded")).toBe("false");
  expect(screen.queryByRole("checkbox", { name: "仅有新进展时通知" })).toBeNull();
  await user.click(disclosure);
  expect(screen.queryByRole("checkbox", { name: "仅有新进展时通知" })).toBeNull();
  await user.click(await screen.findByRole("combobox", { name: "结果发到" }));
  await user.click((await screen.findAllByRole("option"))[1]);
  const checkbox = await screen.findByRole("checkbox", { name: "仅有新进展时通知" });
  expect(checkbox.getAttribute("aria-checked")).toBe("false");
  await user.click(checkbox);
  expect((await api.getFlow("weekly")).notifyOnProgressOnly).toBeFalsy();
  await user.click(await screen.findByRole("button", { name: "保存并启用" }));
  await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "确认保存并启用" }));
  await waitFor(async () => expect((await api.getFlow("weekly")).publishedRevision).not.toBeNull());
  expect((await api.getFlow("weekly")).notifyOnProgressOnly).toBe(true);
  expect((await api.getFlow("weekly")).steps).toEqual(original.steps);
  cleanup();
  page(api);
  expect((await screen.findByRole("checkbox", { name: "仅有新进展时通知" })).getAttribute("aria-checked")).toBe("true");
  await user.click(screen.getByRole("checkbox", { name: "仅有新进展时通知" }));
  await user.click(screen.getByRole("button", { name: "保存草稿" }));
  await waitFor(async () => expect((await api.getFlow("weekly")).notifyOnProgressOnly).toBe(false));
});
it("uses safe options, limits exports and saves only connection references", async () => {
  const api = new MockFusionAgentsApi();
  api.listNotificationOptions = async () => [{ id: "shared", name: "共享发布通知", scope: "platform", allowedFields: ["conclusion", "status"], revision: 3 }];
  page(api);
  const user = userEvent.setup();
  const disclosure = await screen.findByRole("button", { name: /运行结束后通知/ });
  await user.click(disclosure);
  await user.click(await screen.findByRole("combobox", { name: "添加 Webhook" }));
  await user.click(await screen.findByRole("option", { name: "共享发布通知 · 平台" }));
  const section = disclosure.closest("section")!;
  expect(within(section).queryByLabelText("Webhook URL")).toBeNull();
  await user.click(within(section).getByRole("button", { name: "发送的结果字段" }));
  await user.click(await screen.findByRole("checkbox", { name: "conclusion" }));
  expect(screen.queryByRole("checkbox", { name: "outputs" })).toBeNull();
  await user.keyboard("{Escape}");
  await user.click(screen.getByRole("button", { name: "保存草稿" }));
  await waitFor(async () => expect((await api.getFlow("weekly")).notifications).toEqual([{ connectionId: "shared", events: ["succeeded", "failed"], export: { conclusion: "conclusion" } }]));
  await user.click(within(section).getByRole("button", { name: "移除此通知" }));
  await user.click(screen.getByRole("button", { name: "保存草稿" }));
  await waitFor(async () => expect((await api.getFlow("weekly")).notifications).toEqual([]));
});

it("shows unavailable historical connections without resolving administrator credentials", async () => {
  const api = new MockFusionAgentsApi();
  const flow = await api.getFlow("weekly");
  await api.saveFlow({ ...flow, notifications: [{ connectionId: "revoked", events: ["failed"], export: {} }] });
  page(api);
  expect(await screen.findByText("Webhook 已不可用，请更换或移除。")).toBeTruthy();
});

it("retries a dead delivery without invoking a new run", async () => {
  const api = new MockFusionAgentsApi();
  const run = await api.getRun("r-1004c");
  api.getRun = async () => ({ ...run, notifications: [{ connectionId: "shared", connectionRevision: 2, events: ["failed"], export: {} }] });
  api.listNotificationDeliveries = async () => [{ id: "d1", connectionId: "shared", runId: run.id, status: "dead", attempts: 9, lastStatus: 503, nextAt: "2026-10-27T01:00:00Z", lastError: "http_503" }];
  const retry = vi.spyOn(api, "retryNotificationDelivery");
  const execute = vi.spyOn(api, "requestRun");
  page(api, `runs/${run.id}`);
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "重新投递" }));
  expect(retry).toHaveBeenCalledWith("d1"); expect(execute).not.toHaveBeenCalled();
});

it.each([
  ["authentication_failed", "鉴权失败，请更新 Webhook 凭据"],
  ["permission_denied", "目标接口拒绝访问，请检查权限或安全设置"],
  ["rate_limited", "目标接口限流"],
  ["invalid_response", "无法确认投递结果，请检查响应校验配置"],
])("shows an actionable reason for %s in the real run page", async (lastError, message) => {
  const api = new MockFusionAgentsApi();
  const run = await api.getRun("r-1004c");
  api.getRun = async () => ({ ...run, notifications: [{ connectionId: "shared", connectionRevision: 2, events: ["failed"], export: {} }] });
  api.listNotificationDeliveries = async () => [{ id: "d1", connectionId: "shared", runId: run.id, status: "dead", attempts: 9, lastStatus: 200, nextAt: "2026-10-27T01:00:00Z", lastError }];
  page(api, `runs/${run.id}`);
  expect(await screen.findByText(new RegExp(message))).toBeTruthy();
});

it("preserves existing export names and uses short unique aliases for long paths", () => {
  const long = "outputs." + "n".repeat(100) + ".result";
  expect(notificationExports(["conclusion", long], { summary: "conclusion" })).toEqual({ summary: "conclusion", field_2: long });
  expect(notificationExports(["conclusion", "status"], { status: "conclusion" })).toEqual({ status: "conclusion", status_1_1: "status" });
});


it("creates a connection and returns to the same flow to select it", async () => {
  const api = new MockFusionAgentsApi();
  await api.saveFlow({ ...await api.getFlow("weekly"), workspaceId: "w1" });
  const listEnvironments = api.listEnvironments.bind(api);
  api.listEnvironments = async () => (await listEnvironments()).map(environment => ({ ...environment, workspaceId: "w1" }));
  const connections: { id: string; name: string; scope: "workspace"; allowedFields: string[]; revision: number }[] = [];
  api.listNotificationOptions = async () => [...connections];
  const saves: Record<string, unknown>[] = [];
  vi.stubGlobal("fetch", vi.fn(async (input: string, init: RequestInit = {}) => {
    const path = new URL(input, "http://test").pathname;
    let data: unknown = [];
    if (path.endsWith("/auth/me")) data = { userId: "u1", platformRole: "member", workspaceMemberships: [{ workspaceId: "w1", role: "workspace_admin" }] };
    if (path.endsWith("/notification-connections/list")) data = [...connections];
    if (path.endsWith("/notification-connections/save")) {
      const body = JSON.parse(String(init.body));
      saves.push(body);
      connections.push({ ...body.connection, revision: 1 });
      data = connections[0];
    }
    return new Response(JSON.stringify({ code: "ok", data }));
  }));
  page(api);
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: /运行结束后通知/ }));
  const manage = await screen.findByRole("link", { name: "管理 Webhooks" });
  expect(manage.getAttribute("href")).toBe("/w/w1/agents/connections?flowId=weekly");
  await user.click(manage);
  expect(await screen.findByRole("heading", { name: "Webhooks", level: 1 })).toBeTruthy();
  await user.click(await screen.findByRole("button", { name: "创建 Webhook" }));
  await user.type(screen.getByLabelText("Webhook 名称"), "发布回执");
  await user.type(screen.getByLabelText("Webhook URL"), "https://example.com/hooks/result");
  await user.type(screen.getByLabelText("签名密钥"), "test-signing-secret-".repeat(2));
  await user.click(screen.getByRole("button", { name: "保存设置" }));
  await screen.findByRole("cell", { name: /发布回执/ });
  expect(saves[0]).toMatchObject({ connection: { scope: "workspace", workspaceId: "w1" } });
  await user.click(screen.getByRole("link", { name: "编辑流程" }));
  await user.click(await screen.findByRole("button", { name: /运行结束后通知/ }));
  await user.click(await screen.findByRole("combobox", { name: "添加 Webhook" }));
  await user.click(await screen.findByRole("option", { name: "发布回执 · Workspace" }));
  await user.click(screen.getByRole("button", { name: "保存草稿" }));
  await waitFor(async () => expect((await api.getFlow("weekly")).notifications).toEqual([{ connectionId: connections[0].id, events: ["succeeded", "failed"], export: {} }]));
});

it("saves the platform IM direct destination in the real editor and reloads it", async () => {
  const api = new MockFusionAgentsApi();
  const value = "platform:platform-bot-current:ou_me";
  api.listDeliveryTargets = async () => [{ kind: "platformDirect", label: "平台 IM 私聊", value }];
  page(api);
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: /运行结束后通知/ }));
  const destination = await screen.findByRole("combobox", { name: "结果发到" });
  await user.click(destination);
  await user.click(await screen.findByRole("option", { name: "平台 IM 私聊（发给我）" }));
  expect(await screen.findByRole("checkbox", { name: "仅有新进展时通知" })).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "保存草稿" }));
  await waitFor(async () => expect((await api.getFlow("weekly")).deliverTo).toBe(value));
  expect(screen.getAllByText(/群内发起时，结果回复原群的发起消息/)).toHaveLength(1);
  cleanup();
  page(api);
  expect((await screen.findByRole("combobox", { name: "结果发到" })).textContent).toContain("平台 IM 私聊（发给我）");
});
