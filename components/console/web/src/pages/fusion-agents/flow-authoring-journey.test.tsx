// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { MockFusionAgentsApi } from "../../lib/fusion-agents/test/mock-api";
import type { FlowDefinition } from "../../lib/fusion-agents/contract";
import { FusionAgentsRoutes } from "./routes";

beforeAll(() => import("./flow-editor-page"), 30_000);

vi.mock("../../lib/http-api", async original => ({
  ...await original<typeof import("../../lib/http-api")>(),
  listGitRepositories: vi.fn(async () => [{ connectorId: "github-com", provider: "github", fullName: "acme/widgets", cloneUrl: "https://github.com/acme/widgets.git" }]),
  listGitConnectors: vi.fn(async () => []),
  getUserGitCredentials: vi.fn(async (connectorId?: string) => [{ connectorId: connectorId ?? "github-com", configured: true }]),
}));

afterEach(cleanup);

async function editor(id: string, patch: (flow: FlowDefinition) => FlowDefinition = flow => flow) {
  const api = new MockFusionAgentsApi({ stepMs: 0 });
  const flow = await api.getFlow(id);
  const initial = patch({ ...flow, repositories: [{ connectorId: "github-com", url: "https://github.com/acme/widgets.git" }] });
  await api.saveFlow(initial, { draftOnly: true });
  api.listNotificationOptions = async () => [{ id: "shared", name: "共享发布通知", scope: "platform", allowedFields: ["conclusion"], revision: 3 }];
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  client.setQueryData(["auth", "me"], { userId: "review", displayName: "验收用户", isAdmin: true });
  render(<QueryClientProvider client={client}><MemoryRouter initialEntries={[`/w/w1/agents/flows/${id}`]}><Routes><Route path="/w/:workspaceId/agents/*" element={<FusionAgentsRoutes api={api} />} /></Routes></MemoryRouter></QueryClientProvider>);
  await screen.findByDisplayValue(initial.name);
  return { api, initial, user: userEvent.setup() };
}

