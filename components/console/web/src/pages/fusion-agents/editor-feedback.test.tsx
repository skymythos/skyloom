// @vitest-environment jsdom
// 编辑页的自动保存状态、发布反馈和次要数据读取失败的提示。

import { onlineManager, QueryClientProvider, type QueryClient } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import type { FlowDefinition } from "../../lib/fusion-agents/contract";
import { MockFusionAgentsApi } from "../../lib/fusion-agents/test/mock-api";
import { HTTPClientError } from "../../lib/http-api";
import { createQueryClient, type Notifier } from "../../lib/query-feedback";
import { combinedFetchStatus } from "./flow-draft";
import { FusionAgentsRoutes } from "./routes";

beforeAll(() => Promise.all([import("./flows-page"), import("./flow-editor-page"), import("./flow-run-page"), import("./run-pages")]), 30_000);

const mockGetCurrentIdentity = vi.hoisted(() => vi.fn(async () => ({ userId: "member", displayName: "Member", isAdmin: false })));
vi.mock("../../lib/auth-api", async importOriginal => {
  const actual = await importOriginal<typeof import("../../lib/auth-api")>();
  const { useQuery } = await import("@tanstack/react-query");
  return {
    ...actual,
    AUTH_ME_QUERY_KEY: ["auth", "me"] as const,
    getCurrentIdentity: mockGetCurrentIdentity,
    useCurrentIdentity: (options?: Record<string, unknown>) =>
      useQuery({ queryKey: ["auth", "me"], queryFn: mockGetCurrentIdentity, staleTime: 60_000, retry: false, ...options }),
  };
});
vi.mock("../../lib/http-api", async (importOriginal) => ({
  ...await importOriginal<typeof import("../../lib/http-api")>(),
  getCurrentIdentity: mockGetCurrentIdentity,
  listEnterpriseConnections: vi.fn(async () => []),
  listGitConnectors: vi.fn(async () => []),
  getUserGitCredentials: vi.fn(async () => []),
}));

function setup(path: string, api = new MockFusionAgentsApi({ stepMs: 0 })) {
  const notify: Notifier = { success: vi.fn(), error: vi.fn(), warning: vi.fn() };
  const client: QueryClient = createQueryClient({ notify });
  client.setDefaultOptions({ queries: { retry: false } });
  render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={[`/w/w1/agents/${path}`]}>
        <Routes><Route path="/w/:workspaceId/agents/*" element={<FusionAgentsRoutes api={api} />} /></Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
  return { api, client, notify };
}

const saveStatus = () => document.querySelector('[data-slot="save-status"]');
const cachedName = (client: QueryClient) => (client.getQueryData(["fusion-agents", "w1", "flow", "weekly"]) as FlowDefinition).name;

afterEach(cleanup);

describe("Fusion Agents editor offline", () => {
  it("shows the offline view instead of a skeleton and loads the flow when the network returns", async () => {
    onlineManager.setOnline(false);
    try {
      setup("flows/weekly");
      const view = (await screen.findByText("没有网络连接")).closest('[data-view="offline"]');
      expect(view?.textContent).toContain("网络已断开或无法连接服务，请检查网络后重试。");
      expect(document.querySelector("[data-slot=skeleton]")).toBeNull();
    } finally {
      act(() => { onlineManager.setOnline(true); });
    }
    expect(await screen.findByLabelText("名称")).toBeTruthy();
  });

  it("combines the fetch status of the flow and the environments", () => {
    expect(combinedFetchStatus(["idle", "paused"])).toBe("paused");
    expect(combinedFetchStatus(["fetching", "idle"])).toBe("fetching");
    expect(combinedFetchStatus(["idle", "idle"])).toBe("idle");
  });
});

