// @vitest-environment jsdom
// 列表页和运行详情页的加载、失败、空状态与写操作反馈。

import { QueryClientProvider, type QueryClient } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import type { RunEnvironment, FlowSummary } from "../../lib/fusion-agents/contract";
import { MockFusionAgentsApi } from "../../lib/fusion-agents/test/mock-api";
import { createQueryClient, type Notifier } from "../../lib/query-feedback";
import { FusionAgentsRoutes } from "./routes";

beforeAll(async () => {
  await Promise.all([import("./flows-page"), import("./flow-editor-page"), import("./run-pages"), import("./environments-page")]);
}, 30_000);

const mockGetCurrentIdentity = vi.hoisted(() => vi.fn(async () => ({ userId: "member", displayName: "Member", isAdmin: false, workspaceMemberships: [{ workspaceId: "w1", role: "workspace_member" as const }, { workspaceId: "core-platform", role: "workspace_member" as const }] })));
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
}));

function setup(path: string, api = new MockFusionAgentsApi({ stepMs: 0 })) {
  const notify: Notifier = { success: vi.fn(), error: vi.fn(), warning: vi.fn() };
  const client: QueryClient = createQueryClient({ notify });
  client.setDefaultOptions({ queries: { retry: false } });
  render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={[`/w/w1/agents/${path}`]}>
        <Routes><Route path="/w/:workspaceId/agents/*" element={<FusionAgentsRoutes api={api} />} /><Route path="/w/w1/inbox" element={<h1>统一待办</h1>} /></Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
  return { api, client, notify };
}

function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((done) => { resolve = done; });
  return { promise, resolve };
}

const failure = (message = "down", extra: Record<string, unknown> = {}) => Object.assign(new Error(message), extra);
const errorTitle = (notify: Notifier) => vi.mocked(notify.error).mock.calls.map(([input]) => input.title);

afterEach(cleanup);

