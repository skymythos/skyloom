// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes, useLocation, useNavigate } from "react-router-dom";
import { taskRequestState } from "../lib/task-request-navigation";
import { afterEach, describe, expect, it, vi } from "vitest";
import { createTaskDraftFromRequest, TaskListPage } from "./task-list-page";

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe("TaskListPage", () => {
  it("polls only while a Task can still change state", async () => {
    vi.useFakeTimers();
    const fetch = vi.fn()
      .mockResolvedValueOnce(httpResponseBody([{ ...taskSnapshot("task-running"), status: "running" }]))
      .mockResolvedValue(httpResponseBody([taskSnapshot("task-completed")]));
    vi.stubGlobal("fetch", fetch);
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });

    render(<QueryClientProvider client={queryClient}><MemoryRouter initialEntries={["/w/platform-engineering/tasks"]}><Routes><Route path="/w/:workspaceId/tasks" element={<TaskListPage />} /></Routes></MemoryRouter></QueryClientProvider>);
    await act(async () => { await vi.advanceTimersByTimeAsync(0); });
    expect(fetch).toHaveBeenCalledTimes(1);

    await act(async () => { await vi.advanceTimersByTimeAsync(1100); });
    expect(fetch).toHaveBeenCalledTimes(2);

    await act(async () => { await vi.advanceTimersByTimeAsync(2500); });
    expect(fetch).toHaveBeenCalledTimes(2);
  });

  it("uses the Demo workflow hierarchy while retaining the real Task queue", async () => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(httpResponseBody([taskSnapshot("task-demo-hierarchy")])));
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(<QueryClientProvider client={queryClient}><MemoryRouter initialEntries={["/w/platform-engineering/tasks"]}><Routes><Route path="/w/:workspaceId/tasks" element={<TaskListPage />} /></Routes></MemoryRouter></QueryClientProvider>);

    expect(await screen.findByRole("heading", { name: "任务" })).toBeTruthy();
    const page = document.querySelector('[data-slot="task-list"]');
    expect(page?.className).toContain("w-full");
    expect(page?.className).toContain("min-w-0");
    expect(page?.className).not.toMatch(/(?:^|\s)mx-auto(?:\s|$)/);
    expect(page?.className).not.toMatch(/(?:^|\s)max-w-(?:\[[^\]]+\]|\S+)(?:\s|$)/);
    expect(screen.getByText("查看正式 Task 的进度、执行过程与交付结果。")).toBeTruthy();
    await screen.findByText("task-demo-hierarchy");
    expect(screen.getByRole("combobox", { name: "Task 状态筛选" }).textContent).toContain("全部");
    expect(screen.getByRole("button", { name: "新建任务" })).toBeTruthy();
    expect(screen.getByRole("table").classList.contains("table-fixed")).toBe(true);
  });

  it("keeps long operational metadata on one dense table row", async () => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(httpResponseBody([{
      ...taskSnapshot("task-layout-regression"),
      title: "pole-instrument Technical Design",
      flowId: "intelligent",
      flowVersion: "auto",
      repository: "https://github.com/lattice-hub/pole-python.git",
      baseBranch: "develop",
      status: "failed",
      worknodes: [],
      creation: { phase: "freezing", status: "failed", attempt: 9, updatedAt: "2026-08-29T00:00:00Z", failure: { code: "capability_not_found", message: "resolve task capabilities: capability not found: skill/knowledge-recall@1.1.0", retryable: false } },
    }])));
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(<QueryClientProvider client={queryClient}><MemoryRouter initialEntries={["/w/platform-engineering/tasks"]}><Routes><Route path="/w/:workspaceId/tasks" element={<TaskListPage />} /></Routes></MemoryRouter></QueryClientProvider>);

    const table = await screen.findByRole("table");
    const row = screen.getByText("task-layout-regression", { exact: true }).closest("tr");
    expect(table.classList.contains("table-fixed")).toBe(true);
    expect(table.classList.contains("w-full")).toBe(true);
    expect(table.classList.contains("min-w-4xl")).toBe(false);
    expect(row?.classList.contains("cursor-pointer")).toBe(true);
    for (const value of ["pole-instrument Technical Design", "intelligent", "任务创建失败，请检查配置后重试。", "https://github.com/lattice-hub/pole-python.git"]) {
      expect(screen.getByText(value, { exact: true }).closest(".truncate")).toBeTruthy();
    }
    expect(row?.querySelectorAll("[data-table-action]").length).toBe(3);
    expect(row?.querySelector('td[data-label="操作"]')?.classList.contains("whitespace-nowrap")).toBe(true);
  });

  it("turns a Workspace Chat request into an explicit reviewable Task draft", () => {
    const draft = createTaskDraftFromRequest("  为登录接口补充限流回归  ");
    expect(draft.taskName).toBe("为登录接口补充限流回归");
    expect(draft.requirementText).toBe("为登录接口补充限流回归");
    expect(draft.selectedFlow).toBe("intelligent");
    expect(draft.documents).toEqual([]);
    expect(draft.flowInputs.request).toBe("为登录接口补充限流回归");
  });
  it.each(["state", "legacy"])("opens a reviewable task draft from %s without leaving its text in the URL", async source => {
    const text = "为登录接口补充限流回归";
    const paths: string[] = [];
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => { paths.push(String(input)); return httpResponseBody([]); }));
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const pathname = "/w/platform-engineering/tasks/new";
    const entry = source === "legacy" ? `${pathname}?request=${encodeURIComponent(text)}` : { pathname, state: taskRequestState("platform-engineering", text) };
    function LocationProbe() { const location = useLocation(); return <output data-testid="task-draft-location">{location.pathname}{location.search}</output>; }
    render(<QueryClientProvider client={client}><MemoryRouter initialEntries={[entry]}><Routes><Route path="/w/:workspaceId/tasks/new" element={<><TaskListPage initialCreateOpen /><LocationProbe /></>} /></Routes></MemoryRouter></QueryClientProvider>);
    expect((await screen.findByLabelText("任务名称") as HTMLInputElement).value).toBe(text);
    await waitFor(() => expect(screen.getByTestId("task-draft-location").textContent).toBe(pathname));
    expect(paths.some(path => path.includes("/task/create"))).toBe(false);
    const user = userEvent.setup();
    await user.clear(screen.getByLabelText("任务名称"));
    await user.type(screen.getByLabelText("任务名称"), "修改后的草稿");
    expect((screen.getByLabelText("任务名称") as HTMLInputElement).value).toBe("修改后的草稿");
  });

  it("does not prefill a task with another workspace's navigation draft", async () => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(httpResponseBody([])));
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(<QueryClientProvider client={client}><MemoryRouter initialEntries={[{ pathname: "/w/payments/tasks/new", state: taskRequestState("platform-engineering", "来源工作区正文") }]}><Routes><Route path="/w/:workspaceId/tasks/new" element={<TaskListPage initialCreateOpen />} /></Routes></MemoryRouter></QueryClientProvider>);
    expect((await screen.findByLabelText("任务名称") as HTMLInputElement).value).toBe("");
  });

  it("disposes the mounted task draft when its workspace changes", async () => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(httpResponseBody([])));
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    let switchWorkspace: () => void = () => {};
    function NavigationProbe() { const navigate = useNavigate(); switchWorkspace = () => navigate("/w/payments/tasks/new"); return null; }
    render(<QueryClientProvider client={client}><MemoryRouter initialEntries={[{ pathname: "/w/platform-engineering/tasks/new", state: taskRequestState("platform-engineering", "来源工作区正文") }]}><NavigationProbe /><Routes><Route path="/w/:workspaceId/tasks/new" element={<TaskListPage initialCreateOpen />} /></Routes></MemoryRouter></QueryClientProvider>);
    expect((await screen.findByLabelText("任务名称") as HTMLInputElement).value).toBe("来源工作区正文");
    act(() => switchWorkspace());
    await waitFor(() => expect((screen.getByLabelText("任务名称") as HTMLInputElement).value).toBe(""));
  });

  it("presents an operational queue instead of synthetic KPI cards", async () => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(httpResponseBody([])));
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(<QueryClientProvider client={queryClient}><MemoryRouter initialEntries={["/w/platform-engineering/tasks"]}><Routes><Route path="/w/:workspaceId/tasks" element={<TaskListPage />} /></Routes></MemoryRouter></QueryClientProvider>);

    expect(await screen.findByRole("region", { name: "Task 工作队列" })).toBeTruthy();
    expect(screen.queryByText("Waiting")).toBeNull();
    expect(screen.queryByText("任务工作区")).toBeNull();
    expect(screen.getAllByRole("heading", { name: "任务" })).toHaveLength(1);
    expect(screen.queryByText("查看正在运行的 Agent、等待处理的异常，以及最近完成的工作。")).toBeNull();
    expect(screen.getByRole("combobox", { name: "Task 状态筛选" }).textContent).toBe("全部");
    expect(await screen.findByText("当前还没有任务。使用右上角“新建任务”开始运行 Agent 工作流。")).toBeTruthy();
    expect(screen.getAllByRole("button", { name: "新建任务" })).toHaveLength(1);
    expect(screen.queryByText("还没有任务")).toBeNull();
    expect(screen.queryByText("快捷键")).toBeNull();
    expect(document.querySelector(".task-empty-mark")).toBeNull();
  });

  it("renders a recovered Task whose legacy snapshot has null worknodes", async () => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue({
      ok: true,
      json: async () => ({
        code: "ok", info: "", total: 1, data: queue([{
          taskId: "task-null-worknodes",
          workspaceId: "platform-engineering",
          title: "Recovered Task",
          flowId: "feature-delivery",
          flowVersion: "1.4.2",
          repository: "skymythos/codex-insights",
          baseBranch: "main",
          status: "failed",
          context: { objective: "", revision: 0, frozenAt: "0001-01-01T00:00:00Z", documents: null, workItems: null },
          worknodes: null,
        }]),
      }),
    }));
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <QueryClientProvider client={queryClient}>
        <MemoryRouter initialEntries={["/w/platform-engineering/tasks"]}>
          <Routes><Route path="/w/:workspaceId/tasks" element={<TaskListPage />} /></Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );

    expect(await screen.findByText("task-null-worknodes")).toBeTruthy();
    expect(screen.getByRole("columnheader", { name: "操作" })).toBeTruthy();
    expect(screen.getByText("准备云电脑")).toBeTruthy();
    expect(screen.getByText("0%")).toBeTruthy();
    const view = screen.getByRole("link", { name: "查看 Recovered Task" });
    expect(view.getAttribute("href")).toBe("/w/platform-engineering/tasks/task-null-worknodes");
    expect(view.getAttribute("data-size")).toBe("xs");
    expect(view.hasAttribute("data-table-action")).toBe(true);
    expect(screen.getByRole("button", { name: "重建 Recovered Task" }).getAttribute("data-size")).toBe("xs");
    expect(screen.getByRole("button", { name: "重建 Recovered Task" }).hasAttribute("data-table-action")).toBe(true);
    expect(screen.getByRole("button", { name: "删除 Recovered Task" }).getAttribute("data-variant")).toBe("destructive-ghost");
  });

  it("renders creation progress instead of treating an accepted Task as missing", async () => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(httpResponseBody([
      {
        ...taskSnapshot("task-creating"),
        status: "creating",
        worknodes: [],
        creation: { phase: "waiting_ready", attempt: 2, updatedAt: "2026-08-15T05:00:00Z" },
      },
      {
        ...taskSnapshot("task-creation-failed"),
        status: "failed",
        worknodes: [],
        creation: { phase: "freezing", attempt: 3, updatedAt: "2026-08-15T05:00:00Z", failure: { code: "permission_revoked", message: "Workspace 权限已失效", retryable: false } },
      },
    ])));
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(<QueryClientProvider client={queryClient}><MemoryRouter initialEntries={["/w/platform-engineering/tasks"]}><Routes><Route path="/w/:workspaceId/tasks" element={<TaskListPage />} /></Routes></MemoryRouter></QueryClientProvider>);

    expect(await screen.findByText("task-creating")).toBeTruthy();
    expect(screen.getAllByText("创建中")).toHaveLength(1);
    expect(screen.getByText("等待 Runtime 就绪")).toBeTruthy();
    expect(screen.getByText("4/5")).toBeTruthy();
    expect(screen.getByText("尝试 2")).toBeTruthy();
    expect(screen.getByText("任务创建失败，请检查配置后重试。")).toBeTruthy();
    expect(screen.getByTitle("Workspace 权限已失效")).toBeTruthy();
  });

  it("links a published GitHub task directly to its final PR", async () => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue({ ok: true, json: async () => ({ code: "ok", info: "", total: 1, data: queue([{
      taskId: "task-published", workspaceId: "platform-engineering", title: "Published Task", flowId: "feature-delivery", flowVersion: "1.4.2",
      repository: "skymythos/codex-insights", baseBranch: "main", status: "completed",
      context: { objective: "", revision: 1, frozenAt: "2026-08-11T00:00:00Z", documents: [], workItems: [] },
      model: { gatewayId: "gateway", gatewayRevision: 1, profile: "coding", providerId: "openai", modelId: "gpt" },
      mergeRequest: { provider: "github", branch: "fusion/task-published", url: "https://github.com/skymythos/codex-insights/pull/9", number: 9 },
      worknodes: [{ id: "deliver", title: "整理交付", status: "completed" }],
    }]) }) }));
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(<QueryClientProvider client={queryClient}><MemoryRouter initialEntries={["/w/platform-engineering/tasks"]}><Routes><Route path="/w/:workspaceId/tasks" element={<TaskListPage />} /></Routes></MemoryRouter></QueryClientProvider>);

    const taskLink = await screen.findByRole("link", { name: "查看 Published Task" });
    const mergeRequestLink = screen.getByRole("link", { name: "打开 PR #9" });
    expect(taskLink.getAttribute("href")).toBe("/w/platform-engineering/tasks/task-published");
    expect(mergeRequestLink.getAttribute("href")).toBe("https://github.com/skymythos/codex-insights/pull/9");
    expect(mergeRequestLink.getAttribute("target")).toBe("_blank");
    fireEvent.click(mergeRequestLink);
    expect(screen.getByText("task-published")).toBeTruthy();
  });

  it("filters Tasks by the visible title as well as the Task ID", async () => {
    const fixtures = [
      { ...taskSnapshot("task-search"), title: "升级 OpenTelemetry Collector" },
      { ...taskSnapshot("task-other"), title: "修复登录回归" },
    ];
    vi.stubGlobal("fetch", vi.fn(async (input: string) => { const needle = new URL(input, "http://console.test").searchParams.get("query")?.toLowerCase() ?? ""; return httpResponseBody(fixtures.filter((task) => `${task.title} ${task.taskId}`.toLowerCase().includes(needle))); }));
    const user = userEvent.setup();
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(<QueryClientProvider client={queryClient}><MemoryRouter initialEntries={["/w/platform-engineering/tasks"]}><Routes><Route path="/w/:workspaceId/tasks" element={<TaskListPage />} /></Routes></MemoryRouter></QueryClientProvider>);

    await screen.findByText("升级 OpenTelemetry Collector");
    await user.type(screen.getByRole("textbox", { name: "搜索 Task" }), "OpenTelemetry");
    expect(screen.getByText("升级 OpenTelemetry Collector")).toBeTruthy();
    await waitFor(() => expect(screen.queryByText("修复登录回归")).toBeNull());
  });

  it("opens the in-context create drawer with N and closes it with Escape", async () => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(httpResponseBody([])));
    const user = userEvent.setup();
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(<QueryClientProvider client={queryClient}><MemoryRouter initialEntries={["/w/platform-engineering/tasks"]}><Routes><Route path="/w/:workspaceId/tasks" element={<TaskListPage />} /><Route path="/w/:workspaceId/tasks/new" element={<TaskListPage initialCreateOpen />} /></Routes></MemoryRouter></QueryClientProvider>);

    await screen.findByRole("region", { name: "Task 工作队列" });
    await user.keyboard("n");
    expect(await screen.findByRole("dialog", { name: "创建任务" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "关闭创建任务抽屉" })).toBe(document.activeElement);
    await user.type(screen.getByLabelText("任务名称"), "不应保留的草稿");
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "创建任务" })).toBeNull());
    await user.keyboard("n");
    expect(await screen.findByRole("dialog", { name: "创建任务" })).toBeTruthy();
    expect((screen.getByLabelText("任务名称") as HTMLInputElement).value).toBe("");
  });

  it("opens a prefilled create drawer for rebuild without creating a Task", async () => {
    const paths: string[] = [];
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
      const path = new URL(String(input), "http://console.local").pathname;
      paths.push(path);
      const results: Record<string, unknown> = {
        "/api/v1/task/queue-list": [taskSnapshot("task-original")],
        "/api/v1/model/list-available": [{ gatewayId: "gateway-1", gatewayName: "Gateway", logicalName: "coding", providerId: "openai", modelId: "gpt-5", supportedProtocols: ["openai-responses"] }],
        "/api/v1/agent-runtime/catalog": [{ runtimeId: "codex", displayName: "Codex CLI", modelProtocols: ["openai-responses"] }],
        "/api/v1/flow/list": [{ scope: "workspace_private", workspaceId: "platform-engineering", name: "feature-delivery", releases: [{ version: "1.4.2", digest: "a".repeat(64), publishedAt: "2026-08-17T00:00:00Z", notes: "", spec: { title: "Feature Delivery", inputs: { request: { type: "markdown" }, repository: { type: "git-ref" } }, worknodes: [{ id: "implement", title: "Implement", agentRuntime: "codex" }] } }], tags: { latest: "1.4.2" }, tagRevision: 1 }],
        "/api/v1/user-llm-credential/status": [{ gatewayId: "gateway-1", configured: true, revision: 1 }],
        "/api/v1/requirement-source/list-available": [{ id: "markdown", builtIn: true }],
        "/api/v1/git-connector/list-available": [{ id: "github-com", name: "GitHub", provider: "github", baseUrl: "https://github.com", apiBaseUrl: "https://api.github.com", enabled: true, revision: 1 }],
        "/api/v1/user-git-credential/status": [{ connectorId: "github-com", configured: true, revision: 1 }],
        "/api/v1/git-connector/list-repositories": [{ connectorId: "github-com", provider: "github", fullName: "SkyMythos-ai/fusion-harness", cloneUrl: "https://github.com/SkyMythos-ai/fusion-harness.git", webUrl: "https://github.com/SkyMythos-ai/fusion-harness", defaultBranch: "main", private: true }],
        "/api/v1/git-connector/list-branches": [{ name: "main", protected: true }],
        "/api/v1/task/create": { taskId: "task-rebuilt" },
      };
      return httpResponse(results[path] ?? []);
    }));
    const user = userEvent.setup();
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(<QueryClientProvider client={queryClient}><MemoryRouter initialEntries={["/w/platform-engineering/tasks"]}><Routes><Route path="/w/:workspaceId/tasks" element={<TaskListPage />} /><Route path="/w/:workspaceId/tasks/:taskId" element={<div>新 Task 工作台</div>} /></Routes></MemoryRouter></QueryClientProvider>);

    await user.click(await screen.findByRole("button", { name: "重建 Operation Task" }));
    const rebuildDrawer = await screen.findByRole("dialog", { name: "重建任务" });
    expect(rebuildDrawer.classList.contains("fixed")).toBe(true);
    expect(rebuildDrawer.classList.contains("relative")).toBe(false);
    expect((screen.getByLabelText("任务名称") as HTMLInputElement).value).toBe("Operation Task");
    expect(screen.getByRole("note").textContent).toContain("task-original");
    expect(screen.getByText("task.md")).toBeTruthy();
    expect(screen.getByLabelText("任务 Flow").textContent).toContain("Feature Delivery");
    expect((screen.getByLabelText("Flow 参数 request") as HTMLTextAreaElement).value).toBe("保留原始需求");
    await waitFor(() => expect(screen.getByLabelText("仓库").textContent).toContain("SkyMythos-ai/fusion-harness"));
    await waitFor(() => expect(screen.getByLabelText("基线分支").textContent).toContain("main · 受保护"));
    expect(paths).not.toContain("/api/v1/task/rebuild");
    expect(paths).not.toContain("/api/v1/task/create");

    await user.click(screen.getByRole("button", { name: "关闭重建任务抽屉" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "重建任务" })).toBeNull());
    expect(paths).not.toContain("/api/v1/task/create");

    await user.click(screen.getByRole("button", { name: "重建 Operation Task" }));
    const createButton = await screen.findByRole("button", { name: /创建 Task/ });
    await waitFor(() => expect(createButton.hasAttribute("disabled")).toBe(false));
    await user.click(createButton);
    expect(await screen.findByText("新 Task 工作台")).toBeTruthy();
    expect(paths).toContain("/api/v1/task/create");
    expect(paths).not.toContain("/api/v1/task/rebuild");
  });

  it("confirms deletion and refreshes the Task list", async () => {
    let deleted = false;
    const paths: string[] = [];
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
      const path = new URL(String(input), "http://console.local").pathname;
      paths.push(path);
      if (path === "/api/v1/task/delete") {
        deleted = true;
        return httpResponse({ deleted: true });
      }
      return httpResponse(deleted ? [] : [taskSnapshot("task-delete")]);
    }));
    const user = userEvent.setup();
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(<QueryClientProvider client={queryClient}><MemoryRouter initialEntries={["/w/platform-engineering/tasks"]}><Routes><Route path="/w/:workspaceId/tasks" element={<TaskListPage />} /></Routes></MemoryRouter></QueryClientProvider>);

    await user.click(await screen.findByRole("button", { name: "删除 Operation Task" }));
    expect(screen.getByText(/永久删除此 Task/)).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "确认删除" }));
    await waitFor(() => expect(screen.queryByText("task-delete")).toBeNull());
    expect(paths).toContain("/api/v1/task/delete");
  });

  it("renders Flow template and WorkNode library entry links in the header and navigates to each", async () => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(httpResponseBody([taskSnapshot("task-nav-links")])));
    const user = userEvent.setup();
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    function RouteProbe({ label }: { label: string }) {
      const loc = useLocation();
      return <div data-testid="route-probe">{label}:{loc.pathname}{loc.search}</div>;
    }
    render(
      <QueryClientProvider client={queryClient}>
        <MemoryRouter initialEntries={["/w/platform-engineering/tasks"]}>
          <Routes>
            <Route path="/w/:workspaceId/tasks" element={<TaskListPage />} />
            <Route path="/w/:workspaceId/flows" element={<RouteProbe label="flows" />} />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );

    const flowLink = await screen.findByRole("link", { name: "流程模板" });
    const worknodeLink = screen.getByRole("link", { name: "WorkNode 库" });
    expect(flowLink.getAttribute("href")).toBe("/w/platform-engineering/flows");
    expect(worknodeLink.getAttribute("href")).toBe("/w/platform-engineering/flows?tab=nodes");
    expect(screen.getByRole("button", { name: "新建任务" })).toBeTruthy();

    await user.click(worknodeLink);
    expect((await screen.findByTestId("route-probe")).textContent).toBe("flows:/w/platform-engineering/flows?tab=nodes");
  });
});