describe("Fusion Agents editor autosave", () => {
  it("flushes edits before opening the trial workbench", async () => {
    const user = userEvent.setup();
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    const original = api.saveFlow.bind(api);
    let current!: FlowDefinition;
    let resolve!: (flow: FlowDefinition) => void;
    api.saveFlow = (flow) => { current = flow; return new Promise((done) => { resolve = done; }); };
    setup("flows/weekly", api);
    const task = await screen.findByLabelText("Prompt");
    fireEvent.change(task, { target: { value: "生成最新的周报 {{text}}" } });
    await user.click(screen.getByRole("button", { name: "试运行" }));
    await user.click(await screen.findByRole("button", { name: "开始执行" }));
    expect(screen.getByLabelText("名称")).toBeTruthy();
    expect(current.steps[0].task).toBe("生成最新的周报 {{text}}");
    resolve(await original(current));
    await waitFor(() => expect(screen.getByRole("region", { name: "原位试运行工作台" })).toBeTruthy());
    expect(screen.getByRole("heading", { name: "周报汇总" })).toBeTruthy();
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("keeps the editor draft when the save before trial fails", async () => {
    const user = userEvent.setup();
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    api.saveFlow = async () => { throw new Error("save failed"); };
    setup("flows/weekly", api);
    fireEvent.change(await screen.findByLabelText("Prompt"), { target: { value: "仍需保留的修改" } });
    await user.click(screen.getByRole("button", { name: "试运行" }));
    await user.click(await screen.findByRole("button", { name: "开始执行" }));
    await waitFor(() => expect(saveStatus()?.getAttribute("data-status")).toBe("failed"));
    expect(screen.getByLabelText("名称")).toBeTruthy();
    expect((screen.getByLabelText("Prompt") as HTMLTextAreaElement).value).toBe("仍需保留的修改");
  });

  it("shows saving and then saved only on explicit draft save", async () => {
    const user = userEvent.setup();
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    const original = api.saveFlow.bind(api);
    let finish!: () => void;
    const gate = new Promise<void>((done) => { finish = done; });
    api.saveFlow = async (flow, options) => { await gate; return original(flow, options); };
    const { notify } = setup("flows/weekly", api);
    const name = await screen.findByLabelText("名称");
    const region = saveStatus();
    expect(region?.getAttribute("role")).toBe("status");
    expect(region?.textContent).toBe("");
    await user.type(name, "二");
    expect(saveStatus()?.textContent).toBe("");
    expect((await api.getFlow("weekly")).name).toBe("周报汇总");
    await user.click(screen.getByRole("button", { name: "保存草稿" }));
    expect(saveStatus()?.textContent).toBe("保存中…");
    finish();
    await waitFor(() => expect(saveStatus()?.textContent).toBe("已保存"));
    expect(notify.success).toHaveBeenCalledWith("草稿已保存");
    expect(saveStatus()).toBe(region);
    expect((await api.getFlow("weekly")).name).toBe("周报汇总二");
  });

  it("keeps the edit, rolls the cache back and retries after a failed save", async () => {
    const user = userEvent.setup();
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    const save = api.saveFlow.bind(api);
    let fail = true;
    api.saveFlow = async (flow, options) => { if (fail) throw new Error("down"); return save(flow, options); };
    const { client, notify } = setup("flows/weekly", api);
    const name = await screen.findByLabelText("名称");
    await user.type(name, "二");
    await user.click(screen.getByRole("button", { name: "保存草稿" }));
    await waitFor(() => expect(saveStatus()?.getAttribute("data-status")).toBe("failed"));
    expect(saveStatus()?.textContent).toContain("未保存");
    expect((name as HTMLInputElement).value).toBe("周报汇总二");
    expect(cachedName(client)).toBe("周报汇总");
    expect(notify.error).not.toHaveBeenCalled();
    fail = false;
    await user.click(within(saveStatus() as HTMLElement).getByRole("button", { name: "重试" }));
    await waitFor(() => expect(saveStatus()?.textContent).toBe("已保存"));
    expect((await api.getFlow("weekly")).name).toBe("周报汇总二");
  });

  it("explains a forbidden save with its reason and trace ID and offers no retry", async () => {
    const user = userEvent.setup();
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    api.saveFlow = async () => { throw new HTTPClientError(403, "actor_not_authorized", "denied", { traceId: "trace-403" }); };
    setup("flows/weekly", api);
    await user.type(await screen.findByLabelText("名称"), "二");
    await user.click(screen.getByRole("button", { name: "保存草稿" }));
    await waitFor(() => expect(saveStatus()?.getAttribute("data-status")).toBe("failed"));
    const status = saveStatus() as HTMLElement;
    expect(status.textContent).toContain("未保存：当前账号没有执行此操作的权限。");
    expect(within(status).queryByRole("button", { name: "重试" })).toBeNull();
    expect(within(status).getByRole("button", { name: "错误编号：trace-403" })).toBeTruthy();
  });

  it("offers a retry with the offline reason when the network is down", async () => {
    const user = userEvent.setup();
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    api.saveFlow = async () => { throw new TypeError("Failed to fetch"); };
    setup("flows/weekly", api);
    await user.type(await screen.findByLabelText("名称"), "二");
    await user.click(screen.getByRole("button", { name: "保存草稿" }));
    await waitFor(() => expect(saveStatus()?.getAttribute("data-status")).toBe("failed"));
    const status = saveStatus() as HTMLElement;
    expect(status.textContent).toContain("网络已断开");
    expect(within(status).getByRole("button", { name: "重试" })).toBeTruthy();
  });

  it("keeps a published flow marked as dirty after a failed explicit apply", async () => {
    const user = userEvent.setup();
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    api.saveFlow = async () => { throw new Error("down"); };
    setup("flows/nightly-cost", api);
    const name = await screen.findByLabelText("名称");
    expect(screen.getByRole("button", { name: "保存并生效" })).toBeTruthy();
    await user.type(name, "二");
    await user.click(screen.getByRole("button", { name: "保存并生效" }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "确认覆盖并生效" }));
    await waitFor(() => expect(saveStatus()?.getAttribute("data-status")).toBe("failed"));
    expect(screen.getByRole("button", { name: "保存并生效" })).toBeTruthy();
    expect(screen.queryByText("有未发布的修改")).toBeNull();
  });

  it("offers a reload when someone else saved first", async () => {
    const user = userEvent.setup();
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    api.saveFlow = async () => { throw Object.assign(new Error("conflict"), { status: 409 }); };
    setup("flows/weekly", api);
    const name = await screen.findByLabelText("名称");
    await user.type(name, "二");
    await user.click(screen.getByRole("button", { name: "保存草稿" }));
    await waitFor(() => expect(saveStatus()?.getAttribute("data-status")).toBe("conflict"));
    expect(saveStatus()?.textContent).toContain("未保存：有人改过这个流程");
    await user.click(within(saveStatus() as HTMLElement).getByRole("button", { name: "重新加载" }));
    await waitFor(() => expect((screen.getByLabelText("名称") as HTMLInputElement).value).toBe("周报汇总"));
    expect(saveStatus()?.textContent).toBe("");
  });
});

describe("Fusion Agents editor publish", () => {
  it("confirms a publish via dialog with a toast", async () => {
    const user = userEvent.setup();
    const { notify } = setup("flows/daily-release");
    await user.click(await screen.findByRole("button", { name: "保存并生效" }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "确认覆盖并生效" }));
    await waitFor(() => expect(document.querySelector('[data-slot="page-meta"]')?.textContent).toMatch(/^运行已启用/));
    expect(notify.success).toHaveBeenCalledWith("已保存");
  });

  it("names the draft save in the issue list when the save before publishing fails", async () => {
    const user = userEvent.setup();
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    api.saveFlow = async () => { throw Object.assign(new Error("x"), { status: 503, traceId: "trace-pub" }); };
    const { notify } = setup("flows/daily-release", api);
    const publish = await screen.findByRole("button", { name: "保存并生效" });
    await user.click(publish);
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "确认覆盖并生效" }));
    const alert = await screen.findByRole("alert");
    expect(alert.textContent).toContain("请求失败，请稍后重试。");
    expect(within(alert).getByRole("button", { name: "错误编号：trace-pub" })).toBeTruthy();
    expect(notify.error).not.toHaveBeenCalled();
    await waitFor(() => expect((publish as HTMLButtonElement).disabled).toBe(false));
  });

  it("shows pending draft banner on published flow draft save and reverts to live version", async () => {
    const user = userEvent.setup();
    const { api, notify } = setup("flows/nightly-cost");
    const name = await screen.findByLabelText("名称") as HTMLInputElement;
    expect(screen.queryByRole("button", { name: "恢复为线上版本" })).toBeNull();
    fireEvent.change(name, { target: { value: "夜间成本草稿修改" } });
    await user.click(screen.getByRole("button", { name: "保存草稿" }));
    expect(await screen.findByText("当前编辑包含尚未发布生效的草稿（线上运行版本仍为 v2）。")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "恢复为线上版本" }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "确认恢复" }));
    await waitFor(() => expect(notify.success).toHaveBeenCalledWith("已恢复为线上版本"));
    await waitFor(() => expect(name.value).toBe("夜间成本巡检"));
    expect((await api.getFlow("nightly-cost")).changed).toBe(false);
  });

  it("prompts three choices before leaving dirty edits via back link", async () => {
    const user = userEvent.setup();
    const { api } = setup("flows/weekly");
    const name = await screen.findByLabelText("名称");
    fireEvent.change(name, { target: { value: "未保存修改" } });
    await user.click(screen.getByRole("link", { name: "Automations" }));
    const dialog = await screen.findByRole("dialog", { name: "放弃未保存的更改？" });
    expect(within(dialog).getByRole("button", { name: "放弃更改" })).toBeTruthy();
    expect(within(dialog).getByRole("button", { name: "保存为草稿" })).toBeTruthy();
    expect(within(dialog).getByRole("button", { name: "继续编辑" })).toBeTruthy();
    await user.click(within(dialog).getByRole("button", { name: "继续编辑" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect((screen.getByLabelText("名称") as HTMLInputElement).value).toBe("未保存修改");
    await user.click(screen.getByRole("link", { name: "Automations" }));
    const confirmLeave = await screen.findByRole("dialog", { name: "放弃未保存的更改？" });
    await user.click(within(confirmLeave).getByRole("button", { name: "保存为草稿" }));
    expect(await screen.findByRole("heading", { name: "Automations", level: 1 })).toBeTruthy();
    expect((await api.getFlow("weekly")).name).toBe("未保存修改");
  });

  it("pauses and resumes with the flow of the editor, not the cached optimistic draft", async () => {
    const user = userEvent.setup();
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    api.saveFlow = async () => { throw new Error("down"); };
    const transition = vi.spyOn(api, "transitionFlow");
    const { client, notify } = setup("flows/issue-triage", api);
    await user.type(await screen.findByLabelText("名称"), "二");
    await user.click(screen.getByRole("button", { name: "保存草稿" }));
    await waitFor(() => expect(saveStatus()?.getAttribute("data-status")).toBe("failed"));
    const cached = (client.getQueryData(["fusion-agents", "w1", "flow", "issue-triage"]) as FlowDefinition).name;
    await user.click(screen.getByRole("button", { name: /的更多操作/ }));
    await user.click(await screen.findByRole("menuitem", { name: "暂停" }));
    await waitFor(() => expect(transition).toHaveBeenCalledWith("issue-triage", "pause", expect.objectContaining({ name: `${cached}二` })));
    await user.click(await screen.findByRole("button", { name: "恢复运行" }));
    await waitFor(() => expect(transition).toHaveBeenLastCalledWith("issue-triage", "resume", expect.objectContaining({ name: `${cached}二` })));
    await waitFor(() => expect(notify.success).toHaveBeenCalledWith("已恢复运行"));
  });

  it("reports a failed resume with a toast", async () => {
    const user = userEvent.setup();
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    await api.transitionFlow("issue-triage", "pause");
    api.transitionFlow = async () => { throw new Error("down"); };
    const { notify } = setup("flows/issue-triage", api);
    const resume = await screen.findByRole("button", { name: "恢复运行" });
    await user.click(resume);
    await waitFor(() => expect(vi.mocked(notify.error).mock.calls.map(([input]) => input.title)).toEqual(["没能恢复运行"]));
    await waitFor(() => expect((resume as HTMLButtonElement).disabled).toBe(false));
  });
});

describe("Fusion Agents editor secondary data", () => {
  it("keeps the deliver row and explains that the groups cannot be read", async () => {
    const user = userEvent.setup();
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    const targets = api.listDeliveryTargets.bind(api);
    api.listDeliveryTargets = async () => { throw new Error("down"); };
    setup("flows/weekly", api);
    const hint = await screen.findByText("没能读取投递去向");
    expect(hint.closest('[data-slot="degraded-hint"]')).not.toBeNull();
    api.listDeliveryTargets = targets;
    await user.click(within(hint.closest('[data-slot="degraded-hint"]') as HTMLElement).getByRole("button", { name: "重试" }));
    expect(await screen.findByRole("combobox", { name: "结果发到" })).toBeTruthy();
  });

  it("keeps the editor usable without approval controls when the member directory is unavailable", async () => {
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    const original = await api.getFlow("daily-release");
    api.listMembers = async () => { throw new Error("down"); };
    setup("flows/daily-release", api);
    await screen.findByLabelText("Prompt");
    expect(screen.queryByRole("tablist", { name: "运行前审批" })).toBeNull();
    expect(screen.queryByRole("button", { name: "这一步的审批人" })).toBeNull();
    fireEvent.change(screen.getByLabelText("名称"), { target: { value: "巡检任务" } });
    fireEvent.click(screen.getByRole("button", { name: "保存草稿" }));
    await waitFor(async () => {
      const saved = await api.getFlow("daily-release");
      expect(saved.name).toBe("巡检任务");
      expect(saved.steps).toEqual(original.steps);
    });
  });
});
