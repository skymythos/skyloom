// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { capabilityError } from "../../lib/fusion-agents/http-api";
import { AgentsError, EnvironmentConflictError, EnvironmentInUseError } from "../../lib/fusion-agents/http-environments";
import { MockFusionAgentsApi } from "../../lib/fusion-agents/test/mock-api";
import type { AuthIdentity } from "../../lib/types";
import { FusionAgentsRoutes } from "./routes";

// Monaco 的引擎和 worker 属于浏览器边界；父页面、结果查看器和编辑器配置保持真实。
vi.mock("@monaco-editor/react", () => ({
  default: ({ value, language, path, options }: { value: string; language: string; path: string; options: { ariaLabel: string; readOnly: boolean; wordWrap: string } }) => <textarea aria-label={options.ariaLabel} value={value} readOnly={options.readOnly} data-language={language} data-path={path} data-word-wrap={options.wordWrap} />,
  loader: { config: vi.fn() },
}));

// SDK 模块转换在准备阶段完成，UI 断言不依赖测试进程的懒加载编译速度。
beforeAll(async () => {
  await Promise.all([
    import("../../components/monaco-file-viewer"),
    import("./flows-page"),
    import("./flow-editor-page"),
    import("./flow-run-page"),
    import("./run-pages"),
    import("./environments-page"),
    import("../notification-connections-page"),
  ]);
}, 30_000);

const mockGetCurrentIdentity = vi.hoisted(() => vi.fn(async () => ({
    userId: "member",
    displayName: "Member",
    isAdmin: false,
    workspaceMemberships: [
      { workspaceId: "w1", role: "workspace_member" as const },
      { workspaceId: "core-platform", role: "workspace_member" as const },
    ],
  })));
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
  ...(await importOriginal<typeof import("../../lib/http-api")>()),
  getCurrentIdentity: mockGetCurrentIdentity,
  listEnterpriseConnections: vi.fn(async () => []),
  listGitConnectors: vi.fn(async () => []),
  listGitRepositories: vi.fn(async () => [
    { connectorId: "github-com", provider: "github", fullName: "acme/widgets", cloneUrl: "https://github.com/acme/widgets.git" },
  ]),
  getUserGitCredentials: vi.fn(async (connectorId?: string) => [{ connectorId: connectorId ?? "github-com", configured: true }]),
}));

function renderAt(
  path: string,
  api = new MockFusionAgentsApi({ stepMs: 0 }),
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } }),
) {
  render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={[`/w/w1/agents/${path}`]}>
        <Routes>
          <Route path="/w/:workspaceId/agents/*" element={<FusionAgentsRoutes api={api} />} />
          <Route path="/w/w1/inbox" element={<h1>Inbox</h1>} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
  return api;
}