function taskSnapshot(taskId: string) {
  return {
    taskId, workspaceId: "platform-engineering", title: "Operation Task", flowId: "feature-delivery", flowVersion: "1.4.2",
    repository: "https://github.com/SkyMythos-ai/fusion-harness.git", baseBranch: "main", status: "completed",
    git: { connectorId: "github-com", connectorRevision: 1, credentialRevision: 1, provider: "github", repositoryAuthority: "github.com/SkyMythos-ai/fusion-harness" },
    context: { objective: "", flowInputs: { request: "保留原始需求" }, revision: 1, frozenAt: "2026-08-11T00:00:00Z", documents: [{ kind: "prd", title: "Task PRD", source: "Markdown file", version: "task.md", content: "# Task PRD" }], workItems: [] },
    worknodes: [{ id: "deliver", title: "整理交付", status: "completed" }],
  };
}

function httpResponse(result: unknown) {
  return Promise.resolve({ ok: true, json: async () => ({ code: "ok", info: "", data: Array.isArray(result) ? queue(result) : result, ...(Array.isArray(result) ? { total: result.length } : {}) }) });
}

function httpResponseBody(result: unknown) {
  return { ok: true, json: async () => ({ code: "ok", info: "", data: Array.isArray(result) ? queue(result) : result, ...(Array.isArray(result) ? { total: result.length } : {}) }) };
}

function queue(tasks: unknown[]) {
  return tasks.map((task) => { if (!task || typeof task !== "object" || !("taskId" in task)) return task; const value = task as { taskId: string; title: string; status: string }; return { source: "task", id: value.taskId, title: value.title, status: value.status, createdAt: "2026-10-20T00:00:00Z", task }; });
}