describe("Fusion Agents list states", () => {
  it("shows a skeleton on the first load, then the rows", async () => {
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    const list = api.listFlows.bind(api);
    const pending = deferred<FlowSummary[]>();
    api.listFlows = () => pending.promise;
    setup("flows", api);
    const loading = await screen.findByRole("status", { busy: true });
    expect(loading.getAttribute("data-view")).toBe("loading");
    pending.resolve(await list());
    expect(await screen.findByText("每日发布巡检")).toBeTruthy();
    expect(document.querySelector('[data-view="loading"]')).toBeNull();
  });

  it("shows the error with its trace ID on the first failure and retries", async () => {
    const user = userEvent.setup();
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    const list = api.listFlows.bind(api);
    let fail = true;
    api.listFlows = async () => { if (fail) throw failure("down", { status: 503, traceId: "trace-7" }); return list(); };
    setup("flows", api);
    const alert = await screen.findByRole("alert");
    expect(alert.textContent).toContain("无法加载内容");
    expect(within(alert).getByText("错误编号：trace-7")).toBeTruthy();
    fail = false;
    await user.click(within(alert).getByRole("button", { name: "重试" }));
    expect(await screen.findByText("每日发布巡检")).toBeTruthy();
    expect(document.activeElement).toBe(screen.getByLabelText("搜索流程"));
  });

  it("offers the main action when nothing exists yet", async () => {
    const user = userEvent.setup();
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    api.listFlows = async () => [];
    setup("flows", api);
    const empty = (await screen.findByText("还没有流程，新建一个让 Agent 替你做事")).closest('[data-view="empty"]') as HTMLElement;
    await user.click(within(empty).getByRole("button", { name: "新建流程" }));
    expect(await screen.findByRole("heading", { name: "你想自动化什么工作？" })).toBeTruthy();
    await user.click(screen.getByRole("tab", { name: "表单自己创建" }));
    expect(await screen.findByLabelText("名称")).toBeTruthy();
  });

  it("clears the filters when nothing matches", async () => {
    const user = userEvent.setup();
    setup("runs");
    await screen.findByText("r-1004c");
    await user.type(screen.getByLabelText("搜索轨迹"), "不存在");
    const filtered = (await screen.findByText("没有匹配的运行")).closest('[data-view="filteredEmpty"]') as HTMLElement;
    await user.click(within(filtered).getByRole("button", { name: "清除筛选" }));
    expect(await screen.findByText("r-1004c")).toBeTruthy();
    expect((screen.getByLabelText("搜索轨迹") as HTMLInputElement).value).toBe("");
    expect(document.activeElement).toBe(screen.getByLabelText("搜索轨迹"));
  });

  it("keeps the rows and shows a warning when a background refresh fails", async () => {
    const user = userEvent.setup();
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    const { client } = setup("environments", api);
    expect(await screen.findByText("生产集群。令牌只读，重启需要 KUBECONFIG。")).toBeTruthy();
    const list = api.listEnvironments.bind(api);
    api.listEnvironments = async () => { throw failure(); };
    await act(async () => { await client.refetchQueries({ queryKey: ["fusion-agents", "w1", "environments"] }); });
    const warning = await screen.findByText("刷新失败，下面显示的是之前的数据");
    expect(warning.closest('[data-view="refreshFailed"]')!.getAttribute("role")).toBe("status");
    expect(screen.getByText("生产集群。令牌只读，重启需要 KUBECONFIG。")).toBeTruthy();
    api.listEnvironments = list;
    await user.click(within(warning.closest('[data-view="refreshFailed"]') as HTMLElement).getByRole("button", { name: "重试" }));
    await waitFor(() => expect(screen.queryByText("刷新失败，下面显示的是之前的数据")).toBeNull());
  });

  it("redirects the removed Automation inbox without loading its old member list", async () => {
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    const members = vi.spyOn(api, "listMembers");
    setup("inbox", api);
    expect(await screen.findByRole("heading", { name: "统一待办" })).toBeTruthy();
    expect(members).not.toHaveBeenCalled();
  });

  it("keeps delayed environments loading until their associations arrive", async () => {
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    const environments = await api.listEnvironments();
    const pending = deferred<RunEnvironment[]>();
    api.listEnvironments = () => pending.promise;
    setup("flows", api);
    const row = (await screen.findByRole("link", { name: "每日发布巡检" })).closest("tr")!;
    expect(within(row).getByRole("cell", { name: "加载中" })).toBeTruthy();
    expect(within(row).queryByText("未配置")).toBeNull();
    pending.resolve(environments);
    expect(await within(row).findByRole("cell", { name: "生产" })).toBeTruthy();
    expect(within(row).queryByText("加载中")).toBeNull();
  });

  it("says the environment column is empty when environments cannot be read", async () => {
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    api.listEnvironments = async () => { throw failure(); };
    setup("flows", api);
    expect(await screen.findByText("每日发布巡检")).toBeTruthy();
    expect((await screen.findByText("没能读取环境，环境列暂时为空")).closest('[data-slot="degraded-hint"]')).not.toBeNull();
    const row = screen.getByText("每日发布巡检").closest("tr") as HTMLElement;
    expect(row.querySelectorAll("td")[3].textContent).toBe("暂不可用");
  });

  it("keeps the environment names without a hint when a refresh of the environments fails", async () => {
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    const { client } = setup("flows", api);
    const row = async () => (await screen.findByText("每日发布巡检")).closest("tr") as HTMLElement;
    await waitFor(async () => expect((await row()).querySelectorAll("td")[3].textContent).toBe("生产"));
    api.listEnvironments = async () => { throw failure(); };
    await act(async () => { await client.refetchQueries({ queryKey: ["fusion-agents", "w1", "environments"] }); });
    expect(client.getQueryState(["fusion-agents", "w1", "environments"])?.status).toBe("error");
    expect((await row()).querySelectorAll("td")[3].textContent).toBe("生产");
    expect(document.querySelector('[data-slot="degraded-hint"][data-active]')).toBeNull();
  });
});