describe("flow authoring journey", () => {
  it("omits success criteria and keeps both delivery mechanisms in one notification section", async () => {
    const rule = { connectionId: "shared", events: ["failed" as const], export: { conclusion: "conclusion" } };
    const { api, user } = await editor("daily-release", flow => ({ ...flow, notifications: [rule] }));
    const task = screen.getByRole("heading", { name: "做什么" }).closest("section")!;
    expect(within(task).queryByLabelText("完成标准")).toBeNull();
    const notifications = screen.getByRole("button", { name: /运行结束后通知/ }).closest("section")!;
    expect(await within(notifications).findByRole("combobox", { name: "结果发到" })).toBeTruthy();
    expect(await within(notifications).findByText("共享发布通知")).toBeTruthy();
    expect(screen.queryByRole("heading", { name: "结果与完成标准" })).toBeNull();
    expect(screen.queryByRole("heading", { name: "API 调用" })).toBeNull();
    expect(screen.queryByLabelText("API 调用示例")).toBeNull();
    const trigger = screen.getByRole("heading", { name: "如何触发" }).closest("section")!;
    await user.click(within(trigger).getByRole("button", { name: "API 调用与令牌" }));
    expect(await within(trigger).findByLabelText("API 调用示例")).toBeTruthy();
    await user.click(within(notifications).getByRole("combobox", { name: "结果发到" }));
    await user.click(await screen.findByRole("option", { name: "不发送" }));
    await user.click(screen.getByRole("button", { name: "保存草稿" }));
    await waitFor(async () => {
      const saved = await api.getFlow("daily-release");
      expect(saved).not.toHaveProperty("criteria");
      expect(saved.deliverTo).toBeNull();
      expect(saved.notifications).toEqual([rule]);
    });
  });

  it("changes the default environment without overwriting a node override or losing the node drawer", async () => {
    const { api, initial, user } = await editor("issue-triage", flow => ({ ...flow, steps: flow.steps.map((step, index) => index === 1 ? { ...step, environmentId: "dev" } : step) }));
    await user.click(screen.getByRole("combobox", { name: "默认环境" }));
    await user.click(await screen.findByRole("option", { name: /^生产/ }));
    await user.click(screen.getByRole("button", { name: "保存草稿" }));
    await waitFor(async () => {
      const saved = await api.getFlow("issue-triage");
      expect(saved.environmentId).toBe("prod");
      expect(saved.steps).toEqual(initial.steps);
    });
    fireEvent.click(screen.getByText("修复", { exact: true }));
    const drawer = await screen.findByRole("dialog", { name: "步骤：修复" });
    expect(within(drawer).getByRole("combobox", { name: "这一步的环境" }).textContent).toBe("开发");
    await user.click(within(drawer).getByRole("button", { name: "完成" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(document.querySelector('[data-slot="flow-canvas"]')).not.toBeNull();
  });

  it("keeps event and schedule edits when switching trigger modes and keeps API access for automated flows", async () => {
    const trigger = { kind: "event" as const, connectorId: "github-com", eventTypes: ["github.pull_request.opened"], subject: "acme/widgets", mapping: { text: "title" } };
    const { api, user } = await editor("daily-release", flow => ({ ...flow, trigger }));
    expect(screen.queryByRole("checkbox", { name: "github.pull_request.opened" })).toBeNull();
    await user.click(await screen.findByRole("button", { name: "选择事件类型" }));
    expect(await screen.findByRole("checkbox", { name: "github.pull_request.opened" })).toBeTruthy();
    await user.keyboard("{Escape}");
    await user.click(screen.getByRole("tab", { name: "定时" }));
    await user.click(screen.getByRole("combobox", { name: "时间：时" }));
    await user.click(await screen.findByRole("option", { name: "18" }));
    await user.click(screen.getByRole("tab", { name: "手动" }));
    await user.click(screen.getByRole("tab", { name: "Connector 事件" }));
    expect(screen.getByRole("combobox", { name: "工作资料仓库" }).textContent).toBe("acme/widgets");
    await user.click(screen.getByRole("button", { name: "保存草稿" }));
    await waitFor(async () => expect((await api.getFlow("daily-release")).trigger).toEqual(trigger));
    await user.click(screen.getByRole("tab", { name: "定时" }));
    await user.click(screen.getByRole("button", { name: "保存草稿" }));
    await waitFor(async () => expect((await api.getFlow("daily-release")).trigger).toMatchObject({ kind: "schedule", time: "18:00" }));
    await user.click(screen.getByRole("button", { name: "API 调用与令牌" }));
    expect(await screen.findByLabelText("API 调用示例")).toBeTruthy();
  });
  it("discards cached trigger edits after a conflict reload", async () => {
    const { api, user } = await editor("daily-release", flow => ({ ...flow, trigger: { kind: "manual" } }));
    const save = vi.spyOn(api, "saveFlow").mockRejectedValue(Object.assign(new Error("conflict"), { status: 409 }));
    await user.click(screen.getByRole("tab", { name: "Connector 事件" }));
    await user.click(await screen.findByRole("combobox", { name: "事件 Connector" }));
    await user.click(await screen.findByRole("option", { name: "GitHub" }));
    await user.click(screen.getByRole("combobox", { name: "工作资料仓库" }));
    await user.click(await screen.findByRole("option", { name: "acme/widgets" }));
    expect(screen.getByRole("combobox", { name: "工作资料仓库" }).textContent).toBe("acme/widgets");
    await user.click(screen.getByRole("tab", { name: "手动" }));
    await user.click(screen.getByRole("button", { name: "保存草稿" }));
    const reload = await screen.findByRole("button", { name: "重新加载" });
    await user.click(reload);
    await waitFor(() => expect(screen.queryByRole("button", { name: "重新加载" })).toBeNull());
    save.mockRestore();
    await user.click(screen.getByRole("tab", { name: "Connector 事件" }));
    expect(screen.queryByRole("combobox", { name: "工作资料仓库" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "保存草稿" }));
    await waitFor(async () => expect((await api.getFlow("daily-release")).trigger).toEqual({ kind: "event", connectorId: "", eventTypes: [], mapping: {} }));
  });

  it("keeps the local draft and conflict when reload fails despite cached server data", async () => {
    const { api, initial, user } = await editor("daily-release", flow => ({ ...flow, trigger: { kind: "manual" } }));
    vi.spyOn(api, "saveFlow").mockRejectedValue(Object.assign(new Error("conflict"), { status: 409 }));
    fireEvent.change(screen.getByRole("textbox", { name: "名称" }), { target: { value: initial.name + " 本地草稿" } });
    await user.click(screen.getByRole("button", { name: "保存草稿" }));
    const reload = await screen.findByRole("button", { name: "重新加载" });
    vi.spyOn(api, "getFlow").mockRejectedValueOnce(new Error("temporarily unavailable"));
    await user.click(reload);
    const retry = await screen.findByRole("button", { name: "重试" });
    await user.click(retry);
    expect(await screen.findByDisplayValue(initial.name + " 本地草稿")).toBeTruthy();
    expect(await screen.findByRole("button", { name: "重新加载" })).toBeTruthy();
  });

});

it("runs by flow name without configuring a subcommand in the actual editor", async () => {
 const { initial } = await editor("daily-release");
 expect(screen.queryByRole("textbox", { name: "消息子命令（可选）" })).toBeNull();
 expect(screen.getByText(new RegExp(`/automation run ${initial.name}`))).toBeTruthy();
 cleanup();
 await editor("weekly");
 expect(screen.queryByText(/\/automation run/)).toBeNull();
 expect(screen.queryByRole("button", { name: "API 调用与令牌" })).toBeNull();
});