describe("Fusion Agents pages", () => {
  afterEach(cleanup);

  it("shows all-run totals, terminal success rate and incomplete cost without extra requests", async () => {
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    const flows = await api.listFlows();
    api.listFlows = vi.fn(async () =>
      flows.map((flow, i) => ({
        ...flow,
        statistics:
          i === 0
            ? { totalRuns: 10, completedRuns: 8, succeededRuns: 6, costMicros: 2_500_000, costKnown: true }
            : i === 1
              ? { totalRuns: 2, completedRuns: 1, succeededRuns: 0, costMicros: 125_000, costKnown: false }
              : { totalRuns: 0, completedRuns: 0, succeededRuns: 0, costMicros: 0, costKnown: true },
      })),
    );
    api.listRuns = vi.fn(api.listRuns.bind(api));
    renderAt("flows", api);
    const first = within((await screen.findByRole("link", { name: flows[0].name })).closest("tr")!);
    expect(first.getByRole("cell", { name: "10" })).toBeTruthy();
    expect(first.getByRole("cell", { name: "75%" })).toBeTruthy();
    expect(first.getByRole("cell", { name: "US$2.50" })).toBeTruthy();
    expect(within(screen.getByRole("link", { name: flows[1].name }).closest("tr")!).getByRole("cell", { name: "≥ US$0.125" })).toBeTruthy();
    const idle = within(screen.getByRole("link", { name: flows[2].name }).closest("tr")!);
    expect(idle.getByRole("cell", { name: "—" })).toBeTruthy();
    expect(idle.getByRole("cell", { name: "--" }).getAttribute("title")).toBeNull();
    expect(idle.queryByRole("cell", { name: "US$0.00" })).toBeNull();
    expect(api.listFlows).toHaveBeenCalledTimes(1);
    expect(api.listRuns).not.toHaveBeenCalled();
  });

  it("distinguishes missing statistics, zero costs after execution and small costs", async () => {
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    const flows = await api.listFlows();
    api.listFlows = async () =>
      flows
        .slice(0, 3)
        .map((flow, i) => ({
          ...flow,
          statistics:
            i === 0 ? undefined : { totalRuns: 1, completedRuns: 1, succeededRuns: 1, costMicros: i === 1 ? 0 : 4479, costKnown: true },
        }));
    renderAt("flows", api);
    for (const [i, label] of ["--", "US$0.00", "< US$0.01"].entries()) {
      const row = (await screen.findByRole("link", { name: flows[i].name })).closest("tr")!;
      expect(within(row).getByRole("cell", { name: label })).toBeTruthy();
    }
  });

  it("lists flows and runs a published flow with results on the same workbench", async () => {
    const user = userEvent.setup();
    renderAt("flows");
    expect(await screen.findByText("每日发布巡检")).toBeTruthy();
    expect(screen.getByRole("heading", { level: 1, name: "Automations" })).toBeTruthy();
    expect(screen.getByRole("navigation", { name: "资源分页" }).textContent).toContain("共 5 条");
    expect(within(screen.getByText("每日发布巡检").closest("tr")!).getByRole("cell", { name: "每天 09:00 (Asia/Shanghai)" })).toBeTruthy();
    expect(within(screen.getByText("新 Issue 分诊").closest("tr")!).getByRole("cell", { name: "Webhook（已弃用）" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "编辑 周报汇总" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "运行 周报汇总" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "运行 每日发布巡检" }));
    await user.type(await screen.findByLabelText("text"), "今晚");
    await user.click(screen.getByRole("button", { name: "运行" }));
    await user.click(screen.getByRole("tab", { name: "原始数据" }));
    await waitFor(() => expect(screen.getByLabelText("原始数据", { selector: "pre" }).textContent).toContain('"text": "今晚"'));
    expect(screen.getByRole("heading", { name: "每日发布巡检" })).toBeTruthy();
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it.each([false, true])("edits a published flow from its menu while retaining the published revision (paused=%s)", async (paused) => {
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    if (paused) await api.transitionFlow("nightly-cost", "pause");
    const original = await api.getFlow("nightly-cost");
    const published = await api.getFlow(original.id, original.publishedRevision!);
    const user = userEvent.setup();
    renderAt("flows", api);
    await user.click(await screen.findByRole("button", { name: "夜间成本巡检的更多操作" }));
    await user.click(screen.getByRole("menuitem", { name: "编辑" }));
    const task = (await screen.findByLabelText("Prompt")) as HTMLTextAreaElement;
    expect(task.matches(":disabled")).toBe(false);
    fireEvent.change(task, { target: { value: "调整后的巡检任务" } });
    await user.click(screen.getByRole("button", { name: "保存草稿" }));
    await waitFor(async () => expect((await api.getFlow(original.id)).steps[0].task).toBe("调整后的巡检任务"));
    const draft = await api.getFlow(original.id);
    expect(draft.state).toBe(paused ? "paused" : "active");
    expect(draft.publishedRevision).toBe(original.publishedRevision);
    expect(draft.draftRevision).toBeGreaterThan(original.draftRevision);
    expect(draft.changed).toBe(true);
    expect(await api.getFlow(original.id, original.publishedRevision!)).toEqual(published);
    expect(screen.getByRole("button", { name: "保存并生效" })).toBeTruthy();
    expect(screen.queryByRole("menuitem", { name: "编辑" })).toBeNull();
  });

  it("shows a connector event trigger in the flow list", async () => {
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    const flows = await api.listFlows();
    api.listFlows = async () =>
      flows.map((flow, index) =>
        index === 0 ? { ...flow, trigger: { kind: "event", connectorId: "github-com", eventTypes: ["github.push"] } } : flow,
      );
    renderAt("flows", api);
    const row = (await screen.findByRole("link", { name: flows[0].name })).closest("tr")!;
    expect(within(row).getByRole("cell", { name: "Connector 事件" })).toBeTruthy();
  });

  it("configures a Linear tracker event trigger in the editor and saves it", async () => {
    const user = userEvent.setup();
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    renderAt("flows/daily-release", api);
    await user.click(await screen.findByRole("tab", { name: "Connector 事件" }));
    await user.click(await screen.findByRole("combobox", { name: "事件 Connector" }));
    await user.click(await screen.findByRole("option", { name: "Linear Workspace" }));
    await user.click(await screen.findByRole("button", { name: "选择事件类型" }));
    await user.click(await screen.findByRole("checkbox", { name: "linear.issue.create" }));
    await user.type(await screen.findByLabelText("团队过滤（可选）"), "ENG");
    await user.click(screen.getByRole("button", { name: "保存草稿" }));
    await waitFor(
      async () =>
        expect((await api.getFlow("daily-release")).trigger).toEqual({
          kind: "event",
          connectorId: "linear-com",
          eventTypes: ["linear.issue.create"],
          subject: "ENG",
          mapping: {},
        }),
      { timeout: 4000 },
    );
  });

  it("blocks publishing an event trigger without a connector or event types", async () => {
    const user = userEvent.setup();
    renderAt("flows/weekly");
    await user.click(await screen.findByRole("tab", { name: "Connector 事件" }));
    await user.click(screen.getByRole("button", { name: "保存并启用" }));
    const alert = await screen.findByRole("alert");
    expect(alert.textContent).toContain("选择 Git Connector");
    expect(alert.textContent).toContain("选择事件类型");
  });

  it("keeps publication state separate from the last run result", async () => {
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    const flows = await api.listFlows();
    api.listFlows = async () => [
      { ...flows[0], state: "active", lastRun: { id: "failed-run", status: "failed" } },
      { ...flows[1], state: "paused", lastRun: { id: "successful-run", status: "succeeded" } },
      { ...flows[2], state: "draft", lastRun: null },
    ];
    api.listEnvironments = async () => [];
    renderAt("flows", api);
    const first = (await screen.findByRole("link", { name: flows[0].name })).closest("tr")!;
    const second = screen.getByRole("link", { name: flows[1].name }).closest("tr")!;
    const third = screen.getByRole("link", { name: flows[2].name }).closest("tr")!;
    expect(screen.getByRole("columnheader", { name: "运行状态" })).toBeTruthy();
    expect(within(first).getByRole("cell", { name: "运行已启用" })).toBeTruthy();
    expect(within(first).getByRole("cell", { name: "失败" })).toBeTruthy();
    expect(within(second).getByRole("cell", { name: "已暂停" })).toBeTruthy();
    expect(within(third).getByRole("cell", { name: "待完善" })).toBeTruthy();
    expect(within(first).getByRole("cell", { name: "未配置" })).toBeTruthy();
  });

  it("opens a flow and its filtered traces through the keyboard accessible menu", async () => {
    const user = userEvent.setup();
    renderAt("flows");
    const flowLink = await screen.findByRole("link", { name: "每日发布巡检" });
    expect(flowLink.getAttribute("href")).toBe("/w/w1/agents/flows/daily-release");
    flowLink.focus();
    expect(document.activeElement).toBe(flowLink);
    await user.keyboard("{Enter}");
    expect(await screen.findByDisplayValue("每日发布巡检")).toBeTruthy();
    cleanup();
    renderAt("flows");
    const menuButton = await screen.findByRole("button", { name: "每日发布巡检的更多操作" });
    expect(screen.queryByRole("link", { name: "轨迹" })).toBeNull();
    expect(screen.queryByRole("menuitem", { name: "查看 每日发布巡检 的轨迹" })).toBeNull();
    menuButton.focus();
    await user.keyboard("{Enter}");
    const runsLink = await screen.findByRole("menuitem", { name: "查看 每日发布巡检 的轨迹" });
    expect(runsLink.getAttribute("href")).toBe("/w/w1/agents/runs?flow=daily-release");
    runsLink.focus();
    await user.keyboard("{Enter}");
    expect(await screen.findByRole("heading", { level: 1, name: "轨迹" })).toBeTruthy();
    expect(await screen.findByRole("link", { name: "r-1005a" })).toBeTruthy();
    expect(screen.queryByRole("link", { name: "r-1004c" })).toBeNull();
  });

  it("opens an unexecuted flow's empty trace list without including other flows", async () => {
    const user = userEvent.setup();
    renderAt("flows");
    await user.click(await screen.findByRole("button", { name: "周报汇总的更多操作" }));
    const link = screen.getByRole("menuitem", { name: "查看 周报汇总 的轨迹" });
    expect(link.getAttribute("href")).toBe("/w/w1/agents/runs?flow=weekly");
    await user.click(link);
    expect(await screen.findByText("没有匹配的运行")).toBeTruthy();
    expect(screen.queryByRole("link", { name: "r-1005a" })).toBeNull();
  });

  it.each([
    ["运行 每日发布巡检", "运行", "play"],
    ["编辑 周报汇总", "编辑", "pencil"],
  ])("labels the icon action %s and provides a title", async (label, hint, icon) => {
    renderAt("flows");
    const button = await screen.findByRole("button", { name: label });
    expect(button.textContent).toBe("");
    expect(button.querySelector(`svg.lucide-${icon}`)).toBeTruthy();
    expect(button.getAttribute("title")).toBe(hint);
  });

  it("opens the current flow's traces from the editor menu", async () => {
    const user = userEvent.setup();
    renderAt("flows/weekly");
    await user.click(await screen.findByRole("button", { name: "周报汇总的更多操作" }));
    expect(screen.getByRole("menuitem", { name: "查看 周报汇总 的轨迹" }).getAttribute("href")).toBe("/w/w1/agents/runs?flow=weekly");
  });

  it("opens a step in a side sheet grouped like the single-agent form and returns to the flowchart", async () => {
    const user = userEvent.setup();
    renderAt("flows/issue-triage");
    await screen.findByDisplayValue("新 Issue 分诊");
    const canvas = document.querySelector('[data-slot="flow-canvas"]') as HTMLElement;
    expect(screen.queryByRole("dialog")).toBeNull();
    // 只派发 click：d3-drag 在 jsdom 中处理 mousedown 时读取不到 window。
    fireEvent.click(within(canvas).getByText("修复"));
    const sheet = await screen.findByRole("dialog", { name: "步骤：修复" });
    expect(sheet.getAttribute("data-slot")).toBe("drawer-content");
    expect([...sheet.querySelectorAll('[data-slot="page-section"] h2')].map((h) => h.textContent)).toEqual(["做什么", "在哪运行"]);
    expect(within(sheet).getByLabelText("Prompt")).toBeTruthy();
    const environment = within(sheet).getByRole("combobox", { name: "这一步的环境" });
    expect(within(environment.closest('[data-slot="page-form-field"]') as HTMLElement).getByRole("button", { name: "编辑环境变量" })).toBeTruthy();
    expect(within(sheet).queryByRole("button", { name: "环境变量" })).toBeNull();
    await user.click(within(sheet).getByRole("button", { name: "关闭" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    fireEvent.click(within(canvas).getByText("修复"));
    await user.click(within(await screen.findByRole("dialog", { name: "步骤：修复" })).getByRole("button", { name: "完成" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(document.querySelector('[data-slot="flow-canvas"]')).not.toBeNull();
  });

  it("shows the flow canvas for multi-agent flows and confirms the switch to single", async () => {
    const user = userEvent.setup();
    renderAt("flows/issue-triage");
    expect(await screen.findByDisplayValue("新 Issue 分诊")).toBeTruthy();
    expect(document.querySelector('[data-slot="flow-canvas"]')).not.toBeNull();
    // 默认环境可见，节点仍能独立覆盖。
    expect(screen.getByRole("combobox", { name: "默认环境" })).toBeTruthy();
    await user.click(screen.getByRole("tab", { name: "单 Agent" }));
    const dialog = await screen.findByRole("dialog", { name: "切换为单 Agent？" });
    await user.click(within(dialog).getByRole("button", { name: "切换" }));
    expect(await screen.findByLabelText("Prompt")).toBeTruthy();
    expect(screen.getByRole("heading", { name: "在哪运行" })).toBeTruthy();
    expect(screen.getByRole("combobox", { name: "环境" }).textContent).toBe("开发");
  });

  it("offers only the options in the first kernel release", async () => {
    const user = userEvent.setup();
    renderAt("flows/daily-release");
    await screen.findByLabelText("名称");
    expect(screen.queryByRole("tablist", { name: "运行前审批" })).toBeNull();
    expect(screen.getByRole("tab", { name: "定时" }).getAttribute("aria-selected")).toBe("true");
    expect(screen.queryByRole("tab", { name: "启动方式" })).toBeNull();
    expect(screen.queryByText(/GitHub|工单|IM 消息/)).toBeNull();
    await user.click(await screen.findByRole("combobox", { name: "结果发到" }));
    expect(screen.getAllByRole("option").map((o) => o.textContent)).toEqual(["不发送", "发布群", "研发群", "我和机器人的私聊", "林舟"]);
    expect(screen.getByText("群内发起时，结果回复原群的发起消息；手动或定时运行发送到所选去向。")).toBeTruthy();
    await user.keyboard("{Escape}");
    await user.click(screen.getByRole("button", { name: /运行限制/ }));
    expect(screen.getByRole("combobox", { name: "预算（美元）" })).toBeTruthy();
  });

  it("configures an event trigger in the editor and saves it", async () => {
    const user = userEvent.setup();
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    const flow = await api.getFlow("daily-release");
    await api.saveFlow({ ...flow, repositories: [{ connectorId: "github-com", url: "https://github.com/acme/widgets.git" }] });
    renderAt("flows/daily-release", api);
    await user.click(await screen.findByRole("tab", { name: "Connector 事件" }));
    await user.click(screen.getByRole("combobox", { name: "事件 Connector" }));
    await user.click(await screen.findByRole("option", { name: "GitHub" }));
    await user.click(await screen.findByRole("button", { name: "选择事件类型" }));
    await user.click(await screen.findByRole("checkbox", { name: "github.pull_request.opened" }));
    await user.click(screen.getByRole("combobox", { name: "工作资料仓库" }));
    await user.click(await screen.findByRole("option", { name: "acme/widgets" }));
    expect(screen.getByText("已选 1 个")).toBeTruthy();
    await user.click(screen.getByRole("combobox", { name: "“text”的事件字段" }));
    await user.click(await screen.findByRole("option", { name: "title" }));
    await user.click(screen.getByRole("button", { name: "保存草稿" }));
    await waitFor(
      async () =>
        expect((await api.getFlow("daily-release")).trigger).toEqual({
          kind: "event",
          connectorId: "github-com",
          eventTypes: ["github.pull_request.opened"],
          subject: "acme/widgets",
          mapping: { text: "title" },
        }),
      { timeout: 4000 },
    );
  });

  it("blocks publishing until issues are fixed, then publishes", async () => {
    const user = userEvent.setup();
    renderAt("flows/weekly");
    const name = await screen.findByLabelText("名称");
    await user.clear(name);
    await user.click(screen.getByRole("button", { name: "保存并启用" }));
    expect((await screen.findByRole("alert")).textContent).toContain("填写流程名称");
    await user.type(name, "周报");
    await user.click(screen.getByRole("button", { name: "保存并启用" }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "确认保存并启用" }));
    await waitFor(() => expect(document.querySelector('[data-slot="page-meta"]')?.textContent).toMatch(/^运行已启用/));
    expect(screen.getByRole("button", { name: "保存并生效" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: /发布/ })).toBeNull();
  });

  it("shows missing variables instead of requiring tools in the environment", async () => {
    const user = userEvent.setup();
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    const flow = await api.getFlow("weekly");
    await api.saveFlow(
      { ...flow, environmentId: "prod", steps: [{ ...flow.steps[0], capabilities: ["mcp/github@1.4.0"] }] },
      { draftOnly: true },
    );
    renderAt("flows/weekly", api);
    await user.click(await screen.findByRole("button", { name: "保存并启用" }));
    expect((await screen.findByRole("alert")).textContent).toContain("生产缺少变量 GITHUB_TOKEN（GitHub MCP 要用）");
  });

  it("shows the message the server returns for a refused publish", async () => {
    const user = userEvent.setup();
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    api.saveFlow = async () => {
      throw capabilityError("capability.legacy_reference", "汇总", { detail: "old@1.0.0" });
    };
    renderAt("flows/weekly", api);
    await user.click(await screen.findByRole("button", { name: "保存并启用" }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "确认保存并启用" }));
    expect((await screen.findByRole("alert")).textContent).toContain("步骤“汇总”用了旧版能力（old@1.0.0），重新选一次");
  });

  it("shows the load failure when the flow environment cannot be read", async () => {
    const failing = new MockFusionAgentsApi({ stepMs: 0 });
    failing.listEnvironments = async () => {
      throw new Error("down");
    };
    renderAt("flows/weekly", failing);
    const alert = await screen.findByRole("alert");
    expect(alert.textContent).toContain("无法加载内容");
    expect(within(alert).getByRole("button", { name: "重试" })).toBeTruthy();
    expect(screen.getByRole("link", { name: "Automations" }).getAttribute("href")).toBe("/w/w1/agents/flows");
  });

  it("explains a deleted flow environment and links to the environments page", async () => {
    const missing = new MockFusionAgentsApi({ stepMs: 0 });
    missing.listEnvironments = async () => [];
    renderAt("flows/weekly", missing);
    const view = (await screen.findByText("这个流程的环境已不可用")).closest('[data-view="environmentMissing"]') as HTMLElement;
    expect(view.textContent).toContain("本工作区还没有可用的运行环境。去环境页新建一个。");
    expect(within(view).queryByRole("button", { name: "重试" })).toBeNull();
    expect(within(view).queryByRole("combobox", { name: "选择环境" })).toBeNull();
    expect(within(view).getByRole("link", { name: "去环境页" }).getAttribute("href")).toBe("/w/w1/agents/environments");
    expect(screen.getByRole("link", { name: "Automations" })).toBeTruthy();
  });

  it("requires an explicit workspace environment choice for a legacy platform binding", async () => {
    const user = userEvent.setup();
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    const flow = await api.getFlow("weekly");
    await api.saveFlow({ ...flow, environmentId: "default" }, { draftOnly: true });
    const list = api.listEnvironments.bind(api);
    const owned = (await list())[0];
    api.listEnvironments = async () => [
      { ...owned, id: "default", name: "系统默认", workspaceId: undefined, scope: "platform" },
      { ...owned, id: "foreign", name: "外部环境", workspaceId: "other" },
      ...(await list()),
    ];
    renderAt("flows/weekly", api);
    await screen.findByText("这个流程的环境已不可用");
    expect((await api.getFlow("weekly")).environmentId).toBe("default");
    await user.click(screen.getByRole("combobox", { name: "选择环境" }));
    expect(screen.queryByRole("option", { name: "系统默认" })).toBeNull();
    expect(screen.queryByRole("option", { name: "外部环境" })).toBeNull();
    await user.click(screen.getByRole("option", { name: owned.name }));
    await screen.findByLabelText("名称");
    await user.click(screen.getByRole("button", { name: "保存草稿" }));
    await waitFor(async () => expect((await api.getFlow("weekly")).environmentId).toBe(owned.id));
    expect((await api.getFlow("weekly")).steps).toEqual(flow.steps);
  });

  it("excludes platform and foreign environments from default and node selections", async () => {
    const user = userEvent.setup();
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    const list = api.listEnvironments.bind(api);
    const owned = (await list())[0];
    api.listEnvironments = async () => [
      { ...owned, id: "default", name: "系统默认", workspaceId: undefined, scope: "platform" },
      { ...owned, id: "foreign", name: "外部环境", workspaceId: "other" },
      ...(await list()),
    ];
    renderAt("flows/issue-triage", api);
    await user.click(await screen.findByRole("combobox", { name: "默认环境" }));
    expect(screen.queryByRole("option", { name: /系统默认|外部环境/ })).toBeNull();
    expect(screen.getByRole("option", { name: /^开发/ })).toBeTruthy();
    await user.keyboard("{Escape}");
    fireEvent.click(screen.getByText("修复", { exact: true }));
    const drawer = await screen.findByRole("dialog", { name: "步骤：修复" });
    await user.click(within(drawer).getByRole("combobox", { name: "这一步的环境" }));
    expect(screen.queryByRole("option", { name: /系统默认|外部环境/ })).toBeNull();
    expect(screen.getByRole("option", { name: /^开发/ })).toBeTruthy();
  });

  it("lets the user choose another environment when the flow environment was deleted", async () => {
    const user = userEvent.setup();
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    const { environmentId } = await api.getFlow("weekly");
    const list = api.listEnvironments.bind(api);
    api.listEnvironments = async () => (await list()).filter((e) => e.id !== environmentId);
    const remaining = await api.listEnvironments();
    renderAt("flows/weekly", api);
    await screen.findByText("这个流程的环境已不可用");
    await user.click(screen.getByRole("combobox", { name: "选择环境" }));
    await user.click(await screen.findByRole("option", { name: remaining[0].name }));
    expect(await screen.findByLabelText("名称")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "保存草稿" }));
    await waitFor(async () => expect((await api.getFlow("weekly")).environmentId).toBe(remaining[0].id));
  });

  it("pauses and resumes a published flow from the editor", async () => {
    const user = userEvent.setup();
    renderAt("flows/issue-triage");
    await waitFor(() => expect(document.querySelector('[data-slot="page-meta"]')?.textContent).toMatch(/^运行已启用/));
    expect(screen.queryByRole("button", { name: /发布/ })).toBeNull();
    await user.click(screen.getByRole("button", { name: /的更多操作/ }));
    await user.click(await screen.findByRole("menuitem", { name: "暂停" }));
    await user.click(await screen.findByRole("button", { name: "恢复运行" }));
    await waitFor(() => expect(document.querySelector('[data-slot="page-meta"]')?.textContent).toMatch(/^运行已启用/));
  });

  it("confirms and publishes changes on live flows without a separate publish step", async () => {
    const user = userEvent.setup();
    renderAt("flows/daily-release");
    await user.click(await screen.findByRole("button", { name: "保存并生效" }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "确认覆盖并生效" }));
    await waitFor(() => expect(document.querySelector('[data-slot="page-meta"]')?.textContent).toMatch(/^运行已启用/));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("redirects the old Automation inbox to the workspace Inbox", async () => {
    renderAt("inbox");
    expect(await screen.findByRole("heading", { level: 1, name: "Inbox" })).toBeTruthy();
    expect(screen.queryByRole("heading", { name: "待我处理" })).toBeNull();
  });

  it("shows a run conclusion, artifacts and the deliver target", async () => {
    const user = userEvent.setup();
    const api = renderAt("runs/r-1005a");
    expect(await screen.findByText("昨晚 3 次发布全部完成，1 个告警已自愈")).toBeTruthy();
    expect(await screen.findByText("去向")).toBeTruthy();
    expect(screen.getByText("发布群")).toBeTruthy();
    expect(screen.getByRole("status", { name: "已发送" })).toBeTruthy();
    expect(screen.getByText("巡检 · 18.0 KB")).toBeTruthy();
    expect(screen.queryByRole("heading", { name: "完成标准" })).toBeNull();
    let asked = "";
    api.artifactDownloadUrl = async (_run, uri) => {
      asked = uri;
      return "data:text/plain,x";
    };
    await user.click(screen.getByRole("button", { name: "下载 release-report-1005.md" }));
    expect(asked).toBe("s3://fusion-artifacts/core-platform/runs/r-1005a/inspect/release-report-1005.md");
  });

  it("focuses the artifact named in the link", async () => {
    const uri = "s3://fusion-artifacts/core-platform/runs/r-1005a/inspect/release-report-1005.md";
    renderAt(`runs/r-1005a?artifact=${encodeURIComponent(uri)}`);
    const download = await screen.findByRole("button", { name: "下载 release-report-1005.md" });
    await waitFor(() => expect(document.activeElement).toBe(download));
    expect(download.closest("[data-located]")).not.toBeNull();
    cleanup();
    renderAt("runs/r-1005a?artifact=s3%3A%2F%2Fother");
    const other = await screen.findByRole("button", { name: "下载 release-report-1005.md" });
    expect(document.activeElement).not.toBe(other);
    expect(document.querySelector("[data-located]")).toBeNull();
  });

  it("hides the deliver target of a trial run", async () => {
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    const { runId } = await api.requestRun({ flowId: "daily-release", inputs: {}, trial: true, idempotencyKey: "k" });
    renderAt(`runs/${runId}`, api);
    expect(await screen.findByText("每日发布巡检")).toBeTruthy();
    await screen.findByText("运行开始");
    expect(screen.queryByText(/结果发到/)).toBeNull();
  });

  it("saves the chat id of the chosen group", async () => {
    const user = userEvent.setup();
    const api = renderAt("flows/weekly");
    await user.click(await screen.findByRole("button", { name: /运行结束后通知/ }));
    await user.click(await screen.findByRole("combobox", { name: "结果发到" }));
    await user.click(await screen.findByRole("option", { name: "研发群" }));
    await user.click(screen.getByRole("button", { name: "保存草稿" }));
    await waitFor(async () => expect((await api.getFlow("weekly")).deliverTo).toBe("oc_dev"));
  });

  it("shows the deliver selector and hint when nothing is known yet", async () => {
    const user = userEvent.setup();
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    api.listDeliveryTargets = async () => [];
    renderAt("flows/weekly", api);
    await user.click(await screen.findByRole("button", { name: /运行结束后通知/ }));
    expect(await screen.findByRole("combobox", { name: "结果发到" })).toBeTruthy();
    expect(screen.getByText("群内发起时，结果回复原群的发起消息；手动或定时运行发送到所选去向。")).toBeTruthy();
    expect(screen.queryByRole("textbox", { name: "结果发到" })).toBeNull();
  });

  it("shows a deliver target problem in its row", async () => {
    const user = userEvent.setup();
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    await api.saveFlow({ ...(await api.getFlow("weekly")), deliverTo: "oc_gone" }, { draftOnly: true });
    renderAt("flows/weekly", api);
    await user.click(await screen.findByRole("button", { name: "保存并启用" }));
    const alerts = await screen.findAllByRole("alert");
    expect(alerts.some((a) => a.textContent?.includes("这个去向已不可用"))).toBe(true);
    const fieldAlert = alerts.find((a) => a.tagName === "P")!;
    expect(within(fieldAlert.parentElement!).getByRole("combobox", { name: "结果发到" })).toBeTruthy();
    expect((await api.getFlow("weekly")).state).toBe("draft");
  });

  it("offers the action each run or item needs", async () => {
    const user = userEvent.setup();
    const api = renderAt("runs");
    expect(await screen.findByRole("button", { name: "处理运行 r-1006a" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "重新运行 r-1005a" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "重新运行 r-1004c" }));
    await waitFor(async () => expect((await api.listRuns()).length).toBe(4));
    const rerun = await api.getRun((await api.listRuns())[0].id);
    expect(rerun).toMatchObject({ flowId: "issue-triage", inputs: { text: "#4809 支付回调偶发超时" } });
  });

  it("filters and searches the run list", async () => {
    const user = userEvent.setup();
    renderAt("runs");
    expect(await screen.findByText("r-1004c")).toBeTruthy();
    await user.type(screen.getByLabelText("搜索轨迹"), "r-1005a");
    await waitFor(() => expect(screen.queryByText("r-1004c")).toBeNull());
    expect(screen.getByText("r-1005a")).toBeTruthy();
    await user.clear(screen.getByLabelText("搜索轨迹"));
    await user.type(screen.getByLabelText("搜索轨迹"), "不存在");
    expect(await screen.findByText("没有匹配的运行")).toBeTruthy();
  });

  it("shows actual cost and recorded duration without fetching each run", async () => {
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    const original = (await api.listRuns())[0];
    api.listRuns = async () => [
      {
        ...original,
        id: "metered",
        activeMillis: 65000,
        usage: { inputTokens: 100, outputTokens: 50, costMicros: 2500000, costKnown: true },
      },
      { ...original, id: "partial", activeMillis: 0, usage: { inputTokens: 1, outputTokens: 0, costMicros: 100, costKnown: false } },
      { ...original, id: "unrecorded", activeMillis: null, usage: null },
    ];
    const details = vi.spyOn(api, "getRun");
    renderAt("runs", api);
    const metered = (await screen.findByRole("link", { name: "metered" })).closest("tr")!;
    expect(screen.getByRole("columnheader", { name: "实际费用" })).toBeTruthy();
    expect(screen.getByRole("columnheader", { name: "执行耗时" })).toBeTruthy();
    expect(screen.getByRole("columnheader", { name: "创建时间" })).toBeTruthy();
    expect(within(metered).getByRole("cell", { name: "1m 5s" })).toBeTruthy();
    expect(within(metered).getByRole("cell", { name: /2\.50/ })).toBeTruthy();
    const partial = screen.getByRole("link", { name: "partial" }).closest("tr")!;
    expect(within(partial).getByRole("cell", { name: "0ms" })).toBeTruthy();
    expect(within(partial).getByRole("cell", { name: /≥.*0\.0001/ })).toBeTruthy();
    const missing = screen.getByRole("link", { name: "unrecorded" }).closest("tr")!;
    expect(within(missing).getAllByRole("cell", { name: "—" })).toHaveLength(2);
    expect(details).not.toHaveBeenCalled();
  });

  it.each(["weekly", "issue-triage"])("keeps frequent configuration visible and preserves the draft (%s)", async (id) => {
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    const before = await api.getFlow(id);
    const user = userEvent.setup();
    renderAt(`flows/${id}`, api);
    await screen.findByLabelText("名称");
    expect(screen.getAllByRole("heading", { level: 1 })).toHaveLength(1);
    expect(screen.queryByRole("button", { name: "更多设置" })).toBeNull();
    expect(screen.queryByRole("combobox", { name: "Lark / 飞书连接" })).toBeNull();
    expect(screen.queryByRole("tablist", { name: "运行前审批" })).toBeNull();
    expect(screen.queryByRole("button", { name: "这一步的审批人" })).toBeNull();
    const headings = screen.getAllByRole("heading", { level: 2 }).map((el) => el.textContent ?? "");
    expect(headings.slice(0, 3)).toEqual(["做什么", "在哪运行", "如何触发"]);
    expect(headings[3]).toContain("运行结束后通知");
    expect(headings[4]).toContain("运行限制");
    expect(headings).toHaveLength(5);
    await user.click(screen.getByRole("button", { name: /运行结束后通知/ }));
    await user.click(screen.getByRole("button", { name: /运行限制/ }));
    expect(await screen.findByRole("combobox", { name: "结果发到" })).toBeTruthy();
    expect(screen.getByRole("combobox", { name: "时间上限" })).toBeTruthy();
    expect(screen.getByRole("combobox", { name: "忙时" })).toBeTruthy();
    expect(screen.queryByLabelText("完成标准")).toBeNull();
    await user.click(screen.getByRole("combobox", { name: "预算（美元）" }));
    await user.click(await screen.findByRole("option", { name: "每次 $1" }));
    await user.click(screen.getByRole("button", { name: "保存草稿" }));
    await waitFor(async () => {
      const saved = await api.getFlow(id);
      expect(saved).not.toHaveProperty("criteria");
      expect(saved.policy).toEqual({ ...before.policy, budgetUsd: 1 });
      expect(saved.steps).toEqual(before.steps);
      expect(saved.trigger).toEqual(before.trigger);
    });
  });

  it("lists runs and environments", async () => {
    renderAt("runs");
    expect(await screen.findAllByText("每日发布巡检")).not.toHaveLength(0);
    await waitFor(() => expect(screen.getByText("没有可执行的复现步骤")).toBeTruthy());
  });

  it("restores trace filters from the URL and exposes keyboard accessible trace links", async () => {
    const user = userEvent.setup();
    renderAt("runs?q=1004C&flow=issue-triage&status=failed");
    const link = await screen.findByRole("link", { name: "r-1004c" });
    expect(screen.getByRole("heading", { level: 1, name: "轨迹" })).toBeTruthy();
    expect(screen.getByText("最近 200 次运行")).toBeTruthy();
    expect(screen.queryByText("r-1005a")).toBeNull();
    expect((screen.getByLabelText("搜索轨迹") as HTMLInputElement).value).toBe("1004C");
    expect(link.getAttribute("href")).toBe("/w/w1/agents/runs/r-1004c");
    link.focus();
    await user.keyboard("{Enter}");
    expect(await screen.findByRole("heading", { name: "新 Issue 分诊" })).toBeTruthy();
  });

  it("combines Automation and status filters, clears them, and tolerates an unknown status", async () => {
    const user = userEvent.setup();
    renderAt("runs?status=invalid");
    await screen.findByText("r-1004c");
    await user.click(screen.getByRole("combobox", { name: "Automation" }));
    await user.click(screen.getByRole("option", { name: "Automation：每日发布巡检" }));
    expect(screen.queryByText("r-1004c")).toBeNull();
    await user.click(screen.getByRole("combobox", { name: "状态" }));
    await user.click(screen.getByRole("option", { name: "状态：失败" }));
    await user.click(screen.getByRole("button", { name: "清除筛选" }));
    expect(await screen.findByText("r-1004c")).toBeTruthy();
    await user.type(screen.getByLabelText("搜索轨迹"), "all");
    expect((screen.getByLabelText("搜索轨迹") as HTMLInputElement).value).toBe("all");
  });

  it.each([
    ["workspace_member", "member", true, false],
    ["workspace_admin", "member", true, false],
    ["workspace_viewer", "member", false, false],
    [undefined, "admin", false, true],
    [undefined, "operations", false, true],
    [undefined, "member", false, false],
  ] as const)(
    "environment actions follow workspace role %s and platform role %s",
    async (role, platformRole, workspaceWrite, _platformWrite) => {
      const api = new MockFusionAgentsApi({ stepMs: 0 });
      const base = (await api.listEnvironments())[0];
      api.listEnvironments = vi.fn(async () => [
        { ...base, id: "local", name: "工作区环境", scope: "workspace" as const, workspaceId: "w1" },
        { ...base, id: "other", name: "其他工作区环境", scope: "workspace" as const, workspaceId: "other" },
        { ...base, id: "platform", name: "平台环境", scope: "platform" as const, workspaceId: undefined },
      ]);
      const identity: AuthIdentity = {
        userId: "actor",
        displayName: "Actor",
        isAdmin: false,
        platformRole,
        workspaceMemberships: role ? [{ workspaceId: "w1", role }] : [],
      };
      const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
      client.setQueryData(["auth", "me"], identity);
      renderAt("environments", api, client);
      await screen.findByText("工作区环境");
      expect(Boolean(screen.queryByRole("button", { name: "新建环境" }))).toBe(workspaceWrite);
      expect(Boolean(screen.queryByRole("button", { name: "编辑 工作区环境" }))).toBe(workspaceWrite);
      expect(Boolean(screen.queryByRole("button", { name: "工作区环境的更多操作" }))).toBe(workspaceWrite);
      expect(screen.queryByRole("button", { name: "编辑 平台环境" })).toBeNull();
      expect(screen.queryByRole("button", { name: "平台环境的更多操作" })).toBeNull();
      expect(screen.queryByText("平台环境")).toBeNull();
      expect(screen.queryByRole("button", { name: "编辑 其他工作区环境" })).toBeNull();
      expect(screen.queryByRole("button", { name: "其他工作区环境的更多操作" })).toBeNull();
      if (!workspaceWrite) {
        await userEvent.setup().click(screen.getByText("工作区环境"));
        expect(screen.queryByRole("dialog")).toBeNull();
      }
    },
  );

  it("shows environments and blocks deleting one in use", async () => {
    const user = userEvent.setup();
    renderAt("environments");
    expect(await screen.findByText("生产集群。令牌只读，重启需要 KUBECONFIG。")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "生产的更多操作" }));
    await user.click(await screen.findByRole("menuitem", { name: "删除" }));
    const dialog = await screen.findByRole("dialog", { name: "不能删除“生产”" });
    expect(dialog.textContent).toContain("这些流程在用它：每日发布巡检、夜间成本巡检、告警定位与修复");
  });

  it("shows the users that the server reports when a delete is refused", async () => {
    const user = userEvent.setup();
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    const list = api.listEnvironments.bind(api);
    api.listEnvironments = async () => (await list()).map((e) => ({ ...e, usedBy: [] }));
    api.deleteEnvironment = async (id) => {
      if (id === "prod") throw new EnvironmentInUseError([{ flowId: "f9", flowName: "值班巡检", valueKeys: [], capabilities: [] }]);
      throw new AgentsError("agents.environments.error.notFound");
    };
    renderAt("environments", api);
    await user.click(await screen.findByRole("button", { name: "生产的更多操作" }));
    await user.click(await screen.findByRole("menuitem", { name: "删除" }));
    await user.click(within(await screen.findByRole("dialog", { name: "删除“生产”？" })).getByRole("button", { name: "删除" }));
    const dialog = await screen.findByRole("dialog", { name: "不能删除“生产”" });
    expect(dialog.textContent).toContain("这些流程在用它：值班巡检");
    await user.click(within(dialog).getByRole("button", { name: "知道了" }));
    await user.click(await screen.findByRole("button", { name: "开发的更多操作" }));
    await user.click(await screen.findByRole("menuitem", { name: "删除" }));
    await user.click(within(await screen.findByRole("dialog", { name: "删除“开发”？" })).getByRole("button", { name: "删除" }));
    const failure = await screen.findByRole("alert");
    expect(failure.textContent).toBe("找不到这个环境，刷新后再试");
    expect(failure.className).toContain("text-destructive");
  });

  it("creates an environment with a write-only value and edits it", async () => {
    const user = userEvent.setup();
    const api = renderAt("environments");
    const save = vi.spyOn(api, "saveEnvironment");
    await user.click(await screen.findByRole("button", { name: "新建环境" }));
    expect(screen.queryByRole("textbox", { name: "变量名" })).toBeNull();
    expect(screen.queryByDisplayValue("GITHUB_TOKEN")).toBeNull();
    await user.click(await screen.findByRole("button", { name: "创建" }));
    expect((await screen.findByRole("alert")).textContent).toContain("填写名称");
    await user.type(screen.getByLabelText("名称"), "预发");
    await user.click(screen.getByRole("button", { name: "添加变量" }));
    const variable = screen.getByLabelText("变量名") as HTMLInputElement;
    const value = screen.getByLabelText("新变量的值") as HTMLInputElement;
    expect(variable.value).toBe("");
    expect(variable.placeholder).toBe("变量名");
    expect(value.value).toBe("");
    for (const input of [screen.getByLabelText("名称"), screen.getByLabelText("说明"), variable, value]) {
      expect(input.getAttribute("autocomplete")).toBe("off");
      expect(input.hasAttribute("data-1p-ignore")).toBe(true);
      expect(input.getAttribute("data-lpignore")).toBe("true");
    }
    await user.type(screen.getByLabelText("变量名"), "token");
    await user.type(screen.getByLabelText("TOKEN的值"), "secret");
    const entered = screen.getByLabelText("TOKEN的值") as HTMLInputElement;
    expect(entered.type).toBe("text");
    expect(entered.className).toContain("[-webkit-text-security:disc]");
    expect(screen.getByRole("dialog").querySelector('input[type="password"]')).toBeNull();
    await user.click(screen.getByRole("button", { name: "显示 TOKEN 的输入值" }));
    expect(entered.type).toBe("text");
    expect(entered.className).not.toContain("[-webkit-text-security:disc]");
    expect(entered.value).toBe("secret");
    expect(document.activeElement).toBe(entered);
    await user.click(screen.getByRole("button", { name: "隐藏 TOKEN 的输入值" }));
    expect(entered.className).toContain("[-webkit-text-security:disc]");
    await user.click(screen.getByRole("button", { name: "创建" }));
    expect(await screen.findByText("预发")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "编辑 预发" }));
    expect(await screen.findByText(/已设置 · 刚刚/)).toBeTruthy();
    expect(screen.queryByDisplayValue("secret")).toBeNull();
    expect(screen.queryByRole("button", { name: "显示 TOKEN 的输入值" })).toBeNull();
    await user.click(screen.getByRole("button", { name: /^替换$/ }));
    const replacement = screen.getByLabelText("TOKEN的值") as HTMLInputElement;
    expect(replacement.type).toBe("text");
    expect(replacement.value).toBe("");
    expect(replacement.className).toContain("[-webkit-text-security:disc]");
    await user.click(replacement);
    await user.paste("replacement-secret");
    await user.click(screen.getByRole("button", { name: "保存" }));
    await waitFor(() =>
      expect(save).toHaveBeenCalledWith(
        expect.any(String),
        expect.objectContaining({
          variables: [expect.objectContaining({ key: "TOKEN", binding: { kind: "literal", value: "replacement-secret" }, secret: true })],
        }),
      ),
    );
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("toggles each entered variable with the keyboard and masks remaining rows after deletion", async () => {
    const user = userEvent.setup();
    const api = renderAt("environments");
    const create = vi.spyOn(api, "createEnvironment");
    await user.click(await screen.findByRole("button", { name: "新建环境" }));
    for (const key of ["FIRST", "SECOND"]) {
      await user.click(screen.getByRole("button", { name: "添加变量" }));
      await user.type(screen.getAllByLabelText("变量名").at(-1)!, key);
      await user.type(screen.getByLabelText(`${key}的值`), `${key}-draft`);
    }
    const first = screen.getByLabelText("FIRST的值") as HTMLInputElement;
    const second = screen.getByLabelText("SECOND的值") as HTMLInputElement;
    await user.click(screen.getByRole("button", { name: "显示 FIRST 的输入值" }));
    expect(first.type).toBe("text");
    expect(first.className).not.toContain("[-webkit-text-security:disc]");
    expect(second.className).toContain("[-webkit-text-security:disc]");
    second.focus();
    await user.tab();
    const toggle = screen.getByRole("button", { name: "显示 SECOND 的输入值" });
    expect(document.activeElement).toBe(toggle);
    await user.keyboard(" ");
    expect(second.type).toBe("text");
    expect(second.className).not.toContain("[-webkit-text-security:disc]");
    expect(toggle.getAttribute("aria-pressed")).toBe("true");
    await user.click(screen.getByRole("button", { name: "删除 FIRST" }));
    const remaining = screen.getByLabelText("SECOND的值") as HTMLInputElement;
    expect(remaining.type).toBe("text");
    expect(remaining.className).toContain("[-webkit-text-security:disc]");
    expect(remaining.value).toBe("SECOND-draft");
    await user.click(screen.getByRole("button", { name: "取消" }));
    await user.click(screen.getByRole("button", { name: "新建环境" }));
    await user.click(screen.getByRole("button", { name: "添加变量" }));
    expect(screen.getByLabelText("新变量的值").className).toContain("[-webkit-text-security:disc]");
    expect((screen.getByLabelText("新变量的值") as HTMLInputElement).value).toBe("");
    expect(create).not.toHaveBeenCalled();
  });

  it("saves an environment without importing variables and reopens creation with an empty draft", async () => {
    const user = userEvent.setup();
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    const create = vi.spyOn(api, "createEnvironment");
    const save = vi.spyOn(api, "saveEnvironment");
    renderAt("environments", api);
    await user.click(await screen.findByRole("button", { name: "新建环境" }));
    await user.type(screen.getByLabelText("名称"), "空白环境");
    await user.click(screen.getByRole("button", { name: "创建" }));
    await waitFor(() =>
      expect(create).toHaveBeenCalledWith({
        name: "空白环境",
        description: "",
        values: [],
        assetValues: [],
        capabilities: [],
        variables: [],
      }),
    );
    await user.click(await screen.findByRole("button", { name: "编辑 空白环境" }));
    expect(screen.queryByRole("textbox", { name: "变量名" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "保存" }));
    await waitFor(() =>
      expect(save).toHaveBeenCalledWith(expect.any(String), {
        name: "空白环境",
        description: "",
        values: [],
        assetValues: [],
        capabilities: [],
        variables: [],
      }),
    );
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await user.click(screen.getByRole("button", { name: "新建环境" }));
    expect((screen.getByLabelText("名称") as HTMLInputElement).value).toBe("");
    expect(screen.queryByRole("textbox", { name: "变量名" })).toBeNull();
  });

  it("fills a capability variable inside the real step drawer without changing Agent capabilities", async () => {
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    const flow = await api.getFlow("issue-triage");
    await api.saveFlow({ ...flow, environmentId: "prod" }, { draftOnly: true });
    const user = userEvent.setup();
    renderAt("flows/issue-triage", api);
    fireEvent.click(await screen.findByText("分诊", { exact: true }));
    await user.click(await screen.findByRole("button", { name: "在生产中补充" }));
    const dialog = within(await screen.findByRole("dialog", { name: "“生产”的变量" }));
    expect(
      dialog
        .getAllByRole("textbox", { name: "变量名" })
        .find((input) => (input as HTMLInputElement).value === "GITHUB_TOKEN")
        ?.getAttribute("value"),
    ).toBe("GITHUB_TOKEN");
    await user.type(dialog.getByLabelText("GITHUB_TOKEN的值"), "local-token");
    await user.click(dialog.getByRole("button", { name: "保存" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "“生产”的变量" })).toBeNull());
    await waitFor(() => expect(screen.queryByRole("button", { name: "在生产中补充" })).toBeNull());
    expect(screen.getAllByRole("dialog")).toHaveLength(1);
    expect((await api.getFlow("issue-triage")).steps[0].capabilities).toEqual(flow.steps[0].capabilities);
    expect(JSON.stringify(await api.listEnvironments())).not.toContain("local-token");
  });

  it("only edits variables in the environment dialog", async () => {
    const user = userEvent.setup();
    const api = renderAt("environments");
    await user.click(await screen.findByRole("button", { name: "编辑 测试" }));
    const dialog = within(await screen.findByRole("dialog"));
    expect(dialog.queryByRole("combobox", { name: "应用市场资产" })).toBeNull();
    expect(dialog.queryByText("工具配置")).toBeNull();
    expect(dialog.queryByRole("group", { name: "Skill 能力" })).toBeNull();
    await user.click(dialog.getByRole("button", { name: "保存" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect((await api.listEnvironments()).find((e) => e.id === "test")).not.toHaveProperty("capabilities");
  });

  it("keeps Agent configuration out of the environment variable dialog", async () => {
    const user = userEvent.setup();
    renderAt("flows/weekly");
    await user.click(await screen.findByRole("button", { name: "编辑环境变量" }));
    const dialog = within(await screen.findByRole("dialog", { name: "“开发”的变量" }));
    expect(dialog.queryByRole("combobox", { name: "应用市场资产" })).toBeNull();
    await user.click(dialog.getByRole("button", { name: "保存" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("reloads the environment and reopens the dialog after a revision conflict", async () => {
    const user = userEvent.setup();
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    const save = api.saveEnvironment.bind(api);
    let first = true;
    api.saveEnvironment = async (id, input) => {
      if (first) {
        first = false;
        await save(id, { ...input, name: "测试（更新）" });
        throw new EnvironmentConflictError();
      }
      return save(id, input);
    };
    renderAt("environments", api);
    await user.click(await screen.findByRole("button", { name: "编辑 测试" }));
    const dialog = within(await screen.findByRole("dialog", { name: "编辑“测试”" }));
    await user.click(dialog.getByRole("button", { name: "保存" }));
    const reopened = within(await screen.findByRole("dialog", { name: "编辑“测试（更新）”" }));
    expect((await reopened.findByRole("alert")).textContent).toContain("有人刚改过，已载入最新内容");
    expect((reopened.getByRole("textbox", { name: "名称" }) as HTMLInputElement).value).toBe("测试（更新）");
  });

  it("shows the new environment in the flow list after the editor changes it", async () => {
    const user = userEvent.setup();
    renderAt("flows");
    const row = () => screen.getByText("周报汇总").closest("tr") as HTMLElement;
    expect(await screen.findByText("周报汇总")).toBeTruthy();
    await waitFor(() => expect(within(row()).getByText("开发")).toBeTruthy());
    await user.click(screen.getByText("周报汇总"));
    await user.click(await screen.findByRole("combobox", { name: "环境" }));
    await user.click(await screen.findByRole("option", { name: /^测试/ }));
    await user.click(screen.getByRole("button", { name: "保存草稿" }));
    expect(await screen.findByText("已保存")).toBeTruthy();
    await user.click(screen.getByRole("link", { name: "Automations" }));
    await waitFor(() => expect(within(row()).queryByText("测试")).toBeTruthy());
    expect(within(row()).queryByText("开发")).toBeNull();
  });

  it("keeps variable editing beside the environment without a variable selector", async () => {
    renderAt("flows/weekly");
    const select = await screen.findByRole("combobox", { name: "环境" });
    const field = within(select.closest('[data-slot="page-form-field"]') as HTMLElement);
    expect(field.getByRole("button", { name: "编辑环境变量" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "环境变量" })).toBeNull();
    const run = screen.getByRole("heading", { name: "如何触发" });
    expect(select.compareDocumentPosition(run) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(within(run.closest("section")!).queryByRole("combobox", { name: /环境/ })).toBeNull();
  });

  it("edits environment variables without changing the step's existing mappings", async () => {
    const user = userEvent.setup();
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    const flow = await api.getFlow("weekly");
    const original = [{ name: "LEGACY_GITHUB_TOKEN", valueFromEnvironment: "GITHUB_TOKEN" }];
    await api.saveFlow({ ...flow, steps: [{ ...flow.steps[0], environment: original }] }, { draftOnly: true });
    const saveFlow = vi.spyOn(api, "saveFlow");
    renderAt("flows/weekly", api);
    await user.click(await screen.findByRole("button", { name: "编辑环境变量" }));
    const dialog = await screen.findByRole("dialog", { name: "“开发”的变量" });
    await user.click(within(dialog).getByRole("button", { name: "添加变量" }));
    await user.type(within(dialog).getAllByLabelText("变量名").at(-1)!, "slack_token");
    await user.type(within(dialog).getByLabelText("SLACK_TOKEN的值"), "xoxb");
    await user.click(within(dialog).getByRole("button", { name: "保存" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect((await api.listEnvironments()).find((e) => e.id === "dev")?.values.map((v) => v.key)).toContain("SLACK_TOKEN");
    expect((await api.getFlow("weekly")).steps[0].environment).toEqual(original);
    expect(saveFlow).not.toHaveBeenCalled();
    expect(screen.queryByRole("button", { name: "移除 SLACK_TOKEN" })).toBeNull();
    fireEvent.change(screen.getByLabelText("Prompt"), { target: { value: "整理本周进展" } });
    await user.click(screen.getByRole("button", { name: "保存草稿" }));
    await waitFor(async () => expect((await api.getFlow("weekly")).steps[0].task).toBe("整理本周进展"));
    expect((await api.getFlow("weekly")).steps[0].environment).toEqual(original);
  });

  it("fills a missing environment variable from the step", async () => {
    const user = userEvent.setup();
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    const flow = await api.getFlow("weekly");
    await api.saveFlow(
      { ...flow, steps: [{ ...flow.steps[0], environment: [{ name: "SLACK_TOKEN", valueFromEnvironment: "SLACK_TOKEN" }] }] },
      { draftOnly: true },
    );
    renderAt("flows/weekly", api);
    expect(await screen.findByText("开发缺少变量 SLACK_TOKEN")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "在开发中补充" }));
    let dialog = await screen.findByRole("dialog", { name: "“开发”的变量" });
    await user.click(within(dialog).getByRole("button", { name: "保存" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(screen.getByText("开发缺少变量 SLACK_TOKEN")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "在开发中补充" }));
    dialog = await screen.findByRole("dialog", { name: "“开发”的变量" });
    await user.type(within(dialog).getByLabelText("SLACK_TOKEN的值"), "xoxb");
    await user.click(within(dialog).getByRole("button", { name: "保存" }));
    await waitFor(() => expect(screen.queryByText("开发缺少变量 SLACK_TOKEN")).toBeNull());
    expect(screen.queryByRole("button", { name: "移除 SLACK_TOKEN" })).toBeNull();
    expect((await api.getFlow("weekly")).steps[0].environment).toEqual([{ name: "SLACK_TOKEN", valueFromEnvironment: "SLACK_TOKEN" }]);
  });

  it("references a step by name without declaring outputs", async () => {
    renderAt("flows/issue-triage");
    await screen.findByDisplayValue("新 Issue 分诊");
    const canvas = document.querySelector('[data-slot="flow-canvas"]') as HTMLElement;
    // 只派发 click：d3-drag 在 jsdom 中处理 mousedown 时读取不到 window。
    fireEvent.click(within(canvas).getByText("回复"));
    await screen.findByRole("dialog", { name: "步骤：回复" });
    expect(screen.queryByText("输出")).toBeNull();
  });

  it("recognizes run parameters from the instruction without reverse insertion", async () => {
    renderAt("flows/weekly");
    const prompt = (await screen.findByLabelText("Prompt")) as HTMLTextAreaElement;
    fireEvent.change(prompt, { target: { value: "汇总 {{topic}} 与 {{topic}}" } });
    expect(within(screen.getByRole("list", { name: "参数" })).getAllByRole("listitem")).toHaveLength(1);
    expect(screen.queryByRole("button", { name: "添加参数" })).toBeNull();
    expect(prompt.value).toBe("汇总 {{topic}} 与 {{topic}}");
  });

  it("copies and deletes a flow from the list menu", async () => {
    const user = userEvent.setup();
    renderAt("flows");
    await user.click(await screen.findByRole("button", { name: "周报汇总的更多操作" }));
    await user.click(await screen.findByRole("menuitem", { name: "删除" }));
    const dialog = await screen.findByRole("dialog", { name: "删除“周报汇总”？" });
    await user.click(within(dialog).getByRole("button", { name: "删除" }));
    await waitFor(() => expect(screen.queryByText("周报汇总")).toBeNull());
    await user.click(screen.getByRole("button", { name: "每日发布巡检的更多操作" }));
    await user.click(await screen.findByRole("menuitem", { name: "复制" }));
    expect(await screen.findByDisplayValue("每日发布巡检副本")).toBeTruthy();
  });

  it("offers no way to discard unpublished changes", async () => {
    const user = userEvent.setup();
    renderAt("flows/daily-release");
    await user.click(await screen.findByRole("button", { name: /的更多操作/ }));
    expect(await screen.findByRole("menuitem", { name: "复制" })).toBeTruthy();
    expect(screen.queryByRole("menuitem", { name: "放弃未发布的修改" })).toBeNull();
  });

  it("cancels a waiting run", async () => {
    const user = userEvent.setup();
    renderAt("runs/r-1006a");
    await user.click(await screen.findByRole("button", { name: "取消运行" }));
    expect((await screen.findAllByText("运行已取消")).length).toBeGreaterThan(0);
  });

  it("keeps Hub execution settings read only without approval controls", async () => {
    renderAt("flows/daily-release");
    expect(await screen.findByLabelText("Prompt")).toBeTruthy();
    expect(screen.queryByRole("combobox", { name: "模型" })).toBeNull();
    expect(screen.getByRole("button", { name: "更换 Agent" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "这一步的审批人" })).toBeNull();
  });

  it("renders each page inside the shared frame with a level-one title", async () => {
    for (const [path, title] of [
      ["flows", "Automations"],
      ["runs", "轨迹"],
      ["environments", "环境"],
      ["runs/r-1005a", "每日发布巡检"],
    ]) {
      renderAt(path);
      const heading = await screen.findByRole("heading", { level: 1, name: title });
      expect(heading.closest('[data-slot="page-frame"]')).not.toBeNull();
      cleanup();
    }
    renderAt("flows/weekly");
    const name = await screen.findByRole("textbox", { name: "名称" });
    expect(name.closest("h1")).not.toBeNull();
    // 页头和表单在同一条居中的内容列里，操作按钮不会离开表单右边缘。
    const column = name.closest('[data-slot="page-column"]');
    expect(column).not.toBeNull();
    expect(column?.querySelector('[data-slot="flow-editor-column"]')).not.toBeNull();
    expect(screen.getByRole("link", { name: "Automations" }).closest('[data-slot="page-frame"]')).not.toBeNull();
  });

  it("lets zero-environment workspaces create a default environment in place and enter the flow editor", async () => {
    const user = userEvent.setup();
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    const existingEnvs = await api.listEnvironments();
    const flows = await api.listFlows();
    for (const flow of flows) {
      const detail = await api.getFlow(flow.id);
      await api.saveFlow({ ...detail, environmentId: "env-missing", steps: detail.steps.map((step) => ({ ...step, environmentId: undefined })) }, { draftOnly: true });
    }
    for (const env of existingEnvs) await api.deleteEnvironment(env.id);

    renderAt("flows/weekly", api);
    await screen.findByText("这个流程的环境已不可用");
    expect(screen.queryByRole("combobox", { name: "选择环境" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "一键创建默认环境并继续" }));

    await screen.findByRole("textbox", { name: "名称" });
    expect(screen.getByText("运行环境承载工作区编排执行所需的凭据与工具配置。")).toBeTruthy();
    expect((await api.listEnvironments()).some((env) => env.name === "默认运行环境")).toBe(true);
  });

  it("auto-expands the LimitsSection when navigated to with #flow-policy hash", async () => {
    renderAt("flows/weekly#flow-policy");
    expect(await screen.findByRole("combobox", { name: "时间上限" })).toBeTruthy();
  });
});

it("persists custom costs, time and flow concurrency from the real editor", async () => {
  const api = renderAt("flows/weekly");
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: /运行限制/ }));
  await screen.findByRole("combobox", { name: "预算（美元）" });
  for (const [label, customOption, input, value] of [
    ["预算（美元）", "自定义", "自定义费用上限（美元）", "2.75"],
    ["时间上限", "自定义", "自定义时间上限（分钟）", "37"],
    ["流程并发度", "自定义并发上限", "自定义并发上限", "2"],
  ]) {
    await user.click(screen.getByRole("combobox", { name: label }));
    await user.click(await screen.findByRole("option", { name: customOption }));
    const field = screen.getByRole("spinbutton", { name: input });
    await user.clear(field);
    await user.type(field, value);
  }
  await user.click(screen.getByRole("button", { name: "保存草稿" }));
  await waitFor(async () =>
    expect((await api.getFlow("weekly")).policy).toMatchObject({ budgetUsd: 2.75, timeoutMinutes: 37, maxConcurrentRuns: 2 }),
  );
  expect(screen.getByText("限制本流程同时运行的实例数（最高不超过工作区上限 4 次）。")).toBeTruthy();
  await user.click(screen.getByRole("combobox", { name: "流程并发度" }));
  await user.click(await screen.findByRole("option", { name: /跟随工作区默认（单流程最多同时运行 4 次）/ }));
  await user.click(screen.getByRole("button", { name: "保存草稿" }));
  await waitFor(async () => expect((await api.getFlow("weekly")).policy.maxConcurrentRuns).toBe(0));
});