describe("Fusion Agents list actions", () => {
  it("confirms a pause and a copy with a toast", async () => {
    const user = userEvent.setup();
    const { notify } = setup("flows");
    await user.click(await screen.findByRole("button", { name: "新 Issue 分诊的更多操作" }));
    await user.click(await screen.findByRole("menuitem", { name: "暂停" }));
    await waitFor(() => expect(notify.success).toHaveBeenCalledWith("已暂停"));
    await user.click(screen.getByRole("button", { name: "每日发布巡检的更多操作" }));
    await user.click(await screen.findByRole("menuitem", { name: "复制" }));
    expect(await screen.findByDisplayValue("每日发布巡检副本")).toBeTruthy();
    expect(notify.success).toHaveBeenCalledWith("已复制流程");
  });

  it("keeps the delete dialog usable after a failed delete", async () => {
    const user = userEvent.setup();
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    api.deleteFlow = async () => { throw failure(); };
    const { notify } = setup("flows", api);
    await user.click(await screen.findByRole("button", { name: "周报汇总的更多操作" }));
    await user.click(await screen.findByRole("menuitem", { name: "删除" }));
    const dialog = await screen.findByRole("dialog", { name: "删除“周报汇总”？" });
    await user.click(within(dialog).getByRole("button", { name: "删除" }));
    await waitFor(() => expect(errorTitle(notify)).toEqual(["没能删除流程"]));
    expect((within(dialog).getByRole("button", { name: "删除" }) as HTMLButtonElement).disabled).toBe(false);
  });

  it("retains the run inputs and offers recovery inline after an uncertain request", async () => {
    const user = userEvent.setup();
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    api.requestRun = async () => { throw failure(); };
    const { notify } = setup("flows", api);
    await user.click(await screen.findByRole("button", { name: "运行 每日发布巡检" }));
    await user.type(await screen.findByRole("textbox", { name: "text" }), "检查发布");
    await user.click(await screen.findByRole("button", { name: "运行" }));
    const retry = await screen.findByRole("button", { name: "确认上次运行" });
    expect((retry as HTMLButtonElement).disabled).toBe(false);
    expect(screen.getByRole("alert").textContent).toContain("尚未确认请求结果");
    expect((screen.getByRole("textbox", { name: "text" }) as HTMLTextAreaElement).value).toBe("检查发布");
    expect(notify.error).not.toHaveBeenCalled();
  });

  it("enables rerun again after a failure and reports a failed cancel", async () => {
    const user = userEvent.setup();
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    api.requestRun = async () => { throw failure(); };
    api.cancelRun = async () => { throw failure(); };
    const { notify } = setup("runs", api);
    const rerun = await screen.findByRole("button", { name: "重新运行 r-1004c" });
    await user.click(rerun);
    await waitFor(() => expect(errorTitle(notify)).toContain("没能开始运行"));
    await waitFor(() => expect((rerun as HTMLButtonElement).disabled).toBe(false));
    await user.click(screen.getByRole("button", { name: "运行 r-1006a 的更多操作" }));
    await user.click(await screen.findByRole("menuitem", { name: "取消运行" }));
    await waitFor(() => expect(errorTitle(notify)).toContain("没能取消运行"));
  });

  it("confirms a saved environment", async () => {
    const user = userEvent.setup();
    const { notify } = setup("environments");
    await user.click(await screen.findByRole("button", { name: "编辑 测试" }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "保存" }));
    await waitFor(() => expect(notify.success).toHaveBeenCalledWith("已保存环境"));
    expect(notify.error).not.toHaveBeenCalled();
  });

  it("shows a copyable trace ID when an environment cannot be saved", async () => {
    const user = userEvent.setup();
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    api.saveEnvironment = async () => { throw failure("down", { status: 503, traceId: "trace-env" }); };
    setup("environments", api);
    await user.click(await screen.findByRole("button", { name: "编辑 测试" }));
    const dialog = await screen.findByRole("dialog");
    await user.click(within(dialog).getByRole("button", { name: "保存" }));
    const alert = await within(dialog).findByRole("alert");
    expect(within(alert).getByRole("button", { name: "错误编号：trace-env" }).getAttribute("title")).toBe("复制错误编号");
  });
});

describe("Fusion Agents run page", () => {
  it("says the run does not exist without offering a retry", async () => {
    setup("runs/nope");
    expect(await screen.findByText("找不到这次运行")).toBeTruthy();
    expect(screen.getByRole("link", { name: "返回轨迹" }).getAttribute("href")).toBe("/w/w1/agents/runs");
    expect(screen.queryByRole("button", { name: "重试" })).toBeNull();
  });

  it("offers a retry when the run cannot be read for another reason", async () => {
    const user = userEvent.setup();
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    const get = api.getRun.bind(api);
    let fail = true;
    api.getRun = async (id) => { if (fail) throw new TypeError("Failed to fetch"); return get(id); };
    setup("runs/r-1005a", api);
    const alert = await screen.findByRole("alert");
    expect(alert.textContent).toContain("网络已断开");
    const back = screen.getByRole("link", { name: "轨迹" });
    expect(back.getAttribute("href")).toBe("/w/w1/agents/runs");
    fail = false;
    await user.click(within(alert).getByRole("button", { name: "重试" }));
    expect(await screen.findByText("昨晚 3 次发布全部完成，1 个告警已自愈")).toBeTruthy();
    expect(screen.getByRole("link", { name: "轨迹" })).toBe(back);
    expect(document.activeElement).toBe(back);
  });

  it("explains a failed download in the artifact row and allows another try", async () => {
    const user = userEvent.setup();
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    api.artifactDownloadUrl = async () => { throw failure(); };
    const { notify } = setup("runs/r-1005a", api);
    const download = await screen.findByRole("button", { name: "下载 release-report-1005.md" });
    await user.click(download);
    expect((await screen.findByRole("alert")).textContent).toBe("下载失败，文件可能已过期");
    expect(notify.error).not.toHaveBeenCalled();
    await waitFor(() => expect((download as HTMLButtonElement).disabled).toBe(false));
  });

  it("shows the environment ID with a hint when environments cannot be read", async () => {
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    api.listEnvironments = async () => { throw failure(); };
    setup("runs/r-1005a", api);
    expect(await screen.findByText("没能读取环境，显示的是环境 ID")).toBeTruthy();
    expect(screen.getByText(/^prod · /)).toBeTruthy();
  });

  it("keeps the environment name without a hint when a refresh of the environments fails", async () => {
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    const { client } = setup("runs/r-1005a", api);
    expect(await screen.findByText(/^生产 · /)).toBeTruthy();
    api.listEnvironments = async () => { throw failure(); };
    await act(async () => { await client.refetchQueries({ queryKey: ["fusion-agents", "w1", "environments"] }); });
    expect(client.getQueryState(["fusion-agents", "w1", "environments"])?.status).toBe("error");
    expect(await screen.findByText(/^生产 · /)).toBeTruthy();
    expect(document.querySelector('[data-slot="degraded-hint"][data-active]')).toBeNull();
  });

  it("hides the question when the run stops waiting and the cached wait is still open", async () => {
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    const { client } = setup("runs/r-1006a", api);
    expect(await screen.findByLabelText("你的回答")).toBeTruthy();
    const get = api.getRun.bind(api);
    api.getRun = async (id) => ({ ...(await get(id)), status: "running" });
    await act(async () => { await client.refetchQueries({ queryKey: ["fusion-agents", "w1", "run", "r-1006a"] }); });
    expect(client.getQueryData<{ runId: string }[]>(["fusion-agents", "w1", "waits"])?.some((w) => w.runId === "r-1006a")).toBe(true);
    await waitFor(() => expect(screen.queryByLabelText("你的回答")).toBeNull());
    expect(screen.queryByRole("button", { name: "拒绝" })).toBeNull();
  });

  it("enables cancel again after a failed cancel", async () => {
    const user = userEvent.setup();
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    api.cancelRun = async () => { throw failure(); };
    const { notify } = setup("runs/r-1006a", api);
    const cancel = await screen.findByRole("button", { name: "取消运行" });
    await user.click(cancel);
    await waitFor(() => expect(errorTitle(notify)).toEqual(["没能取消运行"]));
    await waitFor(() => expect((cancel as HTMLButtonElement).disabled).toBe(false));
  });
});
